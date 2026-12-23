package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// stillRun starts a run in an engine without a schedule loop, whose passes the test
// makes itself with moveQueue. prepare changes the backlog before it is committed.
func stillRun(t *testing.T, atOnce int, more string, prepare ...func(root string)) (*Engine, string, config.AFKRun) {
	t.Helper()
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	e, root := afkProject(t, e)
	for _, p := range prepare {
		p(root)
	}
	independent(t, root, more, more)
	allow := afkAllow
	if atOnce > 1 {
		allow = afkAllowMerge
	}
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, AtOnce: atOnce, Allow: allow})
	if err != nil {
		t.Fatal(err)
	}
	return e, root, run
}

// issueSessions are the sessions of a run's issues, by the title of their tasks.
func issueSessions(t *testing.T, e *Engine) []session.Session {
	t.Helper()
	list, err := e.store.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(list, func(s session.Session) bool { return !strings.HasPrefix(s.Title, "AFK 0") })
}

// stoppedSteps checks each step of a stopped run says it was stopped, and that nothing
// of the run is on the queue.
func stoppedSteps(t *testing.T, e *Engine, id string, n int) {
	t.Helper()
	run := runNow(t, e, id)
	if run.State != config.RunStopped || run.Reason != "You stopped it." || len(run.Steps) != n {
		t.Fatalf("run = %+v", run)
	}
	for _, s := range run.Steps {
		if s.State != config.StepFailed || !strings.Contains(s.Note, "the run was stopped") {
			t.Errorf("step %+v", s)
		}
	}
	if q, _ := e.Queue(); len(q.Tasks) != 0 {
		t.Errorf("still on the queue: %+v", q.Tasks)
	}
}

// WFL-005, WFL-007: a run stopped while an issue's session is being set up sends that
// session no prompt when its setup is over.
func TestStoppedRunSendsNoPromptAfterASetup(t *testing.T) {
	t.Parallel()
	for name, atOnce := range map[string]int{"one at a time": 1, "two at once": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, root, run := stillRun(t, atOnce, "")
			hold, began := filepath.Join(t.TempDir(), "hold"), filepath.Join(t.TempDir(), "began")
			setup := "echo x >> " + shPath(began) + "; while [ -e " + shPath(hold) + " ]; do sleep 0.05; done"
			if err := e.SetProjectScripts(ctx, mustProject(t, e, root).ID, config.WorktreeScripts{Setup: setup}); err != nil {
				t.Fatal(err)
			}
			setups := func() int {
				b, _ := os.ReadFile(began)
				return strings.Count(string(b), "x")
			}
			before := 0
			if atOnce > 1 {
				// The run's own worktree first, whose setup nothing holds.
				e.moveQueue()
				before = 1
				until(t, "the run's worktree", func() bool {
					done, err := e.setupEnded(runNow(t, e, run.ID).Anchor)
					return done && err == nil && setups() == before
				})
			}
			if err := os.WriteFile(hold, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			moved := make(chan struct{})
			go func() { defer close(moved); e.moveQueue() }()
			until(t, "a session's setup", func() bool { return setups() > before })
			if _, err := e.StopAFK(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			os.Remove(hold)
			<-moved
			e.moveQueue()
			stoppedSteps(t, e, run.ID, atOnce)
			// With two at once the second had no session yet, and gets none.
			list := issueSessions(t, e)
			if len(list) != 1 {
				t.Fatalf("%d sessions for issues", len(list))
			}
			ses := list[0]
			if e.turnRunning(ses.ID) || ses.Status != session.StatusIdle {
				t.Errorf("the session is %s", ses.Status)
			}
			evs, _ := e.store.Events(ctx, ses.ID, 0)
			said := false
			for _, ev := range evs {
				switch ev.Type {
				case event.HistoryMessage, event.AgentMessageChunk, event.ToolCall:
					t.Fatalf("the agent had the prompt: %s %s", ev.Type, ev.Data)
				case event.Notice:
					said = said || strings.Contains(string(ev.Data), "ended before this session started")
				}
			}
			if !said {
				t.Error("the session does not say why it got no prompt")
			}
			if b, _ := os.ReadFile(filepath.Join(ses.Worktree, "backlog", "issues", "001-store.md")); !strings.Contains(string(b), "status: open") {
				t.Errorf("the issue was worked on:\n%s", b)
			}
		})
	}
}

// WFL-005, WFL-007: a session that began before the run was stopped and that its step
// does not name yet is stopped with it.
func TestStoppedRunStopsASessionItsStepDoesNotName(t *testing.T) {
	t.Parallel()
	for name, atOnce := range map[string]int{"one at a time": 1, "two at once": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, _, run := stillRun(t, atOnce, "Ask which name the work file should have before starting.")
			e.moveQueue()
			until(t, "the sessions to ask", func() bool { return len(e.PendingPermissions()) == atOnce })
			for _, s := range runNow(t, e, run.ID).Steps {
				if s.SessionID != "" {
					t.Fatalf("the step names its session already: %+v", s)
				}
			}
			if _, err := e.StopAFK(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			stoppedSteps(t, e, run.ID, atOnce)
			list := issueSessions(t, e)
			if len(list) != atOnce {
				t.Fatalf("%d sessions", len(list))
			}
			for _, ses := range list {
				until(t, "the turn to end", func() bool { return !e.turnRunning(ses.ID) })
				if why := e.endedBecause(ctx, ses.ID); !strings.Contains(why, "was stopped") {
					t.Errorf("the session's turn %s", why)
				}
			}
			if p := e.PendingPermissions(); len(p) != 0 {
				t.Errorf("still asking: %+v", p)
			}
		})
	}
}
