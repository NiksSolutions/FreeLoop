package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// fake serves the endpoints the adapter uses, in the shapes Ollama 0.12+
// returns them.
func fake(t *testing.T, chat []string, sent *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"qwen3:8b","model":"qwen3:8b"},{"name":"llama3.2:3b","model":"llama3.2:3b"}]}`)
		case "/api/show":
			var b struct{ Model string }
			json.NewDecoder(r.Body).Decode(&b)
			switch b.Model {
			case "qwen3:8b":
				io.WriteString(w, `{"capabilities":["completion","tools","thinking"],"model_info":{"qwen3.context_length":40960}}`)
			case "gemma:2b":
				io.WriteString(w, `{"capabilities":["completion"],"model_info":{"gemma.context_length":8192}}`)
			case "old":
				io.WriteString(w, `{"model_info":{}}`)
			default:
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"error":"model 'nope' not found"}`)
			}
		case "/api/chat":
			if sent != nil {
				json.NewDecoder(r.Body).Decode(sent)
			}
			for _, line := range chat {
				io.WriteString(w, line+"\n")
			}
		}
	}))
}

func TestListAndDescribe(t *testing.T) {
	srv := fake(t, nil, nil)
	defer srv.Close()
	p := New(Options{BaseURL: srv.URL})
	ctx := context.Background()

	models, err := p.ListModels(ctx)
	if err != nil || len(models) != 2 || models[0].ID != "llama3.2:3b" {
		t.Fatalf("models = %+v, %v", models, err)
	}
	if c := p.Capabilities("qwen3:8b"); c.Source != provider.CapsUnknown {
		t.Errorf("caps before Describe = %+v", c)
	}
	c, err := p.Describe(ctx, "qwen3:8b")
	if err != nil || !c.Tools || !c.Reasoning || c.ContextWindow != DefaultWindow || c.Source != provider.CapsReported {
		t.Errorf("qwen3 = %+v, %v", c, err)
	}
	if c, _ := p.Describe(ctx, "gemma:2b"); c.Tools || c.Source != provider.CapsReported {
		t.Errorf("gemma = %+v", c)
	}
	if c, _ := p.Describe(ctx, "old"); c.Source != provider.CapsUnknown {
		t.Errorf("old server without capabilities = %+v", c)
	}
	if _, err := p.Describe(ctx, "nope"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("unknown model err = %v", err)
	}
	if p.Capabilities("qwen3:8b").ContextWindow != DefaultWindow {
		t.Error("Describe result not cached")
	}
}

func TestChatWithToolCallsAndThinking(t *testing.T) {
	var sent map[string]any
	srv := fake(t, []string{
		`{"message":{"role":"assistant","content":"","thinking":"I should read it."},"done":false}`,
		`{"message":{"role":"assistant","content":"Reading."},"done":false}`,
		`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"go.mod"}}},{"function":{"index":1,"name":"list_dir","arguments":{}}}]},"done":false}`,
		`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":321,"eval_count":45}`,
	}, &sent)
	defer srv.Close()
	p := New(Options{BaseURL: srv.URL})
	p.Describe(context.Background(), "qwen3:8b")

	ch, err := p.Stream(context.Background(), provider.ChatRequest{
		Model:  "qwen3:8b",
		System: "sys",
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Type: provider.PartToolUse, ToolCallID: "c9", ToolName: "grep", Input: json.RawMessage(`{"pattern":"x"}`)}}},
			{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartToolResult, ToolCallID: "c9", Text: "no matches"}}},
		},
		Tools: []provider.ToolSpec{{Name: "read_file", InputSchema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var done provider.Event
	var types []string
	for ev := range ch {
		types = append(types, string(ev.Type))
		if ev.Type == provider.EventError {
			t.Fatal(ev.Err)
		}
		if ev.Type == provider.EventDone {
			done = ev
		}
	}
	if got := strings.Join(types, ","); got != "thinking_delta,text_delta,tool_call_start,tool_call_start,done" {
		t.Errorf("events = %s", got)
	}
	calls := done.Message.ToolCalls()
	if len(calls) != 2 || calls[0].ToolCallID == calls[1].ToolCallID || string(calls[0].Input) != `{"path":"go.mod"}` {
		t.Fatalf("calls = %+v", calls)
	}
	if done.StopReason != provider.StopToolUse || done.Usage.InputTokens != 321 || done.Usage.OutputTokens != 45 {
		t.Errorf("stop = %s usage = %+v", done.StopReason, done.Usage)
	}
	if sent["think"] != true {
		t.Error("think not requested for a thinking model")
	}
	msgs := sent["messages"].([]any)
	if tool := msgs[3].(map[string]any); tool["role"] != "tool" || tool["tool_name"] != "grep" {
		t.Errorf("tool result message = %v", tool)
	}
	if call := msgs[2].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any); call["arguments"].(map[string]any)["pattern"] != "x" {
		t.Errorf("tool call arguments not sent as an object: %v", call)
	}
}

func TestChatError(t *testing.T) {
	srv := fake(t, []string{`{"error":"model requires more system memory"}`}, nil)
	defer srv.Close()
	ch, _ := New(Options{BaseURL: srv.URL}).Stream(context.Background(), provider.ChatRequest{Model: "big"})
	var err error
	for ev := range ch {
		if ev.Type == provider.EventError {
			err = ev.Err
		}
	}
	if err == nil || !strings.Contains(err.Error(), "memory") {
		t.Errorf("err = %v", err)
	}
	_, err = New(Options{BaseURL: "http://127.0.0.1:1"}).ListModels(context.Background())
	if err == nil || !strings.Contains(err.Error(), "is it running") {
		t.Errorf("connection refused err = %v", err)
	}
}

// PRV-010: a stream that closes before Ollama says it is done is the
// error the harness retries, as with the other providers.
func TestEarlyStreamEndIsRetried(t *testing.T) {
	srv := fake(t, []string{`{"message":{"role":"assistant","content":"Half"},"done":false}`}, nil)
	defer srv.Close()
	ch, _ := New(Options{BaseURL: srv.URL}).Stream(context.Background(), provider.ChatRequest{Model: "qwen3:8b"})
	var err error
	for ev := range ch {
		if ev.Type == provider.EventError {
			err = ev.Err
		}
	}
	if retry, _ := provider.Retryable(err); !errors.Is(err, provider.ErrStreamEnded) || !retry {
		t.Errorf("err = %v, retryable %v", err, retry)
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
	ch, err := New(Options{BaseURL: srv.URL}).Stream(context.Background(), provider.ChatRequest{Model: "m", Messages: []provider.Message{msg}})
	if err == nil {
		for range ch {
		}
	}
	for _, want := range []string{`"images":["UE5HREFUQQ=="]`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("request lacks %s:\n%s", want, body)
		}
	}
}

// PRV-006: a made-up call ID carries a random part, so a provider made after a restart
// does not repeat one already in the session's history.
func TestMadeUpIDsDifferAcrossInstances(t *testing.T) {
	srv := fake(t, []string{
		`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"read_file","arguments":{}}}]},"done":false}`,
		`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}`,
	}, nil)
	defer srv.Close()
	var ids []string
	for range 2 {
		p := New(Options{BaseURL: srv.URL})
		ch, err := p.Stream(context.Background(), provider.ChatRequest{Model: "qwen3:8b", Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}}})
		if err != nil {
			t.Fatal(err)
		}
		for ev := range ch {
			if ev.Type == provider.EventDone {
				ids = append(ids, ev.Message.ToolCalls()[0].ToolCallID)
			}
		}
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Errorf("ids = %v", ids)
	}
}

// Issue 112: Ollama sends nothing while it loads a model, so a chat has
// provider.LoadTimeout for its first byte. A server that accepts the request and
// stays silent, or goes quiet after a first line, ends the call with the stall
// error the harness retries; one that answers after a load within the allowance
// works.
func TestASilentServerStalls(t *testing.T) {
	defer func(s, l time.Duration) { provider.StallTimeout, provider.LoadTimeout = s, l }(provider.StallTimeout, provider.LoadTimeout)
	provider.StallTimeout, provider.LoadTimeout = 50*time.Millisecond, 500*time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":40960}}`)
			return
		}
		var b struct{ Model string }
		json.NewDecoder(r.Body).Decode(&b)
		switch b.Model {
		case "silent":
			<-release
			return
		case "half":
			io.WriteString(w, `{"message":{"role":"assistant","content":"Half"},"done":false}`+"\n")
			w.(http.Flusher).Flush()
			<-release
			return
		}
		// Loading, for longer than StallTimeout.
		time.Sleep(200 * time.Millisecond)
		io.WriteString(w, `{"message":{"role":"assistant","content":"Loaded."},"done":false}`+"\n")
		io.WriteString(w, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}`+"\n")
	}))
	defer srv.Close()
	defer close(release)
	p := New(Options{BaseURL: srv.URL})
	chat := func(model string) (string, error) {
		ch, err := p.Stream(context.Background(), provider.ChatRequest{Model: model})
		if err != nil {
			return "", err
		}
		var text strings.Builder
		for ev := range ch {
			switch ev.Type {
			case provider.EventTextDelta:
				text.WriteString(ev.Text)
			case provider.EventError:
				return text.String(), ev.Err
			}
		}
		return text.String(), nil
	}

	start := time.Now()
	_, err := chat("silent")
	if retry, _ := provider.Retryable(err); !errors.Is(err, provider.ErrStalled) || !retry {
		t.Fatalf("a silent server: %v, retryable %v", err, retry)
	}
	if took := time.Since(start); took < provider.LoadTimeout {
		t.Errorf("a silent server was given up on after %s, before the load allowance", took)
	}
	if !strings.Contains(err.Error(), "Ollama at "+srv.URL) {
		t.Errorf("the error does not say which server: %v", err)
	}
	if text, err := chat("half"); !errors.Is(err, provider.ErrStalled) || text != "Half" {
		t.Errorf("quiet after a line: %q, %v", text, err)
	}
	if text, err := chat("qwen3:8b"); err != nil || text != "Loaded." {
		t.Errorf("a load within the allowance: %q, %v", text, err)
	}
}

// Issue 112: Ollama runs a model with a context of its own choosing, 4096 tokens
// or one by the GPU's memory, unless a request sets options.num_ctx; so every chat
// sends the window the session fits its conversation to: the user's limit, else the
// model's num_ctx from its Modelfile, else the model's own length up to DefaultWindow,
// so a long one does not take more memory than the computer has. The number is the
// same on every request for a model, since Ollama reloads a model whose num_ctx
// changes, and a model with no known window gets none.
func TestChatsSendTheWindow(t *testing.T) {
	var mu sync.Mutex
	sent := map[string][]map[string]any{}
	shown := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		model, _ := b["model"].(string)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/show":
			shown[model]++
			switch model {
			case "qwen3:8b":
				io.WriteString(w, `{"capabilities":["completion","tools","thinking"],"model_info":{"qwen3.context_length":40960}}`)
			case "mine":
				io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"llama.context_length":131072},"parameters":"num_ctx                        16384\nstop                           \"<|eot_id|>\""}`)
			case "too-big":
				io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"llama.context_length":8192},"parameters":"num_ctx 32768"}`)
			case "made-long":
				io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"llama.context_length":131072},"parameters":"num_ctx 65536"}`)
			case "gemma":
				io.WriteString(w, `{"capabilities":["completion"],"model_info":{"gemma.context_length":8192}}`)
			default:
				io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{}}`)
			}
		case "/api/chat":
			sent[model] = append(sent[model], b)
			io.WriteString(w, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}`+"\n")
		}
	}))
	defer srv.Close()
	p := New(Options{BaseURL: srv.URL, ContextLimits: map[string]int{"limited": 12000}})
	ctx := context.Background()
	if c, _ := p.Describe(ctx, "mine"); c.ContextWindow != 16384 {
		t.Errorf("a Modelfile's num_ctx reported as %d", c.ContextWindow)
	}
	if c, _ := p.Describe(ctx, "too-big"); c.ContextWindow != 8192 {
		t.Errorf("a num_ctx above the model's length reported as %d", c.ContextWindow)
	}
	// A Modelfile's choice holds above the default; a short model keeps its own length.
	if c, _ := p.Describe(ctx, "made-long"); c.ContextWindow != 65536 {
		t.Errorf("a Modelfile's num_ctx above the default reported as %d", c.ContextWindow)
	}
	if c, _ := p.Describe(ctx, "gemma"); c.ContextWindow != 8192 {
		t.Errorf("a model shorter than the default reported as %d", c.ContextWindow)
	}
	for _, model := range []string{"qwen3:8b", "qwen3:8b", "mine", "limited", "unknown"} {
		ch, err := p.Stream(ctx, provider.ChatRequest{Model: model, MaxTokens: 100})
		if err != nil {
			t.Fatal(err)
		}
		for range ch {
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for model, want := range map[string]any{"qwen3:8b": float64(DefaultWindow), "mine": float64(16384), "limited": float64(12000), "unknown": nil} {
		if len(sent[model]) == 0 {
			t.Errorf("%s: no chat sent", model)
		}
		for _, b := range sent[model] {
			opts, _ := b["options"].(map[string]any)
			if opts["num_ctx"] != want || opts["num_predict"] != float64(100) {
				t.Errorf("%s: options = %v, want num_ctx %v", model, opts, want)
			}
		}
	}
	if len(sent["qwen3:8b"]) != 2 || shown["qwen3:8b"] != 1 {
		t.Errorf("qwen3:8b chatted %d times, described %d times", len(sent["qwen3:8b"]), shown["qwen3:8b"])
	}
	// Described on its first chat, it thinks as after a Describe.
	if sent["qwen3:8b"][0]["think"] != true {
		t.Error("a model described on its first chat did not think")
	}
}
