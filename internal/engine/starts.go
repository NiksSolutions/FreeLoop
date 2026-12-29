package engine

import (
	"context"
	"errors"
)

// Starting a session's agent in a container, or the container for a terminal or a script,
// can take long: an image and an agent are downloaded for it. Archiving or deleting the
// session and quitting the app do not wait for that; they end it. A start on this computer
// is left to itself: npx downloads the agent there into the place all sessions share, and
// takes half an agent for a whole one from then on.

// errEnded is a start ended with its session.
var errEnded = errors.New("the session was archived or deleted before this was done")

// goingStart is one start that is going on in session sid's container.
type goingStart struct {
	sid string
	end context.CancelCauseFunc
}

// startCtx is ctx for a start in session sid. When that has a container, endStarts ends it
// early and Close waits for the start. ended takes what the start came to and returns that,
// or why it was ended.
func (e *Engine) startCtx(ctx context.Context, sid string) (_ context.Context, ended func(error) error, _ error) {
	ses, err := e.store.GetSession(ctx, sid)
	contained := err == nil && e.inContainer(ses)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing {
		return nil, nil, errClosing
	}
	if !contained {
		return ctx, func(err error) error { return err }, nil
	}
	ctx, end := context.WithCancelCause(ctx)
	s := &goingStart{sid, end}
	e.going[s] = struct{}{}
	e.bg.Add(1)
	return ctx, func(err error) error {
		e.mu.Lock()
		delete(e.going, s)
		e.mu.Unlock()
		if why := context.Cause(ctx); err != nil && (errors.Is(why, errEnded) || errors.Is(why, errClosing)) {
			err = why
		}
		end(nil)
		e.bg.Done()
		return err
	}, nil
}

// endStarts ends the starts going on in session sid's container, or in all with "".
func (e *Engine) endStarts(sid string, why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for s := range e.going {
		if sid == "" || s.sid == sid {
			s.end(why)
		}
	}
}
