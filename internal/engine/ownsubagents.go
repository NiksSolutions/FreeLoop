package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// Subagents an agent starts by itself (HRN-025). Claude Code and Codex start subagents
// without the app, when their model sees fit or the user asks for one. Where the agent
// reports them (internal/harness/acp/subagents.go), each is a session here, a child of the
// one whose agent started it, that shows what it is told, does and asks. No agent runs in
// it: its events come from the harness of the session it works for. So it takes no message,
// mode or model, and it is archived and deleted with that session.
//
// To the rest of the engine it is that session at work. What a subagent asks is asked as
// the session's, what it changes counts as changed by the session, for the project's check
// and a rewind, and while one works the session is not idle.
//
// helperWatch follows them as it does helpers (HRN-023), as the agent's own: the session's
// list of helpers shows them, and the app neither reports them to it nor waits for them,
// since the agent does.

// SubagentTitle starts the title of a subagent's session.
const SubagentTitle = "Subagent: "

var (
	// errSubagent refuses what a subagent's session has no agent of its own for.
	errSubagent = errors.New("this session only shows what a subagent does, and the agent that started it steers it; use the session it works for instead")
	// errSubagentGoes refuses to archive or delete one alone.
	errSubagentGoes = errors.New("a subagent's session is part of the session it works for, and is archived and deleted with it")
)

// ownSubagents is a session's harness.OwnSubagents; r is its runtime.
type ownSubagents struct {
	e *Engine
	r *runtime
}

// ownSubagent is the session that shows a subagent of r's agent, which knows it as external.
// It is a harness.OwnSubagent.
type ownSubagent struct {
	e             *Engine
	r             *runtime
	sid, external string
}

// Open returns the session of the subagent the agent knows as id, made at first, under the
// name it has now.
func (s ownSubagents) Open(id, name string) (harness.OwnSubagent, error) {
	e, ctx := s.e, context.Background()
	// A title goes to the database without passing through an event.
	name = e.redactText(name)
	ses, err := e.store.Subagent(ctx, s.r.sid, id)
	if errors.Is(err, store.ErrNotFound) {
		ses, err = e.createSubagent(ctx, s.r.sid, id, name)
	}
	if err != nil {
		return nil, err
	}
	if ses.Title != SubagentTitle+name && !e.renamed(ctx, ses.ID) {
		e.emit(ses.ID, event.SessionInfoUpdate, map[string]string{"title": SubagentTitle + name})
	}
	o := &ownSubagent{e: e, r: s.r, sid: ses.ID, external: id}
	e.helpers.followOwn(o, name)
	e.sendHelperEvents()
	return o, nil
}

// createSubagent makes the session of a subagent of session sid's agent. It has no model:
// which one the subagent runs on is in its transcript, if the agent says.
func (e *Engine) createSubagent(ctx context.Context, sid, external, name string) (session.Session, error) {
	parent, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return session.Session{}, err
	}
	return e.store.CreateSession(ctx, session.Session{
		ParentID: parent.ID, Subagent: true, ExternalID: external, Title: SubagentTitle + name,
		HarnessID: parent.HarnessID, ProfileID: parent.ProfileID, Mode: parent.Mode,
		ProjectID: parent.ProjectID, ProjectRoot: parent.ProjectRoot, EnvironmentID: parent.EnvironmentID,
		BaseCommit: parent.BaseCommit, Branch: parent.Branch, Worktree: parent.Worktree, WorktreeBranch: parent.WorktreeBranch, Outside: parent.Outside,
	})
}

// renamed reports whether the user gave session sid the title it has.
func (e *Engine) renamed(ctx context.Context, sid string) bool {
	var d struct{ Chosen bool }
	e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		return ev.Type == event.SessionInfoUpdate && json.Unmarshal(ev.Data, &d) == nil
	})
	return d.Chosen
}

func (o *ownSubagent) SessionID() string { return o.sid }

// Emit records what the subagent does, and does what follows from it for the session it
// works for: its hooks, its git state, and the time it is idle since.
func (o *ownSubagent) Emit(typ event.Type, data any) {
	o.e.emit(o.sid, typ, data)
	if o.e.toolHooks(o.r, o.sid, typ, data) || typ == event.TurnEnded {
		o.e.refreshGitLater(o.r)
	}
	if typ == event.TurnEnded {
		o.r.mu.Lock()
		o.r.idleSince = time.Now()
		o.r.mu.Unlock()
	}
}

// stop has the agent stop the subagent if it is at work, and says why in its transcript.
// Its run ends once the agent says so.
func (o *ownSubagent) stop(why string) error {
	if !o.e.helpers.atWork(o.sid) {
		return nil
	}
	o.e.mu.Lock()
	hs := o.r.hs
	o.e.mu.Unlock()
	if s, ok := hs.(harness.SubagentStopper); ok {
		if err := s.StopSubagent(o.external); err != nil {
			return err
		}
	}
	o.e.emit(o.sid, event.Notice, event.NoticeData{Message: why})
	return nil
}

// followOwn follows a subagent of an agent's own, which is called name from here on.
func (w *helperWatch) followOwn(o *ownSubagent, name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.of[o.sid]
	if t == nil {
		if w.of == nil {
			w.of = map[string]*helperTrack{}
		}
		t = &helperTrack{parent: o.r.sid, name: name}
		w.of[o.sid] = t
	}
	t.own = o
	if t.name != name {
		if t.name = name; t.state != "" {
			w.record(o.sid)
		}
	}
}

// own is the subagent session sid shows, as its agent last ran it; nil for another session,
// and for a subagent that did nothing since the app started.
func (w *helperWatch) own(sid string) *ownSubagent {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t := w.of[sid]; t != nil {
		return t.own
	}
	return nil
}

// atWork reports a followed session that works or waits for the user.
func (w *helperWatch) atWork(sid string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.of[sid].atWork()
}

func (t *helperTrack) atWork() bool {
	return t != nil && (t.state == harness.HelperWorking || t.state == harness.HelperWaiting)
}

// ownAtWork are the subagents of session sid's agent that are at work.
func (w *helperWatch) ownAtWork(sid string) (out []*ownSubagent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.of {
		if t.own != nil && t.parent == sid && t.atWork() {
			out = append(out, t.own)
		}
	}
	return out
}

// ownWorks reports a subagent of session sid's agent that works, and does not wait for the
// user.
func (w *helperWatch) ownWorks(sid string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.of {
		if t.own != nil && t.parent == sid && t.state == harness.HelperWorking {
			return true
		}
	}
	return false
}

// subagentsWork reports a subagent of session sid's agent at work.
func (e *Engine) subagentsWork(sid string) bool { return len(e.helpers.ownAtWork(sid)) > 0 }

// atWork reports a session whose turn runs, or whose agent has a subagent at work after it.
func (e *Engine) atWork(sid string) bool { return e.turnRunning(sid) || e.subagentsWork(sid) }

// worksFor is the session whose agent writes session sid's events: itself, but for a
// subagent's.
func (e *Engine) worksFor(sid string) string {
	if o := e.helpers.own(sid); o != nil {
		return o.r.sid
	}
	return sid
}

// stopSubagents stops the subagents session sid's agent has at work, and says how many. The
// turn does it itself when one runs.
func (e *Engine) stopSubagents(sid, why string) (n int) {
	for _, o := range e.helpers.ownAtWork(sid) {
		if err := o.stop(why); err != nil {
			log.Printf("engine: stop subagent %s: %v", o.sid, err)
			continue
		}
		n++
	}
	return n
}

// changedFilesAny reports whether session sid, or a subagent of its agent's, ran a tool
// after since that may have changed files.
func (e *Engine) changedFilesAny(ctx context.Context, sid string, since time.Time) bool {
	return e.changedFilesSince(ctx, sid, since) || slices.ContainsFunc(e.subagentsOf(ctx, sid), func(c session.Session) bool {
		// The row's time has no parts of a millisecond.
		return c.Subagent && !c.UpdatedAt.Before(since.Truncate(time.Millisecond)) && e.changedFilesSince(ctx, c.ID, since)
	})
}

// closeSubagent ends what other transcripts say of a subagent the app was stopped in the
// middle of (recover): that it works, in the session it works for, and the card of its run,
// where it was started, which may be in an earlier turn than that transcript's last.
func (e *Engine) closeSubagent(ses session.Session, card *event.CallRef) {
	e.emit(ses.ParentID, event.Helper, event.HelperData{SessionID: ses.ID, Name: helperName(ses), State: harness.HelperStopped, Own: true})
	if card != nil {
		e.emit(card.SessionID, event.ToolCallUpdate, cutOff(card.ToolCallID, map[string]any{"type": "content", "content": map[string]any{
			"type": "resource_link", "uri": "freeloop://session/" + ses.ID,
		}}))
	}
}
