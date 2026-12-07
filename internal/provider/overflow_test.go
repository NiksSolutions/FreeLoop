package provider

import (
	"errors"
	"fmt"
	"testing"
)

// Issue 109: each API's refusal of a request for its length is ErrContextOverflow,
// also wrapped, and other refusals are not.
func TestContextOverflow(t *testing.T) {
	for _, c := range []struct {
		status int
		msg    string
		want   bool
	}{
		{400, "prompt is too long: 210931 tokens > 200000 maximum", true},
		{413, `{"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum allowed number of bytes."}}`, true},
		{400, "This model's maximum context length is 128000 tokens. However, your messages resulted in 130211 tokens. Please reduce the length of the messages.", true},
		{400, `{"error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`, true},
		{400, "The input token count (1200000) exceeds the maximum number of tokens allowed (1048576).", true},
		{400, "the request exceeds the available context size, try increasing it", true},
		{400, "Invalid value for 'temperature'", false},
		{429, "maximum context length is 128000 tokens", false},
		{500, "prompt is too long", false},
	} {
		err := fmt.Errorf("calling the model: %w", &HTTPError{Status: c.status, Message: c.msg})
		if got := errors.Is(err, ErrContextOverflow); got != c.want {
			t.Errorf("%d %q: overflow %v, want %v", c.status, c.msg, got, c.want)
		}
	}
}
