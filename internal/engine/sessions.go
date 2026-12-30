package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// defaultTitle is what CreateSession names a session without a title; the
// first prompt replaces it (SES-004).
const defaultTitle = "New session"

// titleFrom derives a session title from its first message: the first line,
// whitespace collapsed, cut at a word boundary near 60 characters.
func titleFrom(text string) string {
	line := ""
	for l := range strings.SplitSeq(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = strings.Join(strings.Fields(l), " ")
			break
		}
	}
	const max = 60
	if utf8.RuneCountInString(line) <= max {
		return line
	}
	r := []rune(line)[:max]
	cut := string(r)
	if i := strings.LastIndex(cut, " "); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

// RenameSession sets a session's title, which the user chose: the agent's own
// name for the session no longer replaces it.
func (e *Engine) RenameSession(ctx context.Context, sid, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("a title cannot be empty")
	}
	if _, err := e.store.GetSession(ctx, sid); err != nil {
		return err
	}
	e.emit(sid, event.SessionInfoUpdate, map[string]any{"title": title, "chosen": true})
	return nil
}

// keepsTitle reports whether r's session keeps its title when its agent names it. A name
// the user gave it since its agent's start began is in its transcript alone, and is looked
// for there each time: a start takes seconds, or minutes while the agent is downloaded.
func (e *Engine) keepsTitle(r *runtime) bool {
	if !r.keepTitle.Load() && e.renamed(context.Background(), r.sid) {
		r.keepTitle.Store(true)
	}
	return r.keepTitle.Load()
}

// titleChosen reports whether a session's title is one the user chose: given when
// the session was made, or set by renaming it, and not changed since (SES-004).
// An external agent's name for the session replaces only a title Freeloop gave it,
// "New session" or its first message's first line, or the agent's own earlier one.
// A session made with a title has no event that set it.
func titleChosen(ses session.Session, events []event.Event) bool {
	chosen, seen := false, false
	for _, ev := range events {
		if ev.Type != event.SessionInfoUpdate {
			continue
		}
		var d struct {
			Title  string `json:"title"`
			Chosen bool   `json:"chosen"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.Title != "" {
			chosen, seen = d.Chosen, true
		}
	}
	if !seen {
		return ses.Title != defaultTitle
	}
	return chosen
}

// stopRuntime cancels a session's turn and queue, waits for it and its git
// refreshes, and forgets the live session. A start in progress is waited for first, and ended
// when it may be a long one (startCtx), so it cannot install a runtime after the stop.
func (e *Engine) stopRuntime(sid string) {
	e.endStarts(sid, errEnded)
	e.stopRuntimeOf(sid, nil)
}

// retire stops r, which its session may have replaced already: a runtime started
// since is left alone. It returns once r has stopped, whoever stops it.
func (e *Engine) retire(r *runtime) { e.stopRuntimeOf(r.sid, r) }

// stopRuntimeOf stops the session's runtime, or only r when r is given. Queued
// prompts it drops are said in the session.
func (e *Engine) stopRuntimeOf(sid string, only *runtime) {
	if lock, ok := e.startLocks.Load(sid); ok {
		lock.(*sync.Mutex).Lock()
		defer lock.(*sync.Mutex).Unlock()
	}
	e.mu.Lock()
	r := e.runtimes[sid]
	if r != nil && (only == nil || r == only) {
		delete(e.runtimes, sid)
	}
	if only != nil {
		r = only
	}
	e.mu.Unlock()
	if r == nil {
		return
	}
	if n := r.stop(); n > 0 {
		e.emit(sid, event.Notice, event.NoticeData{Message: "The session stopped, so" + unsent(n)})
	}
	r.jobs.Wait()
}

// stopIfIdle stops a session's runtime unless a turn holds it, checking
// and removing under the runtime's lock so a prompt cannot start between.
func (e *Engine) stopIfIdle(sid string) bool { return e.stopIdleRuntime(sid, time.Time{}) }

// stopIdleRuntime is stopIfIdle for a runtime idle since before cutoff, when there
// is one: a prompt that started or queued meanwhile finds it not idle.
func (e *Engine) stopIdleRuntime(sid string, cutoff time.Time) bool {
	e.mu.Lock()
	r, ok := e.runtimes[sid]
	if !ok {
		e.mu.Unlock()
		return false
	}
	r.mu.Lock()
	if r.busy || len(r.queue) > 0 || (!cutoff.IsZero() && !r.idleSince.Before(cutoff)) {
		r.mu.Unlock()
		e.mu.Unlock()
		return false
	}
	// A prompt that fetched it before this starts a new one.
	r.stopped, r.replace = true, true
	delete(e.runtimes, sid)
	r.mu.Unlock()
	e.mu.Unlock()
	r.stop()
	r.jobs.Wait()
	e.forgetRuntimeState(sid)
	return true
}

// removeSessionData removes what a session keeps outside its transcript.
func (e *Engine) removeSessionData(ses session.Session) {
	if err := config.RemoveSessionPlugin(e.dataDir, ses.ID); err != nil {
		log.Printf("engine: remove the skills of session %s: %v", ses.ID, err)
	}
	for _, sandboxed := range []bool{false, true} {
		if err := environment.RemoveCache(e.optimizerDir(ses, sandboxed)); err != nil {
			log.Printf("engine: remove the optimizer data of session %s: %v", ses.ID, err)
		}
	}
}

// ArchiveSession hides a session from the default list (SES-005), stopping
// its turn first; archived false brings it back.
func (e *Engine) ArchiveSession(ctx context.Context, sid string, archived bool) error {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	if ses.Subagent {
		return errSubagentGoes
	}
	status := session.StatusIdle
	if archived {
		// Its subagents go with it, first, since they share its folder. Those its agent
		// started by itself have nothing to stop or show without it (HRN-025).
		for _, c := range e.subagentsOf(ctx, sid) {
			if c.Status != session.StatusArchived && !c.Subagent {
				e.stopRuntime(c.ID)
				e.closeTerminals(c.ID)
				e.emit(c.ID, event.SessionStatus, event.SessionStatusData{Status: string(session.StatusArchived)})
			}
		}
		e.stopTurn(sid, "Stopped because the session was archived.")
		e.stopRuntime(sid)
		e.closeTerminals(sid)
		e.runArchiveScript(ctx, ses)
		// A later start makes these again. An optimizer's recall database holds full
		// command output, out of reach of the transcript's redaction, so it should
		// not outlive the work.
		e.removeSessionData(ses)
		status = session.StatusArchived
		// A worktree goes with the archive unless it holds uncommitted
		// work; its branch and commits stay (SES-010).
		if ses.Worktree != "" {
			if ok, err := e.removeWorktree(ctx, ses); !ok {
				e.emit(sid, event.Notice, event.NoticeData{Message: fmt.Sprintf("The worktree %s was kept: %v", ses.Worktree, err)})
			}
		}
	} else if ses.Status != session.StatusArchived {
		return nil
	} else if err := e.restoreWorktree(ctx, ses); err != nil {
		return err
	}
	e.emit(sid, event.SessionStatus, event.SessionStatusData{Status: string(status)})
	return nil
}

// DeleteSession stops a session and removes its transcript and database
// rows (SES-005). The UI confirms first.
func (e *Engine) DeleteSession(ctx context.Context, sid string) error {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	if ses.Subagent {
		return errSubagentGoes
	}
	// Its subagents go with it, first, since they share its folder.
	for _, c := range e.subagentsOf(ctx, sid) {
		if c.Subagent {
			continue
		}
		if err := e.DeleteSession(ctx, c.ID); err != nil {
			log.Printf("engine: delete subagent %s of session %s: %v", c.ID, sid, err)
		}
	}
	e.stopRuntime(sid)
	// Those its agent started by itself after it, since it wrote their transcripts.
	for _, c := range e.subagentsOf(ctx, sid) {
		if c.Subagent {
			if err := e.dropSession(ctx, c.ID); err != nil {
				log.Printf("engine: delete subagent %s of session %s: %v", c.ID, sid, err)
			}
		}
	}
	e.closeTerminals(sid)
	e.removeSessionData(ses)
	e.mu.Lock()
	delete(e.subagentChoices, sid)
	e.mu.Unlock()
	// Whatever the environment is now (it may have been deleted or changed
	// kind), a container the session had, and an image built for it, go.
	if err := e.removeSSHCopy(ctx, ses); err != nil {
		log.Printf("engine: remove the working copy of deleted session %s: %s", sid, e.redactText(err.Error()))
	}
	for _, dir := range []string{e.sshSetAsideDir(sid), e.boxAsideDir(sid)} {
		if err := environment.RemoveCache(dir); err != nil {
			log.Printf("engine: remove what deleted session %s set aside: %v", sid, err)
		}
	}
	if err := e.removeContainer(ctx, sid); err != nil {
		log.Printf("engine: remove the container of deleted session %s: %v", sid, err)
	}
	if ses.Worktree != "" {
		// Uncommitted work keeps the worktree; the branch always stays.
		if ok, err := e.removeWorktree(ctx, ses); !ok {
			log.Printf("engine: kept the worktree %s of deleted session %s: %v", ses.Worktree, sid, err)
		}
	}
	// stopRuntime waited for the session's git refreshes; an event a
	// late one emits for a deleted session is dropped by the store.
	return e.dropSession(ctx, sid)
}

// dropSession removes a session's transcript and rows, and what the engine keeps for it.
func (e *Engine) dropSession(ctx context.Context, sid string) error {
	e.mu.Lock()
	delete(e.streams, sid)
	e.mu.Unlock()
	e.startLocks.Delete(sid)
	e.unrecorded.Delete(sid)
	e.rules.forget(sid)
	if err := e.store.DeleteSession(ctx, sid); err != nil {
		return err
	}
	// After the store's delete, so no event of the session's makes them again.
	e.forgetRuntimeState(sid)
	e.helpers.mu.Lock()
	delete(e.helpers.of, sid)
	delete(e.helpers.not, sid)
	e.helpers.mu.Unlock()
	return nil
}

// SetModel switches a built-in session to another model, on the same or
// another provider (PRV-006). The next turn uses it; a running turn
// finishes with the old one at its next model call boundary. The
// transcript records the switch.
func (e *Engine) SetModel(ctx context.Context, sid, providerID, model string) error {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	if ses.HarnessID != builtin.ID {
		return errors.New("only built-in sessions can switch models; an external agent chooses its own")
	}
	model = strings.TrimSpace(model)
	if providerID == "" {
		providerID = ses.ProviderID
	}
	if model == "" {
		return errors.New("choose a model")
	}
	if providerID == ses.ProviderID && model == ses.Model {
		return nil
	}
	if _, err := e.provider(providerID); err != nil {
		return err
	}
	if err := e.requireTools(ctx, providerID, model); err != nil {
		return err
	}
	e.tellRunning(sid, func(hs harness.Session) { e.useModel(ctx, hs, sid, providerID, model) }, func() {
		e.emit(sid, event.ModelChanged, event.ModelChangedData{ProviderID: providerID, Model: model})
	})
	return nil
}

// useModel has the harness of session sid, if it takes one from the app, call a model.
func (e *Engine) useModel(ctx context.Context, hs harness.Session, sid, providerID, model string) error {
	ms, ok := hs.(harness.ModelSetter)
	if !ok {
		return nil
	}
	p, err := e.provider(providerID)
	if err != nil {
		return err
	}
	window := 0
	if caps, err := e.ModelCapabilities(ctx, providerID, model, false); err == nil {
		window = caps.ContextWindow
	}
	ms.SetModel(e.limit(p, sid), model, window)
	return nil
}
