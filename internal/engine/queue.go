package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// A queue of tasks (SES-025). Each check of the schedule loop starts waiting tasks,
// first in the list first, while fewer than the queue's limit are running and the
// task's agent is not at a limit warning, whose reset it then waits for. A started task
// is an ordinary session tagged "queued": every tool call asks as usual, and one waiting
// for an approval keeps its place among the running.

// QueuedTag marks the sessions the queue starts.
const QueuedTag = "queued"

// Queue returns the queue.
func (e *Engine) Queue() (config.Queue, error) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	return config.LoadQueue(e.dataDir)
}

// change loads the queue, lets fn change it and saves it.
func (e *Engine) changeQueue(fn func(q *config.Queue) error) (config.Queue, error) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	q, err := config.LoadQueue(e.dataDir)
	if err != nil {
		return q, err
	}
	was, _ := json.Marshal(q)
	if err := fn(&q); err != nil {
		return q, err
	}
	// The schedule loop looks every 30 seconds; a queue it left as it was stays unwritten.
	if now, _ := json.Marshal(q); bytes.Equal(was, now) {
		return q, nil
	}
	if e.queueSave != nil {
		return q, e.queueSave(e.dataDir, q)
	}
	return q, config.SaveQueue(e.dataDir, q)
}

// AddTask puts a task at the end of the queue.
func (e *Engine) AddTask(t config.Task) (config.Queue, error) {
	if err := t.Validate(); err != nil {
		return config.Queue{}, err
	}
	t.ID = fmt.Sprintf("task_%d", time.Now().UnixNano())
	t.State, t.SessionID, t.Note = config.TaskWaiting, "", ""
	mark, err := e.grantMark(t.ProjectRoot, t.Mode, t.Allow)
	if err != nil {
		return config.Queue{}, err
	}
	t.Approved = mark
	return e.changeQueue(func(q *config.Queue) error {
		q.Tasks = append(q.Tasks, t)
		return nil
	})
}

// RemoveTask takes a task off the queue; a session it started stays.
func (e *Engine) RemoveTask(id string) (config.Queue, error) {
	return e.changeQueue(func(q *config.Queue) error {
		q.Tasks = slices.DeleteFunc(q.Tasks, func(t config.Task) bool { return t.ID == id })
		return nil
	})
}

// SetQueue pauses or resumes the queue and sets how many tasks run at once.
func (e *Engine) SetQueue(paused bool, limit int) (config.Queue, error) {
	if limit < 0 || limit > 20 {
		return config.Queue{}, errors.New("the queue runs 1 to 20 tasks at once")
	}
	return e.changeQueue(func(q *config.Queue) error {
		q.Paused, q.Limit = paused, limit
		return nil
	})
}

// runQueue brings running tasks' states up to date and starts what there is room for.
// A task is saved as starting, with the ID its session will have, before its session
// starts, and sessions start beside the pass and outside queueMu (startTasks): one that is
// being started holds its place and is left alone. A task a pass finds still starting that
// is not was started by one that could not record it (the app stopped, or the save failed):
// it runs if its session is there and waits again if not, so it never starts twice. One
// whose session never got its prompt, since the app stopped before it was sent, waits
// again with that session, which then gets it. A task of an AFK run that has ended does
// not start and holds no place. One that waits to go on after a limit (goOnLater) runs
// already once its session does, as after a message of the user's.
func (e *Engine) runQueue(ctx context.Context, now time.Time) {
	e.queueRun.Lock()
	defer e.queueRun.Unlock()
	var start, unsent []config.Task
	_, err := e.changeQueue(func(q *config.Queue) error {
		running := 0
		// Read under queueMu: a run is saved before its tasks are made, so a task here
		// that names none of them is of none.
		runs, runsErr := e.runs()
		// How the sessions stopped whose tasks wait to go on, by task.
		stops := map[string]*limitStop{}
		for i := range q.Tasks {
			t := &q.Tasks[i]
			if t.State == config.TaskWaiting && t.GoOn {
				stop, err := e.stoppedAtLimit(ctx, t.SessionID)
				if stop != nil || err != nil {
					stops[t.ID] = stop
					continue
				}
				t.State, t.Note, t.Until = config.TaskRunning, "", time.Time{}
			}
			if t.State != config.TaskRunning {
				continue
			}
			if t.Starting && e.startingNow[t.ID] {
				running++
				continue
			}
			if t.Starting {
				_, err := e.store.GetSession(ctx, t.SessionID)
				switch {
				case err == nil:
					t.Starting = false
				case errors.Is(err, store.ErrNotFound) && t.GoOn:
					t.State, t.Starting, t.Note = config.TaskFailed, false, "its session is gone"
					continue
				case errors.Is(err, store.ErrNotFound):
					t.State, t.Starting, t.SessionID = config.TaskWaiting, false, ""
					continue
				default:
					// Not known yet: it holds its place and is looked at again.
					running++
					continue
				}
			}
			if state := e.taskState(ctx, t.SessionID); state != t.State {
				t.State = state
				continue
			}
			if e.neverPrompted(ctx, t.SessionID) {
				t.State = config.TaskWaiting
				continue
			}
			running++
		}
		if err := ctx.Err(); err != nil {
			// The app is quitting: a session that could not be read for that has not failed.
			return err
		}
		q.Tasks = slices.DeleteFunc(q.Tasks, func(t config.Task) bool {
			if t.State != config.TaskWaiting || t.RunID == "" || runsErr != nil || runs.Active(t.RunID) {
				return false
			}
			if t.SessionID != "" && !t.GoOn {
				unsent = append(unsent, t)
			}
			return true
		})
		if q.Paused || !slices.ContainsFunc(q.Tasks, func(t config.Task) bool { return t.State == config.TaskWaiting }) {
			return nil
		}
		held := e.agentsAtLimit(ctx, now)
		// What was spent may not be readable now: nothing starts under a budget then,
		// and the next pass reads again (PRV-017).
		budgets, unread := e.budgetStates(ctx, now)
		if unread != nil {
			if ctx.Err() != nil {
				// The pass was cancelled, as when the app closes: nothing starts, and
				// no task is given a reason that is not its own.
				return nil
			}
			log.Printf("engine: queue: what was spent cannot be read, so tasks under a budget wait: %v", unread)
		}
		configured := e.Config().Budgets
		for i := range q.Tasks {
			t := &q.Tasks[i]
			// One that waits again before its last start is quite over is for the next pass.
			if t.State != config.TaskWaiting || e.startingNow[t.ID] {
				continue
			}
			// A paused run starts none of its tasks; the queue goes on with the others,
			// and with these, in their order, once it is resumed (WFL-005).
			if t.RunID != "" && (runsErr != nil || runs.Paused(t.RunID)) {
				if runsErr == nil {
					t.Note, t.Until = runPausedNote, time.Time{}
				}
				continue
			}
			if t.Note == runPausedNote {
				t.Note = ""
			}
			agent, limit, until := e.taskAgent(ctx, *t), "", time.Time{}
			if h, ok := held[agent]; ok {
				limit, until = h.note(agent), h.Until
			}
			if t.GoOn {
				stop := stops[t.ID]
				if stop == nil {
					continue // its session cannot be read now: the next pass reads again
				}
				// One its agent refused a turn waits for that limit alone: at a warning it
				// would have worked on.
				if stop.check == nil {
					limit, until = "", time.Time{}
					if now.Before(stop.next) {
						limit, until = stop.why, stop.next
					}
				}
			}
			// Said also while there is no room for it, and no longer than it holds.
			t.Note, t.Until = limit, until
			if t.GoOn && limit != "" || running >= q.RunLimit() {
				continue
			}
			profile := e.taskProfile(ctx, *t).ID
			note := budgetHeld(budgets, profile)
			if unread != nil && budgetCovers(configured, profile) {
				note = spendUnread
			}
			if note != "" {
				t.Note, t.Until = note, time.Time{}
			}
			if t.Note != "" {
				continue
			}
			t.State, t.Starting, t.SessionID = config.TaskRunning, true, cmp.Or(t.SessionID, session.NewID(time.Now()))
			start = append(start, *t)
			running++
		}
		return nil
	})
	if err != nil {
		// Nothing starts that was not saved as starting.
		log.Printf("engine: queue: %v", err)
		return
	}
	for _, t := range unsent {
		e.stoppedBeforeStart(t.SessionID, queued{text: t.Prompt}, errRunEnded.Error())
	}
	if len(start) > 0 {
		e.startTasks(start)
	}
}

// startTasks starts tasks saved as starting, each beside the others and the schedule loop:
// a worktree's setup can take minutes, and neither the next task nor a schedule or a
// budget's check waits for it. Called with queueRun held, so that no pass sees one of them
// before it is in startingNow. Close waits for the starts. None begins after it: the tasks
// stay saved as starting, for the app's next start.
func (e *Engine) startTasks(tasks []config.Task) {
	e.mu.Lock()
	closing := e.closing
	if !closing {
		e.scheduling.Add(len(tasks))
	}
	e.mu.Unlock()
	if closing {
		return
	}
	e.queueMu.Lock()
	for _, t := range tasks {
		e.startingNow[t.ID] = true
	}
	e.queueMu.Unlock()
	for _, t := range tasks {
		go e.startBeside(t)
	}
}

// startBeside starts a task and records what came of it, and then has the schedule loop
// look at the queue and the runs. A panic fails the task alone (NFR-REL-007).
func (e *Engine) startBeside(t config.Task) {
	defer e.scheduling.Done()
	defer e.KickRuns()
	defer func() {
		e.queueMu.Lock()
		defer e.queueMu.Unlock()
		delete(e.startingNow, t.ID)
	}()
	sid, err := "", errStartPanicked
	e.safely("starting a task of the queue", func() {
		if e.taskStarting != nil {
			e.taskStarting(t)
		}
		sid, err = e.startTask(e.scheduleCtx, t)
	})
	e.safely("recording the start of a task of the queue", func() { e.recordStart(t, sid, err) })
}

// errStartPanicked is what a task failed with whose start met a bug.
var errStartPanicked = errors.New("Something went wrong inside FreeLoop while this session started. The details are in its log.")

// recordStart records what came of a task's start: its session sid, "" without one, and why
// it failed, if it did.
func (e *Engine) recordStart(t config.Task, sid string, failed error) {
	if failed != nil && !errors.Is(failed, errRunEnded) && e.isClosing() {
		// Cut off by the app quitting, not failed. It stays saved as starting, and goes on
		// at the app's next start.
		return
	}
	if errors.Is(failed, errStartPanicked) {
		// Its session may have been made by then.
		if _, err := e.store.GetSession(e.scheduleCtx, t.SessionID); err == nil {
			sid = t.SessionID
		}
	}
	_, err := e.changeQueue(func(q *config.Queue) error {
		i := slices.IndexFunc(q.Tasks, func(have config.Task) bool { return have.ID == t.ID && have.Starting })
		if i < 0 {
			return nil // taken off the queue meanwhile
		}
		// A task of an AFK run that ended meanwhile was stopped, not failed.
		if errors.Is(failed, errRunEnded) {
			q.Tasks = slices.Delete(q.Tasks, i, i+1)
			return nil
		}
		q.Tasks[i].Starting = false
		if failed != nil {
			q.Tasks[i].State, q.Tasks[i].SessionID, q.Tasks[i].Note = config.TaskFailed, sid, failed.Error()
		}
		return nil
	})
	if err != nil {
		// The task stays saved as starting: the next pass finds its session.
		log.Printf("engine: queue: recording a started task: %v", err)
	}
}

// taskState is what a started task's session says about it: running until a turn has
// ended with the session idle and none of its helpers unfinished (HRN-023), done then
// or once archived, failed in error unless a turn goes on.
func (e *Engine) taskState(ctx context.Context, sid string) string {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return config.TaskFailed
	}
	switch ses.Status {
	case session.StatusArchived:
		return config.TaskDone
	case session.StatusError:
		// The turn before failed: one that has begun since, or waits, is not judged by it.
		if e.turnRunning(sid) {
			return config.TaskRunning
		}
		return config.TaskFailed
	case session.StatusIdle:
		ended := false
		err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
			ended = ev.Type == event.TurnEnded
			return ended
		})
		// A turn queued or starting, as a helper's report is, is still to come. The
		// helpers are read first: a report is queued before they stop counting, so
		// the turn is seen running after (HRN-023).
		if err == nil && ended && !e.helpersPending(ctx, sid) && !e.turnRunning(sid) {
			return config.TaskDone
		}
	}
	return config.TaskRunning
}

// neverPrompted reports a session the app made for a prompt it then did not send: it was
// stopped in between. No turn runs in it and none ever began. Asked in that order, so a
// turn that ends meanwhile is found in the transcript.
func (e *Engine) neverPrompted(ctx context.Context, sid string) bool {
	if ses, err := e.store.GetSession(ctx, sid); err != nil || ses.Status != session.StatusIdle || e.turnRunning(sid) {
		return false
	}
	began := false
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		began = ev.Type == event.TurnStarted || ev.Type == event.TurnEnded
		return began
	})
	return err == nil && !began
}

// taskAgent names the agent a task's session would run, as account limits name it.
func (e *Engine) taskAgent(ctx context.Context, t config.Task) string {
	return e.limitSource(e.taskProfile(ctx, t).Harness)
}

// limitSource names a harness as account limits name it, "" for the built-in one, which
// has no account.
func (e *Engine) limitSource(harness string) string {
	if harness == "" || harness == "builtin" {
		return ""
	}
	if p, err := e.preset(harness); err == nil {
		return p.Name
	}
	return harness
}

// taskProfile is the profile a task's session will have, chosen as CreateSession
// chooses it: the task's, else the project's default, else the app's.
func (e *Engine) taskProfile(ctx context.Context, t config.Task) config.Profile {
	project := session.Project{Root: t.ProjectRoot}
	if p, err := e.store.ProjectByRoot(ctx, environment.Canonical(t.ProjectRoot)); err == nil {
		project = p
	}
	prof, err := e.profileFor(project, cmp.Or(t.ProfileID, project.DefaultProfileID, e.Config().Defaults.ProfileID))
	if err != nil {
		return config.Profile{ID: cmp.Or(t.ProfileID, config.DefaultProfileID)}
	}
	return prof
}

// weeklyHoldPercent is how full a weekly limit gets before the queue holds its
// agent's tasks. A weekly warning comes days before the reset, and holding from it
// would leave most of the week's allowance unused; a shorter window's warning holds
// at once, since its reset is hours away (SES-025).
const weeklyHoldPercent = 95

// waitsFor says, for the run its session is of, why a task of the queue waits; "" for one
// that does not.
func waitsFor(q config.Queue, t config.Task) string {
	switch {
	case t.State != config.TaskWaiting:
		return ""
	case q.Paused:
		return "starting sessions is paused in Settings → Workflows"
	}
	return cmp.Or(t.Note, "waiting for room: the sessions at once are in use")
}

// limitHold is why an agent's tasks wait: the limit holding them and its reset.
type limitHold struct {
	Label string
	Used  float64
	Until time.Time
}

// note says it in words for the queue and the AFK run.
func (h limitHold) note(agent string) string {
	return fmt.Sprintf("%s's %s is at %.0f %% until %s", agent, strings.ToLower(cmp.Or(h.Label, "limit")), h.Used, resetText(h.Until))
}

// weeklyLimit reports a limit window that runs for a week.
func weeklyLimit(p LimitPeriod) bool {
	return p.Window == "seven_day" || strings.Contains(strings.ToLower(p.Label), "week")
}

// holds reports whether a limit period holds its agent's tasks now: once refused,
// or at a warning, which for a weekly limit counts only from weeklyHoldPercent.
func (p LimitPeriod) holds(now time.Time) bool {
	switch {
	case !p.ResetsAt.After(now):
		return false
	case p.Refused > 0:
		return true
	case p.Warned == 0:
		return false
	case weeklyLimit(p):
		return p.Used >= weeklyHoldPercent
	}
	return true
}

// agentsAtLimit names the agents whose account limit holds their tasks, with the
// limit and when it resets (GUI-028). The one resetting last wins.
func (e *Engine) agentsAtLimit(ctx context.Context, now time.Time) map[string]limitHold {
	out := map[string]limitHold{}
	periods, err := e.limitPeriods(ctx, now)
	if err != nil {
		return out
	}
	for _, p := range periods {
		if !p.holds(now) {
			continue
		}
		if h, ok := out[p.Source]; !ok || p.ResetsAt.After(h.Until) {
			out[p.Source] = limitHold{Label: p.Label, Used: p.Used, Until: p.ResetsAt}
		}
	}
	return out
}

// limitNote says why a profile's tasks would wait for its agent's limit now, or "".
func (e *Engine) limitNote(ctx context.Context, root, profileID string) string {
	agent := e.taskAgent(ctx, config.Task{ProjectRoot: root, ProfileID: profileID})
	if h, ok := e.agentsAtLimit(ctx, time.Now())[agent]; ok && agent != "" {
		return h.note(agent)
	}
	return ""
}

// runPausedNote is why a paused run's tasks wait.
const runPausedNote = "the run is paused"

// errRunEnded says a task was not started since its AFK run ended first, as when the
// user stops the run while the task's session is being set up.
var errRunEnded = errors.New("The AFK run ended before this session started, so its prompt was not sent.")

// runGate says why a task may not send its prompt now: the AFK run it is of has ended,
// or nobody can say whether it has. A task of no run is always let through.
func (e *Engine) runGate(t config.Task) error {
	if t.RunID == "" {
		return nil
	}
	all, err := e.runs()
	if err != nil {
		return fmt.Errorf("The AFK run could not be read, so this session's prompt was not sent: %w", err)
	}
	if !all.Active(t.RunID) {
		return errRunEnded
	}
	return nil
}

// resumeStart readies a session the app made and was stopped before it prompted: the
// setup of a worktree of its own is run again unless it was done, since it may have been
// cut off half way. It returns the rules the session was given by then.
func (e *Engine) resumeStart(ctx context.Context, ses session.Session, ownWorktree bool) ([]permission.Rule, error) {
	evs, err := e.store.Events(ctx, ses.ID, 0)
	if err != nil {
		return nil, err
	}
	var rules []permission.Rule
	var setup event.WorktreeSetupData
	for _, ev := range evs {
		switch ev.Type {
		case event.WorktreeSetup:
			if err := json.Unmarshal(ev.Data, &setup); err != nil {
				return nil, err
			}
		case event.SessionRuleChanged:
			var c sessionRuleChange
			if err := json.Unmarshal(ev.Data, &c); err != nil {
				return nil, err
			}
			if !c.Removed {
				rules = append(rules, c.Rule)
			}
		}
	}
	e.setups.mu.Lock()
	known := e.setups.runs[ses.ID] != nil
	e.setups.mu.Unlock()
	if ownWorktree && ses.Worktree != "" && !known && setup.Status != "done" && setup.Status != "skipped" {
		e.startSetup(ses)
	}
	return rules, nil
}

// makeSession makes a task's session, one at a time in all projects: two made at once would
// be given the same ports, and git commands that change one repository can fail on each
// other's locks. What can take minutes, the setup of its worktree, comes after.
func (e *Engine) makeSession(ctx context.Context, t config.Task, req CreateSessionRequest) (session.Session, error) {
	defer e.KickRuns() // for a run whose own worktree could not be made meanwhile (runWorktree)
	e.making.Lock()
	defer e.making.Unlock()
	// It may have waited here long enough for the app to quit, or its run to end.
	if err := ctx.Err(); err != nil {
		return session.Session{}, err
	}
	if err := e.runGate(t); err != nil {
		return session.Session{}, err
	}
	return e.CreateSession(ctx, req)
}

// startTask starts a task's session, with the ID saved for it, and sends its prompt. A
// task whose AFK run ends meanwhile sends none: it is asked here before each step that
// takes long, and once more as the turn starts, when StopAFK can already stop the turn.
// The session of a task that waited to go on after a limit goes on instead.
func (e *Engine) startTask(ctx context.Context, t config.Task) (string, error) {
	if err := e.runGate(t); err != nil {
		return "", err
	}
	if !e.grantApproved(t.Approved, t.ProjectRoot, t.Mode, t.Allow) {
		return "", errGrantChanged
	}
	if t.GoOn {
		return t.SessionID, e.goOn(ctx, t)
	}
	req := CreateSessionRequest{Title: t.Title, ProjectRoot: t.ProjectRoot, ProfileID: t.ProfileID, Worktree: t.Worktree, Mode: t.Mode, EnvironmentID: t.EnvironmentID, Workflow: t.Workflow,
		doing: t.RunID != "", id: t.SessionID, worktreeFrom: t.WorktreeFrom}
	if t.RunID != "" {
		all, err := e.runs()
		if err != nil {
			return "", err
		}
		if i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == t.RunID }); i >= 0 {
			req.outside = all.Runs[i].Outside
		}
	}
	if t.ShareWorktreeOf != "" {
		anchor, err := e.store.GetSession(ctx, t.ShareWorktreeOf)
		if err != nil || anchor.Worktree == "" || !environment.IsDir(anchor.Worktree) {
			return "", errors.New("the worktree it was to share is gone")
		}
		req.shareWorktree, req.Worktree = &anchor, false
	}
	// The session made for it before the app stopped, which never got its prompt.
	ses, err := e.store.GetSession(ctx, t.SessionID)
	var given []permission.Rule
	switch {
	case err == nil:
		if given, err = e.resumeStart(ctx, ses, req.Worktree); err != nil {
			return ses.ID, err
		}
	case !errors.Is(err, store.ErrNotFound):
		return "", err
	default:
		if ses, err = e.makeSession(ctx, t, req); err != nil {
			return "", err
		}
	}
	e.SetTags(ctx, ses.ID, append([]string{QueuedTag}, t.Tags...))
	// What the user allowed for an AFK run's sessions when starting it (WFL-005).
	for _, r := range sessionRules(t.Allow) {
		if slices.ContainsFunc(given, func(g permission.Rule) bool { return sameRule(g, r) }) {
			continue
		}
		if err := e.AddSessionRule(ses.ID, r); err != nil {
			return ses.ID, err
		}
	}
	// A run's prompt quotes the backlog, which agents wrote: its @ words attach nothing.
	prompt := queued{text: t.Prompt, noMentions: t.RunID != "", gate: func() error { return e.runGate(t) }}
	if err := e.waitSetup(ctx, ses.ID); err == nil {
		// Its worktree is set up, which can take minutes. A run that ended in them starts
		// no agent, container or hook for the session (what a failed setup means, the
		// start says).
		if err := prompt.gate(); err != nil {
			e.stoppedBeforeStart(ses.ID, prompt, err.Error())
			return ses.ID, err
		}
	} else if ctx.Err() != nil {
		// The app quit while it waited.
		return ses.ID, err
	}
	// The model chosen for it, switched as the session's own model list would (WFL-010).
	// A model that cannot be had fails the task rather than run on a costlier one.
	if t.ModelOption != "" && t.Model != "" {
		if err := e.SetSessionOption(ctx, ses.ID, t.ModelOption, t.Model); err != nil {
			return ses.ID, fmt.Errorf("its model %s could not be chosen: %w", modelName(t.Model), err)
		}
	}
	if t.EffortOption != "" && t.Effort != "" {
		if err := e.SetSessionOption(ctx, ses.ID, t.EffortOption, t.Effort); err != nil {
			return ses.ID, fmt.Errorf("its effort %s could not be chosen: %w", t.Effort, err)
		}
	}
	note := "Started from the queue."
	if t.RunID != "" {
		note = "Started by an AFK run: it works on one issue unattended. Requests wait for you in Needs attention."
	}
	e.emit(ses.ID, event.Notice, event.NoticeData{Message: note})
	if _, err := e.enqueue(ctx, ses.ID, prompt); err != nil {
		return ses.ID, err
	}
	return ses.ID, nil
}
