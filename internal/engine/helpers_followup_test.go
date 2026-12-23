package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// HRN-023: a follow-up that would put one more helper to work than
// sessions.helpersAtOnce, or put one to work whose profile a budget holds, is refused
// with the reason a start gives, and the helper stays as it was. One to a helper at
// work queues.
func TestAFollowUpNeedsRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cfg := e.Config()
	one := 1
	cfg.Sessions.HelpersAtOnce = &one
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	l := &lead{gate: make(chan struct{})}
	parent := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	start := func(name string) harness.Helper {
		h, err := sub.Start(ctx, harness.HelperRequest{Description: name, Prompt: "Hello."})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	settled := func(h harness.Helper) func() bool {
		return func() bool {
			return e.helperNow(ctx, parent.ID, h.SessionID).State == harness.HelperDone && !e.turnRunning(h.SessionID)
		}
	}
	alpha := start("Alpha")
	l.gate <- struct{}{}
	until(t, "Alpha to settle", settled(alpha))
	beta := start("Beta")

	before := prompts(t, e, alpha.SessionID)
	if _, err := sub.Send(ctx, alpha.SessionID, "More."); err == nil || !strings.Contains(err.Error(), "helpersAtOnce") || !strings.Contains(err.Error(), "Beta") {
		t.Errorf("a follow-up over the cap: %v", err)
	}
	if n := prompts(t, e, alpha.SessionID); n != before || !settled(alpha)() {
		t.Errorf("the refused follow-up reached the helper: %d prompts, was %d", n, before)
	}
	if _, err := sub.Send(ctx, beta.SessionID, "More."); err != nil {
		t.Errorf("a follow-up to the one at work: %v", err)
	}
	close(l.gate)
	until(t, "Beta to answer both", func() bool { return settled(beta)() && prompts(t, e, beta.SessionID) == 2 })
	if _, err := sub.Send(ctx, alpha.SessionID, "More."); err != nil {
		t.Errorf("a follow-up with room: %v", err)
	}
	until(t, "Alpha to answer again", settled(alpha))

	cfg = e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}}
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 1, ProfileID: parent.ProfileID}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	e.emit(parent.ID, event.UsageUpdate, event.UsageData{InputTokens: 2, Model: "m"})
	if _, err := sub.Send(ctx, alpha.SessionID, "More."); err == nil || !strings.Contains(err.Error(), "is reached") {
		t.Errorf("a follow-up under a reached budget: %v", err)
	}
}
