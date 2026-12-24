package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

func openPlain(t *testing.T, dir string) *Engine {
	t.Helper()
	e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestOllamaToolSupportGatesSessions(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/api/show" && strings.Contains(string(b), "qwen3"):
			io.WriteString(w, `{"capabilities":["completion","tools"]}`)
		case r.URL.Path == "/api/show":
			io.WriteString(w, `{"capabilities":["completion"]}`)
		case r.URL.Path == "/api/tags":
			io.WriteString(w, `{"models":[{"model":"qwen3:8b"},{"model":"gemma:2b"}]}`)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	e := openPlain(t, t.TempDir())
	defer e.Close()
	if _, err := e.SaveProvider(SaveProviderRequest{Name: "Ollama", Type: "ollama", BaseURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	models, err := e.TestProvider(ctx, "ollama")
	if err != nil || len(models) != 2 {
		t.Fatalf("models = %v, %v", models, err)
	}
	root := t.TempDir()
	if _, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "ollama", Model: "qwen3:8b"}); err != nil {
		t.Errorf("tool-capable model rejected: %v", err)
	}
	_, err = e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "ollama", Model: "gemma:2b"})
	if err == nil || !strings.Contains(err.Error(), "no tool support") || !strings.Contains(err.Error(), "Use anyway") {
		t.Errorf("model without tools: err = %v", err)
	}
	on := true
	if err := e.SetToolsOverride("ollama", "gemma:2b", &on); err != nil {
		t.Fatal(err)
	}
	if caps, _ := e.ModelCapabilities(ctx, "ollama", "gemma:2b", false); caps.Source != provider.CapsOverride || !caps.Tools {
		t.Errorf("caps after override = %+v", caps)
	}
	if _, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "ollama", Model: "gemma:2b"}); err != nil {
		t.Errorf("override did not make the model selectable: %v", err)
	}
	if err := e.SetToolsOverride("ollama", "gemma:2b", nil); err != nil {
		t.Fatal(err)
	}
	if caps, _ := e.ModelCapabilities(ctx, "ollama", "gemma:2b", false); caps.Source != provider.CapsReported {
		t.Errorf("caps after clearing the override = %+v", caps)
	}
}

func TestLocalModelIsProbedOnceAndCached(t *testing.T) {
	t.Parallel()
	var chats atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			chats.Add(1)
			io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"p","function":{"name":"ping","arguments":"{\"value\":\"ok\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	dir := t.TempDir()
	e := openPlain(t, dir)
	info, err := e.SaveProvider(SaveProviderRequest{Name: "LM Studio", Type: "openai_compat", Preset: "lmstudio", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if caps, _ := e.ModelCapabilities(ctx, info.ID, "qwen", false); caps.Source != provider.CapsUnknown || caps.Tools {
		t.Errorf("caps before probing = %+v", caps)
	}
	if _, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: info.ID, Model: "qwen"}); err != nil {
		t.Fatal(err)
	}
	if chats.Load() != 1 {
		t.Errorf("probe requests = %d, want 1", chats.Load())
	}
	e.Close()
	if b, _ := os.ReadFile(filepath.Join(dir, "capabilities.yaml")); !strings.Contains(string(b), "qwen") {
		t.Errorf("probe not cached: %s", b)
	}

	e = openPlain(t, dir)
	defer e.Close()
	caps, err := e.ModelCapabilities(ctx, info.ID, "qwen", true)
	if err != nil || caps.Source != provider.CapsProbe || !caps.Tools || chats.Load() != 1 {
		t.Errorf("after restart: caps = %+v, %v, probes = %d", caps, err, chats.Load())
	}
}

func TestPresets(t *testing.T) {
	t.Parallel()
	e := openPlain(t, t.TempDir())
	defer e.Close()
	ids := []string{}
	for _, p := range e.ProviderPresets() {
		ids = append(ids, p.ID)
	}
	for _, want := range []string{"anthropic", "openai_responses", "gemini", "ollama", "openai", "openrouter", "lmstudio", "llamacpp", "vllm", "ollama-v1", "snowflake", "custom"} {
		if !strings.Contains(strings.Join(ids, ","), want) {
			t.Errorf("preset %s missing from %v", want, ids)
		}
	}
	if _, err := e.SaveProvider(SaveProviderRequest{Name: "X", Type: "openai_compat", Preset: "custom"}); err == nil {
		t.Error("custom endpoint without a base URL accepted")
	}
	// Snowflake Cortex is on the user's own account, whose address the form shows the
	// shape of and a save needs.
	i := slices.IndexFunc(e.ProviderPresets(), func(p PresetInfo) bool { return p.ID == "snowflake" })
	if sf := e.ProviderPresets()[i]; sf.BaseURL != "" || !strings.Contains(sf.AddressHint, "snowflakecomputing.com") || sf.DefaultModel == "" || !sf.NeedsKey {
		t.Errorf("snowflake preset = %+v", sf)
	}
	if _, err := e.SaveProvider(SaveProviderRequest{Name: "S", Type: "openai_compat", Preset: "snowflake", APIKey: "pat"}); err == nil || !strings.Contains(err.Error(), "account's address") {
		t.Errorf("Snowflake Cortex without an address: %v", err)
	}
	if _, err := e.SaveProvider(SaveProviderRequest{Name: "S", Type: "openai_compat", Preset: "snowflake", APIKey: "pat", BaseURL: "https://myorg-acct.snowflakecomputing.com/api/v2/cortex/v1"}); err != nil {
		t.Error(err)
	}

	// PRV-001: each built-in type's preset has an address for the form to fill in, and
	// a provider saved from it as the form sends it (the preset's address left to the
	// preset, providerForm.ts) is listed with its type and preset.
	for _, id := range []string{"anthropic", "openrouter", "ollama"} {
		i := slices.IndexFunc(e.ProviderPresets(), func(p PresetInfo) bool { return p.ID == id })
		if i < 0 {
			t.Fatalf("no preset %s", id)
		}
		p := e.ProviderPresets()[i]
		if p.BaseURL == "" {
			t.Errorf("the %s preset fills in no address", id)
		}
		preset := ""
		if p.Type == "openai_compat" {
			preset = p.ID
		}
		info, err := e.SaveProvider(SaveProviderRequest{Name: p.Name, Type: p.Type, Preset: preset, APIKey: "test-key-" + id, DefaultModel: p.DefaultModel})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(e.ListProviders(), func(l ProviderInfo) bool {
			return l.ID == info.ID && l.Type == p.Type && l.Preset == preset && l.Name == p.Name
		}) {
			t.Errorf("%s is not listed as saved: %+v", id, e.ListProviders())
		}
	}

	// PRV-012: the native OpenAI and Gemini providers save and build, and
	// know their models' capabilities without a probe.
	for _, c := range []struct{ typ, model string }{{"openai_responses", "gpt-5.5"}, {"gemini", "gemini-3-pro"}} {
		info, err := e.SaveProvider(SaveProviderRequest{Name: c.typ, Type: c.typ, Preset: "ignored", APIKey: "test-key-" + c.typ})
		if err != nil || info.Type != c.typ || info.Preset != "" {
			t.Fatalf("save %s: %+v, %v", c.typ, info, err)
		}
		caps, err := e.ModelCapabilities(context.Background(), info.ID, c.model, false)
		if err != nil || caps.Source != provider.CapsStatic || !caps.Tools || !caps.Effort {
			t.Errorf("%s caps = %+v, %v", c.typ, caps, err)
		}
	}
}

// PRV-002: Test connection with a wrong key or a wrong address fails with a
// readable error that names the provider; with the right ones it lists models.
func TestTestProviderErrorsNameTheProvider(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("X-Api-Key") == "right-anthropic-key":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","type":"model","created_at":"2026-01-01T00:00:00Z"}],"has_more":false}`)
		case r.URL.Path == "/v1/models" && r.Header.Get("X-Api-Key") != "":
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
		case r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer right-router-key":
			io.WriteString(w, `{"data":[{"id":"openai/gpt-5.5"}]}`)
		case r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"message":"No auth credentials found","code":401}}`)
		case r.URL.Path == "/api/tags":
			io.WriteString(w, `{"models":[{"model":"qwen3:8b"}]}`)
		default:
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, "<html><body>Not Found</body></html>")
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	e := openPlain(t, t.TempDir())
	defer e.Close()

	for _, c := range []struct {
		req, right SaveProviderRequest
		want       string
	}{
		// A wrong key.
		{
			req:   SaveProviderRequest{Name: "Anthropic at work", Type: "anthropic", BaseURL: srv.URL, APIKey: "wrong-anthropic-key"},
			right: SaveProviderRequest{APIKey: "right-anthropic-key"},
			want:  "API key",
		},
		{
			req:   SaveProviderRequest{Name: "My OpenRouter", Type: "openai_compat", Preset: "openrouter", BaseURL: srv.URL + "/v1", APIKey: "wrong-router-key"},
			right: SaveProviderRequest{APIKey: "right-router-key"},
			want:  "API key",
		},
		// A wrong address: nothing listening there, or a server that is not the API.
		{
			req:   SaveProviderRequest{Name: "Ollama here", Type: "ollama", BaseURL: "http://127.0.0.1:1"},
			right: SaveProviderRequest{BaseURL: srv.URL},
			want:  "is it running",
		},
		{
			req:   SaveProviderRequest{Name: "Anthropic typo", Type: "anthropic", BaseURL: srv.URL + "/wrong", APIKey: "right-anthropic-key"},
			right: SaveProviderRequest{BaseURL: srv.URL},
			want:  "check the base URL",
		},
		{
			req:   SaveProviderRequest{Name: "Ollama typo", Type: "ollama", BaseURL: srv.URL + "/wrong"},
			right: SaveProviderRequest{BaseURL: srv.URL},
			want:  "404",
		},
		{
			req:   SaveProviderRequest{Name: "Router typo", Type: "openai_compat", Preset: "openrouter", BaseURL: srv.URL + "/wrong", APIKey: "right-router-key"},
			right: SaveProviderRequest{BaseURL: srv.URL + "/v1"},
			want:  "check the base URL",
		},
	} {
		info, err := e.SaveProvider(c.req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.TestProvider(ctx, info.ID)
		if err == nil || !strings.HasPrefix(err.Error(), c.req.Name+": ") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v", c.req.Name, err)
		} else if strings.ContainsAny(err.Error(), "{<") || c.req.APIKey != "" && strings.Contains(err.Error(), c.req.APIKey) {
			t.Errorf("%s: the error is not readable, or shows the key: %v", c.req.Name, err)
		}
		fixed := c.req
		fixed.ID = info.ID
		fixed.APIKey = cmp.Or(c.right.APIKey, c.req.APIKey)
		fixed.BaseURL = cmp.Or(c.right.BaseURL, c.req.BaseURL)
		if _, err := e.SaveProvider(fixed); err != nil {
			t.Fatal(err)
		}
		if models, err := e.TestProvider(ctx, info.ID); err != nil || len(models) != 1 {
			t.Errorf("%s, fixed: models = %v, %v", c.req.Name, models, err)
		}
	}
}

// PRV-003: a model pulled into Ollama is listed the next time the form asks, at
// once, and a model ID typed by hand runs a session without a restart.
func TestPulledAndTypedModels(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	pulled := []string{`{"model":"qwen3:8b"}`}
	var chatModels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			mu.Lock()
			io.WriteString(w, `{"models":[`+strings.Join(pulled, ",")+`]}`)
			mu.Unlock()
		case "/api/show":
			io.WriteString(w, `{"capabilities":["completion","tools"]}`)
		case "/api/chat":
			var req struct{ Model string }
			json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			chatModels = append(chatModels, req.Model)
			mu.Unlock()
			io.WriteString(w, `{"message":{"role":"assistant","content":"hello"},"done":false}`+"\n")
			io.WriteString(w, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}`+"\n")
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	e := openPlain(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	info, err := e.SaveProvider(SaveProviderRequest{Name: "Ollama", Type: "ollama", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if models, err := e.TestProvider(ctx, info.ID); err != nil || len(models) != 1 {
		t.Fatalf("models = %v, %v", models, err)
	}
	mu.Lock()
	pulled = append(pulled, `{"model":"gemma4:e4b"}`)
	mu.Unlock()
	start := time.Now()
	models, err := e.TestProvider(ctx, info.ID)
	if err != nil || !slices.ContainsFunc(models, func(m provider.ModelInfo) bool { return m.ID == "gemma4:e4b" }) || time.Since(start) > 2*time.Second {
		t.Errorf("after the pull: models = %v, %v, in %s", models, err, time.Since(start))
	}

	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: info.ID, Model: "my-finetune:q4"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "hi")
	waitIdle(t, e, ch, ses.ID)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(chatModels, []string{"my-finetune:q4"}) {
		t.Errorf("chat requests went to %v", chatModels)
	}
}

// Issue 112, GUI-036: Ollama runs a model with the window its session is fitted to:
// the model's own length, and once the user sets a context limit for the model, that
// limit, from a running session's next call.
func TestOllamaRunsAModelWithItsWindow(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var windows []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":40960}}`)
		case "/api/chat":
			var req struct{ Options map[string]any }
			json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			windows = append(windows, req.Options["num_ctx"])
			mu.Unlock()
			io.WriteString(w, `{"message":{"role":"assistant","content":"hello"},"done":false}`+"\n")
			io.WriteString(w, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}`+"\n")
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	e := openPlain(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	info, err := e.SaveProvider(SaveProviderRequest{Name: "Ollama", Type: "ollama", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: info.ID, Model: "qwen3:8b"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "hi")
	waitIdle(t, e, ch, ses.ID)
	if err := e.SetContextLimit(ctx, info.ID, "qwen3:8b", 16000); err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "again")
	waitIdle(t, e, ch, ses.ID)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(windows, []any{float64(32768), float64(16000)}) {
		t.Errorf("the chats asked for windows %v", windows)
	}
}

// PRV-004: one read_file call, streamed as Anthropic, OpenRouter and Ollama each send
// it, leaves the same transcript but for the words and the call's ID.
func TestOneReadFileCallReadsTheSameOnEachProvider(t *testing.T) {
	t.Parallel()
	anthropicStream := func(answered bool) string {
		events := []string{
			`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":120,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Reading it."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"read_file","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"go.mod\"}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":42}}`,
			`{"type":"message_stop"}`,
		}
		if answered {
			events = []string{events[0], events[1],
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"A Go module."}}`,
				events[3],
				`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
				events[9],
			}
		}
		var b strings.Builder
		for _, e := range events {
			var head struct{ Type string }
			json.Unmarshal([]byte(e), &head)
			b.WriteString("event: " + head.Type + "\ndata: " + e + "\n\n")
		}
		return b.String()
	}
	openAIStream := func(answered bool) string {
		chunks := []string{
			`{"choices":[{"delta":{"role":"assistant","content":"Reading it."}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read_file","arguments":""}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":\"go.mod\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		}
		if answered {
			chunks = []string{`{"choices":[{"delta":{"role":"assistant","content":"A Go module."}}]}`, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`}
		}
		chunks = append(chunks, `{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20}}`)
		var b strings.Builder
		for _, c := range chunks {
			b.WriteString("data: " + c + "\n\n")
		}
		return b.String() + "data: [DONE]\n\n"
	}
	ollamaStream := func(answered bool) string {
		if answered {
			return `{"message":{"role":"assistant","content":"A Go module."},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":100,"eval_count":20}` + "\n"
		}
		return `{"message":{"role":"assistant","content":"Reading it."},"done":false}` + "\n" +
			`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"go.mod"}}}]},"done":false}` + "\n" +
			`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":100,"eval_count":20}` + "\n"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		// The second request carries the file the call read.
		answered := strings.Contains(string(b), "module example")
		switch r.URL.Path {
		case "/v1/messages":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, anthropicStream(answered))
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, openAIStream(answered))
		case "/api/chat":
			io.WriteString(w, ollamaStream(answered))
		case "/api/show":
			io.WriteString(w, `{"capabilities":["completion","tools"]}`)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	e := openPlain(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()

	// shape is a transcript with the words, IDs and times left out: each event's type,
	// a run of chunks as one, and what the call did.
	shape := func(sid string) []string {
		evs, _ := e.Events(ctx, sid, 0, 0)
		var out []string
		for _, ev := range evs {
			var d struct {
				Tool, Kind, Title, Status, StopReason string
				RawInput                              json.RawMessage
				Content                               []struct{ Type, Text string }
			}
			json.Unmarshal(ev.Data, &d)
			line := string(ev.Type)
			switch ev.Type {
			case event.UsageUpdate, event.HistoryMessage:
				continue
			case event.ToolCall:
				line += fmt.Sprintf(" %s %s %q %s", d.Tool, d.Kind, d.Title, d.RawInput)
			case event.ToolCallUpdate:
				line += " " + d.Status
				for _, c := range d.Content {
					line += " " + c.Type + " " + c.Text
				}
			case event.TurnEnded:
				line += " " + d.StopReason
			}
			if len(out) > 0 && out[len(out)-1] == line {
				continue
			}
			out = append(out, line)
			// The turn is what is compared. waitIdle returns at its end, and the
			// session's status after it may be written a moment later, so it was in
			// one provider's shape and not another's (CI, 2026-12-01).
			if ev.Type == event.TurnEnded {
				break
			}
		}
		return out
	}
	var shapes [][]string
	for _, p := range []struct {
		req   SaveProviderRequest
		model string
	}{
		{SaveProviderRequest{Name: "Anthropic", Type: "anthropic", BaseURL: srv.URL, APIKey: "sk-ant-test-0123456789"}, "claude-opus-5-5"},
		{SaveProviderRequest{Name: "OpenRouter", Type: "openai_compat", Preset: "openrouter", BaseURL: srv.URL + "/v1", APIKey: "sk-or-test-0123456789"}, "openai/gpt-5.5"},
		{SaveProviderRequest{Name: "Ollama", Type: "ollama", BaseURL: srv.URL}, "qwen3:8b"},
	} {
		info, err := e.SaveProvider(p.req)
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n"), 0o644)
		ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "read", ProjectRoot: root, ProviderID: info.ID, Model: p.model})
		if err != nil {
			t.Fatal(err)
		}
		e.Prompt(ctx, ses.ID, "what is go.mod?")
		waitIdle(t, e, ch, ses.ID)
		shapes = append(shapes, shape(ses.ID))
	}
	for i, s := range shapes {
		got := strings.Join(s, "\n")
		if !strings.Contains(got, `tool_call read_file read "Read go.mod" {"path":"go.mod"}`) || !strings.Contains(got, "turn_ended end_turn") {
			t.Errorf("provider %d's transcript:\n%s", i, got)
		}
		if i > 0 && got != strings.Join(shapes[0], "\n") {
			t.Errorf("provider %d's transcript differs from Anthropic's:\n%s\n\nAnthropic's:\n%s", i, got, strings.Join(shapes[0], "\n"))
		}
	}
}

// GUI-006: "Allow always" for a shell command creates a visible rule that
// approves the next identical call; session rules survive a restart.
func TestAllowAlwaysCreatesVisibleRules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	ch, unsub := e.Subscribe()
	ses, _ := demoSession(t, e, "demo", "ask")
	e.Prompt(ctx, ses.ID, "go")

	answer := func(scope string) {
		req := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
		var pr struct{ RequestID string }
		json.Unmarshal(req.Data, &pr)
		if err := e.Decide(DecideRequest{RequestID: pr.RequestID, OptionID: "allow_always", Scope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	answer("session") // write_file freeloop-demo.txt
	answer("global")  // shell ls -la ... && cat ...
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded })

	rules := e.ListRules(ses.ID)
	if len(rules) != 2 || rules[0].Scope != "global" || rules[0].Tool != "shell" || rules[1].Scope != "session" || rules[1].Path != "freeloop-demo.txt" {
		t.Fatalf("rules = %+v", rules)
	}
	if len(e.ListRules("")) != 1 {
		t.Errorf("session rule visible without its session: %+v", e.ListRules(""))
	}
	b, _ := os.ReadFile(filepath.Join(dir, "rules.yaml"))
	if !strings.Contains(string(b), "ls -la freeloop-demo.txt") {
		t.Errorf("rules.yaml = %s", b)
	}

	// The second run asks nothing: both calls are approved by rules.
	e.Prompt(ctx, ses.ID, "again")
	end := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded || ev.Type == event.PermissionRequested })
	if end.Type != event.TurnEnded {
		t.Fatalf("second run asked: %s", end.Data)
	}
	unsub()
	e.Close()

	// After a restart the session rule comes back from the transcript.
	e = openTest(t, dir)
	defer e.Close()
	if _, err := e.runtimeFor(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if rules := e.ListRules(ses.ID); len(rules) != 2 {
		t.Errorf("rules after restart = %+v", rules)
	}
	if err := e.DeleteRule(rules[0]); err != nil {
		t.Fatal(err)
	}
	if rules := e.ListRules(ses.ID); len(rules) != 1 || rules[0].Scope != "session" {
		t.Errorf("rules after deleting the global one = %+v", rules)
	}
}

func TestHandEditedRulesAreReloaded(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	os.WriteFile(filepath.Join(dir, "rules.yaml"), []byte("version: 1\nrules:\n  - {effect: deny, tool: shell, command: \"rm *\"}\n  - {effect: bogus, tool: x}\n"), 0o600)
	future := time.Now().Add(time.Second)
	os.Chtimes(filepath.Join(dir, "rules.yaml"), future, future)
	e.rules.reload() // as the config watch does once the file holds still
	if rules := e.ListRules(""); len(rules) != 1 || rules[0].Effect != "deny" {
		t.Errorf("rules = %+v", rules)
	}
	found := false
	for _, i := range e.ConfigIssues() {
		found = found || strings.Contains(i.Field, "rules[1]")
	}
	if !found {
		t.Errorf("invalid rule not reported: %+v", e.ConfigIssues())
	}
}

// Review finding: a malformed rules.yaml dropped every rule and the next
// "Allow always" rewrote the file with only the new rule.
func TestBrokenRulesFileFailsClosedAndIsNotOverwritten(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	good := "version: 1\nrules:\n  - {effect: deny, tool: shell, command: \"rm *\"}\n"
	os.WriteFile(filepath.Join(dir, "rules.yaml"), []byte(good), 0o600)
	bump := func() {
		future := time.Now().Add(time.Duration(len(e.ConfigIssues())+1) * time.Second)
		os.Chtimes(filepath.Join(dir, "rules.yaml"), future, future)
		e.rules.reload() // as the config watch does once the file holds still
	}
	bump()
	if rules := e.ListRules(""); len(rules) != 1 {
		t.Fatalf("rules = %+v", rules)
	}

	broken := good + "  - {effect: deny, tool: shell, comand: typo}\n"
	os.WriteFile(filepath.Join(dir, "rules.yaml"), []byte(broken), 0o600)
	bump()
	if rules := e.ListRules(""); len(rules) != 1 || rules[0].Command != "rm *" {
		t.Errorf("last good rules not kept: %+v", rules)
	}
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: "shell", Command: "ls"}); err == nil {
		t.Error("a rule was added while rules.yaml has errors")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "rules.yaml")); string(b) != broken {
		t.Errorf("rules.yaml was rewritten:\n%s", b)
	}
	if _, err := e.rules.Rules(""); err == nil {
		t.Error("the broker is not told that rules are broken")
	}
}
