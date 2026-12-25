package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// The check at the end of a turn (HRN-024). A project can have a command that shows
// whether an agent's work holds, such as `make test`. When a turn that changed files
// ends, the app runs it, whatever the agent: "done" is then more than the agent's word.
//
// The agent has ended its turn by then, and its turn_ended says so with `checking` set,
// which tells whoever waits for the session that it is still at work. The harness's idle
// status is held back until the check is over, the session stays busy, so messages queue
// and Stop reaches the check, and a turn_check event records how it ended.
//
// The command is the user's, set in the app, and needs no permission request, as worktree
// scripts and hooks need none; a project the user has not trusted runs none. What it runs,
// though, the agent may just have written: it has the reach of the agent's own commands in
// the session's environment, not the wider one of the user's scripts (ENV-009).

const (
	// checkOutput is how much of the end of a check's output its event keeps.
	checkOutput = 8 << 10
	// checkTimeout stops a check that does not end.
	checkTimeout = environment.MaxTimeout
)

// checkLimit is checkTimeout, shortened by a test.
var checkLimit = checkTimeout

// ProjectCheckInfo is a project's check: the one set in the app, and the one that
// applies, which is none while the project is untrusted.
type ProjectCheckInfo struct {
	Trusted   bool         `json:"trusted"`
	App       config.Check `json:"app"`
	Effective config.Check `json:"effective"`
}

// ProjectCheck returns a project's check.
func (e *Engine) ProjectCheck(ctx context.Context, projectID string) (ProjectCheckInfo, error) {
	p, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return ProjectCheckInfo{}, err
	}
	info := ProjectCheckInfo{Trusted: p.Trusted}
	raw, err := e.store.ProjectCheck(ctx, projectID)
	if err != nil {
		return ProjectCheckInfo{}, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &info.App); err != nil {
			return ProjectCheckInfo{}, err
		}
	}
	if p.Trusted {
		info.Effective = info.App
	}
	return info, nil
}

// SetProjectCheck records the check set in the app for a project; an empty one has none.
func (e *Engine) SetProjectCheck(ctx context.Context, projectID string, c config.Check) error {
	c.Command = strings.TrimSpace(c.Command)
	if err := c.Validate(); err != nil {
		return err
	}
	raw := ""
	if !c.Empty() {
		b, _ := json.Marshal(c)
		raw = string(b)
	}
	return e.store.SetProjectCheck(ctx, projectID, raw)
}

// checkOf is the check a turn of session sid ends with, read afresh so a change applies to
// the next turn's end. A helper's turn has none, nor has a review's, which only reads.
func (e *Engine) checkOf(ctx context.Context, sid string) config.Check {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil || ses.ParentID != "" || ses.ProjectID == "" {
		return config.Check{}
	}
	info, err := e.ProjectCheck(ctx, ses.ProjectID)
	if err != nil {
		log.Printf("engine: the check of %s: %v", sid, err)
		return config.Check{}
	}
	return info.Effective
}

// holdForCheck looks at what a harness records as its turn ends: a turn that a check
// follows says so, and its idle status is held back until checkTurn has run it.
func (e *Engine) holdForCheck(r *runtime, typ event.Type, data any) (any, bool) {
	switch d := data.(type) {
	case event.TurnEndedData:
		if typ != event.TurnEnded || d.StopReason == string(harness.StopCancelled) || d.StopReason == string(harness.StopError) {
			return data, false
		}
		c := e.checkOf(context.Background(), r.sid)
		if c.Empty() {
			return data, false
		}
		r.mu.Lock()
		r.check = &c
		r.mu.Unlock()
		d.Checking = true
		return d, false
	case event.SessionStatusData:
		r.mu.Lock()
		defer r.mu.Unlock()
		return data, typ == event.SessionStatus && r.check != nil && d.Status == string(session.StatusIdle)
	}
	return data, false
}

// checking reports a session whose turn has ended and whose check has not.
func (e *Engine) checking(sid string) bool {
	e.mu.Lock()
	r := e.runtimes[sid]
	e.mu.Unlock()
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.check != nil
}

// checkTurn runs the check the turn that just ended is held for, if any, under the turn's
// context, and lets the session be idle. ended is false for a turn that failed after all,
// which has its status already.
func (e *Engine) checkTurn(ctx context.Context, r *runtime, ended bool) {
	r.mu.Lock()
	c := r.check
	if !ended {
		r.check = nil
	}
	r.mu.Unlock()
	if c == nil || !ended {
		return
	}
	d := event.TurnCheckData{Status: event.CheckError, Command: c.Command, Error: "Something went wrong inside Freeloop. The details are in its log."}
	e.safely("a check", func() { d = e.runCheck(ctx, r, *c) })
	e.emit(r.sid, event.TurnCheck, d)
	r.mu.Lock()
	r.check = nil
	r.mu.Unlock()
	e.emit(r.sid, event.SessionStatus, event.SessionStatusData{Status: string(session.StatusIdle)})
	// A check may write files too, as one that formats does.
	if d.Status != event.CheckUnchanged {
		e.refreshGitLater(r)
	}
}

// runCheck runs a check and returns how it ended.
func (e *Engine) runCheck(ctx context.Context, r *runtime, c config.Check) event.TurnCheckData {
	d := event.TurnCheckData{Command: c.Command}
	stopped := func() event.TurnCheckData {
		d.Status = event.CheckStopped
		if e.isClosing() {
			d.Status = event.CheckInterrupted
		}
		return d
	}
	changed := e.turnChangedFiles(ctx, r)
	if ctx.Err() != nil {
		return stopped()
	}
	if !changed {
		d.Status = event.CheckUnchanged
		return d
	}
	d.Status = event.CheckRunning
	e.emit(r.sid, event.TurnCheck, d)
	// The end says what failed, and Exec keeps the start.
	out := &tailWriter{limit: 8 * checkOutput}
	res, err := r.env.Exec(ctx, environment.ExecSpec{
		Command: c.Command, Timeout: checkLimit, Live: out,
		Env: map[string]string{"FREELOOP_SESSION_ID": r.sid},
	})
	// Secrets go before the cut, which could leave half of one.
	d.Output = tail(e.redactText(out.String()), checkOutput)
	d.DurationMs = res.Duration.Milliseconds()
	switch {
	case ctx.Err() != nil:
		return stopped()
	case err != nil:
		d.Status, d.Error = event.CheckError, err.Error()
	case res.TimedOut:
		d.Status = event.CheckTimeout
	default:
		d.Status, d.ExitCode = event.CheckPassed, &res.ExitCode
		if res.ExitCode != 0 {
			d.Status = event.CheckFailed
		}
	}
	return d
}

// turnChangedFiles reports whether files changed in the turn that just ended: the folder
// against the checkpoint taken before it, which sees what a shell command changed too.
// Without a checkpoint, whether a call ran that may have changed any.
func (e *Engine) turnChangedFiles(ctx context.Context, r *runtime) bool {
	if r.turnBase != "" {
		cmp, cancel := context.WithTimeout(ctx, checkpointTimeout+time.Minute)
		defer cancel()
		changed, err := e.changedSince(cmp, r.host, r.sid, r.turnBase)
		if err == nil || ctx.Err() != nil {
			return changed
		}
		log.Printf("engine: what the turn of %s changed: %v", r.sid, err)
	}
	return e.changedFilesSince(ctx, r.sid, r.turnBegan)
}

// tailWriter keeps the last limit bytes written to it, and up to as many again before
// them.
type tailWriter struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > 2*w.limit {
		w.buf = append([]byte(nil), w.buf[len(w.buf)-w.limit:]...)
	}
	return len(p), nil
}

func (w *tailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

// exportCheck is a check's outcome for the Markdown export: its command, and the end of
// its output when it did not pass; "" for one that is running or did not run.
func exportCheck(c event.TurnCheckData) string {
	what := map[string]string{
		event.CheckPassed: "Check passed", event.CheckFailed: "Check failed", event.CheckTimeout: "Check ran out of time",
		event.CheckError: "Check could not start", event.CheckStopped: "Check stopped", event.CheckInterrupted: "Check cut off, as Freeloop quit",
	}[c.Status]
	if what == "" {
		return ""
	}
	if c.ExitCode != nil && *c.ExitCode != 0 {
		what += fmt.Sprintf(", exit code %d", *c.ExitCode)
	}
	if c.Error != "" {
		what += " (" + c.Error + ")"
	}
	shown := "$ " + c.Command
	if out := strings.TrimSpace(c.Output); out != "" && c.Status != event.CheckPassed {
		shown += "\n" + out
	}
	return "> " + what + ".\n\n" + strings.TrimSpace(fence("", shown))
}
