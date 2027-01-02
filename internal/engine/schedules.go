package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// Scheduled and recurring sessions (SES-012). While the app runs, a due
// schedule starts a new session in its project, tagged "scheduled", and
// sends it the schedule's prompt; one set to continue its session sends the
// prompt to the session its last run had. The session is like any other: every
// side effect goes through the permission broker, and one that needs the
// user waits in Needs attention, however long that takes (SEC-003).
// Runs missed while the app was closed make one run when it opens.

// ScheduledTag marks the sessions schedules start.
const ScheduledTag = "scheduled"

// ScheduleInfo is a schedule with when it runs next.
type ScheduleInfo struct {
	config.Schedule
	Next time.Time `json:"next,omitzero"`
}

// Schedules lists the schedules.
func (e *Engine) Schedules() ([]ScheduleInfo, error) {
	list, err := config.LoadSchedules(e.dataDir)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]ScheduleInfo, 0, len(list))
	for _, s := range list {
		info := ScheduleInfo{Schedule: s}
		if s.Enabled {
			last := s.LastRun
			if last.IsZero() {
				last = s.CreatedAt
			}
			info.Next = s.Next(last.In(now.Location()))
			// A missed run happens at the next check.
			if info.Next.Before(now) {
				info.Next = now
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// SaveSchedule adds a schedule, or replaces the one with its ID; what it
// ran keeps.
func (e *Engine) SaveSchedule(s config.Schedule) (config.Schedule, error) {
	s.Name, s.Prompt, s.At = strings.TrimSpace(s.Name), strings.TrimSpace(s.Prompt), strings.TrimSpace(s.At)
	if err := s.Validate(); err != nil {
		return config.Schedule{}, err
	}
	if permission.Mode(s.Mode).Unattended() {
		return config.Schedule{}, fmt.Errorf("a schedule cannot start sessions in %s mode", s.Mode)
	}
	// Saved in the app's form, which shows its mode and allowed commands.
	mark, err := e.grantMark(s.ProjectRoot, s.Mode, scheduleAllow(s))
	if err != nil {
		return config.Schedule{}, err
	}
	s.Approved = mark
	e.schedules.Lock()
	defer e.schedules.Unlock()
	list, err := config.LoadSchedules(e.dataDir)
	if err != nil {
		return config.Schedule{}, err
	}
	i := slices.IndexFunc(list, func(x config.Schedule) bool { return s.ID != "" && x.ID == s.ID })
	if i < 0 {
		now := time.Now().UTC()
		s.ID = fmt.Sprintf("sch_%d", now.UnixNano())
		s.CreatedAt, s.LastRun, s.LastSession, s.LastError, s.ContinuedMode = now, time.Time{}, "", "", ""
		list = append(list, s)
	} else {
		old := list[i]
		s.CreatedAt, s.LastRun, s.LastSession, s.LastError = old.CreatedAt, old.LastRun, old.LastSession, old.LastError
		// A session goes on as it was started: with another folder, profile, model or
		// mode, the next run starts a new one.
		s.ContinuedMode = old.ContinuedMode
		if !s.ContinueSession || s.ProjectRoot != old.ProjectRoot || s.ProfileID != old.ProfileID || s.ProviderID != old.ProviderID || s.Model != old.Model || s.Mode != old.Mode {
			s.ContinuedMode = ""
		}
		// Turned back on, it waits for its next time rather than running
		// at once for the times it was off.
		if s.Enabled && !old.Enabled {
			s.CreatedAt, s.LastRun = time.Now().UTC(), time.Time{}
		}
		list[i] = s
	}
	return s, config.SaveSchedules(e.dataDir, list)
}

// DeleteSchedule removes a schedule; the sessions it started stay.
func (e *Engine) DeleteSchedule(id string) error {
	e.schedules.Lock()
	defer e.schedules.Unlock()
	list, err := config.LoadSchedules(e.dataDir)
	if err != nil {
		return err
	}
	out := slices.DeleteFunc(list, func(s config.Schedule) bool { return s.ID == id })
	return config.SaveSchedules(e.dataDir, out)
}

// RunSchedule runs a schedule now, whether or not it is on, and returns
// the session it started.
func (e *Engine) RunSchedule(ctx context.Context, id string) (string, error) {
	e.schedules.Lock()
	defer e.schedules.Unlock()
	list, err := config.LoadSchedules(e.dataDir)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(s config.Schedule) bool { return s.ID == id })
	if i < 0 {
		return "", errors.New("no such schedule")
	}
	sid, runErr := e.runSchedule(ctx, &list[i], time.Now())
	if err := config.SaveSchedules(e.dataDir, list); err != nil {
		log.Printf("engine: record schedule run: %v", err)
	}
	return sid, runErr
}

// runDue runs every schedule due at now.
func (e *Engine) runDue(ctx context.Context, now time.Time) {
	e.schedules.Lock()
	defer e.schedules.Unlock()
	list, err := config.LoadSchedules(e.dataDir)
	if err != nil {
		log.Printf("engine: schedules: %v", err)
		return
	}
	ran := false
	for i := range list {
		if list[i].Due(now) {
			e.runSchedule(ctx, &list[i], now)
			ran = true
		}
	}
	if ran {
		if err := config.SaveSchedules(e.dataDir, list); err != nil {
			log.Printf("engine: record schedule runs: %v", err)
		}
	}
}

// runSchedule starts one run and records it on s. A run that fails to
// start is recorded too, so it is not retried every check.
func (e *Engine) runSchedule(ctx context.Context, s *config.Schedule, now time.Time) (string, error) {
	s.LastRun, s.LastError = now.UTC(), ""
	if !e.grantApproved(s.Approved, s.ProjectRoot, s.Mode, scheduleAllow(*s)) {
		s.LastError = errGrantChanged.Error()
		return "", errGrantChanged
	}
	if a := s.AFK; a != nil {
		// An AFK run, with what the user allowed when setting it up (WFL-005). It
		// refuses as from the dialog: a run going on, nothing ready, an uncommitted
		// backlog.
		_, err := e.StartAFK(ctx, AFKStart{ProjectRoot: s.ProjectRoot, WorkflowID: a.WorkflowID, ProfileID: s.ProfileID, ReviewProfileID: a.ReviewProfileID, Allow: a.Allow})
		if err != nil {
			s.LastError = err.Error()
		}
		return "", err
	}
	ses, ok, err := e.continued(ctx, *s)
	if err != nil {
		s.LastError = err.Error()
		return "", err
	}
	if ok {
		e.emit(ses.ID, event.Notice, event.NoticeData{Message: fmt.Sprintf("Continued by the schedule %q.", s.Name)})
		if _, err := e.Prompt(ctx, ses.ID, s.Prompt); err != nil {
			s.LastError = err.Error()
			return ses.ID, err
		}
		return ses.ID, nil
	}
	// A session that goes on from run to run is the schedule's; one per run says when.
	title := s.Name
	if !s.ContinueSession {
		title = fmt.Sprintf("%s · %s", s.Name, now.Format("Jan 2 15:04"))
	}
	ses, err = e.CreateSession(ctx, CreateSessionRequest{
		Title:       title,
		ProjectRoot: s.ProjectRoot,
		ProfileID:   s.ProfileID,
		ProviderID:  s.ProviderID,
		Model:       s.Model,
		Mode:        s.Mode,
	})
	if err != nil {
		s.LastError = err.Error()
		return "", err
	}
	s.LastSession, s.ContinuedMode = ses.ID, ""
	if s.ContinueSession {
		s.ContinuedMode = ses.Mode
	}
	e.SetTags(ctx, ses.ID, []string{ScheduledTag})
	e.emit(ses.ID, event.Notice, event.NoticeData{Message: fmt.Sprintf("Started by the schedule %q.", s.Name)})
	if _, err := e.Prompt(ctx, ses.ID, s.Prompt); err != nil {
		s.LastError = err.Error()
		return ses.ID, err
	}
	return ses.ID, nil
}

// continued is the session this run of s goes on in, when s continues its session:
// the one its last run had, unless that is gone or archived, or was put in a mode
// that lets more through than the one it started in. That was a person's choice for
// the session, not the schedule's, so the run starts a new one instead.
func (e *Engine) continued(ctx context.Context, s config.Schedule) (session.Session, bool, error) {
	if !s.ContinueSession || s.LastSession == "" || s.ContinuedMode == "" {
		return session.Session{}, false, nil
	}
	ses, err := e.store.GetSession(ctx, s.LastSession)
	if errors.Is(err, store.ErrNotFound) {
		return session.Session{}, false, nil
	}
	if err != nil {
		return session.Session{}, false, err
	}
	m := permission.Mode(ses.Mode)
	if ses.Status == session.StatusArchived || m.Unattended() || modeLooseness[m] > modeLooseness[permission.Mode(s.ContinuedMode)] {
		return session.Session{}, false, nil
	}
	return ses, true, nil
}

func scheduleAllow(s config.Schedule) []string {
	if s.AFK == nil {
		return nil
	}
	return s.AFK.Allow
}

// moveQueue brings the queue up to date, moves the AFK runs on, and starts what
// they queued. It does not wait for the starts: each has the loop move on again once it
// is over.
func (e *Engine) moveQueue() {
	e.runQueue(e.scheduleCtx, time.Now())
	e.runAFK(e.scheduleCtx, time.Now())
	e.runQueue(e.scheduleCtx, time.Now())
	e.goesOn.Store(e.runGoesOn(e.scheduleCtx, time.Now()))
}

// scheduleLoop checks for due schedules until Close, which waits for it, and for the
// starts of the queue's tasks beside it, before stopping sessions, so no run starts
// while the app quits.
func (e *Engine) scheduleLoop(interval time.Duration) {
	defer e.scheduling.Done()
	t := time.NewTicker(interval)
	defer t.Stop()
	// Helpers whose news the app was closed on (HRN-023).
	e.safely("following helpers", func() { e.restoreHelpers(e.scheduleCtx) })
	for {
		// A first check right away runs what was missed while closed. Each step on its
		// own (NFR-REL-007): one that keeps failing leaves the others, and the loop.
		e.safely("running due schedules", func() { e.runDue(e.scheduleCtx, time.Now()) })
		e.safely("moving the queue", e.moveQueue)
		e.safely("checking budgets", func() { e.checkBudgets(e.scheduleCtx, time.Now()) })
		for kicked := true; kicked; {
			select {
			case <-e.stopSchedules:
				return
			case <-t.C:
				kicked = false
			case <-e.afkKick:
				// A session of the queue's ended, or the start of one: move the queue and the
				// runs on now. Not once the app quits, which ends the starts going on: what a
				// pass could not read then would count as failed.
				if e.scheduleCtx.Err() == nil {
					e.safely("moving the queue", e.moveQueue)
				}
			}
		}
	}
}
