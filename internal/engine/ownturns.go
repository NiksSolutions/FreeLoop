package engine

import (
	"context"
	"encoding/json"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// What an agent goes on to do by itself once its turn is over is a turn of its own (HRN-026).
// The harness says when that begins and when it is over; the turn is run as any other, with no
// message and no checkpoint, since the agent is at work by then. So the session shows as
// working, a message waits, Stop stops it, and the project's check, the notice that it
// finished, helpers and unattended runs go by its end.

// beginOwnTurn begins the turn r's agent went to by itself, and returns its context: nil while
// something else holds the session, such as another turn or a rewind, and once it stops.
func (e *Engine) beginOwnTurn(r *runtime) context.Context {
	e.mu.Lock()
	up := e.runtimes[r.sid] == r && !e.closing
	e.mu.Unlock()
	if !up {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.busy {
		return nil
	}
	return e.begin(r, queued{own: true})
}

// followOwnTurn sees such a turn to its end.
func (e *Engine) followOwnTurn(ctx context.Context, r *runtime) error {
	return e.turnSafely(r, func() error {
		_, err := r.hs.(harness.OwnTurns).OwnTurn(ctx)
		return err
	})
}

// ownTurn reports the start of such a turn.
func ownTurn(ev event.Event) bool {
	var d event.TurnStartedData
	return ev.Type == event.TurnStarted && json.Unmarshal(ev.Data, &d) == nil && d.Own
}
