package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// The project's check in an AFK run (HRN-024, WFL-005, WFL-007). An issue's file is the
// agent's word that it is done; in a project with a check, the check decides with it, and
// so it does for a merge that git says was made.
//
// The run reads the result from the session's transcript, where the end of its turn put it
// (turncheck.go), rather than from the turn having ended: that is also true of a session
// whose check the app was stopped under, that changed no file, or that ended before the
// project had a check. For those the run has the check run in the session, once, with its
// rounds as at a turn's end.

// uncheckedNote goes with an issue or a merge that counts without the project's check.
const uncheckedNote = "Not checked: the project's check is switched off for its session."

// checkHolds says for a run whether the project's check holds for what session sid did,
// once that is done by its file or by git. fails says why not, as the end of a sentence,
// and note what goes with the step. With wait nobody knows yet, and the run looks again
// when the session's status changes or at its next tick.
func (e *Engine) checkHolds(ctx context.Context, r config.AFKRun, sid string) (note, fails string, wait bool) {
	ses, err := e.store.GetSession(ctx, sid)
	if errors.Is(err, store.ErrNotFound) {
		// Deleted, with its transcript.
		return "", e.checkGone(ctx, r.ProjectRoot), false
	}
	if err != nil {
		return "", "", true
	}
	info, err := e.ProjectCheck(ctx, ses.ProjectID)
	if errors.Is(err, store.ErrProjectNotFound) {
		return "", "", false // the run says so before its next issue
	}
	if err != nil {
		log.Printf("engine: afk runs: the check of %s: %v", ses.ProjectRoot, err)
		return "", "", true
	}
	has := !info.Effective.Empty()
	switch {
	case ses.CheckOff && has:
		return uncheckedNote, "", false
	case ses.CheckOff:
		return "", "", false
	case !has:
		// One that is held is not switched off: going on without it would count an issue by
		// the agent's word in a project that asks for more.
		return "", info.held(ses.ProjectRoot), false
	}
	fails, again := e.lastCheck(ctx, sid)
	if !again {
		return "", fails, false
	}
	// Its turn may be going on, as one the user began since; it ends with a check.
	if e.turnRunning(sid) || e.isClosing() {
		return "", "", true
	}
	if err := e.startCheck(ctx, sid, func() error { return e.runGate(config.Task{RunID: r.ID}) }); err != nil {
		if ctx.Err() != nil || e.isClosing() {
			return "", "", true
		}
		return "", e.checkNotRun(ctx, r.ProjectRoot, sid, err), false
	}
	return "", "", true
}

// checkNotRun says why a check that could not be started in session sid does not hold. The
// session may have been deleted since the run looked it up.
func (e *Engine) checkNotRun(ctx context.Context, root, sid string, err error) string {
	if _, gone := e.store.GetSession(ctx, sid); errors.Is(gone, store.ErrNotFound) {
		return e.checkGone(ctx, root)
	}
	return "the project's check could not be run in its session" + withProblem(err.Error())
}

// checkGone says why the work of a session that was deleted does not count in the project
// at root; "" in one that has no check.
func (e *Engine) checkGone(ctx context.Context, root string) string {
	p, err := e.store.ProjectByRoot(ctx, root)
	if err != nil {
		return "" // the run says so before its next issue
	}
	if info, err := e.ProjectCheck(ctx, p.ID); err == nil && info.Effective.Empty() && info.held(root) == "" {
		return ""
	}
	return "its session is gone, and what the project's check said with it"
}

// openUnchecked opens the issue of a session that failed again, when its file says done and
// the project's check did not pass on it, and says so; "" when there is nothing to open.
func (e *Engine) openUnchecked(ctx context.Context, s config.AFKStep, sid string) string {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil || ses.CheckOff {
		return ""
	}
	info, err := e.ProjectCheck(ctx, ses.ProjectID)
	if err != nil || info.Effective.Empty() && info.held(ses.ProjectRoot) == "" {
		return ""
	}
	fails, again := e.lastCheck(ctx, sid)
	switch {
	case again:
		fails = "the project's check has not passed"
	case fails == "":
		return ""
	}
	env, err := e.localEnv(ses.WorkRoot(), nil)
	if err != nil {
		return ""
	}
	b, err := env.FS().ReadFile(s.Path)
	if err != nil || backlog.ParseIssue(s.Path, b).Status != backlog.StatusDone || leftBranch(ctx, env, ses) != "" {
		return ""
	}
	return "It is marked done, but " + fails + ". " + openAgain(ctx, env, s)
}

// lastCheck reads how the check after session sid's last turn ended: fails is empty when
// it passed, and again says that no result counts for what the session did.
func (e *Engine) lastCheck(ctx context.Context, sid string) (fails string, again bool) {
	var last *event.TurnCheckData
	// A turn that ended after that check, and how; not one in which nothing was done.
	after, stop := false, ""
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		switch ev.Type {
		case event.TurnCheck:
			var d event.TurnCheckData
			if json.Unmarshal(ev.Data, &d) != nil {
				return false
			}
			last = &d
			return d.Status != event.CheckUnchanged
		case event.TurnEnded:
			var d event.TurnEndedData
			if json.Unmarshal(ev.Data, &d) == nil && !after && !d.Silent {
				after, stop = true, d.StopReason
			}
		case event.UserMessageChunk:
			var d event.MessageChunk
			json.Unmarshal(ev.Data, &d)
			switch {
			case d.Via == HelpersVia && last != nil:
				// Nothing changed since the last check, whose result still holds.
				last, after, stop = nil, false, ""
				return false
			case d.Via == LimitVia && last != nil:
				// Nor since that one, but the limit may have cut its round off.
				last = nil
				return true
			}
			// Asked for more since the last check, which says nothing of that.
			return d.Via != CheckVia && d.Via != LimitVia
		}
		return false
	})
	switch {
	case err != nil || last == nil:
		return "", true
	case !after && last.Over():
		return checkFails(*last)
	case after && last.Status == event.CheckFailed && stop == string(harness.StopCancelled):
		return "the project's check failed, and the turn after it was stopped", false
	case after && last.Status == event.CheckFailed && stop == string(harness.StopError):
		return "the project's check failed, and the turn after it failed", false
	}
	return "", true
}

// checkFails is what a check that is over says of the work, as lastCheck returns it.
func checkFails(d event.TurnCheckData) (fails string, again bool) {
	switch d.Status {
	case event.CheckPassed:
		return "", false
	case event.CheckFailed:
		fails = "the project's check fails"
		if d.Round > 0 {
			fails = "the project's check still fails"
		}
		if d.ExitCode != nil {
			fails += fmt.Sprintf(" (exit code %d)", *d.ExitCode)
		}
		if d.Round > 0 {
			fails += fmt.Sprintf(" after %d %s", d.Round, plural(d.Round, "round", "rounds"))
		}
		if d.Held != "" {
			fails += ", and it was not sent back to its session: " + strings.TrimRight(d.Held, ".")
		}
		return fails, false
	case event.CheckTimeout:
		return "the project's check ran out of time", false
	case event.CheckError:
		return "the project's check could not start: " + strings.TrimRight(d.Error, "."), false
	case event.CheckStopped:
		return "the project's check was stopped", false
	}
	return "", true
}

// openAgain opens an issue whose file says done again, in the worktree env of its session
// or its run, and says so. The next run, what waits on the issue and the Board read the
// file, and a branch merged with it done would close an issue that is not. The commit is
// of that file alone; one the session did not commit as it is stays uncommitted with the
// rest of what it left.
func openAgain(ctx context.Context, env environment.Environment, s config.AFKStep) string {
	failed := func(err error) string {
		return fmt.Sprintf("Its file still says done, as it could not be opened again: %s.", strings.TrimRight(err.Error(), "."))
	}
	b, err := env.FS().ReadFile(s.Path)
	if err != nil {
		return failed(err)
	}
	out, err := backlog.SetStatus(b, backlog.StatusOpen)
	if err != nil {
		return failed(err)
	}
	commit := blocked(ctx, env) == "" && committedAsIs(ctx, env, s.Path) == nil
	if err := env.FS().WriteFile(s.Path, out); err != nil {
		return failed(err)
	}
	if commit {
		if err := commitBacklogFiles(ctx, env, "Open "+s.Issue+" again: the project's check does not pass", s.Path); err != nil {
			return failed(err)
		}
	}
	return "Its file says open again."
}
