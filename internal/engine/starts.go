package engine

import (
	"context"
	"errors"
)

// Starting a session's agent, or its container for a terminal or a script, can take long:
// an image and an agent are downloaded for it. Archiving or deleting the session and
// quitting the app do not wait for that; they end it.

// goingStart is one start that is going on in session sid.
type goingStart struct {
	sid string
	end context.CancelCauseFunc
}

// startCtx is ctx for a start in session sid, which endStarts ends early. ended takes what
// the start came to and returns that, or why it was ended. Close waits for it.
func (e *Engine) startCtx(ctx context.Context, sid string) (_ context.Context, ended func(error) error, _ error) {
	ctx, end := context.WithCancelCause(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing {
		end(errClosing)
		return nil, nil, errClosing
	}
	s := &goingStart{sid, end}
	e.going[s] = struct{}{}
	e.bg.Add(1)
	return ctx, func(err error) error {
		e.mu.Lock()
		delete(e.going, s)
		e.mu.Unlock()
		if why := context.Cause(ctx); err != nil && (errors.Is(why, errStopped) || errors.Is(why, errClosing)) {
			err = why
		}
		end(nil)
		e.bg.Done()
		return err
	}, nil
}

// endStarts ends the starts going on in session sid, or in all with "".
func (e *Engine) endStarts(sid string, why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for s := range e.going {
		if sid == "" || s.sid == sid {
			s.end(why)
		}
	}
}
