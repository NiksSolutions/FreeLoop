package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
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
	// sent counts the follow-ups sent whose turns have not begun: a turn that ends
	// with one still to come leaves the helper working.
	sent int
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

// followHelper starts following a helper, in a state; none leaves its state as it is.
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
	if state != "" {
		w.set(sid, state)
	}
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
		switch {
		case ev.Type == event.TurnStarted && t.sent > 0:
			t.sent--
		case ev.Type == event.TurnEnded && state == harness.HelperDone && t.sent > 0:
			// A follow-up is queued behind the turn: it starts next.
			state = harness.HelperWorking
		case ev.Type == event.TurnEnded:
			// Stopped or failed: what was queued behind it went too.
			t.sent = 0
		}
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

// helperOf is session id, if it is a helper of session parent that was not archived.
// Every call that names a helper goes through it: a session steers only its own.
func (e *Engine) helperOf(ctx context.Context, parent, id string) (session.Session, error) {
	ses, err := e.store.GetSession(ctx, id)
	if err != nil || ses.ParentID != parent || !isHelper(ses) {
		return session.Session{}, fmt.Errorf("%s is not a helper of this session", id)
	}
	if ses.Status == session.StatusArchived {
		return session.Session{}, fmt.Errorf("helper %s was archived", id)
	}
	return ses, nil
}

// helperNow is a helper of parent as it is.
func (e *Engine) helperNow(ctx context.Context, parent, id string) harness.Helper {
	for _, h := range e.helpersOf(ctx, parent) {
		if h.SessionID == id {
			return h
		}
	}
	return harness.Helper{SessionID: id}
}

// sendHelper sends a helper of parent a follow-up.
func (e *Engine) sendHelper(ctx context.Context, parent, id, text string) (harness.Helper, error) {
	ses, err := e.helperOf(ctx, parent, id)
	if err != nil {
		return harness.Helper{}, err
	}
	if strings.TrimSpace(text) == "" {
		return harness.Helper{}, errors.New("the message is empty")
	}
	e.followHelper(id, parent, helperName(ses), "")
	w := &e.helpers
	w.mu.Lock()
	w.of[id].sent++
	w.set(id, harness.HelperWorking)
	w.mu.Unlock()
	e.sendHelperEvents()
	// The model wrote this text, so its @ words attach nothing.
	if _, err := e.enqueue(ctx, id, queued{text: text, noMentions: true}); err != nil {
		// Read before the lock: the store's append takes it.
		state := e.helperStateStored(ctx, ses)
		w.mu.Lock()
		w.of[id].sent = 0
		w.set(id, state)
		w.mu.Unlock()
		e.sendHelperEvents()
		return harness.Helper{}, err
	}
	return e.helperNow(ctx, parent, id), nil
}

// stopHelper stops a helper of parent: its turn, and the follow-ups queued behind it.
func (e *Engine) stopHelper(ctx context.Context, parent, id string) (harness.Helper, error) {
	if _, err := e.helperOf(ctx, parent, id); err != nil {
		return harness.Helper{}, err
	}
	e.helpers.mu.Lock()
	if t := e.helpers.of[id]; t != nil {
		t.sent = 0
	}
	e.helpers.mu.Unlock()
	e.stopTurn(id, "Stopped by the session that started this helper.")
	return e.helperNow(ctx, parent, id), nil
}

// startHelper makes a helper session of parent and sends it its task. It returns
// with the helper working.
func (e *Engine) startHelper(ctx context.Context, parentID string, hr harness.HelperRequest) (session.Session, error) {
	parent, err := e.store.GetSession(ctx, parentID)
	if err != nil {
		return session.Session{}, err
	}
	project, err := e.store.GetProject(ctx, parent.ProjectID)
	if err != nil {
		return session.Session{}, err
	}
	next, chosen := e.nextSubagent(parent)
	if permission.Mode(parent.Mode) == permission.ModePlan {
		next.Mode = permission.ModePlan
	}
	name := strings.TrimSpace(hr.Description)
	own := cmp.Or(parent.ProfileID, config.DefaultProfileID)
	profileID := cmp.Or(strings.TrimSpace(hr.Profile), own)
	prof, err := e.helperProfile(ctx, project, profileID)
	if err != nil {
		return session.Session{}, err
	}
	req := CreateSessionRequest{
		Title: HelperTitle + name, ProjectRoot: parent.ProjectRoot, EnvironmentID: parent.EnvironmentID,
		ProfileID: profileID, parent: parent.ID,
	}
	mode, model := next.Mode, next.Model
	if profileID == own {
		// The session's own agent, on what the user chose for its helpers, else its own.
		req.ProviderID, req.Model = next.Provider, next.Model
		req.optimizer = cmp.Or(parent.Optimizer, config.OptimizerOff)
	} else {
		// Another profile's agent and model, in the tighter of the two modes.
		mode = tighter(mode, permission.Mode(e.startMode(prof)))
		model = e.profileModel(prof)
	}
	req.Mode, req.chosenMode = string(mode), chosen && mode == next.Mode
	// Before the user is asked: a start that may not happen asks nothing.
	if err := e.helperRoom(ctx, parent.ID, profileID); err != nil {
		return session.Session{}, err
	}
	if err := e.askToStartHelper(ctx, parent, prof, name, hr.Prompt, model, mode); err != nil {
		return session.Session{}, err
	}
	if parent.Worktree != "" {
		req.shareWorktree = &parent
	}
	child, err := e.CreateSession(ctx, req)
	if err != nil {
		return session.Session{}, err
	}
	// What the user allowed the parent for its session holds for its helper.
	for _, r := range e.ListRules(parent.ID) {
		if r.Scope == permission.ScopeSession {
			r.Source, r.Pending, r.Credential = "", false, false
			if err := e.AddSessionRule(child.ID, r); err != nil {
				afkWarn(err)
			}
		}
	}
	e.followHelper(child.ID, parent.ID, name, harness.HelperWorking)
	// The model wrote this text, so its @ words attach nothing.
	if _, err := e.enqueue(ctx, child.ID, queued{text: hr.Prompt, noMentions: true}); err != nil {
		e.followHelper(child.ID, parent.ID, name, harness.HelperFailed)
		return child, err
	}
	return child, nil
}

// helperRoom says why session parent may not start a helper on profile now: as many
// of its helpers work as sessions.helpersAtOnce lets, or a budget holds the profile.
// Helpers count against no queue's limit (the PRD's decision 16).
func (e *Engine) helperRoom(ctx context.Context, parent, profileID string) error {
	limit := e.Config().Sessions.HelpersAtOnceLimit()
	var working []string
	for _, h := range e.helpersOf(ctx, parent) {
		if h.State == harness.HelperWorking {
			working = append(working, fmt.Sprintf("%s (%s)", h.Name, h.SessionID))
		}
	}
	if len(working) >= limit {
		return fmt.Errorf("%d of your helpers are working, the most at once (sessions.helpersAtOnce): %s. Wait for one with wait_helpers, or stop one, before starting another", len(working), strings.Join(working, ", "))
	}
	budgets, unread := e.budgetStates(ctx, time.Now())
	if unread != nil && budgetCovers(e.Config().Budgets, profileID) {
		return errors.New("a budget covers this helper's profile and what was spent cannot be read now, so no helper starts on it; try again later")
	}
	if held := budgetHeld(budgets, profileID); held != "" {
		return fmt.Errorf("no helper starts on profile %s: %s", profileID, held)
	}
	return nil
}

// modeLooseness orders the modes from the one that lets least through.
var modeLooseness = map[permission.Mode]int{
	permission.ModePlan: 0, permission.ModeAsk: 1, permission.ModeAcceptEdits: 2, permission.ModeAuto: 3, permission.ModeBypass: 4,
}

// tighter is the mode of a and b that lets less through; b when it is a mode.
func tighter(a, b permission.Mode) permission.Mode {
	if b.Valid() && modeLooseness[b] < modeLooseness[a] {
		return b
	}
	return a
}

// helperProfile is profile id for a helper in project, if one may be: a profile there
// is, whose agent can start. An unknown one is refused with the list of those there are.
func (e *Engine) helperProfile(ctx context.Context, project session.Project, id string) (config.Profile, error) {
	prof, err := e.profileFor(project, id)
	if err != nil {
		var ids []string
		for _, p := range e.helperProfiles(ctx, project) {
			ids = append(ids, p.ID)
		}
		return config.Profile{}, fmt.Errorf("no profile %q for a helper; the profiles are %s", id, strings.Join(ids, ", "))
	}
	if prof.Harness != "" && prof.Harness != builtin.ID {
		if _, err := e.runnablePreset(prof.Harness); err != nil {
			return config.Profile{}, fmt.Errorf("a helper cannot be %s: %w", prof.Name, err)
		}
	} else if prof.Provider != "" {
		if _, err := e.provider(prof.Provider); err != nil {
			return config.Profile{}, fmt.Errorf("a helper cannot be %s: %w", prof.Name, err)
		}
	}
	return prof, nil
}

// helperProfiles are the profiles a helper in project may be: the app's, then a
// trusted project's own, leaving out the demo's and those whose agent cannot start.
func (e *Engine) helperProfiles(ctx context.Context, project session.Project) []config.Profile {
	all := append(e.ListProfiles(), e.projectConfig(project).Profiles...)
	var out []config.Profile
	for _, p := range all {
		if p.ID == TourProfileID {
			continue
		}
		if p.Harness != "" && p.Harness != builtin.ID {
			if _, err := e.runnablePreset(p.Harness); err != nil {
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

// profileModel is the model a new session of prof runs on, as far as it can be told
// before one is made: the profile's, else its provider's default; empty for an
// external agent that names none, which runs on its own.
func (e *Engine) profileModel(prof config.Profile) string {
	if m := strings.TrimSpace(prof.Model); m != "" || (prof.Harness != "" && prof.Harness != builtin.ID) {
		return m
	}
	providerID, def := prof.Provider, ""
	if providerID == "" {
		providerID, def = e.startingProvider()
	}
	if def != "" {
		return def
	}
	if p, err := e.provider(providerID); err == nil {
		return p.cfg.DefaultModel
	}
	return ""
}

// agentName names the agent a profile runs.
func (e *Engine) agentName(prof config.Profile) string {
	if prof.Harness == "" || prof.Harness == builtin.ID {
		return "the built-in agent"
	}
	if p, err := e.runnablePreset(prof.Harness); err == nil && p.Name != "" {
		return p.Name
	}
	return prof.Harness
}

// askToStartHelper puts a helper's start to the broker, on the parent's session and
// on the tool call that asked for it, if there is one, so every harness asks the same
// way (HRN-023, SEC-003). It returns why the helper may not start.
func (e *Engine) askToStartHelper(ctx context.Context, parent session.Session, prof config.Profile, name, prompt, model string, mode permission.Mode) error {
	profileID := cmp.Or(prof.ID, config.DefaultProfileID)
	profileName := cmp.Or(prof.Name, profileID)
	toolCall := harness.ToolCall(ctx)
	if toolCall == "" {
		toolCall = fmt.Sprintf("helper-%d", time.Now().UnixNano())
	}
	input, _ := json.Marshal(map[string]string{"description": name, "prompt": prompt, "profile": profileID, "model": model, "mode": string(mode)})
	if model == "" {
		model = "the model its agent chooses"
	}
	d := e.broker.Request(ctx, permission.Context{Mode: permission.Mode(parent.Mode), Root: cmp.Or(parent.Worktree, parent.ProjectRoot)}, permission.Request{
		SessionID: parent.ID, ToolCallID: toolCall, Tool: permission.HelperToolFor(profileID), Kind: permission.KindOther,
		Title:  "Start a helper: " + name,
		Detail: fmt.Sprintf("A helper on %s (%s), %s, in %s mode, told: %s", profileName, e.agentName(prof), model, mode, truncate(strings.TrimSpace(prompt), 2000)),
		Input:  input,
	})
	switch d.Outcome {
	case permission.Allowed:
		return nil
	case permission.Cancelled:
		return errors.New("the helper's start was cancelled before it was answered")
	}
	msg := "Starting the helper was denied"
	if d.Actor != permission.ActorUser {
		msg += " (" + string(d.Actor) + ")"
	}
	if d.Reason != "" {
		msg += ": " + d.Reason
	}
	return errors.New(msg + ". Do not start it again; go on without it or ask the user.")
}

// Start starts a helper in the background.
func (s sessionSubagents) Start(ctx context.Context, req harness.HelperRequest) (harness.Helper, error) {
	child, err := s.e.startHelper(ctx, s.sid, req)
	if err != nil {
		return harness.Helper{SessionID: child.ID}, err
	}
	return harness.Helper{SessionID: child.ID, Name: helperName(child), State: harness.HelperWorking, Model: child.Model, Mode: permission.Mode(child.Mode)}, nil
}

// Profiles are the profiles a helper of the session may be, its own first.
func (s sessionSubagents) Profiles(ctx context.Context) []harness.HelperProfile {
	e := s.e
	parent, err := e.store.GetSession(ctx, s.sid)
	if err != nil {
		return nil
	}
	project, err := e.store.GetProject(ctx, parent.ProjectID)
	if err != nil {
		return nil
	}
	own := cmp.Or(parent.ProfileID, config.DefaultProfileID)
	var out []harness.HelperProfile
	for _, p := range e.helperProfiles(ctx, project) {
		hp := harness.HelperProfile{ID: p.ID, Name: p.Name, Description: p.Description, Agent: e.agentName(p), Model: e.profileModel(p)}
		if p.ID == own {
			out = append([]harness.HelperProfile{hp}, out...)
		} else {
			out = append(out, hp)
		}
	}
	return out
}

// Send sends a helper a follow-up.
func (s sessionSubagents) Send(ctx context.Context, id, text string) (harness.Helper, error) {
	return s.e.sendHelper(ctx, s.sid, id, text)
}

// Stop stops a helper's turn.
func (s sessionSubagents) Stop(ctx context.Context, id string) (harness.Helper, error) {
	return s.e.stopHelper(ctx, s.sid, id)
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
				if _, err := e.helperOf(ctx, s.sid, id); err != nil {
					return nil, err
				}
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
