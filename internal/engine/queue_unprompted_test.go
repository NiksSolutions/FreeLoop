package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// prompts counts the user messages of a session.
func prompts(t *testing.T, e *Engine, sid string) int {
	t.Helper()
	evs, err := e.store.Events(context.Background(), sid, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Type == event.UserMessageChunk {
			n++
		}
	}
	return n
}

// SES-025: the app stopping between making a task's session and sending its prompt
// leaves a task that gets its prompt at the next start, in that session, whether its
// start was recorded or not; the setup of its worktree, cut off with it, runs again.
func TestTaskNeverPromptedGetsItsPrompt(t *testing.T) {
	t.Parallel()
	for name, starting := range map[string]bool{"start not recorded": true, "start recorded": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			dir, root := t.TempDir(), gitRepo(t)
			e := openQueueEngine(t, dir)
			if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
				t.Fatal(err)
			}
			ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "first", ProjectRoot: root, ProfileID: "main", Worktree: true})
			if err != nil {
				t.Fatal(err)
			}
			// As a setup cut off half way leaves it.
			e.emit(ses.ID, event.WorktreeSetup, event.WorktreeSetupData{Status: "running", Command: "x"})
			marker := filepath.Join(t.TempDir(), "setups")
			if err := e.SetProjectScripts(ctx, ses.ProjectID, config.WorktreeScripts{Setup: "echo x >> " + shPath(marker)}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			if err := config.SaveQueue(dir, config.Queue{Limit: 1, Tasks: []config.Task{
				{ID: "task_1", Title: "first", Prompt: "first", ProjectRoot: root, ProfileID: "main", Worktree: true, State: config.TaskRunning, Starting: starting, SessionID: ses.ID, AddedAt: now, StartedAt: now},
			}}); err != nil {
				t.Fatal(err)
			}
			e.Close()

			e = openQueueEngine(t, dir)
			t.Cleanup(func() { e.Close() })
			e.runQueue(ctx, time.Now())
			until(t, "the task's turn to end", func() bool {
				q, _ := e.Queue()
				e.runQueue(ctx, time.Now())
				return q.Tasks[0].State == config.TaskDone
			})
			if n := sessionCount(t, e); n != 1 {
				t.Errorf("%d sessions for one task", n)
			}
			if n := prompts(t, e, ses.ID); n != 1 {
				t.Errorf("the session got %d prompts", n)
			}
			if b, _ := os.ReadFile(marker); strings.Count(string(b), "x") != 1 {
				t.Errorf("the setup ran %d times", strings.Count(string(b), "x"))
			}
		})
	}
}

// WFL-005, SES-025: a task of a run that was stopped holds no place in the queue and does
// not start, with its session never prompted or with none; the next task takes the place.
func TestStoppedRunHoldsNoPlaceInTheQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, root := t.TempDir(), t.TempDir()
	e := openQueueEngine(t, dir)
	t.Cleanup(func() { e.Close() })
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "AFK 001-store: Store", ProjectRoot: root, ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveAFKRuns(dir, config.AFKRuns{Runs: []config.AFKRun{{ID: "afk_1", State: config.RunStopped, Steps: []config.AFKStep{}}}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	task := func(id, run, sid, state string) config.Task {
		return config.Task{ID: id, Title: id, Prompt: id, ProjectRoot: root, ProfileID: "main", RunID: run, SessionID: sid, State: state, AddedAt: now}
	}
	if err := config.SaveQueue(dir, config.Queue{Limit: 1, Tasks: []config.Task{
		task("begun", "afk_1", ses.ID, config.TaskRunning), task("waiting", "afk_1", "", config.TaskWaiting), task("next", "", "", config.TaskWaiting),
	}}); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	q, _ := e.Queue()
	if len(q.Tasks) != 1 || q.Tasks[0].ID != "next" || q.Tasks[0].State != config.TaskRunning {
		t.Fatalf("queue = %+v", q.Tasks)
	}
	if e.turnRunning(ses.ID) || !strings.Contains(e.endedBecause(ctx, ses.ID), "was stopped") {
		t.Errorf("the stopped run's session: %s", e.endedBecause(ctx, ses.ID))
	}
}

// WFL-006: a review the app made and did not ask before it was stopped is made again,
// and asked; the one never asked is not left behind.
func TestReviewNeverAskedIsMadeAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, run := stillRun(t, 1, "")
	var step config.AFKStep
	until(t, "the first review", func() bool {
		e.moveQueue()
		cur := runNow(t, e, run.ID)
		if len(cur.Steps) == 0 {
			return false
		}
		step = cur.Steps[0]
		return step.ReviewID != ""
	})
	until(t, "the first review to end", func() bool { return e.taskState(ctx, step.ReviewID) == config.TaskDone })
	work, err := e.store.GetSession(ctx, step.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	// In its place, one made and never asked.
	if err := e.DeleteSession(ctx, step.ReviewID); err != nil {
		t.Fatal(err)
	}
	unasked, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Review: " + step.Issue, ProjectRoot: work.ProjectRoot, ProfileID: "main", Mode: "plan", parent: work.ID, shareWorktree: &work})
	if err != nil {
		t.Fatal(err)
	}
	e.SetTags(ctx, unasked.ID, []string{ReviewTag})
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
		r.Steps[0].State, r.Steps[0].ReviewID = config.StepReviewing, unasked.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	until(t, "the issue to be ready for QA", func() bool {
		e.moveQueue()
		step = runNow(t, e, run.ID).Steps[0]
		return step.State == config.StepQA
	})
	if step.ReviewID == "" || step.ReviewID == unasked.ID || step.Note != "" {
		t.Errorf("step = %+v", step)
	}
	if n := prompts(t, e, step.ReviewID); n != 1 {
		t.Errorf("the review got %d prompts", n)
	}
	reviews := 0
	for _, c := range e.subagentsOf(ctx, work.ID) {
		if c.Status != session.StatusArchived {
			reviews++
		}
	}
	if reviews != 1 {
		t.Errorf("%d reviews of the issue", reviews)
	}
}
