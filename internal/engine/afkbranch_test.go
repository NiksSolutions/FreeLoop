package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// WFL-007: an issue starts once what blocks it is done in the commit it starts from.
// While a merge session works in the run's worktree, its blocker's file can read done
// there with the merge not committed.
func TestParallelRunWaitsForABlockersCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, run := stillRun(t, 2, "", func(root string) {
		writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nblockedBy: [002-search]\nprd: drafts")
	})
	if _, err := e.SetQueue(true, 0); err != nil {
		t.Fatal(err)
	}
	until(t, "the run's worktree", func() bool { e.moveQueue(); return runNow(t, e, run.ID).Worktree != "" })
	q, err := e.AddTask(config.Task{Title: "Merge 002-search: Search drafts", Prompt: "merge", ProjectRoot: run.ProjectRoot, RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	merge := q.Tasks[len(q.Tasks)-1].ID
	run, err = e.changeRun(run.ID, func(r *config.AFKRun) error {
		r.Steps = []config.AFKStep{
			{Issue: "001-store", Path: "backlog/issues/001-store.md", State: config.StepQADone},
			{Issue: "002-search", Path: "backlog/issues/002-search.md", State: config.StepMerging, MergeTask: merge},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(run.Worktree, "backlog", "issues", "002-search.md")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(b), "status: open", "status: done", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	if cur := runNow(t, e, run.ID); len(cur.Steps) != 2 || !cur.Active() {
		t.Fatalf("an issue started before its blocker was committed: %+v", cur)
	}
	gitIn(t, run.Worktree, "commit", "-q", "-am", "Merge 002-search")
	e.moveQueue()
	if cur := runNow(t, e, run.ID); len(cur.Steps) != 3 || cur.Steps[2].Issue != "003-sort" {
		t.Fatalf("the issue did not start on its blocker's commit: %+v", cur)
	}
	if _, err := e.StopAFK(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}

// WFL-005, WFL-007: a session that ends on another branch than its own stops the run,
// which names both; nothing is merged, and the work is where the session left it.
func TestRunStopsAtASessionOnAnotherBranch(t *testing.T) {
	t.Parallel()
	for name, atOnce := range map[string]int{"one at a time": 1, "two at once": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, _, run := stillRun(t, atOnce, "")
			until(t, "the first issue's session", func() bool {
				e.moveQueue()
				startsOver(e)
				cur := runNow(t, e, run.ID)
				q, _ := e.Queue()
				return len(cur.Steps) > 0 && len(q.Tasks) > 0 && q.Tasks[0].SessionID != ""
			})
			q, _ := e.Queue()
			ses, err := e.store.GetSession(ctx, q.Tasks[0].SessionID)
			if err != nil {
				t.Fatal(err)
			}
			until(t, "its turn to end", func() bool { return e.taskState(ctx, ses.ID) == config.TaskDone })
			// As an agent that switched branch before it committed leaves it.
			own := ses.OwnBranch()
			gitIn(t, ses.Worktree, "add", "--all")
			gitIn(t, ses.Worktree, "commit", "-q", "--allow-empty", "-m", "the work")
			work := gitIn(t, ses.Worktree, "rev-parse", "HEAD")
			gitIn(t, ses.Worktree, "switch", "-q", "-c", "elsewhere")
			gitIn(t, ses.Worktree, "branch", "-q", "-f", own, ses.BaseCommit)
			untilWithin(t, runWait, "the run to end", func() bool { e.moveQueue(); return !runNow(t, e, run.ID).Active() })
			run = runNow(t, e, run.ID)
			s := run.Steps[0]
			if run.State != config.RunStopped || s.State != config.StepFailed || s.Merge != "" {
				t.Fatalf("run = %+v", run)
			}
			for _, text := range []string{run.Reason, s.Note} {
				if !strings.Contains(text, "elsewhere") || !strings.Contains(text, own) {
					t.Errorf("does not name both branches: %q", text)
				}
			}
			if got := gitIn(t, ses.Worktree, "rev-parse", "HEAD"); got != work {
				t.Errorf("the work is at %s, not %s", got, work)
			}
			if got := gitIn(t, ses.Worktree, "rev-parse", own); got != ses.BaseCommit {
				t.Errorf("the session's branch moved to %s", got)
			}
			if exists(filepath.Join(run.Worktree, "work", "001-store.txt")) && atOnce > 1 {
				t.Error("the work reached the run's branch")
			}
		})
	}
}
