package main

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/FinanceNik/Freeloop/internal/engine"
)

// What keeps the computer awake and the app from being slowed while it is hidden: an AFK run
// that goes on without the user (WFL-005, OQ-071), and sessions from the phone (GUI-052).

// needs is what goes on now that the computer or the app is needed for.
type needs struct {
	// run says an AFK run goes on without the user, and letSleep that the computer may go
	// to sleep under it all the same.
	run, letSleep bool
	// phone says the phone server listens, keep that the computer is to be kept awake for
	// it, and busy that a session works or waits.
	phone, keep, busy bool
}

func (n needs) awake() bool { return n.run && !n.letSleep || n.phone && n.keep && n.busy }
func (n needs) noNap() bool { return n.run || n.phone }

// needsNow are the needs of eng's runs and of the phone p.
func needsNow(eng *engine.Engine, p *phone) func(ctx context.Context) needs {
	return func(ctx context.Context) needs {
		cfg := eng.Config()
		n := needs{run: eng.RunGoesOn(), letSleep: cfg.AFK.LetSleep, phone: p.on(), keep: cfg.Remote.KeepAwake}
		// Asked only when it matters: it reads every session.
		n.busy = n.phone && n.keep && !eng.CheckQuit(ctx).Empty()
		return n
	}
}

// keeper holds the computer awake, and App Nap off, for as long as they are needed.
type keeper struct {
	needs func(ctx context.Context) needs
	// noNap and awake take a hold and return what gives it back; nil where there is none.
	noNap, awake func(reason string) (release func())
	held         atomic.Bool
}

func keepAwake(ctx context.Context, eng *engine.Engine, p *phone) *keeper {
	k := &keeper{needs: needsNow(eng, p), noNap: thisPlatform.NoNap, awake: thisPlatform.KeepAwake}
	tick := time.NewTicker(5 * time.Second)
	go func() {
		defer tick.Stop()
		k.run(ctx, tick.C)
	}()
	return k
}

// on says the computer is kept awake now.
func (k *keeper) on() bool { return k.held.Load() }

// run looks at every tick at what is needed, until ctx ends.
func (k *keeper) run(ctx context.Context, tick <-chan time.Time) {
	var noNap, awake func()
	set := func(on bool, hold *func(), take func(string) func(), reason string) {
		switch {
		case on && *hold == nil && take != nil:
			*hold = take(reason)
		case !on && *hold != nil:
			(*hold)()
			*hold = nil
		}
	}
	for {
		n := k.needs(ctx)
		if ctx.Err() != nil {
			n = needs{}
		}
		set(n.noNap(), &noNap, k.noNap, "FreeLoop works or answers your phone while it is hidden")
		set(n.awake(), &awake, k.awake, "FreeLoop: a session or an AFK run goes on")
		k.held.Store(awake != nil)
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
		case <-tick:
		}
	}
}
