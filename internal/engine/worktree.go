package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"sync"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Worktrees (SES-010): a session can get its own git worktree and branch, so
// two sessions on one repository never edit the same checkout. Worktrees
// live next to the data folder, not inside it (the protected-path policy
// keeps the agent out of the data folder) and not inside the repository.
// Like the diff panel, worktree commands need a trusted project whose git
// config names no programs (SEC-006), and run with hooks off.

// BranchPrefix starts the name of every session branch.
const BranchPrefix = "freeloop/"

// worktreesRoot is the folder that holds every session's worktree.
func (e *Engine) worktreesRoot() string {
	return worktreesRootFor(goruntime.GOOS, e.dataDir, os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA"))
}

// worktreesRootFor is beside the data folder, or on Windows, for a data folder in
// the roaming AppData, in the local one: a roaming profile would copy every
// worktree at each sign-in, and the shorter path leaves more of Windows' 260
// characters to the repository.
func worktreesRootFor(goos, dataDir, appData, localAppData string) string {
	name := filepath.Base(dataDir) + "-worktrees"
	if goos == "windows" && appData != "" && localAppData != "" && strings.EqualFold(filepath.Clean(filepath.Dir(dataDir)), filepath.Clean(appData)) {
		return filepath.Join(localAppData, name)
	}
	return filepath.Join(filepath.Dir(dataDir), name)
}

func missingRoot(ses session.Session) error {
	if ses.Worktree != "" {
		return fmt.Errorf("the session's worktree %s is missing; unarchive the session to recreate it", ses.Worktree)
	}
	return fmt.Errorf("the project folder %s is missing; relink the project", ses.ProjectRoot)
}

// wholeWorktree refuses a session's worktree whose checkout is not finished, as one that was
// cut off: the files missing there look deleted, and a commit would delete them.
func (e *Engine) wholeWorktree(ctx context.Context, ses session.Session) error {
	if ses.Worktree == "" {
		return nil
	}
	if _, written, known := e.worktreeIndex(ctx, ses.Worktree); written || !known {
		return nil
	}
	finish := "unarchive the session to finish it"
	if ses.Status != session.StatusArchived {
		finish = "archive the session, then unarchive it to finish it"
	}
	return fmt.Errorf("the checkout of the session's worktree %s is not finished, and files are missing there; %s", ses.Worktree, finish)
}

// worktreeIndex finds the index of the worktree at path: where git keeps it, whether it was
// written, and whether git knows the folder at all. Git writes it once the last file of a
// checkout is there, so without one the checkout was cut off, while files that a user or an
// agent deleted leave it as it was. rev-parse is plumbing, which an untrusted project allows.
func (e *Engine) worktreeIndex(ctx context.Context, path string) (index string, written, known bool) {
	// Without a .git of its own the folder is in no repository, or in one around it.
	if !environment.Exists(filepath.Join(path, ".git")) {
		return "", false, false
	}
	env, err := e.localEnv(path, nil)
	if err != nil {
		return "", false, false
	}
	out, ok := git(ctx, env, "rev-parse", "--path-format=absolute", "--git-path", "index")
	index = strings.TrimSpace(out)
	// With a warning of git's beside it, it names no file.
	if !ok || !filepath.IsAbs(index) || strings.Contains(index, "\n") {
		return "", false, false
	}
	// One that cannot be looked at is not one that is not there.
	_, err = env.FS().Stat(index)
	return index, !environment.Missing(err), true
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug turns a title into a branch-safe word.
func slug(s string) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	if s == "" || s == "new-session" {
		s = "session"
	}
	return s
}

// projectGit returns an environment at the project's main checkout for the
// app's worktree commands, or why the project cannot have worktrees.
func (e *Engine) projectGit(ctx context.Context, p session.Project) (environment.Environment, error) {
	if !p.Trusted {
		return nil, errors.New("trust the project before giving sessions their own worktree")
	}
	env, err := e.localEnv(p.Root, nil)
	if err != nil {
		return nil, err
	}
	if why := blocked(ctx, env); why != "" {
		return nil, errors.New(why)
	}
	if _, ok := git(ctx, env, "rev-parse", "--verify", "--quiet", "HEAD"); !ok {
		return nil, errors.New("the project needs a git repository with at least one commit for a worktree")
	}
	return env, nil
}

// addWorktree creates a worktree on a new branch from start (the
// project's HEAD when empty).
func (e *Engine) addWorktree(ctx context.Context, p session.Project, title, start string) (path, branch string, err error) {
	env, err := e.projectGit(ctx, p)
	if err != nil {
		return "", "", err
	}
	var b [3]byte
	rand.Read(b[:])
	name := slug(title) + "-" + hex.EncodeToString(b[:])
	branch = BranchPrefix + name
	path = filepath.Join(e.worktreesRoot(), slug(p.Name), name)
	if start == "" {
		start = "HEAD"
	}
	// Neither is there yet, so what is left of them after a failure is this call's own.
	if _, taken := git(ctx, env, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); taken || environment.Exists(path) {
		return "", "", fmt.Errorf("create the worktree: the name %s is taken, try again", name)
	}
	if _, err := gitWrite(ctx, env, "worktree", "add", "--quiet", "-b", branch, path, start); err != nil {
		e.undoAdd(ctx, env, path, branch)
		return "", "", fmt.Errorf("create the worktree: %w", err)
	}
	return environment.Canonical(path), branch, nil
}

// undoAdd takes away what a worktree add that failed left. Git does that itself, but for the
// branch; killed, it leaves the folder too, and its record in the repository, locked, which
// it then removes only when forced twice. No session has had any of it.
func (e *Engine) undoAdd(ctx context.Context, env environment.Environment, path, branch string) {
	// Quitting does not wait until a large folder is gone.
	if e.isClosing() && environment.Exists(path) {
		return
	}
	// Also when the caller gave up, which may be why it failed.
	undo := context.WithoutCancel(ctx)
	environment.RemoveOwned(e.worktreesRoot(), path)
	gitWrite(undo, env, "worktree", "remove", "--force", "--force", path)
	gitWrite(undo, env, "branch", "-D", branch)
}

// discardWorktree removes a worktree and the branch made with it, for a session
// whose creation failed after addWorktree: no session has it, nothing has run in it,
// and removeWorktree, which keeps the branch and wants a session's, would leave both.
func (e *Engine) discardWorktree(ctx context.Context, p session.Project, path, branch string) error {
	env, err := e.projectGit(ctx, p)
	if err != nil {
		return err
	}
	if _, err := gitWrite(ctx, env, "worktree", "remove", "--force", path); err != nil {
		return fmt.Errorf("remove the worktree %s: %w", path, err)
	}
	if _, err := gitWrite(ctx, env, "branch", "-D", branch); err != nil {
		return fmt.Errorf("delete the branch %s: %w", branch, err)
	}
	return nil
}

// removeWorktree removes a session's worktree when it holds no uncommitted
// work; its branch, and so its commits, stay. It reports whether it did.
func (e *Engine) removeWorktree(ctx context.Context, ses session.Session) (bool, error) {
	project, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil {
		return false, err
	}
	env, err := e.projectGit(ctx, project)
	if err != nil {
		return false, err
	}
	if !environment.IsDir(ses.Worktree) {
		gitWrite(ctx, env, "worktree", "prune")
		return true, nil
	}
	// A profile switch shares a worktree between sessions (HRN-012), and an AFK run's
	// merge sessions work in the run's (WFL-007); it goes with the last of them, and
	// stays while the others cannot be read.
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		return false, err
	}
	for _, other := range list {
		if other.ID != ses.ID && other.Worktree == ses.Worktree && other.Status != session.StatusArchived {
			return false, fmt.Errorf("the session %q works in it too", other.Title)
		}
	}
	// Commits made off the session's branch would be left unreachable.
	if wt, err := e.localEnv(ses.Worktree, nil); err == nil {
		head, _ := git(ctx, wt, "symbolic-ref", "--quiet", "--short", "HEAD")
		if head = strings.TrimSpace(head); head != ses.OwnBranch() {
			return false, fmt.Errorf("it is not on the session's branch %s", ses.OwnBranch())
		}
	}
	if _, err := gitWrite(ctx, env, "worktree", "remove", ses.Worktree); err != nil {
		return false, err
	}
	return true, nil
}

// restoreWorktree sees to it that an unarchived session has its worktree with all its
// files: it checks the session's branch out again where the worktree was, after an archive
// removed it, and finishes a checkout that was cut off. What the user or an agent deleted
// in a worktree the archive kept stays deleted. Nothing in a folder that is there is lost:
// where that cannot be told, it is refused.
func (e *Engine) restoreWorktree(ctx context.Context, ses session.Session) error {
	if ses.Worktree == "" {
		return nil
	}
	// One at a time in a worktree, which sessions may share, and before this session can
	// start: until it is done, a checkout that goes on looks like one that was cut off.
	for _, key := range []string{ses.Worktree, ses.ID} {
		lock, _ := e.startLocks.LoadOrStore(key, &sync.Mutex{})
		lock.(*sync.Mutex).Lock()
		defer lock.(*sync.Mutex).Unlock()
	}
	index, written, known := e.worktreeIndex(ctx, ses.Worktree)
	if written {
		return nil
	}
	project, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil {
		return err
	}
	there := environment.IsDir(ses.Worktree)
	env, err := e.projectGit(ctx, project)
	// A folder that git does not know may be whole all the same: its project was moved, or
	// its .git deleted. It is then as the archive left it.
	if there && !known && (err != nil || !e.lacksFiles(ctx, env, ses)) {
		return nil
	}
	if err != nil {
		return err
	}
	if known {
		return e.finishWorktree(ctx, env, ses, index)
	}
	if !there {
		e.dropCutOff(ctx, env, ses.Worktree)
	}
	// Git takes an empty folder for it, and refuses one that holds anything.
	if _, err := gitWrite(ctx, env, "worktree", "add", "--quiet", ses.Worktree, ses.OwnBranch()); err != nil {
		if there {
			// The record git may still have of it would stop the next add, and the app drops
			// none that may hold the only name of a commit (dropCutOff).
			return fmt.Errorf("files are missing from the session's worktree %s, and git no longer knows the folder, as when its removal was cut off. Move it elsewhere, run git worktree prune in the project, then unarchive the session again (%w)", ses.Worktree, err)
		}
		return fmt.Errorf("recreate the worktree: %w", err)
	}
	return nil
}

// finishWorktree finishes a checkout of a session's worktree that was cut off, index being
// where its index goes. It does so only when every file there is as the last commit has it,
// or empty, as git makes one before it writes it: any other is half written, or may be
// somebody's work, and the user is told to look.
func (e *Engine) finishWorktree(ctx context.Context, main environment.Environment, ses session.Session, index string) error {
	env, err := e.localEnv(ses.Worktree, nil)
	if err != nil {
		return err
	}
	if why := blocked(ctx, env); why != "" {
		return errors.New(why)
	}
	// With the folder gone, an unarchive checks it out anew (dropCutOff).
	refused := func(why string) error {
		return fmt.Errorf("the checkout of the session's worktree %s is not finished, and %s. Move the folder elsewhere, then unarchive the session again", ses.Worktree, why)
	}
	// What differs and what is not in the commit, ignored files too. Missing files, which are
	// what is to be finished, are left out: they can be more than git's answer is read for.
	names, err := e.besideIndex(ctx, env, ses, "HEAD",
		[]string{"-c", "core.safecrlf=false", "diff", "--name-only", "-z", "--diff-filter=d", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty"},
		[]string{"ls-files", "-z", "--others"})
	if err != nil {
		return refused(fmt.Sprintf("FreeLoop could not tell what is in it (%v)", err))
	}
	for _, name := range names {
		if fi, err := env.FS().Stat(name); err != nil || fi.IsDir || fi.Size > 0 {
			return refused(name + " there is not as in its last commit")
		}
	}
	// The git that was killed left its lock, which would stop this one.
	if err := environment.RemoveOwned(filepath.Dir(index), index+".lock"); err != nil {
		return err
	}
	// As git itself runs it for a new worktree. This writes the index last too, so a
	// checkout that is cut off again is found again.
	if _, err := gitWrite(ctx, env, "reset", "--hard", "--quiet", "--no-recurse-submodules"); err != nil {
		return fmt.Errorf("finish the session's worktree: %w", err)
	}
	// Git locks a worktree until it is made, and an archive could not remove a locked one.
	gitWrite(ctx, main, "worktree", "unlock", ses.Worktree)
	return nil
}

// lacksFiles reports whether files of the session's last commit are missing from its
// worktree's folder, for one git no longer knows. It is false when git cannot say.
func (e *Engine) lacksFiles(ctx context.Context, main environment.Environment, ses session.Session) bool {
	missing, _ := e.besideIndex(ctx, main, ses, "refs/heads/"+ses.OwnBranch(), []string{"--work-tree=" + ses.Worktree, "ls-files", "-z", "--deleted"})
	return len(missing) > 0
}

// besideIndex returns the files that git commands list, each ending with a zero byte, run
// with an index of the app's own that holds commit, to compare a worktree's files with: the
// worktree has none, and writing one there would have the checkout look finished. With a
// list too long to read whole comes an error.
func (e *Engine) besideIndex(ctx context.Context, env environment.Environment, ses session.Session, commit string, commands ...[]string) ([]string, error) {
	index := filepath.Join(e.dataDir, "sessions", ses.ID, "checkout.index")
	// A lock that one which was killed left: a session's worktree is looked through by one
	// at a time (restoreWorktree).
	if err := environment.RemoveOwned(e.dataDir, index+".lock"); err != nil {
		return nil, err
	}
	defer environment.RemoveOwned(e.dataDir, index)
	own := map[string]string{"GIT_INDEX_FILE": index}
	if _, err := gitWriteWith(ctx, env, own, "read-tree", commit); err != nil {
		return nil, err
	}
	var names []string
	for _, args := range commands {
		// Comparing reads every file that is there, so it has as long as writing them.
		res, err := gitRunWith(ctx, env, gitWriteLimit, gitGrace, own, args...)
		out, err := gitAnswer("command", res, err)
		if err != nil {
			return nil, err
		}
		names = append(names, strings.FieldsFunc(out, func(r rune) bool { return r == 0 })...)
		if res.Truncated {
			return names, errors.New("git lists more files than FreeLoop reads")
		}
	}
	return names, nil
}

// dropCutOff has the repository forget the worktree at path, whose folder is gone, when its
// checkout was cut off: git keeps the record of one locked, and adds no worktree over it.
// The record of any other stays, since it may hold the only name of a commit.
func (e *Engine) dropCutOff(ctx context.Context, main environment.Environment, path string) {
	common, ok := git(ctx, main, "rev-parse", "--path-format=absolute", "--git-common-dir")
	// Git names it after the folder, and the app gives no two folders one name.
	record := filepath.Join(strings.TrimSpace(common), "worktrees", filepath.Base(path))
	if ok && environment.IsDir(record) && !environment.Exists(filepath.Join(record, "index")) {
		gitWrite(ctx, main, "worktree", "remove", "--force", "--force", path)
	}
}

// SetProjectWorktreeDefault remembers whether new sessions of a project get
// their own worktree: always, never, or "" to ask (OQ-008).
func (e *Engine) SetProjectWorktreeDefault(ctx context.Context, projectID, choice string) error {
	if choice != "" && choice != "always" && choice != "never" {
		return fmt.Errorf("%q must be always, never or empty", choice)
	}
	p, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	p.WorktreeDefault = choice
	return e.store.UpdateProject(ctx, p)
}

// MergeResult says what MergeWorktree did.
type MergeResult struct {
	Into    string `json:"into"`
	Branch  string `json:"branch"`
	Message string `json:"message"`
}

// MergeCheck is what a merge would bring in, for the user to confirm: the
// branch's commit, and the files in it that can run commands (MergeRisks).
type MergeCheck struct {
	Commit string   `json:"commit"`
	Files  []string `json:"files"`
}

// MergeRisks lists the files a session's branch would bring into the main
// checkout that something outside a session acts on: the project's hooks and
// settings, editors' tasks, other agents' configuration. Its commit is the one
// MergeWorktree is given when the user confirmed them.
func (e *Engine) MergeRisks(ctx context.Context, sid string) (MergeCheck, error) {
	none := MergeCheck{Files: []string{}}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return none, err
	}
	if ses.Worktree == "" {
		return none, nil
	}
	project, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil {
		return none, err
	}
	main, err := e.projectGit(ctx, project)
	if err != nil {
		return none, err
	}
	into, ok := git(ctx, main, "symbolic-ref", "--quiet", "--short", "HEAD")
	tip, found := git(ctx, main, "rev-parse", "--verify", "--quiet", ses.OwnBranch()+"^{commit}")
	if !ok || !found {
		return none, nil
	}
	tip = strings.TrimSpace(tip)
	return MergeCheck{Commit: tip, Files: mergeRisks(ctx, main, strings.TrimSpace(into), tip)}, nil
}

func mergeRisks(ctx context.Context, main environment.Environment, into, branch string) []string {
	out := []string{}
	names, ok := git(ctx, main, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", into+"..."+branch)
	if !ok {
		return []string{"(the changed files could not be listed)"}
	}
	for name := range strings.SplitSeq(names, "\x00") {
		if name != "" && actedOnFile(name) {
			out = append(out, name)
		}
	}
	return out
}

// actedOnFile reports a path in a repository, or any part of it, that something
// outside a session acts on, spelled however the file system would still open it:
// .FREELOOP/hooks.yaml is .freeloop/hooks.yaml on APFS. HEAD is on the list since
// a commit can carry a repository in the checkout as well as a command can make
// one (see bareRepositoryPatterns). Windows also drops the dots and spaces that end
// a name, so .freeloop./hooks.yaml is written as .freeloop\hooks.yaml there.
func actedOnFile(name string) bool {
	names := append([]string{ProjectDir, ".gitattributes", ".gitmodules", "HEAD"}, permission.ActedOnLater...)
	var parts []string
	for part := range strings.SplitSeq(strings.ReplaceAll(name, `\`, "/"), "/") {
		parts = append(parts, environment.FoldPath(strings.TrimRight(part, ". ")))
	}
	return environment.PartsMatch(parts, names)
}

// MergeWorktree merges a session's branch into the branch the project's
// main checkout is on. The session's work must be committed and the main
// checkout must have no uncommitted changes to tracked files; a merge that
// conflicts is aborted and its files listed. Hooks do not run. A merge bringing
// in files something outside a session acts on, a sandboxed agent cannot write
// them but can commit them, needs confirming: seen is the commit of the MergeCheck
// the user confirmed, and only that commit is merged; a branch moved since, while
// the user read the list, is refused (SEC-001). Empty, the branch is merged as it
// is if it brings in none of them.
func (e *Engine) MergeWorktree(ctx context.Context, sid string, seen string) (MergeResult, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return MergeResult{}, err
	}
	if ses.Worktree == "" {
		return MergeResult{}, errors.New("the session has no worktree of its own")
	}
	project, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil {
		return MergeResult{}, err
	}
	main, err := e.projectGit(ctx, project)
	if err != nil {
		return MergeResult{}, err
	}
	if wt, err := e.localEnv(ses.Worktree, nil); err == nil {
		if out, _ := git(ctx, wt, "status", "--porcelain", "--untracked-files=no", "--ignore-submodules=dirty"); strings.TrimSpace(out) != "" {
			return MergeResult{}, errors.New("the session has uncommitted changes; commit them in the Diff panel first")
		}
	}
	if out, _ := git(ctx, main, "status", "--porcelain", "--untracked-files=no", "--ignore-submodules=dirty"); strings.TrimSpace(out) != "" {
		return MergeResult{}, fmt.Errorf("the main checkout at %s has uncommitted changes; commit or stash them first", project.Root)
	}
	into, ok := git(ctx, main, "symbolic-ref", "--quiet", "--short", "HEAD")
	into = strings.TrimSpace(into)
	if !ok || into == "" {
		return MergeResult{}, errors.New("the main checkout is not on a branch")
	}
	if into == ses.OwnBranch() {
		return MergeResult{}, errors.New("the main checkout is on the session's own branch")
	}
	res := MergeResult{Into: into, Branch: ses.OwnBranch()}
	tip, err := gitOK(ctx, main, "rev-parse", "--verify", "--quiet", ses.OwnBranch()+"^{commit}")
	if err != nil {
		return res, fmt.Errorf("the session's branch %s is not there: %w", ses.OwnBranch(), err)
	}
	tip = strings.TrimSpace(tip)
	if seen != "" && seen != tip {
		return res, errors.New("the session's branch has new commits since you checked it; merge again to check them")
	}
	if risky := mergeRisks(ctx, main, into, tip); len(risky) > 0 && seen == "" {
		return res, fmt.Errorf("this merge changes %s, which can run commands on your Mac; check them and confirm", strings.Join(risky, ", "))
	}
	if _, err := gitWrite(ctx, main, "merge", "--no-ff", "--no-edit", "-m", fmt.Sprintf("Merge branch '%s'", ses.OwnBranch()), tip); err != nil {
		// Also when the caller gave up, which may be why it failed: the main checkout is not
		// left in the middle of a merge.
		undo := context.WithoutCancel(ctx)
		conflicts, _ := git(undo, main, "diff", "--name-only", "--diff-filter=U", "--ignore-submodules=dirty")
		gitWrite(undo, main, "merge", "--abort")
		if files := strings.Fields(conflicts); len(files) > 0 {
			return res, fmt.Errorf("merging %s into %s conflicts in %s; the merge was undone, resolve it in a terminal", ses.OwnBranch(), into, strings.Join(files, ", "))
		}
		return res, err
	}
	res.Message = fmt.Sprintf("Merged %s into %s.", ses.OwnBranch(), into)
	e.emit(sid, event.Notice, event.NoticeData{Message: res.Message})
	return res, nil
}
