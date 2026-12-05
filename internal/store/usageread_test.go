package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

func usageEvent(seq int64, d any) event.Event {
	b, _ := json.Marshal(d)
	typ := event.UsageUpdate
	if _, ok := d.(event.ModelChangedData); ok {
		typ = event.ModelChanged
	}
	return event.Event{Seq: seq, Type: typ, Data: b}
}

// PRV-008: a usage event is read the same way for every total: what a fork copied is
// not counted again, a report of the context's size used nothing, a turn the agent
// reported nothing for says so, an adjustment is no call, a turn's total is no one
// prompt, a long prompt counts apart, and a call that names no model counts under the
// one in force.
func TestUsageReaderReadsAsEveryTotalDoes(t *testing.T) {
	const haiku = "claude-haiku-5-5"
	r := NewUsageReader("p", "m", 2)
	read := func(ev event.Event) (Used, bool) { t.Helper(); return r.Read(ev) }

	if _, ok := read(usageEvent(1, event.UsageData{InputTokens: 5, Model: "x"})); ok {
		t.Error("a copied call was counted")
	}
	// A change of model is followed, copied or not.
	if _, ok := read(usageEvent(2, event.ModelChangedData{Model: "x2"})); ok {
		t.Error("a change of model was counted as usage")
	}
	if u, ok := read(usageEvent(3, event.UsageData{InputTokens: 10})); !ok || u.ProviderID != "p" || u.Model != "x2" || u.Input != 10 || u.Calls != 1 {
		t.Errorf("a call naming no model = %+v, %v", u, ok)
	}
	if _, ok := read(usageEvent(4, event.UsageData{ContextTokens: 100, ContextWindow: 200})); ok {
		t.Error("a report of the context's size was counted")
	}
	if u, ok := read(usageEvent(5, event.UsageData{Measured: event.MeasuredNone})); !ok || !u.Unreported || u.ProviderID != "p" || u.Input != 0 {
		t.Errorf("a turn reported without tokens = %+v, %v", u, ok)
	}
	if u, ok := read(usageEvent(6, event.UsageData{InputTokens: 3, Model: "m", Adjustment: true})); !ok || u.Calls != 0 || u.Input != 3 {
		t.Errorf("an adjustment = %+v, %v", u, ok)
	}
	if u, ok := read(usageEvent(7, event.UsageData{InputTokens: 900_000, Model: haiku, Measured: event.MeasuredTurn})); !ok || !u.TurnTotal || u.Model != haiku || u.Calls != 1 {
		t.Errorf("a turn's total = %+v, %v", u, ok)
	}
	long := config.PricedModel(haiku, 900_000)
	if long == haiku {
		t.Fatalf("%s has no long-prompt price to try this with", haiku)
	}
	if u, ok := read(usageEvent(8, event.UsageData{CacheReadTokens: 900_000, Model: haiku})); !ok || u.Model != long {
		t.Errorf("a long prompt = %+v, %v", u, ok)
	}
	if _, ok := r.Read(event.Event{Seq: 9, Type: event.UsageUpdate, Data: []byte("{")}); ok {
		t.Error("an event that cannot be read was counted")
	}
}

// PRV-008, GUI-051: read from its start, a session's calls that name no model before
// its first change count under the one the first call named, not under the model it
// has now; with no change, under the model it has.
func TestUsageReaderFromStart(t *testing.T) {
	events := []event.Event{
		usageEvent(1, event.UsageData{InputTokens: 1, Model: "big"}),
		usageEvent(2, event.UsageData{InputTokens: 10}),
		usageEvent(3, event.ModelChangedData{Model: "small"}),
		usageEvent(4, event.UsageData{InputTokens: 100}),
	}
	r := NewUsageReader("", "small", 0)
	r.FromStart(events)
	got := map[int64]string{}
	for _, ev := range events {
		if u, ok := r.Read(ev); ok {
			got[u.Input] = u.Model
		}
	}
	if got[1] != "big" || got[10] != "big" || got[100] != "small" {
		t.Errorf("models by input: %v", got)
	}
	unchanged := []event.Event{usageEvent(1, event.UsageData{InputTokens: 10})}
	r = NewUsageReader("p", "m", 0)
	r.FromStart(unchanged)
	if u, ok := r.Read(unchanged[0]); !ok || u.Model != "m" || u.ProviderID != "p" {
		t.Errorf("with no change = %+v, %v", u, ok)
	}
}

// PRV-008, SES-009: a reader started on a session's row starts on its provider and
// model and skips what a fork copied from its source, which was counted there.
func TestSessionUsageReaderSkipsWhatAForkCopied(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir(), nil)
	src, err := s.CreateSession(ctx, session.Session{Title: "source", HarnessID: "builtin", ProviderID: "p", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(event.UsageData{InputTokens: 10})
	if _, err := s.Append(ctx, src.ID, event.UsageUpdate, b); err != nil {
		t.Fatal(err)
	}
	fork, err := s.CreateSession(ctx, session.Session{Title: "source (fork)", HarnessID: "builtin", ProviderID: "p", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	copied, err := s.Events(ctx, src.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range copied {
		copied[i].SID = fork.ID
	}
	if err := s.CopyEvents(ctx, fork.ID, copied); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(event.UsageData{InputTokens: 20})
	if _, err := s.Append(ctx, fork.ID, event.UsageUpdate, b); err != nil {
		t.Fatal(err)
	}

	r, err := s.SessionUsageReader(ctx, fork.ID)
	if err != nil {
		t.Fatal(err)
	}
	evs, err := s.Events(ctx, fork.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []Used
	for _, ev := range evs {
		if u, ok := r.Read(ev); ok {
			got = append(got, u)
		}
	}
	if len(got) != 1 || got[0].Input != 20 || got[0].ProviderID != "p" || got[0].Model != "m" {
		t.Errorf("the fork's usage = %+v", got)
	}
	if _, err := s.SessionUsageReader(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown session: %v", err)
	}
}

// PRV-008, GUI-023, GUI-051: one session's calls come to the same tokens and calls per
// model in the usage by day, in recent usage and in what its work cost, whatever the
// mix: calls that name their model and calls that do not, a change of model, an
// adjustment, a turn's total, a turn reported without tokens and reports of the
// context's size.
func TestEveryTotalCountsTheSameCalls(t *testing.T) {
	ctx := context.Background()
	clock := &workClock{now: time.Now().Add(-30 * time.Minute)}
	s := workStore(t, clock)
	ses, err := s.CreateSession(ctx, session.Session{Title: "mix", HarnessID: "claude-code", ProviderID: "p", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []any{
		event.UsageData{InputTokens: 10, OutputTokens: 2, Model: "m", ProviderID: "p"},
		event.UsageData{InputTokens: 20, CacheReadTokens: 5},
		event.UsageData{ContextTokens: 35, ContextWindow: 1000},
		event.UsageData{OutputTokens: 4, Model: "m", Adjustment: true},
		event.ModelChangedData{Model: "n", ProviderID: "p"},
		event.UsageData{InputTokens: 7, CacheWriteTokens: 3, CacheWrite1hTokens: 1},
		event.UsageData{InputTokens: 50, Model: "n", Measured: event.MeasuredTurn},
		event.UsageData{Measured: event.MeasuredNone},
	} {
		typ := event.UsageUpdate
		if _, ok := d.(event.ModelChangedData); ok {
			typ = event.ModelChanged
		}
		put(t, s, clock, ses.ID, typ, d)
	}
	put(t, s, clock, ses.ID, event.TurnEnded, map[string]any{"stopReason": "end_turn"})

	type sums struct{ in, out, cr, cw, cw1h, calls int64 }
	want := map[string]sums{"m": {30, 6, 5, 0, 0, 2}, "n": {57, 0, 0, 3, 1, 2}}

	byDay := map[string]sums{}
	days, err := s.UsageSince(ctx, "2000-01-01")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range days {
		// A turn reported without tokens has a row of its own, under no model.
		if u.Model == "" {
			if u.Unreported != 1 {
				t.Errorf("usage by day: the unreported turn = %+v", u)
			}
			continue
		}
		x := byDay[u.Model]
		byDay[u.Model] = sums{x.in + u.InputTokens, x.out + u.OutputTokens, x.cr + u.CacheReadTokens, x.cw + u.CacheWriteTokens, x.cw1h + u.CacheWrite1hTokens, x.calls + u.Calls}
	}
	recent := map[string]sums{}
	rows, err := s.RecentUsage(ctx, time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range rows {
		x := recent[u.Model]
		recent[u.Model] = sums{x.in + u.Input, x.out + u.Output, x.cr + u.CacheRead, x.cw + u.CacheWrite, x.cw1h + u.CacheWrite1h, x.calls + u.Calls}
	}
	s.FoldWork(ctx, time.Now().Add(time.Minute), nil)
	_, work, _, err := s.WorkSince(ctx, time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	worked := map[string]sums{}
	for _, u := range work {
		x := worked[u.Model]
		worked[u.Model] = sums{x.in + u.Input, x.out + u.Output, x.cr + u.CacheRead, x.cw + u.CacheWrite, x.cw1h + u.CacheWrite1h, x.calls + u.Calls}
	}
	for name, got := range map[string]map[string]sums{"usage by day": byDay, "recent usage": recent, "work": worked} {
		if len(got) != len(want) || got["m"] != want["m"] || got["n"] != want["n"] {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
}
