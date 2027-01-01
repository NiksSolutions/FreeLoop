package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// An AFK run in a project with a check (HRN-024, WFL-005, WFL-007): an issue is done when
// its file says so and the check passes.

// checkRuns gives the project at root a check with rounds rounds.
func checkRuns(t *testing.T, e *Engine, root, command string, rounds int) {
	t.Helper()
	if err := e.SetProjectCheck(context.Background(), mustProject(t, e, root).ID, config.Check{Command: command, Rounds: &rounds}); err != nil {
		t.Fatal(err)
	}
}

// checksOf is how the checks of a session went, and what it was sent.
func checksOf(t *testing.T, e *Engine, sid string) string {
	t.Helper()
	return checkedSession{e: e, sid: sid}.story(t)
}

// issueFileIn is an issue as a worktree has it, and whether that is committed.
func issueFileIn(t *testing.T, dir, id string) (backlog.Issue, bool) {
	t.Helper()
	rel := "backlog/issues/" + id + ".md"
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return backlog.ParseIssue(rel, b), gitIn(t, dir, "status", "--porcelain", "--", rel) == ""
}

// moveRun moves the queue and the runs of an engine without a schedule loop on, until ok.
func moveRun(t *testing.T, e *Engine, id, what string, ok func(r config.AFKRun) bool) config.AFKRun {
	t.Helper()
	deadline := time.Now().Add(runWait)
	for {
		e.moveQueue()
		r := runNow(t, e, id)
		if ok(r) {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited too long for %s: %+v", what, r)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func ended(r config.AFKRun) bool { return !r.Active() }

// WFL-005, HRN-024: an issue whose check passes goes to its review as without one. The
// check runs once for each issue, in the run's worktree, and not for the reviews.
func TestARunsIssuesAreCheckedOnce(t *testing.T) {
	t.Parallel()
	e, root := afkEngine(t)
	ran := filepath.Join(t.TempDir(), "ran")
	checkRuns(t, e, root, "test -f work/001-store.txt && pwd >> "+shPath(ran), 3)
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	for _, s := range run.Steps {
		if s.State != config.StepQA || s.ReviewID == "" || s.Note != "" {
			t.Errorf("step %+v", s)
		}
		if got, want := checksOf(t, e, s.SessionID), "user end_turn passed idle"; got != want {
			t.Errorf("%s went %q, want %q", s.Issue, got, want)
		}
		if got := checksOf(t, e, s.ReviewID); strings.Contains(got, "passed") {
			t.Errorf("a review was checked: %q", got)
		}
	}
	b, _ := os.ReadFile(ran)
	if lines := strings.Fields(string(b)); len(lines) != 2 || !strings.Contains(lines[0], filepath.Base(run.Worktree)) {
		t.Errorf("the check ran in %q, want twice in %s", lines, run.Worktree)
	}
}

// WFL-005, HRN-024: an issue marked done whose check still fails after the last round
// failed. The run stops with the reason before its review and the next issue, and the
// issue's file, which the next run, Send back and what waits on it read, is open again.
func TestAnIssueWhoseCheckFailsStopsTheRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	checkRuns(t, e, root, "echo two tests fail; exit 4", 1)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || len(run.Steps) != 1 {
		t.Fatalf("run = %+v", run)
	}
	s := run.Steps[0]
	if s.State != config.StepFailed || s.ReviewID != "" || s.EndedAt.IsZero() {
		t.Errorf("step = %+v", s)
	}
	for _, part := range []string{"marked done", "check still fails", "exit code 4", "after 1 round"} {
		if !strings.Contains(s.Note, part) || !strings.Contains(run.Reason, part) {
			t.Errorf("%q is not in the note %q and the reason %q", part, s.Note, run.Reason)
		}
	}
	if got, want := checksOf(t, e, s.SessionID), "user end_turn failed>round app:check end_turn failed idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
	is, committed := issueFileIn(t, run.Worktree, s.Issue)
	if is.Status != backlog.StatusOpen || !committed {
		t.Errorf("the issue is %s in the run's worktree, committed %v", is.Status, committed)
	}
	if log := gitIn(t, run.Worktree, "log", "-1", "--format=%s"); !strings.Contains(log, "Open 001-store again") {
		t.Errorf("the last commit is %q", log)
	}
	// The work itself stays, for whoever looks at it.
	if !exists(filepath.Join(run.Worktree, "work", "001-store.txt")) {
		t.Error("the issue's work is gone")
	}
	// Merged as it is, its branch does not call the issue done.
	gitIn(t, root, "merge", "-q", run.Branch)
	for _, it := range boardRow(t, e, root).Issues {
		if it.State == backlog.Done || it.ID == "002-search" && it.State != backlog.Blocked {
			t.Errorf("after the merge %s is %s", it.ID, it.State)
		}
	}
}

// WFL-005, HRN-024: only a check that passed counts: one that ran out of time, could not
// start or was stopped does not say that the work holds.
func TestWhatARunMakesOfACheck(t *testing.T) {
	t.Parallel()
	code := 4
	turn := func(stop string) []any { return []any{nil, event.TurnEndedData{StopReason: stop}} }
	for _, c := range []struct {
		name string
		evs  []any
		// fails is part of what is said, "" for a check that holds; again for one that is
		// to be run by the run.
		fails string
		again bool
	}{
		{name: "passed", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckPassed})},
		{name: "failed and shown", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, ExitCode: &code}), fails: "check fails (exit code 4)"},
		{name: "held", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, ExitCode: &code, Rounds: 3, Held: "the budget is reached"}), fails: "not sent back to its session: the budget is reached"},
		{name: "timeout", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckTimeout}), fails: "ran out of time"},
		{name: "could not start", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckError, Error: "no shell here."}), fails: "could not start: no shell here"},
		{name: "stopped", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckStopped}), fails: "was stopped"},
		{name: "round stopped", evs: append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, Sent: event.SentRound},
			event.MessageChunk{Via: CheckVia}), turn("cancelled")...), fails: "failed, and the turn after it was stopped"},
		{name: "round failed", evs: append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, Sent: event.SentRound},
			event.MessageChunk{Via: CheckVia}), turn("error")...), fails: "failed, and the turn after it failed"},
		{name: "no check", evs: turn("end_turn"), again: true},
		{name: "unchanged", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckUnchanged}), again: true},
		{name: "the app quit", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckInterrupted}), again: true},
		{name: "helpers changed nothing since", evs: append(append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckPassed}, event.MessageChunk{Via: HelpersVia}), turn("end_turn")...),
			event.TurnCheckData{Status: event.CheckUnchanged})},
		{name: "helpers changed nothing since a failure", evs: append(append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, ExitCode: &code}, event.MessageChunk{Via: HelpersVia}), turn("end_turn")...),
			event.TurnCheckData{Status: event.CheckUnchanged}), fails: "check fails (exit code 4)"},
		{name: "went on after a limit", evs: append(append(turn("error"), event.MessageChunk{Via: LimitVia}), append(turn("end_turn"), event.TurnCheckData{Status: event.CheckPassed})...)},
		{name: "a round cut off by a limit changed nothing since", evs: append(append(append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, Sent: event.SentRound},
			event.MessageChunk{Via: CheckVia}), turn("error")...), event.MessageChunk{Via: LimitVia}), append(turn("end_turn"), event.TurnCheckData{Status: event.CheckUnchanged})...), again: true},
		{name: "a round cut off by a limit and then stopped", evs: append(append(append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckFailed, Sent: event.SentRound},
			event.MessageChunk{Via: CheckVia}), turn("error")...), event.MessageChunk{Via: LimitVia}), turn("cancelled")...), fails: "failed, and the turn after it was stopped"},
		{name: "nothing done since", evs: append(turn("end_turn"), event.TurnCheckData{Status: event.CheckPassed}, nil, event.TurnEndedData{StopReason: "end_turn", Silent: true})},
		{name: "a message since", evs: append(append(turn("end_turn"), event.TurnCheckData{Status: event.CheckPassed}, event.MessageChunk{}), turn("cancelled")...), again: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := builtinChecked(t, "")
			for _, d := range c.evs {
				switch d := d.(type) {
				case event.TurnEndedData:
					s.e.emit(s.sid, event.TurnEnded, d)
				case event.TurnCheckData:
					s.e.emit(s.sid, event.TurnCheck, d)
				case event.MessageChunk:
					s.e.emit(s.sid, event.UserMessageChunk, d)
				default:
					s.e.emit(s.sid, event.TurnStarted, struct{}{})
				}
			}
			fails, again := s.e.lastCheck(context.Background(), s.sid)
			if again != c.again || (fails == "") != (c.fails == "") || !strings.Contains(fails, c.fails) {
				t.Errorf("fails %q, again %v; want %q, %v", fails, again, c.fails, c.again)
			}
		})
	}
}

// WFL-005, HRN-024: a session that ended before the project had a check was not checked:
// the run has the check run once for it, and a failure goes back to the agent as at a
// turn's end, whose rounds are checked also when they change nothing.
func TestARunChecksASessionThatWasNot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name, command string
		rounds        int
		state, story  string
	}{
		{"passes", "", 1, config.StepReviewing, "user end_turn idle failed>round app:check end_turn passed idle"},
		{"fails", "exit 1", 1, config.StepFailed, "user end_turn idle failed>round app:check end_turn failed idle"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1, ScheduleInterval: -1})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { e.Close() })
			e, root := afkProject(t, e)
			run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
			if err != nil {
				t.Fatal(err)
			}
			// No further than to the session's start: the run's next look takes an issue as
			// done whose session is by then, as a short one may be.
			var sid string
			moveRun(t, e, run.ID, "the issue's session", func(config.AFKRun) bool {
				for _, task := range must(e.Queue())(t).Tasks {
					sid = task.SessionID
				}
				return sid != ""
			})
			until(t, "its turn to end", func() bool { return e.taskState(ctx, sid) == config.TaskDone })
			if c.command == "" {
				c.command = failsOnce(t)
			}
			checkRuns(t, e, root, c.command, c.rounds)
			run = moveRun(t, e, run.ID, "the check", func(r config.AFKRun) bool { return r.Steps[0].State != config.StepWorking })
			if run.Steps[0].State != c.state {
				t.Errorf("step = %+v", run.Steps[0])
			}
			if got := checksOf(t, e, sid); got != c.story {
				t.Errorf("the session went\n %s\nwant\n %s", got, c.story)
			}
		})
	}
}

// WFL-005, HRN-024: an app stopped during a check runs it again when it comes back, before
// the issue counts, whether it had time to say so or was killed under the run's own check.
func TestACheckTheAppWasStoppedUnderRunsAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
	open := func() *Engine {
		e, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1, ScheduleInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e, root := afkProject(t, open())
	defer func() { e.Close() }()
	began := filepath.Join(t.TempDir(), "began")
	slow := "test -f " + shPath(began) + " && exit 0; echo x > " + shPath(began) + "; sleep 120"
	checkRuns(t, e, root, slow, 1)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	moveRun(t, e, run.ID, "the check to run", func(config.AFKRun) bool { return exists(began) })
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	// Killed under the check the run asks for: nothing says how that ended.
	os.Remove(began)
	e = open()
	withScript(e, "s")
	run = moveRun(t, e, run.ID, "the check to run again", func(config.AFKRun) bool { return exists(began) })
	sid := run.Steps[0].SessionID
	if run.Steps[0].State != config.StepWorking {
		t.Errorf("before its check the step is %+v", run.Steps[0])
	}
	if got, want := checksOf(t, e, sid), "user end_turn interrupted idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
	e.Close()
	e = open()
	withScript(e, "s")
	run = moveRun(t, e, run.ID, "the review", func(r config.AFKRun) bool { return r.Steps[0].State != config.StepWorking })
	if run.Steps[0].State != config.StepReviewing {
		t.Errorf("after its check the step is %+v", run.Steps[0])
	}
	if got, want := checksOf(t, e, sid), "user end_turn interrupted idle interrupted idle passed idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
}

// HRN-024: the user can switch the check off for an issue's session as for any other: the
// issue then counts by its file, and the step says that it was not checked. A check that
// waits for approval is not switched off, so an issue does not count without it.
func TestARunWithoutTheCheckOfItsProject(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("switched off", func(t *testing.T) {
		t.Parallel()
		s := builtinChecked(t, "")
		s.setCheck(t, config.Check{Command: "exit 1"})
		if err := s.e.SetSessionCheck(ctx, s.sid, false); err != nil {
			t.Fatal(err)
		}
		note, fails, wait := s.e.checkHolds(ctx, config.AFKRun{}, s.sid)
		if !strings.Contains(note, "Not checked") || fails != "" || wait {
			t.Errorf("note %q, fails %q, wait %v", note, fails, wait)
		}
		s.setCheck(t, config.Check{})
		if note, _, _ := s.e.checkHolds(ctx, config.AFKRun{}, s.sid); note != "" {
			t.Errorf("without a check it says %q", note)
		}
	})
	t.Run("waits for approval", func(t *testing.T) {
		t.Parallel()
		s := builtinChecked(t, "")
		file := filepath.Join(s.root, ProjectDir, config.CheckFileName)
		os.MkdirAll(filepath.Dir(file), 0o755)
		for text, want := range map[string]string{"command: make test\n": "waits for your approval", "comand: make test\n": "has a mistake in it"} {
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, fails, wait := s.e.checkHolds(ctx, config.AFKRun{}, s.sid); !strings.Contains(fails, want) || wait {
				t.Errorf("%q: fails %q, wait %v", text, fails, wait)
			}
		}
	})
}

// WFL-007, HRN-024: a run of several issues at once winds down at an issue whose check
// fails, and the one in flight goes on to its end.
func TestAParallelRunWindsDownAtAFailedCheck(t *testing.T) {
	t.Parallel()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	checkRuns(t, e, root, "test ! -f work/001-store.txt", 0)
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || !strings.Contains(run.Reason, "001-store is marked done, but the project's check fails (exit code 1)") {
		t.Fatalf("run = %+v", run)
	}
	states := map[string]string{}
	for _, s := range run.Steps {
		states[s.Issue] = s.State
	}
	if states["001-store"] != config.StepFailed || states["002-search"] != config.StepQA {
		t.Errorf("steps = %+v", run.Steps)
	}
}

// WFL-007, HRN-024: a merge whose check still fails after the last round is a failed
// merge, though git has it: the step says so, the issue is open again on the run's branch,
// and nothing more is merged onto it.
func TestAMergeWhoseCheckFailsIsAFailedMerge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nprd: drafts")
	commitBacklog(t, root)
	// Each issue holds alone; what a merge made of two of them does not.
	checkRuns(t, e, root, `if git rev-parse --quiet --verify "HEAD^2"; then echo they do not fit; exit 1; fi`, 1)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 3})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || len(run.Steps) != 3 {
		t.Fatalf("run = %+v", run)
	}
	var forwarded, broke, left *config.AFKStep
	for i := range run.Steps {
		switch s := &run.Steps[i]; {
		case s.State == config.StepQA:
			forwarded = s
		case s.MergeID != "":
			broke = s
		default:
			left = s
		}
	}
	if forwarded == nil || broke == nil || left == nil || broke.State != config.StepFailed || left.State != config.StepFailed {
		t.Fatalf("steps = %+v", run.Steps)
	}
	if forwarded.Merge != config.MergeFastForward || broke.Merge != config.MergeSession || left.Merge != "" {
		t.Errorf("steps = %+v", run.Steps)
	}
	for _, part := range []string{broke.Issue + " is merged into the run's branch " + run.Branch, "check still fails", "after 1 round"} {
		if !strings.Contains(run.Reason, part) {
			t.Errorf("the reason %q lacks %q", run.Reason, part)
		}
	}
	if !strings.Contains(left.Note, "not merged") || !strings.Contains(left.Note, broke.Issue) {
		t.Errorf("the issue left out says %q", left.Note)
	}
	if got, want := checksOf(t, e, broke.MergeID), "user end_turn failed>round app:check end_turn failed idle"; got != want {
		t.Errorf("the merge session went %q, want %q", got, want)
	}
	if n := len(mergeSessions(t, e)); n != 1 {
		t.Errorf("%d merge sessions", n)
	}
	for _, s := range []*config.AFKStep{forwarded, broke} {
		is, committed := issueFileIn(t, run.Worktree, s.Issue)
		want := backlog.StatusDone
		if s == broke {
			want = backlog.StatusOpen
		}
		if is.Status != want || !committed {
			t.Errorf("%s is %s on the run's branch, committed %v", s.Issue, is.Status, committed)
		}
	}
	if exists(filepath.Join(run.Worktree, "work", left.Issue+".txt")) {
		t.Errorf("%s was merged onto a branch that fails its check", left.Issue)
	}
	if ses, err := e.store.GetSession(ctx, broke.SessionID); err != nil || ses.Status == session.StatusArchived {
		t.Errorf("the session of the failed merge: %+v %v", ses, err)
	}
	if !slices.Contains(broke.Merges(), broke.MergeID) {
		t.Errorf("merges = %v", broke.Merges())
	}
}

// noRounds is the scripted agent, whose turn on a failed check ends in an error.
type noRounds struct{ *scripted.Provider }

func (p noRounds) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	for _, m := range req.Messages {
		if len(m.Parts) > 0 && strings.HasPrefix(m.Parts[0].Text, "Note from FreeLoop") {
			return nil, errors.New("the network is gone")
		}
	}
	return p.Provider.Stream(ctx, req)
}

// WFL-005, HRN-024: an issue marked done whose check failed, and whose session then ended
// in an error, is not done: the run says both, and its file is open again.
func TestAnIssueWhoseRoundFailsIsNotDone(t *testing.T) {
	t.Parallel()
	e, root := afkEngine(t)
	e.mu.Lock()
	e.providers.built["s"].p = noRounds{scripted.New("s")}
	e.mu.Unlock()
	checkRuns(t, e, root, "exit 4", 2)
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || len(run.Steps) != 1 || run.Steps[0].State != config.StepFailed {
		t.Fatalf("run = %+v", run)
	}
	for _, part := range []string{"marked done", "the project's check failed, and the turn after it failed", "open again"} {
		if !strings.Contains(run.Steps[0].Note, part) || !strings.Contains(run.Reason, part) {
			t.Errorf("%q is not in the note %q and the reason %q", part, run.Steps[0].Note, run.Reason)
		}
	}
	if is, committed := issueFileIn(t, run.Worktree, run.Steps[0].Issue); is.Status != backlog.StatusOpen || !committed {
		t.Errorf("the issue is %s in the run's worktree, committed %v", is.Status, committed)
	}
}

// WFL-007, HRN-024: a merge session deleted while its merge is checked takes what the check
// says with it. The run does not wait for it, and does not count the merge.
func TestAMergeWhoseSessionIsDeleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	// Without a check, git alone says that a merge was made.
	if note, fails, wait := e.checkHolds(ctx, config.AFKRun{ProjectRoot: mustProject(t, e, root).Root}, "ses_gone"); note != "" || fails != "" || wait {
		t.Errorf("without a check: note %q, fails %q, wait %v", note, fails, wait)
	}
	independent(t, root, "", "")
	checkRuns(t, e, root, `if git rev-parse --quiet --verify "HEAD^2"; then sleep 60; fi`, 1)
	const gone = "its session is gone, and what the project's check said with it"
	if _, fails, wait := e.checkHolds(ctx, config.AFKRun{ProjectRoot: mustProject(t, e, root).Root}, "ses_gone"); fails != gone || wait {
		t.Errorf("with a check: fails %q, wait %v", fails, wait)
	}
	// Deleted after the run looked it up, so that the check could not start in it.
	if fails := e.checkNotRun(ctx, mustProject(t, e, root).Root, "ses_gone", store.ErrNotFound); fails != gone {
		t.Errorf("deleted before its check started: %q", fails)
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	var merge string
	untilWithin(t, runWait, "the merge's check", func() bool {
		for _, ses := range mergeSessions(t, e) {
			if e.checking(ses.ID) {
				merge = ses.ID
			}
		}
		return merge != ""
	})
	if err := e.DeleteSession(ctx, merge); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	// The run may look between the check's end and the session's.
	if run.State != config.RunStopped || !strings.Contains(run.Reason, gone) && !strings.Contains(run.Reason, "the project's check was stopped") {
		t.Errorf("run = %+v", run)
	}
}

// WFL-007, HRN-024: a check may write files, as one that formats does. A merge whose check
// passed is merged with them, and they are on the run's branch.
func TestAMergeIsKeptWithWhatItsCheckWrote(t *testing.T) {
	t.Parallel()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	checkRuns(t, e, root, `if git rev-parse --quiet --verify "HEAD^2"; then echo formatted >> work/001-store.txt; fi`, 1)
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished {
		t.Fatalf("run = %+v", run)
	}
	for _, s := range run.Steps {
		if s.State != config.StepQA {
			t.Errorf("step %+v", s)
		}
	}
	if got := gitIn(t, run.Worktree, "show", "HEAD:work/001-store.txt"); !strings.Contains(got, "formatted") {
		t.Errorf("the run's branch has %q", got)
	}
	if got := gitIn(t, run.Worktree, "status", "--porcelain"); got != "" {
		t.Errorf("left uncommitted: %s", got)
	}
}

// WFL-005, HRN-024: the plan of a run says which check it will use; a project without one
// is offered its own commands, as commands that run, and the one chosen becomes its check
// in the app when the run starts.
func TestAPlanOffersAProjectsCommandsAsItsCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	e, root := afkProject(t, e)
	for name, text := range map[string]string{"Makefile": "test:\n\ttrue\ntest-slow:\n\ttrue\n", "go.mod": "module x\n", "Cargo.toml": ""} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plan := func() AFKPlan {
		t.Helper()
		p, err := e.PrepareAFK(ctx, root, "")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan()
	want := []string{"make test", "go test ./...", "go vet ./...", "go build ./...", "cargo test", "cargo check"}
	if p.Problem != "" || !p.Check.Effective.Empty() || !slices.Equal(p.CheckOffers, want) {
		t.Fatalf("problem %q, check %+v, offers %q; want %q", p.Problem, p.Check.Effective, p.CheckOffers, want)
	}
	id := mustProject(t, e, root).ID
	app := func() config.Check {
		info, err := e.ProjectCheck(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return info.App
	}
	if _, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Check: "make deploy"}); err == nil || !app().Empty() {
		t.Errorf("a command that was not offered: %v, the check is %+v", err, app())
	}
	// A limit set before the command stays.
	checkRuns(t, e, root, "", 1)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Check: "go test ./..."})
	if err != nil {
		t.Fatal(err)
	}
	if c := app(); c.Command != "go test ./..." || c.RoundLimit() != 1 {
		t.Errorf("the project's check is %+v", c)
	}
	if _, err := e.StopAFK(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if p := plan(); p.Check.Effective.Command != "go test ./..." || len(p.CheckOffers) != 0 {
		t.Errorf("with a check: %+v, offers %q", p.Check.Effective, p.CheckOffers)
	}
	if _, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Check: "make test"}); err == nil || app().Command != "go test ./..." {
		t.Errorf("a run replaced the project's check: %v, %+v", err, app())
	}
}

// WFL-005, HRN-024: a project's own check that waits for approval or has a mistake in it
// is a problem named before the start; one set in the app runs meanwhile.
func TestAPlanNamesACheckThatWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	file := filepath.Join(root, ProjectDir, config.CheckFileName)
	os.MkdirAll(filepath.Dir(file), 0o755)
	for _, c := range []struct {
		text, problem string
		waits         bool
	}{
		{"command: make test\n", "waits for your approval in Settings", true},
		{"comand: make test\n", "has a mistake in it", false},
	} {
		if err := os.WriteFile(file, []byte(c.text), 0o644); err != nil {
			t.Fatal(err)
		}
		p, err := e.PrepareAFK(ctx, root, "")
		if err != nil || !strings.Contains(p.Problem, c.problem) || p.CheckWaits != c.waits || len(p.CheckOffers) != 0 {
			t.Errorf("%q: %v, problem %q, waits %v, offers %q", c.text, err, p.Problem, p.CheckWaits, p.CheckOffers)
		}
		if _, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root}); err == nil {
			t.Error("a run started without the check its project asks for")
		}
	}
	checkRuns(t, e, root, "make check", 0)
	if p, err := e.PrepareAFK(ctx, root, ""); err != nil || p.Problem != "" || p.Check.Effective.Command != "make check" {
		t.Errorf("with a check of the app's: %v, %q, %+v", err, p.Problem, p.Check.Effective)
	}
}
