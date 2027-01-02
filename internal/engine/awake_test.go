package engine

import (
	"context"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// WFL-005, OQ-071: a run that goes on without the user keeps the computer awake. Not one that
// is paused or over, or waits for the user alone, for a budget, or for a limit far off.
func TestWhichRunsGoOnWithoutTheUser(t *testing.T) {
	t.Parallel()
	const (
		works = session.StatusRunning
		asks  = session.StatusWaitingPermission
		over  = session.StatusIdle
	)
	now := time.Now()
	limit := func(in time.Duration) config.Task {
		return config.Task{State: config.TaskWaiting, Note: "its agent's limit", Until: now.Add(in)}
	}
	// A step's session is in a status, unless empty, and its task, if it has one, waits.
	type step struct {
		state   string
		session session.Status
		task    *config.Task
	}
	ptr := func(t config.Task) *config.Task { return &t }
	for _, c := range []struct {
		name   string
		run    string
		steps  []step
		paused bool
		// The other tasks at work on the queue, by their sessions' status.
		others []session.Status
		// One more is being started, and its session is not there yet.
		starting bool
		want     bool
	}{
		{name: "an issue is worked on", steps: []step{{config.StepWorking, works, nil}}, want: true},
		{name: "a review", steps: []step{{config.StepQA, over, nil}, {config.StepReviewing, works, nil}}, want: true},
		{name: "a merge", steps: []step{{config.StepMerging, works, nil}}, want: true},
		{name: "its session asks", steps: []step{{config.StepWorking, asks, nil}}},
		{name: "its review asks", steps: []step{{config.StepReviewing, asks, nil}}},
		{name: "a merge asks, and the next waits for it", steps: []step{{config.StepMerging, asks, nil}, {config.StepToMerge, over, nil}}},
		{name: "one asks and one works", steps: []step{{config.StepWorking, asks, nil}, {config.StepWorking, works, nil}}, want: true},
		{name: "reviewed, about to be merged", steps: []step{{config.StepToMerge, over, nil}}, want: true},
		{name: "a turn is over, about to be followed", steps: []step{{config.StepWorking, over, nil}}, want: true},
		{name: "between two issues", steps: []step{{config.StepQA, over, nil}}, want: true},
		{name: "before the first issue", want: true},
		{name: "a limit within six hours", steps: []step{{config.StepWorking, "", ptr(limit(6*time.Hour - time.Minute))}}, want: true},
		{name: "a limit, half way through", steps: []step{{config.StepWorking, over, ptr(limit(time.Hour))}}, want: true},
		{name: "a limit, half way through a review", steps: []step{{config.StepReviewing, over, ptr(limit(time.Hour))}}, want: true},
		{name: "a limit, half way through a merge", steps: []step{{config.StepMerging, over, ptr(limit(time.Hour))}}, want: true},
		{name: "a limit days away", steps: []step{{config.StepWorking, "", ptr(limit(50 * time.Hour))}}},
		{name: "a limit days away, and one works", steps: []step{{config.StepWorking, "", ptr(limit(50 * time.Hour))}, {config.StepWorking, works, nil}}, want: true},
		{name: "a budget", steps: []step{{config.StepWorking, "", &config.Task{State: config.TaskWaiting, Note: "a budget"}}}},
		{name: "room, which one at work has", steps: []step{{config.StepWorking, "", &config.Task{State: config.TaskWaiting}}}, others: []session.Status{asks, works}, want: true},
		{name: "room, which one that asks has", steps: []step{{config.StepWorking, "", &config.Task{State: config.TaskWaiting}}}, others: []session.Status{asks}},
		{name: "room, which one being started has", steps: []step{{config.StepWorking, "", &config.Task{State: config.TaskWaiting}}}, others: []session.Status{asks}, starting: true, want: true},
		{name: "the queue is paused", steps: []step{{config.StepWorking, "", ptr(limit(time.Hour))}}, paused: true},
		{name: "the queue is paused, and one works", steps: []step{{config.StepWorking, works, nil}}, paused: true, want: true},
		{name: "the run is paused", run: config.RunPaused, steps: []step{{config.StepWorking, "", ptr(limit(time.Hour))}}},
		{name: "the run finished", run: config.RunFinished, steps: []step{{config.StepQA, over, nil}}},
		{name: "the run was stopped", run: config.RunStopped, steps: []step{{config.StepFailed, over, nil}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, root := queueEngine(t)
			in := func(status session.Status) string {
				ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", ProjectRoot: root, HarnessID: "builtin", ProviderID: "s", Model: "m", ProfileID: "main"})
				if err != nil {
					t.Fatal(err)
				}
				e.emit(ses.ID, event.SessionStatus, event.SessionStatusData{Status: string(status)})
				return ses.ID
			}
			run := config.AFKRun{ID: "run", State: config.RunRunning, AtOnce: 2}
			if c.run != "" {
				run.State = c.run
			}
			q := config.Queue{Paused: c.paused}
			for i, s := range c.steps {
				step := config.AFKStep{Issue: string(rune('a' + i)), State: s.state}
				sid := ""
				if s.session != "" {
					sid = in(s.session)
				}
				task := config.Task{State: config.TaskRunning}
				if s.task != nil {
					task = *s.task
				}
				task.ID, task.RunID, task.SessionID = "task-"+step.Issue, run.ID, sid
				step.SessionID, step.TaskID = sid, task.ID
				switch s.state {
				case config.StepReviewing:
					// The issue's own task is long done; a review has one only to go on (goOnLater).
					step.SessionID, step.ReviewID, step.TaskID = in(over), sid, "done"
				case config.StepMerging:
					step.SessionID, step.MergeID, step.TaskID, step.MergeTask = in(over), sid, "done", task.ID
				}
				run.Steps, q.Tasks = append(run.Steps, step), append(q.Tasks, task)
			}
			for _, status := range c.others {
				q.Tasks = append(q.Tasks, config.Task{ID: "other-" + string(status), State: config.TaskRunning, SessionID: in(status)})
			}
			if c.starting {
				q.Tasks = append(q.Tasks, config.Task{ID: "starting", State: config.TaskRunning, Starting: true, SessionID: session.NewID(now)})
			}
			if err := e.saveRuns(config.AFKRuns{Runs: []config.AFKRun{run}}); err != nil {
				t.Fatal(err)
			}
			if err := config.SaveQueue(e.dataDir, q); err != nil {
				t.Fatal(err)
			}
			if got := e.runGoesOn(ctx, now); got != c.want {
				t.Errorf("the run goes on without the user: %v, want %v", got, c.want)
			}
		})
	}
}
