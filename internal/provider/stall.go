package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// ErrStalled is a request that went quiet: no byte arrived for StallTimeout.
var ErrStalled = errors.New("the provider stopped responding")

// ErrStreamEnded is a stream that closed cleanly before the provider said the
// reply was finished, so what arrived may be only part of it.
var ErrStreamEnded = errors.New("the provider's stream ended before the reply finished")

// ErrTooLarge is a response that passed MaxResponse.
var ErrTooLarge = errors.New("the provider's reply passed 256 MB, so it was stopped")

// MaxResponse is how many bytes one response may bring, a stream included. A reply is
// a few megabytes at most; without a limit an endpoint that never stops sending
// would grow the app's memory until it fails (audit #39). Tests shorten it.
var MaxResponse int64 = 256 << 20

// StallTimeout is how long a request may go without a byte. Hosted providers send
// keep-alives far more often; a local model loading from disk is the slow case,
// which is why this is minutes. Without it one silent stream would hold its slot
// in the provider's concurrency cap forever, and with enough of them every session
// on that provider would wait. Tests shorten it.
var StallTimeout = 5 * time.Minute

// LoadTimeout is how long a request to a server that loads a model when asked for
// it may wait for its first byte. Ollama sends nothing, not even its headers, until
// the model is in memory and the prompt read, which for a large model from a slow
// disk, or behind another session's call, takes longer than StallTimeout (issue
// 112). After that byte StallTimeout holds. Tests shorten it.
var LoadTimeout = 15 * time.Minute

// LoadingClient is the client for such a server: the stall guard, with LoadTimeout
// for the first byte.
func LoadingClient() *http.Client {
	return &http.Client{Transport: stallTransport{loading: true}}
}

// stallTransport ends a request that goes quiet, whatever the provider's SDK does.
// loading gives it LoadTimeout until the body's first byte, which a server
// loading a model may send well after its headers.
type stallTransport struct{ loading bool }

func (t stallTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	idle := StallTimeout
	first := idle
	if t.loading {
		first = max(LoadTimeout, idle)
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(first, func() { cancel(ErrStalled) })
	// Through http.DefaultTransport, so local-only mode covers it (NFR-OFF-003).
	resp, err := http.DefaultTransport.RoundTrip(req.WithContext(ctx))
	if err != nil {
		timer.Stop()
		stalled := errors.Is(context.Cause(ctx), ErrStalled)
		cancel(nil)
		if stalled {
			return nil, ErrStalled
		}
		return nil, err
	}
	if !t.loading {
		timer.Reset(idle)
	}
	resp.Body = &stallBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, timer: timer, idle: idle}
	return resp, nil
}

type stallBody struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
	idle   time.Duration
	read   int64
}

func (b *stallBody) Read(p []byte) (int, error) {
	if b.read > MaxResponse {
		return 0, ErrTooLarge
	}
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		// Each byte starts the stall timer over, so only a count ends a reply that
		// never stops (audit #39).
		if b.read += int64(n); b.read > MaxResponse {
			b.timer.Stop()
			b.cancel(ErrTooLarge)
			return n, ErrTooLarge
		}
		b.timer.Reset(b.idle)
	}
	if err != nil && err != io.EOF && errors.Is(context.Cause(b.ctx), ErrStalled) {
		return n, ErrStalled
	}
	return n, err
}

func (b *stallBody) Close() error {
	b.timer.Stop()
	err := b.ReadCloser.Close()
	b.cancel(nil)
	return err
}
