package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// An AFK run waits out a limit of its agent's account (WFL-005, WFL-007). A limit that
// holds before an issue starts keeps its task on the queue (SES-025). One reached while a
// session works ends its turn, so its task goes back on the queue, with the session it has,
// and waits there for the reset as the others do: for room, for as long as the queue or the
// run is paused, and not at all once a budget is reached. Then the session gets one message
// of the app's to go on where it stopped. A review, otherwise no task of the queue's, is one
// from then on; and a failed check that a limit kept from its session goes to it then
// (HRN-024).
//
// That a session stopped at a limit is read from its transcript each time, not kept beside
// it: a message that began a turn since, the app's or the user's, is the answer. So a
// restart of the app neither forgets the session nor sends the message twice.

// LimitVia marks the message the app sends a session to go on after a limit.
const LimitVia = "limit"

// limitMargin is how long after a reset a session goes on, since the agent's clock and this
// one's differ.
const limitMargin = time.Minute

// limitPast is how long ago the reset may be that an agent names as it refuses a turn: for
// the clocks, it counts as now. One further back does not say when the limit resets.
const limitPast = 10 * time.Minute

// limitStop is how a session stopped at a limit of its agent's account.
type limitStop struct {
	// why says which limit, how full it is and until when, as the queue says it of a task
	// that has not started, and label is the limit's name in a sentence.
	why, label string
	// next is when the session goes on, zero when the agent named no reset to come.
	next time.Time
	// check is the failed check the limit kept from going back to the session, nil when
	// the agent refused its turn.
	check *event.TurnCheckData
}

// resetText is when a limit resets, with the date once the weekday alone could be the one
// of this week.
func resetText(at time.Time) string {
	if time.Until(at) > 6*24*time.Hour {
		return at.Local().Format("Mon 2 Jan 15:04")
	}
	return at.Local().Format("Mon 15:04")
}

// refusedTurn is the stop at the limit an agent refused a turn for, as it said at.
func refusedTurn(d event.LimitData, at time.Time) *limitStop {
	win, _ := reachedWindow(d)
	stop := &limitStop{label: strings.ToLower(cmp.Or(win.Label, "limit"))}
	stop.why = fmt.Sprintf("%s's %s is used up, and the agent did not say when it resets", d.Source, stop.label)
	until := time.Unix(win.ResetsAt, 0)
	if win.ResetsAt <= 0 || until.Before(at.Add(-limitPast)) {
		return stop
	}
	if until.Before(at) {
		until = at
	}
	stop.why, stop.next = limitHold{Label: win.Label, Used: win.UsedPercent, Until: until}.note(d.Source), until.Add(limitMargin)
	return stop
}

// stoppedAtLimit says at which limit session sid stopped: its agent refused its last turn
// for it, or a failed check did not go back to it. It is nil for a session that stopped for
// another reason or goes on: at work, sent a message since, continued elsewhere or archived.
func (e *Engine) stoppedAtLimit(ctx context.Context, sid string) (*limitStop, error) {
	ses, err := e.store.GetSession(ctx, sid)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	case ses.Status == session.StatusArchived || e.turnRunning(sid):
		return nil, nil
	}
	var stop *limitStop
	refused := false
	err = e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		switch ev.Type {
		case event.TurnCheck:
			var d event.TurnCheckData
			if json.Unmarshal(ev.Data, &d) == nil && d.Status == event.CheckFailed && d.HeldUntil > 0 {
				stop = &limitStop{why: strings.TrimRight(d.Held, "."), next: time.Unix(d.HeldUntil, 0).Add(limitMargin), check: &d}
			}
			return true
		case event.TurnEnded:
			var d event.TurnEndedData
			refused = json.Unmarshal(ev.Data, &d) == nil && d.StopReason == string(harness.StopError)
			return !refused
		case event.LimitUpdate:
			var d event.LimitData
			if !refused || json.Unmarshal(ev.Data, &d) != nil || d.Refused == "" {
				return false
			}
			stop = refusedTurn(d, ev.TS)
			return true
		case event.Error:
			// One after the turn is of an agent that did not start since.
			return !refused
		case event.TurnStarted, event.UserMessageChunk, event.HandedOff, event.Rewind:
			return true
		}
		return false
	})
	if err != nil || stop == nil {
		return nil, err
	}
	if stop.check == nil {
		// Continued on another profile, as this one's says for a limit (HRN-020).
		if _, elsewhere := e.limitProfile(ctx, ses); elsewhere {
			return nil, nil
		}
		return stop, nil
	}
	// Switched off since, or given fewer rounds.
	if c := e.checkOf(ctx, sid); c.Empty() || stop.check.Round >= c.RoundLimit() {
		return nil, nil
	}
	return stop, nil
}

// notContinued starts why a session that stopped at a limit does not go on after all.
const notContinued = "stopped at a limit and not continued: "

// goOnLater puts task t of a run back on the queue when it is over since its session
// stopped at a limit that resets, to go on in it then. It returns the task as it is now,
// and the limit, also one with no reset to wait for, which leaves the task as it was. A
// review's session comes without a task and gets one. A task with a note failed for that.
func (e *Engine) goOnLater(ctx context.Context, t config.Task) (config.Task, *limitStop, error) {
	if t.State != config.TaskDone && t.State != config.TaskFailed || t.Note != "" {
		return t, nil, nil
	}
	stop, err := e.stoppedAtLimit(ctx, t.SessionID)
	if err != nil || stop == nil || stop.next.IsZero() {
		return t, stop, err
	}
	later, again := t, false
	q, err := e.changeQueue(func(q *config.Queue) error {
		i := slices.IndexFunc(q.Tasks, func(have config.Task) bool { return have.RunID == t.RunID && have.SessionID == t.SessionID })
		if i < 0 {
			t.ID, t.AddedAt = fmt.Sprintf("task_%d", time.Now().UnixNano()), time.Now().UTC()
			i, q.Tasks = len(q.Tasks), append(q.Tasks, t)
		}
		if again = q.Tasks[i].State != config.TaskWaiting; again {
			q.Tasks[i].State, q.Tasks[i].GoOn, q.Tasks[i].Note = config.TaskWaiting, true, stop.why
		}
		later = q.Tasks[i]
		return nil
	})
	if err != nil {
		return t, stop, err
	}
	if again {
		e.notifyQueue(q)
		e.emit(t.SessionID, event.Notice, event.NoticeData{Message: stop.why + ". The AFK run waits for that and then goes on in this session by itself."})
		// Nor does it need the user meanwhile (goesOnAlone), so it is not in error either.
		if ses, err := e.store.GetSession(ctx, t.SessionID); err == nil && ses.Status == session.StatusError {
			e.DismissError(ctx, t.SessionID)
		}
	}
	return later, stop, nil
}

// goesOnAlone are the sessions that stopped at a limit and go on after the reset without
// the user.
func (e *Engine) goesOnAlone() map[string]bool {
	out := map[string]bool{}
	q, err := e.Queue()
	if err != nil {
		return out
	}
	for _, t := range q.Tasks {
		if t.GoOn && t.State == config.TaskWaiting {
			out[t.SessionID] = true
		}
	}
	return out
}

// goOn sends the session of a task that waited for a limit's reset the one message it goes
// on with: the failed check the limit held back, or to go on. One that goes on already gets
// none.
func (e *Engine) goOn(ctx context.Context, t config.Task) error {
	stop, err := e.stoppedAtLimit(ctx, t.SessionID)
	if err != nil || stop == nil {
		return err
	}
	q := queued{via: LimitVia, noMentions: true, gate: func() error {
		err := e.runGate(t)
		if errors.Is(err, errRunEnded) {
			return errors.New("The AFK run ended, so it does not go on in this session.")
		}
		return err
	}}
	if d := stop.check; d != nil {
		q.via, q.round = CheckVia, d.Round+1
		q.text = failedCheck(*d, q.round)
	} else {
		q.round = e.roundNow(ctx, t.SessionID)
		q.text = fmt.Sprintf("Note from Freeloop, not from the user: your last turn stopped because the %s of your account was used up. It has reset since. Go on with the same task from where you stopped. Look first at what is done already, so that nothing is done twice.", stop.label)
	}
	_, err = e.enqueue(ctx, t.SessionID, q)
	return err
}

// roundNow is how many failed checks went back to session sid since the user's last
// message, for a runtime that did not count them, as after a restart of the app.
func (e *Engine) roundNow(ctx context.Context, sid string) (round int) {
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		switch ev.Type {
		case event.TurnCheck:
			var d event.TurnCheckData
			if json.Unmarshal(ev.Data, &d) != nil || d.Status == event.CheckRunning {
				return false
			}
			if round = d.Round; d.Sent == event.SentRound {
				round++
			}
			return true
		case event.UserMessageChunk:
			var d event.MessageChunk
			return json.Unmarshal(ev.Data, &d) == nil && !(queued{via: d.Via}).fromApp()
		}
		return false
	})
	if err != nil {
		return 0
	}
	return round
}
