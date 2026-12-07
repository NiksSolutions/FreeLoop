package openaicompat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// Issue 109: the API's refusal of a request for its length reaches the harness as
// provider.ErrContextOverflow.
func TestOverflowIsTheNeutralError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 130211 tokens.","type":"invalid_request_error","code":"context_length_exceeded"}}`)
	}))
	defer srv.Close()
	p := New(Options{ID: "o", Preset: "openai", BaseURL: srv.URL, APIKey: "k"})
	req := provider.ChatRequest{Model: "gpt-5", Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}}}
	ch, err := p.Stream(context.Background(), req)
	if err == nil {
		for ev := range ch {
			if ev.Type == provider.EventError {
				err = ev.Err
			}
		}
	}
	if !errors.Is(err, provider.ErrContextOverflow) {
		t.Errorf("the refusal reached the harness as %v", err)
	}
}
