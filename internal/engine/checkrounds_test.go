package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// story is what happened in a session, in order: its turns, checks and idle statuses, and
// the messages that began the turns, the app's own as "app:".
func (s checkedSession) story(t *testing.T) string {
	t.Helper()
	evs, err := s.e.Events(context.Background(), s.sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range evs {
		switch ev.Type {
		case event.UserMessageChunk:
			var c event.MessageChunk
			json.Unmarshal(ev.Data, &c)
			if c.Via != "" {
				out = append(out, "app:"+c.Via)
			} else {
				out = append(out, "user")
			}
		case event.TurnEnded:
			var d event.TurnEndedData
			json.Unmarshal(ev.Data, &d)
			out = append(out, d.StopReason)
		case event.TurnCheck:
			var d event.TurnCheckData
			json.Unmarshal(ev.Data, &d)
			if d.Status != event.CheckRunning {
				out = append(out, strings.TrimSuffix(d.Status+">"+d.Sent, ">"))
			}
		case event.SessionStatus:
			var d event.SessionStatusData
			json.Unmarshal(ev.Data, &d)
			// A session starts idle, before its first turn.
			if d.Status == string(session.StatusIdle) && len(out) > 0 {
				out = append(out, "idle")
			}
		}
	}
	return strings.Join(out, " ")
}

// sent is the app's messages about a failed check.
func (s checkedSession) sent(t *testing.T) []string {
	t.Helper()
	evs, _ := s.e.Events(context.Background(), s.sid, 0, 0)
	var out []string
	for _, ev := range evs {
		var c event.MessageChunk
		if ev.Type == event.UserMessageChunk && json.Unmarshal(ev.Data, &c) == nil && c.Via == CheckVia {
			out = append(out, c.Content.Text)
		}
	}
	return out
}

// failsOnce is a check that fails the first time and passes from then on.
func failsOnce(t *testing.T) string {
	marker := shPath(filepath.Join(t.TempDir(), "failed"))
	return "test -f " + marker + " && exit 0; echo x > " + marker + "; echo the test failed; exit 4"
}

// HRN-024: a failed check goes back to the agent as a message of the app's own, with the
// command, its output and what to do about a failure that is not the agent's. The check
// runs again when that turn ends, also when it changed nothing: the turns are compared
// with the files the user's message found.
func TestAFailedCheckGoesBackToTheAgent(t *testing.T) {
	t.Parallel()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		s.setCheck(t, config.Check{Command: failsOnce(t)})
		s.ask(t, s.edit)
		if got, want := s.story(t), "user end_turn failed>round app:check end_turn passed idle"; got != want {
			t.Fatalf("the session went\n %s\nwant\n %s", got, want)
		}
		checks := s.checks(t)
		if c := checks[1]; c.Round != 0 || c.Rounds != 3 || c.Held != "" {
			t.Errorf("the failed check says %+v", c)
		}
		if c := checks[3]; c.Round != 1 || c.Rounds != 3 {
			t.Errorf("the second check says %+v", c)
		}
		msg := s.sent(t)[0]
		for _, part := range []string{"not from the user", "with exit code 4", "$ test -f ", "the test failed", "do not repair it: say what fails", "This is round 1 of 3."} {
			if !strings.Contains(msg, part) {
				t.Errorf("the message lacks %q:\n%s", part, msg)
			}
		}
		if s.prov != nil && !strings.Contains(s.prov.lastText(), "the test failed") {
			t.Errorf("the model got %q", s.prov.lastText())
		}
		// What the user asked is still the last request, for a handoff.
		evs, _ := s.e.Events(context.Background(), s.sid, 0, 0)
		if got := lastRequest(evs); got != s.edit {
			t.Errorf("the last request is %q", got)
		}
	})
}

// lastText is what the last message a model got says.
func (d *doer) lastText() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.requests) == 0 {
		return ""
	}
	msgs := d.requests[len(d.requests)-1].Messages
	var parts []string
	for _, p := range msgs[len(msgs)-1].Parts {
		if p.Type == provider.PartText {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// HRN-024: the rounds end at the project's limit, and the last failure is shown and sent
// to nobody. 0 only shows the result. The user's next message starts them anew.
func TestTheRoundsOfACheckEnd(t *testing.T) {
	t.Parallel()
	two, none := 2, 0
	eachAgent(t, func(t *testing.T, s checkedSession) {
		s.setCheck(t, config.Check{Command: "echo broken; exit 1", Rounds: &two})
		s.ask(t, s.edit)
		want := "user end_turn failed>round app:check end_turn failed>round app:check end_turn failed idle"
		if got := s.story(t); got != want {
			t.Fatalf("the session went\n %s\nwant\n %s", got, want)
		}
		checks := s.checks(t)
		if c := checks[len(checks)-1]; c.Round != 2 || c.Rounds != 2 || c.Sent != "" || c.Held != "" {
			t.Errorf("the last check says %+v", c)
		}
		s.setCheck(t, config.Check{Command: "echo broken; exit 1", Rounds: &none})
		os.WriteFile(filepath.Join(s.root, "notes.txt"), []byte("as it was"), 0o644)
		s.ask(t, s.edit)
		if got := s.story(t); got != want+" user end_turn failed idle" {
			t.Errorf("with no rounds the session went\n %s", got)
		}
	})
}

// HRN-024: a message that waited goes before a round and takes the failure with it, for
// the agent and not in the conversation, and the rounds begin anew. One the app wrote, a
// report of helpers, goes on with the rounds instead, so no agent keeps itself at work.
// Either way the check runs again, also when that turn changes nothing.
func TestAWaitingMessageTakesAFailedCheckWithIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	one := 1
	for name, c := range map[string]struct{ text, via string }{
		"the user's": {"write notes.txt more", ""}, "the user's question": {"why?", ""}, "a report's": {"write notes.txt more", HelpersVia},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := builtinChecked(t, "")
			gate := filepath.Join(t.TempDir(), "go")
			s.setCheck(t, config.Check{Command: "until test -f " + shPath(gate) + "; do sleep 0.05; done; echo broken; exit 1", Rounds: &one})
			if _, err := s.e.Prompt(ctx, s.sid, s.edit); err != nil {
				t.Fatal(err)
			}
			until(t, "the check to run", func() bool { return statuses(s.checks(t)) == "running" })
			if res, err := s.e.enqueue(ctx, s.sid, queued{text: c.text, noMentions: true, via: c.via}); err != nil || !res.Queued {
				t.Fatalf("a message during the check: %+v, %v", res, err)
			}
			os.WriteFile(gate, nil, 0o644)
			s.settle(t)
			want := "user end_turn failed>message idle user end_turn failed>round app:check end_turn failed idle"
			if c.via != "" {
				want = "user end_turn failed>message idle app:helpers end_turn failed idle"
			}
			if got := s.story(t); got != want {
				t.Errorf("the session went\n %s\nwant\n %s", got, want)
			}
			s.prov.mu.Lock()
			defer s.prov.mu.Unlock()
			if n := s.prov.notes; len(n) != 1 || !strings.Contains(n[0], "broken") || !strings.HasSuffix(n[0], "The message that was waiting follows.") {
				t.Errorf("with the message, the model got %q", n)
			}
		})
	}
}

// HRN-024: Stop during a round ends the rounds, and what waited is not sent.
func TestStopDuringARound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	s.prov.onFailure = "run sleep 30"
	s.setCheck(t, config.Check{Command: "exit 1"})
	if _, err := s.e.Prompt(ctx, s.sid, s.edit); err != nil {
		t.Fatal(err)
	}
	until(t, "the round's command", func() bool {
		s.allow()
		evs, _ := s.e.Events(ctx, s.sid, 0, 0)
		return len(s.sent(t)) == 1 && len(evs) > 0 && strings.Contains(string(evs[len(evs)-1].Data), "in_progress")
	})
	s.e.Cancel(s.sid)
	s.settle(t)
	if got, want := s.story(t), "user end_turn failed>round app:check cancelled idle"; got != want {
		t.Errorf("the session went\n %s\nwant\n %s", got, want)
	}
}

// PRV-017, SES-025, HRN-024: what keeps the queue from starting work keeps a round from
// starting too, a reached budget or an account at its limit, and the result says which.
func TestABudgetOrALimitHoldsARound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		s.setCheck(t, config.Check{Command: "exit 1"})
		ses, err := s.e.store.GetSession(ctx, s.sid)
		if err != nil {
			t.Fatal(err)
		}
		want := "The daily budget of $10.00 is reached"
		if s.prov != nil {
			cfg := s.e.Config()
			cfg.Prices = []config.Price{{Model: "spent", Input: 1_000_000}}
			cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 10}}
			if _, err := s.e.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			s.e.emit(s.sid, event.UsageUpdate, event.UsageData{InputTokens: 11, Model: "spent"})
		} else {
			agent := s.e.limitSource(ses.HarnessID)
			want = agent + "'s session limit is at 95 % until "
			s.e.emit(s.sid, event.LimitUpdate, event.LimitData{Source: agent, Windows: []event.LimitWindow{
				{ID: "five_hour", Label: "Session limit", UsedPercent: 95, ResetsAt: time.Now().Add(time.Hour).Unix(), Status: "warning"}}})
		}
		s.ask(t, s.edit)
		checks := s.checks(t)
		if c := checks[len(checks)-1]; statuses(checks) != "running failed" || c.Sent != "" || !strings.HasPrefix(c.Held, want) {
			t.Fatalf("checks = %+v, want one held by %q", checks, want)
		}
		if got := s.story(t); !strings.HasSuffix(got, "failed idle") {
			t.Errorf("the session went %s", got)
		}
	})
}

// WFL-005, HRN-024: a round has the gate of the message it is about: once an AFK run has
// ended, no round of its session is sent.
func TestARoundOfAnEndedRunIsNotSent(t *testing.T) {
	t.Parallel()
	s := builtinChecked(t, "")
	s.setCheck(t, config.Check{Command: "exit 1"})
	asked := 0
	gate := func() error {
		if asked++; asked > 1 {
			return errors.New("the run ended")
		}
		return nil
	}
	if _, err := s.e.enqueue(context.Background(), s.sid, queued{text: s.edit, noMentions: true, gate: gate}); err != nil {
		t.Fatal(err)
	}
	s.settle(t)
	before := len(s.prov.requests)
	if got, want := s.story(t), "user end_turn failed>round app:check cancelled idle"; got != want || before != 2 {
		t.Errorf("the session went\n %s\nwant\n %s, with %d calls", got, want, before)
	}
	if !hasNotice(t, s.e, s.sid, "the run ended") {
		t.Error("the conversation does not say why")
	}
}
