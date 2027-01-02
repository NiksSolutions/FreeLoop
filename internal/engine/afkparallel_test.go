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
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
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
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	marker := filepath.Join(t.TempDir(), "setups")
	// The setup of each issue's worktree waits for the other's to begin: a start that waited
	// for the one before it to be over would never come.
	begun := "$(wc -l < " + shPath(marker) + ")"
	setup := `basename "$PWD" >> ` + shPath(marker) + "; [ " + begun + " -eq 1 ] || until [ " + begun + " -ge 3 ]; do sleep 0.05; done"
	if err := e.SetProjectScripts(ctx, mustProject(t, e, root).ID, config.WorktreeScripts{Setup: setup}); err != nil {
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
	// The Board's panel for each issue lists the sessions that worked on it: the
	// merge session for the one it merged, none for the one moved forward.
	for _, s := range []*config.AFKStep{mergedBy, forwarded} {
		d, err := e.IssueDetail(ctx, root, "", s.Issue)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, is := range d.Sessions {
			kinds = append(kinds, is.Kind)
			if is.Kind == "merge" && (is.SessionID != s.MergeID || is.Title != ms.Title) {
				t.Errorf("%s's panel lists the merge session %+v", s.Issue, is)
			}
		}
		want := "issue,review"
		if s == mergedBy {
			want = "issue,review,merge"
		}
		if strings.Join(kinds, ",") != want {
			t.Errorf("%s's panel lists %v", s.Issue, kinds)
		}
	}
	if w, ok := e.runSessions(ctx)[ms.ID]; !ok || w.run != run.ID || w.issue != mergedBy.Issue {
		t.Errorf("the merge session is not counted as the run's work: %+v", w)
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
	// Once in the run's branch, each issue's session is archived, and its review with
	// it: the worktree is gone and the branch kept. The run's own session and the
	// merge session, in the run's worktree, stay.
	for _, s := range run.Steps {
		ses, _ := e.store.GetSession(ctx, s.SessionID)
		rev, _ := e.store.GetSession(ctx, s.ReviewID)
		if !s.Archived || ses.Status != session.StatusArchived || rev.Status != session.StatusArchived || environment.IsDir(ses.Worktree) {
			t.Errorf("%s: archived %v, its session %s, its review %s, its worktree there: %v", s.Issue, s.Archived, ses.Status, rev.Status, environment.IsDir(ses.Worktree))
		}
		if _, ok := git(ctx, mustEnv(t, e, root), "rev-parse", "--verify", "--quiet", "refs/heads/"+s.Branch); !ok {
			t.Errorf("%s's branch %s went with its worktree", s.Issue, s.Branch)
		}
		// Still there to read, from the Board's panel and the QA entry.
		if evs, err := e.store.Events(ctx, s.SessionID, 0); err != nil || len(evs) == 0 {
			t.Errorf("%s's archived session cannot be read: %v", s.Issue, err)
		}
	}
	for _, sid := range []string{run.Anchor, mergedBy.MergeID} {
		if ses, _ := e.store.GetSession(ctx, sid); ses.Status == session.StatusArchived || !environment.IsDir(ses.Worktree) {
			t.Errorf("the session %q in the run's worktree: %+v", ses.Title, ses)
		}
	}
	// Both wait for QA, with their reviews' answers, and the user's checkout is
	// untouched.
	items, _ := e.Attention(ctx)
	var qa []string
	for _, it := range items {
		if it.QA != nil {
			qa = append(qa, it.QA.Issue)
			if !strings.Contains(it.QA.Reply, "found nothing wrong") || it.QA.ReviewID == "" {
				t.Errorf("%s's QA entry: %+v", it.QA.Issue, it.QA)
			}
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

// WFL-007: a run's own worktree is not made beside a session of the queue's, and the pass
// that finds one being made does not wait for it: a later one makes the worktree.
func TestARunsOwnWorktreeWaitsForASessionBeingMade(t *testing.T) {
	t.Parallel()
	e, run := noLoopRun(t, "", nil)
	e.making.Lock()
	e.moveQueue()
	cur := runNow(t, e, run.ID)
	e.making.Unlock()
	if !cur.Active() || cur.Worktree != "" || len(cur.Steps) != 0 {
		t.Fatalf("while a session is made the run is %+v", cur)
	}
	e.moveQueue()
	if cur = runNow(t, e, run.ID); cur.Worktree == "" || len(cur.Steps) != 2 {
		t.Fatalf("once it is made the run is %+v", cur)
	}
}

// WFL-007: two issues that change the same file conflict; the merge session resolves
// it and commits, and the run counts the merge from git.
func TestParallelRunMergeSessionResolvesAConflict(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	// Its session's commit is on the branch; on Windows the run's own commit of what
	// the session left follows it, so it is looked for and not taken as the last.
	if log := gitIn(t, root, "log", "--format=%s", "-n", "3", "refs/heads/"+stopped.Branch); !strings.Contains(log, stopped.Issue+": done") {
		t.Errorf("the stopped issue's branch has %q", log)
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
	t.Parallel()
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
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(runWait)
	var asked string
	for asked == "" {
		if time.Now().After(deadline) {
			cur, _ := e.ProjectRun(ctx, root)
			t.Fatalf("no request came: %+v", cur)
		}
		e.KickRuns()
		for _, p := range e.PendingPermissions() {
			asked = p.ID
			// The step names the merge's session from the pass after the one that started it,
			// which the request can come before.
			until(t, "the step to name the merge session, which asked", func() bool {
				e.KickRuns()
				cur, _ := e.activeRun(run.ID)
				i := slices.IndexFunc(cur.Steps, func(s config.AFKStep) bool { return s.State == config.StepMerging })
				if i < 0 || cur.Steps[i].MergeID != "" && cur.Steps[i].MergeID != p.SessionID {
					t.Fatalf("%+v asked, and the run's steps are %+v", p, cur.Steps)
				}
				return cur.Steps[i].MergeID == p.SessionID
			})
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
	t.Parallel()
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
	if _, ok := git(ctx, mustEnv(t, e, root), "cat-file", "-e", "refs/heads/"+second.Branch+":work/001-store.txt"); !ok {
		t.Error("002's branch does not have 001's change")
	}
	// Not merged, so not unblocking, before its review was there.
	rev, err := e.store.GetSession(ctx, first.ReviewID)
	if err != nil || !rev.CreatedAt.Before(ses.CreatedAt) {
		t.Errorf("002 started before 001's review: %v", err)
	}
	// Both are on the run's branch, in order.
	// (A commit by the run of what a session left may stand between them, as on Windows.)
	log := gitIn(t, run.Worktree, "log", "--format=%s", "-n", "4")
	if later, earlier := strings.Index(log, "002-search: done"), strings.Index(log, "001-store: done"); later < 0 || earlier < later {
		t.Errorf("the run's branch:\n%s", log)
	}
}

// WFL-007: a run works on one issue at a time unless told otherwise, and on no fewer
// than one and no more than the queue's limit.
func TestParallelRunNumberIsWithinTheQueuesLimit(t *testing.T) {
	t.Parallel()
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
	if r, _ := e.ProjectRun(ctx, root); r != nil {
		t.Errorf("a refused run was recorded: %+v", r)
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
	t.Parallel()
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

// WFL-007: a failed issue winds a run of several at once down. Nothing new starts,
// also with an issue ready and a place free; the issue in flight finishes, is
// reviewed and merged; then the run stops with the failed issue's reason.
func TestParallelRunWindsDownAfterAFailedIssue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nprd: drafts")
	independent(t, root, "", "")
	// The scripted agent marks an issue done by changing "status: open"; this one says
	// todo, which is open too, so its session ends without marking it.
	writeIssue(t, root, "001-store", "title: Store a draft\nstatus: todo\ntype: afk\nprd: drafts")
	commitBacklog(t, root)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || !strings.Contains(run.Reason, "001-store's session ended without marking it done") || run.Winding != run.Reason {
		t.Fatalf("run = %+v", run)
	}
	if len(run.Steps) != 2 {
		t.Fatalf("a third issue was started after the failure: %+v", run.Steps)
	}
	for _, s := range run.Steps {
		switch s.Issue {
		case "001-store":
			if s.State != config.StepFailed {
				t.Errorf("the failed issue: %+v", s)
			}
		case "002-search":
			// It went on after the failure, to its review and into the run's branch.
			if s.State != config.StepQA || s.Merge != config.MergeFastForward || s.ReviewID == "" {
				t.Errorf("the issue in flight: %+v", s)
			}
		default:
			t.Errorf("step %+v", s)
		}
	}
	if !exists(filepath.Join(run.Worktree, "work", "002-search.txt")) {
		t.Error("the issue in flight is not in the run's branch")
	}
	if q, _ := e.Queue(); slices.ContainsFunc(q.Tasks, func(task config.Task) bool { return task.RunID == run.ID && task.State == config.TaskWaiting }) {
		t.Errorf("a task of the run still waits: %+v", q.Tasks)
	}
}

// WFL-007: a failed merge winds the run down as a failed issue does, and a second
// failure while it winds down does not replace the first reason. Each failed issue
// keeps its branch.
func TestParallelRunKeepsItsFirstReason(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nprd: drafts\n---\n\n"+scripted.LeaveMergeMarker)
	independent(t, root, scripted.LeaveMergeMarker, scripted.LeaveMergeMarker)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 3})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunStopped || len(run.Steps) != 3 {
		t.Fatalf("run = %+v", run)
	}
	var failed []config.AFKStep
	for _, s := range run.Steps {
		switch {
		case s.State == config.StepFailed && s.MergeID != "":
			failed = append(failed, s)
			if _, ok := git(ctx, mustEnv(t, e, root), "rev-parse", "--verify", "--quiet", "refs/heads/"+s.Branch); !ok {
				t.Errorf("%s's branch %s is gone", s.Issue, s.Branch)
			}
		case s.State != config.StepQA || s.Merge != config.MergeFastForward:
			t.Errorf("step %+v", s)
		}
	}
	if len(failed) != 2 {
		t.Fatalf("steps = %+v", run.Steps)
	}
	// The first merge to fail is the one whose session came first.
	first, second := failed[0], failed[1]
	a, _ := e.store.GetSession(ctx, first.MergeID)
	b, _ := e.store.GetSession(ctx, second.MergeID)
	if b.CreatedAt.Before(a.CreatedAt) {
		first, second = second, first
	}
	if !strings.Contains(run.Reason, first.Issue+" is done and reviewed") || strings.Contains(run.Reason, second.Issue) {
		t.Errorf("the run's reason %q; %s failed first, then %s", run.Reason, first.Issue, second.Issue)
	}
}

// mustEnv is an environment at a folder, for the app's own git.
func mustEnv(t *testing.T, e *Engine, root string) environment.Environment {
	t.Helper()
	env, err := e.localEnv(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// noLoopRun starts a run of two issues at once in an engine with no schedule loop
// and a paused queue, so each step is the test's: its two independent issues are
// queued by the first move and do not start. more is added to each issue's text, and
// allow are the commands allowed for the run's sessions.
func noLoopRun(t *testing.T, more string, allow []string) (*Engine, config.AFKRun) {
	t.Helper()
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	e, root := afkProject(t, e)
	independent(t, root, more, more)
	if _, err := e.SetQueue(true, 0); err != nil {
		t.Fatal(err)
	}
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, AtOnce: 2, Allow: allow})
	if err != nil {
		t.Fatal(err)
	}
	return e, run
}

func runNow(t *testing.T, e *Engine, id string) config.AFKRun {
	t.Helper()
	all, _ := e.runs()
	for _, r := range all.Runs {
		if r.ID == id {
			return r
		}
	}
	t.Fatal("the run is gone")
	return config.AFKRun{}
}

// WFL-007, PRV-017: a reached budget winds the run down: its issues that have not
// started are not started, and with nothing in flight it stops, saying which budget.
func TestParallelRunWindsDownAtAReachedBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, run := noLoopRun(t, "", nil)
	e.moveQueue()
	if cur := runNow(t, e, run.ID); len(cur.Steps) != 2 || cur.Worktree == "" {
		t.Fatalf("after the first move: %+v", cur)
	}
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}} // a dollar a token
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 10}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.store.CreateSession(ctx, session.Session{Title: "a", HarnessID: "builtin", ProviderID: "s", Model: "m", ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.UsageUpdate, event.UsageData{InputTokens: 11, Model: "m"})
	e.moveQueue()
	cur := runNow(t, e, run.ID)
	if cur.State != config.RunStopped || !strings.Contains(cur.Reason, "A budget is reached") || cur.Winding != cur.Reason {
		t.Fatalf("run = %+v", cur)
	}
	for _, s := range cur.Steps {
		if s.State != config.StepFailed || !strings.Contains(s.Note, "not started") || s.SessionID != "" {
			t.Errorf("step %+v", s)
		}
	}
	if q, _ := e.Queue(); slices.ContainsFunc(q.Tasks, func(task config.Task) bool { return task.RunID == run.ID }) {
		t.Errorf("the run's tasks are still queued: %+v", q.Tasks)
	}
}

// WFL-007: a paused run starts no new issue and no new merge, and resuming picks up
// where it was. An issue whose session has not started when the run winds down is
// taken back, not started.
func TestParallelRunPausedStartsNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, run := noLoopRun(t, "", nil)
	if _, err := e.PauseAFK(ctx, run.ID, true); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	if cur := runNow(t, e, run.ID); len(cur.Steps) != 0 || cur.State != config.RunPaused {
		t.Fatalf("a paused run started issues: %+v", cur)
	}
	if _, err := e.PauseAFK(ctx, run.ID, false); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	if cur := runNow(t, e, run.ID); len(cur.Steps) != 2 {
		t.Fatalf("resumed, it started %d issues", len(cur.Steps))
	}
	// As if the first were done and reviewed, on a branch that is not there.
	if _, err := e.PauseAFK(ctx, run.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
		r.Steps[0].State, r.Steps[0].SessionID, r.Steps[0].Branch, r.Steps[0].EndedAt = config.StepToMerge, "ses_issue", "freeloop/gone", time.Now().UTC()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	if cur := runNow(t, e, run.ID); cur.Steps[0].State != config.StepToMerge || cur.Winding != "" {
		t.Fatalf("a paused run merged: %+v", cur)
	}
	if _, err := e.PauseAFK(ctx, run.ID, false); err != nil {
		t.Fatal(err)
	}
	e.moveQueue()
	cur := runNow(t, e, run.ID)
	if cur.State != config.RunStopped || !strings.Contains(cur.Reason, "freeloop/gone") {
		t.Fatalf("run = %+v", cur)
	}
	// The other issue never started: it is not a step the run stopped at, and its
	// task is off the queue.
	if len(cur.Steps) != 1 || cur.Steps[0].State != config.StepFailed {
		t.Errorf("steps = %+v", cur.Steps)
	}
	if q, _ := e.Queue(); slices.ContainsFunc(q.Tasks, func(task config.Task) bool { return task.RunID == run.ID }) {
		t.Errorf("the run's tasks are still queued: %+v", q.Tasks)
	}
}

// WFL-007: stopping a run of several issues at once ends it on the spot and stops
// the turn of every session of it that is going on.
func TestParallelRunStopStopsItsSessions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	// Each session asks the user something first, and waits there.
	const ask = "Ask which name the work file should have before starting."
	independent(t, root, ask, ask)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	waitingFor := func() []string {
		var out []string
		for _, s := range runNow(t, e, run.ID).Steps {
			if slices.ContainsFunc(e.PendingPermissions(), func(p permission.Request) bool { return s.SessionID != "" && p.SessionID == s.SessionID }) {
				out = append(out, s.SessionID)
			}
		}
		return out
	}
	for len(waitingFor()) != 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the two sessions are not both waiting: %+v", runNow(t, e, run.ID))
		}
		e.KickRuns()
		time.Sleep(20 * time.Millisecond)
	}
	sids := waitingFor()
	stopped, err := e.StopAFK(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != config.RunStopped || stopped.Reason != "You stopped it." {
		t.Fatalf("run = %+v", stopped)
	}
	for _, s := range stopped.Steps {
		if s.State != config.StepFailed || !strings.Contains(s.Note, "the run was stopped") {
			t.Errorf("step %+v", s)
		}
	}
	for _, sid := range sids {
		for {
			ses, _ := e.store.GetSession(ctx, sid)
			if ses.Status == session.StatusIdle || ses.Status == session.StatusError {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the session %s is still %s after the run was stopped", sid, ses.Status)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if why := e.endedBecause(ctx, sid); !strings.Contains(why, "was stopped") {
			t.Errorf("the session's turn %s", why)
		}
	}
}

// WFL-007: a merged issue whose worktree holds something uncommitted is archived
// with its worktree kept, and its step says so; a step that was not merged, as every
// step of a run of one issue at a time, is not archived.
func TestParallelRunKeepsAWorktreeWithUncommittedWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, run := noLoopRun(t, "", nil)
	e.moveQueue()
	root := runNow(t, e, run.ID).ProjectRoot
	var made []session.Session
	for _, title := range []string{"merged", "not merged"} {
		ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: title, ProjectRoot: root, ProfileID: "main", Worktree: true})
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(ses.Worktree, "left.txt"), []byte("not committed\n"), 0o644)
		made = append(made, ses)
	}
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
		r.Steps = []config.AFKStep{
			{Issue: "001-store", Title: "Store", State: config.StepQA, Merge: config.MergeFastForward, SessionID: made[0].ID},
			{Issue: "002-search", Title: "Search", State: config.StepQA, SessionID: made[1].ID},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.archiveMerged(ctx, runNow(t, e, run.ID))
	cur := runNow(t, e, run.ID)
	merged, _ := e.store.GetSession(ctx, made[0].ID)
	if s := cur.Steps[0]; !s.Archived || merged.Status != session.StatusArchived || !environment.IsDir(merged.Worktree) || !strings.Contains(s.Note, "worktree was kept") || !strings.Contains(s.Note, merged.Worktree) {
		t.Errorf("the merged issue: %+v, its session %s", s, merged.Status)
	}
	other, _ := e.store.GetSession(ctx, made[1].ID)
	if s := cur.Steps[1]; s.Archived || other.Status == session.StatusArchived || s.Note != "" {
		t.Errorf("the issue that was not merged: %+v, its session %s", s, other.Status)
	}
	// Once only: a second look changes nothing.
	e.archiveMerged(ctx, cur)
	if again := runNow(t, e, run.ID); again.Steps[0].Note != cur.Steps[0].Note {
		t.Errorf("archived twice: %q", again.Steps[0].Note)
	}
}

// afkWorkflowFile saves a workflow file with an AFK stage and the settings given
// under afk, and approves it.
func afkWorkflowFile(t *testing.T, e *Engine, id, name, afk string) {
	t.Helper()
	dir := filepath.Join(e.dataDir, config.WorkflowsDir)
	os.MkdirAll(dir, 0o700)
	w := config.BuiltinWorkflows()[0]
	body := "name: " + name + "\nstages:\n  - {command: afk, title: Run, kind: afk}\nafk:\n" + afk + "  commands: [\"git add *\", \"git commit *\"]\n  prompt: |\n" + indent(w.AFK.Prompt) + "review:\n  off: true\n"
	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e.loadWorkflows()
	for _, s := range e.ListWorkflows(context.Background()) {
		if s.ID == id {
			if _, err := e.ApproveWorkflow(context.Background(), id, s.Fingerprint); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("the workflow %s was not loaded", id)
}

// WFL-007: a workflow file says how many issues its run works on at once. The start
// dialog opens with that number, and a run started without one, as a schedule or /afk
// starts it, works on that many. A number above the queue's limit is brought down to
// it, and the plan says what the workflow asked for.
func TestParallelRunTakesTheWorkflowsNumber(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	independent(t, root, "", "")
	afkWorkflowFile(t, e, "pair", "Two at once", "  atOnce: 2\n")
	plan, err := e.PrepareAFK(ctx, root, "pair")
	if err != nil || plan.Problem != "" || plan.AtOnce != 2 || plan.AtOnceWorkflow != 2 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	// One left out, and the built-in workflow, are one at a time.
	if plan, _ := e.PrepareAFK(ctx, root, ""); plan.AtOnce != 1 || plan.AtOnceWorkflow != 1 {
		t.Errorf("the built-in workflow: %d at once", plan.AtOnce)
	}
	// Above the queue's limit, it is the limit.
	afkWorkflowFile(t, e, "many", "Five at once", "  atOnce: 5\n")
	if plan, _ := e.PrepareAFK(ctx, root, "many"); plan.AtOnce != config.DefaultQueueLimit || plan.AtOnceWorkflow != 5 || plan.AtOnceMax != config.DefaultQueueLimit {
		t.Errorf("five at once under a queue of %d: %d at once, the workflow's %d", config.DefaultQueueLimit, plan.AtOnce, plan.AtOnceWorkflow)
	}
	// Started with no number, as schedules.go's run and /afk start it.
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, WorkflowID: "pair", Allow: afkAllowMerge})
	if err != nil {
		t.Fatal(err)
	}
	if run.AtOnce != 2 {
		t.Fatalf("the run works on %d at once", run.AtOnce)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	// Two at once: the second to finish needed a merge, which one at a time never does.
	if !slices.ContainsFunc(run.Steps, func(s config.AFKStep) bool { return s.Merge == config.MergeSession }) {
		t.Errorf("no issue was merged by a merge session: %+v", run.Steps)
	}
	// A number given when starting wins over the workflow's.
	e2, root2 := afkEngine(t)
	afkWorkflowFile(t, e2, "pair", "Two at once", "  atOnce: 2\n")
	if _, err := e2.SetQueue(true, 0); err != nil {
		t.Fatal(err)
	}
	one, err := e2.StartAFK(ctx, AFKStart{ProjectRoot: root2, WorkflowID: "pair", AtOnce: 1})
	if err != nil || one.AtOnce != 1 {
		t.Errorf("told one at a time: %+v %v", one, err)
	}
}
