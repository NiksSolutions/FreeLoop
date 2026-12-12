package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// commitBacklog commits what a test changed in the project's backlog.
func commitBacklog(t *testing.T, root string) {
	t.Helper()
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "backlog again")
}

var afkAllow = []string{"git add *", "git commit *"}

// independent rewrites the second issue of afkEngine's backlog so that nothing blocks
// it, with more to say, and commits.
func independent(t *testing.T, root, first, second string) {
	t.Helper()
	writeIssue(t, root, "001-store", "title: Store a draft\nstatus: open\ntype: afk\nprd: drafts")
	writeIssue(t, root, "002-search", "title: Search drafts\nstatus: open\ntype: afk\nprd: drafts")
	for id, more := range map[string]string{"001-store": first, "002-search": second} {
		if more != "" {
			p := filepath.Join(root, "backlog", "issues", id+".md")
			b, _ := os.ReadFile(p)
			os.WriteFile(p, append(b, []byte("\n"+more+"\n")...), 0o644)
		}
	}
	commitBacklog(t, root)
}

// sessionRulesOf are the rules a session was given, as their events' data.
func sessionRulesOf(t *testing.T, e *Engine, sid string) string {
	t.Helper()
	var rules []string
	evs, _ := e.store.Events(context.Background(), sid, 0)
	for _, ev := range evs {
		if ev.Type == event.SessionRuleChanged {
			rules = append(rules, string(ev.Data))
		}
	}
	return strings.Join(rules, "\n")
}

var afkAllowMerge = []string{"git add *", "git commit *", config.MergeCommand}

// WFL-007: a run of two issues at once makes its own worktree first, with the
// project's setup run in it, and works on two independent issues at the same time,
// each in a worktree and on a branch of its own. The first to be done and reviewed is
// fast-forwarded into the run's branch with no session for it; the other, which then
// needs a merge, gets one merge session, run as an issue's session in the run's
// worktree. Both end ready for QA on the run's branch.
func TestParallelRunWorksOnTwoIssuesAtOnce(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	marker := filepath.Join(t.TempDir(), "setups")
	if err := e.SetProjectScripts(ctx, mustProject(t, e, root).ID, config.WorktreeScripts{Setup: `basename "$PWD" >> ` + shPath(marker)}); err != nil {
		t.Fatal(err)
	}
	plan, _ := e.PrepareAFK(ctx, root, "")
	if !slices.ContainsFunc(plan.Commands, func(c AFKCommand) bool {
		return c.Command == config.MergeCommand && c.From == "merge" && c.Outcome == "ask"
	}) {
		t.Errorf("the plan does not offer %s: %+v", config.MergeCommand, plan.Commands)
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	if run.AtOnce != 2 {
		t.Fatalf("at once = %d", run.AtOnce)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || run.Reason != "Every AFK issue is done." || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	// The run's own worktree, on the run's branch, held by a session that did nothing.
	anchor, err := e.store.GetSession(ctx, run.Anchor)
	if err != nil || anchor.Worktree == "" || anchor.Worktree != run.Worktree || anchor.OwnBranch() != run.Branch || run.Branch == "" {
		t.Fatalf("the run's worktree: %+v %v, run's %s on %s", anchor, err, run.Worktree, run.Branch)
	}
	// Set up before any issue's: the first setup to run was the run's worktree's. A
	// merge session shares that worktree, so it sets nothing up.
	b, _ := os.ReadFile(marker)
	setups := strings.Fields(string(b))
	if len(setups) != 3 || setups[0] != filepath.Base(run.Worktree) {
		t.Errorf("setups ran in %v, the run's worktree is %s", setups, run.Worktree)
	}
	var forwarded, mergedBy *config.AFKStep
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
		if s.State != config.StepQA {
			t.Errorf("step %+v", s)
		}
		switch s.Merge {
		case config.MergeFastForward:
			forwarded = s
		case config.MergeSession:
			mergedBy = s
		}
	}
	if forwarded == nil || mergedBy == nil {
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
	// The first was fast-forwarded by the engine, with no session for it.
	if forwarded.MergeID != "" || forwarded.MergeTask != "" || forwarded.Commit == "" {
		t.Errorf("fast-forwarded step %+v", forwarded)
	}
	// The other by one merge session, run as an issue's: the run's profile, mode,
	// environment and rules, in the run's worktree, after the issue's review.
	ms, err := e.store.GetSession(ctx, mergedBy.MergeID)
	if err != nil {
		t.Fatalf("the merge session: %v", err)
	}
	issue := sessions[mergedBy.Issue]
	if ms.Worktree != run.Worktree || ms.ProfileID != run.ProfileID || ms.Mode != run.Mode || ms.EnvironmentID != issue.EnvironmentID || !slices.Contains(ms.Tags, MergeTag) || !slices.Contains(ms.Tags, AFKTag) || !strings.HasPrefix(ms.Title, "Merge "+mergedBy.Issue+": ") {
		t.Errorf("the merge session: %+v", ms)
	}
	if ms.ProviderID != issue.ProviderID || ms.Model != issue.Model || ms.Effort != issue.Effort {
		t.Errorf("the merge session runs on %s %s %s, the issue's on %s %s %s", ms.ProviderID, ms.Model, ms.Effort, issue.ProviderID, issue.Model, issue.Effort)
	}
	if rules := sessionRulesOf(t, e, ms.ID); !strings.Contains(rules, config.MergeCommand) || !strings.Contains(rules, "git commit *") {
		t.Errorf("the merge session's rules:\n%s", rules)
	}
	if rev, _ := e.store.GetSession(ctx, mergedBy.ReviewID); !rev.CreatedAt.Before(ms.CreatedAt) {
		t.Error("the merge session started before the issue's review")
	}
	if hasRuntime(e, ms.ID) {
		t.Error("the merge session keeps its agent after the merge")
	}
	all, _ := e.store.ListSessions(ctx)
	if len(all) != 6 {
		t.Errorf("%d sessions, want the run's, two issues', two reviews' and one merge's", len(all))
	}
	// Both issues are in the run's branch, which the run's worktree is on, clean.
	for _, s := range run.Steps {
		if !exists(filepath.Join(run.Worktree, "work", s.Issue+".txt")) {
			t.Errorf("%s's work is not in the run's worktree", s.Issue)
		}
		if out := gitIn(t, run.Worktree, "branch", "--merged", "HEAD", "--format=%(refname:short)"); !strings.Contains(out, s.Branch) {
			t.Errorf("%s's branch %s is not in the run's branch:\n%s", s.Issue, s.Branch, out)
		}
	}
	if on := strings.TrimSpace(gitIn(t, run.Worktree, "symbolic-ref", "--short", "HEAD")); on != run.Branch {
		t.Errorf("the run's worktree is on %s", on)
	}
	if out := gitIn(t, run.Worktree, "status", "--porcelain", "--untracked-files=no"); strings.TrimSpace(out) != "" {
		t.Errorf("the run's worktree is left with:\n%s", out)
	}
	// Both wait for QA, and the user's checkout is untouched.
	items, _ := e.Attention(ctx)
	var qa []string
	for _, it := range items {
		if it.QA != nil {
			qa = append(qa, it.QA.Issue)
		}
	}
	slices.Sort(qa)
	if strings.Join(qa, ",") != "001-store,002-search" {
		t.Errorf("ready for QA: %v", qa)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "backlog", "issues", "001-store.md")); !strings.Contains(string(b), "status: open") {
		t.Error("the run changed the user's checkout")
	}
	// WFL-007, the PRD's open question: where the run's sessions are sandboxed, the
	// merge session merged in the run's worktree under the sandbox.
	t.Logf("the run's environment: %q; the merge session's: %q", run.EnvironmentID, ms.EnvironmentID)
}

// WFL-007: two issues that change the same file conflict; the merge session resolves
// it and commits, and the run counts the merge from git.
func TestParallelRunMergeSessionResolvesAConflict(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, scripted.ShareMarker, scripted.ShareMarker)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	sessionsMerged := 0
	for _, s := range run.Steps {
		if s.State != config.StepQA {
			t.Errorf("step %+v", s)
		}
		if s.Merge == config.MergeSession {
			sessionsMerged++
		}
	}
	if sessionsMerged != 1 {
		t.Errorf("%d issues were merged by a session: %+v", sessionsMerged, run.Steps)
	}
	if b, _ := os.ReadFile(filepath.Join(run.Worktree, "work", "shared.txt")); string(b) != "Merged by a merge session.\n" {
		t.Errorf("the file both changed: %q", b)
	}
	if out := gitIn(t, run.Worktree, "status", "--porcelain", "--untracked-files=no"); strings.TrimSpace(out) != "" {
		t.Errorf("the run's worktree is left with:\n%s", out)
	}
	// A merge commit with both branches behind it.
	if parents := strings.Fields(gitIn(t, run.Worktree, "log", "-n", "1", "--format=%P")); len(parents) != 2 {
		t.Errorf("the run's branch ends at a commit with parents %v", parents)
	}
}

// WFL-007: a merge session that ends without the issue's branch in the run's branch
// is a failed merge, whatever it says: the run stops with the reason, and the issue
// keeps its branch, worktree and session.
func TestParallelRunStopsAtAMergeNotDone(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, scripted.LeaveMergeMarker, scripted.LeaveMergeMarker)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	var stopped *config.AFKStep
	for i := range run.Steps {
		if s := &run.Steps[i]; s.State == config.StepFailed {
			stopped = s
		} else if s.State != config.StepQA || s.Merge != config.MergeFastForward {
			t.Errorf("step %+v", s)
		}
	}
	if stopped == nil || stopped.MergeID == "" || stopped.Merge != "" {
		t.Fatalf("steps = %+v", run.Steps)
	}
	if !strings.Contains(stopped.Note, "not merged") || !strings.Contains(stopped.Note, "not in the run's branch") {
		t.Errorf("the step's note: %q", stopped.Note)
	}
	if !strings.Contains(run.Reason, stopped.Issue) || !strings.Contains(run.Reason, stopped.Branch) || !strings.Contains(run.Reason, "The branch is kept") {
		t.Errorf("the run's reason: %q", run.Reason)
	}
	kept, err := e.store.GetSession(ctx, stopped.SessionID)
	if err != nil || !environment.IsDir(kept.Worktree) || kept.Status == session.StatusArchived {
		t.Errorf("the stopped issue's session: %+v %v", kept, err)
	}
	if log := gitIn(t, root, "log", "--format=%s", "-n", "1", "refs/heads/"+stopped.Branch); !strings.Contains(log, stopped.Issue+": done") {
		t.Errorf("the stopped issue's branch ends at %q", log)
	}
	if exists(filepath.Join(run.Worktree, "work", stopped.Issue+".txt")) {
		t.Errorf("%s reached the run's branch without a merge", stopped.Issue)
	}
	items, _ := e.Attention(ctx)
	for _, it := range items {
		if it.QA != nil && it.QA.Issue == stopped.Issue {
			t.Error("an issue that is not merged waits for QA")
		}
	}
}

// WFL-007: merges go one at a time, in the order the reviews ended: with three
// independent issues, the second merge session starts when the first's merge counts.
func TestParallelRunMergesOneAtATime(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nprd: drafts")
	independent(t, root, "", "")
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 3})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 3 {
		t.Fatalf("run = %+v", run)
	}
	var merges []session.Session
	for _, s := range run.Steps {
		if s.State != config.StepQA {
			t.Errorf("step %+v", s)
		}
		if s.Merge == config.MergeSession {
			ms, err := e.store.GetSession(ctx, s.MergeID)
			if err != nil {
				t.Fatal(err)
			}
			merges = append(merges, ms)
		}
	}
	if len(merges) != 2 {
		t.Fatalf("%d merge sessions: %+v", len(merges), run.Steps)
	}
	slices.SortFunc(merges, func(a, b session.Session) int { return a.CreatedAt.Compare(b.CreatedAt) })
	// The second began on the first's merge: its base is the first's merge commit, the
	// first parent of the commit the run's branch ends at.
	first := strings.TrimSpace(gitIn(t, run.Worktree, "rev-parse", "HEAD^1"))
	if merges[1].BaseCommit != first || merges[0].BaseCommit == first {
		t.Errorf("the second merge began at %s, the first's merge is %s (the first began at %s)", merges[1].BaseCommit, first, merges[0].BaseCommit)
	}
	for _, id := range []string{"001-store", "002-search", "003-sort"} {
		if !exists(filepath.Join(run.Worktree, "work", id+".txt")) {
			t.Errorf("%s's work is not in the run's worktree", id)
		}
	}
}

// WFL-007: git merge is a session's rule only when the user allowed it when starting
// the run; otherwise the merge session's request waits for the user, and the issue
// is merged once they allow it. A run of one issue at a time is given no such rule.
func TestParallelRunMergeAsksUnlessAllowed(t *testing.T) {
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	var asked string
	for asked == "" {
		if time.Now().After(deadline) {
			runs, _ := e.AFKRuns(ctx)
			t.Fatalf("no request came: %+v", runs[0])
		}
		e.KickRuns()
		for _, p := range e.PendingPermissions() {
			asked = p.ID
			cur, _ := e.activeRun(run.ID)
			var merging *config.AFKStep
			for i := range cur.Steps {
				if cur.Steps[i].State == config.StepMerging {
					merging = &cur.Steps[i]
				}
			}
			if merging == nil || merging.MergeID != p.SessionID {
				t.Fatalf("%+v asked, and the run's steps are %+v", p, cur.Steps)
			}
			if rules := sessionRulesOf(t, e, p.SessionID); strings.Contains(rules, config.MergeCommand) {
				t.Errorf("the merge session was given a rule the user did not allow:\n%s", rules)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := e.Decide(DecideRequest{RequestID: asked, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	for len(e.PendingPermissions()) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("the request is still waiting after it was allowed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished {
		t.Fatalf("run = %+v", run)
	}
	// One at a time merges nothing: the rule is not kept for it, though allowed.
	e2, root2 := afkEngine(t)
	serial, err := e2.StartAFK(ctx, AFKStart{ProjectRoot: root2, Allow: afkAllowMerge})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(serial.Allow, config.MergeCommand) {
		t.Errorf("a run of one issue at a time allows %v", serial.Allow)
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
