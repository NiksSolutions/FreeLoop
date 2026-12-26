package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
)

// The protocol library queues at most 1024 of an agent's notifications and closes the
// connection when one more comes. An agent that continues a long session replays all of
// it at once, faster than the app takes it, so the session could not be continued
// (SES-003). paced reads an agent's output no further ahead than the app has handled;
// the agent waits on its full pipe meanwhile. After every paceLines lines it puts in a
// notification of its own, which the library hands back in its turn, whatever became of
// the ones before it: a count of those handled would miss the ones the library refuses.

const (
	// paceLines and paceAhead keep what is queued under (paceAhead+1)*(paceLines+1).
	paceLines = 256
	paceAhead = 2
	// paceMethod is the notification put in. An agent that sent it itself would only
	// end its own connection sooner.
	paceMethod = "_freeloop/pace"
)

type paced struct {
	r *bufio.Reader
	// rest is what was read and not yet given on.
	rest []byte
	// lines counts since the last notification put in, and ahead those put in and not
	// known to be handled.
	lines, ahead int
	handled      chan struct{}
}

func newPaced(r io.Reader) *paced {
	return &paced{r: bufio.NewReaderSize(r, 64<<10), handled: make(chan struct{}, paceAhead)}
}

// Read gives at most one line at a time.
func (p *paced) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		if p.lines == paceLines {
			p.lines = 0
			p.ahead++
			p.rest = []byte(`{"jsonrpc":"2.0","method":"` + paceMethod + `"}` + "\n")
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

// pacedClient is a session's handlers, and takes back what paced put in.
type pacedClient struct {
	guarded
	pace *paced
}

func (c pacedClient) HandleExtensionMethod(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if method == paceMethod {
		c.pace.caughtUp()
		return nil, nil
	}
	return c.guarded.HandleExtensionMethod(ctx, method, params)
}
