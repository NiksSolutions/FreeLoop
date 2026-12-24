package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// Sending an issue back after QA (WFL-016). The user says what is still wrong; that goes
// to the end of the issue's file, which is open again, in a commit of its own, so the
// agent that does it again, its review and git history all have it, for every agent alike
// (HRN-001). A run going on does it before its next issue, as a new step with a session
// and a review of its own. A run that has ended goes on for it alone when it is the
// project's last and its worktree is there. Otherwise the issue is open again in the
// project's backlog, for the next run or for a person.

// maxSentBack bounds what the user writes, which goes into a prompt.
const maxSentBack = 8000

// notDoneAgain is the note of an issue sent back whose run ended first.
const notDoneAgain = "Sent back, and the run ended before it was done again."

// sentBackPrompt follows the prompt of an issue that is done again.
const sentBackPrompt = "This issue was done before and the user sent it back after checking it. The section \"" + backlog.SentBackHeading + "\" at the end of its file says what is still wrong; where there are several, the last one counts. Its earlier work is in this branch: change what the section asks for, then mark the issue done again."

// Where an issue sent back went.
const (
	SentToRun     = "run"
	SentToBacklog = "backlog"
)

// SendBack sends an issue that waits for the user's QA back with a note on what is still
// wrong, and says where to: SentToRun, or SentToBacklog.
func (e *Engine) SendBack(ctx context.Context, runID, issue, note string) (string, error) {
	note = strings.TrimSpace(strings.ReplaceAll(note, "\r\n", "\n"))
	switch {
	case note == "":
		return "", errors.New("say what is still wrong")
	case len(note) > maxSentBack:
		return "", fmt.Errorf("the note is longer than %d characters", maxSentBack)
	}
	// Not under a pass over the runs, which may be ending this one.
	e.afkStep.Lock()
	defer e.afkStep.Unlock()
	all, err := e.runs()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == runID })
	if i < 0 {
		return "", errors.New("no such run")
	}
	r := all.Runs[i]
	j := slices.IndexFunc(r.Steps, func(s config.AFKStep) bool { return s.Issue == issue && s.State == config.StepQA })
	if j < 0 {
		return "", errors.New("that issue is not waiting for QA")
	}
	last := !slices.ContainsFunc(all.Runs[i+1:], func(o config.AFKRun) bool { return o.ProjectID == r.ProjectID })
	if !r.Active() {
		on, err := e.canGoOn(ctx, r, last)
		if err != nil {
			return "", err
		}
		if !on {
			if err := e.sendToBacklog(ctx, r, r.Steps[j], note); err != nil {
				return "", err
			}
			return SentToBacklog, e.sentBack(runID, issue, note, config.StepReopened)
		}
	}
	if err := e.sentBack(runID, issue, note, config.StepSentBack); err != nil {
		return "", err
	}
	e.KickRuns()
	return SentToRun, nil
}

// sentBack records a step as sent back, in state; a run that has ended goes on for the
// ones it is to do again.
func (e *Engine) sentBack(runID, issue, note, state string) error {
	return e.changeRunErr(runID, func(r *config.AFKRun) error {
		for i := range r.Steps {
			s := &r.Steps[i]
			if s.Issue != issue || s.State != config.StepQA {
				continue
			}
			s.State, s.SentBack = state, note
			s.Note = strings.TrimSpace(strings.TrimSuffix(s.Note, notDoneAgain))
			if state == config.StepSentBack && !r.Active() {
				r.State, r.SentBackOnly, r.Reason, r.Winding, r.EndedAt = config.RunRunning, true, "", "", time.Time{}
			}
			return nil
		}
		return errors.New("that issue is not waiting for QA")
	})
}

// canGoOn reports whether a run that has ended can go on in its worktree: it is the
// project's last, whose branch the Board shows, and the worktree is there. What the user
// has in it uncommitted is not to be committed as an agent's work, so that is an error.
func (e *Engine) canGoOn(ctx context.Context, r config.AFKRun, last bool) (bool, error) {
	if !last || r.Anchor == "" {
		return false, nil
	}
	anchor, err := e.store.GetSession(ctx, r.Anchor)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if err != nil || anchor.Worktree == "" || !environment.IsDir(anchor.Worktree) {
		return false, nil
	}
	env, err := e.localEnv(anchor.Worktree, nil)
	if err != nil {
		return false, err
	}
	if err := onRunBranch(ctx, env, r); err != nil {
		return false, err
	}
	out, err := gitOK(ctx, env, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(out) != "" {
		return false, fmt.Errorf("the run's worktree %s has uncommitted changes; commit or discard them first", anchor.Worktree)
	}
	return true, nil
}

// onRunBranch says why the run's worktree env is not one the run can commit in.
func onRunBranch(ctx context.Context, env environment.Environment, r config.AFKRun) error {
	if why := blocked(ctx, env); why != "" {
		return errors.New(why)
	}
	head, _ := git(ctx, env, "symbolic-ref", "--quiet", "--short", "HEAD")
	if head = strings.TrimSpace(head); head != r.Branch {
		if head == "" {
			head = "no branch"
		}
		return fmt.Errorf("the run's worktree is on %s, not on the run's branch %s", head, r.Branch)
	}
	return nil
}

// reopenInRun opens an issue the user sent back again, in the run's worktree env. A run
// cut off after its commit finds that done.
func (e *Engine) reopenInRun(ctx context.Context, env environment.Environment, r config.AFKRun, s config.AFKStep) error {
	if err := onRunBranch(ctx, env, r); err != nil {
		return err
	}
	return sendBackFile(ctx, env, s, s.SentBack)
}

// sendToBacklog opens an issue again in the project's checkout. It refuses while the
// run's branch holds the work and is not merged there: the issue would be done again from
// a checkout without it.
func (e *Engine) sendToBacklog(ctx context.Context, r config.AFKRun, s config.AFKStep, note string) error {
	project, err := e.store.GetProject(ctx, r.ProjectID)
	if err != nil {
		return err
	}
	if !project.Trusted {
		return errors.New("the backlog is changed only in a trusted project")
	}
	env, err := e.projectGit(ctx, project)
	if err != nil {
		return err
	}
	if why := blocked(ctx, env); why != "" {
		return errors.New(why)
	}
	if !arrived(env, r, s) && branchUnmerged(ctx, env, r.Branch) {
		return fmt.Errorf("its work is on %s, which is not merged yet, and the run cannot go on for it; merge the branch first, then send the issue back", r.Branch)
	}
	return sendBackFile(ctx, env, s, note)
}

// sendBackFile writes the note to an issue's file, open again, and commits it alone.
func sendBackFile(ctx context.Context, env environment.Environment, s config.AFKStep, note string) error {
	b, err := env.FS().ReadFile(s.Path)
	if err != nil {
		return fmt.Errorf("%s cannot be read, it may have been archived: %w", s.Path, err)
	}
	if backlog.ParseIssue(s.Path, b).Status == backlog.StatusOpen && strings.HasSuffix(strings.TrimSpace(backlog.Body(b)), note) {
		if out, ok := git(ctx, env, "status", "--porcelain", "--", s.Path); ok && strings.TrimSpace(out) == "" {
			return nil
		}
	} else {
		if err := committedAsIs(ctx, env, s.Path); err != nil {
			return err
		}
		out, err := backlog.SendBack(b, note, time.Now())
		if err != nil {
			return fmt.Errorf("%s: %w", s.Path, err)
		}
		if err := env.FS().WriteFile(s.Path, out); err != nil {
			return err
		}
	}
	return commitBacklogFiles(ctx, env, "Send back "+s.Issue+"\n\n"+note, s.Path)
}
