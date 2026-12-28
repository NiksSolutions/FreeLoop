package acp

import (
	"bufio"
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
// notification of its own, which comes back in its turn, whatever became of the ones
// before it: a count of those handled would miss the ones the library refuses.
//
// The library also hands over a request or an answer only once the handlers of every
// notification before it are done, and taking an update can last as long as the user's hook
// on the call it ends. So those handlers only put an update in line, and the app takes it in
// a goroutine of its own (inTurn). What has to know all that was said before it waits for
// that itself (settled): an answer of the agent's (agentConn), a question that does not
// say which tool it is about, since only the update before it may (SEC-002), and whatever a
// subagent asks for, which an update has to have introduced (HRN-025).

const (
	// paceLines and paceAhead keep what is in line under (paceAhead+1)*(paceLines+1).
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
	// midline says the last piece read did not end its line.
	midline bool
	// lines counts since the last notification put in, and ahead those put in and not
	// known to be handled.
	lines, ahead int
	handled      chan struct{}

	mu sync.Mutex
	// line is what the app has yet to take, oldest first, and taking says a goroutine is at it.
	line   []func()
	taking bool
}

func newPaced(r io.Reader) *paced {
	return &paced{r: bufio.NewReaderSize(r, 64<<10), handled: make(chan struct{}, paceAhead)}
}

// ownLine is the notification to put in.
func ownLine() []byte {
	return []byte(`{"jsonrpc":"2.0","method":"` + paceMethod + `"}` + "\n")
}

// Read gives at most one line at a time.
func (p *paced) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		if p.lines >= paceLines && !p.midline {
			p.lines = 0
			p.ahead++
			p.rest = ownLine()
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
			p.rest, p.midline = line, err != nil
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

// inTurn has the app take f after all that was put in line before it, and does not wait.
func (p *paced) inTurn(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.line = append(p.line, f)
	if !p.taking {
		p.taking = true
		go p.take()
	}
}

// take takes what is in line until nothing is.
func (p *paced) take() {
	for {
		p.mu.Lock()
		if len(p.line) == 0 {
			p.line, p.taking = nil, false
			p.mu.Unlock()
			return
		}
		f := p.line[0]
		p.line[0] = nil
		p.line = p.line[1:]
		p.mu.Unlock()
		f()
	}
}

// settled waits until the app has taken what the agent said so far. To the handler of a
// request, and to a caller with an answer, that is at least all it said before that one.
func (p *paced) settled(ctx context.Context) {
	done := make(chan struct{})
	p.inTurn(func() { close(done) })
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// pacedClient is a session's handlers, with the agent's notifications taken in turn.
type pacedClient struct {
	guarded
	pace *paced
}

func (c pacedClient) SessionUpdate(ctx context.Context, n sdk.SessionNotification) error {
	c.pace.inTurn(func() { c.guarded.SessionUpdate(ctx, n) })
	return nil
}

func (c pacedClient) HandleExtensionMethod(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case paceMethod:
		c.pace.inTurn(c.pace.caughtUp)
		return nil, nil
	case sdkMessageMethod:
		c.pace.inTurn(func() { c.guarded.HandleExtensionMethod(ctx, method, params) })
		return nil, nil
	}
	return c.guarded.HandleExtensionMethod(ctx, method, params)
}

// RequestPermission has a question that does not say its tool wait for what was said before.
func (c pacedClient) RequestPermission(ctx context.Context, r sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	if meta, input := callOf(r.ToolCall); markedTool(meta, input) == (calledTool{}) {
		c.pace.settled(ctx)
	} else {
		c.introduced(ctx, r.SessionId)
	}
	return c.guarded.RequestPermission(ctx, r)
}

// introduced has a request that may be a subagent's wait for what was said before.
func (c pacedClient) introduced(ctx context.Context, id sdk.SessionId) {
	if c.s.p.OwnSubagents == nil {
		return
	}
	c.s.mu.Lock()
	own := id == c.s.id
	c.s.mu.Unlock()
	if !own {
		c.pace.settled(ctx)
	}
}

func (c pacedClient) ReadTextFile(ctx context.Context, r sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
	c.introduced(ctx, r.SessionId)
	return c.guarded.ReadTextFile(ctx, r)
}

func (c pacedClient) WriteTextFile(ctx context.Context, r sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error) {
	c.introduced(ctx, r.SessionId)
	return c.guarded.WriteTextFile(ctx, r)
}

func (c pacedClient) CreateTerminal(ctx context.Context, r sdk.CreateTerminalRequest) (sdk.CreateTerminalResponse, error) {
	c.introduced(ctx, r.SessionId)
	return c.guarded.CreateTerminal(ctx, r)
}

func (c pacedClient) CreateElicitation(ctx context.Context, r sdk.CreateElicitationRequest) (sdk.CreateElicitationResponse, error) {
	if r.Form != nil && r.Form.Session != nil {
		c.introduced(ctx, r.Form.Session.SessionId)
	}
	return c.guarded.CreateElicitation(ctx, r)
}

// agentConn is the connection to an agent. An answer that what the agent said before it bears
// on, as a turn's end does, comes once the app has taken that.
type agentConn struct {
	*sdk.ClientSideConnection
	pace *paced
}

func (c *agentConn) NewSession(ctx context.Context, r sdk.NewSessionRequest) (sdk.NewSessionResponse, error) {
	defer c.pace.settled(ctx)
	return c.ClientSideConnection.NewSession(ctx, r)
}

func (c *agentConn) LoadSession(ctx context.Context, r sdk.LoadSessionRequest) (sdk.LoadSessionResponse, error) {
	defer c.pace.settled(ctx)
	return c.ClientSideConnection.LoadSession(ctx, r)
}

func (c *agentConn) SetSessionMode(ctx context.Context, r sdk.SetSessionModeRequest) (sdk.SetSessionModeResponse, error) {
	defer c.pace.settled(ctx)
	return c.ClientSideConnection.SetSessionMode(ctx, r)
}

func (c *agentConn) SetSessionConfigOption(ctx context.Context, r sdk.SetSessionConfigOptionRequest) (sdk.SetSessionConfigOptionResponse, error) {
	defer c.pace.settled(ctx)
	return c.ClientSideConnection.SetSessionConfigOption(ctx, r)
}

func (c *agentConn) Prompt(ctx context.Context, r sdk.PromptRequest) (sdk.PromptResponse, error) {
	defer c.pace.settled(ctx)
	return c.ClientSideConnection.Prompt(ctx, r)
}
