package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
	// reporting counts, by session, the reports being made ready for it, from the
	// first state marked told until its turn is queued (helpersPending).
	reporting map[string]int
}

type helperTrack struct {
	parent, name, state string
	// told says the parent was given this state: a wait returned it, or a report did. knew
	// says so of the state before a turn the helper began by itself, which still holds when
	// nothing happened in that (HRN-026).
	told, knew bool
	// sent counts the follow-ups sent whose turns have not begun: a turn that ends
	// with one still to come leaves the helper working.
	sent int
	// own is set for a subagent the session's agent started by itself (HRN-025), which
	// only the list of helpers has in common with one.
	own *ownSubagent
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
	t.state, t.told = state, false
	w.record(sid)
	if w.wake != nil {
		close(w.wake)
		w.wake = nil
	}
	return true
}

// record has the state a followed helper is in recorded in its parent's transcript.
// Called with w.mu held.
func (w *helperWatch) record(sid string) {
	t := w.of[sid]
	w.out = append(w.out, helperOut{parent: t.parent, data: event.HelperData{SessionID: sid, Name: t.name, State: t.state, Told: t.told, Own: t.own != nil}})
}

// markTold records that the parent was given a settled helper's state, once. It
// reports false for a helper not followed, working, or told already. Called with
// w.mu held.
func (w *helperWatch) markTold(sid string) bool {
	t := w.of[sid]
	if t == nil || t.told || t.state == harness.HelperWorking {
		return false
	}
	t.told = true
	w.record(sid)
	return true
}

// hasHelpers reports whether a followed helper works for session sid.
func (w *helperWatch) hasHelpers(sid string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.of {
		if t.parent == sid && t.own == nil {
			return true
		}
	}
	return false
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
	w := &e.helpers
	// A parent's turn over: it says which helpers still work, and hears of those that
	// settled meanwhile.
	if turnOver(ev) && w.hasHelpers(ev.SID) {
		parent := ev.SID
		e.goSafely("reporting helpers", func() { e.afterParentTurn(parent) })
	}
	var state string
	silent := false
	switch ev.Type {
	case event.TurnStarted:
		state = harness.HelperWorking
	case event.TurnEnded:
		var d event.TurnEndedData
		json.Unmarshal(ev.Data, &d)
		state, silent = endedAs(d.StopReason), d.Silent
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
	w.mu.Lock()
	t, known := w.of[ev.SID]
	none, own := w.not[ev.SID], known && t.own != nil
	settled := false
	if known {
		switch {
		case ownTurn(ev):
			t.knew = t.told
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
			settled = w.set(ev.SID, state) && state != harness.HelperWorking
		}
		if silent && t.knew && w.markTold(ev.SID) {
			settled = false
		}
	}
	w.mu.Unlock()
	switch {
	case known:
		e.sendHelperEvents()
		if settled && !own {
			parent := t.parent
			e.goSafely("reporting helpers", func() { e.reportHelpers(context.Background(), parent) })
		}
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

// turnOver reports an event after which nothing of a session's turn follows: its end, or
// that of the check after it, which can take longer than the turn did (HRN-024).
func turnOver(ev event.Event) bool {
	switch ev.Type {
	case event.TurnEnded:
		var d event.TurnEndedData
		return json.Unmarshal(ev.Data, &d) == nil && !d.Checking
	case event.TurnCheck:
		var d event.TurnCheckData
		return json.Unmarshal(ev.Data, &d) == nil && d.Over()
	}
	return false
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
// too, and none, nor is a subagent the agent started by itself (HRN-025).
func isHelper(ses session.Session) bool {
	return ses.ParentID != "" && !ses.Subagent && !slices.Contains(ses.Tags, ReviewTag)
}

// helperName is a helper's name: its title without what marks it a helper.
func helperName(ses session.Session) string {
	return strings.TrimPrefix(strings.TrimPrefix(ses.Title, HelperTitle), SubagentTitle)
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
	// One that has settled starts to work again, for which there must be room as for a
	// new one; to one at work the message queues.
	if e.helperNow(ctx, parent, id).State != harness.HelperWorking && !e.turnRunning(id) {
		if err := e.helperRoom(ctx, parent, ses.ProfileID); err != nil {
			return harness.Helper{}, err
		}
	}
	if err := e.tightenHelper(ctx, parent, ses); err != nil {
		return harness.Helper{}, err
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

// tightenHelper puts a helper about to get a follow-up in its parent's mode when that is
// the tighter one: the parent may have been switched since the helper started, to plan
// mode above all. The mode the user chose for the session's helpers stands, except under
// a parent that plans, as at a start (the PRD's decision 7).
func (e *Engine) tightenHelper(ctx context.Context, parentID string, helper session.Session) error {
	parent, err := e.store.GetSession(ctx, parentID)
	if err != nil {
		return err
	}
	limit := permission.Mode(parent.Mode)
	if next, chosen := e.nextSubagent(parent); chosen && limit != permission.ModePlan {
		limit = next.Mode
	}
	mode := tighter(permission.Mode(helper.Mode), limit)
	if mode == permission.ModePlan {
		if err := e.plansReadOnly(helper.HarnessID); err != nil {
			return err
		}
	}
	if string(mode) == helper.Mode {
		return nil
	}
	return e.SetMode(ctx, helper.ID, string(mode))
}

// plansReadOnly says why an agent cannot be a helper in plan mode. An external agent's
// own tools do not pass through the app, so only its own plan mode keeps it read-only, as
// for a review (HRN-023, audit #51).
func (e *Engine) plansReadOnly(harnessID string) error {
	if harnessID == "" || harnessID == builtin.ID {
		return nil
	}
	preset, err := e.runnablePreset(harnessID)
	if err != nil {
		return err
	}
	if preset.Modes[string(permission.ModePlan)] == "" {
		return fmt.Errorf("%s has no read-only mode the app can set, so it cannot be a helper in plan mode; add a plan entry to its preset's modes", preset.Name)
	}
	return nil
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
	if parent.Outside {
		// With the user's full access, as the one that started it has (ENV-012).
		req.outside = []string{cmp.Or(prof.Harness, builtin.ID)}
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
	if mode == permission.ModePlan {
		if err := e.plansReadOnly(prof.Harness); err != nil {
			return session.Session{}, err
		}
	}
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
		// The agent hears of it from the start itself.
		e.helpers.mu.Lock()
		e.helpers.markTold(child.ID)
		e.helpers.mu.Unlock()
		e.sendHelperEvents()
		return child, err
	}
	return child, nil
}

// helperRoom says why session parent may not have another helper work on profile now, a
// new one or one that settled and is sent a follow-up: as many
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
			} else if t := e.helpers.of[h.SessionID]; t == nil || !t.told {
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
					e.helpers.markTold(h.SessionID)
				}
				list[i].Text = answers[h.SessionID]
			}
		}
		e.helpers.mu.Unlock()
		e.sendHelperEvents()
		return list, nil
	}
}

// HelpersVia marks the message the app sends a session to report its helpers.
const HelpersVia = "helpers"

// reportHelpers sends an idle session one message with its helpers that settled and
// it was not told of (HRN-023). A session whose turn runs is told by its next wait, or
// after the turn (afterParentTurn). Each state is marked told before it is sent, so it
// is sent once at most, also when two calls meet.
func (e *Engine) reportHelpers(ctx context.Context, parent string) {
	if e.isClosing() || e.turnRunning(parent) {
		return
	}
	ses, err := e.store.GetSession(ctx, parent)
	if err != nil || ses.Status == session.StatusArchived {
		return
	}
	all := e.helpersOf(ctx, parent)
	var news []harness.Helper
	var working []string
	w := &e.helpers
	w.mu.Lock()
	// Until its turn is queued the parent counts as having helpers not done with.
	if w.reporting == nil {
		w.reporting = map[string]int{}
	}
	w.reporting[parent]++
	defer func() {
		w.mu.Lock()
		if w.reporting[parent]--; w.reporting[parent] <= 0 {
			delete(w.reporting, parent)
		}
		w.mu.Unlock()
	}()
	for _, h := range all {
		if !h.Settled() {
			working = append(working, h.Name)
			continue
		}
		if t := w.of[h.SessionID]; t != nil && t.state == h.State && w.markTold(h.SessionID) {
			news = append(news, h)
		}
	}
	w.mu.Unlock()
	e.sendHelperEvents()
	if len(news) == 0 {
		return
	}
	var sb strings.Builder
	sb.WriteString("FreeLoop reports on helpers you started; this message is not from the user.\n")
	for _, h := range news {
		answer := ""
		if events, err := e.store.Events(ctx, h.SessionID, 0); err == nil {
			answer = truncate(lastReply(events), helperAnswerMax)
		}
		switch h.State {
		case harness.HelperWaiting:
			answer = "It waits for the user to answer it, and goes on when they have." + after(answer)
		case harness.HelperStopped:
			answer = "It was stopped before it finished." + after(answer)
		case harness.HelperFailed:
			answer = "It failed." + after(answer)
		case harness.HelperDone:
			if answer == "" {
				answer = "It gave no answer."
			}
		}
		fmt.Fprintf(&sb, "<helper id=%q name=%q state=%q>\n%s\n</helper>\n", h.SessionID, h.Name, h.State, answer)
	}
	if len(working) > 0 {
		fmt.Fprintf(&sb, "Still working: %s. They are reported the same way when they finish, unless you wait for them with wait_helpers.\n", strings.Join(working, ", "))
	}
	sb.WriteString("Go on with your task with what they found.")
	if _, err := e.enqueue(ctx, parent, queued{text: sb.String(), noMentions: true, via: HelpersVia}); err != nil {
		log.Printf("engine: report helpers to %s: %v", parent, err)
	}
}

// after is text that follows a sentence, when there is some.
func after(text string) string {
	if text = strings.TrimSpace(text); text == "" {
		return ""
	}
	return " So far: " + text
}

// afterParentTurn follows a session's turn that ended while it has helpers: once the
// turn is over, it says which helpers still work, and reports those that settled.
func (e *Engine) afterParentTurn(parent string) {
	ctx := context.Background()
	// The turn's end is saved before its runtime takes the next prompt or stops.
	deadline := time.Now().Add(10 * time.Second)
	for e.turnRunning(parent) {
		if time.Now().After(deadline) {
			// Another turn runs: its own end comes here again.
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if e.isClosing() {
		return
	}
	var working []string
	for _, h := range e.helpersOf(ctx, parent) {
		if h.State == harness.HelperWorking {
			working = append(working, h.Name)
		}
	}
	if len(working) > 0 {
		says := fmt.Sprintf("Helpers still working: %s. Each one's answer comes to this session as a message of its own when it is done, unless a wait takes it first.", strings.Join(working, ", "))
		if !e.checkOf(ctx, parent).Empty() {
			says += " The project's check runs once they are done."
		}
		e.emit(parent, event.Notice, event.NoticeData{Message: says})
	}
	e.reportHelpers(ctx, parent)
}

// restoreHelpers follows again, once the app has started, the helpers the sessions'
// transcripts recorded: a state that changed while the app was closed (a turn the
// app stopped under, say) is recorded, and what a parent was not told is reported.
func (e *Engine) restoreHelpers(ctx context.Context) {
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		return
	}
	children := map[string][]session.Session{}
	for _, s := range list {
		if isHelper(s) && s.Status != session.StatusArchived {
			children[s.ParentID] = append(children[s.ParentID], s)
		}
	}
	w := &e.helpers
	for parent, kids := range children {
		// What the parent's transcript last recorded of each helper.
		recorded := map[string]event.HelperData{}
		events, err := e.store.Events(ctx, parent, 0)
		if err != nil {
			continue
		}
		for _, ev := range events {
			if ev.Type == event.Helper {
				var d event.HelperData
				if json.Unmarshal(ev.Data, &d) == nil {
					recorded[d.SessionID] = d
				}
			}
		}
		for _, k := range kids {
			r, ok := recorded[k.ID]
			if !ok {
				// A subagent from before helpers were recorded: nothing to tell.
				continue
			}
			actual := e.helperStateStored(ctx, k)
			w.mu.Lock()
			if w.of == nil {
				w.of = map[string]*helperTrack{}
			}
			if w.of[k.ID] == nil {
				w.of[k.ID] = &helperTrack{parent: parent, name: r.Name, state: r.State, told: r.Told}
				w.set(k.ID, actual)
			}
			w.mu.Unlock()
		}
		e.sendHelperEvents()
		e.reportHelpers(ctx, parent)
	}
}

// helperCall is session sid's helper service for a call its agent makes through the
// app's own MCP server and the headless socket (HRN-023), with a context that also
// ends when the session's running turn does, so stopping the turn ends a start that
// waits for the user, or a wait. A helper has no helpers of its own, and a profile
// can turn them off.
func (e *Engine) helperCall(ctx context.Context, sid string) (sessionSubagents, context.Context, context.CancelFunc, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return sessionSubagents{}, nil, nil, fmt.Errorf("no session %s", sid)
	}
	switch {
	case ses.ParentID != "":
		return sessionSubagents{}, nil, nil, errors.New("a helper cannot have helpers of its own")
	case ses.Status == session.StatusArchived:
		return sessionSubagents{}, nil, nil, errors.New("the session was archived")
	}
	if project, err := e.store.GetProject(ctx, ses.ProjectID); err == nil {
		if prof, err := e.profileFor(project, cmp.Or(ses.ProfileID, config.DefaultProfileID)); err == nil && !prof.HelpersOn() {
			return sessionSubagents{}, nil, nil, errors.New("this session's profile turns helpers off")
		}
	}
	callCtx, cancel := context.WithCancel(ctx)
	r := e.live(sid)
	if r != nil {
		r.mu.Lock()
		turn, busy := r.turn, r.busy
		r.mu.Unlock()
		if busy && turn != nil {
			stop := context.AfterFunc(turn, cancel)
			return sessionSubagents{e: e, sid: sid}, callCtx, func() { stop(); cancel() }, nil
		}
	}
	return sessionSubagents{e: e, sid: sid}, callCtx, cancel, nil
}

// StartHelper starts a helper of session sid in the background, as its agent's
// start_helper does (HRN-023).
func (e *Engine) StartHelper(ctx context.Context, sid string, req harness.HelperRequest) (harness.Helper, error) {
	s, ctx, cancel, err := e.helperCall(ctx, sid)
	if err != nil {
		return harness.Helper{}, err
	}
	defer cancel()
	return s.Start(ctx, req)
}

// SendHelper sends a helper of session sid a follow-up.
func (e *Engine) SendHelper(ctx context.Context, sid, helper, text string) (harness.Helper, error) {
	s, ctx, cancel, err := e.helperCall(ctx, sid)
	if err != nil {
		return harness.Helper{}, err
	}
	defer cancel()
	return s.Send(ctx, helper, text)
}

// WaitHelpers waits for helpers of session sid, as wait_helpers does.
func (e *Engine) WaitHelpers(ctx context.Context, sid string, helpers []string, any bool, timeout time.Duration) ([]harness.Helper, error) {
	s, ctx, cancel, err := e.helperCall(ctx, sid)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return s.Wait(ctx, helpers, any, min(timeout, harness.HelperWaitMax))
}

// StopHelper stops a helper of session sid.
func (e *Engine) StopHelper(ctx context.Context, sid, helper string) (harness.Helper, error) {
	s, ctx, cancel, err := e.helperCall(ctx, sid)
	if err != nil {
		return harness.Helper{}, err
	}
	defer cancel()
	return s.Stop(ctx, helper)
}

// HelperProfiles are the profiles a helper of session sid may be, its own first.
func (e *Engine) HelperProfiles(ctx context.Context, sid string) ([]harness.HelperProfile, error) {
	s, ctx, cancel, err := e.helperCall(ctx, sid)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return s.Profiles(ctx), nil
}

// helpersWorking reports a helper of session sid, or a subagent of its agent's own (HRN-025),
// that works, and may be changing files. One that waits for the user does not.
func (e *Engine) helpersWorking(ctx context.Context, sid string) bool {
	return e.helpers.ownWorks(sid) ||
		e.helpers.hasHelpers(sid) && slices.ContainsFunc(e.helpersOf(ctx, sid), func(h harness.Helper) bool { return h.State == harness.HelperWorking })
}

// helpersPending reports a helper of session sid that is not done with: one that works
// or waits for the user, or one whose state the session was not told yet, which a
// report turn is about to bring it (HRN-023), or a subagent its agent has at work after
// the turn (HRN-025). A queued task or an AFK issue is not done while it has one.
func (e *Engine) helpersPending(ctx context.Context, sid string) bool {
	if e.subagentsWork(sid) {
		return true
	}
	if !e.helpers.hasHelpers(sid) {
		return false
	}
	for _, h := range e.helpersOf(ctx, sid) {
		if h.State == harness.HelperWorking || h.State == harness.HelperWaiting {
			return true
		}
		e.helpers.mu.Lock()
		t := e.helpers.of[h.SessionID]
		untold := t != nil && !t.told
		e.helpers.mu.Unlock()
		if untold {
			return true
		}
	}
	// Read last: a report counts itself before it marks a helper told, and stops
	// counting once the session's turn is queued, so a helper seen told above is
	// either still being reported or its turn is already running.
	e.helpers.mu.Lock()
	defer e.helpers.mu.Unlock()
	return e.helpers.reporting[sid] > 0
}

// helpersBy are the helpers of every session, by the session they work for.
func (e *Engine) helpersBy(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		return out
	}
	for _, s := range list {
		if isHelper(s) {
			out[s.ParentID] = append(out[s.ParentID], s.ID)
		}
	}
	return out
}

// stopHelpersOf stops the working helpers of the sessions given, as stopping an AFK
// run does with its sessions' (HRN-023).
func (e *Engine) stopHelpersOf(ctx context.Context, sids ...string) {
	by := e.helpersBy(ctx)
	for _, sid := range sids {
		for _, h := range by[sid] {
			e.helpers.mu.Lock()
			if t := e.helpers.of[h]; t != nil {
				t.sent = 0
			}
			e.helpers.mu.Unlock()
			e.stopTurn(h, "Stopped with the AFK run of the session that started this helper.")
			e.broker.CancelSession(h, "the AFK run was stopped")
		}
	}
}

// HelpersCost is what a session's helpers cost, priced as a run's parts are: the sum,
// whether some of it has no price, and how many helpers it counts (HRN-023).
type HelpersCost struct {
	Cost     float64 `json:"cost"`
	Unpriced bool    `json:"unpriced"`
	Helpers  int     `json:"helpers"`
}

// HelpersCost prices the helpers of session sid, for its cost line, which counts the
// session's own calls from its transcript.
func (e *Engine) HelpersCost(ctx context.Context, sid string) (HelpersCost, error) {
	ids := e.helpersBy(ctx)[sid]
	if len(ids) == 0 {
		return HelpersCost{}, nil
	}
	part := e.sessionCost(ctx, config.EffectivePrices(e.Config()), ids...)
	return HelpersCost{Cost: part.Cost, Unpriced: part.Unpriced, Helpers: len(ids)}, nil
}
