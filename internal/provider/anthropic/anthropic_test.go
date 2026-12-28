package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// A tool-calling response in the shape the Messages API streams it.
var toolUseStream = []string{
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":120,"output_tokens":1,"cache_read_input_tokens":100,"cache_creation_input_tokens":0}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Need the file."}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-abc"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Reading it."}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"read_file","input":{}}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"go.mod\"}"}}`,
	`{"type":"content_block_stop","index":2}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":42}}`,
	`{"type":"message_stop"}`,
}

func sse(w http.ResponseWriter, events []string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		var head struct{ Type string }
		json.Unmarshal([]byte(e), &head)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", head.Type, e)
	}
}

func TestStreamToolUse(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		sse(w, toolUseStream)
	}))
	defer srv.Close()

	p := New(Options{ID: "a", BaseURL: srv.URL, APIKey: "test-key"})
	req := provider.ChatRequest{
		Model:    "claude-opus-5-5",
		System:   "sys",
		Effort:   "high",
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
		Tools: []provider.ToolSpec{{Name: "read_file", Description: "Read", InputSchema: map[string]any{
			"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"},
		}}},
	}
	ch, err := p.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var types []provider.EventType
	var done provider.Event
	var reported []provider.Usage
	for ev := range ch {
		types = append(types, ev.Type)
		if ev.Type == provider.EventUsage {
			reported = append(reported, ev.Usage)
		}
		if ev.Type == provider.EventDone {
			done = ev
		}
		if ev.Type == provider.EventError {
			t.Fatal(ev.Err)
		}
	}
	want := "usage,thinking_delta,text_delta,usage,done"
	if got := joinTypes(types); got != want {
		t.Errorf("events = %s\nwant      %s", got, want)
	}
	// The input comes with message_start, the output with message_delta (PRV-008).
	if len(reported) != 2 || reported[0].InputTokens != 120 || reported[0].CacheReadTokens != 100 || reported[1] != done.Usage {
		t.Errorf("reported usage = %+v, final %+v", reported, done.Usage)
	}
	if done.StopReason != provider.StopToolUse {
		t.Errorf("stop = %s", done.StopReason)
	}
	if done.Usage.InputTokens != 120 || done.Usage.OutputTokens != 42 || done.Usage.CacheReadTokens != 100 {
		t.Errorf("usage = %+v", done.Usage)
	}
	calls := done.Message.ToolCalls()
	if len(calls) != 1 || calls[0].ToolCallID != "toolu_1" || string(calls[0].Input) != `{"path":"go.mod"}` {
		t.Fatalf("tool calls = %+v", calls)
	}

	// The request carried adaptive thinking, effort, eager tool streaming
	// and the system prompt.
	b := bodies[0]
	// PRV-009: automatic prompt caching marks the request, so the system
	// prompt, tools and the conversation so far are read from the cache on
	// the next call.
	if cc, _ := b["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Errorf("cache_control = %v", b["cache_control"])
	}
	if th, _ := b["thinking"].(map[string]any); th["type"] != "adaptive" || th["display"] != "summarized" {
		t.Errorf("thinking = %v", b["thinking"])
	}
	if oc, _ := b["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Errorf("output_config = %v", b["output_config"])
	}
	tool := b["tools"].([]any)[0].(map[string]any)
	if tool["eager_input_streaming"] != true {
		t.Errorf("tool = %v", tool)
	}

	// Sending the assistant message back keeps the thinking signature.
	req.Messages = append(req.Messages, *done.Message, provider.Message{Role: provider.RoleUser, Parts: []provider.Part{
		{Type: provider.PartToolResult, ToolCallID: "toolu_1", Text: "module x"},
	}})
	ch, _ = p.Stream(context.Background(), req)
	for range ch {
	}
	msgs := bodies[1]["messages"].([]any)
	asst := msgs[1].(map[string]any)["content"].([]any)
	th := asst[0].(map[string]any)
	if th["type"] != "thinking" || th["signature"] != "sig-abc" || th["thinking"] != "Need the file." {
		t.Errorf("thinking block sent back = %v", th)
	}
	if tu := asst[2].(map[string]any); tu["type"] != "tool_use" || tu["id"] != "toolu_1" {
		t.Errorf("tool_use sent back = %v", tu)
	}
	if tr := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any); tr["type"] != "tool_result" || tr["tool_use_id"] != "toolu_1" {
		t.Errorf("tool_result = %v", tr)
	}
}

func TestOtherProvidersThinkingIsDropped(t *testing.T) {
	msgs := toParams([]provider.Message{{Role: provider.RoleAssistant, Parts: []provider.Part{
		{Type: provider.PartThinking, Text: "x", Provider: "openai_compat"},
		{Type: provider.PartText, Text: "answer"},
	}}})
	b, _ := json.Marshal(msgs)
	if strings.Contains(string(b), "thinking") {
		t.Errorf("foreign thinking sent: %s", b)
	}
}

// The app's environment adds nothing to a request: not ANTHROPIC_BASE_URL's address
// for a provider with none set, nor ANTHROPIC_AUTH_TOKEN or ANTHROPIC_CUSTOM_HEADERS.
func TestEnvironmentIsNotUsed(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "http://elsewhere.invalid")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "from-the-shell")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Planted: yes")
	var got *http.Request
	defer func(was http.RoundTripper) { http.DefaultTransport = was }(http.DefaultTransport)
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		got = r
		return nil, io.ErrUnexpectedEOF
	})
	New(Options{APIKey: "the-key"}).ListModels(context.Background())
	switch {
	case got == nil:
		t.Fatal("no request")
	case got.URL.Host != "api.anthropic.com":
		t.Errorf("sent to %s", got.URL.Host)
	case got.Header.Get("Authorization") != "" || got.Header.Get("X-Planted") != "":
		t.Errorf("headers from the environment: %v", got.Header)
	case got.Header.Get("X-Api-Key") != "the-key":
		t.Errorf("the configured key is not sent: %v", got.Header)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadableErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	}))
	defer srv.Close()
	p := New(Options{BaseURL: srv.URL, APIKey: "wrong"})
	_, err := p.ListModels(context.Background())
	if err == nil || !strings.Contains(err.Error(), "API key") {
		t.Errorf("err = %v", err)
	}
}

func TestModern(t *testing.T) {
	for m, want := range map[string]bool{
		"claude-opus-5-5": true, "claude-sonnet-5-5": true, "claude-haiku-5-5": true, "claude-fable-5-1": true,
		"claude-opus-4-6": true, "claude-sonnet-4-6": true, "claude-haiku-4-5": false, "claude-sonnet-4-5": false,
	} {
		if modern(m) != want {
			t.Errorf("modern(%s) = %v", m, !want)
		}
	}
}

func joinTypes(ts []provider.EventType) string {
	s := make([]string, len(ts))
	for i, t := range ts {
		s[i] = string(t)
	}
	return strings.Join(s, ",")
}

// Review finding: one invalid tool input in history made every later
// request fail to marshal.
func TestInvalidToolInputInHistoryIsSanitized(t *testing.T) {
	p := New(Options{APIKey: "k"})
	params := p.params(provider.ChatRequest{Model: "claude-opus-5-5", Messages: []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Type: provider.PartToolUse, ToolCallID: "t", ToolName: "write_file", Input: json.RawMessage(`{"path":"a","content":"unterminated`)}}},
		{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartToolResult, ToolCallID: "t", Text: "invalid", IsError: true}}},
	}})
	if _, err := json.Marshal(params); err != nil {
		t.Fatalf("request cannot be built: %v", err)
	}
}

// PRV-010: an overload reported inside a stream that began fine is retried
// like a 529.
func TestStreamErrorIsRetried(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, []string{
			`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
		})
	}))
	defer srv.Close()
	ch, err := New(Options{BaseURL: srv.URL, APIKey: "k"}).Stream(context.Background(), provider.ChatRequest{Model: "claude-opus-5-5",
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var last provider.Event
	for ev := range ch {
		last = ev
	}
	if retry, _ := provider.Retryable(last.Err); last.Type != provider.EventError || !retry {
		t.Errorf("overloaded in the stream: %+v", last)
	}
}

// SES-015: a user message's picture goes out in this API's own shape.
func TestImagesInRequests(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ = io.ReadAll(r.Body)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	msg := provider.Message{Role: provider.RoleUser, Parts: []provider.Part{
		{Type: provider.PartText, Text: "what is this?"},
		{Type: provider.PartImage, Image: &provider.Image{Name: "x.png", MediaType: "image/png", Data: []byte("PNGDATA")}},
	}}
	ch, err := New(Options{BaseURL: srv.URL, APIKey: "k"}).Stream(context.Background(), provider.ChatRequest{Model: "claude-opus-5-5", Messages: []provider.Message{msg}})
	if err == nil {
		for range ch {
		}
	}
	for _, want := range []string{`"type":"image"`, `"media_type":"image/png"`, `"data":"UE5HREFUQQ=="`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("request lacks %s:\n%s", want, body)
		}
	}
}

// MCP-002: an MCP tool's schema comes from json.Unmarshal, so its
// required list is a []any, and it may use any JSON Schema keyword. All of
// it reaches the model, not only the properties.
func TestWholeToolSchemaIsSent(t *testing.T) {
	const raw = `{"type":"object","properties":{"item":{"$ref":"#/$defs/item"}},"required":["item"],` +
		`"additionalProperties":false,"$defs":{"item":{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}}}`
	var schema map[string]any
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		t.Fatal(err)
	}
	p := New(Options{APIKey: "k"})
	params := p.params(provider.ChatRequest{Model: "claude-opus-5-5",
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
		Tools:    []provider.ToolSpec{{Name: "mcp__db__put", Description: "Put", InputSchema: schema}},
	})
	body, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Tools []struct {
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	json.Unmarshal(body, &sent)
	if len(sent.Tools) != 1 {
		t.Fatalf("tools = %s", body)
	}
	var got, want any
	json.Unmarshal(sent.Tools[0].InputSchema, &got)
	json.Unmarshal([]byte(raw), &want)
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Errorf("input_schema = %s\nwant           %s", sent.Tools[0].InputSchema, raw)
	}

	// A built-in tool's schema goes out as before.
	params = p.params(provider.ChatRequest{Model: "claude-opus-5-5",
		Tools: []provider.ToolSpec{{Name: "read_file", InputSchema: map[string]any{
			"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"},
		}}},
	})
	body, _ = json.Marshal(params)
	if !strings.Contains(string(body), `"input_schema":{"properties":{"path":{"type":"string"}},"required":["path"],"type":"object"}`) {
		t.Errorf("built-in schema changed: %s", body)
	}
}

// HRN-013: a request that may not call tools still offers them, with
// tool_choice none, so a history of tool calls stays valid.
func TestNoToolCalls(t *testing.T) {
	p := New(Options{APIKey: "k"})
	req := provider.ChatRequest{Model: "claude-opus-5-5", Tools: []provider.ToolSpec{{Name: "read_file", InputSchema: map[string]any{"type": "object"}}}}
	for _, no := range []bool{false, true} {
		req.NoToolCalls = no
		body, _ := json.Marshal(p.params(req))
		if got := strings.Contains(string(body), `"tool_choice":{"type":"none"}`); got != no || !strings.Contains(string(body), `"tools":[`) {
			t.Errorf("NoToolCalls %v: %s", no, body)
		}
	}
}
