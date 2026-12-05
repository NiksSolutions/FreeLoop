package engine

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// WFL-015, PRV-008: a run's calls are priced as the Usage page prices them, each at
// the price that held on its day, so a price change does not reprice what was spent
// before it.
func TestRunCostPricesEachDay(t *testing.T) {
	prices := []config.Price{
		{Model: "m", From: "2026-12-01", Input: 4},
		{Model: "m", Input: 2},
	}
	million := func(model string) store.Used { return store.Used{Model: model, Input: 1_000_000, Calls: 1} }
	part := priceCalls(prices, []usedOn{
		{day: "2026-11-30", u: million("m")},
		{day: "2026-12-01", u: million("m")},
		{day: "2026-12-02", u: million("m")},
	})
	if part.Cost != 10 || part.Unpriced || len(part.Models) != 1 || part.Models[0].Cost != 10 || !part.Models[0].Priced {
		t.Errorf("part = %+v", part)
	}
	part = priceCalls(prices, []usedOn{
		{day: "2026-11-30", u: million("m")},
		{day: "2026-11-30", u: million("other")},
	})
	if part.Cost != 2 || !part.Unpriced || len(part.Models) != 2 || part.Models[1].Priced {
		t.Errorf("with an unpriced model: %+v", part)
	}
}

// WFL-015, PRV-008: a run's sessions are read as the Usage page reads them
// (store.UsageReader). A report of the context's size, which an external agent sends as
// it works and which names no model, used nothing, so it does not make a priced run
// unpriced; a call naming no model after a change counts under the new one.
func TestRunCostReadsUsageAsTheUsagePageDoes(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	session := func(events ...any) string {
		t.Helper()
		ses, err := e.store.CreateSession(ctx, session.Session{Title: "agent", HarnessID: "claude-code"})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range events {
			typ := event.UsageUpdate
			if _, ok := d.(event.ModelChangedData); ok {
				typ = event.ModelChanged
			}
			b, _ := json.Marshal(d)
			if _, err := e.store.Append(ctx, ses.ID, typ, b); err != nil {
				t.Fatal(err)
			}
		}
		return ses.ID
	}
	prices := []config.Price{{Model: "m", Input: 2}, {Model: "n", Input: 3}}
	reported := session(event.UsageData{InputTokens: 1_000_000, Model: "m"}, event.UsageData{ContextTokens: 5_000, ContextWindow: 200_000})
	if part := e.sessionCost(ctx, prices, time.Time{}, reported); part.Unpriced || part.Cost != 2 || len(part.Models) != 1 {
		t.Errorf("with a report of the context's size: %+v", part)
	}
	changed := session(event.UsageData{InputTokens: 1_000_000, Model: "m"}, event.ModelChangedData{Model: "n"}, event.UsageData{InputTokens: 1_000_000})
	if part := e.sessionCost(ctx, prices, time.Time{}, changed); part.Unpriced || part.Cost != 5 || len(part.Models) != 2 || part.Models[1].Model != "n" {
		t.Errorf("after a change of model: %+v", part)
	}
}

// WFL-015, SES-009, PRV-008: a fork starts with events copied from its source, whose
// usage was counted there. A run counts it once: in the source when the source is in
// the run, never again in the fork, and not at all when only the fork is; the fork's
// own calls count.
func TestRunCostCountsAForksCopiedUsageOnce(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 2}, {Model: "n", Input: 3}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	usage := func(sid string, d event.UsageData) {
		t.Helper()
		b, _ := json.Marshal(d)
		if _, err := e.store.Append(ctx, sid, event.UsageUpdate, b); err != nil {
			t.Fatal(err)
		}
	}
	src, err := e.store.CreateSession(ctx, session.Session{Title: "source", HarnessID: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	usage(src.ID, event.UsageData{InputTokens: 1_000_000, Model: "m"})
	usage(src.ID, event.UsageData{InputTokens: 1_000_000, Model: "m"})
	// The fork as ForkSession makes it: the source's events, then its own.
	fork, err := e.store.CreateSession(ctx, session.Session{Title: "source (fork)", HarnessID: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := e.store.Events(ctx, src.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range evs {
		evs[i].SID = fork.ID
	}
	if err := e.store.CopyEvents(ctx, fork.ID, evs); err != nil {
		t.Fatal(err)
	}
	usage(fork.ID, event.UsageData{InputTokens: 1_000_000, Model: "n"})

	// The source works on the issue and the fork reviews it: $4 and $3.
	both := e.runCost(ctx, config.AFKRun{ID: "both", Steps: []config.AFKStep{{Issue: "1", SessionID: src.ID, ReviewID: fork.ID}}})
	if both.Issues.Cost != 4 || both.Reviews.Cost != 3 || both.Total != 7 || both.PerIssue[0].Cost != 7 || both.Unpriced {
		t.Errorf("with the source and its fork: issues %+v, reviews %+v, per issue %+v, total %v", both.Issues, both.Reviews, both.PerIssue, both.Total)
	}
	if len(both.Reviews.Models) != 1 || both.Reviews.Models[0].Model != "n" {
		t.Errorf("the fork's models: %+v", both.Reviews.Models)
	}
	// Only the fork: its own call, none of the source's.
	alone := e.runCost(ctx, config.AFKRun{ID: "fork", Steps: []config.AFKStep{{Issue: "2", SessionID: fork.ID}}})
	if alone.Issues.Cost != 3 || alone.Total != 3 || len(alone.Issues.Models) != 1 || alone.Issues.Models[0].Model != "n" {
		t.Errorf("with the fork alone: issues %+v, total %v", alone.Issues, alone.Total)
	}
}
