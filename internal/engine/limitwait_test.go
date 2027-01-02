package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// An AFK run at a limit of its agent's account (WFL-005, WFL-007): it waits for the reset
// and goes on in the same session.

// account is the scripted agent on an account with a limit. refuse says what a session's
// nth call is refused with, for the stage it plays: "afk 001-store", "review" or "merge".
type account struct {
	*scripted.Provider
	refuse func(stage string, n int) error
	mu     sync.Mutex
	calls  map[string]int
}

var issueInPrompt = regexp.MustCompile(`backlog/issues/([\w-]+)\.md`)

func (a *account) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	first := req.Messages[0].Parts[0].Text
	stage := "review"
	if name, _, ok := strings.Cut(strings.TrimPrefix(first, "# Workflow stage: "), "\n"); ok && strings.HasPrefix(first, "# Workflow stage: ") {
		stage = strings.TrimSpace(name)
	}
	if m := issueInPrompt.FindStringSubmatch(first); m != nil && stage == "afk" {
		stage += " " + m[1]
	}
	a.mu.Lock()
	a.calls[stage]++
	n := a.calls[stage]
	a.mu.Unlock()
	if err := a.refuse(stage, n); err != nil {
		return nil, err
	}
	return a.Provider.Stream(ctx, req)
}

// count is how many calls a stage's sessions have made.
func (a *account) count(stage string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls[stage]
}

// onAccount gives e's scripted agent an account that refuses what refuse says.
func onAccount(e *Engine, refuse func(stage string, n int) error) *account {
	a := &account{Provider: scripted.New("s"), refuse: refuse, calls: map[string]int{}}
	e.mu.Lock()
	e.providers.built["s"].p = a
	e.mu.Unlock()
	return a
}

// usedUp is what a call is refused with at Claude Code's 5-hour limit.
func usedUp(resets time.Time) error {
	return &provider.LimitError{Source: "Claude Code", Label: "5-hour limit", Resets: resets}
}

// untilThen is what a session at that limit waits for, as the queue and a run say it.
func untilThen(resets time.Time) string {
	return "Claude Code's 5-hour limit is at 100 % until " + resets.Local().Format("Mon 15:04")
}

// moveAt moves the queue and the runs of an engine without a schedule loop on, as at now,
// and waits for what it started.
func moveAt(e *Engine, now time.Time) {
	ctx := context.Background()
	e.runQueue(ctx, now)
	startsOver(e)
	e.runAFK(ctx, now)
	e.runQueue(ctx, now)
	startsOver(e)
}

// moveRunAt is moveRun as at another time.
func moveRunAt(t *testing.T, e *Engine, id string, now time.Time, what string, ok func(r config.AFKRun) bool) config.AFKRun {
	t.Helper()
	deadline := time.Now().Add(runWait)
	for {
		moveAt(e, now)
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

// openStill opens an engine without a schedule loop on the data folder dir.
func openStill(t *testing.T, dir, home string, mem secrets.Store) *Engine {
	t.Helper()
	e, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// refuseAt refuses the nth call of a stage's sessions, until resets.
func refuseAt(at string, call int, resets time.Time) func(stage string, n int) error {
	return func(stage string, n int) error {
		if stage == at && n == call {
			return usedUp(resets)
		}
		return nil
	}
}

func nothingRefused(string, int) error { return nil }

// needsAttention reports session sid in the attention view.
func needsAttention(t *testing.T, e *Engine, sid string) bool {
	t.Helper()
	items, err := e.Attention(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(items, func(it AttentionItem) bool { return it.Session.ID == sid && it.QA == nil })
}

// limitedRun is stillRun on an account that refuses what refuse says.
func limitedRun(t *testing.T, atOnce int, more string, refuse func(stage string, n int) error) (*Engine, *account, config.AFKRun) {
	t.Helper()
	e, _, run := stillRun(t, atOnce, more)
	return e, onAccount(e, refuse), run
}

// waitsAt says that a step of a run waits, for what.
func waitsAt(what string) func(r config.AFKRun) bool {
	return func(r config.AFKRun) bool {
		return ended(r) || slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.Waiting == what })
	}
}

// waitingStep is the step of a run that waits, for what.
func waitingStep(t *testing.T, r config.AFKRun, what string) config.AFKStep {
	t.Helper()
	i := slices.IndexFunc(r.Steps, func(s config.AFKStep) bool { return s.Waiting == what })
	if i < 0 || r.State != config.RunRunning {
		t.Fatalf("no step of the run waits for %q: %+v", what, r)
	}
	return r.Steps[i]
}

// runTasksLeft are the tasks of a run that the queue still holds back.
func runTasksLeft(t *testing.T, e *Engine, id string) []config.Task {
	t.Helper()
	q, err := e.Queue()
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(q.Tasks, func(task config.Task) bool { return task.RunID != id || task.State != config.TaskWaiting })
}

// limitStages are the sessions of a run that can stop at a limit: which call of which
// stage is refused, in a run of how many issues at once, the state its step waits in, and
// how the session went by then.
var limitStages = []struct {
	name, stage  string
	call, atOnce int
	state        string
	session      func(s config.AFKStep) string
}{
	{"an issue", "afk 001-store", 2, 1, config.StepWorking, func(s config.AFKStep) string { return s.SessionID }},
	{"a review", "review", 1, 1, config.StepReviewing, func(s config.AFKStep) string { return s.ReviewID }},
	{"a merge", "merge", 1, 2, config.StepMerging, func(s config.AFKStep) string { return s.MergeID }},
}

// WFL-005, WFL-007: an issue, a review or a merge whose session its agent refused at a limit
// stays in progress, and says which limit and until when. Nothing is sent before the reset,
// also not after a restart of the app; then the same session gets one message, as the app's
// own, and the run goes on as if nothing had happened.
func TestARunWaitsOutALimit(t *testing.T) {
	t.Parallel()
	for _, c := range limitStages {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
			e, root := afkProject(t, openStill(t, dir, home, mem))
			defer func() { e.Close() }()
			independent(t, root, "", "")
			resets := time.Now().Add(2 * time.Hour)
			a := onAccount(e, refuseAt(c.stage, c.call, resets))
			run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: c.atOnce})
			if err != nil {
				t.Fatal(err)
			}
			run = moveRun(t, e, run.ID, "the limit", waitsAt(untilThen(resets)))
			s := waitingStep(t, run, untilThen(resets))
			sid := c.session(s)
			if s.State != c.state || s.Note != "" || sid == "" {
				t.Fatalf("at the limit the step is %+v", s)
			}
			if !hasNotice(t, e, sid, "goes on in this session by itself") {
				t.Error("the session does not say that it goes on by itself")
			}
			still := func(when string) {
				t.Helper()
				for range 3 {
					moveAt(e, resets.Add(-time.Minute))
				}
				if got := checksOf(t, e, sid); got != "user error idle" {
					t.Errorf("%s the session went %q", when, got)
				}
				if s := waitingStep(t, runNow(t, e, run.ID), untilThen(resets)); c.session(s) != sid || s.State != c.state {
					t.Errorf("%s the step is %+v", when, s)
				}
				if left := runTasksLeft(t, e, run.ID); len(left) != 1 || left[0].SessionID != sid || !left[0].GoOn {
					t.Errorf("%s the queue holds %+v", when, left)
				}
				if needsAttention(t, e, sid) {
					t.Errorf("%s a session that goes on by itself needs attention", when)
				}
			}
			still("before the reset")
			if n := a.count(c.stage); n != c.call {
				t.Errorf("%d calls before the reset, want %d", n, c.call)
			}
			e.Close()
			e = openStill(t, dir, home, mem)
			withScript(e, "s")
			onAccount(e, nothingRefused)
			still("after a restart")

			run = moveRunAt(t, e, run.ID, resets.Add(limitMargin+time.Second), "the run's end", ended)
			if run.State != config.RunFinished || len(run.Steps) != 2 {
				t.Fatalf("after the reset the run is %+v", run)
			}
			for _, done := range run.Steps {
				if done.State != config.StepQA || done.ReviewID == "" || done.Waiting != "" || done.Note != "" {
					t.Errorf("after the reset a step is %+v", done)
				}
			}
			if now := run.Latest(s.Issue); c.session(*now) != sid {
				t.Errorf("another session went on: %+v", now)
			}
			if got, want := checksOf(t, e, sid), "user error idle app:limit end_turn idle"; got != want {
				t.Errorf("the session went %q, want %q", got, want)
			}
			if left := runTasksLeft(t, e, run.ID); len(left) != 0 {
				t.Errorf("still on the queue: %+v", left)
			}
			// What a handoff would carry on is what the session was asked, not the app's
			// message (HRN-020).
			evs, _ := e.store.Events(ctx, sid, 0)
			if got := lastRequest(evs); got == "" || strings.Contains(got, "Note from FreeLoop") {
				t.Errorf("the last request is %q", got)
			}
		})
	}
}

// WFL-005: refused again after the reset, the session waits for the new one.
func TestARunIsRefusedAgainAfterTheReset(t *testing.T) {
	t.Parallel()
	first, second := time.Now().Add(2*time.Hour), time.Now().Add(7*time.Hour)
	e, a, run := limitedRun(t, 1, "", func(stage string, n int) error {
		switch {
		case stage == "afk 001-store" && n == 2:
			return usedUp(first)
		case stage == "afk 001-store" && n == 3:
			return usedUp(second)
		}
		return nil
	})
	moveRun(t, e, run.ID, "the limit", waitsAt(untilThen(first)))
	run = moveRunAt(t, e, run.ID, first.Add(limitMargin+time.Second), "the next limit", waitsAt(untilThen(second)))
	sid := waitingStep(t, run, untilThen(second)).SessionID
	// OQ-071: a computer is not kept awake for a limit that resets in seven hours, until six
	// are left.
	for in, want := range map[time.Duration]bool{0: false, 2 * time.Hour: true} {
		if got := e.runGoesOn(context.Background(), time.Now().Add(in)); got != want {
			t.Errorf("in %v the run goes on without the user: %v, want %v", in, got, want)
		}
	}
	for range 3 {
		moveAt(e, second.Add(-time.Minute))
	}
	if n := a.count("afk 001-store"); n != 3 {
		t.Errorf("%d calls before the second reset, want 3", n)
	}
	run = moveRunAt(t, e, run.ID, second.Add(limitMargin+time.Second), "the run's end", ended)
	if run.State != config.RunFinished || len(run.Steps) != 2 || run.Steps[0].State != config.StepQA {
		t.Errorf("after the second reset the run is %+v", run)
	}
	if got, want := checksOf(t, e, sid), "user error idle app:limit error idle app:limit end_turn idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
}

// WFL-005, WFL-007: refused with no reset to come, a session has nothing to wait for: the run
// stops, and its reason names the limit. What the refusal kept from being reviewed is the
// user's to check, and says that nobody reviewed it.
func TestARunStopsAtALimitWithoutAReset(t *testing.T) {
	t.Parallel()
	const why = "Claude Code's 5-hour limit is used up, and the agent did not say when it resets"
	for _, c := range limitStages {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, a, run := limitedRun(t, c.atOnce, "", refuseAt(c.stage, c.call, time.Time{}))
			run = moveRun(t, e, run.ID, "the run's end", ended)
			if run.State != config.RunStopped || !strings.Contains(run.Reason, why) {
				t.Fatalf("run = %+v", run)
			}
			i := slices.IndexFunc(run.Steps, func(s config.AFKStep) bool { return strings.Contains(s.Note, why) })
			if i < 0 {
				t.Fatalf("no step names the limit: %+v", run.Steps)
			}
			s, state := run.Steps[i], config.StepFailed
			if c.state == config.StepReviewing {
				state = config.StepQA
				if !strings.HasPrefix(s.Note, "Not reviewed: ") {
					t.Errorf("the issue says %q", s.Note)
				}
			}
			if s.State != state || s.Waiting != "" {
				t.Errorf("step = %+v", s)
			}
			for range 3 {
				moveAt(e, time.Now().Add(24*time.Hour))
			}
			if n := a.count(c.stage); n != c.call {
				t.Errorf("%d calls, want %d", n, c.call)
			}
			if left := runTasksLeft(t, e, run.ID); len(left) != 0 {
				t.Errorf("still on the queue: %+v", left)
			}
		})
	}
}

// WFL-005, WFL-007: a run that waits at a limit sends nothing while it is paused, also after
// the reset, and says so; stopped, it sends nothing any more, leaves nothing on the queue,
// and its issue says what it waited for.
func TestAWaitingRunIsPausedAndStopped(t *testing.T) {
	t.Parallel()
	for _, c := range limitStages {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			resets := time.Now().Add(2 * time.Hour)
			after := resets.Add(limitMargin + time.Second)
			e, _, run := limitedRun(t, c.atOnce, "", refuseAt(c.stage, c.call, resets))
			run = moveRun(t, e, run.ID, "the limit", waitsAt(untilThen(resets)))
			sid := c.session(waitingStep(t, run, untilThen(resets)))
			// GUI-027: quitting interrupts nothing, and keeps the run from going on.
			quits := func(when string, runs int) {
				t.Helper()
				if q := e.CheckQuit(ctx); q.Runs != runs || !q.Empty() {
					t.Errorf("%s quitting asks about %+v, want %d runs", when, q, runs)
				}
				// OQ-071: the same runs keep the computer awake, whose limit resets today.
				if got := e.runGoesOn(ctx, time.Now()); got != (runs > 0) {
					t.Errorf("%s the run goes on without the user: %v", when, got)
				}
			}
			quits("waiting,", 1)
			if _, err := e.PauseAFK(ctx, run.ID, true); err != nil {
				t.Fatal(err)
			}
			quits("paused,", 0)
			for range 3 {
				moveAt(e, after)
			}
			paused := runNow(t, e, run.ID)
			if !slices.ContainsFunc(paused.Steps, func(s config.AFKStep) bool { return c.session(s) == sid && s.Waiting == runPausedNote }) {
				t.Errorf("paused, the run is %+v", paused)
			}
			if _, err := e.PauseAFK(ctx, run.ID, false); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				moveAt(e, resets)
			}
			waitingStep(t, runNow(t, e, run.ID), untilThen(resets))
			stopped, err := e.StopAFK(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			quits("stopped,", 0)
			if !needsAttention(t, e, sid) {
				t.Error("stopped, the session that failed does not need attention")
			}
			if left := runTasksLeft(t, e, run.ID); len(left) != 0 {
				t.Errorf("stopped, it leaves on the queue: %+v", left)
			}
			for range 3 {
				moveAt(e, after)
			}
			if got := checksOf(t, e, sid); got != "user error idle" {
				t.Errorf("the session went %q", got)
			}
			if stopped.State != config.RunStopped || stopped.Reason != "You stopped it." {
				t.Errorf("run = %+v", stopped)
			}
			i := slices.IndexFunc(stopped.Steps, func(s config.AFKStep) bool { return c.session(s) == sid })
			if s := stopped.Steps[i]; s.State != config.StepFailed || !strings.Contains(s.Note, "the run was stopped while") || !strings.Contains(s.Note, untilThen(resets)) || s.Waiting != "" {
				t.Errorf("step = %+v", s)
			}
		})
	}
}

// WFL-005, WFL-007, PRV-017: a budget reached while a run waits at a limit stops it, as one
// reached before an issue starts does: nothing more is sent.
func TestABudgetStopsARunThatWaits(t *testing.T) {
	t.Parallel()
	for _, c := range limitStages {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			resets := time.Now().Add(2 * time.Hour)
			e, _, run := limitedRun(t, c.atOnce, "", refuseAt(c.stage, c.call, resets))
			run = moveRun(t, e, run.ID, "the limit", waitsAt(untilThen(resets)))
			sid := c.session(waitingStep(t, run, untilThen(resets)))
			cfg := e.Config()
			cfg.Prices = []config.Price{{Model: "spent", Input: 1_000_000}} // a dollar a token
			cfg.Budgets = []config.Budget{{Period: config.BudgetMonth, Amount: 10}}
			if _, err := e.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "s", Model: "spent", ProfileID: "main"})
			if err != nil {
				t.Fatal(err)
			}
			e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 11, Model: "spent"})
			run = moveRun(t, e, run.ID, "the run's end", ended)
			const why = "budget of $10.00 is reached"
			if run.State != config.RunStopped || !strings.Contains(run.Reason, "udget") || !strings.Contains(run.Reason, why) {
				t.Fatalf("run = %+v", run)
			}
			i := slices.IndexFunc(run.Steps, func(s config.AFKStep) bool { return c.session(s) == sid })
			s, state := run.Steps[i], config.StepFailed
			if c.state == config.StepReviewing {
				state = config.StepQA
			}
			if s.State != state || !strings.Contains(s.Note, why) || s.Waiting != "" {
				t.Errorf("step = %+v", s)
			}
			for range 3 {
				moveAt(e, resets.Add(limitMargin+time.Second))
			}
			if got := checksOf(t, e, sid); got != "user error idle" {
				t.Errorf("the session went %q", got)
			}
			if left := runTasksLeft(t, e, run.ID); len(left) != 0 {
				t.Errorf("still on the queue: %+v", left)
			}
		})
	}
}

// WFL-007: git says whether an issue is merged, however its merge session ended: one refused
// after the merge was made has nothing to wait for.
func TestAMergeRefusedAfterItWasMade(t *testing.T) {
	t.Parallel()
	e, _, run := limitedRun(t, 2, "", refuseAt("merge", 2, time.Now().Add(2*time.Hour)))
	run = moveRun(t, e, run.ID, "the run's end", func(r config.AFKRun) bool {
		return ended(r) || slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.Waiting != "" })
	})
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	for _, s := range run.Steps {
		if s.State != config.StepQA || s.Note != "" {
			t.Errorf("step = %+v", s)
		}
	}
}

// WFL-007: in a run of several issues at once each session waits for its own limit, and the
// others go on: they are reviewed and brought into the run's branch meanwhile.
func TestOneOfTwoIssuesWaitsForItsLimit(t *testing.T) {
	t.Parallel()
	resets := time.Now().Add(2 * time.Hour)
	e, _, run := limitedRun(t, 2, "", refuseAt("afk 001-store", 2, resets))
	run = moveRun(t, e, run.ID, "the other issue", func(r config.AFKRun) bool {
		s := r.Latest("002-search")
		return ended(r) || s != nil && s.State == config.StepQA && waitsAt(untilThen(resets))(r)
	})
	if s := waitingStep(t, run, untilThen(resets)); s.Issue != "001-store" || s.State != config.StepWorking {
		t.Fatalf("waiting: %+v", s)
	}
	if s := run.Latest("002-search"); s.Merge != config.MergeFastForward {
		t.Errorf("the other issue: %+v", s)
	}
	run = moveRunAt(t, e, run.ID, resets.Add(limitMargin+time.Second), "the run's end", ended)
	if s := run.Latest("001-store"); run.State != config.RunFinished || s.State != config.StepQA || s.Merge != config.MergeSession {
		t.Errorf("after the reset the run is %+v", run)
	}
}

// WFL-005: the user may go on in the session before the run does: what they send ends the
// wait, and the run follows the session from there without a message of its own.
func TestTheUserGoesOnBeforeTheRun(t *testing.T) {
	t.Parallel()
	resets := time.Now().Add(2 * time.Hour)
	e, _, run := limitedRun(t, 1, "", refuseAt("afk 001-store", 2, resets))
	run = moveRun(t, e, run.ID, "the limit", waitsAt(untilThen(resets)))
	sid := waitingStep(t, run, untilThen(resets)).SessionID
	if _, err := e.Prompt(context.Background(), sid, "It has room again."); err != nil {
		t.Fatal(err)
	}
	run = moveRun(t, e, run.ID, "the run's end", ended)
	if run.State != config.RunFinished || len(run.Steps) != 2 || run.Steps[0].State != config.StepQA || run.Steps[0].SessionID != sid {
		t.Errorf("run = %+v", run)
	}
	if got, want := checksOf(t, e, sid), "user error idle user end_turn idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
}

// WFL-005: a session that cannot go on after the reset fails its issue with the reason, once.
func TestASessionThatCannotGoOnFails(t *testing.T) {
	t.Parallel()
	for _, c := range limitStages {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
			e, root := afkProject(t, openStill(t, dir, home, mem))
			defer func() { e.Close() }()
			independent(t, root, "", "")
			resets := time.Now().Add(2 * time.Hour)
			onAccount(e, refuseAt(c.stage, c.call, resets))
			run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: c.atOnce})
			if err != nil {
				t.Fatal(err)
			}
			run = moveRun(t, e, run.ID, "the limit", waitsAt(untilThen(resets)))
			s := waitingStep(t, run, untilThen(resets))
			sid := c.session(s)
			e.Close()
			// Its provider is gone.
			e = openStill(t, dir, home, mem)
			after := resets.Add(limitMargin + time.Second)
			run = moveRunAt(t, e, run.ID, after, "the step's end", func(r config.AFKRun) bool {
				now := r.Latest(s.Issue)
				return ended(r) || !now.InProgress()
			})
			for range 3 {
				moveAt(e, after)
			}
			if got := checksOf(t, e, sid); got != "user error idle" {
				t.Errorf("the session went %q", got)
			}
			evs, _ := e.store.Events(ctx, sid, 0)
			failed := 0
			for _, ev := range evs {
				if ev.Type == event.Error && strings.Contains(string(ev.Data), "provider") {
					failed++
				}
			}
			if failed != 1 {
				t.Errorf("it failed to start %d times", failed)
			}
			now := run.Latest(s.Issue)
			if c.state == config.StepReviewing {
				if now.State != config.StepQA || now.Note != "Its review failed; see the review session." {
					t.Errorf("step = %+v", now)
				}
				return
			}
			if run = runNow(t, e, run.ID); run.State != config.RunStopped || now.State != config.StepFailed || !strings.Contains(run.Reason, "provider") {
				t.Errorf("run = %+v", run)
			}
		})
	}
}

// limitAgent is an engine with the reference ACP agent as the profile "agent", which
// reports a limit as Claude Code's adapter does, and a project whose first issue says first.
func limitAgent(t *testing.T, first string) (*Engine, string) {
	t.Helper()
	e, root := afkProject(t, openStill(t, t.TempDir(), t.TempDir(), secrets.NewMemory()))
	t.Cleanup(func() { e.Close() })
	agentProfile(t, e)
	// What the agent edits in each of its turns.
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	independent(t, root, first, "")
	return e, root
}

// markDone marks an issue done in the worktree of the session that works on it, as an agent
// does that this test has none of.
const markDone = "sed 's/status: open/status: done/' backlog/issues/001-store.md > done.tmp && cat done.tmp > backlog/issues/001-store.md && rm done.tmp"

// HRN-020, WFL-005: an external agent's refusal, as Claude Code's adapter answers a prompt
// at a limit of its account, is waited out: from the protocol's error to the session that
// goes on.
func TestARunWaitsOutAnExternalAgentsLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	resets := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	refusal := fmt.Sprintf(`FAIL {"code":-32003,"message":"You've hit your session limit","data":{"errorKind":"rate_limit","poolId":"five_hour","meterId":"five_hour","resetsAt":%q,"rateLimit":{"rateLimitType":"five_hour","resetsAt":%d,"status":"rejected"}}}`, resets.UTC().Format(time.RFC3339), resets.Unix())
	e, root := limitAgent(t, refusal)
	checkRuns(t, e, root, markDone, 0)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, ProfileID: "agent", ReviewProfileID: "main", Allow: afkAllow, Issues: []string{"001-store"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "Reference agent's 5-hour limit is at 100 % until " + resets.Local().Format("Mon 15:04")
	run = moveRun(t, e, run.ID, "the limit", func(r config.AFKRun) bool { return ended(r) || len(r.Steps) == 1 && r.Steps[0].Waiting != "" })
	sid := waitingStep(t, run, want).SessionID
	run = moveRunAt(t, e, run.ID, resets.Add(limitMargin+time.Second), "the run's end", ended)
	if run.State != config.RunFinished || run.Steps[0].State != config.StepQA || run.Steps[0].ReviewID == "" {
		t.Errorf("after the reset the run is %+v", run)
	}
	if got, want := checksOf(t, e, sid), "user error idle app:limit end_turn passed idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
}

// WFL-005, HRN-024: a failed check that a limit kept from going back to its session goes
// back after the reset, as the round it is.
func TestARunWaitsWithAFailedCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := limitAgent(t, "")
	again, warned := filepath.Join(t.TempDir(), "again"), filepath.Join(t.TempDir(), "warned")
	// The first time it marks the issue done, waits until the limit is near, and fails.
	checkRuns(t, e, root, "test -e "+shPath(again)+" && exit 0; echo x > "+shPath(again)+"; "+markDone+"; while [ ! -e "+shPath(warned)+" ]; do sleep 0.05; done; echo two tests fail; exit 4", 2)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, ProfileID: "agent", ReviewProfileID: "main", Allow: afkAllow, Issues: []string{"001-store"}})
	if err != nil {
		t.Fatal(err)
	}
	run = moveRun(t, e, run.ID, "the check", func(r config.AFKRun) bool { return ended(r) || len(r.Steps) == 1 && exists(again) })
	run = moveRun(t, e, run.ID, "the session", func(r config.AFKRun) bool { return r.Steps[0].SessionID != "" })
	sid := run.Steps[0].SessionID
	resets := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	e.emit(sid, event.LimitUpdate, event.LimitData{Source: "Reference agent", Windows: []event.LimitWindow{
		{ID: "five_hour", Label: "5-hour limit", UsedPercent: 95, ResetsAt: resets.Unix(), Status: "warning"}}})
	if err := os.WriteFile(warned, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := "Reference agent's 5-hour limit is at 95 % until " + resets.Local().Format("Mon 15:04")
	run = moveRun(t, e, run.ID, "the limit", func(r config.AFKRun) bool { return ended(r) || r.Steps[0].Waiting != "" })
	waitingStep(t, run, want)
	for range 3 {
		moveAt(e, resets.Add(-time.Minute))
	}
	if got, want := checksOf(t, e, sid), "user end_turn failed idle"; got != want {
		t.Errorf("before the reset the session went %q, want %q", got, want)
	}
	run = moveRunAt(t, e, run.ID, resets.Add(limitMargin+time.Second), "the run's end", ended)
	if run.State != config.RunFinished || run.Steps[0].State != config.StepQA || strings.Contains(run.Steps[0].Note, "check") {
		t.Errorf("after the reset the run is %+v", run)
	}
	if got, want := checksOf(t, e, sid), "user end_turn failed idle app:check end_turn passed idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
	s := checkedSession{e: e, sid: sid}
	if sent := s.sent(t); len(sent) != 1 || !strings.Contains(sent[0], "two tests fail") {
		t.Errorf("the agent was told %q", sent)
	}
	if checks := s.checks(t); checks[len(checks)-1].Round != 1 {
		t.Errorf("the last check is of round %d, want 1", checks[len(checks)-1].Round)
	}
}

// WFL-005: the demo agent's own limit, which resets after a few seconds, so that a run that
// waits can be tried in the app.
func TestTheDemoAgentReachesALimit(t *testing.T) {
	t.Parallel()
	e, _, run := stillRun(t, 1, scripted.LimitMarker)
	run = moveRun(t, e, run.ID, "the limit", func(r config.AFKRun) bool { return ended(r) || len(r.Steps) == 1 && r.Steps[0].Waiting != "" })
	if w := run.Steps[0].Waiting; !strings.HasPrefix(w, "Demo's 5-hour limit is at 100 % until ") {
		t.Fatalf("run = %+v", run)
	}
	run = moveRunAt(t, e, run.ID, time.Now().Add(limitMargin+time.Minute), "the run's end", ended)
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	for _, s := range run.Steps {
		if got, want := checksOf(t, e, s.SessionID), "user error idle app:limit end_turn idle"; s.State != config.StepQA || got != want {
			t.Errorf("%s is %s and went %q, want %q", s.Issue, s.State, got, want)
		}
	}
}

// WFL-005, HRN-020, HRN-024: which sessions stopped at a limit they can wait for, read from
// what they recorded.
func TestWhichSessionsStoppedAtALimit(t *testing.T) {
	t.Parallel()
	soon := time.Now().Add(time.Hour).Truncate(time.Second)
	refusal := func(resets int64) event.LimitData {
		return event.LimitData{Source: "Claude Code", Refused: "five_hour", Windows: []event.LimitWindow{
			{ID: "seven_day", Label: "Weekly limit", UsedPercent: 40, ResetsAt: soon.Add(48 * time.Hour).Unix(), Status: "allowed"},
			{ID: "five_hour", Label: "5-hour limit", UsedPercent: 100, ResetsAt: resets, Status: "rejected"}}}
	}
	refused := func(resets int64) []any {
		return []any{event.MessageChunk{}, nil, refusal(resets), event.ErrorData{Message: "refused"}, event.UsageData{}, event.TurnEndedData{StopReason: "error"}}
	}
	held := func(round int, until int64) []any {
		return []any{event.MessageChunk{}, nil, event.TurnEndedData{StopReason: "end_turn"},
			event.TurnCheckData{Status: event.CheckFailed, Round: round, Rounds: 2, Held: "Claude Code's 5-hour limit is at 95 % until Mon 10:00.", HeldUntil: until}}
	}
	for _, c := range []struct {
		name string
		evs  []any
		// next is when it goes on; zero for one that says no reset. stops is false for a
		// session that did not stop at a limit.
		stops, check bool
		next         time.Time
	}{
		{name: "refused", evs: refused(soon.Unix()), stops: true, next: soon.Add(limitMargin)},
		{name: "refused, no reset said", evs: refused(0), stops: true},
		{name: "refused, a reset long past", evs: refused(soon.Add(-24 * time.Hour).Unix()), stops: true},
		{name: "a round held back", evs: held(0, soon.Unix()), stops: true, check: true, next: soon.Add(limitMargin)},
		{name: "a round held back by a budget", evs: held(0, 0)},
		{name: "no rounds left", evs: held(2, soon.Unix())},
		{name: "failed for another reason", evs: []any{event.MessageChunk{}, nil, event.ErrorData{Message: "the network is gone"}, event.TurnEndedData{StopReason: "error"}}},
		{name: "a limit reported, and another failure", evs: []any{event.MessageChunk{}, nil, event.LimitData{Source: "Claude Code", Windows: []event.LimitWindow{{ID: "five_hour", UsedPercent: 100, ResetsAt: soon.Unix(), Status: "rejected"}}}, event.TurnEndedData{StopReason: "error"}}},
		{name: "stopped by the user", evs: []any{event.MessageChunk{}, nil, refusal(soon.Unix()), event.TurnEndedData{StopReason: "cancelled"}}},
		{name: "asked again since", evs: append(refused(soon.Unix()), event.MessageChunk{}, nil, event.TurnEndedData{StopReason: "end_turn"})},
		{name: "did not start since", evs: append(refused(soon.Unix()), event.ErrorData{Message: "its provider is gone"})},
		{name: "continued elsewhere", evs: append(refused(soon.Unix()), event.HandedOffData{Reason: "limit"})},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := builtinChecked(t, "")
			two := 2
			s.setCheck(t, config.Check{Command: "exit 1", Rounds: &two})
			for _, d := range c.evs {
				typ := event.TurnStarted
				switch d.(type) {
				case event.MessageChunk:
					typ = event.UserMessageChunk
				case event.LimitData:
					typ = event.LimitUpdate
				case event.ErrorData:
					typ = event.Error
				case event.UsageData:
					typ = event.UsageUpdate
				case event.TurnEndedData:
					typ = event.TurnEnded
				case event.TurnCheckData:
					typ = event.TurnCheck
				case event.HandedOffData:
					typ = event.HandedOff
				default:
					d = struct{}{}
				}
				s.e.emit(s.sid, typ, d)
			}
			stop, err := s.e.stoppedAtLimit(context.Background(), s.sid)
			if err != nil || (stop != nil) != c.stops {
				t.Fatalf("stop = %+v, %v; want one: %v", stop, err, c.stops)
			}
			if stop != nil && (!stop.next.Equal(c.next) || (stop.check != nil) != c.check || !strings.Contains(stop.why, "5-hour limit")) {
				t.Errorf("stop = %+v", stop)
			}
		})
	}
}
