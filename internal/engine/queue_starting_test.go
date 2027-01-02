package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// failQueueSaves makes the engine's saves of the queue fail while fail says so.
func failQueueSaves(e *Engine, fail func(q config.Queue) bool) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	e.queueSave = func(dir string, q config.Queue) error {
		if fail(q) {
			return errors.New("disk full")
		}
		return config.SaveQueue(dir, q)
	}
}

// started says a save records a task's start: running, and no longer starting.
func started(q config.Queue) bool {
	for _, t := range q.Tasks {
		if t.State == config.TaskRunning && !t.Starting {
			return true
		}
	}
	return false
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func sessionCount(t *testing.T, e *Engine) int {
	t.Helper()
	list, err := e.store.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// SES-025: a task is saved as starting, with its session's ID, before the session starts,
// and the session starts outside queueMu.
func TestQueueTaskIsSavedAsStartingFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	if _, err := e.AddTask(config.Task{Prompt: "first", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	var seen int32
	e.taskStarting = func(task config.Task) {
		atomic.AddInt32(&seen, 1)
		if !e.queueMu.TryLock() {
			t.Error("queueMu is held while a session starts")
		} else {
			e.queueMu.Unlock()
		}
		q, err := config.LoadQueue(e.dataDir)
		if err != nil || len(q.Tasks) != 1 || !q.Tasks[0].Starting || q.Tasks[0].State != config.TaskRunning || q.Tasks[0].SessionID == "" {
			t.Errorf("saved before the start: %+v, %v", q.Tasks, err)
		}
		if n := sessionCount(t, e); n != 0 {
			t.Errorf("%d sessions before the start", n)
		}
	}
	e.runQueue(ctx, time.Now())
	startsOver(e)
	if atomic.LoadInt32(&seen) != 1 {
		t.Fatalf("started %d tasks", seen)
	}
	q, _ := e.Queue()
	if q.Tasks[0].State != config.TaskRunning || q.Tasks[0].Starting {
		t.Errorf("after the start: %+v", q.Tasks[0])
	}
	if _, err := e.store.GetSession(ctx, q.Tasks[0].SessionID); err != nil {
		t.Errorf("the task's session is not the one it saved: %v", err)
	}
}

// SES-025: a save that fails after a task's session started does not start it again on
// the next check, which finds the session and records it.
func TestQueueTaskStartsOnceWhenTheSaveAfterFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	if _, err := e.AddTask(config.Task{Prompt: "first", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	var failed int32
	failQueueSaves(e, func(q config.Queue) bool {
		return started(q) && atomic.CompareAndSwapInt32(&failed, 0, 1)
	})
	e.runQueue(ctx, time.Now())
	startsOver(e)
	if atomic.LoadInt32(&failed) != 1 {
		t.Fatal("no save of the start failed")
	}
	e.runQueue(ctx, time.Now())
	e.runQueue(ctx, time.Now())
	startsOver(e)
	if n := sessionCount(t, e); n != 1 {
		t.Fatalf("%d sessions for one task", n)
	}
	list, _ := e.store.ListSessions(ctx)
	q, _ := e.Queue()
	if q.Tasks[0].SessionID != list[0].ID || q.Tasks[0].Starting || q.Tasks[0].State == config.TaskWaiting {
		t.Errorf("task = %+v, session %s", q.Tasks[0], list[0].ID)
	}
}

// SES-025: the app stopping between a task's start and the save of it leaves one session:
// the next start of the app finds it. A task saved as starting whose session was never
// made waits again, and starts once.
func TestQueueTaskStartedBeforeACrash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	root := t.TempDir()
	e := openQueueEngine(t, dir)
	if _, err := e.AddTask(config.Task{Prompt: "first", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	ch, unsub := e.Subscribe()
	// The save after the start is what the crash cuts off.
	failQueueSaves(e, started)
	e.runQueue(ctx, time.Now())
	startsOver(e)
	list, _ := e.store.ListSessions(ctx)
	if len(list) != 1 {
		t.Fatalf("%d sessions", len(list))
	}
	sid := list[0].ID
	waitIdle(t, e, ch, sid)
	unsub()
	// A crash: nothing is closed; a new engine opens the folder.
	e.mu.Lock()
	e.runtimes = map[string]*runtime{}
	e.mu.Unlock()
	e.bus.close()
	e.store.Close()

	e = openQueueEngine(t, dir)
	t.Cleanup(func() { e.Close() })
	e.runQueue(ctx, time.Now())
	e.runQueue(ctx, time.Now())
	startsOver(e)
	if n := sessionCount(t, e); n != 1 {
		t.Fatalf("%d sessions after the crash, want 1", n)
	}
	q, _ := e.Queue()
	if q.Tasks[0].SessionID != sid || q.Tasks[0].Starting || q.Tasks[0].State == config.TaskWaiting {
		t.Errorf("task = %+v", q.Tasks[0])
	}

	// Saved as starting, and the app stopped before the session was made.
	q.Tasks = append(q.Tasks, config.Task{ID: "task_2", Title: "second", Prompt: "second", ProjectRoot: root, ProfileID: "main",
		State: config.TaskRunning, Starting: true, SessionID: session.NewID(time.Now())})
	if err := config.SaveQueue(dir, q); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	e.runQueue(ctx, time.Now())
	startsOver(e)
	if n := sessionCount(t, e); n != 2 {
		t.Fatalf("%d sessions, want 2", n)
	}
	q, _ = e.Queue()
	if t2 := q.Tasks[1]; t2.Starting || t2.State == config.TaskWaiting {
		t.Errorf("second task = %+v", t2)
	} else if _, err := e.store.GetSession(ctx, t2.SessionID); err != nil {
		t.Errorf("the second task's session: %v", err)
	}
}

// SES-025: a queue.json the released beta wrote, which knows nothing of starting, loads
// and moves on as before.
func TestQueueFromTheBetaLoads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "earlier", ProjectRoot: root, ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	beta := `{
  "paused": false,
  "limit": 2,
  "tasks": [
    {"id": "task_1", "title": "earlier", "prompt": "earlier", "projectRoot": ` + quoteJSON(root) + `, "profileId": "main", "worktree": false,
     "state": "running", "addedAt": "2026-11-20T10:00:00Z", "sessionId": "` + ses.ID + `", "startedAt": "2026-11-20T10:00:01Z"},
    {"id": "task_2", "title": "next", "prompt": "next", "projectRoot": ` + quoteJSON(root) + `, "profileId": "main", "worktree": false,
     "state": "waiting", "addedAt": "2026-11-20T10:00:00Z", "startedAt": "0001-01-01T00:00:00Z"}
  ]
}`
	if err := os.WriteFile(filepath.Join(e.dataDir, config.QueueFile), []byte(beta), 0o600); err != nil {
		t.Fatal(err)
	}
	q, err := e.Queue()
	if err != nil || len(q.Tasks) != 2 || q.Tasks[0].Starting {
		t.Fatalf("queue = %+v, %v", q, err)
	}
	e.runQueue(ctx, time.Now())
	startsOver(e)
	q, _ = e.Queue()
	if q.Tasks[0].SessionID != ses.ID || q.Tasks[0].State != config.TaskRunning || q.Tasks[1].State != config.TaskRunning || q.Tasks[1].Starting {
		t.Errorf("after a check: %+v", q.Tasks)
	}
	if n := sessionCount(t, e); n != 2 {
		t.Errorf("%d sessions, want the earlier one and the next task's", n)
	}
}

// SES-025: a task whose start takes long keeps its own place in the queue, which counts, and
// nobody else's: the passes meanwhile start beside it what there is room for. It is started
// once, however many of them come.
func TestASlowStartLeavesTheOtherTasksRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for limit, others := range map[int]string{1: config.TaskWaiting, 2: config.TaskDone} {
		t.Run(fmt.Sprintf("limit %d", limit), func(t *testing.T) {
			t.Parallel()
			e, root := queueEngine(t)
			gate := make(chan struct{})
			open := sync.OnceFunc(func() { close(gate) })
			t.Cleanup(open) // before the engine closes, which waits for the start
			var mu sync.Mutex
			begun := map[string]int{}
			e.taskStarting = func(task config.Task) {
				mu.Lock()
				begun[task.Prompt]++
				mu.Unlock()
				if task.Prompt == "slow" {
					<-gate
				}
			}
			if _, err := e.SetQueue(false, limit); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{"slow", "second", "third"} {
				if _, err := e.AddTask(config.Task{Prompt: p, ProjectRoot: root, ProfileID: "main"}); err != nil {
					t.Fatal(err)
				}
			}
			// pass is one pass over the queue, and the tasks after it.
			pass := func() []config.Task {
				t.Helper()
				e.runQueue(ctx, time.Now())
				q, err := e.Queue()
				if err != nil {
					t.Fatal(err)
				}
				running := 0
				for _, task := range q.Tasks {
					if task.State == config.TaskRunning {
						running++
					}
				}
				if running > limit {
					t.Fatalf("%d tasks run at once: %+v", running, q.Tasks)
				}
				return q.Tasks
			}
			for range 5 {
				pass()
			}
			until(t, "the other tasks to be "+others, func() bool {
				tasks := pass()
				return tasks[1].State == others && tasks[2].State == others
			})
			slow := pass()[0]
			if slow.State != config.TaskRunning || !slow.Starting || slow.SessionID == "" {
				t.Fatalf("while it is being started the task is %+v", slow)
			}
			open()
			until(t, "every task to be done", func() bool {
				return !slices.ContainsFunc(pass(), func(task config.Task) bool { return task.State != config.TaskDone })
			})
			startsOver(e)
			for _, task := range pass() {
				if begun[task.Prompt] != 1 || prompts(t, e, task.SessionID) != 1 {
					t.Errorf("%q was started %d times, and its session got %d prompts", task.Prompt, begun[task.Prompt], prompts(t, e, task.SessionID))
				}
			}
			if n := sessionCount(t, e); n != 3 {
				t.Errorf("%d sessions for three tasks", n)
			}
			if now := pass()[0]; now.SessionID != slow.SessionID {
				t.Errorf("the slow task's session is %s, and was to be %s", now.SessionID, slow.SessionID)
			}
		})
	}
}

// NFR-REL-007, SES-025: a bug in the start of a task fails that task, which names the session
// it had by then. It neither takes the app down, nor leaves the task starting, nor holds up
// the next one.
func TestAPanicInATasksStartFailsThatTask(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, made := range map[string]bool{"before its session is made": false, "after its session is made": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, root := queueEngine(t)
			e.taskStarting = func(task config.Task) {
				if task.Prompt != "bug" {
					return
				}
				if made {
					if _, err := e.CreateSession(ctx, CreateSessionRequest{Title: "bug", ProjectRoot: root, ProfileID: "main", id: task.SessionID}); err != nil {
						t.Error(err)
					}
				}
				panic("a bug")
			}
			// One at a time, so the next starts once the first is over.
			if _, err := e.SetQueue(false, 1); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{"bug", "next"} {
				if _, err := e.AddTask(config.Task{Prompt: p, ProjectRoot: root, ProfileID: "main"}); err != nil {
					t.Fatal(err)
				}
			}
			e.runQueue(ctx, time.Now())
			startsOver(e)
			select {
			case <-e.afkKick:
			default:
				t.Error("the end of a start does not wake the schedule loop")
			}
			q, _ := e.Queue()
			if task := q.Tasks[0]; task.State != config.TaskFailed || task.Starting || task.Note != errStartPanicked.Error() || (task.SessionID != "") != made {
				t.Errorf("the task is %+v", task)
			}
			until(t, "the next task to be done", func() bool {
				e.runQueue(ctx, time.Now())
				q, _ := e.Queue()
				return q.Tasks[1].State == config.TaskDone
			})
		})
	}
}

// SES-025: quitting ends the starts that go on, waits for them and begins no other. A task
// whose worktree was being set up has not failed by that: the app's next start goes on with
// it, in the session it had, as after a crash.
func TestATaskCutOffByQuittingGoesOnAtTheNextStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, root := t.TempDir(), gitRepo(t)
	e := openQueueEngine(t, dir)
	quit := sync.OnceValue(e.Close)
	t.Cleanup(func() { quit() })
	p, err := e.SetProjectTrust(ctx, root, true)
	if err != nil {
		t.Fatal(err)
	}
	// The first setup would go on for two minutes; the one after it is over at once.
	began, ended := filepath.Join(t.TempDir(), "began"), filepath.Join(t.TempDir(), "ended")
	setup := "test -e " + shPath(began) + " && exit 0; echo x > " + shPath(began) + "; sleep 120; echo x > " + shPath(ended)
	if err := e.SetProjectScripts(ctx, p.ID, config.WorktreeScripts{Setup: setup}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddTask(config.Task{Prompt: "first", ProjectRoot: root, ProfileID: "main", Worktree: true}); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	until(t, "the setup to begin", func() bool { return exists(began) })
	if err := quit(); err != nil {
		t.Fatal(err)
	}
	if exists(ended) {
		t.Error("quitting waited for the setup")
	}
	// Nor does a pass that was going on as the app quit begin one.
	var begun atomic.Bool
	e.taskStarting = func(config.Task) { begun.Store(true) }
	if _, err := e.AddTask(config.Task{Prompt: "second", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	startsOver(e)
	if begun.Load() {
		t.Error("a task was started after the app quit")
	}
	was, err := config.LoadQueue(dir)
	if err != nil || len(was.Tasks) != 2 {
		t.Fatalf("queue = %+v, %v", was, err)
	}
	for _, task := range was.Tasks {
		if task.State != config.TaskRunning || !task.Starting || task.SessionID == "" || task.Note != "" {
			t.Errorf("after the app quit a task is %+v", task)
		}
	}

	e2 := openQueueEngine(t, dir)
	t.Cleanup(func() { e2.Close() })
	var tasks []config.Task
	until(t, "both tasks to be done", func() bool {
		e2.runQueue(ctx, time.Now())
		q, _ := e2.Queue()
		tasks = q.Tasks
		return tasks[0].State == config.TaskDone && tasks[1].State == config.TaskDone
	})
	if tasks[0].SessionID != was.Tasks[0].SessionID {
		t.Errorf("the task went on in %s, and had %s", tasks[0].SessionID, was.Tasks[0].SessionID)
	}
	for _, task := range tasks {
		if n, said := prompts(t, e2, task.SessionID), len(notices(t, e2, task.SessionID, "Started from the queue.")); n != 1 || said != 1 {
			t.Errorf("the session of %q got %d prompts, and says %d times that it was started", task.Prompt, n, said)
		}
	}
	if n := sessionCount(t, e2); n != 2 {
		t.Errorf("%d sessions for two tasks", n)
	}
}

// SES-025, SES-016: tasks started at once, in one repository and in another, each get a
// worktree and ports of their own, and git's locks fail none of them.
func TestTasksStartedAtOnceGetTheirOwnWorktreesAndPorts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	if _, err := e.SetQueue(false, 8); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		root := gitRepo(t)
		// Each new branch is then written into the repository's config, whose lock git does
		// not wait for.
		gitIn(t, root, "config", "branch.autoSetupMerge", "always")
		if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
			t.Fatal(err)
		}
		for i := range 4 {
			if _, err := e.AddTask(config.Task{Prompt: fmt.Sprintf("task %d", i), ProjectRoot: root, ProfileID: "main", Worktree: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.runQueue(ctx, time.Now())
	startsOver(e)
	q, _ := e.Queue()
	worktrees, ports := map[string]bool{}, map[int]bool{}
	for _, task := range q.Tasks {
		ses, err := e.store.GetSession(ctx, task.SessionID)
		if err != nil || task.State != config.TaskRunning || task.Starting {
			t.Errorf("the task %+v, its session: %v", task, err)
			continue
		}
		worktrees[ses.Worktree], ports[ses.PortBase] = true, true
	}
	if len(worktrees) != 8 || worktrees[""] || len(ports) != 8 || ports[0] {
		t.Errorf("eight tasks work in %v on ports %v", worktrees, ports)
	}
}

// SES-025: a task taken off the queue while its session starts stays off it.
func TestATaskRemovedWhileItStartsStaysOffTheQueue(t *testing.T) {
	t.Parallel()
	e, root := queueEngine(t)
	if _, err := e.AddTask(config.Task{Prompt: "first", ProjectRoot: root, ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	e.taskStarting = func(task config.Task) {
		if _, err := e.RemoveTask(task.ID); err != nil {
			t.Error(err)
		}
	}
	e.runQueue(context.Background(), time.Now())
	startsOver(e)
	if q, _ := e.Queue(); len(q.Tasks) != 0 {
		t.Errorf("the queue has %+v", q.Tasks)
	}
}
