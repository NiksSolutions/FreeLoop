package engine

import (
	"context"
	"slices"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// An AFK run works while nobody is there, so the computer must not go to sleep under it
// (WFL-005, OQ-071). The engine says whether a run goes on without the user, and
// cmd/freeloop, which knows the system, keeps the computer awake.

// awakeFor is how far off the reset of a limit may be that a run waits for with the computer
// kept awake: a shorter window's is hours away, a week's can be days.
const awakeFor = 6 * time.Hour

// RunGoesOn reports an AFK run that goes on without the user, as the last pass over the runs
// left them.
func (e *Engine) RunGoesOn() bool { return e.goesOn.Load() }

// runGoesOn reports an AFK run that goes on without the user at now: a session of its works,
// is about to start or to be followed, or waits for a limit that resets within awakeFor. Not
// one that is paused, or in which everything waits for the user or for a budget.
func (e *Engine) runGoesOn(ctx context.Context, now time.Time) bool {
	all, err := e.runs()
	if err != nil || !slices.ContainsFunc(all.Runs, func(r config.AFKRun) bool { return r.State == config.RunRunning }) {
		return false
	}
	q, err := e.Queue()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(all.Runs, func(r config.AFKRun) bool {
		// With none in progress the next pass starts an issue or ends the run.
		return r.State == config.RunRunning && (r.InProgress() == 0 ||
			slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.InProgress() && e.stepGoesOn(ctx, r, s, q, now) }))
	})
}

// stepGoesOn is runGoesOn for a step in progress.
func (e *Engine) stepGoesOn(ctx context.Context, r config.AFKRun, s config.AFKStep, q config.Queue, now time.Time) bool {
	sid, task := s.SessionID, s.TaskID
	switch s.State {
	case config.StepToMerge:
		// Behind a merge at work, that one says it.
		return !slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.State == config.StepMerging })
	case config.StepReviewing:
		sid, task = s.ReviewID, ""
	case config.StepMerging:
		sid, task = s.MergeID, s.MergeTask
	}
	i := slices.IndexFunc(q.Tasks, func(t config.Task) bool {
		return t.State == config.TaskWaiting && t.RunID == r.ID && (t.ID == task || sid != "" && t.SessionID == sid)
	})
	switch {
	case i < 0:
		return sid == "" || e.worksAlone(ctx, sid)
	case q.Paused:
		return false
	case !q.Tasks[i].Until.IsZero():
		return q.Tasks[i].Until.Sub(now) <= awakeFor
	case q.Tasks[i].Note != "":
		return false
	}
	// It waits for room, which there is once one of the sessions that have it is done. One
	// that is being started may not be there yet.
	return slices.ContainsFunc(q.Tasks, func(t config.Task) bool {
		return t.State == config.TaskRunning && (t.Starting || e.worksAlone(ctx, t.SessionID))
	})
}

// worksAlone reports a session in which something happens without the user: it or a helper
// of its works, or its turn is over and none of its helpers waits for an answer.
func (e *Engine) worksAlone(ctx context.Context, sid string) bool {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return false
	}
	switch {
	case e.helpersWorking(ctx, sid):
		return true
	case ses.Status == session.StatusWaitingPermission || ses.Status == session.StatusWaitingInput:
		return false
	case ses.Status == session.StatusRunning || !e.helpers.hasHelpers(sid):
		return true
	}
	return !slices.ContainsFunc(e.helpersOf(ctx, sid), func(h harness.Helper) bool { return h.State == harness.HelperWaiting })
}
