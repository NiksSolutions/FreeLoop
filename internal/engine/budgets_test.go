package engine

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// PRV-017: a budget adds up the priced usage of its period, for every session or one
// profile's, says what it leaves out, warns once per level, and holds the queue.
func TestBudgets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	// The schedule loop checks budgets too, on its own goroutine.
	var mu sync.Mutex
	var got []Notice
	e.onNotice = func(n Notice) { mu.Lock(); got = append(got, n); mu.Unlock() }
	noticed := func() []Notice { mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}} // a dollar a token
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 10}, {Period: config.BudgetMonth, Amount: 100, ProfileID: "other"}}
	cfg.Notifications.Enabled = true
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "s", Model: "m", ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	spend := func(d event.UsageData) {
		e.emit(ses.ID, event.UsageUpdate, d)
	}
	now := time.Now()
	spend(event.UsageData{InputTokens: 8, Model: "m"})
	spend(event.UsageData{InputTokens: 5, Model: "unpriced"})
	spend(event.UsageData{Measured: event.MeasuredNone})

	states, err := e.budgetStates(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 || states[0].Spent != 8 || states[0].Level != BudgetWarning || !states[0].Unpriced || states[0].Unreported != 1 {
		t.Errorf("the daily budget = %+v", states[0])
	}
	if states[1].Spent != 0 || states[1].Level != "" {
		t.Errorf("another profile's budget = %+v", states[1])
	}
	e.checkBudgets(ctx, now)
	e.checkBudgets(ctx, now)
	if len(noticed()) != 1 || noticed()[0].Title != "Budget nearly spent" {
		t.Errorf("notices at 80%% = %+v", noticed())
	}

	spend(event.UsageData{InputTokens: 3, Model: "m"})
	e.checkBudgets(ctx, now)
	e.checkBudgets(ctx, now)
	if len(noticed()) != 2 || noticed()[1].Title != "Budget reached" {
		t.Errorf("notices when reached = %+v", noticed())
	}

	// The queue starts nothing under it.
	if _, err := e.AddTask(config.Task{Prompt: "go", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, now)
	q, _ := e.Queue()
	if q.Tasks[0].State != config.TaskWaiting || !strings.Contains(q.Tasks[0].Note, "daily budget of $10.00 is reached") {
		t.Errorf("the queue under a reached budget = %+v", q.Tasks[0])
	}
}

// PRV-008: an adjustment, the tokens an agent's result counts and its calls did not
// show (a subagent's model, say), has no calls of its own; its tokens still cost, in the
// day's total and in a budget.
func TestAnAdjustmentAloneStillCosts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "sub", Input: 1_000_000}}
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 100}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 7, Model: "sub", Adjustment: true})
	days, err := e.Usage(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 1 || days[0].Cost != 7 {
		t.Errorf("the day's cost = %+v", days)
	}
	states, _ := e.budgetStates(ctx, time.Now())
	if len(states) != 1 || states[0].Spent != 7 {
		t.Errorf("the budget = %+v", states)
	}
}

// PRV-017: a task that names no profile is held by the budget of the profile its
// session will get, here the app's default.
func TestABudgetHoldsATaskByItsRealProfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}}
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 1, ProfileID: "main"}}
	cfg.Defaults.ProfileID = "main"
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "s", Model: "m", ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 2, Model: "m"})
	if _, err := e.AddTask(config.Task{Prompt: "go", ProjectRoot: root}); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	q, _ := e.Queue()
	if q.Tasks[0].State != config.TaskWaiting || !strings.Contains(q.Tasks[0].Note, "for profile main is reached") {
		t.Errorf("a task with no profile under main's reached budget: %+v", q.Tasks[0])
	}
}

// PRV-017: a deleted session's spend stays in its profile's budget, which still holds
// the queue.
func TestADeletedSessionsSpendStaysInItsBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}}
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 10, ProfileID: "main"}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "s", Model: "m", ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 11, Model: "m"})
	if err := e.DeleteSession(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	states, err := e.budgetStates(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].Spent != 11 || states[0].Level != BudgetReached {
		t.Errorf("the budget after the session was deleted = %+v", states)
	}
	if _, err := e.AddTask(config.Task{Prompt: "go", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	q, _ := e.Queue()
	if q.Tasks[0].State != config.TaskWaiting || !strings.Contains(q.Tasks[0].Note, "for profile main is reached") {
		t.Errorf("the queue after the session was deleted = %+v", q.Tasks[0])
	}
}

// PRV-017, HRN-012: a session switched to another profile goes on as a new session, and
// each profile's budget counts its own part, also once the sessions are deleted.
func TestASwitchedSessionChargesEachProfileItsOwnPart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	if err := e.SaveProfileYAML("other", "name: Other\nprovider: s\nmodel: m\n"); err != nil {
		t.Fatal(err)
	}
	cfg := e.Config()
	// The handoff's summary is written on model m, which has no price here.
	cfg.Prices = []config.Price{{Model: "before", Input: 1_000_000}, {Model: "after", Input: 1_000_000}}
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 10, ProfileID: "main"}, {Period: config.BudgetDay, Amount: 10, ProfileID: "other"}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	src, err := e.CreateSession(ctx, CreateSessionRequest{Title: "a", ProjectRoot: root, ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(src.ID, event.UsageUpdate, event.UsageData{InputTokens: 11, Model: "before"})
	ses, err := e.SwitchProfile(ctx, src.ID, "other")
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 3, Model: "after"})
	spent := func(when string) {
		t.Helper()
		states, err := e.budgetStates(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(states) != 2 || states[0].Spent != 11 || states[0].Level != BudgetReached || states[1].Spent != 3 || states[1].Level != "" {
			t.Errorf("%s: the budgets = %+v", when, states)
		}
	}
	spent("both sessions there")
	if err := e.DeleteSession(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	spent("the first session deleted")
	if err := e.DeleteSession(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	spent("both deleted")
}
