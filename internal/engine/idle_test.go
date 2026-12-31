package engine

import (
	"context"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

func hasRuntime(e *Engine, sid string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.runtimes[sid]
	return ok
}

// putIdleRuntime installs a runtime with no agent behind it, idle since now: the
// engine's own watch would stop one idle past the limit on its next poll, in the
// middle of a test on a slow computer. A test moves the clock it gives stopIdle.
func putIdleRuntime(e *Engine, sid string) *runtime {
	r := &runtime{sid: sid, host: &environment.Local{}, idleSince: time.Now()}
	e.mu.Lock()
	e.runtimes[sid] = r
	e.mu.Unlock()
	return r
}

// OQ-053: a session idle past the time loses its agent, and a message to it starts
// one again whose turn runs.
func TestAnIdleSessionIsStoppedAndStartsAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := referenceAgentSession(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, ses.ID, "one"); err != nil {
		t.Fatal(err)
	}
	stopEarlyIn(t, e, ch, ses.ID)
	e.mu.Lock()
	first := e.runtimes[ses.ID]
	e.mu.Unlock()
	if first == nil {
		t.Fatal("no runtime after a turn")
	}
	// The turn ends a moment before its runtime lets go of it.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		first.mu.Lock()
		busy := first.busy
		first.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the runtime stays busy")
		}
	}
	// Not yet.
	e.stopIdle(time.Now().Add(29 * time.Minute))
	if !hasRuntime(e, ses.ID) {
		t.Fatal("stopped before the time")
	}
	e.stopIdle(time.Now().Add(31 * time.Minute))
	if hasRuntime(e, ses.ID) {
		t.Fatal("still running after the time")
	}
	if !first.stopped {
		t.Error("the runtime was not stopped")
	}
	if _, err := e.Prompt(ctx, ses.ID, "two"); err != nil {
		t.Fatal(err)
	}
	stopEarlyIn(t, e, ch, ses.ID)
	e.mu.Lock()
	again := e.runtimes[ses.ID]
	e.mu.Unlock()
	if again == nil || again == first {
		t.Error("the agent was not started again")
	}
}

// OQ-053: the time is a setting, and "never" a choice.
func TestTheIdleTimeIsASetting(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	r := putIdleRuntime(e, "a")
	e.mu.Lock()
	e.cfg.Sessions.IdleStop = "never"
	e.mu.Unlock()
	e.stopIdle(time.Now().Add(24 * time.Hour))
	if !hasRuntime(e, "a") {
		t.Fatal("stopped with idleStop never")
	}
	e.mu.Lock()
	e.cfg.Sessions.IdleStop = "2h"
	e.mu.Unlock()
	r.mu.Lock()
	r.idleSince = time.Now().Add(-time.Hour)
	r.mu.Unlock()
	e.stopIdle(time.Now())
	if !hasRuntime(e, "a") {
		t.Fatal("stopped after an hour with idleStop 2h")
	}
	e.stopIdle(time.Now().Add(2 * time.Hour))
	if hasRuntime(e, "a") {
		t.Fatal("kept past idleStop 2h")
	}
}

// OQ-053: a turn running, a queued message, a waiting approval and an open
// terminal each keep the session's agent.
func TestASessionWithWorkIsNeverStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "work", "ask")
	later := time.Now().Add(time.Hour)

	r := putIdleRuntime(e, ses.ID)
	r.mu.Lock()
	r.busy = true
	r.mu.Unlock()
	e.stopIdle(later)
	if !hasRuntime(e, ses.ID) {
		t.Fatal("stopped with a turn running")
	}
	r.mu.Lock()
	r.busy = false
	r.queue = []queued{{text: "next"}}
	r.mu.Unlock()
	e.stopIdle(later)
	if !hasRuntime(e, ses.ID) {
		t.Fatal("stopped with a message queued")
	}
	r.mu.Lock()
	r.queue = nil
	r.mu.Unlock()

	asked := make(chan permission.Decision, 1)
	go func() {
		asked <- e.broker.Request(ctx, permission.Context{Mode: permission.ModeAsk, Root: ses.ProjectRoot}, permission.Request{SessionID: ses.ID, Tool: "shell", Kind: permission.KindExecute, Command: "make test"})
	}()
	for deadline := time.Now().Add(5 * time.Second); len(e.broker.Pending()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no request is waiting")
		}
	}
	e.stopIdle(later)
	if !hasRuntime(e, ses.ID) {
		t.Fatal("stopped with an approval waiting")
	}
	e.broker.CancelSession(ses.ID, "test")
	<-asked

	term := &terminal{info: TerminalInfo{ID: "term_1", SessionID: ses.ID}}
	e.terms.mu.Lock()
	e.terms.open = map[string]*terminal{"term_1": term}
	e.terms.mu.Unlock()
	e.stopIdle(later)
	if !hasRuntime(e, ses.ID) {
		t.Fatal("stopped with a terminal open")
	}
	term.mu.Lock()
	term.exited = true
	term.mu.Unlock()
	e.stopIdle(later)
	if hasRuntime(e, ses.ID) {
		t.Fatal("kept for a terminal that ended")
	}
	e.terms.mu.Lock()
	e.terms.open = nil // the stand-in has no shell to close
	e.terms.mu.Unlock()
}

// idleFor has a session be idle for this long already.
func (r *runtime) idleFor(d time.Duration) { r.activeAt(time.Now().Add(-d)) }

// idle is how long a session is idle for by now.
func (r *runtime) idle() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Since(r.idleSince)
}

// NFR-PERF-004: an agent that goes on after its turn is not idle, whether it works or waits
// for something it left running, and its time counts from the end of that. Only one that
// works holds up quitting (GUI-027).
func TestAnAgentThatGoesOnIsNotIdle(t *testing.T) {
	for _, c := range []struct {
		name         string
		begins, ends acptest.Step
		working      int
	}{
		{"works", acptest.Step{State: "running"}, acptest.Step{State: "idle"}, 1},
		{"waits", acptest.Background(false), acptest.Background(), 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// An agent as Claude Code is, which is asked for its word on it.
			f := familyOf(t, "ask", "skills: "+config.SkillsClaudePlugin)
			gate, open := acptest.Gate()
			f.sends(t, c.begins, acptest.Step{Answer: "end_turn"}, gate, c.ends)
			f.rests(t)
			r := f.e.live(f.sid)
			goesOn := func() bool { works, waits := r.afterTurn(); return works || waits }
			until(t, "the agent's word on what goes on", goesOn)
			r.idleFor(time.Hour)
			f.e.stopIdle(time.Now())
			if f.e.live(f.sid) != r {
				t.Fatal("stopped while its agent went on")
			}
			if got := f.e.CheckQuit(context.Background()).Working; got != c.working {
				t.Errorf("a quit would stop %d sessions, want %d", got, c.working)
			}
			open()
			until(t, "the end of that", func() bool { return !goesOn() })
			if got := f.e.CheckQuit(context.Background()); !got.Empty() {
				t.Errorf("a quit would still stop %+v", got)
			}
			f.e.stopIdle(time.Now().Add(29 * time.Minute))
			if f.e.live(f.sid) != r {
				t.Fatal("stopped before the time, which counts from the end of what went on")
			}
			f.e.stopIdle(time.Now().Add(31 * time.Minute))
			if hasRuntime(f.e, f.sid) {
				t.Fatal("still running after the time")
			}
		})
	}
}

// NFR-PERF-004: what an agent does between turns counts as work, also when it does not say
// that it works. What it only reports does not.
func TestWhatAnAgentDoesBetweenTurnsIsWork(t *testing.T) {
	t.Parallel()
	f := familyOf(t, "ask")
	gate, open := acptest.Gate()
	f.sends(t, acptest.Step{Answer: "end_turn"}, gate, acptest.Says("", "and more"))
	f.rests(t)
	r := f.e.live(f.sid)
	r.idleFor(20 * time.Minute)
	r.noteWork(event.UsageUpdate)
	if r.idle() < 20*time.Minute {
		t.Error("a report of its usage counted as work")
	}
	open()
	until(t, "the time to count from what it said", func() bool { return r.idle() < time.Minute })
}

// NFR-PERF-004: what a command left running, such as a dev server, ends with the session, so
// it keeps it.
func TestWhatACommandLeftRunningKeepsTheSession(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "server", "ask")
	r := putIdleRuntime(e, ses.ID)
	host, _, err := e.hostEnv(ses, config.Environment{})
	if err != nil {
		t.Fatal(err)
	}
	r.host = host
	defer host.StopLingering()
	if _, err := host.Exec(context.Background(), environment.ExecSpec{Command: "sleep 60 >/dev/null 2>&1 &"}); err != nil {
		t.Fatal(err)
	}
	r.idleFor(time.Hour)
	e.stopIdle(time.Now())
	if !hasRuntime(e, ses.ID) {
		t.Fatal("stopped with a dev server running")
	}
	host.StopLingering()
	r.idleFor(time.Hour)
	e.stopIdle(time.Now())
	if hasRuntime(e, ses.ID) {
		t.Fatal("kept for a dev server that ended")
	}
}

// OQ-053: what a stopped session held goes with it.
func TestAStoppedSessionLetsGoOfWhatItHeld(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "held", "ask")
	if _, err := e.store.Append(ctx, ses.ID, event.Notice, []byte(`{"message":"x"}`)); err != nil {
		t.Fatal(err)
	}
	putIdleRuntime(e, ses.ID)
	e.stuck.mu.Lock()
	e.stuck.state(ses.ID)
	e.stuck.mu.Unlock()
	e.contextMu.Lock()
	e.contextSeen = map[string][32]byte{ses.ID + "\x00turn": {1}, "other\x00turn": {2}}
	e.contextMu.Unlock()
	e.stopIdle(time.Now().Add(time.Hour))
	e.stuck.mu.Lock()
	_, stuck := e.stuck.sessions[ses.ID]
	e.stuck.mu.Unlock()
	e.contextMu.Lock()
	seen := len(e.contextSeen)
	_, other := e.contextSeen["other\x00turn"]
	e.contextMu.Unlock()
	if stuck || seen != 1 || !other {
		t.Errorf("stuck %v, contextSeen %d (other kept %v)", stuck, seen, other)
	}
	if e.store.IsOpen(ses.ID) {
		t.Error("the transcript file is still open")
	}
}
