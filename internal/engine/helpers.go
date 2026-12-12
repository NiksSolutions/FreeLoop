package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Helper sessions (HRN-023): sessions a session's agent starts to work for it, in
// the background, whose answers it waits for. A helper is a child session, as a
// subagent of the task tool is (HRN-014), which is a helper waited for at once.
//
// helperWatch follows the helpers' events as they are saved and keeps the state each
// is in; a change is recorded in the parent's transcript as a helper event and wakes
// the waits. It starts empty with the app: a helper from before is read from its
// transcript when asked for, and followed again from its next turn.

// HelperTitle starts a helper session's title.
const HelperTitle = "Helper: "

// helperAnswerMax is how much of a helper's answer a wait returns.
const helperAnswerMax = 20000

type helperWatch struct {
	mu sync.Mutex
	// of holds the helpers followed, by session; not, the sessions known to be none.
	of  map[string]*helperTrack
	not map[string]bool
	// wake is closed, and made anew, when a helper's state changes.
	wake chan struct{}
	// out are the events to record, in order, and sending says one goroutine is at it.
	out     []helperOut
	sending bool
}

type helperTrack struct {
	parent, name, state string
	// returned says a wait gave this settled state to the agent.
	returned bool
}

type helperOut struct {
	parent string
	data   event.HelperData
}

// changed returns a channel closed at the next change of a helper's state.
func (w *helperWatch) changed() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wake == nil {
		w.wake = make(chan struct{})
	}
	return w.wake
}

// set puts a followed helper in a state. It reports false when nothing changed.
// Called with w.mu held.
func (w *helperWatch) set(sid, state string) bool {
	t := w.of[sid]
	if t == nil || t.state == state {
		return false
	}
	t.state, t.returned = state, false
	w.out = append(w.out, helperOut{parent: t.parent, data: event.HelperData{SessionID: sid, Name: t.name, State: state}})
	if w.wake != nil {
		close(w.wake)
		w.wake = nil
	}
	return true
}

// follow starts following a helper, in a state.
func (e *Engine) followHelper(sid, parent, name, state string) {
	w := &e.helpers
	w.mu.Lock()
	if w.of == nil {
		w.of = map[string]*helperTrack{}
	}
	if w.of[sid] == nil {
		w.of[sid] = &helperTrack{parent: parent, name: name}
	}
	delete(w.not, sid)
	w.set(sid, state)
	w.mu.Unlock()
	e.sendHelperEvents()
}

// sendHelperEvents records the waiting helper events, in order, on a goroutine of
// its own: what calls it may be inside the store's append.
func (e *Engine) sendHelperEvents() {
	w := &e.helpers
	w.mu.Lock()
	if w.sending || len(w.out) == 0 {
		w.mu.Unlock()
		return
	}
	w.sending = true
	w.mu.Unlock()
	e.goSafely("recording a helper's state", func() {
		for {
			w.mu.Lock()
			if len(w.out) == 0 {
				w.sending = false
				w.mu.Unlock()
				return
			}
			o := w.out[0]
			w.out = w.out[1:]
			w.mu.Unlock()
			e.emit(o.parent, event.Helper, o.data)
		}
	})
}

// observeHelper follows a saved event of what may be a helper. It runs inside the
// store's append.
func (e *Engine) observeHelper(ev event.Event) {
	var state string
	switch ev.Type {
	case event.TurnStarted:
		state = harness.HelperWorking
	case event.TurnEnded:
		var d event.TurnEndedData
		json.Unmarshal(ev.Data, &d)
		state = endedAs(d.StopReason)
	case event.SessionStatus:
		var d event.SessionStatusData
		json.Unmarshal(ev.Data, &d)
		switch session.Status(d.Status) {
		case session.StatusWaitingPermission, session.StatusWaitingInput:
			state = harness.HelperWaiting
		case session.StatusRunning:
			state = harness.HelperWorking
		case session.StatusError:
			state = harness.HelperFailed
		default:
			return
		}
	default:
		return
	}
	w := &e.helpers
	w.mu.Lock()
	t, known := w.of[ev.SID]
	none := w.not[ev.SID]
	if known {
		// A turn that ended stays ended whatever its session's status says after.
		if ev.Type != event.SessionStatus || !settledState(t.state) || state == harness.HelperFailed {
			w.set(ev.SID, state)
		}
	}
	w.mu.Unlock()
	switch {
	case known:
		e.sendHelperEvents()
	case !none && ev.Type == event.TurnStarted:
		// A helper from before the app started, working again: followed from here.
		sid := ev.SID
		e.goSafely("following a helper", func() {
			ctx := context.Background()
			ses, err := e.store.GetSession(ctx, sid)
			if err != nil {
				return
			}
			if !isHelper(ses) {
				w.mu.Lock()
				if w.not == nil {
					w.not = map[string]bool{}
				}
				w.not[sid] = true
				w.mu.Unlock()
				return
			}
			e.followHelper(sid, ses.ParentID, helperName(ses), e.helperStateStored(ctx, ses))
		})
	}
}

// settledState reports a state of a turn that ended.
func settledState(state string) bool {
	return state == harness.HelperDone || state == harness.HelperFailed || state == harness.HelperStopped
}

// endedAs is the state of a helper whose turn ended for a reason.
func endedAs(stop string) string {
	switch harness.StopReason(stop) {
	case harness.StopCancelled:
		return harness.HelperStopped
	case harness.StopError:
		return harness.HelperFailed
	}
	return harness.HelperDone
}

// isHelper reports a session another started to work for it; a review is a child
// too, and none.
func isHelper(ses session.Session) bool {
	return ses.ParentID != "" && !slices.Contains(ses.Tags, ReviewTag)
}

// helperName is a helper's name: its title without what marks it a helper.
func helperName(ses session.Session) string {
	return strings.TrimPrefix(strings.TrimPrefix(ses.Title, HelperTitle), "Subagent: ")
}

// helperStateStored reads a helper's state from what is saved, for one not followed.
func (e *Engine) helperStateStored(ctx context.Context, ses session.Session) string {
	for _, r := range e.broker.Pending() {
		if r.SessionID == ses.ID {
			return harness.HelperWaiting
		}
	}
	if ses.Status == session.StatusError {
		return harness.HelperFailed
	}
	state := harness.HelperWorking
	found := false
	err := e.store.ScanBack(ctx, ses.ID, func(ev event.Event) bool {
		switch ev.Type {
		case event.TurnEnded:
			var d event.TurnEndedData
			json.Unmarshal(ev.Data, &d)
			state, found = endedAs(d.StopReason), true
		case event.TurnStarted:
			found = true
		}
		return found
	})
	// No turn's end, and no turn running: the app stopped under it, or it never began.
	if err != nil || (state == harness.HelperWorking && !e.turnRunning(ses.ID)) {
		return harness.HelperStopped
	}
	return state
}

// helpersOf are a session's helpers as they are, in the order started.
func (e *Engine) helpersOf(ctx context.Context, parent string) []harness.Helper {
	var out []harness.Helper
	for _, ses := range e.subagentsOf(ctx, parent) {
		if !isHelper(ses) || ses.Status == session.StatusArchived {
			continue
		}
		e.helpers.mu.Lock()
		t := e.helpers.of[ses.ID]
		var state string
		if t != nil {
			state = t.state
		}
		e.helpers.mu.Unlock()
		if t == nil {
			state = e.helperStateStored(ctx, ses)
		}
		out = append(out, harness.Helper{SessionID: ses.ID, Name: helperName(ses), State: state, Model: ses.Model, Mode: permission.Mode(ses.Mode)})
	}
	slices.SortFunc(out, func(a, b harness.Helper) int { return cmp.Compare(a.SessionID, b.SessionID) })
	return out
}

// startHelper makes a helper session of parent and sends it its task. It returns
// with the helper working.
func (e *Engine) startHelper(ctx context.Context, parentID, description, prompt string) (session.Session, error) {
	parent, err := e.store.GetSession(ctx, parentID)
	if err != nil {
		return session.Session{}, err
	}
	next, chosen := e.nextSubagent(parent)
	if permission.Mode(parent.Mode) == permission.ModePlan {
		next.Mode = permission.ModePlan
	}
	name := strings.TrimSpace(description)
	req := CreateSessionRequest{
		Title: HelperTitle + name, ProjectRoot: parent.ProjectRoot, EnvironmentID: parent.EnvironmentID,
		ProfileID: parent.ProfileID, ProviderID: next.Provider, Model: next.Model, Mode: string(next.Mode), chosenMode: chosen,
		parent: parent.ID, optimizer: cmp.Or(parent.Optimizer, config.OptimizerOff),
	}
	if parent.Worktree != "" {
		req.shareWorktree = &parent
	}
	child, err := e.CreateSession(ctx, req)
	if err != nil {
		return session.Session{}, err
	}
	e.followHelper(child.ID, parent.ID, name, harness.HelperWorking)
	// The model wrote this text, so its @ words attach nothing.
	if _, err := e.enqueue(ctx, child.ID, queued{text: prompt, noMentions: true}); err != nil {
		e.followHelper(child.ID, parent.ID, name, harness.HelperFailed)
		return child, err
	}
	return child, nil
}

// Start starts a helper in the background.
func (s sessionSubagents) Start(ctx context.Context, description, prompt string) (harness.Helper, error) {
	child, err := s.e.startHelper(ctx, s.sid, description, prompt)
	if err != nil {
		return harness.Helper{SessionID: child.ID}, err
	}
	return harness.Helper{SessionID: child.ID, Name: helperName(child), State: harness.HelperWorking, Model: child.Model, Mode: permission.Mode(child.Mode)}, nil
}

// List returns the session's helpers as they are.
func (s sessionSubagents) List(ctx context.Context) ([]harness.Helper, error) {
	return s.e.helpersOf(ctx, s.sid), nil
}

// Wait returns the helpers named, all of the session's for none named, once each
// has settled, or, for any, once one has settled that no wait returned yet; at the
// timeout, or with none at work, as they are. A settled helper comes with its answer.
func (s sessionSubagents) Wait(ctx context.Context, ids []string, any bool, timeout time.Duration) ([]harness.Helper, error) {
	e := s.e
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		changed := e.helpers.changed()
		all := e.helpersOf(ctx, s.sid)
		list := all
		if len(ids) > 0 {
			list = nil
			for _, id := range ids {
				i := slices.IndexFunc(all, func(h harness.Helper) bool { return h.SessionID == id })
				if i < 0 {
					return nil, fmt.Errorf("%s is not a helper of this session", id)
				}
				list = append(list, all[i])
			}
		}
		working, fresh := 0, 0
		e.helpers.mu.Lock()
		for _, h := range list {
			if !h.Settled() {
				working++
			} else if t := e.helpers.of[h.SessionID]; t == nil || !t.returned {
				fresh++
			}
		}
		e.helpers.mu.Unlock()
		if working > 0 && !(any && fresh > 0) {
			select {
			case <-changed:
				continue
			case <-time.After(time.Second):
				// What is not followed changes unseen.
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-deadline.C:
			}
		}
		// The answers are read before the lock: reading takes the store.
		answers := map[string]string{}
		for _, h := range list {
			if h.Settled() {
				if events, err := e.store.Events(ctx, h.SessionID, 0); err == nil {
					answers[h.SessionID] = truncate(lastReply(events), helperAnswerMax)
				}
			}
		}
		e.helpers.mu.Lock()
		for i, h := range list {
			if h.Settled() {
				if t := e.helpers.of[h.SessionID]; t != nil && t.state == h.State {
					t.returned = true
				}
				list[i].Text = answers[h.SessionID]
			}
		}
		e.helpers.mu.Unlock()
		return list, nil
	}
}
