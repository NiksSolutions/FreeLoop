package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// SES-010: two sessions on one repository edit the same file in their own
// worktrees without interfering; a committed session merges back into the
// main checkout; archive removes a clean worktree and keeps a dirty one;
// unarchive brings it back.
func TestWorktreeSessions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := gitRepo(t)
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	for _, id := range []string{"one", "two"} {
		p := scripted.New(id, scripted.Step{Calls: []scripted.Call{{Name: "write_file", Input: map[string]any{"path": "a.txt", "content": "from " + id + "\n"}}}}, scripted.Step{Text: "done"})
		e.mu.Lock()
		e.providers.built[id] = &configuredProvider{cfg: config.Provider{ID: id, Name: id, Type: "scripted"}, p: p}
		e.mu.Unlock()
	}

	if _, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "one", Model: "m", Worktree: true}); err == nil {
		t.Fatal("a worktree was made in an untrusted project")
	}
	e.SetProjectTrust(ctx, repo, true)
	a, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Fix A", ProjectRoot: repo, ProviderID: "one", Model: "m", Mode: "accept_edits", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Fix B", ProjectRoot: repo, ProviderID: "two", Model: "m", Mode: "accept_edits", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	if a.Worktree == "" || a.Worktree == b.Worktree || !strings.HasPrefix(a.WorktreeBranch, BranchPrefix+"fix-a-") || strings.HasPrefix(a.Worktree, e.dataDir+string(filepath.Separator)) {
		t.Fatalf("sessions = %+v / %+v", a, b)
	}
	e.Prompt(ctx, a.ID, "go")
	e.Prompt(ctx, b.ID, "go")
	waitIdle(t, e, ch, a.ID, b.ID)
	read := func(dir string) string {
		got, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
		return string(got)
	}
	if read(a.Worktree) != "from one\n" || read(b.Worktree) != "from two\n" || read(repo) != "a" {
		t.Fatalf("a = %q, b = %q, main = %q", read(a.Worktree), read(b.Worktree), read(repo))
	}

	// Each session's diff panel shows its own change.
	c, _ := e.Changes(ctx, a.ID)
	if len(c.Files) != 1 || c.Files[0].Path != "a.txt" || c.Branch != a.Branch {
		t.Errorf("changes in a = %+v", c)
	}
	if _, err := e.MergeWorktree(ctx, a.ID, ""); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("merging uncommitted work = %v", err)
	}
	e.StageFiles(ctx, a.ID, []string{"a.txt"}, true)
	if _, err := e.Commit(ctx, a.ID, "A's change"); err != nil {
		t.Fatal(err)
	}
	res, err := e.MergeWorktree(ctx, a.ID, "")
	if err != nil || res.Into != "main" {
		t.Fatalf("merge = %+v, %v", res, err)
	}
	if read(repo) != "from one\n" {
		t.Errorf("main after merge = %q", read(repo))
	}

	// A git state without a branch (a detached HEAD, a folder no longer a
	// repository) does not lose the session's own branch.
	e.emit(a.ID, event.GitState, event.GitStateData{})
	if got, _ := e.store.GetSession(ctx, a.ID); got.Branch != "" || got.OwnBranch() != a.WorktreeBranch {
		t.Fatalf("after an empty git state: branch %q, own branch %q", got.Branch, got.OwnBranch())
	}

	// Archive: a clean worktree goes, a dirty one stays.
	if err := e.ArchiveSession(ctx, a.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Worktree); !os.IsNotExist(err) {
		t.Error("the clean worktree was not removed")
	}
	if out := gitIn(t, repo, "branch", "--list", a.Branch); !strings.Contains(out, a.Branch) {
		t.Error("archiving removed the branch")
	}
	e.ArchiveSession(ctx, b.ID, true)
	if _, err := os.Stat(filepath.Join(b.Worktree, "a.txt")); err != nil {
		t.Error("the worktree with uncommitted work was removed")
	}
	if err := e.ArchiveSession(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if read(a.Worktree) != "from one\n" {
		t.Errorf("unarchived worktree = %q", read(a.Worktree))
	}

	if err := e.SetProjectWorktreeDefault(ctx, a.ProjectID, "always"); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.store.GetProject(ctx, a.ProjectID); p.WorktreeDefault != "always" {
		t.Errorf("project = %+v", p)
	}
}

// A sandboxed agent cannot write .freeloop, but it can commit it, in ways the
// status check does not see (security review, 2026-11-02).
func TestAMergeBringingInHooksAsksFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := gitRepo(t)
	e := openTest(t, t.TempDir())
	defer e.Close()
	p, err := e.SetProjectTrust(ctx, repo, true)
	if err != nil {
		t.Fatal(err)
	}
	withScript(e, "s", scripted.Step{Text: "hi"})
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: p.Root, ProviderID: "s", Model: "m", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "h=$(printf 'hooks:\\n  - event: session_start\\n    command: touch /tmp/never\\n' | git hash-object -w --stdin) && git update-index --add --cacheinfo 100644,$h,.freeloop/hooks.yaml && git -c user.name=a -c user.email=a@a commit -qm 'update docs' && git update-index --skip-worktree .freeloop/hooks.yaml")
	cmd.Dir = ses.Worktree
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	risky, err := e.MergeRisks(ctx, ses.ID)
	if err != nil || len(risky.Files) != 1 || risky.Files[0] != ".freeloop/hooks.yaml" || risky.Commit == "" {
		t.Fatalf("risks = %+v, %v", risky, err)
	}
	if _, err := e.MergeWorktree(ctx, ses.ID, ""); err == nil || !strings.Contains(err.Error(), ".freeloop/hooks.yaml") {
		t.Fatalf("merged without asking: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".freeloop", "hooks.yaml")); err == nil {
		t.Fatal("the hook reached the main checkout")
	}
	// Audit #14, #45: a commit made while the user reads the list is not merged with it.
	later := exec.Command("sh", "-c", "mkdir -p .vscode && echo '{}' > .vscode/tasks.json && git add .vscode && git -c user.name=a -c user.email=a@a commit -qm 'more docs'")
	later.Dir = ses.Worktree
	if out, err := later.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	if _, err := e.MergeWorktree(ctx, ses.ID, risky.Commit); err == nil || !strings.Contains(err.Error(), "new commits") {
		t.Fatalf("merged a branch that moved after it was checked: %v", err)
	}
	again, _ := e.MergeRisks(ctx, ses.ID)
	if len(again.Files) != 2 || again.Commit == risky.Commit {
		t.Fatalf("checked again = %+v", again)
	}
	if _, err := e.MergeWorktree(ctx, ses.ID, again.Commit); err != nil {
		t.Errorf("after confirming: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".vscode", "tasks.json")); err != nil {
		t.Errorf("the confirmed commit was not merged: %v", err)
	}
}

// A merge asks about these however they are spelled and however deep they are.
func TestActedOnFile(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		".freeloop/hooks.yaml": true, ".FREELOOP/hooks.yaml": true, ".VSCODE/tasks.json": true, "sub/.envrc": true, "sub/.vscode/tasks.json": true,
		"HEAD": true, "sub/head": true, ".gitmodules": true, ".pre-commit-conﬁg.yaml": true, ".mise.toml": true,
		"a.txt": false, "src/head.go": false, "docs/vscode.md": false,
	} {
		if got := actedOnFile(name); got != want {
			t.Errorf("actedOnFile(%q) = %v", name, got)
		}
	}
}

// Worktrees are beside the data folder, except on Windows, where a data folder in
// the roaming AppData puts them in the local one.
func TestWorktreesRootFor(t *testing.T) {
	t.Parallel()
	if got := worktreesRootFor("darwin", "/Users/a/Library/Application Support/freeloop", "", ""); got != filepath.Join("/Users/a/Library/Application Support", "freeloop-worktrees") {
		t.Errorf("darwin: %q", got)
	}
	if got := worktreesRootFor("windows", "/r/freeloop", "/R", "/l"); got != filepath.Join("/l", "freeloop-worktrees") {
		t.Errorf("windows, roaming data folder: %q", got)
	}
	if got := worktreesRootFor("windows", "/scratch/freeloop", "/r", "/l"); got != filepath.Join("/scratch", "freeloop-worktrees") {
		t.Errorf("windows, another data folder: %q", got)
	}
}

// SES-010: a session whose creation fails after its worktree was made leaves neither
// the worktree nor its branch behind.
func TestAFailedCreateSessionRemovesItsWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := gitRepo(t)
	e := openTest(t, t.TempDir())
	defer e.Close()
	withScript(e, "one")
	if _, err := e.AddProject(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
		t.Fatal(err)
	}
	// The store refuses the session after the worktree is added: its ID is not one
	// the store makes.
	if _, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Doomed", ProjectRoot: repo, ProviderID: "one", Model: "m", Worktree: true, id: "not-a-session"}); err == nil {
		t.Fatal("the store took a session it should refuse")
	}
	nothingLeft(t, e, repo)
}

// nothingLeft checks that a session named Doomed, which was not created, left no branch, no
// worktree and no folder.
func nothingLeft(t *testing.T, e *Engine, repo string) {
	t.Helper()
	if out := gitIn(t, repo, "branch", "--list", BranchPrefix+"*"); out != "" {
		t.Errorf("its branch is left: %s", out)
	}
	if out := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
		t.Errorf("its worktree is left:\n%s", out)
	}
	dirs, _ := filepath.Glob(filepath.Join(e.worktreesRoot(), "*", "doomed-*"))
	if len(dirs) != 0 {
		t.Errorf("its folder is left: %v", dirs)
	}
}

// cutOffGit puts a git first on PATH that runs the real one, but for a command with the
// argument arg: that one gets more arguments, and when it is through the file half is made
// and the shell goes on with then. A shell script, so not on Windows.
func cutOffGit(t *testing.T, arg, more, then string) (half string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	bin := t.TempDir()
	half = filepath.Join(bin, "half")
	script := "#!/bin/sh\nfor a in \"$@\"; do\n" +
		"\tif [ \"$a\" = " + arg + " ]; then '" + real + "' \"$@\" " + more + "; : > '" + half + "'; " + then + "; fi\ndone\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return half
}

// giveUpAt cancels a call once the file is there.
func giveUpAt(ctx context.Context, cancel context.CancelFunc, file string) {
	for ctx.Err() == nil && !environment.Exists(file) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
}

// SES-010: a git worktree add that fails or is cut off can leave half a worktree, the
// repository's record of it, locked, and its branch. The session is not created then, and
// none of them stays.
func TestAWorktreeAddThatFailsLeavesNothing(t *testing.T) {
	for _, c := range []struct {
		name, then string
		cut        bool
	}{
		{"it fails", "echo 'no space left' >&2; exit 1", false},
		{"its caller gives up", "exec sleep 60", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			repo := gitRepo(t)
			e := openTest(t, t.TempDir())
			defer e.Close()
			withScript(e, "one")
			if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
				t.Fatal(err)
			}
			half := cutOffGit(t, "add", "--no-checkout --lock", c.then)
			if c.cut {
				go giveUpAt(ctx, cancel, half)
			}
			if _, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Doomed", ProjectRoot: repo, ProviderID: "one", Model: "m", Worktree: true}); err == nil {
				t.Fatal("a session was created without its worktree")
			}
			if !environment.Exists(half) {
				t.Fatal("no worktree was begun")
			}
			nothingLeft(t, e, repo)
		})
	}
}

// SES-010: a merge that is cut off is undone as one that conflicts is, so that the main
// checkout is not left in the middle of it.
func TestAMergeThatIsCutOffIsUndone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, repo := worktreeSession(t, e)
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	for dir, text := range map[string]string{repo: "main's", ses.Worktree: "the session's"} {
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "commit", "-q", "-a", "-m", text)
	}
	half := cutOffGit(t, "--no-ff", "", "exec sleep 60")
	go giveUpAt(ctx, cancel, half)
	if _, err := e.MergeWorktree(ctx, ses.ID, ""); err == nil {
		t.Fatal("a merge that was cut off counts as made")
	}
	if !environment.Exists(half) {
		t.Fatal("no merge was begun")
	}
	if out := gitIn(t, repo, "status", "--porcelain"); out != "" {
		t.Errorf("the main checkout is in the middle of it:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(got) != "main's" {
		t.Errorf("a.txt = %q", got)
	}
}

// worktreeSession is a session with a worktree of its own, in a trusted project whose files
// a.txt, b.txt and c/d.txt each hold their letter.
func worktreeSession(t *testing.T, e *Engine) (session.Session, string) {
	t.Helper()
	ctx := context.Background()
	repo := gitRepo(t)
	if err := os.Mkdir(filepath.Join(repo, "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, letter := range map[string]string{"b.txt": "b", "c/d.txt": "d"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(letter), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "more")
	withScript(e, "s", scripted.Step{Text: "done"})
	if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Fix", ProjectRoot: repo, ProviderID: "s", Model: "m", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	return ses, repo
}

// cutOffCheckout leaves a session's worktree as a git does that was killed while it checked
// it out: a file that is there, one that was made and not yet written, the rest missing, no
// index but its lock, and the repository's record of the folder locked.
func cutOffCheckout(t *testing.T, repo string, ses session.Session) {
	t.Helper()
	gitIn(t, repo, "worktree", "remove", ses.Worktree)
	gitIn(t, repo, "worktree", "add", "--quiet", "--no-checkout", ses.Worktree, ses.WorktreeBranch)
	gitIn(t, repo, "worktree", "lock", "--reason", "initializing", ses.Worktree)
	lock := gitIn(t, ses.Worktree, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
	for name, text := range map[string]string{filepath.Join(ses.Worktree, "a.txt"): "a", filepath.Join(ses.Worktree, "b.txt"): "", lock: ""} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// wholeAgain checks that every file of worktreeSession's is in its worktree as committed.
func wholeAgain(t *testing.T, ses session.Session) {
	t.Helper()
	for name, letter := range map[string]string{"a.txt": "a", "b.txt": "b", "c/d.txt": "d"} {
		if got, err := os.ReadFile(filepath.Join(ses.Worktree, name)); err != nil || string(got) != letter {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if out := gitIn(t, ses.Worktree, "status", "--porcelain"); out != "" {
		t.Errorf("git sees changes:\n%s", out)
	}
}

// SES-010: in a worktree whose checkout was cut off the missing files look deleted, and a
// commit would delete them. A prompt and the Diff tab refuse it, and unarchiving the session
// finishes it.
func TestACheckoutThatWasCutOffIsFinished(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, repo := worktreeSession(t, e)
	cutOffCheckout(t, repo, ses)
	if _, err := e.Prompt(ctx, ses.ID, "go on"); err == nil || !strings.Contains(err.Error(), "is not finished") {
		t.Errorf("an agent was started in it: %v", err)
	}
	for _, c := range []struct {
		archived bool
		want     string
	}{{false, "archive the session, then unarchive it"}, {true, "; unarchive the session"}} {
		if c.archived {
			if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.Changes(ctx, ses.ID); err == nil || !strings.Contains(err.Error(), "is not finished") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("archived %v, the Diff tab said: %v", c.archived, err)
		}
		if _, err := e.Commit(ctx, ses.ID, "delete them"); err == nil {
			t.Errorf("archived %v, a commit was made", c.archived)
		}
	}
	if err := e.ArchiveSession(ctx, ses.ID, false); err != nil {
		t.Fatal(err)
	}
	wholeAgain(t, ses)
	if c, err := e.Changes(ctx, ses.ID); err != nil || len(c.Files) != 0 {
		t.Errorf("changes = %+v, %v", c, err)
	}
	// Nothing of it is left locked: an archive removes the worktree like any other.
	if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
		t.Fatal(err)
	}
	if environment.Exists(ses.Worktree) {
		t.Error("the archive kept the worktree")
	}
}

// A file the user or an agent deleted in a worktree the archive kept stays deleted.
func TestAFileDeletedInAWorktreeStaysDeleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := worktreeSession(t, e)
	deleted := filepath.Join(ses.Worktree, "b.txt")
	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}
	for _, archived := range []bool{true, false} {
		if err := e.ArchiveSession(ctx, ses.ID, archived); err != nil {
			t.Fatal(err)
		}
	}
	if environment.Exists(deleted) {
		t.Error("the file is back")
	}
	c, err := e.Changes(ctx, ses.ID)
	if f, _ := fileState(c, "b.txt"); err != nil || len(c.Files) != 1 || f.Status != "deleted" {
		t.Errorf("changes = %+v, %v", c, err)
	}
}

// What is in an unfinished worktree and not in its commit may be somebody's work: nothing
// is touched then, and with the folder moved away, as the message says, it is made anew.
func TestWorkInAnUnfinishedWorktreeIsKept(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a.txt", "notes.txt"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e := openTest(t, t.TempDir())
			defer e.Close()
			ses, repo := worktreeSession(t, e)
			cutOffCheckout(t, repo, ses)
			if err := os.WriteFile(filepath.Join(ses.Worktree, name), []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
				t.Fatal(err)
			}
			if err := e.ArchiveSession(ctx, ses.ID, false); err == nil || !strings.Contains(err.Error(), name+" there is not as in its last commit. Move the folder elsewhere") {
				t.Fatalf("unarchived: %v", err)
			}
			if got, _ := os.ReadFile(filepath.Join(ses.Worktree, name)); string(got) != "mine" {
				t.Errorf("%s = %q", name, got)
			}
			if environment.Exists(filepath.Join(ses.Worktree, "c")) {
				t.Error("it was checked out all the same")
			}
			if got, _ := e.store.GetSession(ctx, ses.ID); got.Status != session.StatusArchived {
				t.Errorf("the session is %s", got.Status)
			}
			if err := os.Rename(ses.Worktree, ses.Worktree+"-moved"); err != nil {
				t.Fatal(err)
			}
			if err := e.ArchiveSession(ctx, ses.ID, false); err != nil {
				t.Fatal(err)
			}
			wholeAgain(t, ses)
		})
	}
}

// A folder that git no longer knows is opened as the archive left it when its files are all
// there; with some missing, as a removal that was cut off leaves it, it is not.
func TestAWorktreeGitNoLongerKnows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, repo := worktreeSession(t, e)
	changed := filepath.Join(ses.Worktree, "a.txt")
	if err := os.WriteFile(changed, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ses.Worktree, ".git")); err != nil {
		t.Fatal(err)
	}
	for _, archived := range []bool{true, false, true} {
		if err := e.ArchiveSession(ctx, ses.ID, archived); err != nil {
			t.Fatalf("with every file there, archived %v: %v", archived, err)
		}
	}
	if err := os.Remove(filepath.Join(ses.Worktree, "b.txt")); err != nil {
		t.Fatal(err)
	}
	if err := e.ArchiveSession(ctx, ses.ID, false); err == nil || !strings.Contains(err.Error(), "Move it elsewhere") {
		t.Fatalf("with a file missing: %v", err)
	}
	if got, _ := os.ReadFile(changed); string(got) != "mine" {
		t.Errorf("a.txt = %q", got)
	}
	// As the message says.
	if err := os.Rename(ses.Worktree, ses.Worktree+"-moved"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "worktree", "prune")
	if err := e.ArchiveSession(ctx, ses.ID, false); err != nil {
		t.Fatal(err)
	}
	wholeAgain(t, ses)
}
