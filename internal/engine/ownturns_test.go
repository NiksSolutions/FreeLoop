package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/session"
)

var (
	atWork = acptest.Step{State: "running"}
	atRest = acptest.Step{State: "idle"}
	edits  = acptest.Step{Do: "edit the notes"}
)

// aloneOf is a session on the reference agent, which says as Claude Code does whether it works.
func aloneOf(t *testing.T, mode string) family {
	t.Helper()
	return familyOf(t, mode, "skills: "+config.SkillsClaudePlugin)
}

// after has the agent end a turn and rest, and then take these steps by itself.
func (f family) after(t *testing.T, then ...acptest.Step) {
	t.Helper()
	gate, open := acptest.Gate()
	f.sends(t, slices.Concat([]acptest.Step{atWork, acptest.Says("", "It runs."), acptest.Finishes(nil), {Answer: "end_turn"}, atRest, gate}, then)...)
	f.rests(t)
	open()
}

// HRN-026: what an agent goes on to do by itself once its turn is over is a turn. The session
// is at work until its end, for which a message waits, and says that it finished.
func TestAnAgentsOwnWorkIsATurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := aloneOf(t, "ask")
	gate, open := acptest.Gate()
	f.after(t, atWork, acptest.Says("", "The tests pass."), gate, acptest.Finishes(nil), atRest)
	f.has(t, f.sid, "says The tests pass.")
	if ses := must(f.e.GetSession(ctx, f.sid))(t); !f.e.turnRunning(f.sid) || ses.Status != session.StatusRunning {
		t.Errorf("a turn runs: %v; the session is %s", f.e.turnRunning(f.sid), ses.Status)
	}
	if got := f.e.CheckQuit(ctx).Working; got != 1 {
		t.Errorf("a quit would stop %d sessions at work, want 1", got)
	}
	if got := f.e.taskState(ctx, f.sid); got != config.TaskRunning {
		t.Errorf("a queue task of the session is %q", got)
	}
	if res := must(f.e.Prompt(ctx, f.sid, acptest.Script(acptest.Says("", "Next."))))(t); !res.Queued {
		t.Error("a message did not wait for the turn's end")
	}
	open()
	f.has(t, f.sid, "says Next.")
	f.rests(t)
	f.is(t, f.sid, "is idle", "is running", "turn", "is running", "message: the user's", "says It runs.", "ended end_turn", "is idle",
		"turn", "is running", "says The tests pass.", "ended end_turn", "is idle",
		"is running", "turn", "is running", "message: the user's", "says Next.", "ended end_turn", "is idle")
	finished := 0
	for _, ev := range must(f.e.Events(ctx, f.sid, 0, 0))(t) {
		if n, ok := f.e.noticeFor(ctx, ev); ok && n.Kind == "finished" {
			finished++
		}
	}
	if all, own := f.turns(t); finished != 3 || all != 3 || own != 1 {
		t.Errorf("%d notices of a finished turn, %d turns, %d of the agent's own, want 3, 3, 1", finished, all, own)
	}
}

// HRN-026: Stop stops what the agent does by itself, with the messages that wait for its end.
func TestAnAgentsOwnTurnIsStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := aloneOf(t, "ask")
	f.after(t, atWork, acptest.Says("", "I look."), acptest.Step{Stopped: true},
		acptest.Finishes(map[string]any{"is_error": true, "subtype": "error_during_execution", "terminal_reason": "aborted_streaming"}), atRest)
	f.has(t, f.sid, "says I look.")
	must(f.e.Prompt(ctx, f.sid, "Next."))(t)
	if err := f.e.Cancel(f.sid); err != nil {
		t.Fatal(err)
	}
	f.rests(t)
	f.has(t, f.sid, "notice: You stopped the turn. 1 queued message was not sent.")
	got := f.lines(t, f.sid)
	if last := got[len(got)-2:]; !slices.Equal(last, []string{"ended cancelled", "is idle"}) || !hasRuntime(f.e, f.sid) {
		t.Errorf("the turn ended with %q; the agent is kept: %v", last, hasRuntime(f.e, f.sid))
	}
}

// ownWork is a session whose agent is at work by itself, and says whether that was stopped.
type ownWork struct {
	harness.Session
	stopped chan bool
}

func (s ownWork) OwnTurn(ctx context.Context) (harness.StopReason, error) {
	s.stopped <- ctx.Err() != nil
	return harness.StopCancelled, nil
}

// HRN-026: a Stop in the moment such a turn begins reaches the agent, which is at work by then.
func TestAnAgentsOwnTurnIsStoppedAsItBegins(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "s", "ask")
	r := &runtime{sid: ses.ID, hs: ownWork{stopped: make(chan bool, 1)}}
	r.mu.Lock()
	e.begin(r, queued{own: true})
	done := r.done
	r.cancel()
	r.mu.Unlock()
	<-done
	select {
	case stopped := <-r.hs.(ownWork).stopped:
		if !stopped {
			t.Error("the agent was not told to stop")
		}
	default:
		t.Error("the agent's turn was not followed")
	}
}

// HRN-026: an agent that exits in a turn of its own starts again with the next message.
func TestAnAgentThatExitsInItsOwnTurn(t *testing.T) {
	t.Parallel()
	f := aloneOf(t, "accept_edits")
	gate, open := acptest.Gate()
	f.sends(t, atWork, acptest.Step{Answer: "end_turn"}, atRest, gate, atWork, acptest.Says("", "I look."), acptest.Step{Exit: true})
	f.rests(t)
	open()
	f.has(t, f.sid, "notice: The agent stopped. Your next message starts it again.")
	until(t, "the agent's session to go", func() bool { return !hasRuntime(f.e, f.sid) })
	must(f.e.Prompt(context.Background(), f.sid, "Go on."))(t)
	f.has(t, f.sid, "call completed")
	f.rests(t)
}

// checked is the session with a check of its project's.
func (f family) checked(t *testing.T, c config.Check) checkedSession {
	t.Helper()
	if _, err := f.e.SetProjectTrust(context.Background(), f.root, true); err != nil {
		t.Fatal(err)
	}
	s := checkedSession{e: f.e, sid: f.sid, root: f.root}
	s.setCheck(t, c)
	return s
}

// turns is how many turns a session has had, and how many of those its agent began by itself.
func (f family) turns(t *testing.T) (all, own int) {
	t.Helper()
	for _, ev := range must(f.e.Events(context.Background(), f.sid, 0, 0))(t) {
		if ev.Type == event.TurnStarted {
			all++
		}
		if ownTurn(ev) {
			own++
		}
	}
	return all, own
}

// HRN-024 with HRN-026: the project's check follows a turn the agent began by itself, for what
// changed since the check before, and a failure goes back to it. The rounds go on from the
// user's message, or an agent could keep itself at work.
func TestTheCheckAfterAnAgentsOwnTurn(t *testing.T) {
	t.Parallel()
	f := aloneOf(t, "accept_edits")
	one := 1
	s := f.checked(t, config.Check{Command: "exit 1", Rounds: &one})
	gate, open := acptest.Gate()
	f.after(t, atWork, edits, acptest.Finishes(nil), atRest, gate, atWork, edits, acptest.Finishes(nil), atRest)
	until(t, "the check and its round", func() bool { return statuses(s.checks(t)) == "unchanged running failed running failed" })
	f.rests(t)
	open()
	until(t, "the check after the second", func() bool { return statuses(s.checks(t)) == "unchanged running failed running failed running failed" })
	f.rests(t)
	if all, own := f.turns(t); all != 4 || own != 2 {
		t.Errorf("%d turns, %d of the agent's own, want 4, 2: the user's, its own, the failed check's and its own", all, own)
	}
}

// HRN-026: while the project's check runs, what the agent does by itself is no turn. It is one
// once the check is over, if it still goes on.
func TestAnAgentsOwnTurnWaitsForTheCheck(t *testing.T) {
	t.Parallel()
	f := aloneOf(t, "accept_edits")
	over := filepath.Join(t.TempDir(), "over")
	s := f.checked(t, config.Check{Command: "until test -e '" + filepath.ToSlash(over) + "'; do sleep 0.05; done"})
	gate, open := acptest.Gate()
	goes, on := acptest.Gate()
	f.sends(t, atWork, edits, acptest.Finishes(nil), acptest.Step{Answer: "end_turn"}, atRest, goes, atWork, acptest.Says("", "I look."), gate, acptest.Finishes(nil), atRest)
	until(t, "the check", func() bool { return statuses(s.checks(t)) == "running" })
	on()
	f.has(t, f.sid, "says I look.")
	time.Sleep(1200 * time.Millisecond) // the app looks after a second
	if all, _ := f.turns(t); all != 1 {
		t.Errorf("%d turns while the check ran, want 1", all)
	}
	if err := os.WriteFile(over, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	until(t, "the agent's own turn", func() bool { _, own := f.turns(t); return own == 1 })
	open()
	f.rests(t)
	if got := statuses(s.checks(t)); got != "running passed unchanged" {
		t.Errorf("the checks: %q", got)
	}
}

// HRN-026: a turn of the agent's own in which it only made its context shorter shows as any
// other, but nobody is told of it, and the project's check has nothing to look at.
func TestAnOwnTurnThatIsNoNews(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := aloneOf(t, "accept_edits")
	s := f.checked(t, config.Check{Command: "exit 0"})
	card := func(kind, status string) acptest.Step {
		return acptest.Step{Send: map[string]any{"sessionUpdate": kind, "toolCallId": "k1", "status": status, "title": "Compact conversation", "kind": "think",
			"_meta": map[string]any{"claudeCode": map[string]any{"toolName": "compact"}}}}
	}
	gate, open := acptest.Gate()
	f.after(t, atWork, card("tool_call", "in_progress"), gate, card("tool_call_update", "completed"), acptest.Finishes(nil), atRest)
	f.has(t, f.sid, "call Compact conversation in_progress")
	if ses := must(f.e.GetSession(ctx, f.sid))(t); ses.Status != session.StatusRunning {
		t.Errorf("the session is %s while its agent works", ses.Status)
	}
	open()
	until(t, "the turn's end", func() bool { return !f.e.turnRunning(f.sid) })
	told := 0
	for _, ev := range must(f.e.Events(ctx, f.sid, 0, 0))(t) {
		if _, ok := f.e.noticeFor(ctx, ev); ok {
			told++
		}
	}
	if _, own := f.turns(t); own != 1 || told != 1 || statuses(s.checks(t)) != "unchanged" {
		t.Errorf("%d turns of the agent's own, %d notices, checks %q; want 1, and a notice and a check for the user's turn", own, told, statuses(s.checks(t)))
	}
}

// HRN-023 with HRN-026: a turn a helper began by itself is not the follow-up that waits for it,
// and what its parent knows still holds when nothing happened in it.
func TestAHelpersOwnTurnIsNoFollowUp(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	lead, _ := demoSession(t, e, "lead", "ask")
	helper, _ := demoSession(t, e, "helper", "ask")
	e.helpers.mu.Lock()
	track := &helperTrack{parent: lead.ID, state: harness.HelperWorking, sent: 1, told: true}
	e.helpers.of = map[string]*helperTrack{helper.ID: track}
	e.helpers.mu.Unlock()
	state := func() (string, int) {
		e.helpers.mu.Lock()
		defer e.helpers.mu.Unlock()
		return track.state, track.sent
	}
	for _, c := range []struct {
		typ   event.Type
		data  any
		state string
		sent  int
	}{
		{event.TurnStarted, event.TurnStartedData{Own: true}, harness.HelperWorking, 1},
		{event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"}, harness.HelperWorking, 1},
		{event.TurnStarted, event.TurnStartedData{}, harness.HelperWorking, 0},
		{event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"}, harness.HelperDone, 0},
	} {
		e.emit(helper.ID, c.typ, c.data)
		if state, sent := state(); state != c.state || sent != c.sent {
			t.Errorf("after %s the helper is %s with %d messages to come, want %s, %d", c.typ, state, sent, c.state, c.sent)
		}
	}
	for _, c := range []struct{ knew, silent, told bool }{{true, true, true}, {false, true, false}, {true, false, false}} {
		e.helpers.mu.Lock()
		track.told = c.knew
		e.helpers.mu.Unlock()
		e.emit(helper.ID, event.TurnStarted, event.TurnStartedData{Own: true})
		e.emit(helper.ID, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn", Silent: c.silent})
		e.helpers.mu.Lock()
		if track.told != c.told || track.state != harness.HelperDone {
			t.Errorf("%+v: the helper is %s, told %v", c, track.state, track.told)
		}
		e.helpers.mu.Unlock()
	}
}

// WFL-005 with HRN-026: a limit that refuses what an agent does by itself is one an unattended
// run can wait for.
func TestALimitInAnAgentsOwnTurn(t *testing.T) {
	t.Parallel()
	f := aloneOf(t, "ask")
	resets := time.Now().Add(2 * time.Hour).Unix()
	f.after(t, atWork, acptest.Says("", "I look."),
		acptest.Step{Raw: map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "resetsAt": resets, "rateLimitType": "five_hour"}}},
		acptest.Step{Raw: map[string]any{"type": "assistant", "parent_tool_use_id": nil, "error": "rate_limit", "message": map[string]any{"id": "m1", "model": "<synthetic>"}}},
		acptest.Finishes(map[string]any{"is_error": true, "terminal_reason": "api_error", "result": "You've hit your 5-hour limit"}), atRest)
	f.has(t, f.sid, "ended error")
	f.rests(t)
	stop, err := f.e.stoppedAtLimit(context.Background(), f.sid)
	if err != nil || stop == nil || stop.next.Before(time.Unix(resets, 0)) || stop.next.After(time.Unix(resets, 0).Add(time.Hour)) {
		t.Errorf("stopped at %+v, %v; want at the 5-hour limit, until a moment after it resets", stop, err)
	}
}
