package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// boundRefusal is what the API says of thinking whose conversation changed before it, and
// settingRefusal what an endpoint says that does not know the setting to drop it.
const (
	boundRefusal   = "messages.1.content.0: Invalid `signature` in `thinking` block. The block is bound to a different conversation. Remove the block, or set `thinking.block_binding.prefix_mismatch_behavior` to \"drop_block\"."
	settingRefusal = "thinking.adaptive.block_binding: Extra inputs are not permitted"
)

// PRV-010: a request refused over thinking that no longer matches its conversation is asked
// once more with that thinking dropped, and the model's later ones say so from the start.
// Nobody else is sent the setting, so a model or an endpoint without it works as before.
func TestThinkingOfAChangedConversationIsDropped(t *testing.T) {
	const opus, sonnet = "claude-opus-5-6", "claude-sonnet-5-6"
	for name, c := range map[string]struct {
		models      []string // one call each
		plain, drop string   // the refusal of a request without the setting and with it, "" for a reply
		asked       []bool   // the requests made, and whether each had the setting
		said        string   // in the error every call ends with, "" for a reply
	}{
		"refused, then taken":    {[]string{opus, opus, sonnet}, boundRefusal, "", []bool{false, true, true, false, true}, ""},
		"under another name":     {[]string{"my-gateway/opus"}, boundRefusal, "", []bool{false, true}, ""},
		"not refused":            {[]string{opus, "claude-haiku-4-5"}, "", settingRefusal, []bool{false, false}, ""},
		"refused for another":    {[]string{opus}, "messages.0.content: Input should be a valid list", "", []bool{false}, "should be a valid list"},
		"the setting is unknown": {[]string{opus, opus}, boundRefusal, settingRefusal, []bool{false, true, false, true}, boundElsewhere},
		"too long as well":       {[]string{opus}, boundRefusal, "prompt is too long: 210931 tokens > 200000 maximum", []bool{false, true}, "prompt is too long"},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Thinking struct {
						Type         string `json:"type"`
						BlockBinding struct {
							Behavior string `json:"prefix_mismatch_behavior"`
						} `json:"block_binding"`
					} `json:"thinking"`
				}
				json.NewDecoder(r.Body).Decode(&body)
				set := body.Thinking.BlockBinding.Behavior == "drop_block"
				asked = append(asked, set)
				betas := strings.Join(r.Header.Values("anthropic-beta"), ",")
				if !strings.Contains(betas, "the-users-own") || strings.Contains(betas, "thinking-binding-controls-2026-08-01") != set || (set && body.Thinking.Type != "adaptive") {
					t.Errorf("request %d: betas %q with thinking %+v", len(asked), betas, body.Thinking)
				}
				no := c.plain
				if set {
					no = c.drop
				}
				if no == "" {
					sse(w, toolUseStream)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": no}})
			}))
			defer srv.Close()

			p := New(Options{BaseURL: srv.URL, APIKey: "k", Headers: map[string]string{"anthropic-beta": "the-users-own"}})
			for _, model := range c.models {
				ch, err := p.Stream(context.Background(), provider.ChatRequest{Model: model, Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}}})
				if err != nil {
					t.Fatal(err)
				}
				var last provider.Event
				for ev := range ch {
					last = ev
				}
				switch {
				case c.said == "" && last.Type != provider.EventDone:
					t.Errorf("%s: no reply: %+v", model, last)
				case c.said != "" && (last.Err == nil || !strings.Contains(last.Err.Error(), c.said)):
					t.Errorf("%s: ended with %+v, want %q", model, last, c.said)
				}
				if overflow := strings.Contains(c.said, "too long"); errors.Is(last.Err, provider.ErrContextOverflow) != overflow {
					t.Errorf("%s: an overflow for the harness to compact: %v, want %v", model, !overflow, overflow)
				}
			}
			if !slices.Equal(asked, c.asked) {
				t.Errorf("requests with the setting = %v, want %v", asked, c.asked)
			}
		})
	}
}
