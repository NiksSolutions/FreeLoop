package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// issueText reads an issue's file under root.
func issueText(t *testing.T, root, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "backlog", "issues", id+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// stepStates are a run's steps as "issue state", in order.
func stepStates(r config.AFKRun) string {
	var out []string
	for _, s := range r.Steps {
		out = append(out, s.Issue+" "+s.State)
	}
	return strings.Join(out, ", ")
}

// qaIssues are the issues Needs attention lists for QA.
func qaIssues(t *testing.T, e *Engine) string {
	t.Helper()
	items, err := e.Attention(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.QA != nil {
			out = append(out, it.QA.Issue)
		}
	}
	return strings.Join(out, ", ")
}

// WFL-016: an issue sent back from a run that has ended is done again on the run's
// branch, with the user's note in its file, by a session and a review of its own; the run
// goes on for it alone, and the issue waits for QA once more.
func TestSentBackIssueIsDoneAgain(t *testing.T) {
	t.Parallel()
	for name, atOnce := range map[string]int{"one at a time": 1, "two at once": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, root := afkEngine(t)
			independent(t, root, "", "")
			allow := afkAllow
			if atOnce > 1 {
				allow = afkAllowMerge
			}
			run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: allow, AtOnce: atOnce})
			if err != nil {
				t.Fatal(err)
			}
			run = waitRun(t, e, run.ID)
			if stepStates(run) != "001-store qa, 002-search qa" {
				t.Fatalf("steps = %s; %s", stepStates(run), run.Reason)
			}
			// A new issue is not this run's any more.
			writeIssue(t, root, "003-later", "title: Later\nstatus: open\ntype: afk")
			commitBacklog(t, root)
			first := run.Steps[0]
			if err := e.QADone(ctx, run.ID, "002-search"); err != nil {
				t.Fatal(err)
			}
			if _, err := e.SendBack(ctx, run.ID, "001-store", " \n"); err == nil {
				t.Error("sent back without a word on why")
			}
			if _, err := e.SendBack(ctx, run.ID, "002-search", "x"); err == nil {
				t.Error("an issue already checked was sent back")
			}
			to, err := e.SendBack(ctx, run.ID, "001-store", "The draft is stored twice.")
			if err != nil || to != SentToRun {
				t.Fatalf("sent to %q, %v", to, err)
			}
			run = waitRun(t, e, run.ID)
			if run.State != config.RunFinished || run.Reason != "What you sent back is done again." {
				t.Fatalf("run %s: %s", run.State, run.Reason)
			}
			if stepStates(run) != "001-store reopened, 002-search qa_done, 001-store qa" {
				t.Fatalf("steps = %s", stepStates(run))
			}
			again := run.Steps[2]
			if again.SessionID == first.SessionID || again.ReviewID == "" || again.ReviewID == first.ReviewID || again.Again != 1 || run.Steps[0].SentBack != "The draft is stored twice." {
				t.Errorf("done again: %+v", again)
			}
			text := issueText(t, run.Worktree, "001-store")
			if !strings.Contains(text, "status: done") || !strings.Contains(text, "## Sent back (") || !strings.HasSuffix(text, "\n\nThe draft is stored twice.\n") {
				t.Errorf("its file:\n%s", text)
			}
			if log := gitIn(t, root, "log", "--format=%s", "refs/heads/"+run.Branch); !strings.Contains(log, "Send back 001-store") {
				t.Errorf("the run's branch:\n%s", log)
			}
			if exists(filepath.Join(run.Worktree, "backlog", "issues", "003-later.md")) || !strings.Contains(issueText(t, root, "001-store"), "status: open") {
				t.Error("the user's checkout and the run's branch are mixed")
			}
			// The agent was told, as was its review through the file.
			evs, _ := e.store.Events(ctx, again.SessionID, 0)
			told := false
			for _, ev := range evs {
				told = told || strings.Contains(string(ev.Data), "The draft is stored twice.") && strings.Contains(string(ev.Data), "the user sent it back")
			}
			if !told {
				t.Error("the session's prompt does not say what is still wrong")
			}
			if got := qaIssues(t, e); got != "001-store" {
				t.Errorf("waiting for QA: %s", got)
			}
			if rc, _ := e.RunCost(ctx, run.ID); len(rc.PerIssue) != 2 || rc.PerIssue[0].Commit != again.Commit {
				t.Errorf("the cost by issue: %+v", rc.PerIssue)
			}
			if d, err := e.IssueDetail(ctx, root, "", "001-store"); err != nil || len(d.Sessions) < 4 || d.Sessions[0].SessionID != again.SessionID {
				t.Errorf("the issue's sessions: %+v, %v", d.Sessions, err)
			}
			// And a second time.
			if _, err := e.SendBack(ctx, run.ID, "001-store", "Still twice."); err != nil {
				t.Fatal(err)
			}
			run = waitRun(t, e, run.ID)
			if stepStates(run) != "001-store reopened, 002-search qa_done, 001-store reopened, 001-store qa" || run.Steps[3].Again != 2 {
				t.Errorf("steps = %s; %s", stepStates(run), run.Reason)
			}
			if text := issueText(t, run.Worktree, "001-store"); strings.Count(text, "## Sent back (") != 2 || !strings.Contains(text, "status: done") {
				t.Errorf("its file after a second time:\n%s", text)
			}
		})
	}
}

// WFL-016: a run going on does what was sent back before its next issue, and it does not
// count towards the run's cap; a run stopped first gives the issue back to the user with
// what they wrote.
func TestSentBackGoesBeforeTheNextIssue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, run := stillRun(t, 1, "")
	if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error { r.MaxIssues = 2; return nil }); err != nil {
		t.Fatal(err)
	}
	move := func(what string, ok func(r config.AFKRun) bool) config.AFKRun {
		t.Helper()
		untilWithin(t, runWait, what, func() bool { e.moveQueue(); return ok(runNow(t, e, run.ID)) })
		return runNow(t, e, run.ID)
	}
	move("the first issue's review", func(r config.AFKRun) bool { return len(r.Steps) == 1 && r.Steps[0].State == config.StepReviewing })
	// Paused, the run ends no issue's QA with the start of the next one.
	if _, err := e.PauseAFK(ctx, run.ID, true); err != nil {
		t.Fatal(err)
	}
	move("the first issue's QA", func(r config.AFKRun) bool { return r.Steps[0].State == config.StepQA })
	if to, err := e.SendBack(ctx, run.ID, "001-store", "Not yet."); err != nil || to != SentToRun {
		t.Fatalf("sent to %q, %v", to, err)
	}
	e.moveQueue()
	if cur := runNow(t, e, run.ID); stepStates(cur) != "001-store sent_back" || cur.State != config.RunPaused {
		t.Fatalf("a paused run went on: %s, %s", cur.State, stepStates(cur))
	}
	if _, err := e.PauseAFK(ctx, run.ID, false); err != nil {
		t.Fatal(err)
	}
	cur := move("the issue to be done again", func(r config.AFKRun) bool { return len(r.Steps) == 2 })
	if stepStates(cur) != "001-store reopened, 001-store working" {
		t.Fatalf("steps = %s", stepStates(cur))
	}
	cur = move("the run to end", func(r config.AFKRun) bool { return !r.Active() })
	if stepStates(cur) != "001-store reopened, 001-store qa, 002-search qa" || cur.SentBackOnly {
		t.Fatalf("steps = %s; %s", stepStates(cur), cur.Reason)
	}

	// Sent back, and stopped before it was taken up again.
	if _, err := e.SendBack(ctx, run.ID, "002-search", "Nor this."); err != nil {
		t.Fatal(err)
	}
	stopped, err := e.StopAFK(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := stopped.Steps[2]; s.State != config.StepQA || s.SentBack != "Nor this." || s.Note != notDoneAgain {
		t.Errorf("step = %+v", s)
	}
	if got := qaIssues(t, e); got != "001-store, 002-search" && got != "002-search, 001-store" {
		t.Errorf("waiting for QA: %s", got)
	}
	// The user's own changes in the run's worktree are not committed for an agent.
	mine := filepath.Join(stopped.Worktree, "mine.txt")
	if err := os.WriteFile(mine, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SendBack(ctx, run.ID, "002-search", "Nor this."); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("sent back over uncommitted changes: %v", err)
	}
	os.Remove(mine)
	if _, err := e.SendBack(ctx, run.ID, "002-search", "Nor this."); err != nil {
		t.Fatal(err)
	}
	cur = move("the run to end", func(r config.AFKRun) bool { return !r.Active() })
	if last := cur.Steps[len(cur.Steps)-1]; last.Issue != "002-search" || last.State != config.StepQA || last.Note != "" || cur.Steps[2].Note != "" {
		t.Errorf("steps = %+v", cur.Steps)
	}
}

// WFL-016: a run that cannot open again what was sent back ends and says why; it does not
// go on without what the user wrote.
func TestSentBackIssueCannotBeOpened(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, run := stillRun(t, 1, "")
	move := func(what string, ok func(r config.AFKRun) bool) config.AFKRun {
		t.Helper()
		untilWithin(t, runWait, what, func() bool { e.moveQueue(); return ok(runNow(t, e, run.ID)) })
		return runNow(t, e, run.ID)
	}
	move("the first issue's review", func(r config.AFKRun) bool { return len(r.Steps) == 1 && r.Steps[0].State == config.StepReviewing })
	if _, err := e.PauseAFK(ctx, run.ID, true); err != nil {
		t.Fatal(err)
	}
	cur := move("the first issue's QA", func(r config.AFKRun) bool { return r.Steps[0].State == config.StepQA })
	if to, err := e.SendBack(ctx, run.ID, "001-store", "Not yet."); err != nil || to != SentToRun {
		t.Fatalf("sent to %q, %v", to, err)
	}
	gitIn(t, cur.Worktree, "switch", "-qc", "elsewhere")
	if _, err := e.PauseAFK(ctx, run.ID, false); err != nil {
		t.Fatal(err)
	}
	cur = move("the run to end or go on", func(r config.AFKRun) bool { return !r.Active() || len(r.Steps) > 1 })
	if cur.Active() || len(cur.Steps) != 1 || !strings.Contains(cur.Reason, "could not be opened again") || !strings.Contains(cur.Reason, "elsewhere") {
		t.Errorf("run %s, %s: %s", cur.State, stepStates(cur), cur.Reason)
	}
}

// WFL-016: once the run's worktree is gone the issue is opened in the project's backlog,
// after its branch was merged; before that it is refused, naming the branch.
func TestSentBackToTheBacklog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if u := boardRow(t, e, root).Unmerged; u == nil || u.Branch != run.Branch || u.SessionID != run.Anchor || u.ToCheck != 2 {
		t.Fatalf("unmerged = %+v", u)
	}
	for _, s := range run.Steps {
		if err := e.ArchiveSession(ctx, s.SessionID, true); err != nil {
			t.Fatal(err)
		}
	}
	if exists(run.Worktree) {
		t.Fatal("the run's worktree is still there")
	}
	if _, err := e.SendBack(ctx, run.ID, "001-store", "Twice."); err == nil || !strings.Contains(err.Error(), run.Branch) {
		t.Errorf("sent back beside an unmerged branch: %v", err)
	}
	gitIn(t, root, "merge", "-q", "--no-edit", run.Branch)
	if u := boardRow(t, e, root).Unmerged; u != nil {
		t.Errorf("merged, and still said not to be: %+v", u)
	}
	to, err := e.SendBack(ctx, run.ID, "001-store", "Twice.")
	if err != nil || to != SentToBacklog {
		t.Fatalf("sent to %q, %v", to, err)
	}
	if text := issueText(t, root, "001-store"); !strings.Contains(text, "status: open") || !strings.HasSuffix(text, "\n\nTwice.\n") {
		t.Errorf("its file:\n%s", text)
	}
	if st := gitIn(t, root, "status", "--porcelain"); st != "" {
		t.Errorf("not committed:\n%s", st)
	}
	if cur := runNow(t, e, run.ID); cur.Active() || stepStates(cur) != "001-store reopened, 002-search qa" {
		t.Errorf("run %s: %s", cur.State, stepStates(cur))
	}
	if plan, err := e.PrepareAFK(ctx, root, ""); err != nil || plan.Problem != "" || plan.Next == nil || plan.Next.ID != "001-store" {
		t.Errorf("the next run: %+v, %v", plan.Next, err)
	}
}

// OQ-040, GUI-016: the Board asks to merge an ended run's branch while an issue it
// finished is open in the project's checkout: not for a run that finished nothing, nor
// once the work arrived as a commit of its own, as a squashed pull request brings it.
func TestWhatWaitsToBeMerged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	unmerged := func() *UnmergedRun { return boardRow(t, e, root).Unmerged }
	if u := unmerged(); u == nil || u.ToCheck != 2 {
		t.Fatalf("unmerged = %+v", u)
	}
	set := func(state string) {
		t.Helper()
		if _, err := e.changeRun(run.ID, func(r *config.AFKRun) error {
			for i := range r.Steps {
				r.Steps[i].State = state
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(config.StepFailed)
	if u := unmerged(); u != nil {
		t.Errorf("a run that finished nothing has %+v to merge", u)
	}
	set(config.StepQADone)
	if u := unmerged(); u == nil || u.ToCheck != 0 {
		t.Errorf("all checked: %+v", u)
	}
	if d, err := e.IssueDetail(ctx, root, "", "001-store"); err != nil || !strings.Contains(d.Locked, "not merged") {
		t.Errorf("locked = %q, %v", d.Locked, err)
	}
	gitIn(t, root, "merge", "-q", "--squash", run.Branch)
	gitIn(t, root, "commit", "-q", "-m", "all of it")
	if u := unmerged(); u != nil {
		t.Errorf("merged as one commit, and still %+v", u)
	}
	if d, err := e.IssueDetail(ctx, root, "", "001-store"); err != nil || d.Locked != "" {
		t.Errorf("locked = %q, %v", d.Locked, err)
	}
	// Sent back after that, it is done again on the run's branch, which has something to
	// merge once more though the checkout's file reads done.
	set(config.StepQA)
	if to, err := e.SendBack(ctx, run.ID, "001-store", "Not twice."); err != nil || to != SentToRun {
		t.Fatalf("sent to %q, %v", to, err)
	}
	run = waitRun(t, e, run.ID)
	if u := unmerged(); u == nil || u.Branch != run.Branch || u.ToCheck != 2 {
		t.Errorf("done again since the merge: %+v, %s", u, stepStates(run))
	}
	if d, err := e.IssueDetail(ctx, root, "", "001-store"); err != nil || !strings.Contains(d.Locked, "not merged") {
		t.Errorf("locked = %q, %v", d.Locked, err)
	}
	if d, err := e.IssueDetail(ctx, root, "", "002-search"); err != nil || d.Locked != "" {
		t.Errorf("the other issue: locked = %q, %v", d.Locked, err)
	}
}
