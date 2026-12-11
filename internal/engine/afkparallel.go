package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// A run of several issues at once (WFL-007). The run has a branch and worktree of its
// own, made before any issue with a session of the run's that sends no prompt (the
// run's anchor: the project's setup runs for it, and the user merges the run's branch
// from its Diff tab after QA, OQ-040). Each unblocked issue, up to the run's number
// and the room the queue has, works in a fresh worktree branched from the run's
// branch as it then stands. An issue that is done and reviewed is brought into the
// run's branch: by a fast-forward here, when the run's branch has not moved since the
// issue branched off, since that tree is the one its session tested and its review
// read. Only then does it wait for the user's QA, and only then are the issues it
// blocked ready, since the next issues are picked from the backlog as the run's
// branch has it. A branch that needs a merge stops the run until a merge session
// does it (issue 126).

// stepParallel moves a run of several issues at once on: its worktree first, then
// each issue in progress, then what is reviewed into the run's branch, then as many
// new issues as it has room for.
func (e *Engine) stepParallel(ctx context.Context, r config.AFKRun, w config.Workflow, now time.Time) {
	anchor, ok := e.runWorktree(ctx, r)
	if !ok {
		return
	}
	issues := make([]string, 0, len(r.Steps))
	for _, s := range r.Steps {
		if s.InProgress() {
			issues = append(issues, s.Issue)
		}
	}
	for _, issue := range issues {
		// Read again each time: the step before may have ended the run.
		cur, ok := e.activeRun(r.ID)
		if !ok {
			break
		}
		s := cur.Step(issue)
		switch {
		case s == nil:
		case s.State == config.StepWorking:
			e.followIssue(ctx, cur, *s, w, now)
		case s.State == config.StepReviewing:
			e.followReview(ctx, cur, *s, w)
		}
	}
	// A paused run starts nothing new, an issue or a merge; what is in flight went on.
	if cur, ok := e.activeRun(r.ID); ok && cur.State == config.RunRunning {
		e.mergeReviewed(ctx, cur, anchor)
	}
	for {
		cur, ok := e.activeRun(r.ID)
		if !ok || cur.State != config.RunRunning || cur.InProgress() >= cur.AtOnce {
			break
		}
		e.nextIssue(ctx, cur, w, now)
		if after, ok := e.activeRun(r.ID); !ok || len(after.Steps) == len(cur.Steps) {
			break
		}
	}
	if _, ok := e.activeRun(r.ID); !ok {
		e.unqueueRun(r.ID)
	}
}

// activeRun is the run as saved, when it is still going on.
func (e *Engine) activeRun(id string) (config.AFKRun, bool) {
	all, err := e.runs()
	if err != nil {
		return config.AFKRun{}, false
	}
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == id })
	if i < 0 || !all.Runs[i].Active() {
		return config.AFKRun{}, false
	}
	return all.Runs[i], true
}

// unqueueRun takes an ended run's tasks that have not started off the queue: nothing
// follows their sessions any more.
func (e *Engine) unqueueRun(id string) {
	q, err := e.Queue()
	if err != nil {
		return
	}
	for _, t := range q.Tasks {
		if t.RunID == id && t.State == config.TaskWaiting {
			_, rerr := e.RemoveTask(t.ID)
			afkWarn(rerr)
		}
	}
}

// runWorktree is the worktree of a run of several issues at once, as the session
// that has it, made on the first tick. It reports false while the worktree is not
// ready (its setup is running, or the run could not be read) and when it ended the
// run. The session's ID is saved before the session is made, so a run cut off
// between the two makes one worktree.
func (e *Engine) runWorktree(ctx context.Context, r config.AFKRun) (session.Session, bool) {
	stop := func(reason string) (session.Session, bool) {
		e.endRunNow(r.ID, config.RunStopped, reason)
		e.unqueueRun(r.ID)
		return session.Session{}, false
	}
	if r.Anchor == "" {
		id := session.NewID(time.Now())
		if err := e.changeRunErr(r.ID, func(r *config.AFKRun) error { r.Anchor = id; return nil }); err != nil {
			afkWarn(err)
			return session.Session{}, false
		}
		r.Anchor = id
	}
	anchor, err := e.store.GetSession(ctx, r.Anchor)
	switch {
	case err == nil:
	case !errors.Is(err, store.ErrNotFound):
		// Not known now: the next tick reads again.
		return session.Session{}, false
	case r.Worktree != "":
		return stop("Its worktree is gone.")
	default:
		project, perr := e.store.GetProject(ctx, r.ProjectID)
		if perr != nil {
			return stop("Its project is gone.")
		}
		anchor, err = e.CreateSession(ctx, CreateSessionRequest{Title: "AFK run: " + project.Name, ProjectRoot: project.Root, ProfileID: r.ProfileID, Worktree: true,
			Mode: r.Mode, EnvironmentID: r.EnvironmentID, Workflow: r.WorkflowID, doing: true, id: r.Anchor})
		if err != nil {
			return stop("Its worktree could not be made: " + err.Error())
		}
		e.SetTags(ctx, anchor.ID, []string{AFKTag})
		e.emit(anchor.ID, event.Notice, event.NoticeData{Message: "This session holds an AFK run's branch and worktree. Each issue works in a worktree of its own and is brought into this branch when it is done and reviewed; merge the branch from the Diff tab after your QA."})
	}
	if anchor.Worktree == "" {
		return stop("Its session has no worktree.")
	}
	if r.Worktree == "" {
		if err := e.changeRunErr(r.ID, func(r *config.AFKRun) error {
			r.Worktree, r.Branch = anchor.Worktree, anchor.OwnBranch()
			return nil
		}); err != nil {
			afkWarn(err)
			return session.Session{}, false
		}
	}
	if !environment.IsDir(anchor.Worktree) {
		return stop("Its worktree is gone.")
	}
	// The issues branch from it, and a merge runs the tests in it: set up first.
	done, err := e.setupEnded(anchor.ID)
	if !done {
		return session.Session{}, false
	}
	if err != nil {
		return stop("The setup of the run's worktree failed: " + err.Error())
	}
	return anchor, true
}

// errNeedsMerge says an issue's branch cannot be fast-forwarded into the run's.
var errNeedsMerge = errors.New("needs a merge")

// mergeReviewed brings the issues that are done and reviewed into the run's branch,
// one at a time, in the order their reviews ended. One that cannot be fast-forwarded
// stops the run, and keeps its branch, worktree and session.
func (e *Engine) mergeReviewed(ctx context.Context, r config.AFKRun, anchor session.Session) {
	var ready []config.AFKStep
	for _, s := range r.Steps {
		if s.State == config.StepToMerge {
			ready = append(ready, s)
		}
	}
	if len(ready) == 0 {
		return
	}
	slices.SortStableFunc(ready, func(a, b config.AFKStep) int { return a.EndedAt.Compare(b.EndedAt) })
	env, err := e.localEnv(anchor.Worktree, nil)
	if err != nil {
		e.endRunNow(r.ID, config.RunStopped, "The run's worktree cannot be read: "+err.Error())
		return
	}
	for _, s := range ready {
		branch, err := e.fastForward(ctx, env, r, s)
		if err != nil {
			note, reason := "it could not be brought into the run's branch: "+err.Error(), fmt.Sprintf("%s could not be brought into the run's branch %s: %v", s.Issue, r.Branch, err)
			if errors.Is(err, errNeedsMerge) {
				note = fmt.Sprintf("done and reviewed on %s, which needs a merge into the run's branch", branch)
				reason = fmt.Sprintf("%s is done and reviewed, but its branch %s cannot be fast-forwarded into the run's branch %s, which has moved since: it needs a merge.", s.Issue, branch, r.Branch)
			}
			e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
				st.State, st.Note = config.StepFailed, strings.TrimSpace(st.Note+" "+note)
				endRun(r, config.RunStopped, reason)
			})
			return
		}
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.State, st.Merge, st.Branch = config.StepQA, config.MergeFastForward, branch
		})
	}
	e.KickRuns()
}

// fastForward moves the run's branch, in the run's worktree env, forward to an
// issue's branch, and returns that branch. A branch already in the run's branch
// counts, so a run cut off after the move and before the save of it does not stop.
// errNeedsMerge when the run's branch has moved since the issue branched off.
func (e *Engine) fastForward(ctx context.Context, env environment.Environment, r config.AFKRun, s config.AFKStep) (string, error) {
	branch := s.Branch
	if branch == "" {
		ses, err := e.store.GetSession(ctx, s.SessionID)
		if err != nil {
			return "", errors.New("its session is gone")
		}
		branch = ses.OwnBranch()
	}
	if branch == "" || r.Branch == "" {
		return branch, errors.New("its branch is not known")
	}
	if why := blocked(ctx, env); why != "" {
		return branch, errors.New(why)
	}
	// By their full names, so a branch named like an option or a tag is still this one.
	run, issue := "refs/heads/"+r.Branch, "refs/heads/"+branch
	for _, ref := range []string{run, issue} {
		if _, ok := git(ctx, env, "rev-parse", "--verify", "--quiet", ref); !ok {
			return branch, fmt.Errorf("the branch %s is gone", strings.TrimPrefix(ref, "refs/heads/"))
		}
	}
	if _, code, ok := gitCode(ctx, env, "merge-base", "--is-ancestor", issue, run); ok && code == 0 {
		return branch, nil
	}
	_, code, ok := gitCode(ctx, env, "merge-base", "--is-ancestor", run, issue)
	switch {
	case !ok || code > 1:
		return branch, errors.New("git could not compare the branches")
	case code == 1:
		return branch, errNeedsMerge
	}
	head, _ := git(ctx, env, "symbolic-ref", "--quiet", "--short", "HEAD")
	if strings.TrimSpace(head) != r.Branch {
		return branch, fmt.Errorf("the run's worktree is on %s, not on the run's branch", cmp.Or(strings.TrimSpace(head), "no branch"))
	}
	if out, _ := git(ctx, env, "status", "--porcelain", "--untracked-files=no", "--ignore-submodules=dirty"); strings.TrimSpace(out) != "" {
		return branch, errors.New("the run's worktree has uncommitted changes")
	}
	if _, err := gitOK(ctx, env, "merge", "--ff-only", "--quiet", issue); err != nil {
		return branch, fmt.Errorf("git merge --ff-only: %w", err)
	}
	return branch, nil
}
