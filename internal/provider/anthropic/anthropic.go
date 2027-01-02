// Package anthropic adapts the Anthropic Messages API to provider.Provider.
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// DefaultBaseURL is the Anthropic API.
const DefaultBaseURL = "https://api.anthropic.com"

// DefaultModel is offered when the user has not picked one.
const DefaultModel = "claude-opus-5-5"

// Options configures New.
type Options struct {
	ID      string
	BaseURL string
	APIKey  string
	Headers map[string]string
}

// Provider talks to one Anthropic endpoint.
type Provider struct {
	id     string
	client sdk.Client
	// dropsThinking has the models that refused a conversation over its earlier thinking
	// and took it with dropMismatched, which goes with their requests from then on.
	dropsThinking sync.Map
}

// New returns a provider for opts.
func New(opts Options) *Provider {
	// The harness retries with its own backoff and tells the user
	// (PRV-010); the SDK's retries would stack under it. Only what is configured
	// here is sent, and only where it says: the SDK would otherwise take an
	// address, a bearer token, headers or a profile from the app's environment and
	// the vendor's own files (HRN-008, SEC-004).
	ro := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(opts.APIKey), option.WithMaxRetries(0)}
	if opts.BaseURL != "" {
		ro = append(ro, option.WithBaseURL(opts.BaseURL))
	}
	for k, v := range opts.Headers {
		ro = append(ro, option.WithHeader(k, v))
	}
	ro = append(ro, option.WithHTTPClient(provider.KeyClient()))
	return &Provider{id: opts.ID, client: sdk.NewClient(ro...)}
}

func (p *Provider) ID() string { return p.id }

func (p *Provider) ListModels(ctx context.Context) ([]provider.ModelInfo, error) {
	var out []provider.ModelInfo
	iter := p.client.Models.ListAutoPaging(ctx, sdk.ModelListParams{})
	for iter.Next() {
		m := iter.Current()
		out = append(out, provider.ModelInfo{ID: m.ID, DisplayName: m.DisplayName})
	}
	if err := iter.Err(); err != nil {
		return nil, describe(err)
	}
	return out, nil
}

// modern reports whether a model takes adaptive thinking and effort: the
// 4.6 generation and later.
func modern(model string) bool {
	for _, p := range []string{"claude-opus-4-6", "claude-sonnet-4-6", "claude-opus-4-7", "claude-opus-4-8"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	for _, family := range []string{"claude-opus-", "claude-sonnet-", "claude-haiku-", "claude-fable-", "claude-mythos-"} {
		if v, ok := strings.CutPrefix(model, family); ok && len(v) > 0 && v[0] >= '5' && v[0] <= '9' {
			return true
		}
	}
	return false
}

func (p *Provider) Capabilities(model string) provider.ModelCaps {
	if modern(model) {
		return provider.ModelCaps{Source: provider.CapsStatic, Tools: true, Reasoning: true, Effort: true, ContextWindow: 1_000_000}
	}
	return provider.ModelCaps{Source: provider.CapsStatic, Tools: true, ContextWindow: 200_000}
}

// opaqueThinking is what a thinking part carries back to this provider.
type opaqueThinking struct {
	Signature string `json:"signature,omitempty"`
	Redacted  string `json:"redacted,omitempty"`
}

func (p *Provider) params(req provider.ChatRequest) sdk.MessageNewParams {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 64_000
	}
	params := sdk.MessageNewParams{
		Model:     req.Model,
		MaxTokens: int64(maxTokens),
		Messages:  toParams(req.Messages),
		// Automatic prompt caching on the last cacheable block.
		CacheControl: sdk.NewCacheControlEphemeralParam(),
	}
	if req.System != "" {
		params.System = []sdk.TextBlockParam{{Text: req.System}}
	}
	for _, t := range req.Tools {
		tool := sdk.ToolParam{
			Name:        t.Name,
			Description: sdk.String(t.Description),
			InputSchema: inputSchema(t.InputSchema),
			// Arguments stream as generated; the harness validates them
			// before running anything.
			EagerInputStreaming: sdk.Bool(true),
		}
		params.Tools = append(params.Tools, sdk.ToolUnionParam{OfTool: &tool})
	}
	if req.NoToolCalls && len(params.Tools) > 0 {
		params.ToolChoice = sdk.ToolChoiceUnionParam{OfNone: &sdk.ToolChoiceNoneParam{}}
	}
	if modern(req.Model) {
		adaptive := sdk.ThinkingConfigAdaptiveParam{Display: sdk.ThinkingConfigAdaptiveDisplaySummarized}
		params.Thinking = sdk.ThinkingConfigParamUnion{OfAdaptive: &adaptive}
		if req.Effort != "" {
			params.OutputConfig = sdk.OutputConfigParam{Effort: sdk.OutputConfigEffort(req.Effort)}
		}
	}
	return params
}

// inputSchema sends a tool's whole JSON Schema (MCP-002). The SDK types
// only properties and required; every other keyword ($defs,
// additionalProperties, oneOf...) goes as an extra field. An MCP schema
// comes from json.Unmarshal, so its required list is a []any.
func inputSchema(schema map[string]any) sdk.ToolInputSchemaParam {
	out := sdk.ToolInputSchemaParam{Properties: schema["properties"]}
	switch req := schema["required"].(type) {
	case []string:
		out.Required = req
	case []any:
		for _, r := range req {
			if s, ok := r.(string); ok {
				out.Required = append(out.Required, s)
			}
		}
	}
	for k, v := range schema {
		switch k {
		case "properties", "required", "type": // type is always "object"
			continue
		}
		if out.ExtraFields == nil {
			out.ExtraFields = map[string]any{}
		}
		out.ExtraFields[k] = v
	}
	return out
}

// toParams converts neutral history to API messages. Thinking parts from
// another provider are dropped; this provider's are sent back unchanged.
func toParams(msgs []provider.Message) []sdk.MessageParam {
	out := make([]sdk.MessageParam, 0, len(msgs))
	for _, m := range msgs {
		var blocks []sdk.ContentBlockParamUnion
		for _, part := range m.Parts {
			switch part.Type {
			case provider.PartText:
				if part.Text != "" {
					blocks = append(blocks, sdk.NewTextBlock(part.Text))
				}
			case provider.PartThinking:
				if part.Provider != provider.TypeAnthropic {
					continue
				}
				var o opaqueThinking
				json.Unmarshal(part.Opaque, &o)
				if o.Redacted != "" {
					blocks = append(blocks, sdk.NewRedactedThinkingBlock(o.Redacted))
				} else {
					blocks = append(blocks, sdk.NewThinkingBlock(o.Signature, part.Text))
				}
			case provider.PartToolUse:
				input := json.RawMessage(part.Input)
				if !json.Valid(input) {
					input = json.RawMessage(`{}`) // a cut-off call must not break every later request
				}
				blocks = append(blocks, sdk.NewToolUseBlock(part.ToolCallID, input, part.ToolName))
			case provider.PartToolResult:
				blocks = append(blocks, sdk.NewToolResultBlock(part.ToolCallID, part.Text, part.IsError))
			case provider.PartImage:
				if part.Image != nil && len(part.Image.Data) > 0 {
					blocks = append(blocks, sdk.NewImageBlockBase64(part.Image.MediaType, part.Image.Base64()))
				}
			}
		}
		if len(blocks) == 0 {
			continue
		}
		if m.Role == provider.RoleAssistant {
			out = append(out, sdk.NewAssistantMessage(blocks...))
		} else {
			out = append(out, sdk.NewUserMessage(blocks...))
		}
	}
	return out
}

// boundElsewhere is what the API says of a thinking block that comes back after the system
// prompt, the tools or a message before it changed. The rest of that answer varies.
const boundElsewhere = "bound to a different conversation"

// dropMismatched asks the API to drop such a block rather than refuse the request. It is a
// beta, whose header joins one the user configured, and goes only with adaptive thinking,
// which every model that refuses so takes, also one under a name modern does not know:
// https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks
var dropMismatched = []option.RequestOption{
	option.WithHeaderAdd("anthropic-beta", "thinking-binding-controls-2026-08-01"),
	option.WithJSONSet("thinking.type", "adaptive"),
	option.WithJSONSet("thinking.block_binding.prefix_mismatch_behavior", "drop_block"),
}

// refusal is what the API said of a request it refused as invalid, or "" when it did not.
func refusal(err error) string {
	var apiErr *sdk.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		return ""
	}
	return apiErr.Error()
}

func (p *Provider) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	params := p.params(req)
	var opts []option.RequestOption
	if _, drops := p.dropsThinking.Load(req.Model); drops {
		opts = dropMismatched
	}
	stream := p.client.Messages.NewStreaming(ctx, params, opts...)
	// The mode, a folder's instructions and a compaction each change the system prompt or
	// the tools of a conversation, and some models then refuse every request that sends
	// their earlier thinking back (PRV-010). Such a request is asked once more, without the
	// thinking that no longer matches. Not before it is refused: an older model, or an
	// endpoint that only follows this API, need not know the setting, and a model that
	// lets the request pass keeps its thinking.
	if len(opts) == 0 && strings.Contains(refusal(stream.Err()), boundElsewhere) {
		again := p.client.Messages.NewStreaming(ctx, params, dropMismatched...)
		switch err := again.Err(); {
		case err == nil:
			p.dropsThinking.Store(req.Model, true)
			stream = again
		case refusal(err) == "", errors.Is(describe(err), provider.ErrContextOverflow):
			// A failure that passes, or a conversation too long, which the harness handles;
			// where the setting itself is refused, the first answer says what is wrong.
			stream = again
		}
	}
	return provider.Events(ctx, func(send func(provider.Event) bool) (provider.Event, error) {
		defer stream.Close()
		var msg sdk.Message
		var usage provider.Usage
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				return provider.Event{}, err
			}
			var out provider.Event
			switch e := ev.AsAny().(type) {
			case sdk.MessageStartEvent, sdk.MessageDeltaEvent:
				// The input counts come with message_start and the output count with
				// message_delta; a stream cut off after either has spent them.
				usage = provider.Usage{
					InputTokens:      msg.Usage.InputTokens,
					OutputTokens:     msg.Usage.OutputTokens,
					CacheReadTokens:  msg.Usage.CacheReadInputTokens,
					CacheWriteTokens: msg.Usage.CacheCreationInputTokens,
				}
				out = provider.Event{Type: provider.EventUsage, Usage: usage}
			case sdk.ContentBlockDeltaEvent:
				switch d := e.Delta.AsAny().(type) {
				case sdk.TextDelta:
					out = provider.Event{Type: provider.EventTextDelta, Text: d.Text}
				case sdk.ThinkingDelta:
					out = provider.Event{Type: provider.EventThinkingDelta, Text: d.Thinking}
				}
			}
			if out.Type != "" && !send(out) {
				return provider.Event{}, ctx.Err()
			}
		}
		if err := stream.Err(); err != nil {
			return provider.Event{}, describe(err)
		}
		// Only message_delta sets this, so a stream cut cleanly before it has no reply
		// to trust, and possibly a tool call with empty arguments.
		if msg.StopReason == "" {
			return provider.Event{}, provider.ErrStreamEnded
		}
		final := fromMessage(msg)
		return provider.Event{Type: provider.EventDone, Message: &final, StopReason: provider.StopReason(msg.StopReason), Usage: usage}, nil
	}), nil
}

// fromMessage converts an accumulated response to a neutral message.
func fromMessage(msg sdk.Message) provider.Message {
	out := provider.Message{Role: provider.RoleAssistant}
	for _, block := range msg.Content {
		switch b := block.AsAny().(type) {
		case sdk.TextBlock:
			out.Parts = append(out.Parts, provider.Part{Type: provider.PartText, Text: b.Text})
		case sdk.ThinkingBlock:
			o, _ := json.Marshal(opaqueThinking{Signature: b.Signature})
			out.Parts = append(out.Parts, provider.Part{Type: provider.PartThinking, Text: b.Thinking, Opaque: o, Provider: provider.TypeAnthropic})
		case sdk.RedactedThinkingBlock:
			o, _ := json.Marshal(opaqueThinking{Redacted: b.Data})
			out.Parts = append(out.Parts, provider.Part{Type: provider.PartThinking, Opaque: o, Provider: provider.TypeAnthropic})
		case sdk.ToolUseBlock:
			out.Parts = append(out.Parts, provider.Part{
				Type: provider.PartToolUse, ToolCallID: b.ID, ToolName: b.Name,
				Input: json.RawMessage(b.JSON.Input.Raw()),
			})
		}
	}
	return out
}

// describe turns an API error into a readable one naming the cause (PRV-002).
func describe(err error) error {
	var apiErr *sdk.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	msg := apiErr.Error()
	if apiErr.StatusCode < 400 {
		// An error event inside a stream that began fine: the status is the
		// stream's 200, the kind is in the event.
		return provider.StreamError("Anthropic", msg, msg)
	}
	return provider.Refused("Anthropic", apiErr.StatusCode, msg, apiErr.Response)
}
