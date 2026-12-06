package openaicompat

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

// PRV-001: Snowflake Cortex's Chat Completions takes max_completion_tokens and not
// max_tokens, and its Claude models cache only what a request marks: the system
// prompt, which follows the tools, and the newest message, so the next call reads
// this one from the cache.
func TestSnowflakeRequestShape(t *testing.T) {
	var got map[string]any
	srv := server(t, []string{`{"choices":[{"delta":{"content":"ok"}}]}`}, func(body map[string]any, r *http.Request) {
		got = body
		if r.Header.Get("Authorization") != "Bearer pat" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
	})
	defer srv.Close()
	p := New(Options{Preset: "snowflake", BaseURL: srv.URL + "/v1", APIKey: "pat"})

	claude := req
	claude.Model = "claude-sonnet-4-5"
	// Claude here sends no finish_reason; [DONE] ends the turn.
	collect(t, p, claude)
	if _, ok := got["max_tokens"]; ok {
		t.Error("max_tokens sent; Snowflake refuses it")
	}
	if got["max_completion_tokens"] != float64(32_000) {
		t.Errorf("max_completion_tokens = %v", got["max_completion_tokens"])
	}
	if got["stream_options"] == nil {
		t.Error("usage not asked for")
	}
	msgs := got["messages"].([]any)
	marked := func(i int) bool {
		return strings.Contains(mustJSON(t, msgs[i]), `"cache_control":{"type":"ephemeral"}`)
	}
	if !marked(0) || !marked(len(msgs)-1) {
		t.Errorf("system and newest message not marked: %s", mustJSON(t, msgs))
	}
	for i := 1; i < len(msgs)-1; i++ {
		if marked(i) {
			t.Errorf("message %d marked too: %s", i, mustJSON(t, msgs[i]))
		}
	}
	if first := msgs[0].(map[string]any)["content"].([]any)[0].(map[string]any); first["text"] != "sys" {
		t.Errorf("system prompt = %v", first)
	}

	gpt := req
	gpt.Model, gpt.MaxTokens = "openai-gpt-5", 4000
	collect(t, p, gpt)
	if got["max_completion_tokens"] != float64(4000) {
		t.Errorf("a request's own limit = %v", got["max_completion_tokens"])
	}
	if strings.Contains(mustJSON(t, got["messages"]), "cache_control") {
		t.Error("an OpenAI model's request carries Claude's cache marks")
	}
}

// A server that refuses the marks still answers, and is not asked with them again.
func TestSnowflakeRefusingCacheMarks(t *testing.T) {
	var requests []bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		marked := strings.Contains(string(b), "cache_control")
		requests = append(requests, marked)
		if marked {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"unknown field cache_control"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{"content":"hi"}}]}`)
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	p := New(Options{Preset: "snowflake", BaseURL: srv.URL + "/v1", APIKey: "pat"})
	claude := req
	claude.Model = "claude-opus-5-5"
	collect(t, p, claude)
	if len(requests) != 2 || !requests[0] || requests[1] {
		t.Fatalf("first call's requests = %v", requests)
	}
	collect(t, p, claude)
	if len(requests) != 3 || requests[2] {
		t.Fatalf("after the second call = %v", requests)
	}
	if p.noStreamUsage.Load() {
		t.Error("usage turned off over the marks")
	}
}

// Only its Claude and OpenAI models call tools; the others refuse a request with them.
func TestSnowflakeTools(t *testing.T) {
	p := New(Options{Preset: "snowflake", BaseURL: "https://x.snowflakecomputing.com/api/v2/cortex/v1"})
	for model, tools := range map[string]bool{"claude-sonnet-4-5": true, "openai-gpt-5": true, "llama4-maverick": false, "mistral-large3": false} {
		c := p.Capabilities(model)
		if c.Source != provider.CapsStatic || c.Tools != tools {
			t.Errorf("%s: %+v", model, c)
		}
	}
}

// With no model list to read, the test asks for one token, which shows that the
// address, the key and the default model work, and offers the preset's models.
func TestSnowflakeListsItsModels(t *testing.T) {
	var asked map[string]any
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		json.NewDecoder(r.Body).Decode(&asked)
		w.WriteHeader(status)
		if status != http.StatusOK {
			io.WriteString(w, `{"error":{"message":"Not Authorized"}}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`)
	}))
	defer srv.Close()
	p := New(Options{Preset: "snowflake", BaseURL: srv.URL + "/v1", APIKey: "pat"})
	models, err := p.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != len(PresetByID("snowflake").Models) || models[0].ID > models[1].ID {
		t.Errorf("models = %v", models)
	}
	if asked["model"] != "claude-opus-5-5" || asked["max_completion_tokens"] != float64(1) || asked["stream"] != nil {
		t.Errorf("the check asked %v", asked)
	}
	status = http.StatusUnauthorized
	if _, err := p.ListModels(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a refused key listed models: %v", err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
