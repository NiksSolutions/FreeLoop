package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// The integrated terminal (GUI-012): shells on pseudo-terminals in a
// session's environment, a container for a Docker session. What the user
// types there is their own action, like a terminal window of their own, so
// it does not pass through the permission broker, and nothing of it reaches
// the transcript or the model. Output streams to subscribers and the last
// scrollbackCap bytes are kept, so a view that opens later shows the screen.

// scrollbackCap bounds what a terminal keeps for a view that attaches later.
const scrollbackCap = 256 << 10

// maxTerminals bounds the terminals open at once across sessions.
const maxTerminals = 32

// TerminalInfo describes an open terminal.
type TerminalInfo struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	// Where says where the shell runs: the folder, or the container.
	Where string `json:"where"`
}

// TerminalOutput is a piece of a terminal's screen output, or its end.
type TerminalOutput struct {
	ID   string `json:"id"`
	Data []byte `json:"data,omitempty"`
	// Offset is how many bytes the terminal printed before Data, so a view
	// can join the scrollback and the chunks that follow it.
	Offset int64 `json:"offset"`
	// Exited is set once, when the shell has ended.
	Exited   bool `json:"exited,omitempty"`
	ExitCode int  `json:"exitCode,omitempty"`
}

type terminal struct {
	info TerminalInfo
	t    environment.Terminal
	// done is called once the shell has ended, with its exit code: it gets it out of the
	// session's container.
	done func(code int)

	mu         sync.Mutex
	scrollback []byte
	written    int64
	exited     bool
	code       int
}

type terminals struct {
	mu   sync.Mutex
	open map[string]*terminal
	subs map[int]chan TerminalOutput
	next int
	seq  int
	// pumps read the shells; apart from the engine's background work,
	// which deleting a session waits for, since a shell lives on.
	pumps sync.WaitGroup
}

// notRun is the exit code of a shell that did not start, or whose own is not known.
const notRun = -1

// maxKept bounds the terminals kept, ended ones included; the oldest ended
// one goes first.
const maxKept = 64

// OpenTerminal starts a shell in the session's environment (shellEnv).
func (e *Engine) OpenTerminal(ctx context.Context, sid string, cols, rows int) (TerminalInfo, error) {
	return e.openIn(ctx, sid, e.shellEnv, func(environment.Environment) (environment.TerminalSpec, error) {
		return environment.TerminalSpec{Cols: cols, Rows: rows}, nil
	})
}

// openIn opens a terminal in session sid. where says in which environment, and what to call
// when the terminal's shell has ended, and what says what runs in it there. It is a start
// of the session's (startCtx) until the terminal is one of those closeTerminals ends.
func (e *Engine) openIn(ctx context.Context, sid string,
	where func(context.Context, string) (environment.Environment, func(code int), error),
	what func(environment.Environment) (environment.TerminalSpec, error)) (info TerminalInfo, err error) {
	if err := e.terminalRoom(ctx, sid); err != nil {
		return TerminalInfo{}, err
	}
	ctx, ended, err := e.startCtx(ctx, sid)
	if err != nil {
		return TerminalInfo{}, err
	}
	defer func() { err = ended(err) }()
	env, done, err := where(ctx, sid)
	if err != nil {
		return TerminalInfo{}, err
	}
	spec, err := what(env)
	if err != nil {
		done(notRun)
		return TerminalInfo{}, err
	}
	return e.startTerminal(ctx, sid, env, done, spec)
}

// shellEnv is where a shell of session sid runs, and what to call when it has ended. On
// this computer that is the session's folder with its environment's variables, in a
// Docker session its container, and its agent is not started: a shell does not need it,
// and an agent that is not signed in would not start, so the terminal the user signs it
// in from would not open either (HRN-022). The system's sandbox does not confine the
// shell, as what the user types there is their own; a sandbox that is a container
// (ENV-012) is entered as any container. Another computer is reached through the
// session's runtime.
func (e *Engine) shellEnv(ctx context.Context, sid string) (environment.Environment, func(code int), error) {
	// A new worktree is set up before anything runs in it (SES-016).
	if err := e.waitSetup(ctx, sid); err != nil {
		return nil, nil, err
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, nil, err
	}
	envCfg, err := e.usableEnvironmentOf(ses)
	if err != nil {
		return nil, nil, err
	}
	if envCfg.Kind == string(environment.KindDocker) {
		d, leave, err := e.joinContainer(ctx, ses, envCfg)
		return d, func(int) { leave() }, err
	}
	if isSSH(envCfg) {
		r, err := e.runtimeFor(ctx, sid)
		if err != nil {
			return nil, nil, err
		}
		return r.env, func(int) {}, nil
	}
	if r := e.live(sid); r != nil {
		return r.host, func(int) {}, nil
	}
	host, _, err := e.hostEnv(ses, envCfg)
	return host, func(int) {}, err
}

// openTerminal runs command in a terminal tab instead of a shell, through the user's
// login shell so their PATH applies: on this computer in the session's runtime, whose
// sandbox holds it.
func (e *Engine) openTerminal(ctx context.Context, sid, command string) (TerminalInfo, error) {
	where := func(ctx context.Context, sid string) (environment.Environment, func(int), error) {
		env, done, err := e.shellEnv(ctx, sid)
		if _, local := env.(*environment.Local); err != nil || !local {
			return env, done, err
		}
		r, err := e.runtimeFor(ctx, sid)
		if err != nil {
			return nil, nil, err
		}
		return r.env, done, nil
	}
	return e.openIn(ctx, sid, where, func(env environment.Environment) (environment.TerminalSpec, error) {
		spec, err := environment.LoginCommand(env, command)
		if err != nil {
			return spec, err
		}
		spec.Cols, spec.Rows = 100, 30
		// The run command stays in the sandbox, or it would run what a command
		// in it wrote. What the user types in a terminal is their own.
		if l, ok := env.(*environment.Local); ok {
			err = l.ConfineTerminal(&spec, environment.NetworkAll)
		}
		return spec, err
	})
}

// terminalRoom refuses a terminal in an archived session, or past maxTerminals.
func (e *Engine) terminalRoom(ctx context.Context, sid string) error {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	if ses.Status == session.StatusArchived {
		return errors.New("unarchive the session to open a terminal in it")
	}
	e.terms.mu.Lock()
	n := 0
	for _, t := range e.terms.open {
		t.mu.Lock()
		if !t.exited {
			n++
		}
		t.mu.Unlock()
	}
	e.terms.mu.Unlock()
	if n >= maxTerminals {
		return fmt.Errorf("%d terminals are open; close one first", n)
	}
	return nil
}

// startTerminal opens spec in env and keeps it as one of the session's terminals. The
// terminal outlives the call: Close or the session's end stops it, and done is called
// when it has ended, or did not open. It ends at once when ctx has ended or the app quits,
// as closeTerminals may have run.
func (e *Engine) startTerminal(ctx context.Context, sid string, env environment.Environment, done func(code int), spec environment.TerminalSpec) (TerminalInfo, error) {
	opener, ok := env.(environment.Terminals)
	if !ok {
		done(notRun)
		return TerminalInfo{}, errors.New("this session's environment has no terminal")
	}
	// With TERM_PROGRAM, which every terminal gets, a shell's configuration
	// can tell it runs in this app and which version (GUI-054).
	if spec.Env == nil {
		spec.Env = map[string]string{}
	}
	spec.Env["TERM_PROGRAM_VERSION"] = AppVersion
	t, err := opener.OpenTerminal(context.WithoutCancel(ctx), spec)
	if err != nil {
		done(notRun)
		return TerminalInfo{}, err
	}
	where := cmp.Or(spec.Cwd, env.Root())
	if _, docker := env.(*environment.Docker); docker {
		where = "container · " + where
	}
	e.terms.mu.Lock()
	e.terms.seq++
	term := &terminal{info: TerminalInfo{ID: fmt.Sprintf("term_%d", e.terms.seq), SessionID: sid, Where: where}, t: t, done: done}
	if err = ctx.Err(); err == nil && e.isClosing() {
		err = errClosing
	}
	if err != nil {
		e.terms.mu.Unlock()
		t.Close()
		e.pumpTerminal(term)
		return TerminalInfo{}, err
	}
	if e.terms.open == nil {
		e.terms.open = map[string]*terminal{}
	}
	e.terms.open[term.info.ID] = term
	e.forgetEnded()
	e.terms.pumps.Go(func() { e.pumpTerminal(term) })
	e.terms.mu.Unlock()
	return term.info, nil
}

// pumpTerminal reads a terminal until its shell ends and hands what it
// reads to the subscribers. Reading never stops early: on macOS a shell
// cannot finish exiting while its output is unread.
func (e *Engine) pumpTerminal(term *terminal) {
	buf := make([]byte, 32<<10)
	for {
		n, err := term.t.Read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			term.mu.Lock()
			offset := term.written
			term.written += int64(n)
			term.scrollback = append(term.scrollback, data...)
			if over := len(term.scrollback) - scrollbackCap; over > 0 {
				term.scrollback = append([]byte(nil), term.scrollback[over:]...)
			}
			term.mu.Unlock()
			e.publishTerminal(TerminalOutput{ID: term.info.ID, Data: data, Offset: offset})
		}
		if err != nil {
			break
		}
	}
	code, err := term.t.Wait()
	if err != nil && code == 0 {
		code = notRun // how it ended is not known
	}
	term.t.Close()
	term.mu.Lock()
	term.exited, term.code = true, code
	end := term.written
	term.mu.Unlock()
	e.publishTerminal(TerminalOutput{ID: term.info.ID, Exited: true, ExitCode: code, Offset: end})
	term.done(code)
}

// publishTerminal hands out to every subscriber; a subscriber that falls a
// long way behind loses output rather than stalling every terminal.
func (e *Engine) publishTerminal(out TerminalOutput) {
	e.terms.mu.Lock()
	defer e.terms.mu.Unlock()
	for _, ch := range e.terms.subs {
		select {
		case ch <- out:
		default:
		}
	}
}

// SubscribeTerminals returns every terminal's output as it arrives, until
// cancel is called.
func (e *Engine) SubscribeTerminals() (<-chan TerminalOutput, func()) {
	ch := make(chan TerminalOutput, 4096)
	e.terms.mu.Lock()
	if e.terms.subs == nil {
		e.terms.subs = map[int]chan TerminalOutput{}
	}
	id := e.terms.next
	e.terms.next++
	e.terms.subs[id] = ch
	e.terms.mu.Unlock()
	return ch, func() {
		e.terms.mu.Lock()
		delete(e.terms.subs, id)
		e.terms.mu.Unlock()
	}
}

func (e *Engine) terminal(id string) (*terminal, error) {
	e.terms.mu.Lock()
	defer e.terms.mu.Unlock()
	t, ok := e.terms.open[id]
	if !ok {
		return nil, fmt.Errorf("no terminal %q", id)
	}
	return t, nil
}

// TerminalScreen returns what a terminal has printed lately, for a view
// that attaches to it, and whether its shell has ended.
func (e *Engine) TerminalScreen(id string) (TerminalOutput, error) {
	t, err := e.terminal(id)
	if err != nil {
		return TerminalOutput{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return TerminalOutput{ID: id, Data: append([]byte(nil), t.scrollback...), Offset: t.written - int64(len(t.scrollback)), Exited: t.exited, ExitCode: t.code}, nil
}

// SessionTerminals lists a session's open terminals, oldest first.
func (e *Engine) SessionTerminals(sid string) []TerminalInfo {
	e.terms.mu.Lock()
	defer e.terms.mu.Unlock()
	out := []TerminalInfo{}
	for i := 1; i <= e.terms.seq; i++ {
		if t, ok := e.terms.open[fmt.Sprintf("term_%d", i)]; ok && t.info.SessionID == sid {
			out = append(out, t.info)
		}
	}
	return out
}

// WriteTerminal sends typed input to a terminal.
func (e *Engine) WriteTerminal(id string, data []byte) error {
	t, err := e.terminal(id)
	if err != nil {
		return err
	}
	_, err = t.t.Write(data)
	return err
}

// ResizeTerminal tells a terminal its new size.
func (e *Engine) ResizeTerminal(id string, cols, rows int) error {
	t, err := e.terminal(id)
	if err != nil {
		return err
	}
	if cols < 2 || rows < 1 || cols > 1000 || rows > 500 {
		return fmt.Errorf("a terminal of %d×%d is out of range", cols, rows)
	}
	return t.t.Resize(cols, rows)
}

// CloseTerminal ends a terminal's shell and forgets it.
func (e *Engine) CloseTerminal(id string) error {
	e.terms.mu.Lock()
	t, ok := e.terms.open[id]
	delete(e.terms.open, id)
	e.terms.mu.Unlock()
	if !ok {
		return fmt.Errorf("no terminal %q", id)
	}
	return t.t.Close()
}

// closeTerminals ends a session's terminals, or every one for "".
func (e *Engine) closeTerminals(sid string) {
	e.terms.mu.Lock()
	var closing []*terminal
	for id, t := range e.terms.open {
		if sid == "" || t.info.SessionID == sid {
			closing = append(closing, t)
			delete(e.terms.open, id)
		}
	}
	e.terms.mu.Unlock()
	for _, t := range closing {
		t.t.Close()
	}
}

// forgetEnded drops the oldest ended terminals beyond maxKept; e.terms.mu
// is held.
func (e *Engine) forgetEnded() {
	for len(e.terms.open) > maxKept {
		oldest, at := "", 0
		for id, t := range e.terms.open {
			t.mu.Lock()
			exited := t.exited
			t.mu.Unlock()
			n, _ := strconv.Atoi(strings.TrimPrefix(id, "term_"))
			if exited && (oldest == "" || n < at) {
				oldest, at = id, n
			}
		}
		if oldest == "" {
			return
		}
		delete(e.terms.open, oldest)
	}
}
