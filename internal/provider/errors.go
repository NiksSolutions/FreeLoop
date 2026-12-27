package provider

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
)

// HTTPError is a provider's HTTP failure, with what a retry needs (PRV-010).
type HTTPError struct {
	Status int
	// RetryAfter is the server's Retry-After, when it sent one.
	RetryAfter time.Duration
	Message    string
}

func (e *HTTPError) Error() string { return e.Message }

// ErrContextOverflow is a request refused for its length: the conversation does not
// fit the model's context (issue 109). An HTTPError that refuses a request so is it,
// whichever API said so, for errors.Is.
var ErrContextOverflow = errors.New("the conversation is longer than the model's context")

// Is makes an HTTPError that refuses a request for its length ErrContextOverflow.
func (e *HTTPError) Is(target error) bool {
	return target == ErrContextOverflow && overflows(e.Status, e.Message)
}

// overflowWords are what each API says when it refuses a request for its length:
// Anthropic's "prompt is too long: N tokens > M maximum" and request_too_large (413);
// OpenAI's context_length_exceeded, "This model's maximum context length is N
// tokens", which OpenRouter, vLLM and LM Studio say too; Gemini's "The input token
// count (N) exceeds the maximum number of tokens allowed (M)"; llama.cpp's "the
// request exceeds the available context size". Ollama refuses none: it cuts the
// prompt to its window itself.
var overflowWords = []string{
	"prompt is too long", "request_too_large", "context_length_exceeded", "maximum context length",
	"exceeds the maximum number of tokens", "exceeds the available context size", "context window",
}

// overflows reports a refusal for the request's length.
func overflows(status int, msg string) bool {
	if status != http.StatusBadRequest && status != http.StatusRequestEntityTooLarge {
		return false
	}
	m := strings.ToLower(msg)
	return slices.ContainsFunc(overflowWords, func(w string) bool { return strings.Contains(m, w) })
}

// LimitError is a request refused since a limit of the account is used up. Only the demo
// provider returns it, so that what an agent's limit holds up can be tried without one
// (WFL-005): the APIs count requests by the minute, and are asked again (Retryable).
type LimitError struct {
	// Source is whose limit it is, and Label its name, as event.LimitData has them.
	Source, Label string
	// Resets is when it resets, zero when nobody said.
	Resets time.Time
}

func (e *LimitError) Error() string {
	if e.Resets.IsZero() {
		return fmt.Sprintf("%s's %s is used up", e.Source, e.Label)
	}
	return fmt.Sprintf("%s's %s is used up; it resets %s", e.Source, e.Label, e.Resets.Local().Format("Mon 15:04"))
}

// NewHTTPError reads the status and Retry-After of resp.
func NewHTTPError(resp *http.Response, message string) *HTTPError {
	e := &HTTPError{Status: resp.StatusCode, Message: message}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			e.RetryAfter = time.Duration(n) * time.Second
		} else if t, err := http.ParseTime(s); err == nil {
			e.RetryAfter = max(0, time.Until(t))
		}
	}
	return e
}

// Retryable reports whether a request that failed with err may succeed
// when sent again: a timeout, a rate limit or a server error; and how long
// the server asked to wait, if it did.
func Retryable(err error) (bool, time.Duration) {
	var h *HTTPError
	if !errors.As(err, &h) {
		return transient(err), 0
	}
	switch {
	case h.Status == http.StatusRequestTimeout, h.Status == http.StatusTooManyRequests:
		return true, h.RetryAfter
	case h.Status >= 500 && h.Status != http.StatusNotImplemented:
		return true, h.RetryAfter
	}
	return false, 0
}

// transient reports a failure of the connection rather than of the
// request: a timeout, a connection the server or network dropped, or a
// response cut off before it began. (Local-only refusals and cancellations
// are not: the harness checks the context first.)
func transient(err error) bool {
	if errors.Is(err, ErrStalled) || errors.Is(err, ErrStreamEnded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "connection reset by peer") || strings.Contains(msg, "broken pipe")
}

// RecoverStream, deferred in a stream goroutine after close, turns a panic
// into an error event: one malformed response from an endpoint, or a bug
// it hits in an SDK, fails the turn instead of the app.
func RecoverStream(ch chan<- Event) {
	r := recover()
	if r == nil {
		return
	}
	log.Printf("provider: stream panic: %v\n%s", r, debug.Stack())
	select {
	case ch <- Event{Type: EventError, Err: fmt.Errorf("the provider sent a response that could not be read (%v)", r)}:
	default:
	}
}
