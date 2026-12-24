package engine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// A workflow's backlog (WFL-004): PRDs and issues as Markdown files in a project
// folder agents write like any other (OQ-039). The app reads them only in a trusted
// project (SEC-006), through the environment (ENV-001), since what they say goes into
// prompts that run unattended.

const (
	// maxBacklogFiles bounds what one read of a backlog looks at.
	maxBacklogFiles = 500
	// maxBacklogFile bounds one file; a bigger one is not an issue.
	maxBacklogFile = 256 << 10
)

// BacklogInfo is a project's backlog as the Board shows it.
type BacklogInfo struct {
	ProjectID    string `json:"projectId"`
	ProjectRoot  string `json:"projectRoot"`
	ProjectName  string `json:"projectName"`
	WorkflowID   string `json:"workflowId"`
	WorkflowName string `json:"workflowName"`
	// Trusted says the project is trusted, so its backlog was read. An untrusted project
	// with a backlog folder has a row with nothing in it, for the user to trust it by.
	Trusted bool           `json:"trusted"`
	Folder  string         `json:"folder"`
	Issues  []backlog.Item `json:"issues"`
	PRDs    []backlog.PRD  `json:"prds"`
	// Finished counts the files "Archive finished" would move, FinishedPRDs those of them
	// that are PRDs, and KeptDone the done issues it would leave, since an open one still
	// names them.
	Finished     int `json:"finished"`
	FinishedPRDs int `json:"finishedPrds"`
	KeptDone     int `json:"keptDone"`
	// Uncommitted says the backlog has changes git has not committed, which a run,
	// working from the last commit, would not see.
	Uncommitted bool `json:"uncommitted"`
	// Run is the project's AFK run going on, or its last one (WFL-005), and RunCost
	// what it cost (WFL-015).
	Run     *config.AFKRun `json:"run"`
	RunCost *RunCost       `json:"runCost"`
	// Unmerged is the branch of that run once it has ended, while an issue it finished is
	// not done in what the project has checked out; nil when nothing waits to be merged.
	Unmerged *UnmergedRun `json:"unmerged"`
}

// UnmergedRun is an ended run's branch that the user has yet to merge (OQ-040).
type UnmergedRun struct {
	Branch string `json:"branch"`
	// SessionID is the session that holds the branch, which MergeWorktree is given; empty
	// when it is gone.
	SessionID string `json:"sessionId"`
	// ToCheck counts its issues that still wait for the user's QA.
	ToCheck int `json:"toCheck"`
}

// readBacklog reads a backlog folder through env. A missing folder is an empty
// backlog.
func readBacklog(env environment.Environment, folder string) ([]backlog.Issue, []backlog.PRD, error) {
	read := func(sub string, each func(rel string, b []byte)) error {
		dir := path.Join(folder, sub)
		entries, err := env.FS().ReadDir(dir)
		if err != nil {
			if _, statErr := env.FS().Stat(dir); statErr != nil {
				return nil
			}
			return err
		}
		n := 0
		for _, fi := range entries {
			if fi.IsDir || !strings.HasSuffix(fi.Name, ".md") || strings.HasPrefix(fi.Name, ".") || fi.Size > maxBacklogFile {
				continue
			}
			if n++; n > maxBacklogFiles {
				return fmt.Errorf("%s holds more than %d files", dir, maxBacklogFiles)
			}
			rel := path.Join(dir, fi.Name)
			b, err := env.FS().ReadFile(rel)
			if err != nil {
				continue
			}
			each(rel, b)
		}
		return nil
	}
	var issues []backlog.Issue
	var prds []backlog.PRD
	if err := read(backlog.IssuesDir, func(rel string, b []byte) { issues = append(issues, backlog.ParseIssue(rel, b)) }); err != nil {
		return nil, nil, err
	}
	if err := read(backlog.PRDsDir, func(rel string, b []byte) { prds = append(prds, backlog.ParsePRD(rel, b)) }); err != nil {
		return nil, nil, err
	}
	slices.SortFunc(prds, func(a, b backlog.PRD) int { return strings.Compare(a.ID, b.ID) })
	return issues, prds, nil
}

// projectBacklog reads the backlog of a workflow in the folder root, which is a
// trusted project's checkout or a worktree of it.
func (e *Engine) projectBacklog(ctx context.Context, project session.Project, root string, w config.Workflow) (BacklogInfo, error) {
	info := BacklogInfo{ProjectID: project.ID, ProjectRoot: project.Root, ProjectName: project.Name, WorkflowID: w.ID, WorkflowName: w.Name, Folder: w.BacklogDir(), Issues: []backlog.Item{}, PRDs: []backlog.PRD{}}
	if !project.Trusted {
		return info, errors.New("the backlog is read only in a trusted project")
	}
	info.Trusted = true
	env, err := e.localEnv(root, nil)
	if err != nil {
		return info, err
	}
	issues, prds, err := readBacklog(env, w.BacklogDir())
	if err != nil {
		return info, err
	}
	info.Issues, info.PRDs = backlog.Analyze(issues), prds
	if info.PRDs == nil {
		info.PRDs = []backlog.PRD{}
	}
	take, kept := backlog.Archivable(info.Issues)
	info.FinishedPRDs, info.KeptDone = len(backlog.Finished(info.PRDs, info.Issues)), len(kept)
	info.Finished = len(take) + info.FinishedPRDs
	if blocked(ctx, env) == "" {
		if out, ok := git(ctx, env, "status", "--porcelain", "--untracked-files=all", "--", w.BacklogDir()); ok && strings.TrimSpace(out) != "" {
			info.Uncommitted = true
		}
	}
	return info, nil
}

// backlogWorkflow is the workflow whose backlog a project shows: the one asked for,
// else the default, else the first usable one with a backlog folder in the project.
func (e *Engine) backlogWorkflow(project session.Project, id string) (config.Workflow, error) {
	if id != "" {
		return e.usableWorkflow(id)
	}
	ids := []string{e.Config().Defaults.Workflow, config.BuiltinWorkflowID}
	for _, w := range e.workflowList() {
		ids = append(ids, w.ID)
	}
	var first config.Workflow
	for _, wid := range ids {
		w, err := e.usableWorkflow(wid)
		if err != nil {
			continue
		}
		if first.ID == "" {
			first = w
		}
		if environment.IsDir(filepath.Join(project.Root, filepath.FromSlash(w.BacklogDir()))) {
			return w, nil
		}
	}
	if first.ID == "" {
		return first, errors.New("no workflow can be used")
	}
	return first, nil
}

// Backlog reads the backlog of the project at root; workflowID chooses whose, empty
// for the project's usual one.
func (e *Engine) Backlog(ctx context.Context, root, workflowID string) (BacklogInfo, error) {
	project, err := e.store.ProjectByRoot(ctx, environment.Canonical(root))
	if err != nil {
		return BacklogInfo{}, err
	}
	w, err := e.backlogWorkflow(project, workflowID)
	if err != nil {
		return BacklogInfo{}, err
	}
	info, err := e.projectBacklog(ctx, project, project.Root, w)
	e.addRun(ctx, &info, project)
	return info, err
}

// addRun gives a backlog its project's last run, what that cost, and its branch if the
// user has yet to merge it.
func (e *Engine) addRun(ctx context.Context, info *BacklogInfo, project session.Project) {
	r := e.lastRun(project.ID)
	if r == nil {
		return
	}
	rc := e.runCost(ctx, *r)
	info.Run, info.RunCost = r, &rc
	if r.Active() || r.Branch == "" {
		return
	}
	env, err := e.localEnv(project.Root, nil)
	if err != nil || blocked(ctx, env) != "" {
		return
	}
	u := &UnmergedRun{Branch: r.Branch}
	waits := false
	for _, s := range r.Steps {
		if s.State == config.StepQA {
			u.ToCheck++
		}
		// A run that finished nothing has nothing to merge.
		waits = waits || (s.State == config.StepQA || s.State == config.StepQADone) && !arrived(env, *r, s)
	}
	if !waits || !branchUnmerged(ctx, env, r.Branch) {
		return
	}
	if ses, err := e.store.GetSession(ctx, r.Anchor); err == nil && ses.Worktree != "" {
		u.SessionID = ses.ID
	}
	info.Unmerged = u
}

// arrived reports whether what a run's step did is in env, the project's checkout, by the
// issue's file there: it is done and, for one done again, says what the user sent it back
// for (WFL-016). Git's history alone does not say: a branch merged as one squashed commit
// is not in it. A file that is gone was archived, once it was done.
func arrived(env environment.Environment, r config.AFKRun, s config.AFKStep) bool {
	b, err := env.FS().ReadFile(s.Path)
	if err != nil {
		return true
	}
	if backlog.ParseIssue(s.Path, b).Status != backlog.StatusDone {
		return false
	}
	return !slices.ContainsFunc(r.Steps, func(before config.AFKStep) bool {
		return s.Again > 0 && before.Issue == s.Issue && before.Again == s.Again-1 && !strings.Contains(backlog.Body(b), before.SentBack)
	})
}

// Backlogs lists the backlogs of trusted projects that have one, for the Board.
func (e *Engine) Backlogs(ctx context.Context) ([]BacklogInfo, error) {
	projects, err := e.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := []BacklogInfo{}
	for _, p := range projects {
		if !environment.IsDir(p.Root) {
			continue
		}
		w, err := e.backlogWorkflow(p, "")
		if err != nil || !environment.IsDir(filepath.Join(p.Root, filepath.FromSlash(w.BacklogDir()))) {
			continue
		}
		if !p.Trusted {
			// Only that the folder is there, which is not reading it: nothing in an
			// untrusted project is (SEC-006). The row lets the user trust the project.
			out = append(out, BacklogInfo{ProjectID: p.ID, ProjectRoot: p.Root, ProjectName: p.Name, WorkflowID: w.ID, WorkflowName: w.Name, Folder: w.BacklogDir(), Issues: []backlog.Item{}, PRDs: []backlog.PRD{}})
			continue
		}
		info, err := e.projectBacklog(ctx, p, p.Root, w)
		if err != nil {
			continue
		}
		e.addRun(ctx, &info, p)
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b BacklogInfo) int { return strings.Compare(a.ProjectName, b.ProjectName) })
	return out, nil
}

// ArchiveResult says what "Archive finished" moved.
type ArchiveResult struct {
	Moved []string `json:"moved"`
	// Left are finished files it left, with why.
	Left []string `json:"left"`
	// Commit is the commit that removed them, where git history keeps them.
	Commit string `json:"commit"`
}

// ArchiveBacklog takes a backlog's done issues, and PRDs whose issues are all done, out
// of the project (WFL-004, OQ-041): git removes them in a commit of their own, which
// names them, so later agents are not misled by stale docs and git history keeps them
// (git log -- backlog/). No copy is kept elsewhere. Only files committed as they are
// now are removed, so nothing unsaved is lost, and a done issue an open issue still
// names in blockedBy stays, so that issue does not wait on a missing one for ever.
func (e *Engine) ArchiveBacklog(ctx context.Context, root, workflowID string) (ArchiveResult, error) {
	res := ArchiveResult{Moved: []string{}, Left: []string{}}
	_, info, env, err := e.changeBacklog(ctx, root, workflowID)
	if err != nil {
		return res, err
	}
	var paths []string
	take, kept := backlog.Archivable(info.Issues)
	for _, it := range take {
		paths = append(paths, it.Path)
	}
	for _, it := range info.Issues {
		if waiting := kept[it.ID]; len(waiting) > 0 {
			res.Left = append(res.Left, it.Path+": "+strings.Join(waiting, ", ")+" still waits on it")
		}
	}
	for _, p := range backlog.Finished(info.PRDs, info.Issues) {
		paths = append(paths, p.Path)
	}
	if len(paths) == 0 {
		if len(res.Left) > 0 {
			return res, errors.New("nothing in the backlog can be archived yet: " + strings.Join(res.Left, "; "))
		}
		return res, errors.New("nothing in the backlog is finished")
	}
	var move []string
	for _, p := range paths {
		if committedAsIs(ctx, env, p) != nil {
			res.Left = append(res.Left, p+": not committed as it is")
			continue
		}
		move = append(move, p)
	}
	if len(move) == 0 {
		return res, errors.New("no finished file is committed as it is now; commit the backlog first")
	}
	msg := fmt.Sprintf("Archive %d finished backlog files\n\nThey stay in git history:\n\n%s\n", len(move), strings.Join(move, "\n"))
	if err := removeBacklogFiles(ctx, env, msg, move...); err != nil {
		return res, err
	}
	head, _ := git(ctx, env, "rev-parse", "--short", "HEAD")
	res.Moved, res.Commit = move, strings.TrimSpace(head)
	return res, nil
}

// addBacklogFile writes a new file of the backlog and commits it alone. When it cannot
// be committed the file is taken back, so the folder is as it was: left there, it would
// keep a run from starting, and a second try would make a second one.
func addBacklogFile(ctx context.Context, env environment.Environment, rel string, b []byte, msg string) error {
	if err := env.FS().WriteFile(rel, b); err != nil {
		return err
	}
	_, err := gitOKWaiting(ctx, env, "add", "--", rel)
	if err == nil {
		_, err = gitOKWaiting(ctx, env, "commit", "--quiet", "-m", msg, "--", rel)
	}
	if err == nil {
		return nil
	}
	// Also when the caller gave up, which may be why it failed.
	undo := context.WithoutCancel(ctx)
	if _, uerr := gitOKWaiting(undo, env, "rm", "--cached", "--force", "--quiet", "--ignore-unmatch", "--", rel); uerr != nil {
		return fmt.Errorf("%w (%s is still there: %v)", err, rel, uerr)
	}
	// Its folder may be ignored, which is one reason git takes no file there.
	if _, uerr := gitOK(undo, env, "clean", "--force", "-x", "--quiet", "--", rel); uerr != nil {
		return fmt.Errorf("%w (%s is still there: %v)", err, rel, uerr)
	}
	return err
}

// committedAsIs says when a file is not in the last commit as it is now, so changing it
// would lose something or commit what the user has not.
func committedAsIs(ctx context.Context, env environment.Environment, rel string) error {
	tracked, _ := git(ctx, env, "ls-files", "--", rel)
	changed, ok := git(ctx, env, "status", "--porcelain", "--", rel)
	if !ok || strings.TrimSpace(tracked) == "" || strings.TrimSpace(changed) != "" {
		return fmt.Errorf("%s is not committed as it is; commit it first", rel)
	}
	return nil
}

// removeBacklogFiles removes committed files of the backlog in a commit of their own;
// when it cannot be made they are put back.
func removeBacklogFiles(ctx context.Context, env environment.Environment, msg string, rels ...string) error {
	if _, err := gitOKWaiting(ctx, env, append([]string{"rm", "--quiet", "--"}, rels...)...); err != nil {
		return err
	}
	return commitBacklogFiles(ctx, env, msg, rels...)
}

// commitBacklogFiles commits files of the backlog that were changed or removed and were
// committed as they were before; when it cannot, they are put back.
func commitBacklogFiles(ctx context.Context, env environment.Environment, msg string, rels ...string) error {
	_, err := gitOKWaiting(ctx, env, append([]string{"commit", "--quiet", "-m", msg, "--"}, rels...)...)
	if err == nil {
		return nil
	}
	if _, uerr := gitOKWaiting(context.WithoutCancel(ctx), env, append([]string{"checkout", "--quiet", "HEAD", "--"}, rels...)...); uerr != nil {
		return fmt.Errorf("%w (%s could not be put back: %v)", err, strings.Join(rels, ", "), uerr)
	}
	return err
}

// changeBacklog is what changing a project's backlog in git needs: its workflow, the
// backlog as it is with the project's run, and the project as an environment git may
// run in.
func (e *Engine) changeBacklog(ctx context.Context, root, workflowID string) (config.Workflow, BacklogInfo, environment.Environment, error) {
	project, err := e.store.ProjectByRoot(ctx, environment.Canonical(root))
	if err != nil {
		// A worktree's root is not a project's: find the project it belongs to.
		if project, err = e.projectOfWorktree(ctx, root); err != nil {
			return config.Workflow{}, BacklogInfo{}, nil, err
		}
	}
	w, err := e.backlogWorkflow(project, workflowID)
	if err != nil {
		return w, BacklogInfo{}, nil, err
	}
	info, err := e.projectBacklog(ctx, project, root, w)
	if err != nil {
		return w, info, nil, err
	}
	env, err := e.localEnv(root, nil)
	if err != nil {
		return w, info, nil, err
	}
	if why := blocked(ctx, env); why != "" {
		return w, info, nil, errors.New(why)
	}
	info.Run = e.lastRun(project.ID)
	return w, info, env, nil
}

// NewIssue is an issue the user writes on the Board (GUI-016).
type NewIssue struct {
	Title string `json:"title"`
	// Type is afk or human.
	Type      string   `json:"type"`
	BlockedBy []string `json:"blockedBy"`
	Body      string   `json:"body"`
}

// AddIssue writes an issue into the project's backlog under the next number and
// commits that file alone, since a run refuses a backlog with changes not committed.
func (e *Engine) AddIssue(ctx context.Context, root, workflowID string, n NewIssue) (backlog.Issue, error) {
	n.Title = strings.TrimSpace(n.Title)
	if n.Title == "" {
		return backlog.Issue{}, errors.New("an issue needs a title")
	}
	w, info, env, err := e.changeBacklog(ctx, root, workflowID)
	if err != nil {
		return backlog.Issue{}, err
	}
	issues := make([]backlog.Issue, len(info.Issues))
	for i, it := range info.Issues {
		issues[i] = it.Issue
	}
	if err := checkIssue(issues, n); err != nil {
		return backlog.Issue{}, err
	}
	id := backlog.NextID(issues, n.Title)
	rel := path.Join(w.BacklogDir(), backlog.IssuesDir, id+".md")
	b := backlog.NewFile(n.Title, n.Type, n.BlockedBy, n.Body)
	if _, err := env.FS().Stat(rel); err == nil {
		return backlog.Issue{}, fmt.Errorf("%s is there already", rel)
	}
	if err := addBacklogFile(ctx, env, rel, b, "Add backlog issue "+id); err != nil {
		return backlog.Issue{}, err
	}
	return backlog.ParseIssue(rel, b), nil
}

// checkIssue says what is wrong with an issue as the user wrote it.
func checkIssue(issues []backlog.Issue, n NewIssue) error {
	if n.Type != backlog.TypeAFK && n.Type != backlog.TypeHuman {
		return fmt.Errorf("type %q is not afk or human", n.Type)
	}
	for _, id := range n.BlockedBy {
		if !slices.ContainsFunc(issues, func(is backlog.Issue) bool { return is.ID == id }) {
			return fmt.Errorf("there is no issue %s to wait on", id)
		}
	}
	return nil
}

// issueLocked says why an issue is not to be changed in the project's checkout now, or
// "": a run has it or may still take it up, and works from the backlog as it was when it
// started; or a run did it on a branch that is not merged yet. Either way the change and
// the run's would meet in a merge, and until then nobody would see that they differ.
func (e *Engine) issueLocked(ctx context.Context, env environment.Environment, info BacklogInfo, it backlog.Item) string {
	r := info.Run
	if r == nil {
		return ""
	}
	s := r.Latest(it.ID)
	taken := s != nil && s.State != config.StepFailed && s.State != config.StepReopened
	started := r.StartedAt.Local().Format("2 January at 15:04")
	switch {
	case taken && r.Active():
		return fmt.Sprintf("the AFK run started %s has it; stop the run first", started)
	case r.Active() && s == nil && !r.SentBackOnly && it.Type == backlog.TypeAFK && it.State != backlog.Done && r.Chose(it.ID) && e.inRunBacklog(*r, it.Path):
		return fmt.Sprintf("the AFK run started %s may still take it up, as it was when the run started; stop the run first", started)
	case taken && !arrived(env, *r, *s) && branchUnmerged(ctx, env, r.Branch):
		return fmt.Sprintf("its work is on %s, which is not merged yet; merge that branch first", r.Branch)
	}
	return ""
}

// inRunBacklog reports whether the run's worktree has the issue file rel: one added since
// the run started is not there. A run with no worktree yet will have it.
func (e *Engine) inRunBacklog(r config.AFKRun, rel string) bool {
	if r.Worktree == "" {
		return true
	}
	env, err := e.localEnv(r.Worktree, nil)
	if err != nil {
		return true
	}
	_, err = env.FS().Stat(rel)
	return err == nil
}

// issueToChange finds an issue of the project's backlog that may be changed now.
func (e *Engine) issueToChange(ctx context.Context, root, workflowID, issueID string) (backlog.Item, BacklogInfo, environment.Environment, error) {
	_, info, env, err := e.changeBacklog(ctx, root, workflowID)
	if err != nil {
		return backlog.Item{}, info, nil, err
	}
	i := slices.IndexFunc(info.Issues, func(it backlog.Item) bool { return it.ID == issueID })
	if i < 0 {
		return backlog.Item{}, info, nil, fmt.Errorf("there is no issue %s", issueID)
	}
	if why := e.issueLocked(ctx, env, info, info.Issues[i]); why != "" {
		return info.Issues[i], info, nil, errors.New(why)
	}
	return info.Issues[i], info, env, nil
}

// changeIssue writes an issue's file as fn makes it and commits it alone. version is the
// file's when the user read it (IssueDetail.Version): one that changed since is theirs or
// an agent's work, and is not written over.
func changeIssue(ctx context.Context, env environment.Environment, it backlog.Item, version, msg string, fn func(b []byte) ([]byte, error)) error {
	b, err := env.FS().ReadFile(it.Path)
	if err != nil {
		return err
	}
	if fileVersion(b) != version {
		return fmt.Errorf("%s changed since you opened it; close it and open it again", it.Path)
	}
	if err := committedAsIs(ctx, env, it.Path); err != nil {
		return err
	}
	out, err := fn(b)
	if err != nil {
		return fmt.Errorf("%s: %w", it.Path, err)
	}
	if bytes.Equal(out, b) {
		return nil
	}
	if err := env.FS().WriteFile(it.Path, out); err != nil {
		return err
	}
	return commitBacklogFiles(ctx, env, msg, it.Path)
}

// fileVersion names a file's contents.
func fileVersion(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// EditIssue changes an issue's title, type, blockers and text (GUI-016), in a commit of
// its own; its id, status and whatever else its file says stay.
func (e *Engine) EditIssue(ctx context.Context, root, workflowID, issueID, version string, n NewIssue) error {
	n.Title = strings.Join(strings.Fields(n.Title), " ")
	if n.Title == "" {
		return errors.New("an issue needs a title")
	}
	it, info, env, err := e.issueToChange(ctx, root, workflowID, issueID)
	if err != nil {
		return err
	}
	issues := make([]backlog.Issue, len(info.Issues))
	for i, other := range info.Issues {
		issues[i] = other.Issue
		if other.ID == issueID {
			issues[i].BlockedBy = n.BlockedBy
		}
	}
	if err := checkIssue(issues, n); err != nil {
		return err
	}
	cycle := slices.ContainsFunc(backlog.Analyze(issues), func(x backlog.Item) bool { return x.ID == issueID && x.Cycle })
	if cycle || slices.Contains(n.BlockedBy, issueID) {
		return errors.New("it would wait on itself")
	}
	return changeIssue(ctx, env, it, version, "Edit backlog issue "+issueID, func(b []byte) ([]byte, error) {
		return backlog.Edit(b, n.Title, n.Type, n.BlockedBy, n.Body)
	})
}

// SetIssueDone marks an issue done, as a person does with one of theirs, or opens it
// again, in a commit of its own (GUI-016).
func (e *Engine) SetIssueDone(ctx context.Context, root, workflowID, issueID, version string, done bool) error {
	it, _, env, err := e.issueToChange(ctx, root, workflowID, issueID)
	if err != nil {
		return err
	}
	status, msg := backlog.StatusOpen, "Open backlog issue "+issueID+" again"
	if done {
		status, msg = backlog.StatusDone, "Mark backlog issue "+issueID+" done"
	}
	return changeIssue(ctx, env, it, version, msg, func(b []byte) ([]byte, error) { return backlog.SetStatus(b, status) })
}

// RemoveIssue takes an open issue out of the backlog in a commit of its own, which git
// history keeps, as ArchiveBacklog does for done ones. It refuses one a run has or may
// take up, one another open issue waits on, and one not committed as it is.
func (e *Engine) RemoveIssue(ctx context.Context, root, workflowID, issueID string) error {
	it, _, env, err := e.issueToChange(ctx, root, workflowID, issueID)
	if err != nil {
		return err
	}
	if it.Status == backlog.StatusDone {
		return errors.New("a done issue leaves with Archive")
	}
	if len(it.Blocks) > 0 {
		return fmt.Errorf("%s still waits on it", strings.Join(it.Blocks, ", "))
	}
	if err := committedAsIs(ctx, env, it.Path); err != nil {
		return err
	}
	return removeBacklogFiles(ctx, env, "Remove backlog issue "+issueID+"\n\nIt stays in git history.", it.Path)
}

// projectOfWorktree finds the project a session's worktree folder belongs to.
func (e *Engine) projectOfWorktree(ctx context.Context, root string) (session.Project, error) {
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		return session.Project{}, err
	}
	root = environment.Canonical(root)
	for _, s := range list {
		if s.Worktree != "" && environment.Canonical(s.Worktree) == root {
			return e.store.GetProject(ctx, s.ProjectID)
		}
	}
	return session.Project{}, fmt.Errorf("%s is not a project", root)
}

// cleanupStage archives the backlog of a session's folder (the cleanup stage).
func (e *Engine) cleanupStage(ctx context.Context, ses session.Session, w config.Workflow) (StageResult, error) {
	res, err := e.ArchiveBacklog(ctx, ses.WorkRoot(), w.ID)
	if err != nil {
		return StageResult{Kind: config.StageCleanup}, err
	}
	msg := fmt.Sprintf("Archived %d finished backlog files: commit %s removed them, and git history keeps them.", len(res.Moved), res.Commit)
	if len(res.Left) > 0 {
		msg += fmt.Sprintf(" Left %d: %s.", len(res.Left), strings.Join(res.Left, "; "))
	}
	e.emit(ses.ID, event.Notice, event.NoticeData{Message: msg})
	e.gitChanged(ses.ID)
	return StageResult{Kind: config.StageCleanup, Message: msg}, nil
}

// backlogSummary is a backlog's issues for a prompt, or a note why there are none.
func (e *Engine) backlogSummary(ctx context.Context, ses session.Session, w config.Workflow) string {
	project := e.sessionProject(ctx, ses)
	info, err := e.projectBacklog(ctx, project, ses.WorkRoot(), w)
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return cmp.Or(backlog.Summary(info.Issues), "(no issues yet)")
}

// IssueSession is a session that worked on an issue, or reviewed it, in one of the project's
// AFK runs.
type IssueSession struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
	// Kind is issue (the session that did the work), review, or merge (a session
	// that merged its branch into the run's branch, WFL-007).
	Kind string `json:"kind"`
	// State is the run's step for it (working, reviewing, qa, qa_done or failed).
	State     string    `json:"state"`
	RunID     string    `json:"runId"`
	StartedAt time.Time `json:"startedAt"`
}

// IssueDetail is one issue as the Board's panel shows it (GUI-016).
type IssueDetail struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
	// Text is the file's body, Markdown, after its frontmatter.
	Text    string   `json:"text"`
	Status  string   `json:"status"`
	Type    string   `json:"type"`
	PRD     string   `json:"prd"`
	WaitsOn []string `json:"waitsOn"`
	Blocks  []string `json:"blocks"`
	// BlockedBy are the issues its file names, done ones too, and Version names the
	// file's contents, which a change is given back.
	BlockedBy []string `json:"blockedBy"`
	Version   string   `json:"version"`
	// Locked says why it is not to be changed now; empty when it can be.
	Locked string `json:"locked"`
	// Sessions are those of the project's runs for it, the newest first.
	Sessions []IssueSession `json:"sessions"`
	// Cost is what the newest run's sessions, reviews and merge sessions for it cost
	// (WFL-015).
	Cost *IssueCost `json:"cost"`
}

// IssueDetail reads one issue of a trusted project's backlog, found by its id among the
// issues the backlog lists, so a path from the page reads nothing, and with the sessions
// the project's runs used for it.
func (e *Engine) IssueDetail(ctx context.Context, root, workflowID, issueID string) (IssueDetail, error) {
	project, err := e.store.ProjectByRoot(ctx, environment.Canonical(root))
	if err != nil {
		return IssueDetail{}, err
	}
	w, err := e.backlogWorkflow(project, workflowID)
	if err != nil {
		return IssueDetail{}, err
	}
	info, err := e.projectBacklog(ctx, project, project.Root, w)
	if err != nil {
		return IssueDetail{}, err
	}
	i := slices.IndexFunc(info.Issues, func(it backlog.Item) bool { return it.ID == issueID })
	if i < 0 || issueID == "" {
		return IssueDetail{}, errors.New("no such issue in the backlog")
	}
	it := info.Issues[i]
	env, err := e.localEnv(project.Root, nil)
	if err != nil {
		return IssueDetail{}, err
	}
	b, err := env.FS().ReadFile(it.Path)
	if err != nil {
		return IssueDetail{}, err
	}
	d := IssueDetail{ID: it.ID, Title: it.Title, Path: it.Path, Text: strings.TrimSpace(backlog.Body(b)), Status: it.Status, Type: it.Type, PRD: it.PRD, WaitsOn: it.WaitsOn, Blocks: it.Blocks, Sessions: []IssueSession{},
		BlockedBy: it.BlockedBy, Version: fileVersion(b)}
	info.Run = e.lastRun(project.ID)
	d.Locked = e.issueLocked(ctx, env, info, it)
	runs, err := e.runs()
	if err != nil {
		return d, nil
	}
	type found struct {
		at       time.Time
		sessions []IssueSession
	}
	// The newest run's steps for it, oldest first: more than one when the user sent it
	// back (WFL-016).
	var steps []config.AFKStep
	var all []found
	for _, r := range runs.Runs {
		if r.ProjectID != project.ID {
			continue
		}
		first := true
		for _, s := range r.Steps {
			if s.Issue != issueID {
				continue
			}
			if first {
				steps, first = nil, false
			}
			steps = append(steps, s)
			f := found{at: s.StartedAt}
			add := func(sid, kind string) {
				if sid == "" {
					return
				}
				title := sid
				if ses, err := e.store.GetSession(ctx, sid); err == nil {
					title = ses.Title
				}
				f.sessions = append(f.sessions, IssueSession{SessionID: sid, Title: title, Kind: kind, State: s.State, RunID: r.ID, StartedAt: s.StartedAt})
			}
			add(s.SessionID, "issue")
			add(s.ReviewID, "review")
			for _, sid := range s.Merges() {
				add(sid, "merge")
			}
			all = append(all, f)
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return b.at.Compare(a.at) })
	for _, f := range all {
		d.Sessions = append(d.Sessions, f.sessions...)
	}
	if len(steps) > 0 {
		c := e.issueCost(ctx, steps...)
		d.Cost = &c
	}
	return d, nil
}
