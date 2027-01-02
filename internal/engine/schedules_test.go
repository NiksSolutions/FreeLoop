package engine

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// A due schedule starts one tagged session with its prompt, records the
// run, and does not run again until its next time (SES-012).
func TestSchedules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	root := t.TempDir()
	if _, err := e.SaveSchedule(config.Schedule{Name: "Nightly", Prompt: "check", ProjectRoot: root, Repeat: config.RepeatDaily, At: "09:00", Mode: "bypass"}); err == nil {
		t.Error("a bypass schedule was saved")
	}
	s, err := e.SaveSchedule(config.Schedule{Name: " Nightly ", Prompt: "check the build", ProjectRoot: root, ProviderID: DemoProviderID, Repeat: config.RepeatDaily, At: time.Now().Add(12 * time.Hour).Format("15:04"), Mode: "ask", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.ID == "" || s.Name != "Nightly" {
		t.Fatalf("saved = %+v", s)
	}

	e.runDue(ctx, s.CreatedAt.Add(time.Minute))
	if n := len(scheduledSessions(t, e)); n != 0 {
		t.Fatalf("ran before its time: %d sessions", n)
	}
	later := s.CreatedAt.Add(25 * time.Hour)
	e.runDue(ctx, later)
	e.runDue(ctx, later.Add(time.Minute))
	got := scheduledSessions(t, e)
	if len(got) != 1 {
		t.Fatalf("sessions after the run = %d", len(got))
	}
	// The turn writes the prompt from its own goroutine.
	var prompt, notice bool
	for deadline := time.Now().Add(testWait); !prompt && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		evs, _ := e.Events(ctx, got[0], 0, 0)
		for _, ev := range evs {
			prompt = prompt || ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), "check the build")
			notice = notice || ev.Type == event.Notice && strings.Contains(string(ev.Data), `the schedule \"Nightly\"`)
		}
	}
	if !prompt || !notice {
		t.Errorf("prompt %v, notice %v", prompt, notice)
	}
	list, _ := e.Schedules()
	if len(list) != 1 || list[0].LastSession != got[0] || !list[0].LastRun.Equal(later.UTC()) || list[0].LastError != "" {
		t.Errorf("recorded = %+v", list)
	}

	// Run now works while the schedule is off; a missing folder is an
	// error recorded on it.
	s.Enabled = false
	e.SaveSchedule(s)
	if sid, err := e.RunSchedule(ctx, s.ID); err != nil || sid == "" {
		t.Errorf("run now = %q, %v", sid, err)
	}
	s.ProjectRoot = root + "/gone"
	e.SaveSchedule(s)
	if _, err := e.RunSchedule(ctx, s.ID); err == nil {
		t.Error("ran in a missing folder")
	}
	if list, _ := e.Schedules(); list[0].LastError == "" {
		t.Error("the failure was not recorded")
	}
	if err := e.DeleteSchedule(s.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.Schedules(); len(list) != 0 {
		t.Errorf("after delete: %+v", list)
	}
}

// SES-012, SES-025: a schedule runs on time while a task of the queue is being started, which
// can take minutes: the loop that looks for both does not wait for the start.
func TestSchedulesRunWhileATaskIsBeingStarted(t *testing.T) {
	t.Parallel()
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1, ScheduleInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	open := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(func() {
		open()
		e.Close()
	})
	withScript(e, "s") // a reply to each prompt
	if err := e.SaveProfileYAML("main", "name: Main\nprovider: s\nmodel: m\n"); err != nil {
		t.Fatal(err)
	}
	var begun atomic.Bool
	e.taskStarting = func(config.Task) {
		begun.Store(true)
		<-gate
	}
	if _, err := e.AddTask(config.Task{Prompt: "slow", ProjectRoot: t.TempDir(), ProfileID: "main"}); err != nil {
		t.Fatal(err)
	}
	until(t, "the task's start to begin", begun.Load)

	if _, err := e.SaveSchedule(config.Schedule{Name: "Nightly", Prompt: "check the build", ProjectRoot: t.TempDir(), ProfileID: "main", Repeat: config.RepeatDaily, At: "09:00", Mode: "ask", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// As if it was made two days ago, and so due.
	e.schedules.Lock()
	list, err := config.LoadSchedules(e.dataDir)
	if err == nil {
		list[0].CreatedAt = list[0].CreatedAt.Add(-48 * time.Hour)
		err = config.SaveSchedules(e.dataDir, list)
	}
	e.schedules.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the schedule to run", func() bool { return len(scheduledSessions(t, e)) == 1 })
	if q, _ := e.Queue(); len(q.Tasks) != 1 || !q.Tasks[0].Starting {
		t.Errorf("the queue has %+v, and its task was to be starting still", q.Tasks)
	}
	open()
	until(t, "the task to be done", func() bool { q, _ := e.Queue(); return q.Tasks[0].State == config.TaskDone })
}

func scheduledSessions(t *testing.T, e *Engine) []string {
	t.Helper()
	list, err := e.store.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range list {
		if slices.Contains(s.Tags, ScheduledTag) {
			out = append(out, s.ID)
		}
	}
	return out
}

// SES-012: a schedule set to continue its session sends each run's prompt to the
// session its last run had, titled with the schedule's name alone. A run starts a new
// session when that one was put in a looser mode, was archived, or the schedule's
// settings changed.
func TestAScheduleContinuesItsSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	withScript(e, "s") // a reply to each prompt, and no tool to approve
	s, err := e.SaveSchedule(config.Schedule{Name: "Daily notes", Prompt: "what changed since yesterday", ProjectRoot: t.TempDir(), ProviderID: "s",
		Model: "m", Repeat: config.RepeatDaily, At: "09:00", Mode: "ask", ContinueSession: true})
	if err != nil {
		t.Fatal(err)
	}
	prompts := func(sid string) int {
		evs, _ := e.Events(ctx, sid, 0, 0)
		n := 0
		for _, ev := range evs {
			if ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), "what changed since yesterday") {
				n++
			}
		}
		return n
	}
	run := func() string {
		t.Helper()
		sid, err := e.RunSchedule(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sid
	}

	first := run()
	until(t, "the first prompt", func() bool { return prompts(first) == 1 })
	if again := run(); again != first {
		t.Fatalf("the second run started %s, not going on in %s", again, first)
	}
	until(t, "the second prompt in the same session", func() bool { return prompts(first) == 2 })
	if got := scheduledSessions(t, e); len(got) != 1 {
		t.Errorf("%d scheduled sessions, want 1", len(got))
	}
	if ses, _ := e.store.GetSession(ctx, first); ses.Title != "Daily notes" {
		t.Errorf("title %q", ses.Title)
	}

	// Put in a mode that lets more through, it is left to the person who did that.
	waitTurnOver(t, e, first)
	if err := e.SetMode(ctx, first, "accept_edits"); err != nil {
		t.Fatal(err)
	}
	until(t, "the mode recorded", func() bool { ses, _ := e.store.GetSession(ctx, first); return ses.Mode == "accept_edits" })
	second := run()
	if second == first {
		t.Fatal("a session put in accept_edits by hand was continued")
	}
	// Archived, it is left too.
	waitTurnOver(t, e, second)
	if err := e.ArchiveSession(ctx, second, true); err != nil {
		t.Fatal(err)
	}
	third := run()
	if third == second {
		t.Fatal("an archived session was continued")
	}
	// Another model for the schedule: a new session on it.
	waitTurnOver(t, e, third)
	s.Model = "another"
	if s, err = e.SaveSchedule(s); err != nil {
		t.Fatal(err)
	}
	if fourth := run(); fourth == third {
		t.Error("a schedule changed since was continued in its old session")
	}
}
