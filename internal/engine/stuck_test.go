package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// stuckSession is a built-in session on the scripted provider, with profiles "main"
// and "fallback" saved in the app.
func stuckSession(t *testing.T, mainYAML string) (*Engine, session.Session) {
	t.Helper()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	withScript(e, "s", scripted.Step{Text: "one"}, scripted.Step{Text: "two"}, scripted.Step{Text: "three"})
	if err := e.SaveProfileYAML("fallback", "name: Fallback\nprovider: s\nmodel: m\n"); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveProfileYAML("main", "name: Main\nprovider: s\nmodel: m\n"+mainYAML); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	return e, ses
}

// waitEvent returns the first event of typ in sid's transcript, waiting a little.
func waitEvent(t *testing.T, e *Engine, sid string, typ event.Type) *event.Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evs, _ := e.Events(context.Background(), sid, 0, 0)
		for i := range evs {
			if evs[i].Type == typ {
				return &evs[i]
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

func stuckOf(t *testing.T, e *Engine, sid string) event.StuckData {
	t.Helper()
	ev := waitEvent(t, e, sid, event.Stuck)
	if ev == nil {
		t.Fatal("no stuck event")
	}
	var d event.StuckData
	json.Unmarshal(ev.Data, &d)
	return d
}

func failCall(e *Engine, sid, id, tool string) {
	e.emit(sid, event.ToolCall, map[string]any{"toolCallId": id, "tool": tool, "status": "pending"})
	e.emit(sid, event.ToolCallUpdate, map[string]any{"toolCallId": id, "status": "failed"})
}

// HRN-020: the same tool failing three times in a row makes a session stuck, and the
// user's fallback for the agent is offered; refused calls are not the tool failing.
func TestStuckOnRepeatedFailures(t *testing.T) {
	t.Parallel()
	e, ses := stuckSession(t, "")
	cfg := e.Config()
	cfg.Fallbacks = map[string]string{"builtin": "fallback"}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	// A refused call does not count.
	e.emit(ses.ID, event.ToolCall, map[string]any{"toolCallId": "r", "tool": "shell"})
	e.emit(ses.ID, event.PermissionDecided, map[string]any{"toolCallId": "r", "outcome": "denied"})
	e.emit(ses.ID, event.ToolCallUpdate, map[string]any{"toolCallId": "r", "status": "failed"})
	failCall(e, ses.ID, "a", "shell")
	failCall(e, ses.ID, "b", "shell")
	if ev := waitEvent(t, e, ses.ID, event.Stuck); ev != nil {
		t.Fatalf("stuck after two failures and a refusal: %s", ev.Data)
	}
	failCall(e, ses.ID, "c", "shell")
	d := stuckOf(t, e, ses.ID)
	if d.Reason != stuckToolFailures || d.ProfileID != "fallback" || d.ProfileName != "Fallback" || d.Auto {
		t.Errorf("%+v", d)
	}
	if got := e.stuckOn(ses.ID); got == nil || got.Reason != stuckToolFailures {
		t.Errorf("the attention view does not see it: %+v", got)
	}
	items, _ := e.Attention(context.Background())
	if len(items) != 1 || items[0].Stuck == nil {
		t.Errorf("attention: %+v", items)
	}
	// A new turn starts afresh.
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	if got := e.stuckOn(ses.ID); got != nil {
		t.Errorf("still stuck after a new turn: %+v", got)
	}
}

// countOf is how many events of typ sid's transcript holds.
func countOf(t *testing.T, e *Engine, sid string, typ event.Type) int {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

// HRN-020: dismissing a stuck notice is recorded once, with the stuck event it answers,
// and takes the session off Needs attention until it is stuck again; a session not
// stuck records nothing.
func TestDismissStuck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "")
	// Not stuck yet: nothing to dismiss.
	if err := e.DismissStuck(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, e, ses.ID, event.StuckDismissed); n != 0 {
		t.Fatalf("dismissed %d times with nothing stuck", n)
	}
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	failCall(e, ses.ID, "a", "shell")
	failCall(e, ses.ID, "b", "shell")
	failCall(e, ses.ID, "c", "shell")
	stuck := waitEvent(t, e, ses.ID, event.Stuck)
	if stuck == nil {
		t.Fatal("no stuck event")
	}
	if items, _ := e.Attention(ctx); len(items) != 1 || items[0].Stuck == nil {
		t.Fatalf("attention before: %+v", items)
	}
	// Twice, as a double click would: recorded once.
	for range 2 {
		if err := e.DismissStuck(ctx, ses.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := countOf(t, e, ses.ID, event.StuckDismissed); n != 1 {
		t.Fatalf("recorded %d dismissals", n)
	}
	var d event.StuckDismissedData
	json.Unmarshal(waitEvent(t, e, ses.ID, event.StuckDismissed).Data, &d)
	if d.StuckSeq != stuck.Seq {
		t.Errorf("dismissed seq %d, the stuck event is %d", d.StuckSeq, stuck.Seq)
	}
	if items, _ := e.Attention(ctx); len(items) != 0 {
		t.Errorf("attention after the dismissal: %+v", items)
	}
	// Stuck again in a later turn: it shows again, and can be dismissed again.
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	e.emit(ses.ID, event.Rewind, map[string]any{"checkpointSeq": 1})
	e.emit(ses.ID, event.Rewind, map[string]any{"checkpointSeq": 2})
	deadline := time.Now().Add(5 * time.Second)
	for countOf(t, e, ses.ID, event.Stuck) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("not stuck again")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if items, _ := e.Attention(ctx); len(items) != 1 || items[0].Stuck == nil {
		t.Errorf("attention when stuck again: %+v", items)
	}
	if err := e.DismissStuck(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, e, ses.ID, event.StuckDismissed); n != 2 {
		t.Errorf("recorded %d dismissals", n)
	}
	// After a new turn the notice is gone by itself: nothing to dismiss.
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	if err := e.DismissStuck(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, e, ses.ID, event.StuckDismissed); n != 2 {
		t.Errorf("dismissed after a new turn: %d", n)
	}
}

// HRN-020: a notice dismissed before the app last started is still dismissed, and one
// not dismissed still can be: the transcript says, not the watch, which starts empty.
func TestDismissStuckAfterARestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "")
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	e.emit(ses.ID, event.Stuck, event.StuckData{Reason: stuckRewinds, Detail: "2 rewinds in one turn"})
	e.stuck.mu.Lock()
	delete(e.stuck.sessions, ses.ID)
	e.stuck.mu.Unlock()
	if err := e.DismissStuck(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, e, ses.ID, event.StuckDismissed); n != 1 {
		t.Fatalf("recorded %d dismissals", n)
	}
	// A notice the session continued past is not there to dismiss.
	e.emit(ses.ID, event.Stuck, event.StuckData{Reason: stuckRewinds, Detail: "2 rewinds in one turn"})
	e.emit(ses.ID, event.HandedOff, event.HandedOffData{ToSessionID: "x", ToTitle: "Next", ProfileName: "Fallback"})
	if err := e.DismissStuck(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, e, ses.ID, event.StuckDismissed); n != 1 {
		t.Errorf("dismissed after a handoff: %d", n)
	}
}

// HRN-020: rewinds, the turn limit and turns ending in errors.
func TestStuckOnRewindsTurnLimitAndErrors(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		reason string
		events func(e *Engine, sid string)
	}{
		{stuckRewinds, func(e *Engine, sid string) {
			e.emit(sid, event.Rewind, map[string]any{"checkpointSeq": 1})
			e.emit(sid, event.Rewind, map[string]any{"checkpointSeq": 2})
		}},
		{stuckMaxTurns, func(e *Engine, sid string) {
			e.emit(sid, event.TurnEnded, map[string]any{"stopReason": "max_turns"})
		}},
		{stuckErrors, func(e *Engine, sid string) {
			e.emit(sid, event.TurnEnded, map[string]any{"stopReason": "error"})
			e.emit(sid, event.TurnStarted, struct{}{})
			e.emit(sid, event.TurnEnded, map[string]any{"stopReason": "error"})
		}},
	} {
		t.Run(c.reason, func(t *testing.T) {
			e, ses := stuckSession(t, "")
			e.emit(ses.ID, event.TurnStarted, struct{}{})
			c.events(e, ses.ID)
			if d := stuckOf(t, e, ses.ID); d.Reason != c.reason || d.ProfileID != "" {
				t.Errorf("%+v", d)
			}
		})
	}
}

// HRN-020: what is said of a limit is said of the one that refused the turn, and of one
// that gave no reset, that it did not: not a time in 1970.
func TestStuckNamesTheLimitThatRefused(t *testing.T) {
	t.Parallel()
	resets := time.Now().Add(50 * time.Hour)
	hours := event.LimitWindow{ID: "five_hour", Label: "5-hour limit", UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour).Unix(), Status: "rejected"}
	for _, c := range []struct {
		name string
		d    event.LimitData
		want string
	}{
		{"the week, with the five hours full too", event.LimitData{Refused: "seven_day", Windows: []event.LimitWindow{hours,
			{ID: "seven_day", Label: "Weekly limit", UsedPercent: 100, ResetsAt: resets.Unix(), Status: "rejected"}}},
			"Weekly limit reached; it resets " + resets.Local().Format("Mon 15:04")},
		{"credits, which do not reset", event.LimitData{Refused: "balance", Windows: []event.LimitWindow{{ID: "balance", Label: "Balance limit", UsedPercent: 100, Status: "rejected"}}},
			"Balance limit reached; the agent did not say when it resets"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, ses := stuckSession(t, "")
			e.emit(ses.ID, event.TurnStarted, struct{}{})
			c.d.Source = "Claude Code"
			e.emit(ses.ID, event.LimitUpdate, c.d)
			if d := stuckOf(t, e, ses.ID); d.Reason != stuckLimit || d.Detail != c.want {
				t.Errorf("%s: %q, want %q", d.Reason, d.Detail, c.want)
			}
		})
	}
}

// HRN-020: a profile's onLimit continues there by itself when the limit is reached,
// once the turn ends, and says so in both sessions.
func TestOnLimitContinuesByItself(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "onLimit: fallback\n")
	ch, cancel := e.Subscribe()
	defer cancel()
	e.Prompt(ctx, ses.ID, "fix the login page")
	waitIdle(t, e, ch, ses.ID)
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	e.emit(ses.ID, event.LimitUpdate, event.LimitData{Source: "Claude Code", Windows: []event.LimitWindow{{ID: "five_hour", Label: "Session limit (5 hours)", UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour).Unix(), Status: "rejected"}}})
	if d := stuckOf(t, e, ses.ID); d.Reason != stuckLimit || !d.Auto || d.ProfileID != "fallback" {
		t.Fatalf("%+v", d)
	}
	e.emit(ses.ID, event.TurnEnded, map[string]any{"stopReason": "end_turn"})
	off := waitEvent(t, e, ses.ID, event.HandedOff)
	if off == nil {
		t.Fatal("it did not continue")
	}
	var d event.HandedOffData
	json.Unmarshal(off.Data, &d)
	next, err := e.store.GetSession(ctx, d.ToSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if next.ProfileID != "fallback" || d.Reason != stuckLimit {
		t.Errorf("continued on %+v, %+v", next, d)
	}
	if waitEvent(t, e, next.ID, event.Handoff) == nil {
		t.Error("the new session has no handoff")
	}
	// The last request goes on in the new session, by itself.
	deadline := time.Now().Add(5 * time.Second)
	for {
		evs, _ := e.Events(ctx, next.ID, 0, 0)
		if strings.Contains(eventsText(evs), "fix the login page") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the last request was not carried over")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// HRN-020: a limit reached and the turn's end right after it, as Claude Code sends
// them, still continue by themselves: the profile to continue on is looked up after
// the turn has ended. And the next turn the user starts does not hand off.
func TestOnLimitContinuesWhenTheTurnEndsAtOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "onLimit: fallback\n")
	ch, cancel := e.Subscribe()
	defer cancel()
	e.Prompt(ctx, ses.ID, "fix the login page")
	waitIdle(t, e, ch, ses.ID)
	e.emit(ses.ID, event.TurnStarted, struct{}{})
	e.emit(ses.ID, event.LimitUpdate, event.LimitData{Source: "Claude Code", Windows: []event.LimitWindow{{ID: "five_hour", Label: "Session limit (5 hours)", UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour).Unix(), Status: "rejected"}}})
	e.emit(ses.ID, event.TurnEnded, map[string]any{"stopReason": "end_turn"})
	if waitEvent(t, e, ses.ID, event.HandedOff) == nil {
		t.Fatal("it did not continue")
	}
	e.stuck.mu.Lock()
	left := e.stuck.state(ses.ID).onLimit
	e.stuck.mu.Unlock()
	if left != "" {
		t.Errorf("a hand-off is still set for the next turn: %q", left)
	}
}

func eventsText(evs []event.Event) string {
	var b strings.Builder
	for _, ev := range evs {
		b.Write(ev.Data)
	}
	return b.String()
}

// HRN-020: continuing by hand ends what the old session waited on and gives the
// message that carries its last request over, without sending it.
func TestHandOffByHand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "")
	ch, cancel := e.Subscribe()
	defer cancel()
	e.Prompt(ctx, ses.ID, "add a test for the parser")
	waitIdle(t, e, ch, ses.ID)
	got := make(chan permission.Decision, 1)
	go func() {
		got <- e.broker.Request(ctx, permission.Context{Mode: permission.ModeAsk, Root: ses.ProjectRoot}, permission.Request{SessionID: ses.ID, Tool: "shell", Kind: permission.KindExecute, Command: "make test"})
	}()
	for len(e.broker.Pending()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	res, err := e.HandOff(ctx, ses.ID, "fallback", stuckToolFailures, false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-got:
		if d.Outcome != permission.Cancelled {
			t.Errorf("the old request ended %s", d.Outcome)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the old session's request still waits")
	}
	if !strings.Contains(res.Continue, "add a test for the parser") {
		t.Errorf("continue = %q", res.Continue)
	}
	if waitEvent(t, e, ses.ID, event.HandedOff) == nil {
		t.Error("the old session does not say where it continued")
	}
	evs, _ := e.Events(ctx, res.Session.ID, 0, 0)
	if strings.Contains(eventsText(evs), "user_message_chunk") && strings.Contains(eventsText(evs), "add a test for the parser") {
		t.Error("by hand, the request was sent without the user")
	}
}
