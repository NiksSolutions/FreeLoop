package engine

import (
	"context"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// PRV-016: a subscribed agent's work is priced month by month, $640 of it in October;
// another agent's is not counted; a month says what it leaves out; the highest weekly
// limit of a week overlapping the month goes with it, and months before the first with
// anything to say are left out, though the month in progress always shows.
func TestSubscriptionValues(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	prices := []config.Price{{Model: "m", Input: 1_000_000}} // a dollar a token
	row := func(day, agent, model string, tokens, unreported int64) store.UsageRow {
		r := store.UsageRow{HarnessID: agent}
		r.Day, r.Model, r.InputTokens, r.Unreported = day, model, tokens, unreported
		return r
	}
	rows := []store.UsageRow{
		row("2026-12-09", "claude-code", "m", 100, 0),
		row("2026-11-14", "claude-code", "unpriced", 50, 0),
		row("2026-11-15", "claude-code", "", 0, 2),
		row("2026-10-20", "claude-code", "m", 240, 0),
		row("2026-10-03", "claude-code", "m", 400, 0),
		row("2026-10-03", "codex", "m", 1000, 0),
	}
	at := func(s string) time.Time { d, _ := time.ParseInLocation(time.DateOnly, s, time.Local); return d }
	periods := []store.LimitPeriod{
		{Source: "Claude Code", Window: "seven_day", ResetsAt: at("2026-10-12"), Peak: 64},
		{Source: "Claude Code", Window: "seven_day", ResetsAt: at("2026-11-02"), Peak: 91}, // from October 26
		{Source: "Claude Code", Window: "five_hour", ResetsAt: at("2026-11-20"), Peak: 100},
		// Use beyond the plan is not the weekly limit (GUI-028).
		{Source: "Claude Code", Window: "seven_day_overage_included", ResetsAt: at("2026-10-12"), Peak: 100},
		{Source: "Codex", Window: "seven_day", ResetsAt: at("2026-11-20"), Peak: 99},
	}
	subs := []config.Subscription{{Agent: "claude-code", Name: "Max", Price: 200}}
	got := subscriptionValues(subs, map[string]string{"claude-code": "Claude Code"}, rows, periods, prices, now)
	if len(got) != 1 || got[0].AgentName != "Claude Code" || got[0].Name != "Max" || got[0].Price != 200 {
		t.Fatalf("got %+v", got)
	}
	months := got[0].Months
	if len(months) != 3 {
		t.Fatalf("months %+v", months)
	}
	dec, nov, oct := months[0], months[1], months[2]
	if dec.Month != "2026-12" || dec.Cost != 100 || dec.DaysGone != 10 || dec.DaysIn != 31 || dec.WeeklyPeak != -1 {
		t.Errorf("December, in progress: %+v", dec)
	}
	if nov.Month != "2026-11" || nov.Cost != 0 || !nov.Unpriced || nov.Unreported != 2 || nov.DaysGone != 30 || nov.WeeklyPeak != 91 {
		t.Errorf("November: %+v", nov)
	}
	if oct.Month != "2026-10" || oct.Cost != 640 || oct.Unpriced || oct.DaysGone != 31 || oct.WeeklyPeak != 91 {
		t.Errorf("October: %+v", oct)
	}

	// An agent with no work yet shows the month in progress alone; its preset gone, its ID.
	got = subscriptionValues([]config.Subscription{{Agent: "gone", Price: 20}}, nil, rows, periods, prices, now)
	if len(got[0].Months) != 1 || got[0].Months[0].Month != "2026-12" || got[0].Months[0].Cost != 0 || got[0].AgentName != "gone" {
		t.Errorf("no work: %+v", got)
	}
}

// PRV-016: the engine reads the subscriptions from the settings and today's work from
// the store, under the agent's name from its preset.
func TestSubscriptionsFromTheStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	if got, err := e.Subscriptions(ctx); err != nil || len(got) != 0 {
		t.Fatalf("none declared: %+v, %v", got, err)
	}
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}}
	cfg.Subscriptions = []config.Subscription{{Agent: "claude-code", Price: 100}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 7, Model: "m"})
	got, err := e.Subscriptions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].AgentName != "Claude Code" || len(got[0].Months) != 1 || got[0].Months[0].Cost != 7 {
		t.Errorf("got %+v", got)
	}

	// The month keeps a deleted session's work.
	if err := e.DeleteSession(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = e.Subscriptions(ctx); err != nil || len(got) != 1 || len(got[0].Months) != 1 || got[0].Months[0].Cost != 7 {
		t.Errorf("after the session was deleted: %+v, %v", got, err)
	}
}
