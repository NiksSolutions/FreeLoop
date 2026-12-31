package engine

import (
	"log"
	"maps"
	"slices"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// stopIdle stops the runtime of every session that has sat idle for the time in
// settings (OQ-053): no turn, no waiting approval, no queued message, no open
// terminal and nothing its agent goes on with for that long. The agent's process or
// container goes with it, and the next message starts them again with the session's
// history, as after a restart of the app. The config watch calls it on every poll.
func (e *Engine) stopIdle(now time.Time) {
	after, on := e.Config().Sessions.IdleStopAfter()
	if !on {
		return
	}
	cutoff := now.Add(-after)
	e.mu.Lock()
	running := slices.Collect(maps.Values(e.runtimes))
	e.mu.Unlock()
	for _, r := range running {
		// Asked at every poll, so that the time counts from the end of it: an agent takes
		// up what a command of its left a moment after that is over.
		if works, waits := r.afterTurn(); works || waits {
			r.activeAt(now)
			continue
		}
		r.mu.Lock()
		due, since := !r.busy && len(r.queue) == 0 && r.idleSince.Before(cutoff), r.idleSince
		r.mu.Unlock()
		if !due || e.holdsWork(r.sid) {
			continue
		}
		if r.lingers() {
			r.activeAt(now)
			continue
		}
		if e.stopIdleRuntime(r.sid, cutoff) {
			log.Printf("engine: session %s was idle since %s, so its agent was stopped", r.sid, since.Format(time.TimeOnly))
		}
	}
}

// activeAt has the time a session is idle for count from t.
func (r *runtime) activeAt(t time.Time) {
	r.mu.Lock()
	r.idleSince = t
	r.mu.Unlock()
}

// noteWork has what the agent does between turns, as it reports it, count as work.
func (r *runtime) noteWork(typ event.Type) {
	switch typ {
	case event.AgentMessageChunk, event.AgentThoughtChunk, event.ToolCall, event.ToolCallUpdate, event.Plan:
		r.activeAt(time.Now())
	}
}

// afterTurn is what the session's agent goes on with once its turn is over: it works, or
// waits for something (harness.AfterTurn).
func (r *runtime) afterTurn() (works, waits bool) {
	if a, ok := r.hs.(harness.AfterTurn); ok {
		return a.AfterTurn()
	}
	return false, false
}

// lingers reports something the session's commands left running on this computer, such as a
// dev server. What they left in a container or over SSH is not known.
func (r *runtime) lingers() bool {
	for _, env := range []environment.Environment{r.env, r.host} {
		if l, ok := env.(interface{ Lingers() bool }); ok && l.Lingers() {
			return true
		}
	}
	return false
}

// holdsWork says whether something other than a turn keeps a session's runtime:
// an approval waiting for the user, a terminal still open, or a subagent its agent has at
// work after the turn (HRN-025).
func (e *Engine) holdsWork(sid string) bool {
	if e.subagentsWork(sid) {
		return true
	}
	for _, r := range e.broker.Pending() {
		if r.SessionID == sid {
			return true
		}
	}
	e.terms.mu.Lock()
	defer e.terms.mu.Unlock()
	for _, t := range e.terms.open {
		if t.info.SessionID != sid {
			continue
		}
		t.mu.Lock()
		exited := t.exited
		t.mu.Unlock()
		if !exited {
			return true
		}
	}
	return false
}

// transcriptIdle is how long the transcript of a session without a runtime stays open
// after its last read: reading it again soon costs no new scan of the file.
const transcriptIdle = time.Minute

// releaseTranscripts closes the transcripts of sessions without a runtime that were
// not read or written for transcriptIdle (OQ-053): viewing, exporting or counting a
// session must not hold its file open until quit. The config watch calls it on every
// poll.
func (e *Engine) releaseTranscripts(now time.Time) {
	e.store.ReleaseUnused(now.Add(-transcriptIdle), func(sid string) bool { return e.live(sid) != nil })
}

// forgetRuntimeState lets go of what the engine kept for a session whose runtime
// stopped for being idle, or which was deleted: its open transcript file, its stuck
// watch and the record of what its model calls last said. Each is made again on use.
func (e *Engine) forgetRuntimeState(sid string) {
	e.store.Release(sid)
	e.stuck.mu.Lock()
	delete(e.stuck.sessions, sid)
	e.stuck.mu.Unlock()
	e.contextMu.Lock()
	for k := range e.contextSeen {
		if len(k) > len(sid) && k[:len(sid)+1] == sid+"\x00" {
			delete(e.contextSeen, k)
		}
	}
	e.contextMu.Unlock()
}

// stopFinished stops the runtime of a session whose work an AFK run took as
// ended: it waits briefly for the turn to let go, since a session shows idle a
// moment before its runtime does.
func (e *Engine) stopFinished(sid string) {
	r := e.live(sid)
	if r == nil {
		return
	}
	r.mu.Lock()
	done := r.done
	busy := r.busy
	r.mu.Unlock()
	if busy && done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	if !e.holdsWork(sid) {
		e.stopIfIdle(sid)
	}
}
