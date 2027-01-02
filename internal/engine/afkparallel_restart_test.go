package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// A run of several issues at once that the app was stopped under (WFL-007): it goes
// on from what its record, the queue and git say. Nothing is started twice, since a
// step is saved before what it names is made, and what was done before a save of it
// was lost is found done.

// runTasks are the queue's tasks of a run whose title starts with prefix.
func runTasks(t *testing.T, e *Engine, run, prefix string) []config.Task {
	t.Helper()
	q, err := e.Queue()
	if err != nil {
		t.Fatal(err)
	}
	var out []config.Task
	for _, task := range q.Tasks {
		if task.RunID == run && strings.HasPrefix(task.Title, prefix) {
			out = append(out, task)
		}
	}
	return out
}

// mergeSessions are the sessions that merge an issue's branch.
func mergeSessions(t *testing.T, e *Engine) []session.Session {
	t.Helper()
	all, err := e.store.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(s session.Session) bool { return !slices.Contains(s.Tags, MergeTag) })
}

// WFL-007: steps saved as starting whose tasks were made, the save of them lost, find
// their tasks and run on; one whose task was never made is queued once.
func TestParallelRunStartingStepsAreQueuedOnce(t *testing.T) {
	t.Parallel()
	e, run := noLoopRun(t, "", nil)
	var lose atomic.Bool
	lose.Store(true)
	failSaves(e, func(all config.AFKRuns) bool {
		return lose.Load() && slices.ContainsFunc(all.Runs[0].Steps, func(s config.AFKStep) bool { return s.TaskID != "" })
	})
	e.moveQueue()
	cur := runNow(t, e, run.ID)
	if len(cur.Steps) != 2 || !cur.Steps[0].Starting || !cur.Steps[1].Starting || cur.Steps[0].TaskID != "" {
		t.Fatalf("steps = %+v", cur.Steps)
	}
	if n := len(runTasks(t, e, run.ID, "AFK ")); n != 2 {
		t.Fatalf("%d tasks were made", n)
	}
	lose.Store(false)
	e.moveQueue()
	e.moveQueue()
	cur = runNow(t, e, run.ID)
	if len(cur.Steps) != 2 || cur.Steps[0].Starting || cur.Steps[1].Starting || cur.Steps[0].TaskID == "" || cur.Steps[0].TaskID == cur.Steps[1].TaskID {
		t.Errorf("steps = %+v", cur.Steps)
	}
	if n := len(runTasks(t, e, run.ID, "AFK ")); n != 2 {
		t.Errorf("%d tasks after the steps found theirs", n)
	}
	// A step saved as starting whose task was never made.
	for _, task := range runTasks(t, e, run.ID, "AFK ") {
		e.RemoveTask(task.ID)
	}
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
		r.Steps = []config.AFKStep{{Issue: "001-store", Path: "backlog/issues/001-store.md", Title: "Store a draft", State: config.StepWorking, Starting: true, StartedAt: time.Now().UTC()}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	e.moveQueue()
	cur = runNow(t, e, run.ID)
	tasks := runTasks(t, e, run.ID, "AFK 001-store: ")
	if len(tasks) != 1 {
		t.Fatalf("%d tasks for the issue whose task was never made", len(tasks))
	}
	if s := cur.Step("001-store"); s == nil || s.Starting || s.TaskID != tasks[0].ID {
		t.Errorf("its step: %+v", s)
	}
}

// WFL-007: a fast-forward done before the save of it was lost is found done, with no
// session started for it; an archive whose save was lost is done again, also for the
// run's last issue, on whose tick the run ended.
func TestParallelRunFindsWhatWasDoneBeforeALostSave(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	lost := map[string]bool{}
	failSaves(e, func(all config.AFKRuns) bool {
		for _, s := range all.Runs[0].Steps {
			key := ""
			switch {
			case s.Archived:
				key = s.Issue + " archived"
			case s.State == config.StepQA && s.Merge == config.MergeFastForward:
				key = s.Issue + " forwarded"
			}
			if key != "" && !lost[key] {
				lost[key] = true
				return true
			}
		}
		return false
	})
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	// The last issue's archive comes on a tick after the run ended.
	deadline := time.Now().Add(time.Minute)
	for !runNow(t, e, run.ID).Steps[1].Archived {
		if time.Now().After(deadline) {
			t.Fatalf("the last issue was not archived: %+v", runNow(t, e, run.ID).Steps)
		}
		e.KickRuns()
		time.Sleep(20 * time.Millisecond)
	}
	e.afkMu.Lock()
	n := len(lost)
	e.afkMu.Unlock()
	if n != 4 {
		t.Fatalf("saves lost: %v", lost)
	}
	for _, s := range runNow(t, e, run.ID).Steps {
		ses, _ := e.store.GetSession(ctx, s.SessionID)
		if s.State != config.StepQA || s.Merge != config.MergeFastForward || s.MergeID != "" || !s.Archived || ses.Status != session.StatusArchived {
			t.Errorf("step %+v, its session %s", s, ses.Status)
		}
	}
	if all, _ := e.store.ListSessions(ctx); len(all) != 5 || len(mergeSessions(t, e)) != 0 {
		t.Errorf("%d sessions, %d of them merges", len(all), len(mergeSessions(t, e)))
	}
}

// WFL-007: a merge whose step cannot be saved is not started: a second merge session
// would be a second paid one. Once the save works there is one.
func TestParallelRunStartsNoMergeItCannotRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	var lost atomic.Int32
	failSaves(e, func(all config.AFKRuns) bool {
		if lost.Load() < 3 && slices.ContainsFunc(all.Runs[0].Steps, func(s config.AFKStep) bool { return s.State == config.StepMerging && s.MergeTask == "" }) {
			if n := len(runTasks(t, e, all.Runs[0].ID, "Merge ")); n != 0 {
				t.Errorf("%d merge tasks before the merge was recorded", n)
			}
			lost.Add(1)
			return true
		}
		return false
	})
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || lost.Load() != 3 {
		t.Fatalf("run = %+v, %d saves lost", run, lost.Load())
	}
	if n := len(mergeSessions(t, e)); n != 1 {
		t.Errorf("%d merge sessions", n)
	}
}

// WFL-007: the app is stopped while a merge session works. Started again, the run
// finds that session cut off and the issue not merged, starts one more merge
// session, and counts the merge from git; there is no third.
func TestParallelRunFinishesAMergeTheAppWasStoppedUnder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
	e, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			e.Close()
		}
	})
	e, root := afkProject(t, e)
	independent(t, root, "", "")
	// git merge is not allowed, so the merge session asks and waits: a merge under way.
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	// asked waits for a merge session other than not to ask, and returns its request
	// and session.
	asked := func(e *Engine, not string, move func()) (string, string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Minute)
		for {
			move()
			for _, p := range e.PendingPermissions() {
				if ses, err := e.store.GetSession(ctx, p.SessionID); err == nil && slices.Contains(ses.Tags, MergeTag) && ses.ID != not {
					return p.ID, ses.ID
				}
				t.Fatalf("another session asked: %+v", p)
			}
			if time.Now().After(deadline) {
				t.Fatalf("no merge session asked: %+v", runNow(t, e, run.ID))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	_, first := asked(e, "", e.KickRuns)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true

	// Started again, with no schedule loop, so the scripted provider is there before
	// anything moves.
	e2, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e2.Close() })
	withScript(e2, "s")
	request, second := asked(e2, first, e2.moveQueue)
	// It may ask before its start is recorded, and its step names it after that.
	until(t, "the step to name the second merge session", func() bool {
		e2.moveQueue()
		return slices.ContainsFunc(runNow(t, e2, run.ID).Steps, func(s config.AFKStep) bool { return s.MergeID == second })
	})
	cur := runNow(t, e2, run.ID)
	var merging *config.AFKStep
	for i := range cur.Steps {
		if cur.Steps[i].State == config.StepMerging {
			merging = &cur.Steps[i]
		}
	}
	if merging == nil || !merging.MergeRetried || merging.MergeID != second || !strings.Contains(merging.Note, "cut off") {
		t.Fatalf("steps = %+v", cur.Steps)
	}
	if ses, _ := e2.store.GetSession(ctx, second); !strings.HasPrefix(ses.Title, "Merge "+merging.Issue+" again: ") {
		t.Errorf("the second merge session is %q", ses.Title)
	}
	if err := e2.Decide(DecideRequest{RequestID: request, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		e2.moveQueue()
		if cur = runNow(t, e2, run.ID); !cur.Active() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run is still %s: %+v", cur.State, cur)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cur.State != config.RunFinished {
		t.Fatalf("run = %+v", cur)
	}
	for _, s := range cur.Steps {
		if s.State != config.StepQA {
			t.Errorf("step %+v", s)
		}
		if s.Issue == merging.Issue && (s.Merge != config.MergeSession || s.MergeID != second) {
			t.Errorf("the merged step %+v", s)
		}
		if !exists(filepath.Join(cur.Worktree, "work", s.Issue+".txt")) {
			t.Errorf("%s's work is not in the run's worktree", s.Issue)
		}
	}
	if n := len(mergeSessions(t, e2)); n != 2 {
		t.Errorf("%d merge sessions, want the one cut off and the one that finished", n)
	}
}

// WFL-007: the run's worktree is left with a merge in progress, a conflict in it, and
// the merge session that began it was cut off. The run starts one merge session, once,
// which finishes that merge; a second merge cut off is a failed merge.
func TestParallelRunFinishesAMergeLeftInProgress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, run := noLoopRun(t, scripted.ShareMarker, afkAllowMerge)
	e.moveQueue()
	cur := runNow(t, e, run.ID)
	root := cur.ProjectRoot
	for _, task := range runTasks(t, e, run.ID, "AFK ") {
		e.RemoveTask(task.ID)
	}
	// The run's branch and an issue's branch each change work/shared.txt, and a merge
	// of the issue's branch is begun in the run's worktree and left at its conflict.
	const branch = "freeloop/issue-002"
	gitIn(t, root, "branch", branch, "refs/heads/"+cur.Branch)
	write := func(dir, text, msg string) {
		os.MkdirAll(filepath.Join(dir, "work"), 0o755)
		if err := os.WriteFile(filepath.Join(dir, "work", "shared.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", "-A")
		gitIn(t, dir, "commit", "-q", "-m", msg)
	}
	write(cur.Worktree, "Kept by the run.\n", "on the run's branch")
	other := filepath.Join(t.TempDir(), "issue")
	gitIn(t, root, "worktree", "add", "-q", other, branch)
	write(other, "Kept by 002-search.\n", "002-search: done")
	gitIn(t, root, "worktree", "remove", other)
	begun := exec.Command("git", "merge", "--no-edit", branch)
	begun.Dir = cur.Worktree
	if out, err := begun.CombinedOutput(); err == nil {
		t.Fatalf("the merge did not conflict:\n%s", out)
	}
	if _, ok := git(ctx, mustEnv(t, e, cur.Worktree), "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); !ok {
		t.Fatal("no merge is in progress")
	}
	// The merge session that began it: its turn was stopped, and its task is done.
	old, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Merge 002-search: Search drafts", ProjectRoot: root, ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(old.ID, event.TurnEnded, event.TurnEndedData{StopReason: string(harness.StopCancelled)})
	if _, err := e.changeQueue(func(q *config.Queue) error {
		q.Tasks = append(q.Tasks, config.Task{ID: "task_old", Title: "Merge 002-search: Search drafts", RunID: run.ID, State: config.TaskDone, SessionID: old.ID})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
		r.MaxIssues = 1
		r.Steps = []config.AFKStep{{Issue: "002-search", Path: "backlog/issues/002-search.md", Title: "Search drafts", State: config.StepMerging, Branch: branch,
			SessionID: "ses_issue", MergeTask: "task_old", MergeID: old.ID, StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC()}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	e.moveQueue()
	again := runTasks(t, e, run.ID, "Merge 002-search again: ")
	step := runNow(t, e, run.ID).Steps[0]
	if len(again) != 1 || step.State != config.StepMerging || !step.MergeRetried || step.Starting || step.MergeTask != again[0].ID {
		t.Fatalf("%d merge tasks; step %+v", len(again), step)
	}
	// Resumed, that session finishes the merge begun before.
	if _, err := e.SetQueue(false, 0); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		e.moveQueue()
		if step = runNow(t, e, run.ID).Steps[0]; step.State != config.StepMerging {
			break
		}
		if len(e.PendingPermissions()) > 0 {
			t.Fatalf("the merge session asked: %+v", e.PendingPermissions()[0])
		}
		if time.Now().After(deadline) {
			t.Fatalf("still merging: %+v", step)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if step.State != config.StepQA || step.Merge != config.MergeSession || step.MergeID == old.ID || step.MergeID == "" {
		t.Fatalf("step %+v", step)
	}
	if _, ok := git(ctx, mustEnv(t, e, cur.Worktree), "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); ok {
		t.Error("the merge is still in progress")
	}
	if b, _ := os.ReadFile(filepath.Join(cur.Worktree, "work", "shared.txt")); string(b) != "Merged by a merge session.\n" {
		t.Errorf("the file both changed: %q", b)
	}
	if n := len(mergeSessions(t, e)); n != 1 {
		t.Errorf("%d merge sessions started by the run", n)
	}

	// A second merge session cut off is a failed merge: there is no third.
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
		if !r.Active() {
			r.State, r.Reason = config.RunRunning, ""
		}
		r.Steps[0].State, r.Steps[0].Branch, r.Steps[0].MergeTask, r.Steps[0].MergeID = config.StepMerging, "freeloop/gone", "task_old", old.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	e.moveQueue()
	end := runNow(t, e, run.ID)
	if end.State != config.RunStopped || end.Steps[0].State != config.StepFailed || len(runTasks(t, e, run.ID, "Merge ")) != 2 {
		t.Errorf("run = %+v, %d merge tasks", end, len(runTasks(t, e, run.ID, "Merge ")))
	}
}

// WFL-005, WFL-007: a tick that cannot read the run's project, as one still going
// while the app closes cannot, leaves the run as it is; only a project that is not
// there stops it.
func TestRunIsNotStoppedByATickWhileTheAppCloses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, atOnce := range []int{1, 2} {
		dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
		e, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1, ScheduleInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		e, root := afkProject(t, e)
		independent(t, root, "", "")
		run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, AtOnce: atOnce})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		e.runAFK(ctx, time.Now())
		if got := runNow(t, e, run.ID); got.State != config.RunRunning {
			t.Errorf("at once %d: state %q, reason %q", atOnce, got.State, got.Reason)
		}
	}
}
