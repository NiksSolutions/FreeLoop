package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
			holdSetups := func() {
				if err := os.WriteFile(hold, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			holdSetups()
			before := 0
			if atOnce > 1 {
				// The run's own worktree first. Its setup is held until the pass that made it
				// is over: one that ends within the pass has the pass start the issues too.
				e.moveQueue()
				os.Remove(hold)
				before = 1
				until(t, "the run's worktree", func() bool {
					done, err := e.setupEnded(runNow(t, e, run.ID).Anchor)
					return done && err == nil && setups() == before
				})
				holdSetups()
			}
			e.moveQueue()
			until(t, "each session's setup", func() bool { return setups() == before+atOnce })
			if _, err := e.StopAFK(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			os.Remove(hold)
			startsOver(e)
			e.moveQueue()
			stoppedSteps(t, e, run.ID, atOnce)
			list := issueSessions(t, e)
			if len(list) != atOnce {
				t.Fatalf("%d sessions for issues", len(list))
			}
			for _, ses := range list {
				if e.turnRunning(ses.ID) || ses.Status != session.StatusIdle {
					t.Errorf("the session %q is %s", ses.Title, ses.Status)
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
					t.Errorf("the session %q does not say why it got no prompt", ses.Title)
				}
				issue, _, _ := strings.Cut(strings.TrimPrefix(ses.Title, "AFK "), ":")
				if b, _ := os.ReadFile(filepath.Join(ses.Worktree, "backlog", "issues", issue+".md")); !strings.Contains(string(b), "status: open") {
					t.Errorf("the issue %s was worked on:\n%s", issue, b)
				}
			}
		})
	}
}

// WFL-005, SES-025: a run that ends while its issue is being started leaves nothing on the
// queue, whether the user stopped it or it ended by itself. An issue that waits then for
// another session to be made gets none.
func TestARunThatEndsDuringAStartLeavesNoTask(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(e *Engine, id string) error{
		"stopped by the user": func(e *Engine, id string) error {
			_, err := e.StopAFK(context.Background(), id)
			return err
		},
		"ended by itself": func(e *Engine, id string) error {
			e.endRunNow(id, config.RunStopped, "Its workflow is gone.")
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, run := stillRun(t, 1, "")
			e.making.Lock()
			made := sync.OnceFunc(e.making.Unlock)
			defer made()
			var begun atomic.Bool
			e.taskStarting = func(config.Task) { begun.Store(true) }
			e.moveQueue()
			until(t, "the start to begin", begun.Load)
			if err := end(e, run.ID); err != nil {
				t.Fatal(err)
			}
			made()
			startsOver(e)
			if q, _ := e.Queue(); len(q.Tasks) != 0 {
				t.Errorf("still on the queue: %+v", q.Tasks)
			}
			if list := issueSessions(t, e); len(list) != 0 {
				t.Errorf("%d sessions were made for issues of a run that had ended", len(list))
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

// WFL-005, SES-025: a paused run starts none of the issues it has queued already, and
// says so, while other tasks start; resumed, they start in their order.
func TestPausedRunStartsNoQueuedIssue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root, run := stillRun(t, 2, "Ask which name the work file should have before starting.")
	if _, err := e.SetQueue(true, 1); err != nil {
		t.Fatal(err)
	}
	until(t, "both issues to be queued", func() bool { e.moveQueue(); return len(runNow(t, e, run.ID).Steps) == 2 })
	if _, err := e.PauseAFK(ctx, run.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddTask(config.Task{Title: "another", Prompt: "hello", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetQueue(false, 1); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	e.moveQueue()
	if list := issueSessions(t, e); len(list) != 0 {
		t.Fatalf("%d issues started in a paused run", len(list))
	}
	q, _ := e.Queue()
	if len(q.Tasks) != 3 || q.Tasks[2].State == config.TaskWaiting {
		t.Errorf("the task of no run waits with the paused one's: %+v", q.Tasks)
	}
	for _, s := range runNow(t, e, run.ID).Steps {
		if s.Waiting != "the run is paused" {
			t.Errorf("%s says it waits for %q", s.Issue, s.Waiting)
		}
	}
	until(t, "the other task to end", func() bool {
		e.runQueue(ctx, time.Now())
		q, _ := e.Queue()
		return q.Tasks[2].State == config.TaskDone
	})
	if _, err := e.PauseAFK(ctx, run.ID, false); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	e.moveQueue()
	startsOver(e)
	if list := issueSessions(t, e); len(list) != 1 || !strings.HasPrefix(list[0].Title, "AFK 001-store") {
		t.Fatalf("resumed, these started: %+v", list)
	}
	if s := runNow(t, e, run.ID).Steps[1]; s.Waiting == "the run is paused" {
		t.Errorf("a resumed run's issue says it is paused: %+v", s)
	}
}
