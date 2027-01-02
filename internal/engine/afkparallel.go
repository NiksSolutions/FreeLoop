package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// A run of several issues at once (WFL-007). The run has a branch and worktree of its
// own, made before any issue with a session of the run's that sends no prompt (the
// run's anchor: the project's setup runs for it, and the user merges the run's branch
// from its Diff tab after QA, OQ-040). Each unblocked issue, up to the run's number
// and the room the queue has, works in a fresh worktree branched from the run's
// branch as it then stands. An issue that is done and reviewed is brought into the
// run's branch, one at a time, in the order the reviews ended: by a fast-forward
// here, when the run's branch has not moved since the issue branched off, since that
// tree is the one its session tested and its review read; otherwise by a merge
// session, queued like an issue's and run as one (the run's profile, model, effort,
// mode, environment and rules) in the run's worktree, which merges, resolves what
// conflicts, runs the tests and commits (OQ-042). Whether it did is read from git,
// not from the agent, for every agent alike (HRN-001). Only once in the run's branch
// does an issue wait for the user's QA, and only then are the issues it blocked
// ready, since the next issues are picked from the backlog as the run's branch has
// it.

// MergeTag marks the sessions that merge an issue's branch into a run's branch.
const MergeTag = "merge"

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
			e.followReview(ctx, cur, *s, w, now)
		case s.State == config.StepMerging:
			e.followMerge(ctx, cur, *s, anchor, w, now)
		}
	}
	// A paused run starts nothing new, an issue or a merge; what is in flight went on.
	if cur, ok := e.activeRun(r.ID); ok && cur.State == config.RunRunning {
		e.mergeReviewed(ctx, cur, anchor, w)
	}
	// Before the run may end on its last issue.
	if cur, ok := e.activeRun(r.ID); ok {
		e.archiveMerged(ctx, cur)
	}
	for {
		cur, ok := e.activeRun(r.ID)
		if !ok || cur.Winding != "" || cur.State != config.RunRunning || cur.InProgress() >= cur.AtOnce {
			break
		}
		e.nextIssue(ctx, cur, w, now)
		if after, ok := e.activeRun(r.ID); !ok || len(after.Steps) == len(cur.Steps) {
			break
		}
	}
	if cur, ok := e.activeRun(r.ID); ok && cur.Winding != "" {
		e.windDown(cur)
	}
	if _, ok := e.activeRun(r.ID); !ok {
		e.unqueueRun(r.ID)
	}
}

// windDown moves a run that met a failure towards its end: an issue whose session
// has not started is taken back, so nothing new starts; the issues in flight go on,
// are reviewed and merged as usual; and with none left the run stops with the reason
// it is winding down for.
func (e *Engine) windDown(r config.AFKRun) {
	if q, err := e.Queue(); err == nil {
		for _, s := range r.Steps {
			if s.State != config.StepWorking || s.SessionID != "" || s.Starting {
				continue
			}
			if !slices.ContainsFunc(q.Tasks, func(t config.Task) bool { return t.ID == s.TaskID && t.State == config.TaskWaiting }) {
				continue
			}
			if _, err := e.RemoveTask(s.TaskID); err != nil {
				afkWarn(err)
				continue
			}
			afkWarn(e.changeRunErr(r.ID, func(r *config.AFKRun) error { r.Drop(s); return nil }))
		}
	}
	if cur, ok := e.activeRun(r.ID); ok && cur.InProgress() == 0 {
		e.endRunNow(r.ID, config.RunStopped, cur.Winding)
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
		if errors.Is(perr, store.ErrProjectNotFound) {
			return stop("Its project is gone.")
		}
		if perr != nil {
			return session.Session{}, false
		}
		// Not beside a session of the queue's (makeSession), whose checkout can take long: the
		// loop does not wait for it, and looks again once it is made.
		if !e.making.TryLock() {
			return session.Session{}, false
		}
		defer e.making.Unlock()
		anchor, err = e.CreateSession(ctx, CreateSessionRequest{Title: "AFK run: " + project.Name, ProjectRoot: project.Root, ProfileID: r.ProfileID, Worktree: true,
			Mode: r.Mode, EnvironmentID: r.EnvironmentID, outside: r.Outside, Workflow: r.WorkflowID, doing: true, id: r.Anchor})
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

// archiveMerged archives the session of each issue that is in the run's branch, and
// its review with it, through the path archiving takes: its worktree, which holds
// nothing the run's branch lacks and is stale from then on, is removed, and its
// branch kept. A worktree that holds something uncommitted stays, and the step says
// so. An issue that failed or was not merged keeps its session as it is, and so do
// the run's own session and the merge sessions, in the run's worktree, where a fix
// after QA belongs.
func (e *Engine) archiveMerged(ctx context.Context, r config.AFKRun) {
	for _, s := range r.Steps {
		if s.Merge == "" || s.Archived || s.SessionID == "" || s.State == config.StepFailed || s.InProgress() {
			continue
		}
		note := ""
		switch err := e.ArchiveSession(ctx, s.SessionID, true); {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			// Looked at again on the next tick.
			afkWarn(fmt.Errorf("archive the session of %s: %w", s.Issue, err))
			continue
		default:
			if ses, err := e.store.GetSession(ctx, s.SessionID); err == nil && ses.Worktree != "" && environment.IsDir(ses.Worktree) {
				note = "Its worktree was kept, since it holds something uncommitted: " + ses.Worktree + "."
			}
		}
		afkWarn(e.changeRunErr(r.ID, func(r *config.AFKRun) error {
			for i := range r.Steps {
				if st := &r.Steps[i]; st.SessionID == s.SessionID && st.Merge != "" {
					st.Archived, st.Note = true, strings.TrimSpace(st.Note+" "+note)
				}
			}
			return nil
		}))
	}
}

// blockersIn reports whether what blocks an issue is done in the run's branch as it is
// committed, which the issue's branch starts from. The run's worktree alone does not
// say: while a merge session works there, a blocker's file can read done with its merge
// in conflict or not committed yet.
func (e *Engine) blockersIn(ctx context.Context, root, branch string, issues []backlog.Item, id string) bool {
	i := slices.IndexFunc(issues, func(it backlog.Item) bool { return it.ID == id })
	if i < 0 {
		return false
	}
	if len(issues[i].BlockedBy) == 0 {
		return true
	}
	env, err := e.localEnv(root, nil)
	if err != nil || blocked(ctx, env) != "" {
		return false
	}
	for _, by := range issues[i].BlockedBy {
		j := slices.IndexFunc(issues, func(it backlog.Item) bool { return it.ID == by })
		if j < 0 {
			return false
		}
		b, ok := git(ctx, env, "show", "refs/heads/"+branch+":"+issues[j].Path)
		if !ok || backlog.ParseIssue(issues[j].Path, []byte(b)).Status != backlog.StatusDone {
			return false
		}
	}
	return true
}

// errNeedsMerge says an issue's branch cannot be fast-forwarded into the run's.
var errNeedsMerge = errors.New("needs a merge")

// mergeReviewed brings the issues that are done and reviewed into the run's branch,
// one at a time, in the order their reviews ended: fast-forwarded where that can
// be, and otherwise handed to a merge session, behind which the rest wait.
func (e *Engine) mergeReviewed(ctx context.Context, r config.AFKRun, anchor session.Session, w config.Workflow) {
	var ready []config.AFKStep
	for _, s := range r.Steps {
		switch s.State {
		case config.StepMerging:
			return
		case config.StepToMerge:
			ready = append(ready, s)
		}
	}
	if len(ready) == 0 {
		return
	}
	// Once a merge fails the project's check, one onto it would fail with it, after a
	// session and its rounds.
	if i := slices.IndexFunc(r.Steps, func(s config.AFKStep) bool { return s.State == config.StepFailed && s.Merge != "" }); i >= 0 && r.Winding != "" {
		for _, s := range ready {
			e.failMerge(r, s, "the project's check does not pass on the run's branch since "+r.Steps[i].Issue+" was merged into it")
		}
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
		if errors.Is(err, errNeedsMerge) {
			// The step is saved as merging before its task is made, and a save that
			// fails makes none: a second merge session would be a second paid one.
			if err := e.trySetStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
				st.State, st.Starting, st.Branch = config.StepMerging, true, branch
			}); err != nil {
				afkWarn(err)
				return
			}
			s.Branch = branch
			e.queueMerge(ctx, r, s, w, env)
			return
		}
		if err != nil {
			e.failMerge(r, s, "it could not be brought into the run's branch: "+err.Error())
			return
		}
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.State, st.Merge, st.Branch = config.StepQA, config.MergeFastForward, branch
		})
	}
	e.KickRuns()
}

// failMerge has the run wind down at an issue that is done and reviewed and could
// not be brought into the run's branch; its branch, worktree and session stay.
func (e *Engine) failMerge(r config.AFKRun, s config.AFKStep, why string) {
	e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
		st.State, st.Starting, st.Note = config.StepFailed, false, strings.TrimSpace(st.Note+" Done and reviewed, but not merged: "+why+".")
		failRun(r, fmt.Sprintf("%s is done and reviewed, but its branch %s is not in the run's branch %s: %s. The branch is kept.", s.Issue, cmp.Or(st.Branch, "(unknown)"), r.Branch, why))
	})
}

// failMergedCheck has the run wind down at an issue that git says is merged and whose merge
// does not pass the project's check: the next issues would start from it (HRN-024). The
// merge stays, for the user to look at, and the issue is open again on the run's branch.
func (e *Engine) failMergedCheck(ctx context.Context, env environment.Environment, r config.AFKRun, s config.AFKStep, sid, why string) {
	again := openAgain(ctx, env, s)
	e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
		st.State, st.Merge, st.MergeID = config.StepFailed, config.MergeSession, cmp.Or(st.MergeID, sid)
		st.Note = strings.TrimSpace(st.Note + " Merged into the run's branch, but " + why + ". " + again)
		failRun(r, fmt.Sprintf("%s is merged into the run's branch %s, but %s; see its merge session for more. %s", s.Issue, r.Branch, why, again))
	})
	e.KickRuns()
}

// mergeTitle starts the title of an issue's merge task and session; again for the
// second one, after the first was cut off, so that the two are told apart.
func mergeTitle(issue string, again bool) string {
	if again {
		return "Merge " + issue + " again: "
	}
	return "Merge " + issue + ": "
}

// cutOff reports a session whose last turn was stopped rather than ended by its
// agent: the app quit or was killed under it, which the next start records as a
// turn cancelled, or someone stopped it.
func (e *Engine) cutOff(ctx context.Context, sid string) bool {
	stop, found := "", false
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		if ev.Type != event.TurnEnded {
			return false
		}
		var d event.TurnEndedData
		if json.Unmarshal(ev.Data, &d) == nil {
			stop, found = d.StopReason, true
		}
		return true
	})
	return err == nil && found && harness.StopReason(stop) == harness.StopCancelled
}

// queueMerge queues the merge session of a step saved as merging and Starting, and
// records its task.
func (e *Engine) queueMerge(ctx context.Context, r config.AFKRun, s config.AFKStep, w config.Workflow, env environment.Environment) {
	b, _ := env.FS().ReadFile(s.Path)
	prompt := config.Render(w.MergePrompt(), map[string]string{
		"backlog": w.BacklogDir(), "issue": s.Path, "issueText": strings.TrimSpace(backlog.Body(b)), "branch": s.Branch, "runBranch": r.Branch,
	})
	q, err := e.AddTask(config.Task{
		Title: mergeTitle(s.Label(), s.MergeRetried) + s.Title, Prompt: strings.TrimSpace(prompt), ProjectRoot: r.ProjectRoot, ProfileID: r.ProfileID,
		Mode: r.Mode, EnvironmentID: r.EnvironmentID, Workflow: r.WorkflowID, Allow: slices.Clone(r.Allow), RunID: r.ID, Tags: []string{AFKTag, MergeTag},
		ModelOption: r.ModelOption, Model: r.Model, EffortOption: r.EffortOption, Effort: r.Effort, ShareWorktreeOf: r.Anchor,
	})
	if err != nil {
		e.failMerge(r, s, "its merge could not be queued: "+err.Error())
		return
	}
	task := q.Tasks[len(q.Tasks)-1].ID
	e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.MergeTask, st.Starting = task, false })
}

// followMerge follows an issue's merge session through the queue's task. When the
// session has ended, git says whether the issue is merged: its branch is in the
// run's branch, no merge is in progress and nothing tracked is uncommitted in the
// run's worktree. A session that ends without that is a failed merge, unless it stopped
// at a limit of its agent's account, after whose reset it goes on, or was cut off, when
// one more merge session finishes what it left.
func (e *Engine) followMerge(ctx context.Context, r config.AFKRun, s config.AFKStep, anchor session.Session, w config.Workflow, now time.Time) {
	q, err := e.Queue()
	if err != nil {
		return
	}
	env, err := e.localEnv(anchor.Worktree, nil)
	if err != nil {
		e.failMerge(r, s, "the run's worktree cannot be read: "+err.Error())
		return
	}
	if s.Starting {
		// Saved before its task was made, and the run was cut off since: the task the
		// queue has for it, or one.
		if i := slices.IndexFunc(q.Tasks, func(t config.Task) bool {
			return t.RunID == r.ID && strings.HasPrefix(t.Title, mergeTitle(s.Label(), s.MergeRetried))
		}); i >= 0 {
			task := q.Tasks[i].ID
			e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.MergeTask, st.Starting = task, false })
		} else {
			e.queueMerge(ctx, r, s, w, env)
		}
		e.KickRuns()
		return
	}
	i := slices.IndexFunc(q.Tasks, func(t config.Task) bool { return t.ID == s.MergeTask })
	if i < 0 {
		e.failMerge(r, s, "its merge's task was taken off the queue")
		return
	}
	t := q.Tasks[i]
	e.mergeWaits(r.ID, s, q, t)
	// goesOnLater reports a session that stopped at a limit and goes on after the reset;
	// limit is one with no reset to wait for.
	limit := ""
	goesOnLater := func() bool {
		later, stop, err := e.goOnLater(ctx, t)
		switch {
		case err != nil:
			return true // not known now: the next tick reads again
		case later.State == config.TaskWaiting:
			e.mergeWaits(r.ID, s, q, later)
			return true
		case stop != nil:
			limit = stop.why
		}
		return false
	}
	switch t.State {
	case config.TaskWaiting:
		// As for an issue: a budget reached stops the run rather than wait for a new
		// period, and one that cannot be read waits.
		budgets, err := e.budgetStates(ctx, now)
		if err != nil {
			return
		}
		if note := budgetHeld(budgets, r.ProfileID); note != "" {
			e.RemoveTask(t.ID)
			why := "a budget is reached, " + note
			if t.GoOn {
				why = "its merge session " + notContinued + note
			}
			e.failMerge(r, s, why)
		}
	case config.TaskFailed, config.TaskDone:
		if e.askedCheckGoesOn(t.SessionID) {
			return
		}
		// However its session ended, git says whether the issue is merged, and then the
		// project's check, if it has one, whether the merge holds.
		why := merged(ctx, env, r.Branch, s.Branch)
		unchecked := ""
		if why == leftUncommitted {
			// A check may write files, as one that formats does, and one that passed says
			// that the merge holds with what lies there.
			if fails, again := e.lastCheck(ctx, t.SessionID); fails == "" && !again {
				if err := e.commitChecked(ctx, env, s, t.SessionID); err != nil {
					why = "what it left could not be committed: " + err.Error()
				} else if why = merged(ctx, env, r.Branch, s.Branch); why == "" {
					unchecked = "Its merge left changes uncommitted with which the project's check passed; the run committed them."
				}
			}
		}
		if why == "" {
			note, fails, wait := e.checkHolds(ctx, r, t.SessionID)
			if wait {
				return
			}
			unchecked = strings.TrimSpace(unchecked + " " + note)
			if fails != "" {
				if goesOnLater() {
					return
				}
				if limit != "" {
					fails += ": " + limit
				}
				e.stopFinished(t.SessionID)
				e.failMergedCheck(ctx, env, r, s, t.SessionID, fails)
				return
			}
		}
		if why != "" && goesOnLater() {
			return
		}
		e.stopFinished(t.SessionID)
		if why == "" {
			e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
				st.State, st.Merge, st.MergeID = config.StepQA, config.MergeSession, cmp.Or(st.MergeID, t.SessionID)
				if !strings.Contains(st.Note, unchecked) {
					st.Note = strings.TrimSpace(st.Note + " " + unchecked)
				}
			})
			e.KickRuns()
			return
		}
		// A merge session cut off, as by the app stopping under it, may have left the
		// merge half done in the run's worktree: one more finishes it, once. The step
		// is saved as starting again before that session's task is made.
		if !s.MergeRetried && e.cutOff(ctx, t.SessionID) {
			if err := e.trySetStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
				st.MergeRetried, st.Starting, st.MergeTask, st.MergeID, st.MergeBefore = true, true, "", "", cmp.Or(t.SessionID, st.MergeID)
				st.Note = strings.TrimSpace(st.Note + " Its merge session was cut off; another finishes the merge.")
			}); err != nil {
				afkWarn(err)
				return
			}
			s.MergeRetried = true
			e.queueMerge(ctx, r, s, w, env)
			e.KickRuns()
			return
		}
		if t.State == config.TaskFailed {
			e.failMerge(r, s, "its merge session failed ("+cmp.Or(t.Note, limit, "see the session")+") and "+why)
			return
		}
		e.failMerge(r, s, "its merge session ended and "+why)
	}
}

// mergeWaits records what an issue's merge task waits for, and its session once it has one:
// while the task is being started, its session may not be made yet.
func (e *Engine) mergeWaits(id string, s config.AFKStep, q config.Queue, t config.Task) {
	waiting, sid := waitsFor(q, t), s.MergeID
	if t.State != config.TaskWaiting && !t.Starting || t.GoOn {
		sid = cmp.Or(sid, t.SessionID)
	}
	if waiting != s.Waiting || sid != s.MergeID {
		e.setStep(id, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.Waiting, st.MergeID = waiting, sid })
	}
}

// commitChecked commits what a merge session left uncommitted in the run's worktree env,
// tracked files alone: the others were there for the check too, and merged leaves them be.
func (e *Engine) commitChecked(ctx context.Context, env environment.Environment, s config.AFKStep, sid string) error {
	before, _ := git(ctx, env, "rev-parse", "--verify", "--quiet", "HEAD")
	if err := gitOKWaiting(ctx, env, "add", "--update"); err != nil {
		return fmt.Errorf("git add: %w", err)
	}
	if err := gitOKWaiting(ctx, env, "commit", "--quiet", "-m", "Merge "+s.Label()+": what the project's check passed with"); err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	e.committed(ctx, sid, env, strings.TrimSpace(before))
	return nil
}

// leftUncommitted is what merged says of a merge that is made and not all committed.
const leftUncommitted = "the run's worktree has uncommitted changes"

// merged says why an issue's branch does not count as merged into the run's branch
// in the run's worktree env; empty when it does.
func merged(ctx context.Context, env environment.Environment, run, issue string) string {
	if why := blocked(ctx, env); why != "" {
		return why
	}
	_, code, ok := gitCode(ctx, env, "merge-base", "--is-ancestor", "refs/heads/"+issue, "refs/heads/"+run)
	switch {
	case !ok || code > 1:
		return "git could not compare the branches"
	case code == 1:
		return "the branch is not in the run's branch"
	}
	if _, ok := git(ctx, env, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); ok {
		return "a merge is still in progress in the run's worktree"
	}
	out, ok := git(ctx, env, "status", "--porcelain", "--untracked-files=no", "--ignore-submodules=dirty")
	switch {
	case !ok:
		return "git could not say what is uncommitted in the run's worktree"
	case strings.TrimSpace(out) != "":
		return leftUncommitted
	}
	return ""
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
	if _, err := gitWrite(ctx, env, "merge", "--ff-only", "--quiet", issue); err != nil {
		return branch, fmt.Errorf("git merge --ff-only: %w", err)
	}
	return branch, nil
}
