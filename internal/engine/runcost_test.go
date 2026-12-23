package engine

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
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
	t.Parallel()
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
	t.Parallel()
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
	if part := e.sessionCost(ctx, prices, reported); part.Unpriced || part.Cost != 2 || len(part.Models) != 1 {
		t.Errorf("with a report of the context's size: %+v", part)
	}
	changed := session(event.UsageData{InputTokens: 1_000_000, Model: "m"}, event.ModelChangedData{Model: "n"}, event.UsageData{InputTokens: 1_000_000})
	if part := e.sessionCost(ctx, prices, changed); part.Unpriced || part.Cost != 5 || len(part.Models) != 2 || part.Models[1].Model != "n" {
		t.Errorf("after a change of model: %+v", part)
	}
}

// afterTick waits until the clock has moved on from at, so that a call and a run's
// start do not share a tick of a coarse clock.
func afterTick(at time.Time) {
	for !time.Now().After(at) {
		time.Sleep(time.Millisecond)
	}
}

// WFL-015, NFR-PERF-002: a run's and an issue's cost come from the usage per day and
// session, and are what reading the sessions' transcripts gives: over two days with a
// price that changed between them, several models in a session and a call naming none,
// cache reads and writes with an hour's among them, a long prompt, an adjustment, an
// external agent's turn total and a turn it reported nothing for, an unpriced model and
// a fork's copied calls. Planning is the rows its session had when the run began, which
// are its calls before the start, though the session goes on spending that day. A
// deleted session's spend stays in them, as in the budgets (PRV-017), though its
// transcript is gone.
func TestRunCostFromUsagePerDayIsTheTranscripts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	// gemini-4-argon's price doubles on 2026-12-01 (config.listPrices).
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	s, err := store.Open(store.Options{Dir: dir, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	create := func(ses session.Session) string {
		t.Helper()
		ses, err := s.CreateSession(ctx, ses)
		if err != nil {
			t.Fatal(err)
		}
		return ses.ID
	}
	record := func(sid string, d any) {
		t.Helper()
		typ := event.UsageUpdate
		if _, ok := d.(event.ModelChangedData); ok {
			typ = event.ModelChanged
		}
		b, _ := json.Marshal(d)
		if _, err := s.Append(ctx, sid, typ, b); err != nil {
			t.Fatal(err)
		}
	}
	const argon, haiku = "gemini-4-argon", "claude-haiku-5-5"
	several := create(session.Session{Title: "several", HarnessID: "builtin", ProviderID: "p", Model: argon})
	agent := create(session.Session{Title: "agent", HarnessID: "codex"})
	gone := create(session.Session{Title: "gone", HarnessID: "builtin", ProviderID: "p", Model: argon})
	planning := create(session.Session{Title: "planning", HarnessID: "builtin", ProviderID: "p", Model: haiku})
	record(planning, event.UsageData{InputTokens: 2_000, OutputTokens: 1_000, CacheReadTokens: 40_000, CacheWriteTokens: 10_000, ProviderID: "p", Model: haiku})
	record(several, event.UsageData{InputTokens: 1_000_000, OutputTokens: 100_000, ProviderID: "p", Model: argon})
	record(several, event.UsageData{InputTokens: 1_000, OutputTokens: 500, CacheReadTokens: 50_000, CacheWriteTokens: 20_000, CacheWrite1hTokens: 5_000, ProviderID: "p", Model: haiku})
	// A prompt of 110,000 tokens, which pays the long prompt's rate.
	record(several, event.UsageData{InputTokens: 60_000, OutputTokens: 2_000, CacheReadTokens: 50_000, ProviderID: "p", Model: haiku})
	record(several, event.ModelChangedData{ProviderID: "p", Model: "unpriced"})
	record(several, event.UsageData{InputTokens: 500_000})
	record(agent, event.UsageData{InputTokens: 300_000, OutputTokens: 10_000, CacheReadTokens: 200_000, Model: "gpt-5.5", Measured: event.MeasuredTurn})
	record(agent, event.UsageData{Measured: event.MeasuredNone})
	record(agent, event.UsageData{ContextTokens: 5_000, ContextWindow: 200_000})
	record(gone, event.UsageData{InputTokens: 1_000_000, ProviderID: "p", Model: argon})
	now = now.Add(24 * time.Hour)
	record(several, event.ModelChangedData{ProviderID: "p", Model: argon})
	record(several, event.UsageData{InputTokens: 1_000_000, ProviderID: "p", Model: argon})
	record(several, event.UsageData{InputTokens: 100, OutputTokens: 50, Adjustment: true, ProviderID: "p", Model: argon})
	record(gone, event.UsageData{InputTokens: 1_000_000, ProviderID: "p", Model: argon})
	record(planning, event.UsageData{InputTokens: 1_000_000, ProviderID: "p", Model: argon})
	// A fork as ForkSession makes it: the source's events, then its own.
	fork := create(session.Session{Title: "several (fork)", HarnessID: "builtin", ProviderID: "p", Model: argon})
	evs, err := s.Events(ctx, several, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range evs {
		evs[i].SID = fork
	}
	if err := s.CopyEvents(ctx, fork, evs); err != nil {
		t.Fatal(err)
	}
	record(fork, event.UsageData{OutputTokens: 1_000_000, ProviderID: "p", Model: argon})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	e := openTest(t, dir)
	defer e.Close()
	// The run begins today, between two calls of its planning session.
	spend := func() event.Event {
		t.Helper()
		b, _ := json.Marshal(event.UsageData{InputTokens: 1_000_000, ProviderID: "p", Model: argon})
		ev, err := e.store.Append(ctx, planning, event.UsageUpdate, b)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	afterTick(spend().TS)
	saved, started := e.planningSoFar(ctx, planning)
	afterTick(started)
	spend()

	prices := config.EffectivePrices(e.Config())
	// What reading the transcripts gave, which skipped a session it could not read.
	foldBefore := func(before time.Time, sids ...string) CostPart {
		calls, unreported, _ := e.foldUse(ctx, before, sids...)
		part := priceCalls(prices, calls)
		part.Unpriced = part.Unpriced || unreported
		return part
	}
	fold := func(sids ...string) CostPart { return foldBefore(time.Time{}, sids...) }
	run := config.AFKRun{ID: "run", PlanningSession: planning, PlanningUsage: saved, StartedAt: started, Steps: []config.AFKStep{
		{Issue: "1", SessionID: several, ReviewID: agent, Commit: "a"},
		{Issue: "2", SessionID: fork, ReviewID: gone, Commit: "b"},
	}}
	want := RunCost{RunID: "run", Planning: foldBefore(started, planning), Issues: fold(several, fork), Merges: fold(), Reviews: fold(agent, gone), PerIssue: []IssueCost{
		{CostPart: fold(several, agent), Issue: "1", Commit: "a"},
		{CostPart: fold(fork, gone), Issue: "2", Commit: "b"},
	}}
	want.Total = want.Planning.Cost + want.Issues.Cost + want.Reviews.Cost
	want.Unpriced = want.Planning.Unpriced || want.Issues.Unpriced || want.Reviews.Unpriced
	got := e.runCost(ctx, run)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("from usage per day:\n%+v\nfrom the transcripts:\n%+v", got, want)
	}
	if ic := e.issueCost(ctx, run.Steps[1]); !reflect.DeepEqual(ic, want.PerIssue[1]) {
		t.Errorf("the issue's panel: %+v, from the transcripts %+v", ic, want.PerIssue[1])
	}
	// A run recorded before its planning's rows were kept reads the transcript to the
	// start, for the same figure.
	earlier := run
	earlier.ID, earlier.PlanningUsage = "earlier", nil
	if planned := e.runCost(ctx, earlier).Planning; !reflect.DeepEqual(planned, want.Planning) {
		t.Errorf("an earlier run's planning: %+v, from the transcript %+v", planned, want.Planning)
	}
	// Planning's rows: haiku, then argon on the 1st and today, and only the call before
	// the start of today's two.
	if len(saved) != 3 || saved[2].Input != 1_000_000 || got.Planning.Cost <= 0 || fold(planning).Cost <= got.Planning.Cost {
		t.Errorf("planning: %+v from %+v", got.Planning, saved)
	}
	// So that the two do not agree on nothing: argon, haiku, haiku's long prompts and
	// the unpriced model; the agent's turn and the deleted session's two days.
	if models := got.Issues.Models; len(models) != 4 || models[2].Model != haiku+config.LongPromptSuffix || !got.Issues.Unpriced || got.Issues.Cost <= 0 {
		t.Errorf("issues: %+v", got.Issues)
	}
	if models := got.Reviews.Models; len(models) != 2 || models[0].Model != "gpt-5.5" || !got.Reviews.Unpriced {
		t.Errorf("reviews: %+v", got.Reviews)
	}

	for _, sid := range []string{gone, planning} {
		if err := e.store.DeleteSession(ctx, sid); err != nil {
			t.Fatal(err)
		}
	}
	if after := e.runCost(ctx, run); !reflect.DeepEqual(after, got) {
		t.Errorf("with a review's session and the planning session deleted: %+v, before %+v", after, got)
	}
	if lost := fold(agent, gone); lost.Cost >= got.Reviews.Cost {
		t.Errorf("the transcripts still have the deleted session's spend: %+v", lost)
	}
}

// WFL-015: a run recorded before its planning's rows were kept (1.0.2) reads its
// planning session's transcript for the calls before the run began, also when first
// asked after the session went on; once, and its planning stays that.
func TestRunCostPlanningOfAnEarlierRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 2}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "planning", HarnessID: "builtin", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	use := func() time.Time {
		t.Helper()
		b, _ := json.Marshal(event.UsageData{InputTokens: 1_000_000, Model: "m"})
		ev, err := e.store.Append(ctx, ses.ID, event.UsageUpdate, b)
		if err != nil {
			t.Fatal(err)
		}
		return ev.TS
	}
	afterTick(use())
	started := time.Now()
	afterTick(started)
	use()
	run := config.AFKRun{ID: "run", PlanningSession: ses.ID, StartedAt: started}
	if rc := e.runCost(ctx, run); rc.Planning.Cost != 2 || rc.Total != 2 || len(rc.Planning.Models) != 1 {
		t.Errorf("planning: %+v", rc.Planning)
	}
	use()
	w := watchReads(e)
	if rc := e.runCost(ctx, run); rc.Planning.Cost != 2 {
		t.Errorf("planning asked again: %+v", rc.Planning)
	}
	w.check(t, "an earlier run's planning asked again")
}

// WFL-015, SES-009, PRV-008: a fork starts with events copied from its source, whose
// usage was counted there. A run counts it once: in the source when the source is in
// the run, never again in the fork, and not at all when only the fork is; the fork's
// own calls count.
func TestRunCostCountsAForksCopiedUsageOnce(t *testing.T) {
	t.Parallel()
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

// WFL-007, WFL-015: a merge session is the issue's work: its spend counts in the run's
// Issues and in its issue's cost, a merge session cut off before it as well, and
// Merges says how much of the Issues it was. Nothing is counted twice in the total, and
// a run of one issue at a time has no merges.
func TestRunCostCountsMergeSessionsInTheIssuesWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1}} // a dollar a million tokens
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	spent := func(millions int64) string {
		t.Helper()
		ses, err := e.store.CreateSession(ctx, session.Session{Title: "agent", HarnessID: "builtin", ProviderID: "s", Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(event.UsageData{InputTokens: millions * 1_000_000, Model: "m"})
		if _, err := e.store.Append(ctx, ses.ID, event.UsageUpdate, b); err != nil {
			t.Fatal(err)
		}
		return ses.ID
	}
	run := config.AFKRun{ID: "afk_1", AtOnce: 2, Steps: []config.AFKStep{
		{Issue: "001-a", SessionID: spent(1), ReviewID: spent(2), Merge: config.MergeSession, MergeBefore: spent(4), MergeID: spent(8), MergeRetried: true},
		{Issue: "002-b", SessionID: spent(16), ReviewID: spent(32), Merge: config.MergeFastForward},
	}}
	rc := e.runCost(ctx, run)
	if rc.Issues.Cost != 1+4+8+16 || rc.Merges.Cost != 4+8 || rc.Reviews.Cost != 2+32 || rc.Total != 63 || rc.Unpriced {
		t.Errorf("issues %v, of which merges %v, reviews %v, total %v", rc.Issues.Cost, rc.Merges.Cost, rc.Reviews.Cost, rc.Total)
	}
	if len(rc.Merges.Models) != 1 || rc.Merges.Models[0].Model != "m" {
		t.Errorf("the merges' models: %+v", rc.Merges.Models)
	}
	if len(rc.PerIssue) != 2 || rc.PerIssue[0].Cost != 1+2+4+8 || rc.PerIssue[1].Cost != 16+32 {
		t.Errorf("per issue: %+v", rc.PerIssue)
	}
	if ic := e.issueCost(ctx, run.Steps[0]); ic.Cost != 15 {
		t.Errorf("the merged issue's own cost: %+v", ic)
	}
	// The run's own session, which holds its branch and works on no issue: a pull request
	// drafted from it is the whole run's.
	anchor, err := e.store.CreateSession(ctx, session.Session{Title: "AFK run", HarnessID: "builtin", ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	run.Anchor = anchor.ID
	if err := config.SaveAFKRuns(e.dataDir, config.AFKRuns{Runs: []config.AFKRun{run}}); err != nil {
		t.Fatal(err)
	}
	if line := e.pullRequestCost(ctx, anchor.ID); !strings.Contains(line, "Issues $29.00 on m") || !strings.Contains(line, "Reviews $34.00 on m") || !strings.Contains(line, "total $63.00") {
		t.Errorf("the run's own session: %q", line)
	}
	// One issue at a time: no merge sessions, so nothing under Merges.
	run.AtOnce, run.Steps[0].MergeBefore, run.Steps[0].MergeID = 0, "", ""
	if rc := e.runCost(ctx, run); rc.Merges.Cost != 0 || len(rc.Merges.Models) != 0 || rc.Issues.Cost != 17 {
		t.Errorf("a run of one at a time: merges %+v, issues %v", rc.Merges, rc.Issues.Cost)
	}
}
