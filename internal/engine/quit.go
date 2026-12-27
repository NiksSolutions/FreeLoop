package engine

import (
	"context"
	"slices"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// QuitCheck is what quitting the app now would interrupt (GUI-027).
type QuitCheck struct {
	// Working is sessions with a running harness in the middle of something.
	Working int `json:"working"`
	// Waiting is approvals nobody has answered.
	Waiting int `json:"waiting"`
	// Runs is AFK runs that wait to go on by themselves, as for a limit to reset
	// (WFL-005). Nothing of theirs is interrupted, but they go on only once the app is
	// open again.
	Runs int `json:"runs"`
}

// Empty says nothing would be interrupted.
func (c QuitCheck) Empty() bool { return c.Working == 0 && c.Waiting == 0 }

// CheckQuit reports what quitting would interrupt. A status alone is not enough:
// one left behind by a crash has nothing running behind it.
func (e *Engine) CheckQuit(ctx context.Context) QuitCheck {
	c := QuitCheck{Waiting: len(e.broker.Pending()), Runs: e.waitingRuns()}
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		return c
	}
	for _, s := range list {
		switch s.Status {
		case session.StatusRunning, session.StatusQueued, session.StatusWaitingPermission:
			e.mu.Lock()
			_, started := e.runtimes[s.ID]
			e.mu.Unlock()
			if started {
				c.Working++
			}
		}
	}
	return c
}

// waitingRuns counts the AFK runs with an issue that waits and starts or goes on without
// the user: not those of a run or a queue they paused.
func (e *Engine) waitingRuns() int {
	all, err := e.runs()
	if err != nil {
		return 0
	}
	if q, err := e.Queue(); err != nil || q.Paused {
		return 0
	}
	n := 0
	for _, r := range all.Runs {
		if r.State == config.RunRunning && slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.Waiting != "" }) {
			n++
		}
	}
	return n
}
