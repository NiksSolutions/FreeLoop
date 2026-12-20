package engine

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// loseUsage makes the read of what was spent fail, as a database that stays busy
// would: the usage table goes by another name until the function it returns is called.
func loseUsage(t *testing.T, dir string) (restore func()) {
	t.Helper()
	rename := func(from, to string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(dir, "freeloop.db")+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("usage", "usage_lost")
	lost := true
	restore = func() {
		if lost {
			rename("usage_lost", "usage")
			lost = false
		}
	}
	t.Cleanup(restore)
	return restore
}

func withBudgets(t *testing.T, e *Engine, budgets ...config.Budget) {
	t.Helper()
	cfg := e.Config()
	cfg.Budgets = budgets
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
}

// PRV-017, SES-025: while what was spent cannot be read, the queue starts nothing
// under a budget and the task says that is why, not a budget's name; the pass after
// the read works again starts it.
func TestQueueHoldsWhenBudgetSpendCannotBeRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openQueueEngine(t, dir)
	t.Cleanup(func() { e.Close() })
	withBudgets(t, e, config.Budget{Period: config.BudgetDay, Amount: 10})
	if _, err := e.AddTask(config.Task{Prompt: "go", ProjectRoot: t.TempDir(), ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	restore := loseUsage(t, dir)
	if _, err := e.budgetStates(ctx, time.Now()); err == nil {
		t.Fatal("the spend was read")
	}
	for range 2 {
		e.runQueue(ctx, time.Now())
		q, _ := e.Queue()
		if q.Tasks[0].State != config.TaskWaiting || q.Tasks[0].Note != "Waiting: spend could not be read" {
			t.Fatalf("the task with the spend unread = %+v", q.Tasks[0])
		}
	}
	if n := sessionCount(t, e); n != 0 {
		t.Fatalf("%d sessions started with the spend unread", n)
	}

	// The app is closing: nothing starts, and no reason is written for it.
	if _, err := e.changeQueue(func(q *config.Queue) error { q.Tasks[0].Note = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	e.runQueue(gone, time.Now())
	if q, _ := e.Queue(); q.Tasks[0].State != config.TaskWaiting || q.Tasks[0].Note != "" {
		t.Errorf("the task after a pass that was cancelled = %+v", q.Tasks[0])
	}

	restore()
	e.runQueue(ctx, time.Now())
	q, _ := e.Queue()
	if q.Tasks[0].State == config.TaskWaiting || q.Tasks[0].Note != "" {
		t.Errorf("the task once the spend is read again = %+v", q.Tasks[0])
	}
	if n := sessionCount(t, e); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
}

// PRV-017: a read that fails holds only what a budget covers: a task of a profile no
// budget is for starts.
func TestQueueDoesNotHoldWithoutABudgetToReadFor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openQueueEngine(t, dir)
	t.Cleanup(func() { e.Close() })
	withBudgets(t, e, config.Budget{Period: config.BudgetDay, Amount: 10, ProfileID: "other"})
	if _, err := e.AddTask(config.Task{Prompt: "go", ProjectRoot: t.TempDir(), ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	restore := loseUsage(t, dir)
	started := false
	e.taskStarting = func(config.Task) { started = true; restore() }
	e.runQueue(ctx, time.Now())
	if q, _ := e.Queue(); !started || q.Tasks[0].State == config.TaskWaiting || q.Tasks[0].Note != "" {
		t.Errorf("the task no budget covers = %+v", q.Tasks[0])
	}
}

// PRV-017, WFL-005: while what was spent cannot be read, a run queues no next issue
// and does not stop; a task of it that waits keeps waiting, and the run says why.
func TestAFKRunHoldsWhenBudgetSpendCannotBeRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openQueueEngine(t, dir)
	t.Cleanup(func() { e.Close() })
	e, root := afkProject(t, e)
	withBudgets(t, e, config.Budget{Period: config.BudgetDay, Amount: 10})
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	theRun := func() config.AFKRun {
		t.Helper()
		runs, err := e.AFKRuns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			if r.ID == run.ID {
				return r
			}
		}
		t.Fatal("the run is gone")
		return config.AFKRun{}
	}

	restore := loseUsage(t, dir)
	for range 2 {
		e.runAFK(ctx, time.Now())
	}
	if r := theRun(); r.State != config.RunRunning || len(r.Steps) != 0 {
		t.Fatalf("the run with the spend unread = %+v", r)
	}
	if q, _ := e.Queue(); len(q.Tasks) != 0 {
		t.Fatalf("queued with the spend unread: %+v", q.Tasks)
	}

	restore()
	e.runAFK(ctx, time.Now())
	if r := theRun(); r.State != config.RunRunning || len(r.Steps) != 1 {
		t.Fatalf("the run once the spend is read again = %+v", r)
	}

	// Its task waits, and the read fails again: the task stays, and so does the run.
	loseUsage(t, dir)
	for range 2 {
		e.runQueue(ctx, time.Now())
		e.runAFK(ctx, time.Now())
	}
	q, _ := e.Queue()
	if len(q.Tasks) != 1 || q.Tasks[0].State != config.TaskWaiting || q.Tasks[0].Note != "Waiting: spend could not be read" {
		t.Fatalf("the run's task with the spend unread = %+v", q.Tasks)
	}
	r := theRun()
	if r.State != config.RunRunning || len(r.Steps) != 1 || r.Steps[0].State != config.StepWorking || r.Steps[0].Waiting != "Waiting: spend could not be read" {
		t.Errorf("the run with its task held = %+v", r)
	}
}
