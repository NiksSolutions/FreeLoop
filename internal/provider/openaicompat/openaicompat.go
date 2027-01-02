// Package openaicompat adapts any OpenAI-compatible Chat Completions
// endpoint to provider.Provider: OpenAI, OpenRouter, LM Studio, llama.cpp
// server, vLLM, Ollama's /v1 and Snowflake Cortex. It is hand-written so it can absorb the
// known deviations: missing tool-call IDs, tool calls that reuse index 0,
// reasoning under different field names, and servers without usage in the
// stream.
package openaicompat

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// Type is this adapter's provider type.
const Type provider.Type = "openai_compat"

// Preset prefills a provider form and tells the adapter about the endpoint.
type Preset struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	BaseURL  string            `json:"baseUrl"`
	NeedsKey bool              `json:"needsKey"`
	Local    bool              `json:"local"`
	Headers  map[string]string `json:"headers,omitempty"`
	Note     string            `json:"note,omitempty"`
	// StreamUsage sends stream_options.include_usage.
	StreamUsage bool `json:"-"`
	// Cloud endpoints whose models all call tools reliably.
	ToolsKnown bool `json:"-"`
	// Effort says how the endpoint takes a reasoning effort (PRV-011):
	// "openai" as reasoning_effort, for its reasoning models only, and from
	// GPT-5.4 on not beside tools; "openrouter" as reasoning.effort, which
	// models without reasoning ignore; empty for not at all.
	Effort string `json:"-"`
	// AddressHint shows what the address looks like when the preset has none of
	// its own, as one on the user's own account.
	AddressHint string `json:"addressHint,omitempty"`
	// DefaultModel prefills the form.
	DefaultModel string `json:"defaultModel,omitempty"`
	// ToolsFor names the beginnings of the models that call tools reliably, when
	// only some on the endpoint do; the others are offered none.
	ToolsFor []string `json:"-"`
	// OutputLimit, when set, goes as max_completion_tokens, which the endpoint takes
	// instead of max_tokens, on every request: its own default is too short for a file.
	OutputLimit int `json:"-"`
	// CacheMarks names the beginning of the models that cache only what a request
	// marks, as Claude does behind an endpoint that converts Chat Completions.
	CacheMarks string `json:"-"`
	// Models are offered when the endpoint lists none.
	Models []string `json:"-"`
}

// Presets are the endpoints offered in the provider form (PRV-001).
var Presets = []Preset{
	{ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", NeedsKey: true, StreamUsage: true, ToolsKnown: true, Effort: "openai",
		Note: "Uses Chat Completions, where models from GPT-5.4 on do not reason while they have tools, as an agent's always do, and some GPT-6 models take no tools. Reasoning together with tools needs OpenAI (Responses API)."},
	{ID: "openrouter", Name: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", NeedsKey: true, StreamUsage: true, ToolsKnown: true, Effort: "openrouter",
		Headers: map[string]string{"HTTP-Referer": "https://github.com/NiksSolutions/FreeLoop", "X-Title": "FreeLoop"},
		Note:    "Not every OpenRouter model supports tools; pick one that does."},
	{ID: "lmstudio", Name: "LM Studio", BaseURL: "http://localhost:1234/v1", Local: true, StreamUsage: true},
	{ID: "llamacpp", Name: "llama.cpp server", BaseURL: "http://localhost:8080/v1", Local: true, StreamUsage: true,
		Note: "Start llama-server with --jinja, or tool calls will not work."},
	{ID: "vllm", Name: "vLLM", BaseURL: "http://localhost:8000/v1", Local: true, StreamUsage: true,
		Note: "Start vLLM with --enable-auto-tool-choice and a --tool-call-parser."},
	{ID: "ollama-v1", Name: "Ollama (OpenAI-compatible)", BaseURL: "http://localhost:11434/v1", Local: true,
		Note: "The native Ollama provider is usually the better choice."},
	// Snowflake's Cortex REST API on the user's own account, with a programmatic
	// access token as the key. It follows Chat Completions with known differences:
	// no model list, max_tokens refused and 4096 output tokens unless asked, tools
	// on its Claude and OpenAI models only, and Claude's cache only where marked.
	{ID: "snowflake", Name: "Snowflake Cortex", NeedsKey: true, StreamUsage: true,
		AddressHint: "https://<account>.snowflakecomputing.com/api/v2/cortex/v1", DefaultModel: "claude-opus-5-5",
		ToolsFor: []string{"claude-", "openai-"}, OutputLimit: 32_000, CacheMarks: "claude-",
		Models: []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-opus-5", "claude-sonnet-5", "claude-sonnet-4-6", "claude-sonnet-4-5", "claude-haiku-4-5",
			"openai-gpt-6-sol", "openai-gpt-6-astra", "openai-gpt-6-luna", "openai-gpt-5.6-sol", "openai-gpt-5.4", "openai-gpt-5.4-mini"},
		Note: "Your account's address and a programmatic access token, for a role with SNOWFLAKE.CORTEX_USER. Only its Claude and OpenAI models can use tools."},
	// Asked for usage too: without it every call counts as no tokens. A server that
	// refuses the option is asked again without it (Stream).
	{ID: "custom", Name: "Custom OpenAI-compatible", Local: true, StreamUsage: true},
}

// PresetByID returns the preset with id, or the custom preset.
func PresetByID(id string) Preset {
	if i := slices.IndexFunc(Presets, func(p Preset) bool { return p.ID == id }); i >= 0 {
		return Presets[i]
	}
	return Presets[len(Presets)-1]
}

// Options configures New.
type Options struct {
	ID      string
	Preset  string
	BaseURL string
	APIKey  string
	Headers map[string]string
}

// Provider talks to one endpoint.
type Provider struct {
	id      string
	preset  Preset
	base    string
	key     string
	headers map[string]string
	client  *http.Client
	calls   provider.CallIDs // for synthesized tool-call IDs
	// noStreamUsage is set once the server has refused stream_options, and
	// noCacheMarks once it has refused cache_control.
	noStreamUsage atomic.Bool
	noCacheMarks  atomic.Bool
}

// New returns a provider for opts. The preset's base URL and headers apply
// unless opts overrides them.
func New(opts Options) *Provider {
	pr := PresetByID(opts.Preset)
	base := strings.TrimRight(opts.BaseURL, "/")
	if base == "" {
		base = pr.BaseURL
	}
	headers := map[string]string{}
	maps.Copy(headers, pr.Headers)
	maps.Copy(headers, opts.Headers)
	return &Provider{id: opts.ID, preset: pr, base: base, key: opts.APIKey, headers: headers, client: provider.KeyClient()}
}

func (p *Provider) ID() string { return p.id }

func (p *Provider) Capabilities(model string) provider.ModelCaps {
	if len(p.preset.ToolsFor) > 0 {
		tools := slices.ContainsFunc(p.preset.ToolsFor, func(start string) bool { return strings.HasPrefix(model, start) })
		return provider.ModelCaps{Source: provider.CapsStatic, Tools: tools}
	}
	if p.preset.ToolsKnown {
		// An agent always offers tools, so an effort that goes only without them is none
		// to choose.
		effort := p.takesEffort(model) && !p.toolsOrReasoning(model)
		return provider.ModelCaps{Source: provider.CapsStatic, Tools: true, Reasoning: effort, Effort: effort}
	}
	return provider.ModelCaps{Source: provider.CapsUnknown}
}

// openAIReasoning matches OpenAI's reasoning models, which take
// reasoning_effort; its other models reject the parameter.
var openAIReasoning = regexp.MustCompile(`^(o[1-9]|gpt-[56])`)

// openAIToolsOrReasoning matches OpenAI's models from GPT-5.4 on, to which its Chat
// Completions gives tools or reasoning, not both; its Responses API gives both.
var openAIToolsOrReasoning = regexp.MustCompile(`^gpt-(5\.([4-9]|\d\d)|6)`)

// openAITakesNone matches those of them that can be told not to reason; a -pro model
// cannot. The others refuse "none", or take no tools on Chat Completions at all.
var openAITakesNone = regexp.MustCompile(`^gpt-(5\.|6-(luna|sol))`)

// toolsOrReasoning reports whether the endpoint gives model only one of the two.
func (p *Provider) toolsOrReasoning(model string) bool {
	return p.preset.Effort == "openai" && openAIToolsOrReasoning.MatchString(model)
}

// takesEffort reports whether a request for model carries the effort.
func (p *Provider) takesEffort(model string) bool {
	switch p.preset.Effort {
	case "openai":
		return openAIReasoning.MatchString(model) && !strings.Contains(model, "-chat")
	case "openrouter":
		return true
	}
	return false
}

func (p *Provider) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.key != "" {
		req.Header.Set("Authorization", "Bearer "+p.key)
	}
	for k, v := range p.headers {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Op == "dial" {
			return nil, fmt.Errorf("could not connect to %s; is the server running?", p.base)
		}
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, statusError(resp)
	}
	return resp, nil
}

func statusError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	msg := strings.TrimSpace(string(b))
	// A web server's page, from an address that is not the API's, would fill the
	// error with markup (PRV-002).
	if strings.HasPrefix(msg, "<") {
		msg = "the address answered with a web page, not the API"
	}
	if json.Unmarshal(b, &e) == nil && len(e.Error) > 0 {
		var obj struct{ Message string }
		var s string
		if json.Unmarshal(e.Error, &obj) == nil && obj.Message != "" {
			msg = obj.Message
		} else if json.Unmarshal(e.Error, &s) == nil {
			msg = s
		}
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		msg = fmt.Sprintf("the endpoint rejected the API key (401): %s", msg)
	case http.StatusNotFound:
		msg = fmt.Sprintf("not found (404); check the base URL and model ID: %s", msg)
	case http.StatusTooManyRequests:
		msg = fmt.Sprintf("rate limited (429): %s", msg)
	default:
		msg = fmt.Sprintf("the endpoint returned %d: %s", resp.StatusCode, msg)
	}
	return provider.NewHTTPError(resp, msg)
}

func (p *Provider) ListModels(ctx context.Context) ([]provider.ModelInfo, error) {
	resp, err := p.do(ctx, http.MethodGet, "/models", nil)
	var missing *provider.HTTPError
	if len(p.preset.Models) > 0 && errors.As(err, &missing) && (missing.Status == http.StatusNotFound || missing.Status == http.StatusMethodNotAllowed) {
		return p.knownModels(ctx)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("unexpected /models response: %w", err)
	}
	out := make([]provider.ModelInfo, 0, len(body.Data))
	for _, m := range body.Data {
		out = append(out, provider.ModelInfo{ID: m.ID, DisplayName: m.Name})
	}
	slices.SortFunc(out, func(a, b provider.ModelInfo) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// knownModels lists the preset's models for an endpoint that lists none, once a
// request for one token has shown that the address, the key and the first model work.
func (p *Provider) knownModels(ctx context.Context) ([]provider.ModelInfo, error) {
	body := map[string]any{"model": p.preset.Models[0], "messages": []wireMessage{{Role: "user", Content: new("Say OK.")}}}
	if p.preset.OutputLimit > 0 {
		body["max_completion_tokens"] = 1
	} else {
		body["max_tokens"] = 1
	}
	resp, err := p.do(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	out := make([]provider.ModelInfo, 0, len(p.preset.Models))
	for _, m := range p.preset.Models {
		out = append(out, provider.ModelInfo{ID: m})
	}
	slices.SortFunc(out, func(a, b provider.ModelInfo) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// Wire types for Chat Completions.

type wireMessage struct {
	Role string `json:"role"`
	// Content is a *string, or for a user message with images a list of
	// text and image_url parts.
	Content    any        `json:"content"`
	ToolCalls  []wireCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type wireCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

// ephemeral is the one cache_control Claude takes here, which lasts five minutes.
var ephemeral = map[string]string{"type": "ephemeral"}

// markCache marks the system prompt, which follows the tools, and the newest message
// with content, so the next call reads all of this one from the cache.
func markCache(msgs []wireMessage) {
	if len(msgs) > 0 && msgs[0].Role == "system" {
		markMessage(&msgs[0])
	}
	for i := len(msgs) - 1; i > 0; i-- {
		if markMessage(&msgs[i]) {
			return
		}
	}
}

// markMessage marks a message's last part, its text made a part if need be.
func markMessage(m *wireMessage) bool {
	switch c := m.Content.(type) {
	case *string:
		if c == nil || *c == "" {
			return false
		}
		m.Content = []map[string]any{{"type": "text", "text": *c, "cache_control": ephemeral}}
		return true
	case []map[string]any:
		if len(c) == 0 {
			return false
		}
		c[len(c)-1]["cache_control"] = ephemeral
		return true
	}
	return false
}

// toWire converts neutral history. Tool results become role "tool"
// messages; reasoning is not sent back.
func toWire(system string, msgs []provider.Message) []wireMessage {
	out := []wireMessage{}
	if system != "" {
		out = append(out, wireMessage{Role: "system", Content: new(system)})
	}
	for _, m := range msgs {
		if m.Role == provider.RoleAssistant {
			w := wireMessage{Role: "assistant"}
			var text strings.Builder
			for _, part := range m.Parts {
				switch part.Type {
				case provider.PartText:
					text.WriteString(part.Text)
				case provider.PartToolUse:
					c := wireCall{ID: part.ToolCallID, Type: "function"}
					c.Function.Name = part.ToolName
					c.Function.Arguments = string(part.Input)
					if c.Function.Arguments == "" {
						c.Function.Arguments = "{}"
					}
					w.ToolCalls = append(w.ToolCalls, c)
				}
			}
			if text.Len() > 0 || len(w.ToolCalls) == 0 {
				w.Content = new(text.String())
			}
			out = append(out, w)
			continue
		}
		var text strings.Builder
		for _, part := range m.Parts {
			switch part.Type {
			case provider.PartToolResult:
				content := part.Text
				if part.IsError {
					content = "Error: " + content
				}
				out = append(out, wireMessage{Role: "tool", ToolCallID: part.ToolCallID, Content: new(content)})
			case provider.PartText:
				if text.Len() > 0 {
					text.WriteString("\n\n")
				}
				text.WriteString(part.Text)
			}
		}
		images := m.Images()
		switch {
		case len(images) > 0:
			parts := []map[string]any{}
			if text.Len() > 0 {
				parts = append(parts, map[string]any{"type": "text", "text": text.String()})
			}
			for _, img := range images {
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": img.DataURL()}})
			}
			out = append(out, wireMessage{Role: "user", Content: parts})
		case text.Len() > 0:
			out = append(out, wireMessage{Role: "user", Content: new(text.String())})
		}
	}
	return out
}

type chunk struct {
	Choices []struct {
		Delta struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			Reasoning        *string `json:"reasoning"`
			ToolCalls        []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// retryWithout asks again without an option, when the server refused the request
// that carried it; a request it refuses for another reason keeps its first error.
func (p *Provider) retryWithout(ctx context.Context, body map[string]any, resp *http.Response, err error, drop func(), refused *atomic.Bool) (*http.Response, error) {
	var status *provider.HTTPError
	if !errors.As(err, &status) || (status.Status != http.StatusBadRequest && status.Status != http.StatusUnprocessableEntity) {
		return resp, err
	}
	drop()
	if again, retryErr := p.do(ctx, http.MethodPost, "/chat/completions", body); retryErr == nil {
		refused.Store(true)
		return again, nil
	}
	return resp, err
}

// needsResponses says in plain words where to go when OpenAI refuses a request that only
// its Responses API serves (PRV-011); any other error stays as it is. OpenAI says so in
// words alone, which its documentation does not list. unreasoned is a request that asked
// for no reasoning: a model from GPT-5.4 on that refuses that has no tools on this API.
func (p *Provider) needsResponses(model string, unreasoned bool, err error) error {
	var refused *provider.HTTPError
	if p.preset.Effort != "openai" || !errors.As(err, &refused) || (refused.Status != http.StatusBadRequest && refused.Status != http.StatusNotFound) {
		return err
	}
	said := strings.ToLower(refused.Message)
	named := strings.Contains(said, "v1/responses") || strings.Contains(said, "responses api")
	notChat := openAIReasoning.MatchString(model) && strings.Contains(said, "not a chat model")
	mustReason := unreasoned && strings.Contains(said, "reasoning_effort")
	if !named && !notChat && !mustReason {
		return err
	}
	// OpenAI's own words follow the first colon of what statusError made of them.
	_, own, _ := strings.Cut(refused.Message, ": ")
	return &provider.HTTPError{Status: refused.Status, Message: fmt.Sprintf("%s needs OpenAI's Responses API for this. Add the provider OpenAI (Responses API) in Settings → Providers, with the same key, and choose the model there. OpenAI said: %s", model, own)}
}

type callAcc struct {
	id   string
	name string
	args strings.Builder
}

func (p *Provider) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	msgs := toWire(req.System, req.Messages)
	body := map[string]any{"model": req.Model, "messages": msgs, "stream": true}
	asksUsage := p.preset.StreamUsage && !p.noStreamUsage.Load()
	if asksUsage {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	marks := p.preset.CacheMarks != "" && strings.HasPrefix(req.Model, p.preset.CacheMarks) && !p.noCacheMarks.Load()
	if marks {
		markCache(msgs)
	}
	switch {
	case p.preset.OutputLimit > 0:
		body["max_completion_tokens"] = cmp.Or(req.MaxTokens, p.preset.OutputLimit)
	case req.MaxTokens > 0 && p.preset.Effort == "openai":
		// OpenAI's reasoning models refuse the older name; all of its models take this one.
		body["max_completion_tokens"] = req.MaxTokens
	case req.MaxTokens > 0:
		body["max_tokens"] = req.MaxTokens
	}
	effort := provider.UpToHigh(req.Effort)
	if len(req.Tools) > 0 && p.toolsOrReasoning(req.Model) {
		// Said outright to a model that takes it: with nothing said its own default
		// applies, which for most is to reason, and the request is refused.
		effort = ""
		if openAITakesNone.MatchString(req.Model) && !strings.Contains(req.Model, "-pro") {
			effort = "none"
		}
	}
	if effort != "" && p.takesEffort(req.Model) {
		if p.preset.Effort == "openrouter" {
			body["reasoning"] = map[string]any{"effort": effort}
		} else {
			body["reasoning_effort"] = effort
		}
	}
	if len(req.Tools) > 0 {
		tools := make([]wireTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			w := wireTool{Type: "function"}
			w.Function.Name, w.Function.Description, w.Function.Parameters = t.Name, t.Description, t.InputSchema
			tools = append(tools, w)
		}
		body["tools"] = tools
	}
	resp, err := p.do(ctx, http.MethodPost, "/chat/completions", body)
	// Cache marks and usage are each worth one more question, not a session: a server
	// may refuse an option it does not know, and need not name it. If it then takes the
	// request, it was the option, which is not sent again.
	if marks {
		resp, err = p.retryWithout(ctx, body, resp, err, func() { body["messages"] = toWire(req.System, req.Messages) }, &p.noCacheMarks)
	}
	if asksUsage {
		resp, err = p.retryWithout(ctx, body, resp, err, func() { delete(body, "stream_options") }, &p.noStreamUsage)
	}
	if err != nil {
		return nil, p.needsResponses(req.Model, body["reasoning_effort"] == "none", err)
	}
	turn := p.calls.Response()

	return provider.Events(ctx, func(send func(provider.Event) bool) (provider.Event, error) {
		defer resp.Body.Close()
		var text, reasoning strings.Builder
		var calls []*callAcc
		var usage provider.Usage
		finish := ""

		newCall := func(id string) *callAcc {
			if id == "" {
				id = "call_" + turn + strconv.Itoa(len(calls))
			}
			c := &callAcc{id: id}
			calls = append(calls, c)
			return c
		}

		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
		sawDone := false
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			data, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			data = strings.TrimSpace(data)
			if data == "[DONE]" {
				sawDone = true
				break
			}
			var c chunk
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				continue // keep-alives and comments from some servers
			}
			if c.Error != nil {
				return provider.Event{}, errors.New(c.Error.Message)
			}
			if c.Usage != nil {
				usage.InputTokens = c.Usage.PromptTokens
				usage.OutputTokens = c.Usage.CompletionTokens
				if c.Usage.PromptTokensDetails != nil {
					usage.CacheReadTokens = c.Usage.PromptTokensDetails.CachedTokens
					usage.InputTokens -= usage.CacheReadTokens
				}
			}
			if len(c.Choices) == 0 {
				continue
			}
			ch0 := c.Choices[0]
			d := ch0.Delta
			if d.Content != nil && *d.Content != "" {
				text.WriteString(*d.Content)
				if !send(provider.Event{Type: provider.EventTextDelta, Text: *d.Content}) {
					return provider.Event{}, ctx.Err()
				}
			}
			for _, r := range []*string{d.ReasoningContent, d.Reasoning} {
				if r != nil && *r != "" {
					reasoning.WriteString(*r)
					if !send(provider.Event{Type: provider.EventThinkingDelta, Text: *r}) {
						return provider.Event{}, ctx.Err()
					}
					break
				}
			}
			for _, tc := range d.ToolCalls {
				var acc *callAcc
				switch {
				case tc.Index != nil && *tc.Index >= 0 && *tc.Index < len(calls):
					acc = calls[*tc.Index]
					// Some servers send every call as index 0, each complete.
					if tc.ID != "" && acc.id != tc.ID && json.Valid([]byte(acc.args.String())) {
						acc = newCall(tc.ID)
					}
				case tc.Index == nil && len(calls) > 0 && (tc.ID == "" || tc.ID == calls[len(calls)-1].id):
					acc = calls[len(calls)-1]
				default:
					acc = newCall(tc.ID)
				}
				acc.name = cmp.Or(acc.name, tc.Function.Name)
				acc.args.WriteString(tc.Function.Arguments)
			}
			if ch0.FinishReason != nil && *ch0.FinishReason != "" {
				finish = *ch0.FinishReason
			}
		}
		if err := sc.Err(); err != nil {
			return provider.Event{}, err
		}
		if ctx.Err() != nil {
			return provider.Event{}, ctx.Err()
		}
		// Servers differ on [DONE] and on finish_reason, but one with neither just
		// stopped sending.
		if !sawDone && finish == "" {
			return provider.Event{}, provider.ErrStreamEnded
		}

		msg := provider.Message{Role: provider.RoleAssistant}
		if reasoning.Len() > 0 {
			msg.Parts = append(msg.Parts, provider.Part{Type: provider.PartThinking, Text: reasoning.String(), Provider: Type})
		}
		if text.Len() > 0 {
			msg.Parts = append(msg.Parts, provider.Part{Type: provider.PartText, Text: text.String()})
		}
		for _, c := range calls {
			args := c.args.String()
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			msg.Parts = append(msg.Parts, provider.Part{Type: provider.PartToolUse, ToolCallID: c.id, ToolName: c.name, Input: json.RawMessage(args)})
		}
		stop := provider.StopEndTurn
		switch {
		case len(calls) > 0:
			stop = provider.StopToolUse
		case finish == "length":
			stop = provider.StopMaxTokens
		case finish == "content_filter":
			stop = provider.StopRefusal
		}
		return provider.Event{Type: provider.EventDone, Message: &msg, StopReason: stop, Usage: usage}, nil
	}), nil
}
