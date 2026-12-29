package engine

import (
	"context"
	"errors"

	"github.com/FinanceNik/Freeloop/internal/session"
)

// Starting a session's agent, or a container for a terminal or a script, can take long: an
// image and an agent are downloaded for it. Archiving or deleting the session and quitting the
// app do not wait for that; they end it. Half an agent that npx leaves on this computer then
// goes before the next download (npxMend). Any other start here is left to itself: what a
// program that the app does not know leaves when it is stopped, nobody would mend.

// errEnded is a start ended with its session.
var errEnded = errors.New("the session was archived or deleted before this was done")

// goingStart is one start that is going on in session sid.
type goingStart struct {
	sid string
	end context.CancelCauseFunc
}

// startCtx is ctx for a start in session sid. When that has a container, or an agent that npx
// may have to download, endStarts ends it early and Close waits for it. ended takes what the
// start came to and returns that, or why it was ended.
func (e *Engine) startCtx(ctx context.Context, sid string) (_ context.Context, ended func(error) error, _ error) {
	ses, err := e.store.GetSession(ctx, sid)
	ends := err == nil && (e.inContainer(ses) || e.npxStarts(ses))
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing {
		return nil, nil, errClosing
	}
	if !ends {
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

// npxStarts reports a session whose agent npx starts, from a package the app has it download.
func (e *Engine) npxStarts(ses session.Session) bool {
	p, err := e.preset(ses.HarnessID)
	return err == nil && npxPackage(append([]string{p.Command}, p.Args...)) != ""
}

// endStarts ends the starts going on in session sid, or in all with "": those startCtx says.
func (e *Engine) endStarts(sid string, why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for s := range e.going {
		if sid == "" || s.sid == sid {
			s.end(why)
		}
	}
}
