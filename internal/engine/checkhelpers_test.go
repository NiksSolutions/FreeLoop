package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// leadChecked is a session on l in a trusted project whose check needs a.txt, which a
// helper writes, and counts its runs in the file ran.
func leadChecked(t *testing.T, l *lead) (s checkedSession, ran string) {
	t.Helper()
	e := openTest(t, t.TempDir())
	t.Cleanup(func() { e.Close() })
	parent := askingLeadSession(t, e, l, "accept_edits")
	allowHelpers(t, e, parent.ID)
	if _, err := e.SetProjectTrust(context.Background(), parent.ProjectRoot, true); err != nil {
		t.Fatal(err)
	}
	s = checkedSession{e: e, sid: parent.ID, root: parent.ProjectRoot}
	ran = filepath.Join(t.TempDir(), "ran")
	s.set(t, "echo x >> "+shPath(ran)+"; test -f a.txt")
	return s, ran
}

func runsIn(t *testing.T, ran string) int {
	t.Helper()
	b, _ := os.ReadFile(ran)
	return strings.Count(string(b), "x")
}

// unchecked fails for a helper or another child of the session whose turn was checked.
func (s checkedSession) unchecked(t *testing.T) {
	t.Helper()
	children := s.e.subagentsOf(context.Background(), s.sid)
	if len(children) == 0 {
		t.Error("no helper ran")
	}
	for _, c := range children {
		if got := statuses((checkedSession{e: s.e, sid: c.ID}).checks(t)); got != "" {
			t.Errorf("the turn of %q was checked: %q", c.Title, got)
		}
	}
}

// HRN-024, HRN-023: a helper's turn runs no check. A parent that waits for it within its
// turn has the check run once, when its own turn ends, though it changed nothing itself;
// so it is with the built-in agent's task.
func TestAParentIsCheckedForItsHelpers(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string][][]provider.Part{
		"wait_helpers": {{call("s1", "start_helper", map[string]any{"description": "Write", "prompt": "Write a file."})}, {call("w1", "wait_helpers", map[string]any{})}},
		"task":         {{call("t1", "task", map[string]any{"description": "Write", "prompt": "Write a file."})}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, ran := leadChecked(t, &lead{steps: steps})
			s.ask(t, "Go.")
			if got, want := s.story(t), "user end_turn passed idle"; got != want {
				t.Errorf("the parent went %q, want %q", got, want)
			}
			if n := runsIn(t, ran); n != 1 {
				t.Errorf("the check ran %d times", n)
			}
			s.unchecked(t)
		})
	}
}

// HRN-024, HRN-023: a parent that was idle when its helper ended has the check run at the
// end of the turn that reports it, whose own checkpoint already has what the helper
// changed. A helper that changed nothing has none run.
func TestAReportedHelpersChangesAreChecked(t *testing.T) {
	t.Parallel()
	for _, checkpoints := range []bool{true, false} {
		name := "checkpoints"
		if !checkpoints {
			name = "no checkpoints"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, ran := leadChecked(t, &lead{})
			s.e.mu.Lock()
			s.e.runtimes[s.sid].noCheckpoints = !checkpoints
			s.e.mu.Unlock()
			s.ask(t, "Hello.")
			for i, prompt := range []string{"Write a file.", "Look around."} {
				if _, err := s.e.StartHelper(ctx, s.sid, harness.HelperRequest{Description: "Helper", Prompt: prompt}); err != nil {
					t.Fatal(err)
				}
				until(t, "the report's turn", func() bool {
					return len(reports(t, s.e, s.sid)) == i+1 && !s.e.turnRunning(s.sid)
				})
			}
			if got, want := s.story(t), "user end_turn unchanged idle app:helpers end_turn passed idle app:helpers end_turn unchanged idle"; got != want {
				t.Errorf("the parent went\n %s\nwant\n %s", got, want)
			}
			if n := runsIn(t, ran); n != 1 {
				t.Errorf("the check ran %d times", n)
			}
			s.unchecked(t)
		})
	}
}

// HRN-024, HRN-023: a parent's turn that ends while a helper works runs no check, which
// would judge what the helper is in the middle of. The turn that reports the helper does,
// for what the parent changed too.
func TestAParentsCheckWaitsForItsHelpers(t *testing.T) {
	t.Parallel()
	l := &lead{gate: make(chan struct{}), steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "Write", "prompt": "Write a file."})},
		{call("f1", "write_file", map[string]any{"path": "b.txt", "content": "b\n"})},
	}}
	s, ran := leadChecked(t, l)
	s.set(t, "echo x >> "+shPath(ran)+"; test -f a.txt && test -f b.txt")
	s.ask(t, "Go.")
	until(t, "the notice of the helper", func() bool { return hasNotice(t, s.e, s.sid, "The project's check runs once they are done") })
	if got, want := s.story(t), "user end_turn idle"; got != want || runsIn(t, ran) != 0 {
		t.Errorf("with a helper at work the parent went %q, want %q", got, want)
	}
	close(l.gate)
	until(t, "the report's turn", func() bool { return len(reports(t, s.e, s.sid)) == 1 && !s.e.turnRunning(s.sid) })
	if got, want := s.story(t), "user end_turn idle app:helpers end_turn passed idle"; got != want {
		t.Errorf("the parent went %q, want %q", got, want)
	}
}

// HRN-024, HRN-023: a parent whose turn ended while a helper worked, and which waits for it
// in the user's next turn, gets no report. That turn's end has the check run, though it
// changed nothing itself and its own checkpoint has what was changed before it.
func TestAHelperWaitedForInALaterTurnIsChecked(t *testing.T) {
	t.Parallel()
	l := &lead{gate: make(chan struct{}), steps: [][]provider.Part{
		{call("f1", "write_file", map[string]any{"path": "b.txt", "content": "b\n"}), call("s1", "start_helper", map[string]any{"description": "Write", "prompt": "Write a file."})},
	}}
	s, ran := leadChecked(t, l)
	s.ask(t, "Go.")
	until(t, "the notice of the helper", func() bool { return hasNotice(t, s.e, s.sid, "The project's check runs once they are done") })
	// The helper writes its file, and has not ended yet.
	l.gate <- struct{}{}
	until(t, "the helper's file", func() bool { return exists(filepath.Join(s.root, "a.txt")) })
	l.mu.Lock()
	l.steps = append(l.steps, make([][]provider.Part, l.at-len(l.steps))...)
	l.steps = append(l.steps, []provider.Part{call("w1", "wait_helpers", map[string]any{})})
	l.mu.Unlock()
	if _, err := s.e.Prompt(context.Background(), s.sid, "What does it say?"); err != nil {
		t.Fatal(err)
	}
	until(t, "the parent to wait", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.at == len(l.steps)
	})
	close(l.gate)
	s.settle(t)
	if got, want := s.story(t), "user end_turn idle user end_turn passed idle"; got != want || runsIn(t, ran) != 1 {
		t.Errorf("the parent went %q, want %q; the check ran %d times", got, want, runsIn(t, ran))
	}
	// Nothing is owed from then on: a turn that changes nothing has none run.
	s.ask(t, "Thanks.")
	if n := runsIn(t, ran); n != 1 {
		t.Errorf("the check ran %d times", n)
	}
}

// HRN-023, HRN-024: a helper that settles while its parent's check runs is reported once
// that is over, however long it takes.
func TestAHelperSettlingInAParentsCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := leadChecked(t, &lead{steps: [][]provider.Part{{call("f1", "write_file", map[string]any{"path": "b.txt", "content": "b\n"})}}})
	release := filepath.Join(t.TempDir(), "release")
	s.setCheck(t, config.Check{Command: "while ! test -f " + shPath(release) + "; do sleep 0.2; done"})
	if _, err := s.e.Prompt(ctx, s.sid, "Go."); err != nil {
		t.Fatal(err)
	}
	until(t, "the check to run", func() bool { return statuses(s.checks(t)) == "running" })
	if _, err := s.e.StartHelper(ctx, s.sid, harness.HelperRequest{Description: "Helper", Prompt: "Look around."}); err != nil {
		t.Fatal(err)
	}
	until(t, "the helper to settle", func() bool {
		list := s.e.helpersOf(ctx, s.sid)
		return len(list) == 1 && list[0].State == harness.HelperDone
	})
	// Longer than the end of a turn takes to let its session go.
	time.Sleep(11 * time.Second)
	if n := len(reports(t, s.e, s.sid)); n != 0 {
		t.Errorf("%d reports during the check", n)
	}
	os.WriteFile(release, nil, 0o644)
	until(t, "the report", func() bool { return len(reports(t, s.e, s.sid)) == 1 && !s.e.turnRunning(s.sid) })
}
