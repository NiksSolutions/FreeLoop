package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// commitBacklog commits what a test changed in the project's backlog.
func commitBacklog(t *testing.T, root string) {
	t.Helper()
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "backlog again")
}

var afkAllow = []string{"git add *", "git commit *"}

// WFL-007: a run of two issues at once makes its own worktree first, with the
// project's setup run in it, and works on two independent issues at the same time,
// each in a worktree and on a branch of its own. The first to be done and reviewed is
// fast-forwarded into the run's branch with no session for it and waits for QA; the
// other, which now needs a merge, stops the run and keeps its branch, worktree and
// session.
func TestParallelRunWorksOnTwoIssuesAtOnce(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "002-search", "title: Search drafts\nstatus: open\ntype: afk\nprd: drafts")
	commitBacklog(t, root)
	marker := filepath.Join(t.TempDir(), "setups")
	if err := e.SetProjectScripts(ctx, mustProject(t, e, root).ID, config.WorktreeScripts{Setup: `basename "$PWD" >> ` + shPath(marker)}); err != nil {
		t.Fatal(err)
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	if run.AtOnce != 2 {
		t.Fatalf("at once = %d", run.AtOnce)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	// The run's own worktree, on the run's branch, held by a session that did nothing.
	anchor, err := e.store.GetSession(ctx, run.Anchor)
	if err != nil || anchor.Worktree == "" || anchor.Worktree != run.Worktree || anchor.OwnBranch() != run.Branch || run.Branch == "" {
		t.Fatalf("the run's worktree: %+v %v, run's %s on %s", anchor, err, run.Worktree, run.Branch)
	}
	// Set up before any issue's: the first setup to run was the run's worktree's.
	b, _ := os.ReadFile(marker)
	setups := strings.Fields(string(b))
	if len(setups) != 3 || setups[0] != filepath.Base(run.Worktree) {
		t.Errorf("setups ran in %v, the run's worktree is %s", setups, run.Worktree)
	}
	var merged, stopped *config.AFKStep
	sessions := map[string]session.Session{}
	for i := range run.Steps {
		s := &run.Steps[i]
		ses, err := e.store.GetSession(ctx, s.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		sessions[s.Issue] = ses
		if !anchor.CreatedAt.Before(ses.CreatedAt) {
			t.Errorf("%s's session was made before the run's worktree", s.Issue)
		}
		if ses.Worktree == "" || ses.Worktree == run.Worktree || s.Worktree != ses.Worktree || s.Branch != ses.OwnBranch() || s.Branch == run.Branch {
			t.Errorf("%s works in %s on %s; its step says %s on %s", s.Issue, ses.Worktree, ses.OwnBranch(), s.Worktree, s.Branch)
		}
		switch s.State {
		case config.StepQA:
			merged = s
		case config.StepFailed:
			stopped = s
		}
	}
	if merged == nil || stopped == nil {
		t.Fatalf("steps = %+v", run.Steps)
	}
	a, b2 := sessions["001-store"], sessions["002-search"]
	if a.Worktree == b2.Worktree || a.OwnBranch() == b2.OwnBranch() {
		t.Errorf("both issues work in %s on %s", a.Worktree, a.OwnBranch())
	}
	// At the same time: each session was there before the other's review began.
	for _, s := range run.Steps {
		rev, err := e.store.GetSession(ctx, s.ReviewID)
		if err != nil {
			t.Fatalf("%s was not reviewed: %v", s.Issue, err)
		}
		for issue, ses := range sessions {
			if !ses.CreatedAt.Before(rev.CreatedAt) {
				t.Errorf("%s started after %s's review: one at a time", issue, s.Issue)
			}
		}
	}
	// Fast-forwarded by the engine: the run's branch is at the issue's commit, and no
	// session but the issues', their reviews and the run's own was made.
	if merged.Merge != config.MergeFastForward || merged.Commit == "" {
		t.Errorf("merged step %+v", merged)
	}
	if head := strings.TrimSpace(gitIn(t, run.Worktree, "rev-parse", "HEAD")); head != merged.Commit {
		t.Errorf("the run's branch is at %s, the merged issue at %s", head, merged.Commit)
	}
	if on := strings.TrimSpace(gitIn(t, run.Worktree, "symbolic-ref", "--short", "HEAD")); on != run.Branch {
		t.Errorf("the run's worktree is on %s", on)
	}
	if !exists(filepath.Join(run.Worktree, "work", merged.Issue+".txt")) {
		t.Errorf("%s's work is not in the run's worktree", merged.Issue)
	}
	all, _ := e.store.ListSessions(ctx)
	if len(all) != 5 {
		t.Errorf("%d sessions, want the run's, two issues' and two reviews'", len(all))
	}
	// The other is done and reviewed on its own branch, which needs a merge.
	if !strings.Contains(stopped.Note, "needs a merge") || !strings.Contains(run.Reason, stopped.Branch) || !strings.Contains(run.Reason, stopped.Issue) || !strings.Contains(run.Reason, "cannot be fast-forwarded") {
		t.Errorf("stopped step %+v, run's reason %q", stopped, run.Reason)
	}
	kept := sessions[stopped.Issue]
	if !environment.IsDir(kept.Worktree) || kept.Status == session.StatusArchived {
		t.Errorf("the stopped issue's session: %+v", kept)
	}
	if log := gitIn(t, root, "log", "--format=%s", "-n", "1", "refs/heads/"+stopped.Branch); !strings.Contains(log, stopped.Issue+": done") {
		t.Errorf("the stopped issue's branch ends at %q", log)
	}
	if exists(filepath.Join(run.Worktree, "work", stopped.Issue+".txt")) {
		t.Errorf("%s reached the run's branch without a merge", stopped.Issue)
	}
	// Only the merged one waits for QA, and the user's checkout is untouched.
	items, _ := e.Attention(ctx)
	var qa []string
	for _, it := range items {
		if it.QA != nil {
			qa = append(qa, it.QA.Issue)
		}
	}
	if strings.Join(qa, ",") != merged.Issue {
		t.Errorf("ready for QA: %v, merged %s", qa, merged.Issue)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "backlog", "issues", "001-store.md")); !strings.Contains(string(b), "status: open") {
		t.Error("the run changed the user's checkout")
	}
}

// WFL-007: an issue blocked by another starts only after its blocker was reviewed and
// is in the run's branch, in a worktree that has the blocker's change.
func TestParallelRunStartsABlockedIssueFromItsBlockersWork(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || run.Reason != "Every AFK issue is done." {
		t.Fatalf("run = %+v", run)
	}
	if len(run.Steps) != 2 || run.Steps[0].Issue != "001-store" || run.Steps[1].Issue != "002-search" {
		t.Fatalf("steps = %+v", run.Steps)
	}
	for _, s := range run.Steps {
		if s.State != config.StepQA || s.Merge != config.MergeFastForward {
			t.Errorf("step %+v", s)
		}
	}
	first, second := run.Steps[0], run.Steps[1]
	ses, err := e.store.GetSession(ctx, second.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	// From the run's branch as it stood with the blocker in it.
	if ses.BaseCommit != first.Commit || ses.Worktree == first.Worktree || ses.Worktree == run.Worktree {
		t.Errorf("002 started at %s in %s; 001 ended at %s in %s", ses.BaseCommit, ses.Worktree, first.Commit, first.Worktree)
	}
	if !exists(filepath.Join(ses.Worktree, "work", "001-store.txt")) {
		t.Error("002's worktree does not have 001's change")
	}
	// Not merged, so not unblocking, before its review was there.
	rev, err := e.store.GetSession(ctx, first.ReviewID)
	if err != nil || !rev.CreatedAt.Before(ses.CreatedAt) {
		t.Errorf("002 started before 001's review: %v", err)
	}
	// Both are on the run's branch, in order.
	log := gitIn(t, run.Worktree, "log", "--format=%s", "-n", "2")
	if !strings.HasPrefix(log, "002-search: done\n001-store: done") {
		t.Errorf("the run's branch:\n%s", log)
	}
}

// WFL-007: a run works on one issue at a time unless told otherwise, and on no fewer
// than one and no more than the queue's limit.
func TestParallelRunNumberIsWithinTheQueuesLimit(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	plan, err := e.PrepareAFK(ctx, root, "")
	if err != nil || plan.AtOnce != 1 || plan.AtOnceMax != config.DefaultQueueLimit {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	for _, n := range []int{-1, config.DefaultQueueLimit + 1} {
		if _, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, AtOnce: n}); err == nil || !strings.Contains(err.Error(), "issues at once") {
			t.Errorf("%d at once: %v", n, err)
		}
	}
	if runs, _ := e.AFKRuns(ctx); len(runs) != 0 {
		t.Errorf("a refused run was recorded: %+v", runs)
	}
	if _, err := e.SetQueue(true, 5); err != nil {
		t.Fatal(err)
	}
	if plan, _ := e.PrepareAFK(ctx, root, ""); plan.AtOnceMax != 5 {
		t.Errorf("with a queue of 5, at most %d", plan.AtOnceMax)
	}
	// Not given, it is one at a time, as before.
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, AtOnce: 5})
	if err != nil || run.AtOnce != 5 {
		t.Fatalf("5 at once: %+v %v", run, err)
	}
	if _, err := e.StopAFK(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	run, err = e.StartAFK(ctx, AFKStart{ProjectRoot: root})
	if err != nil || run.AtOnce != 1 || run.Parallel() {
		t.Fatalf("not given: %+v %v", run, err)
	}
}

// WFL-007: the cap counts the issues started, also when several work at once.
func TestParallelRunCapCountsIssuesStarted(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nblockedBy: [002-search]\nprd: drafts")
	writeIssue(t, root, "004-share", "title: Share drafts\nstatus: open\ntype: afk\nblockedBy: [003-sort]\nprd: drafts")
	commitBacklog(t, root)
	dir := filepath.Join(e.dataDir, config.WorkflowsDir)
	os.MkdirAll(dir, 0o700)
	w := config.BuiltinWorkflows()[0]
	body := "name: Three at most\nstages:\n  - {command: afk, title: Run, kind: afk}\nafk:\n  maxIssues: 3\n  commands: [\"git add *\", \"git commit *\"]\n  prompt: |\n" + indent(w.AFK.Prompt) + "review:\n  off: true\n"
	os.WriteFile(filepath.Join(dir, "three.yaml"), []byte(body), 0o600)
	e.loadWorkflows()
	for _, s := range e.ListWorkflows(ctx) {
		if s.ID == "three" {
			if _, err := e.ApproveWorkflow(ctx, "three", s.Fingerprint); err != nil {
				t.Fatal(err)
			}
		}
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, WorkflowID: "three", Allow: afkAllow, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || !strings.Contains(run.Reason, "cap of 3") || len(run.Steps) != 3 {
		t.Fatalf("run = %+v", run)
	}
	for _, s := range run.Steps {
		if s.State != config.StepQA || s.Issue == "004-share" {
			t.Errorf("step %+v", s)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(run.Worktree, "backlog", "issues", "004-share.md")); !strings.Contains(string(b), "status: open") {
		t.Error("a fourth issue was done")
	}
}
