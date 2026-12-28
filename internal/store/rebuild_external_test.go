package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// SES-003: a rebuilt index still knows which agent session to load, or the agent
// silently starts anew under a transcript of the old conversation.
func TestARebuildKeepsTheAgentSession(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir(), nil)
	defer s.Close()
	ses, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "claude-code"})
	if err := s.SetExternalID(ctx, ses.ID, "agent-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	if err := s.rebuildSession(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession(ctx, ses.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ExternalID != "agent-1" {
		t.Errorf("after a rebuild the agent session is %q", got.ExternalID)
	}
}

// HRN-025: the session of a subagent is found by the session it works for and its agent's
// ID, and by nothing else, also after a rebuild. It is not in the list of sessions, and in
// that of subagents at work while it is.
func TestTheSessionOfAnAgentsSubagent(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir(), nil)
	defer s.Close()
	parent, _ := s.CreateSession(ctx, session.Session{Title: "a"})
	other, _ := s.CreateSession(ctx, session.Session{Title: "b", ExternalID: "agent-1"})
	helper, _ := s.CreateSession(ctx, session.Session{Title: "c", ParentID: parent.ID, ExternalID: "agent-1"})
	sub, err := s.CreateSession(ctx, session.Session{Title: "d", ParentID: parent.ID, ExternalID: "agent-1", Subagent: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, rebuilt := range []bool{false, true} {
		if rebuilt {
			if _, err := s.db.Exec(`DELETE FROM sessions`); err != nil {
				t.Fatal(err)
			}
			for _, ses := range []session.Session{parent, other, helper, sub} {
				if err := s.rebuildSession(ctx, ses.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got, err := s.Subagent(ctx, parent.ID, "agent-1"); err != nil || got.ID != sub.ID || !got.Subagent {
			t.Errorf("rebuilt %v: found %+v, %v", rebuilt, got, err)
		}
		for _, of := range [][2]string{{parent.ID, "agent-2"}, {other.ID, "agent-1"}} {
			if got, err := s.Subagent(ctx, of[0], of[1]); !errors.Is(err, ErrNotFound) {
				t.Errorf("rebuilt %v: found %+v for %v, %v", rebuilt, got, of, err)
			}
		}
		if got, err := s.Children(ctx, parent.ID); err != nil || len(got) != 2 {
			t.Errorf("rebuilt %v: the session's children are %+v, %v", rebuilt, got, err)
		}
		if got, err := s.ListSessions(ctx); err != nil || len(got) != 3 || slices.ContainsFunc(got, func(x session.Session) bool { return x.Subagent }) {
			t.Errorf("rebuilt %v: the list is %+v, %v", rebuilt, got, err)
		}
		for status, want := range map[string]int{"running": 1, "waiting_permission": 1, "idle": 0} {
			for _, ses := range []session.Session{helper, sub} {
				if _, err := s.Append(ctx, ses.ID, event.SessionStatus, json.RawMessage(`{"status":"`+status+`"}`)); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := s.SubagentsAtWork(ctx); err != nil || len(got) != want || want == 1 && got[0].ID != sub.ID {
				t.Errorf("rebuilt %v: %s, the subagents at work are %+v, %v", rebuilt, status, got, err)
			}
		}
	}
}

// Sessions go on while one is being opened, however long its transcript.
func TestOpeningOneSessionDoesNotHoldTheStore(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir(), nil)
	defer s.Close()
	a, _ := s.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin"})
	b, _ := s.CreateSession(ctx, session.Session{Title: "b", HarnessID: "builtin"})
	// Many callers on both at once: every one gets the same open transcript.
	got := make(chan *transcript, 40)
	for i := range 40 {
		id := a.ID
		if i%2 == 1 {
			id = b.ID
		}
		go func() {
			tr, err := s.transcript(ctx, id)
			if err != nil {
				t.Error(err)
			}
			got <- tr
		}()
	}
	seen := map[*transcript]bool{}
	for range 40 {
		seen[<-got] = true
	}
	if len(seen) != 2 {
		t.Errorf("%d transcripts for two sessions", len(seen))
	}
}
