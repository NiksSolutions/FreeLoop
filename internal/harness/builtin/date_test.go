package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// PRV-009, PRV-010: a date that changes within a conversation is said at its end and only
// once, also in a tool loop past midnight. The system prompt keeps the one it had.
func TestALaterDateIsSaidAtTheEnd(t *testing.T) {
	s := setup(t, permission.ModeAsk).sess.(*session)
	december := func(day int) time.Time { return time.Date(2026, time.December, day, 12, 0, 0, 0, time.Local) }
	said := func(when, want string) {
		t.Helper()
		m := s.history[len(s.history)-1]
		if got := m.Parts[len(m.Parts)-1].Text; m.Role != provider.RoleUser || got != want {
			t.Errorf("%s: the conversation ends with %q, want %q", when, got, want)
		}
	}
	s.history = []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "hi"}}}}
	s.sayDate(december(30))
	said("on the first day", "hi")

	s.history = append(s.history,
		provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Type: provider.PartToolUse, ToolCallID: "c", ToolName: "list_dir", Input: json.RawMessage(`{}`)}}},
		provider.Message{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartToolResult, ToolCallID: "c", Text: "a.txt"}}})
	s.sayDate(december(31))
	s.sayDate(december(31))
	said("the next day", dateNote+"2026-12-31")
	if n := len(s.history); n != 3 || len(s.history[2].Parts) != 2 || s.history[2].Parts[0].Type != provider.PartToolResult {
		t.Errorf("the date is not one text after the tool's result: %+v", s.history)
	}
	if got := s.systemPrompt(permission.ModeAsk); !strings.Contains(got, "- Date: 2026-12-30\n") {
		t.Error("the date changed in the system prompt")
	}

	// A compaction takes what was said along, so it is said again the same day.
	s.history = []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "the summary"}}}}
	s.sayDate(december(31))
	said("after a compaction", dateNote+"2026-12-31")

	// Started again on another day, the prompt has that one and the conversation an older.
	s.date = ""
	s.sayDate(december(32))
	said("after a restart", dateNote+"2027-01-01")
}

// The loop says the date before it asks, so the first request of a later day has it.
func TestTheLoopSaysALaterDate(t *testing.T) {
	f := setup(t, permission.ModeAsk, scripted.Step{Text: "ok"})
	f.sess.(*session).date = "2026-01-01" // the day of an earlier call
	for _, text := range []string{"first", "second"} {
		if _, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	reqs := f.prov.Requests()
	if len(reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(reqs))
	}
	for i, r := range reqs {
		if !strings.Contains(r.System, "- Date: 2026-01-01\n") {
			t.Errorf("call %d: the date changed in the system prompt", i)
		}
		if b, _ := json.Marshal(r.Messages); strings.Count(string(b), dateNote) != 1 {
			t.Errorf("call %d: the date is not said once: %s", i, b)
		}
	}
}
