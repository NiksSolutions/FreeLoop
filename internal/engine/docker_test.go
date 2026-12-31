package engine

import (
	"context"
	"fmt"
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
)

// ENV-005: the built-in harness's shell calls run inside the session's
// container (uname says Linux), its file writes land in the project, and
// deleting the session removes the container. Skipped without Docker.
func TestDockerSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	docker := linuxDocker(t)
	cache, _ := os.UserCacheDir()
	root, err := os.MkdirTemp(cache, "freeloop-docker-session-")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(root)

	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "box.yaml"), []byte("name: Box\nkind: docker\nimage: alpine:3.20\nhealth: true\nenv:\n  GREETING: hi\n"), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	withScript(e, "s",
		scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": "uname -s > uname.txt; echo $GREETING >> uname.txt"}}}},
		scripted.Step{Text: "done"},
	)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", EnvironmentID: "box"})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	approveAll(e, stop)
	defer close(stop)
	e.Prompt(ctx, ses.ID, "go")
	waitIdle(t, e, ch, ses.ID)
	if b, _ := os.ReadFile(filepath.Join(root, "uname.txt")); string(b) != "Linux\nhi\n" {
		t.Fatalf("uname.txt = %q", b)
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	healthy := false
	for _, ev := range evs {
		healthy = healthy || (ev.Type == event.EnvHealth && strings.Contains(string(ev.Data), `"healthy"`))
	}
	if !healthy {
		t.Error("no env_health event")
	}
	if err := e.DeleteSession(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := hostRun(docker, "inspect", containerName(ses.ID)); err == nil {
		t.Error("the container outlived its session")
	}
}

// hostRun runs a host command for the test, through the environment layer.
func hostRun(argv ...string) error {
	_, err := hostOutput(argv...)
	return err
}

// hostOutput is what a host command printed, run as hostRun runs it.
func hostOutput(argv ...string) (string, error) {
	l, err := environment.NewLocal(environment.LocalOptions{Root: os.TempDir(), Guard: allowAllGuard{}})
	if err != nil {
		return "", err
	}
	res, err := l.Exec(context.Background(), environment.ExecSpec{Argv: argv, Timeout: 30 * time.Second})
	if err == nil && res.ExitCode != 0 {
		err = os.ErrNotExist
	}
	return res.Output, err
}

// linuxDocker is the docker command for a test that starts a session's container, or skips
// where that is not wanted, since the first one downloads the image of what looks after them,
// where no daemon runs, and where it runs Windows containers.
func linuxDocker(t *testing.T) string {
	t.Helper()
	if os.Getenv("FREELOOP_TEST_BOX") == "" {
		t.Skip("set FREELOOP_TEST_BOX=1 to run what needs Docker")
	}
	docker, err := environment.FindDocker()
	if err != nil {
		t.Skip(err)
	}
	kind, err := hostOutput(docker, "info", "--format", "{{.OSType}}")
	if err != nil {
		t.Skip("no Docker daemon is running")
	}
	if kind = strings.TrimSpace(kind); kind != "linux" {
		t.Skipf("the Docker daemon runs %s containers, not Linux ones", kind)
	}
	return docker
}

type allowAllGuard struct{}

func (allowAllGuard) CheckRead(string) error  { return nil }
func (allowAllGuard) CheckWrite(string) error { return nil }

// A worktree session in a Docker environment sees the main checkout's .git
// its worktree points into, so git works in the container; the
// repository's hooks and config are read-only there, and what it has for
// other worktrees, so a command cannot plant what the user's own git on
// the host would run. Skipped without Docker.
func TestDockerWorktreeGit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	linuxDocker(t)
	cache, _ := os.UserCacheDir()
	base, err := os.MkdirTemp(cache, "freeloop-docker-worktree-")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(base)
	root := filepath.Join(base, "repo")
	os.MkdirAll(root, 0o755)
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "config", "user.name", "t")
	gitIn(t, root, "config", "user.email", "t@t")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644)
	gitIn(t, root, "add", "a.txt")
	gitIn(t, root, "commit", "-qm", "init")
	gitIn(t, root, "worktree", "add", "-q", filepath.Join(base, "other"))
	common := environment.Canonical(filepath.Join(root, ".git"))

	dir := filepath.Join(base, "data")
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "box.yaml"), []byte("name: Box\nkind: docker\nimage: alpine:3.20\n"), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	withScript(e, "s",
		scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": "test -f " + common + "/HEAD && echo seen > seen.txt; " +
			"touch " + common + "/hooks/pre-commit 2>/dev/null && echo hook >> wrote.txt; echo '[core]' >> " + common + "/config 2>/dev/null && echo config >> wrote.txt; " +
			"for f in other/commondir other/config.worktree new; do echo x > " + common + "/worktrees/$f 2>/dev/null && echo $f >> wrote.txt; done; " +
			"own=$(sed 's/^gitdir: //' .git) && touch $own/index.lock && rm $own/index.lock && echo own >> seen.txt; true"}}}},
		scripted.Step{Text: "done"},
	)
	e.SetProjectTrust(ctx, root, true)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", EnvironmentID: "box", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.DeleteSession(ctx, ses.ID)
	stop := make(chan struct{})
	approveAll(e, stop)
	defer close(stop)
	e.Prompt(ctx, ses.ID, "go")
	waitIdle(t, e, ch, ses.ID)
	if b, _ := os.ReadFile(filepath.Join(ses.Worktree, "seen.txt")); string(b) != "seen\nown\n" {
		t.Errorf("the container does not see the main checkout's .git, or cannot write its worktree's part of it (seen.txt = %q)", b)
	}
	if b, _ := os.ReadFile(filepath.Join(ses.Worktree, "wrote.txt")); len(b) > 0 {
		t.Errorf("the container wrote the repository's %s", b)
	}
	if _, err := os.Stat(filepath.Join(common, "hooks", "pre-commit")); err == nil {
		t.Error("a hook was planted")
	}
}

// ENV-012: sessions of one repository, each in the sandbox's container, are nothing to each
// other: one in a worktree writes its own part of the repository, from which git takes what it
// runs there, and none writes another's. Git works in all of them at once, and none is stopped
// for what it does itself or for what another does.
func TestDockerSandboxesOfOneRepository(t *testing.T) {
	linuxDocker(t)
	ctx := context.Background()
	root := boxProject(t)
	gitIn(t, root, "worktree", "add", "-q", filepath.Join(filepath.Dir(root), "other"))
	e := openTest(t, filepath.Join(filepath.Dir(root), "data")) // the sessions' worktrees are beside it
	defer e.Close()
	sandboxFile(t, e, nil, "")
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	type inBox struct {
		name, sid string
		*environment.Docker
	}
	var boxes []inBox
	for _, name := range []string{"the main checkout", "a worktree", "another worktree"} {
		ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: DemoProviderID, EnvironmentID: SandboxedEnvironmentID, Worktree: name != "the main checkout"})
		if err != nil {
			t.Fatal(err)
		}
		defer e.DeleteSession(ctx, ses.ID)
		cfg, err := e.usableEnvironmentOf(ses)
		if err != nil || !cfg.Boxed {
			t.Fatalf("the session's sandbox is no container: %+v, %v", cfg, err)
		}
		d, leave, err := e.joinContainer(ctx, ses, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer leave()
		boxes = append(boxes, inBox{name, ses.ID, d})
	}
	does := func(b inBox, command string) (string, bool) {
		t.Helper()
		res, err := b.Exec(ctx, environment.ExecSpec{Command: command})
		if err != nil {
			t.Fatalf("%s, %s: %v\n%s", b.name, command, err, told(t, e, b.sid))
		}
		return res.Output, res.ExitCode == 0
	}
	for _, b := range boxes {
		other := "cd '" + b.Inside(filepath.Join(root, ".git", "worktrees", "other")) + "' && "
		if out, ok := does(b, other+"test -f commondir"); !ok {
			t.Fatalf("%s: the other worktree's part is not in the container: %s", b.name, out)
		}
		for _, command := range []string{"echo ../../../evil > commondir", "echo x > gitdir", "echo x > config.worktree", "mkdir rebase-merge", "mv ../other ../moved", "mkdir ../new"} {
			if _, ok := does(b, other+command); ok {
				t.Errorf("%s: the container did this in another worktree's part of the repository: %s", b.name, command)
			}
		}
	}
	const me = "git -c user.name=a -c user.email=a@b.invalid "
	for i, command := range []string{
		"echo x > new.txt; git status", "git add new.txt && git status", me + "commit -qm new", "echo y > new.txt; " + me + "stash; git stash pop", "git add -u && " + me + "commit -q --amend -m newer",
		me + "rebase -q --exec true HEAD~1", "git switch -qc side && git switch -q - && git branch -D side",
	} {
		for _, b := range boxes {
			if out, ok := does(b, command); !ok {
				t.Errorf("%s: step %d, %s: %s", b.name, i, command, out)
			}
		}
	}
	time.Sleep(3 * time.Second)
	for _, b := range boxes {
		if out, ok := does(b, "git log --format=%s -1"); !ok || strings.TrimSpace(out) != "newer" {
			t.Errorf("%s: its last commit is %q", b.name, out)
		}
		if said := told(t, e, b.sid); strings.Contains(said, string(event.Notice)) || strings.Contains(said, "stopped") {
			t.Errorf("%s: the user was told\n%s", b.name, said)
		}
	}
}

// Audit #50: with a planted .git/commondir the container got no read-only part of
// .git at all, so it could write the repository's own config and hooks, which
// outlast the planted file. Now .git is read-only whole, as the sandbox closes it.
func TestDockerClosesAPlantedGitDir(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	repo := gitRepo(t)
	host, err := e.localEnv(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	dotGit := filepath.Join(host.Root(), ".git")
	opts := environment.DockerOptions{Root: host.Root()}
	e.gitMounts(ctx, host, &opts)
	if !slices.Contains(opts.ReadOnly, filepath.Join(dotGit, "config")) || slices.Contains(opts.ReadOnly, dotGit) {
		t.Fatalf("a plain repository: %v", opts.ReadOnly)
	}
	evil := filepath.Join(repo, ".git", "evil")
	for _, d := range []string{"objects", "refs"} {
		os.MkdirAll(filepath.Join(evil, d), 0o755)
	}
	os.WriteFile(filepath.Join(evil, "config"), []byte("[core]\n\trepositoryformatversion = 0\n"), 0o644)
	os.WriteFile(filepath.Join(repo, ".git", "commondir"), []byte("evil\n"), 0o644)
	opts = environment.DockerOptions{Root: host.Root()}
	e.gitMounts(ctx, host, &opts)
	if !slices.Contains(opts.ReadOnly, dotGit) {
		t.Errorf("a planted common directory left .git writable: %v", opts.ReadOnly)
	}
	if len(opts.Mounts) != 0 {
		t.Errorf("a planted common directory was mounted: %v", opts.Mounts)
	}
}

// OQ-026: with a real daemon, the setup and archive commands see Linux, the
// session's port and the environment's variables, and the setup's files are
// there when the session's own commands run. Skipped without Docker.
func TestDockerWorktreeScripts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	docker := linuxDocker(t)
	cache, _ := os.UserCacheDir()
	base, err := os.MkdirTemp(cache, "freeloop-docker-scripts-")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(base)
	repo := filepath.Join(base, "repo")
	os.MkdirAll(filepath.Join(repo, ProjectDir), 0o755)
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	gitIn(t, repo, "add", "a.txt")
	gitIn(t, repo, "commit", "-qm", "one")
	os.WriteFile(filepath.Join(repo, ProjectDir, config.WorktreeFileName), []byte(
		"setup: echo \"$(uname -s) $FREELOOP_PORT $GREETING\" > setup.txt\narchive: uname -s > archived.txt\n"), 0o644)
	dir := filepath.Join(base, "data")
	e := openTest(t, dir)
	defer e.Close()
	e.SetProjectTrust(ctx, repo, true)
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "box.yaml"), []byte("name: Box\nkind: docker\nimage: alpine:3.20\nenv:\n  GREETING: hi\n"), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: DemoProviderID, EnvironmentID: "box", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	defer hostRun(docker, "rm", "-f", containerName(ses.ID))
	if err := e.waitSetup(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Linux %d hi\n", ses.PortBase)
	if b, _ := os.ReadFile(filepath.Join(ses.Worktree, "setup.txt")); string(b) != want {
		t.Errorf("setup.txt = %q, want %q", b, want)
	}
	if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
		t.Fatal(err)
	}
	// The worktree stays: it holds files that are not committed.
	if b, _ := os.ReadFile(filepath.Join(ses.Worktree, "archived.txt")); string(b) != "Linux\n" {
		t.Errorf("archived.txt = %q", b)
	}
}

// ENV-011 (issue 100): a folder added to a session in a Docker environment is in its
// container once the container is made again at its next start: a command there
// writes an ordinary file in it and cannot write its .git config and hooks or its
// .freeloop. Skipped without Docker.
func TestDockerSessionTakesAnAddedFolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	linuxDocker(t)
	cache, _ := os.UserCacheDir()
	base, err := os.MkdirTemp(cache, "freeloop-docker-folders-")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(base)
	repo := func(name string) string {
		dir := filepath.Join(base, name)
		os.MkdirAll(dir, 0o755)
		gitIn(t, dir, "init", "-q")
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
		gitIn(t, dir, "add", "a.txt")
		gitIn(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
		return environment.Canonical(dir)
	}
	root, lib := repo("app"), repo("lib")
	dir := filepath.Join(base, "data")
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "box.yaml"), []byte("name: Box\nkind: docker\nimage: alpine:3.20\n"), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	write := "echo x > " + lib + "/made.txt; touch " + lib + "/.git/hooks/pre-commit 2>/dev/null && echo hook >> " + root + "/wrote.txt; " +
		"echo '[core]' >> " + lib + "/.git/config 2>/dev/null && echo config >> " + root + "/wrote.txt; " +
		"mkdir -p " + lib + "/.freeloop 2>/dev/null; echo x > " + lib + "/.freeloop/hooks.yaml 2>/dev/null && echo freeloop >> " + root + "/wrote.txt; true"
	withScript(e, "s",
		scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": write}}}},
		scripted.Step{Text: "done"},
	)
	e.SetProjectTrust(ctx, root, true)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", EnvironmentID: "box"})
	if err != nil {
		t.Fatal(err)
	}
	defer e.DeleteSession(ctx, ses.ID)
	stop := make(chan struct{})
	approveAll(e, stop)
	defer close(stop)
	// The container is made without the folder, as the Terminal tab makes it, and
	// stops as the session's runtime does.
	cfg, _ := e.environment("box")
	d, err := e.sessionContainer(ctx, e.sharedContainer(ses.ID), ses, cfg)
	if err != nil {
		t.Fatal(err)
	}
	d.Stop(ctx)
	if _, err := e.AddFolder(ctx, ses.ID, lib); err != nil {
		t.Fatal(err)
	}
	if info, _ := e.SessionFolders(ctx, ses.ID); !info.NextStart {
		t.Errorf("the tab is not told the folder waits for the container's next start: %+v", info)
	}
	// Its next start makes it again with the folder.
	e.Prompt(ctx, ses.ID, "write")
	waitIdle(t, e, ch, ses.ID)
	if b, _ := os.ReadFile(filepath.Join(lib, "made.txt")); string(b) != "x\n" {
		evs, _ := e.Events(ctx, ses.ID, 0, 0)
		var seen []string
		for _, ev := range evs {
			switch ev.Type {
			case event.EnvHealth, event.Error, event.Notice, event.ToolCallUpdate, event.PermissionDecided:
				seen = append(seen, string(ev.Type)+" "+string(ev.Data))
			}
		}
		t.Errorf("the container did not write the added folder (made.txt = %q):\n%s", b, strings.Join(seen, "\n"))
	}
	if b, _ := os.ReadFile(filepath.Join(root, "wrote.txt")); len(b) > 0 {
		t.Errorf("the container wrote the added folder's %s", b)
	}
	if info, _ := e.SessionFolders(ctx, ses.ID); info.NextStart {
		t.Errorf("after the container was made again: %+v", info)
	}
}
