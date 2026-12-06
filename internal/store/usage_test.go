package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// PRV-008: model calls' tokens add up per day and model; a call that does
// not name its model counts for the session's model at the time; old
// transcripts are counted on open; a deleted session's usage stays.
func TestUsagePerDay(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
	s, err := Open(Options{Dir: dir, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "p", Model: "m1"})
	b, _ := s.CreateSession(ctx, session.Session{Title: "b", HarnessID: "acp", ProviderID: "", Model: ""})
	use := func(sid string, in, out int64, provider, model string) {
		s.Append(ctx, sid, event.UsageUpdate, raw(event.UsageData{InputTokens: in, OutputTokens: out, CacheReadTokens: 1, ProviderID: provider, Model: model}))
	}
	use(a.ID, 100, 10, "p", "m1")
	use(a.ID, 200, 20, "p", "m1")
	s.Append(ctx, a.ID, event.ModelChanged, raw(event.ModelChangedData{ProviderID: "q", Model: "m2"}))
	use(a.ID, 1000, 0, "", "") // an older event without its model
	use(b.ID, 7, 7, "", "")
	now = now.Add(24 * time.Hour)
	use(a.ID, 5, 5, "p", "m1")
	s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{}))
	s.Close()

	// Forget the usage, as a database from before it would be.
	s, _ = Open(Options{Dir: dir})
	s.db.Exec(`DELETE FROM usage`)
	s.db.Exec(`DELETE FROM search`)
	s.db.Exec(`UPDATE sessions SET indexed_seq = 0`)
	s.Close()
	s, _ = Open(Options{Dir: dir})
	defer s.Close()
	s.indexed.Wait()
	if err := s.DeleteSession(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.UsageSince(ctx, "2026-10-01")
	if err != nil {
		t.Fatal(err)
	}
	want := []Usage{
		{Day: "2026-10-02", ProviderID: "p", Model: "m1", InputTokens: 5, OutputTokens: 5, CacheReadTokens: 1, Calls: 1},
		{Day: "2026-10-01", ProviderID: "", Model: "", InputTokens: 7, OutputTokens: 7, CacheReadTokens: 1, Calls: 1},
		{Day: "2026-10-01", ProviderID: "p", Model: "m1", InputTokens: 300, OutputTokens: 30, CacheReadTokens: 2, Calls: 2},
		{Day: "2026-10-01", ProviderID: "q", Model: "m2", InputTokens: 1000, CacheReadTokens: 1, Calls: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("usage = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("usage[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if later, _ := s.UsageSince(ctx, "2026-10-02"); len(later) != 1 {
		t.Errorf("since the 2nd = %+v", later)
	}
}

// PRV-008: an external agent's turn totals are counted as such, priced by the model it
// named, and a turn it reported nothing for is counted as unreported, with no tokens.
func TestUsageSaysHowItWasCounted(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
	s, err := Open(Options{Dir: t.TempDir(), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateSession(ctx, session.Session{Title: "codex", HarnessID: "codex", ProfileID: "work"})
	s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{InputTokens: 10, OutputTokens: 5, Model: "gpt-x", Measured: event.MeasuredTurn}))
	s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{Measured: event.MeasuredNone}))
	s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{Measured: event.MeasuredNone}))
	s.indexed.Wait()
	got, err := s.UsageRowsSince(ctx, "2026-10-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("rows = %+v", got)
	}
	for _, r := range got {
		if r.ProfileID != "work" {
			t.Errorf("row %+v has no profile", r)
		}
		switch r.Model {
		case "gpt-x":
			if r.InputTokens != 10 || r.TurnTotals != 1 || r.Unreported != 0 || r.Calls != 1 {
				t.Errorf("turn totals = %+v", r.Usage)
			}
		case "":
			if r.Unreported != 2 || r.InputTokens != 0 || r.Calls != 0 {
				t.Errorf("unreported = %+v", r.Usage)
			}
		default:
			t.Errorf("row %+v", r)
		}
	}
}

// WFL-015: the usage of some sessions, each's rows in the order of their first calls,
// a deleted session's too; an empty or unknown session has none.
func TestSessionsUsage(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	s, err := Open(Options{Dir: t.TempDir(), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "p", Model: "z"})
	b, _ := s.CreateSession(ctx, session.Session{Title: "b", HarnessID: "codex"})
	other, _ := s.CreateSession(ctx, session.Session{Title: "other", HarnessID: "builtin", ProviderID: "p", Model: "z"})
	use := func(sid string, d event.UsageData) { s.Append(ctx, sid, event.UsageUpdate, raw(d)) }
	use(a.ID, event.UsageData{InputTokens: 10, Model: "z"})
	use(a.ID, event.UsageData{InputTokens: 1, CacheWriteTokens: 4, CacheWrite1hTokens: 2, Model: "a"})
	use(a.ID, event.UsageData{InputTokens: 5, Model: "z"})
	use(b.ID, event.UsageData{InputTokens: 3, Model: "gpt-x", Measured: event.MeasuredTurn})
	use(b.ID, event.UsageData{Measured: event.MeasuredNone})
	use(other.ID, event.UsageData{InputTokens: 100, Model: "z"})
	now = now.Add(24 * time.Hour)
	use(a.ID, event.UsageData{InputTokens: 7, Model: "a"})
	if err := s.DeleteSession(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionsUsage(ctx, []string{a.ID, "", b.ID, a.ID, "ses_none"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]config.DayUsage{
		a.ID: {
			{Day: "2026-12-01", ProviderID: "p", Model: "z", Input: 15, Calls: 2},
			{Day: "2026-12-01", ProviderID: "p", Model: "a", Input: 1, CacheWrite: 4, CacheWrite1h: 2, Calls: 1},
			{Day: "2026-12-02", ProviderID: "p", Model: "a", Input: 7, Calls: 1},
		},
		b.ID: {
			{Day: "2026-12-01", Model: "gpt-x", Input: 3, Calls: 1},
			{Day: "2026-12-01", Unreported: 1},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("usage = %+v\nwant %+v", got, want)
	}
	if none, err := s.SessionsUsage(ctx, []string{""}); err != nil || len(none) != 0 {
		t.Errorf("no session: %+v, %v", none, err)
	}
}

// WFL-015: a session's usage as of now holds every call so far, also those its index
// missed, and none after the moment it gives.
func TestSessionUsageNowCatchesUp(t *testing.T) {
	ctx := context.Background()
	s, err := Open(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "p", Model: "m"})
	use := func() event.Event {
		t.Helper()
		ev, err := s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{InputTokens: 10, Model: "m"}))
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	use()
	// An indexer out of step with the transcript, which does not take the next call.
	tr := s.files[a.ID]
	tr.mu.Lock()
	tr.search.seen = 0
	tr.mu.Unlock()
	last := use()
	if rows, _ := s.SessionsUsage(ctx, []string{a.ID}); len(rows[a.ID]) != 1 || rows[a.ID][0].Input != 10 {
		t.Fatalf("the index took the call: %+v", rows)
	}
	rows, at, err := s.SessionUsageNow(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Input != 20 || rows[0].Calls != 2 || at.Before(last.TS) {
		t.Errorf("usage now = %+v at %v, the last call at %v", rows, at, last.TS)
	}
	use()
	if rows, _, _ := s.SessionUsageNow(ctx, a.ID); len(rows) != 1 || rows[0].Input != 30 {
		t.Errorf("usage later = %+v", rows)
	}
	if _, _, err := s.SessionUsageNow(ctx, "ses_none"); err == nil {
		t.Error("a session that is not there has usage")
	}
}

// usageOf returns the usage rows of a session from day since on, as the budgets and
// subscriptions read them.
func usageOf(t *testing.T, s *Store, since, sid string) []UsageRow {
	t.Helper()
	rows, err := s.UsageRowsSince(context.Background(), since)
	if err != nil {
		t.Fatal(err)
	}
	var out []UsageRow
	for _, r := range rows {
		if r.SessionID == sid {
			out = append(out, r)
		}
	}
	return out
}

// PRV-016, PRV-017: a usage row keeps the profile and agent it was written under, so a
// deleted session's spend still counts for them.
func TestUsageKeepsItsProfileAndAgent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	s, err := Open(Options{Dir: t.TempDir(), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "codex", ProfileID: "work", ProviderID: "p", Model: "m"})
	s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{InputTokens: 10, Model: "m"}))
	s.indexed.Wait()
	if err := s.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	got := usageOf(t, s, "2026-12-01", a.ID)
	if len(got) != 1 || got[0].ProfileID != "work" || got[0].HarnessID != "codex" || got[0].InputTokens != 10 || !got[0].Deleted {
		t.Errorf("the deleted session's usage = %+v", got)
	}
}

// PRV-016, PRV-017: usage written before rows kept their profile and agent takes those
// of its session when this build opens the database, and so does what an earlier build
// writes later, while the session is there; a session deleted before has neither.
func TestEarlierUsageTakesItsSessionsProfileAndAgent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	open := func() *Store {
		t.Helper()
		s, err := Open(Options{Dir: dir, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		s.indexed.Wait()
		return s
	}
	s := open()
	kept, _ := s.CreateSession(ctx, session.Session{Title: "kept", HarnessID: "claude-code", ProfileID: "work", ProviderID: "p", Model: "m"})
	gone, _ := s.CreateSession(ctx, session.Session{Title: "gone", HarnessID: "codex", ProfileID: "home", ProviderID: "p", Model: "m"})
	for _, sid := range []string{kept.ID, gone.ID} {
		s.Append(ctx, sid, event.UsageUpdate, raw(event.UsageData{InputTokens: 10, Model: "m"}))
	}
	s.indexed.Wait()
	// As an earlier build leaves the database: no such columns, and a session deleted.
	for _, column := range []string{"profile_id", "harness_id"} {
		if _, err := s.db.Exec(`ALTER TABLE usage DROP COLUMN ` + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteSession(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = open()
	// The earlier build again, writing the next day's row without them.
	if _, err := s.db.Exec(`INSERT INTO usage (day, session_id, provider_id, model, input, output, cache_read, cache_write, calls)
		VALUES ('2026-12-02', ?, 'p', 'm', 5, 0, 0, 0, 1)`, kept.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = open()
	defer s.Close()
	if err := s.DeleteSession(ctx, kept.ID); err != nil {
		t.Fatal(err)
	}
	got := usageOf(t, s, "2026-12-01", kept.ID)
	if len(got) != 2 {
		t.Fatalf("the kept session's usage = %+v", got)
	}
	for _, r := range got {
		if r.ProfileID != "work" || r.HarnessID != "claude-code" {
			t.Errorf("the kept session's row = %+v", r)
		}
	}
	if got := usageOf(t, s, "2026-12-01", gone.ID); len(got) != 1 || got[0].ProfileID != "" || got[0].HarnessID != "" || got[0].InputTokens != 10 {
		t.Errorf("the session deleted before = %+v", got)
	}
}

// PRV-016, PRV-017: a database rebuilt from the transcripts records each row's profile
// and agent again.
func TestARebuiltDatabaseKnowsWhoseUsageItIs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	s, err := Open(Options{Dir: dir, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "claude-code", ProfileID: "work", ProviderID: "p", Model: "m"})
	s.Append(ctx, a.ID, event.UsageUpdate, raw(event.UsageData{InputTokens: 10, Model: "m"}))
	s.Close()
	for _, name := range []string{"freeloop.db", "freeloop.db-wal", "freeloop.db-shm", dbBackupName} {
		os.Remove(filepath.Join(dir, name))
	}
	s, err = Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.indexed.Wait()
	if s.Rebuilt() == "" {
		t.Fatal("the database was not rebuilt")
	}
	if err := s.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := usageOf(t, s, "2026-12-01", a.ID); len(got) != 1 || got[0].ProfileID != "work" || got[0].HarnessID != "claude-code" || got[0].InputTokens != 10 {
		t.Errorf("the rebuilt usage = %+v", got)
	}
}
