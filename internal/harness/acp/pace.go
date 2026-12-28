package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	sdk "github.com/coder/acp-go-sdk"
)

// The protocol library queues at most 1024 of an agent's notifications and closes the
// connection when one more comes. An agent that continues a long session replays all of
// it at once, faster than the app takes it, so the session could not be continued
// (SES-003). paced reads an agent's output no further ahead than the app has handled;
// the agent waits on its full pipe meanwhile. After every paceLines lines it puts in a
// notification of its own, which the library hands back in its turn, whatever became of
// the ones before it: a count of those handled would miss the ones the library refuses.
//
// The library also hands over a request at once, while the updates before it still wait their
// turn, and only they may say which tool a question is about (SEC-002). So one more goes in
// before each request, and a question that does not say its tool waits until it is back
// (settled). Every request does so by itself in the library's v0.20.0, and would then also
// wait for the user's hook on an earlier call, which runs while that call's update is taken.

const (
	// paceLines and paceAhead keep what is queued under (paceAhead+1)*(paceLines+2).
	paceLines = 256
	paceAhead = 2
	// paceMethod is the notification put in. An agent that sent it itself would only
	// end its own connection sooner.
	paceMethod = "_freeloop/pace"
	// markMethod is the one put in before a request. An agent that sent it itself would
	// only have its own request judged sooner, knowing less.
	markMethod = "_freeloop/mark"
)

type paced struct {
	r *bufio.Reader
	// rest is what was read and not yet given on, and next what comes after it.
	rest, next []byte
	// midline says the last piece read did not end its line.
	midline bool
	// lines counts since the last notification put in, and ahead those put in and not
	// known to be handled.
	lines, ahead int
	handled      chan struct{}

	mu sync.Mutex
	// marks are the notifications put in before requests and not back yet, oldest first.
	marks []chan struct{}
}

func newPaced(r io.Reader) *paced {
	return &paced{r: bufio.NewReaderSize(r, 64<<10), handled: make(chan struct{}, paceAhead)}
}

// ownLine is a notification to put in.
func ownLine(method string) []byte {
	return []byte(`{"jsonrpc":"2.0","method":"` + method + `"}` + "\n")
}

// Read gives at most one line at a time.
func (p *paced) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		p.rest, p.next = p.next, nil
	}
	if len(p.rest) == 0 {
		if p.lines >= paceLines && !p.midline {
			p.lines = 0
			p.ahead++
			p.rest = ownLine(paceMethod)
		} else {
			if p.ahead == paceAhead {
				<-p.handled
				p.ahead--
			}
			line, err := p.r.ReadSlice('\n')
			if len(line) == 0 && err != nil {
				return 0, err
			}
			if err == nil {
				p.lines++
			} else if !errors.Is(err, bufio.ErrBufferFull) && !errors.Is(err, io.EOF) {
				return copy(b, line), err
			}
			p.rest = line
			if !p.midline && asks(line) {
				p.mu.Lock()
				p.marks = append(p.marks, make(chan struct{}))
				p.mu.Unlock()
				p.rest, p.next = ownLine(markMethod), line
				p.lines++ // it is queued too
			}
			p.midline = err != nil
		}
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

// caughtUp says a notification put in came back. It never waits.
func (p *paced) caughtUp() {
	select {
	case p.handled <- struct{}{}:
	default:
	}
}

// asks says whether a line, or the first piece of a long one, is more than an update: a
// message whose method is another one, as each request's is.
func asks(line []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(line))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		if key == "method" {
			method, err := dec.Token()
			return err == nil && method != sdk.ClientMethodSessionUpdate
		}
		var other json.RawMessage
		if dec.Decode(&other) != nil {
			return false
		}
	}
	return false
}

// markPassed says the oldest mark came back, and with it all that was said before it.
func (p *paced) markPassed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.marks) > 0 {
		close(p.marks[0])
		p.marks = p.marks[1:]
	}
}

// settled waits until the app has taken what the agent said before the request it is
// handling. The request's own mark went in before it, so the last one is that or a later one.
func (p *paced) settled(ctx context.Context) {
	p.mu.Lock()
	if len(p.marks) == 0 {
		p.mu.Unlock()
		return
	}
	last := p.marks[len(p.marks)-1]
	p.mu.Unlock()
	select {
	case <-last:
	case <-ctx.Done():
	}
}

// pacedClient is a session's handlers, and takes back what paced put in.
type pacedClient struct {
	guarded
	pace *paced
}

func (c pacedClient) HandleExtensionMethod(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case paceMethod:
		c.pace.caughtUp()
		return nil, nil
	case markMethod:
		c.pace.markPassed()
		return nil, nil
	}
	return c.guarded.HandleExtensionMethod(ctx, method, params)
}

// RequestPermission has a question that does not say its tool wait for what was said before.
func (c pacedClient) RequestPermission(ctx context.Context, r sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	if markedTool(r.ToolCall.Meta, r.ToolCall.RawInput) == (calledTool{}) {
		c.pace.settled(ctx)
	}
	return c.guarded.RequestPermission(ctx, r)
}
