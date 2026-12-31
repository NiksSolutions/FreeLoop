package acp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
)

// alone follows the turns the reference agent begins by itself, as the engine does, unless it
// is busy.
type alone struct {
	*family
	mu    sync.Mutex
	busy  bool
	tries int
	turns []*turn
	// counts is how much usage was recorded, and refused the limits that refused it something.
	counts  int
	refused []string
}

func aloneOf(t *testing.T) *alone {
	t.Helper()
	a := &alone{}
	a.family = familyOf(t, nil, func(p *harness.Params, _ *family) {
		p.OwnTurn = a.begins
		emit := p.Emit
		p.Emit = func(typ event.Type, data any) {
			a.mu.Lock()
			if d, ok := data.(event.LimitData); ok && d.Refused != "" {
				a.refused = append(a.refused, fmt.Sprint(d.Refused, " until ", d.Windows[0].ResetsAt))
			} else if typ == event.UsageUpdate {
				a.counts++
			}
			a.mu.Unlock()
			emit(typ, data)
		}
	})
	return a
}

func (a *alone) begins() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tries++; a.busy {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	u := &turn{stop: cancel, over: make(chan struct{})}
	a.turns = append(a.turns, u)
	go func() {
		defer close(u.over)
		defer cancel()
		u.why, u.err = a.OwnTurn(ctx)
	}()
	return ctx
}

func (a *alone) now() (tries, turns, counts int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tries, len(a.turns), a.counts
}

// own waits for the nth turn the agent began by itself.
func (a *alone) own(t *testing.T, n int) *turn {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		a.mu.Lock()
		if len(a.turns) >= n {
			defer a.mu.Unlock()
			return a.turns[n-1]
		}
		a.mu.Unlock()
	}
	t.Fatalf("the agent began no turn %d by itself:\n%s", n, strings.Join(a.of("ses"), "\n"))
	return nil
}

// after has the agent rest after a turn, and take these steps once that is over.
func (a *alone) after(t *testing.T, then ...acptest.Step) {
	t.Helper()
	gate, open := acptest.Gate()
	a.sends(steps(works, acptest.Says("", "It runs."), acptest.Finishes(nil), acptest.Step{Answer: "end_turn"}, rests, gate, then)...).ends(t, harness.StopEndTurn)
	open()
}

// since is what the session's transcript has after that turn.
func (a *alone) since() []string {
	lines := a.of("ses")
	return lines[slices.Index(lines, "is idle")+1:]
}

func (a *alone) sinceIs(t *testing.T, want ...string) {
	t.Helper()
	if got := a.since(); !slices.Equal(got, want) {
		t.Errorf("after the turn there is\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// looksSoon has the app look sooner whether an agent still works by itself.
func looksSoon(t *testing.T) {
	old := ownLook
	ownLook = 100 * time.Millisecond
	t.Cleanup(func() { ownLook = old })
}

// HRN-026: what an agent goes on to do by itself once its turn is over is a turn of its own. It
// begins before what is said in it, and ends when the agent says it is done. Its model calls
// are counted one by one as they come, and nothing at its end.
func TestWhatAnAgentDoesByItselfIsATurn(t *testing.T) {
	t.Parallel()
	a := aloneOf(t)
	a.after(t, works, acptest.Says("", "The tests pass."), acptest.Finishes(nil), rests)
	_, _, before := a.now()
	a.own(t, 1).ends(t, harness.StopEndTurn)
	a.sinceIs(t, "turn started by the agent", "is running", "says The tests pass.", "turn ended end_turn", "is idle")
	if _, turns, counts := a.now(); turns != 1 || counts != before {
		t.Errorf("%d turns, %d counts of usage, want 1, %d", turns, counts, before)
	}
}

// HRN-026: a tool call and a thought begin one too, before the agent said a word.
func TestAnOwnTurnBeginsWithWhatTheAgentDoes(t *testing.T) {
	for name, first := range map[string]struct {
		step acptest.Step
		line string
	}{
		"a call":    {call("tool_call", "in_progress"), "call make test in_progress"},
		"a thought": {acptest.Step{Send: map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Hm."}}}, "agent_thought_chunk"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := aloneOf(t)
			a.after(t, works, first.step, call("tool_call_update", "completed"), acptest.Finishes(nil), rests)
			a.own(t, 1).ends(t, harness.StopEndTurn)
			if got := a.since(); len(got) < 3 || !slices.Equal(got[:3], []string{"turn started by the agent", "is running", first.line}) {
				t.Errorf("after the turn there is\n  %s", strings.Join(got, "\n  "))
			}
		})
	}
}

// HRN-026: Claude Code does not rest between two things it takes up in a row, nor say again
// that it works. Each is a turn.
func TestOwnTurnsInARow(t *testing.T) {
	t.Parallel()
	a := aloneOf(t)
	gate, open := acptest.Gate()
	a.after(t, works, acptest.Says("", "The tests pass."), acptest.Finishes(nil), gate, acptest.Says("", "The build is done."), acptest.Finishes(nil), rests)
	a.own(t, 1).ends(t, harness.StopEndTurn)
	open()
	a.own(t, 2).ends(t, harness.StopEndTurn)
	a.sinceIs(t, "turn started by the agent", "is running", "says The tests pass.", "turn ended end_turn", "is idle",
		"turn started by the agent", "is running", "says The build is done.", "turn ended end_turn", "is idle")
}

// HRN-026: an agent that works and says nothing of what it does has a turn after a moment. What
// is over sooner was none.
func TestASilentOwnTurn(t *testing.T) {
	looksSoon(t)
	t.Run("that lasts", func(t *testing.T) {
		a := aloneOf(t)
		gate, open := acptest.Gate()
		a.after(t, works, gate, rests)
		own := a.own(t, 1)
		own.goesOn(t, "while the agent worked")
		open()
		own.ends(t, harness.StopEndTurn)
		a.sinceIs(t, "turn started by the agent", "is running", "turn ended end_turn, no news", "is idle")
	})
	t.Run("that is over at once", func(t *testing.T) {
		a := aloneOf(t)
		a.after(t, works, rests, acptest.Step{After: 300}, works, acptest.Finishes(nil))
		a.goesOnWith(t, true, false, "after the second")
		time.Sleep(3 * ownLook)
		a.sinceIs(t)
	})
}

// HRN-026: Claude Code also goes to work by itself only to make its context shorter, long after
// its turn, which its adapter shows as a call. That is no news, nor is a thought that leads to
// nothing; what it does or says is, each time anew.
func TestWhatIsNewsInAnOwnTurn(t *testing.T) {
	t.Parallel()
	shortens := call("tool_call", "in_progress")
	shortens.Send["title"], shortens.Send["kind"] = "Compact conversation", "think"
	shortens.Send["_meta"] = map[string]any{"claudeCode": map[string]any{"toolName": "compact"}}
	thinks := acptest.Step{Send: map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Hm."}}}
	done := acptest.Finishes(nil)
	a := aloneOf(t)
	var pieces []acptest.Step
	var opens []func()
	for _, piece := range [][]acptest.Step{
		{shortens, call("tool_call_update", "completed")},
		{call("tool_call", "in_progress"), call("tool_call_update", "completed")},
		{thinks},
		{thinks, acptest.Says("", "The tests pass.")},
		{shortens, call("tool_call_update", "completed")},
	} {
		gate, open := acptest.Gate()
		pieces, opens = append(append(append(pieces, gate), piece...), done), append(opens, open)
	}
	a.after(t, append(append([]acptest.Step{works}, pieces...), rests)...)
	for i, open := range opens {
		open()
		a.own(t, i+1).ends(t, harness.StopEndTurn)
	}
	var ends []string
	for _, l := range a.since() {
		if strings.HasPrefix(l, "turn ended") {
			ends = append(ends, l)
		}
	}
	const news, none = "turn ended end_turn", "turn ended end_turn, no news"
	if want := []string{none, news, none, news, none}; !slices.Equal(ends, want) {
		t.Errorf("the turns ended\n  %s\nwant\n  %s", strings.Join(ends, "\n  "), strings.Join(want, "\n  "))
	}
}

// HRN-026: only an agent that says it works has turns of its own, since nobody could tell the
// end of another's. What one does between turns that says nothing of that, or that it rests,
// shows as it is.
func TestAnAgentThatDoesNotSayItWorksHasNoOwnTurn(t *testing.T) {
	for name, before := range map[string][]acptest.Step{
		"says nothing of it": {acptest.Says("", "It runs."), {Answer: "end_turn"}},
		"rests":              {works, acptest.Says("", "It runs."), acptest.Finishes(nil), {Answer: "end_turn"}, rests},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := aloneOf(t)
			gate, open := acptest.Gate()
			a.sends(steps(before, gate, acptest.Says("", "The tests pass."))...).ends(t, harness.StopEndTurn)
			open()
			a.has(t, "ses", "says The tests pass.")
			a.sinceIs(t, "says The tests pass.")
			if tries, _, _ := a.now(); tries != 0 {
				t.Errorf("the engine was asked for a turn %d times", tries)
			}
		})
	}
}

// HRN-026: what an agent does within a turn is part of it, also when it rested in between, and
// nothing of it is left over once the turn is done, stopped or failed.
func TestATurnTheUserBeganIsNoOwnTurn(t *testing.T) {
	looksSoon(t)
	aborted := acptest.Finishes(map[string]any{"is_error": true, "subtype": "error_during_execution", "terminal_reason": "aborted_streaming"})
	for _, c := range []struct {
		name  string
		steps []acptest.Step
		stops bool
		ends  harness.StopReason
	}{
		{"done", steps(works, rests, works, acptest.Says("", "at work"), acptest.Step{After: 300}, acptest.Finishes(nil), acptest.Step{Answer: "end_turn"}, rests), false, harness.StopEndTurn},
		{"stopped", steps(works, acptest.Says("", "at work"), acptest.Step{Stopped: true}, aborted, acptest.Step{Answer: "cancelled"}, rests), true, harness.StopCancelled},
		{"refused", steps(works, acptest.Says("", "at work"), acptest.Finishes(map[string]any{"stop_reason": "refusal"}), acptest.Step{Answer: "refusal"}, rests), false, harness.StopRefusal},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := aloneOf(t)
			u := a.sends(c.steps...)
			a.has(t, "ses", "says at work")
			if c.stops {
				u.stop()
			}
			u.ends(t, c.ends)
			a.goesOnWith(t, false, false, "after the turn")
			time.Sleep(3 * ownLook)
			if _, turns, _ := a.now(); turns != 0 {
				t.Errorf("%d turns of the agent's own:\n%s", turns, strings.Join(a.of("ses"), "\n"))
			}
		})
	}
}

// HRN-026: how a turn of the agent's own ended is what the agent says of it, read by the rules
// its adapter has for a prompt's. One that failed shows why. One that failed since the agent is
// signed out offers the sign-in, and one that a used-up limit refused says which (WFL-005).
func TestHowAnOwnTurnEnds(t *testing.T) {
	ended := func(fields map[string]any) []acptest.Step { return steps(acptest.Finishes(fields)) }
	failed := map[string]any{"is_error": true, "subtype": "error_during_execution", "result": nil, "errors": []any{"one", "two"}}
	wrong := func(kind string) acptest.Step {
		return acptest.Step{Raw: map[string]any{"type": "assistant", "parent_tool_use_id": nil, "error": kind, "message": map[string]any{"id": "m1", "model": syntheticModel}}}
	}
	limit := func(status string) acptest.Step {
		return acptest.Step{Raw: map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": status, "resetsAt": 1798402053, "rateLimitType": "five_hour"}}}
	}
	refused := acptest.Finishes(map[string]any{"is_error": true, "terminal_reason": "api_error", "result": "You've hit your 5-hour limit"})
	const reads = "error You've hit your 5-hour limit"
	for _, c := range []struct {
		name  string
		steps []acptest.Step
		ends  harness.StopReason
		// shows is the error it shows, and is what that is.
		shows string
		is    error
		// limit is the one it says refused it.
		limit string
	}{
		{"done", ended(nil), harness.StopEndTurn, "", nil, ""},
		{"done, by its word that it rests", steps(rests), harness.StopEndTurn, "", nil, ""},
		{"refused", ended(map[string]any{"stop_reason": "refusal", "is_error": true}), harness.StopRefusal, "", nil, ""},
		{"cut short", ended(map[string]any{"stop_reason": "max_tokens"}), harness.StopMaxTokens, "", nil, ""},
		{"broken off by the agent", ended(map[string]any{"is_error": true, "subtype": "error_during_execution", "terminal_reason": "aborted_tools"}), harness.StopCancelled, "", nil, ""},
		{"with a call it could not check", ended(map[string]any{"is_error": true, "permission_denials": []any{map[string]any{"tool_name": "Bash", "auto_mode_unchecked": true}}}), harness.StopEndTurn, "", nil, ""},
		{"failed", ended(map[string]any{"is_error": true, "terminal_reason": "api_error", "result": "API Error: 500 no"}), harness.StopError, "error API Error: 500 no", nil, ""},
		{"failed, with a call the user denied", ended(map[string]any{"is_error": true, "result": "It broke.", "permission_denials": []any{map[string]any{"tool_name": "Bash"}}}), harness.StopError, "error It broke.", nil, ""},
		{"failed, with nothing but a list", ended(failed), harness.StopError, "error one, two", nil, ""},
		{"signed out", ended(map[string]any{"is_error": true, "result": "Not logged in · Please run /login"}), harness.StopError, "error Reference needs you to sign in", harness.ErrSignIn, ""},
		{"at a limit", steps(limit("rejected"), wrong("rate_limit"), refused), harness.StopError, reads, nil, "five_hour until 1798402053"},
		{"at too many requests", steps(limit("allowed"), wrong("rate_limit"), refused), harness.StopError, reads, nil, ""},
		{"for another reason, at a limit", steps(limit("rejected"), wrong("server_error"), refused), harness.StopError, reads, nil, ""},
		{"after one that stands for another", steps(acptest.Finishes(map[string]any{"num_turns": 0, "stop_reason": "refusal"}), acptest.Says("", "more"), acptest.Finishes(nil)), harness.StopEndTurn, "", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := aloneOf(t)
			a.after(t, steps(works, acptest.Says("", "I look."), c.steps)...)
			own := a.own(t, 1)
			own.ends(t, c.ends)
			if (own.err != nil) != (c.ends == harness.StopError) || c.is != nil && !errors.Is(own.err, c.is) {
				t.Errorf("the turn's error is %v", own.err)
			}
			rest := "is idle"
			if c.ends == harness.StopError {
				rest = "is error"
			}
			got := a.since()
			if last := got[len(got)-2:]; !slices.Equal(last, []string{"turn ended " + string(c.ends), rest}) {
				t.Errorf("it ended with %q", last)
			}
			shows := ""
			for _, l := range got {
				if strings.HasPrefix(l, "error ") {
					shows += l
				}
			}
			if !strings.HasPrefix(shows, c.shows) || (shows == "") != (c.shows == "") {
				t.Errorf("it shows %q, want %q", shows, c.shows)
			}
			if got := strings.Join(a.refused, ", "); got != c.limit {
				t.Errorf("it says %q refused it, want %q", got, c.limit)
			}
		})
	}
}

// HRN-026: Stop stops what the agent does by itself. No prompt goes with it that the agent
// would answer, so it is told again until it says that it stopped, and what it asks meanwhile is
// asked no more.
func TestAnOwnTurnIsStopped(t *testing.T) {
	aborted := acptest.Finishes(map[string]any{"is_error": true, "subtype": "error_during_execution", "terminal_reason": "aborted_streaming"})
	t.Run("at work", func(t *testing.T) {
		t.Parallel()
		a := aloneOf(t)
		a.after(t, works, acptest.Says("", "I look."), acptest.Step{Stopped: true}, acptest.Step{Stopped: true}, aborted, rests)
		own := a.own(t, 1)
		a.has(t, "ses", "says I look.")
		own.goesOn(t, "before it was stopped")
		own.stop()
		own.ends(t, harness.StopCancelled)
		if own.err != nil {
			t.Errorf("the turn's error is %v", own.err)
		}
		a.sinceIs(t, "turn started by the agent", "is running", "says I look.", "turn ended cancelled", "is idle")
		a.goesOnWith(t, false, false, "after the stop")
	})
	t.Run("that fails for it", func(t *testing.T) {
		t.Parallel()
		a := aloneOf(t)
		a.after(t, works, acptest.Says("", "I look."), acptest.Step{Stopped: true}, acptest.Finishes(map[string]any{"is_error": true, "subtype": "error_during_execution", "result": "It was cut off."}), rests)
		own := a.own(t, 1)
		a.has(t, "ses", "says I look.")
		own.stop()
		own.ends(t, harness.StopCancelled)
		a.sinceIs(t, "turn started by the agent", "is running", "says I look.", "turn ended cancelled", "is idle")
	})
	for name, busy := range map[string]bool{"as it asks": false, "with what it asked before it was a turn": true} {
		t.Run(name, func(t *testing.T) {
			looksSoon(t)
			a := aloneOf(t)
			a.busy = busy
			a.after(t, works, acptest.Step{Do: edits}, aborted, rests)
			a.asked(t, "")
			a.mu.Lock()
			a.busy = false
			a.mu.Unlock()
			own := a.own(t, 1)
			own.goesOn(t, "before it was stopped")
			own.stop()
			own.ends(t, harness.StopCancelled)
			if open := a.broker.Pending(); len(open) != 0 {
				t.Errorf("it still asks %+v", open)
			}
		})
	}
}

// HRN-026: a turn of the agent's own lasts until the subagents it started are done and it has
// taken up what they said, as any turn does (HRN-025).
func TestAnOwnTurnLastsUntilItsSubagentsAreDone(t *testing.T) {
	t.Parallel()
	a := aloneOf(t)
	gate, open := acptest.Gate()
	a.after(t, steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Finishes(nil), gate,
		acptest.Ends("", "c1", "end_turn"), acptest.Says("", "It is good."), acptest.Finishes(nil), rests)...)
	own := a.own(t, 1)
	a.has(t, "for-c1", "told by agent")
	own.goesOn(t, "while a subagent worked")
	open()
	own.ends(t, harness.StopEndTurn)
	if got := a.since(); !slices.Equal(got[len(got)-3:], []string{"says It is good.", "turn ended end_turn", "is idle"}) {
		t.Errorf("it ended with %q", got[len(got)-3:])
	}
	if _, turns, _ := a.now(); turns != 1 {
		t.Errorf("%d turns of the agent's own, want 1", turns)
	}
}

// HRN-026: while something else holds the session, what the agent does by itself is no turn. It
// is one as soon as that is over, if the agent still works then.
func TestAnOwnTurnBeginsOnceTheSessionIsFree(t *testing.T) {
	looksSoon(t)
	a := aloneOf(t)
	a.busy = true
	gate, open := acptest.Gate()
	a.after(t, works, acptest.Says("", "I look."), gate, acptest.Finishes(nil), rests)
	for tries := 0; tries < 3; time.Sleep(2 * time.Millisecond) {
		tries, _, _ = a.now()
	}
	a.sinceIs(t, "says I look.")
	a.mu.Lock()
	a.busy = false
	a.mu.Unlock()
	own := a.own(t, 1)
	open()
	own.ends(t, harness.StopEndTurn)
	a.sinceIs(t, "says I look.", "turn started by the agent", "is running", "turn ended end_turn", "is idle")
}

// HRN-026: should the agent's word that it is done not come, a turn of its own ends after a
// while without a sign of it, but not while it waits for the user or a call of that turn runs.
func TestAnOwnTurnWhoseEndIsNotSaid(t *testing.T) {
	looksSoon(t)
	quiet, wait := quietWait, questionCallWait
	quietWait, questionCallWait = 400*time.Millisecond, 0
	defer func() { quietWait, questionCallWait = quiet, wait }()
	t.Run("ends", func(t *testing.T) {
		a := aloneOf(t)
		a.after(t, works, acptest.Says("", "I look."))
		a.own(t, 1).ends(t, harness.StopEndTurn)
	})
	for name, does := range map[string]string{"asks": edits, "asks with no call": "ASK WITH NO CALL"} {
		t.Run("goes on while it "+name, func(t *testing.T) {
			a := aloneOf(t)
			a.after(t, works, acptest.Step{Do: does})
			own, asks := a.own(t, 1), a.asked(t, "")
			time.Sleep(quietWait)
			own.goesOn(t, "while the agent asked")
			a.decides(t, asks, asks.Options[0].ID)
			own.ends(t, harness.StopEndTurn)
		})
	}
	t.Run("goes on while a call does", func(t *testing.T) {
		a := aloneOf(t)
		gate, open := acptest.Gate()
		a.after(t, works, call("tool_call", "in_progress"), gate, call("tool_call_update", "completed"))
		own := a.own(t, 1)
		time.Sleep(quietWait)
		own.goesOn(t, "while a call ran")
		open()
		own.ends(t, harness.StopEndTurn)
	})
}

// HRN-026: an agent that exits in a turn of its own ends it, as it does any other.
func TestAnAgentExitsInItsOwnTurn(t *testing.T) {
	t.Parallel()
	a := aloneOf(t)
	a.after(t, works, acptest.Says("", "I look."), acptest.Step{Exit: true})
	own := a.own(t, 1)
	own.ends(t, harness.StopError)
	if !errors.Is(own.err, harness.ErrAgentExited) {
		t.Errorf("the turn's error is %v", own.err)
	}
	if got := a.since(); !slices.Equal(got[len(got)-2:], []string{"turn ended error", "is error"}) {
		t.Errorf("it ended with %q", got[len(got)-2:])
	}
}

// HRN-026, HRN-007: Claude Code at its pinned version, on a stand-in for its model, says when it
// goes to work by itself and how that ends: it takes up what a command it left running gave, is
// stopped or fails at that, and makes its context shorter. scripts/verify-agents.sh downloads
// it; without FREELOOP_AGENTS_DIR it skips.
func TestClaudeCodeGoesOnByItself(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	leaves := map[string]any{"name": "Bash", "input": map[string]any{"command": "sleep 2", "description": "Run the tests", "run_in_background": true}}
	for _, c := range []struct {
		name string
		does []map[string]any
		env  map[string]string
		// takesUp answers the model call about what the command gave, nil as the others.
		takesUp http.HandlerFunc
		ends    harness.StopReason
		// shows is a line of that turn, and last its last ones.
		shows string
		last  []string
	}{
		{"it takes up a command", []map[string]any{leaves}, nil, nil, harness.StopEndTurn, "says done", []string{"turn ended end_turn", "is idle"}},
		{"it is stopped", []map[string]any{leaves}, nil, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
			harness.StopCancelled, "", []string{"turn ended cancelled, no news", "is idle"}},
		{"it fails", []map[string]any{leaves}, nil, func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"no such thing"}}`, http.StatusBadRequest)
		}, harness.StopError, "error API Error: 400 no such thing", []string{"turn ended error", "is error"}},
		// Its adapter does so 54 minutes after the last model call, once the context has 200,000 tokens.
		{"it makes its context shorter", nil, map[string]string{"CLAUDE_AGENT_ACP_IDLE_COMPACT_DELAY_MS": "1000", "CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS": "100000"}, nil,
			harness.StopEndTurn, "call Compact conversation completed", []string{"turn ended end_turn, no news", "is idle"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			stand := standInAnthropic(t, "alone", c.does...)
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				if c.takesUp != nil && bytes.Contains(body, []byte(`<task-notification>\n<task-id>`)) {
					c.takesUp(w, r)
					return
				}
				said := httptest.NewRecorder()
				stand.ServeHTTP(said, r)
				maps.Copy(w.Header(), said.Header())
				w.WriteHeader(said.Code)
				// A context to make shorter, kept for an hour as a subscription's is.
				io.WriteString(w, strings.ReplaceAll(said.Body.String(), `"input_tokens":100,`,
					`"input_tokens":120000,"cache_creation":{"ephemeral_1h_input_tokens":1000,"ephemeral_5m_input_tokens":0},`))
			}))
			defer model.Close()
			agent := claudeAgent(dir)
			env := agent.env
			agent.env = func(url string) map[string]string {
				all := env(url)
				maps.Copy(all, c.env)
				return all
			}
			a := &alone{}
			a.family = realAgent(t, agent, model.URL, func(p *harness.Params) { p.OwnTurn = a.begins })
			if why, err := a.Prompt(context.Background(), harness.Prompt{Text: "Go."}); why != harness.StopEndTurn {
				t.Fatalf("the turn ended %q: %v", why, err)
			}
			own := a.own(t, 1)
			if c.ends == harness.StopCancelled {
				time.Sleep(time.Second) // in the middle of the model's answer
				own.stop()
			}
			own.ends(t, c.ends)
			got := a.since()
			if !slices.Equal(got[len(got)-2:], c.last) || c.shows != "" && !slices.Contains(got, c.shows) {
				t.Errorf("after the turn there is\n  %s\nwant %q in it and %q last", strings.Join(got, "\n  "), c.shows, c.last)
			}
			a.goesOnWith(t, false, false, "after its own turn")
		})
	}
}
