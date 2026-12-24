package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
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
