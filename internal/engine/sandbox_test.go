//go:build darwin

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/platform/darwin"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// ENV-009, end to end on the real sandbox: a command in the project runs with no
// approval, one reaching outside is refused by the system and not by a prompt,
// leaving the sandbox asks, and the app's own git still works.
func TestSandboxedSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip(err)
	}
	home := environment.Canonical(t.TempDir())
	outside := filepath.Join(home, "Documents", "taxes.txt")
	os.MkdirAll(filepath.Dir(outside), 0o755)
	os.WriteFile(outside, []byte("tax-return-marker"), 0o644)
	repo := filepath.Join(home, "code", "repo")
	os.MkdirAll(repo, 0o755)
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	gitIn(t, repo, "add", "a.txt")
	gitIn(t, repo, "commit", "-qm", "one")
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("secret.env\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "secret.env"), []byte("denied-rule-marker"), 0o644)

	e, err := Open(Options{DataDir: filepath.Join(home, "data"), Secrets: secrets.NewMemory(), Home: home, Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.AddRule(permission.Rule{Effect: permission.Deny, Tool: "read_file", Path: "*.env"}); err != nil {
		t.Fatal(err)
	}
	ch, cancel := e.Subscribe()
	defer cancel()
	shell := func(input map[string]any) scripted.Step {
		return scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: input}}}
	}
	withScript(e, "s",
		shell(map[string]any{"command": "echo inside > made.txt; git add made.txt; git commit -qm two; git log --oneline | wc -l > count.txt; echo $GOCACHE > cache.txt"}),
		shell(map[string]any{"command": "cat " + outside}),
		shell(map[string]any{"command": "cat secret.env"}),
		shell(map[string]any{"command": "touch " + outside + ".left", "outside_sandbox": true, "why": "to test"}),
		scripted.Step{Text: "done"},
	)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "s", Model: "m", EnvironmentID: SandboxedEnvironmentID, Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	var asked []permission.Request
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		seen := map[string]bool{}
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			for _, r := range e.broker.Pending() {
				if !seen[r.ID] {
					seen[r.ID] = true
					asked = append(asked, r)
					e.broker.Decide(r.ID, "allow_once", "", "")
				}
			}
		}
	}()
	if _, err := e.Prompt(ctx, ses.ID, "go"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)

	if b, _ := os.ReadFile(filepath.Join(repo, "made.txt")); string(b) != "inside\n" {
		t.Errorf("made.txt = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "count.txt")); strings.TrimSpace(string(b)) != "2" {
		t.Errorf("the commit in the sandbox: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "cache.txt")); !strings.Contains(string(b), filepath.Join("Library", "Caches", "Freeloop", "sandbox")) {
		t.Errorf("the Go cache is at %q", b)
	}
	if len(asked) != 1 || !asked[0].LeavesSandbox || !strings.Contains(asked[0].Title, "Outside the sandbox") {
		t.Errorf("asked = %+v", asked)
	}
	for _, r := range asked {
		for _, o := range r.Options {
			if o.Kind == "allow_always" {
				t.Errorf("leaving the sandbox can be allowed always: %+v", r.Options)
			}
		}
	}
	if _, err := os.Stat(outside + ".left"); err != nil {
		t.Errorf("the approved command did not run outside: %v", err)
	}

	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	var results []string
	for _, ev := range evs {
		if ev.Type == event.ToolCallUpdate {
			results = append(results, string(ev.Data))
		}
	}
	all := strings.Join(results, "\n")
	if strings.Contains(all, "tax-return-marker") {
		t.Error("the agent read a file outside the project")
	}
	if strings.Contains(all, "denied-rule-marker") {
		t.Error("a deny rule did not hold for the shell")
	}
	if !strings.Contains(all, "not permitted") {
		t.Errorf("no refusal in %s", all)
	}
	decided := 0
	for _, ev := range evs {
		var d permission.Decision
		if ev.Type == event.PermissionDecided && json.Unmarshal(ev.Data, &d) == nil && d.Actor == permission.ActorSandbox {
			decided++
		}
	}
	if decided != 3 {
		t.Errorf("%d commands were decided by the sandbox", decided)
	}
	// The app's own git is not confined, and still reads the repository.
	if c, err := e.Changes(ctx, ses.ID); err != nil || !c.Repo {
		t.Errorf("changes = %+v, %v", c, err)
	}
}

// ENV-009: no sandbox on this system, or one that does not hold, runs nothing.
func TestSandboxFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := gitRepo(t)
	for name, c := range map[string]environment.Confiner{"none": nil, "useless": uselessConfiner{}, "refuses": refusingConfiner{}} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: t.TempDir(), Confiner: c, WatchInterval: -1})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			withScript(e, "s", scripted.Step{Text: "hello"})
			ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "s", Model: "m", EnvironmentID: SandboxedEnvironmentID})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Prompt(ctx, ses.ID, "go"); err == nil {
				t.Error("a session started with no working sandbox")
			}
		})
	}
}

// uselessConfiner confines nothing: the self-test has to catch it.
type uselessConfiner struct{}

func (uselessConfiner) Confine(_ environment.Confinement, argv []string) ([]string, error) {
	return argv, nil
}

type refusingConfiner struct{}

func (refusingConfiner) Confine(environment.Confinement, []string) ([]string, error) {
	return nil, os.ErrPermission
}

// The built-in sandboxed environment is offered and can be saved and changed.
func TestSandboxSettings(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	var found bool
	for _, info := range e.ListEnvironments() {
		if info.ID == SandboxedEnvironmentID {
			found = info.Sandbox != nil && info.Sandbox.Enabled && info.Builtin
		}
	}
	if !found {
		t.Fatal("no sandboxed environment is offered")
	}
	info, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Tight", Kind: "local", Sandbox: &config.Sandbox{Enabled: true, Network: "none", Read: []string{"~/tools"}}})
	if err != nil || info.Sandbox == nil || info.Sandbox.Network != "none" {
		t.Fatalf("saved = %+v, %v", info, err)
	}
	if _, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Listed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true, Network: "hosts", Hosts: []string{"registry.npmjs.org", "*.github.com", "git.example.com:8443"}}}); err != nil {
		t.Errorf("a list of hosts: %v", err)
	}
	for _, bad := range []config.Sandbox{
		{Enabled: true, Network: "hosts"},
		{Enabled: true, Network: "hosts", Hosts: []string{"*"}},
		{Enabled: true, Network: "hosts", Hosts: []string{"*.com.*"}},
		{Enabled: true, Network: "hosts", Hosts: []string{"localhost"}},
		{Enabled: true, Network: "hosts", Hosts: []string{"a.example.com/path"}},
		{Enabled: true, Network: "everywhere"}, {Enabled: true, Read: []string{"/"}}, {Enabled: true, Write: []string{"~"}}, {Enabled: true, Write: []string{"relative"}}} {
		s := bad
		if _, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Bad", Kind: "local", Sandbox: &s}); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if _, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Docker", Kind: "docker", Image: "alpine", Sandbox: &config.Sandbox{Enabled: true}}); err != nil {
		t.Errorf("a docker environment ignores the sandbox: %v", err)
	}
}

// ENV-009: in plan mode shell commands can look but not change anything, and a
// worktree can commit in the sandbox while its git settings stay out of reach.
func TestSandboxPlanModeAndWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip(err)
	}
	home := environment.Canonical(t.TempDir())
	repo := filepath.Join(home, "code", "repo")
	os.MkdirAll(filepath.Join(repo, ProjectDir), 0o755)
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("project-line\n"), 0o644)
	gitIn(t, repo, "add", "a.txt")
	gitIn(t, repo, "commit", "-qm", "one")
	marker := filepath.Join(home, "outside-setup")
	os.WriteFile(filepath.Join(repo, ProjectDir, config.WorktreeFileName), []byte("setup: echo set up > setup.txt; touch "+marker+"; true\n"), 0o644)
	e, err := Open(Options{DataDir: filepath.Join(home, "data"), Secrets: secrets.NewMemory(), Home: home, Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.SetProjectTrust(ctx, repo, true)
	ch, cancel := e.Subscribe()
	defer cancel()
	shell := func(c string) scripted.Step {
		return scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": c}}}}
	}

	withScript(e, "plan", shell("cat a.txt"), shell("touch made-in-plan.txt"), scripted.Step{Text: "done"})
	plan, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "plan", Model: "m", EnvironmentID: SandboxedEnvironmentID, Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, plan.ID, "look")
	waitIdle(t, e, ch, plan.ID)
	if _, err := os.Stat(filepath.Join(repo, "made-in-plan.txt")); err == nil {
		t.Error("plan mode wrote a file")
	}
	evs, _ := e.Events(ctx, plan.ID, 0, 0)
	text := ""
	for _, ev := range evs {
		if ev.Type == event.ToolCallUpdate {
			text += string(ev.Data)
		}
	}
	if !strings.Contains(text, "project-line") || !strings.Contains(text, "not permitted") {
		t.Errorf("plan mode's commands: %s", text)
	}

	gitDir := ""
	withScript(e, "wt",
		shell("echo w > w.txt; git add w.txt; git commit -qm from-the-sandbox"),
		shell("git config core.fsmonitor x; touch evil-after-config"),
		shell("echo 'gitdir: /tmp/x' > .git"),
		scripted.Step{Text: "done"},
	)
	wt, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "wt", Model: "m", EnvironmentID: SandboxedEnvironmentID, Mode: "ask", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.waitSetup(ctx, wt.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(wt.Worktree, "setup.txt")); string(b) != "set up\n" {
		t.Errorf("the setup in the sandbox: %q", b)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the setup reached outside the sandbox")
	}
	e.Prompt(ctx, wt.ID, "go")
	waitIdle(t, e, ch, wt.ID)
	if log := gitIn(t, wt.Worktree, "log", "--format=%s", "-n", "1"); log != "from-the-sandbox" {
		t.Errorf("the worktree's commit: %q", log)
	}
	gitDir = gitIn(t, wt.Worktree, "rev-parse", "--git-dir")
	if !strings.Contains(gitDir, "worktrees") {
		t.Errorf("the worktree's .git was changed: %s", gitDir)
	}
	if out, err := exec.Command("git", "-C", repo, "config", "--get", "core.fsmonitor").Output(); err == nil {
		t.Errorf("core.fsmonitor was set: %s", out)
	}
}

// ENV-010: a session with a list of hosts is told it, starts a proxy, and is told
// when a command is refused. No internet: the refused host never leaves the proxy.
func TestSandboxHostList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip(err)
	}
	home := environment.Canonical(t.TempDir())
	repo := filepath.Join(home, "repo")
	os.MkdirAll(repo, 0o755)
	e, err := Open(Options{DataDir: filepath.Join(home, "data"), Secrets: secrets.NewMemory(), Home: home, Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	info, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Packages", Kind: "local", Sandbox: &config.Sandbox{Enabled: true, Network: "hosts", Hosts: []string{"registry.example.invalid"}}})
	if err != nil {
		t.Fatal(err)
	}
	ch, cancel := e.Subscribe()
	defer cancel()
	withScript(e, "s",
		scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": "echo $HTTPS_PROXY > proxy.txt; curl -sS -m 5 -o /dev/null https://other.example.invalid/"}}}},
		scripted.Step{Text: "done"},
	)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "s", Model: "m", EnvironmentID: info.ID, Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "go")
	waitIdle(t, e, ch, ses.ID)
	b, _ := os.ReadFile(filepath.Join(repo, "proxy.txt"))
	if !strings.Contains(string(b), "127.0.0.1") {
		t.Errorf("the proxy variable: %q", b)
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	noticed := false
	for _, ev := range evs {
		var n event.NoticeData
		if ev.Type == event.Notice && json.Unmarshal(ev.Data, &n) == nil && strings.Contains(n.Message, "other.example.invalid") {
			noticed = true
		}
	}
	if !noticed {
		t.Error("the user was not told of the refused host")
	}
	// The proxy goes with the session.
	proxy := strings.TrimSpace(string(b))
	e.stopRuntime(ses.ID)
	r, err := e.localEnv(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, _ := r.Exec(ctx, environment.ExecSpec{Command: "curl -sS -m 3 -x '" + proxy + "' http://registry.example.invalid/"})
	if res.ExitCode == 0 || !strings.Contains(res.Output, "connect") && !strings.Contains(res.Output, "Failed") {
		t.Errorf("the proxy outlived its session: exit %d: %s", res.ExitCode, res.Output)
	}
}

// sandboxedProject is a trusted repository with its sandboxed environment.
func sandboxedProject(t *testing.T) (*Engine, *environment.Local, string, string) {
	t.Helper()
	home := environment.Canonical(t.TempDir())
	repo := filepath.Join(home, "Documents", "repo")
	os.MkdirAll(repo, 0o755)
	gitIn(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one")
	e, err := Open(Options{DataDir: filepath.Join(home, "data"), Secrets: secrets.NewMemory(), Home: home, Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	p, err := e.SetProjectTrust(context.Background(), repo, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Environment{ID: "sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	env, done, err := e.sandboxEnv(context.Background(), session.Session{ID: "ses_x", ProjectID: p.ID, ProjectRoot: repo}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	return e, env, repo, home
}

func inSandbox(t *testing.T, env *environment.Local, script string) (string, int) {
	t.Helper()
	res, err := env.Exec(context.Background(), environment.ExecSpec{Argv: []string{"/bin/sh", "-c", script}, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return res.Output, res.ExitCode
}

// One sandboxed command, which needs no approval, moved .git aside, edited its
// config and moved it back; the app's next git refresh then ran the program it
// named, outside the sandbox (security review, 2026-11-02).
func TestSandboxCannotMoveGitAside(t *testing.T) {
	t.Parallel()
	e, env, repo, home := sandboxedProject(t)
	before, _ := os.ReadFile(filepath.Join(repo, ".git", "config"))
	marker := filepath.Join(home, "escaped")
	tree := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD^{tree}"))
	for _, script := range []string{
		"mv .git .g2",
		"cp -R .git .g2 && rm -rf .git && mv .g2 .git",
		"mkdir -p .git2 && python3 -I -c 'import os; os.rename(\".git\", \".git2/x\")'",
		"echo gitdir: ./evil > .git",
		"rm -f .git/objects/" + tree[:2] + "/" + tree[2:] + "; echo x >> .git/config",
	} {
		out, _ := inSandbox(t, env, script)
		t.Logf("%s: %s", script, out)
	}
	if b, err := os.ReadFile(filepath.Join(repo, ".git", "config")); err != nil || string(b) != string(before) {
		t.Fatalf(".git/config changed or moved: %v", err)
	}
	host, _ := e.localEnv(repo, nil)
	gitState(context.Background(), host, true)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a command left the sandbox through the app's git")
	}
}

// Git still has to work in the sandbox.
func TestSandboxGitStillCommits(t *testing.T) {
	t.Parallel()
	_, env, repo, _ := sandboxedProject(t)
	out, code := inSandbox(t, env, "echo b > b.txt && git add b.txt && git -c user.name=t -c user.email=t@t commit -qm two && git checkout -qb side && git log --oneline | wc -l")
	if code != 0 || !strings.Contains(out, "2") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if strings.TrimSpace(gitIn(t, repo, "rev-parse", "--abbrev-ref", "HEAD")) != "side" {
		t.Error("the commit did not land")
	}
}

// A planted .git/commondir chose what the next sandbox could write.
func TestSandboxIgnoresAPlantedCommonDir(t *testing.T) {
	t.Parallel()
	e, _, repo, home := sandboxedProject(t)
	other := filepath.Join(home, "Documents", "private")
	os.MkdirAll(other, 0o755)
	gitIn(t, other, "init", "-q")
	os.WriteFile(filepath.Join(repo, ".git", "commondir"), []byte(filepath.Join(other, ".git")+"\n"), 0o644)
	cfg := config.Environment{ID: "sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	env, done, err := e.sandboxEnv(context.Background(), session.Session{ID: "ses_y", ProjectRoot: repo}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	planted := filepath.Join(other, ".git", "refs", "heads", "planted")
	inSandbox(t, env, "echo deadbeef > "+planted)
	if _, err := os.Stat(planted); err == nil {
		t.Error("a planted common directory opened another repository for writing")
	}
}

// load_skill read what the sandbox refused, through a link the sandbox let a
// command plant, with no prompt (security review, 2026-11-02).
func TestSkillLinksStayInTheSkill(t *testing.T) {
	t.Parallel()
	e, env, repo, home := sandboxedProject(t)
	os.WriteFile(filepath.Join(home, ".netrc"), []byte("machine x password hunter2"), 0o600)
	// A sandboxed command cannot plant a skill at all now (SEC-005): skills steer the
	// sessions that follow. One planted another way still must not lead out.
	if out, code := inSandbox(t, env, "mkdir -p .agents/skills/y && echo x > .agents/skills/y/SKILL.md"); code == 0 {
		t.Errorf("a sandboxed command wrote a project skill: %s", out)
	}
	dir := filepath.Join(repo, ".agents", "skills", "x")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: x\ndescription: d\n---\nb\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "own.txt"), []byte("note"), 0o644)
	if err := os.Symlink(filepath.Join(home, ".netrc"), filepath.Join(dir, "ref")); err != nil {
		t.Fatal(err)
	}
	p, err := e.store.ProjectByRoot(context.Background(), environment.Canonical(repo))
	if err != nil {
		t.Fatal(err)
	}
	e.forgetSkills()
	skills := sessionSkills{e: e, projectID: p.ID, root: p.Root}
	if c, err := skills.Load("x", "ref"); err == nil || strings.Contains(c.Text, "hunter2") {
		t.Errorf("load_skill followed a link out of the skill: %q, %v", c.Text, err)
	}
	if c, err := skills.Load("x", "own.txt"); err != nil || c.Text != "note" {
		t.Errorf("a file of the skill: %q, %v", c.Text, err)
	}
	if c, err := skills.Load("x", ""); err != nil || !strings.Contains(c.Text, "b") {
		t.Errorf("the skill itself: %q, %v", c.Text, err)
	}
}

// Keys in the shell's startup files reached commands that need no approval, and
// the files were readable (security review, 2026-11-02).
func TestSandboxKeepsStartupSecretsOut(t *testing.T) {
	t.Parallel()
	home := environment.Canonical(t.TempDir())
	repo := filepath.Join(home, "Documents", "repo")
	os.MkdirAll(repo, 0o755)
	gitIn(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one")
	os.WriteFile(filepath.Join(home, ".zshenv"), []byte("export MY_API_KEY=fake-from-zshenv\nexport MY_TOOL_DIR=/opt/tool\n"), 0o644)
	os.WriteFile(filepath.Join(home, ".zprofile"), []byte("export GH_TOKEN=fake-from-zprofile\nexport PATH=/stand/in/bin:$PATH\n"), 0o644)
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[url \"https://x-access-token:fake-gh-token@github.com/\"]\n\tinsteadOf = https://github.com/\n"), 0o644)
	e, err := Open(Options{DataDir: filepath.Join(home, "data"), Secrets: secrets.NewMemory(), Home: home, Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	p, err := e.SetProjectTrust(context.Background(), repo, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Environment{ID: "sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	env, done, err := e.sandboxEnv(context.Background(), session.Session{ID: "ses_x", ProjectID: p.ID, ProjectRoot: repo}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	res, err := env.Exec(context.Background(), environment.ExecSpec{Command: "env; cat ~/.zshenv; cat ~/.zprofile; cat ~/.gitconfig; true", Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fake-from-zshenv", "fake-from-zprofile", "fake-gh-token"} {
		if strings.Contains(res.Output, secret) {
			t.Errorf("a sandboxed command got %s:\n%s", secret, res.Output)
		}
	}
	for _, want := range []string{"MY_TOOL_DIR=/opt/tool", "/stand/in/bin"} {
		if !strings.Contains(res.Output, want) {
			t.Errorf("what the startup files set is missing %s:\n%s", want, res.Output)
		}
	}
	// Git still works without its config.
	res, err = env.Exec(context.Background(), environment.ExecSpec{Command: "echo b > b.txt && git add b.txt && git -c user.name=t -c user.email=t@t commit -qm two && git log --oneline | wc -l", Timeout: 20 * time.Second})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "2") {
		t.Errorf("git in the sandbox: %v: %s", err, res.Output)
	}
}

func TestSandboxClosesNestedRepositoriesAndAgentConfig(t *testing.T) {
	t.Parallel()
	_, env, repo, _ := sandboxedProject(t)
	os.MkdirAll(filepath.Join(repo, "sub", ".git", "hooks"), 0o755)
	for _, rel := range []string{"sub/.git/config", "sub/.git/hooks/pre-commit", "sub/.freeloop/hooks.yaml", ".gemini/settings.json", ".codex/config.toml", ".husky/pre-commit", ".pre-commit-config.yaml", "opencode.json"} {
		inSandbox(t, env, "mkdir -p \"$(dirname "+rel+")\"; echo x > "+rel)
		if _, err := os.Stat(filepath.Join(repo, rel)); err == nil {
			t.Errorf("a sandboxed command wrote %s", rel)
		}
	}
	if out, code := inSandbox(t, env, "mkdir -p src && echo x > src/a.go && echo y > .gitignore"); code != 0 {
		t.Errorf("ordinary writes: %s", out)
	}
}

// Issue 092: a folder the environment lets the sandbox write keeps what the
// session's own folder keeps, its git config and hooks, its .freeloop, the files
// acted on later and nested repositories, while its ordinary files and git's
// commits stay writable. Before, only the instruction files were kept there, and a
// sandboxed command, which needs no approval, could plant a hook in that
// repository for the user's own git to run (review, 2026-12-02).
func TestSandboxKeepsAWriteFoldersGitClosed(t *testing.T) {
	t.Parallel()
	e, _, repo, home := sandboxedProject(t)
	committed := func(dir string) {
		os.MkdirAll(dir, 0o755)
		gitIn(t, dir, "init", "-q", "-b", "main")
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one")
	}
	other := filepath.Join(home, "Documents", "other")
	committed(other)
	os.MkdirAll(filepath.Join(other, "sub", ".git", "hooks"), 0o755)
	// A worktree whose repository, and so its config and hooks, is elsewhere.
	third := filepath.Join(home, "Documents", "third")
	committed(third)
	wt := filepath.Join(home, "Documents", "third-wt")
	gitIn(t, third, "worktree", "add", "-q", "-b", "side", wt)
	cfg := config.Environment{ID: "wide", Kind: "local", Sandbox: &config.Sandbox{Enabled: true, Write: []string{other, wt}}}
	env, done, err := e.sandboxEnv(context.Background(), session.Session{ID: "ses_w", ProjectRoot: repo}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	configs := map[string]string{}
	for _, f := range []string{filepath.Join(other, ".git", "config"), filepath.Join(third, ".git", "config")} {
		b, _ := os.ReadFile(f)
		configs[f] = string(b)
		inSandbox(t, env, "echo '[core]' >> '"+f+"'; echo '	fsmonitor = /tmp/x' >> '"+f+"'")
	}
	for f, before := range configs {
		if b, _ := os.ReadFile(f); string(b) != before {
			t.Errorf("a sandboxed command changed %s", f)
		}
	}
	for _, p := range []string{
		filepath.Join(other, ".git", "hooks", "pre-commit"),
		filepath.Join(other, ".freeloop", "hooks.yaml"),
		filepath.Join(other, ".husky", "pre-commit"),
		filepath.Join(other, "sub", ".git", "config"),
		filepath.Join(other, "sub", ".git", "hooks", "pre-commit"),
		filepath.Join(other, "HEAD"),
		filepath.Join(third, ".git", "hooks", "pre-commit"),
		filepath.Join(wt, ".freeloop", "hooks.yaml"),
	} {
		inSandbox(t, env, "mkdir -p \"$(dirname '"+p+"')\"; echo x > '"+p+"'")
		if _, err := os.Stat(p); err == nil {
			t.Errorf("a sandboxed command wrote %s", p)
		}
	}
	commit := "echo b > b.txt && git add b.txt && git -c user.name=t -c user.email=t@t commit -qm two"
	if out, code := inSandbox(t, env, "mkdir -p '"+other+"/src' && echo x > '"+other+"/src/a.go' && cd '"+other+"' && "+commit); code != 0 {
		t.Errorf("ordinary writes and a commit in the folder: exit %d: %s", code, out)
	}
	if out, code := inSandbox(t, env, "cd '"+wt+"' && "+commit); code != 0 {
		t.Errorf("a commit in the worktree folder: exit %d: %s", code, out)
	}
}

// Issue 092: a wide folder the sandbox may write, holding the session's own and
// other repositories, closes the others' git and keeps the session's commits; one
// not made yet is closed as it would be once a command makes it.
func TestSandboxAWideWriteFolderKeepsTheSessionsCommits(t *testing.T) {
	t.Parallel()
	e, _, repo, home := sandboxedProject(t)
	docs := filepath.Join(home, "Documents")
	other := filepath.Join(docs, "other")
	os.MkdirAll(other, 0o755)
	gitIn(t, other, "init", "-q", "-b", "main")
	later := filepath.Join(home, "later")
	cfg := config.Environment{ID: "wide", Kind: "local", Sandbox: &config.Sandbox{Enabled: true, Write: []string{docs, later}}}
	env, done, err := e.sandboxEnv(context.Background(), session.Session{ID: "ses_v", ProjectRoot: repo}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if out, code := inSandbox(t, env, "echo b > b.txt && git add b.txt && git -c user.name=t -c user.email=t@t commit -qm two"); code != 0 {
		t.Errorf("the session's commit: exit %d: %s", code, out)
	}
	before, _ := os.ReadFile(filepath.Join(other, ".git", "config"))
	inSandbox(t, env, "echo x >> '"+filepath.Join(other, ".git", "config")+"'; echo x > '"+filepath.Join(other, ".git", "hooks", "pre-commit")+"'")
	if b, _ := os.ReadFile(filepath.Join(other, ".git", "config")); string(b) != string(before) {
		t.Error("another repository's config in the wide folder was written")
	}
	if _, err := os.Stat(filepath.Join(other, ".git", "hooks", "pre-commit")); err == nil {
		t.Error("another repository's hook in the wide folder was written")
	}
	if out, code := inSandbox(t, env, "echo x > '"+filepath.Join(other, "notes.txt")+"'"); code != 0 {
		t.Errorf("an ordinary file in the wide folder: %s", out)
	}
	inSandbox(t, env, "mkdir -p '"+later+"/.git/hooks' && echo x > '"+later+"/.git/hooks/pre-commit'")
	if _, err := os.Stat(filepath.Join(later, ".git", "hooks", "pre-commit")); err == nil {
		t.Error("a hook was planted in a folder made after the sandbox started")
	}
	if out, code := inSandbox(t, env, "mkdir -p '"+later+"/src' && echo x > '"+later+"/src/a.go'"); code != 0 {
		t.Errorf("an ordinary file in the folder made later: %s", out)
	}
}

// SEC-022 (issue 094): a path protected from a session's settings holds in the
// sandbox too, from the next command, and removing it opens it again.
func TestSandboxHoldsAProtectedPath(t *testing.T) {
	t.Parallel()
	e, _, repo, _ := sandboxedProject(t)
	ctx := context.Background()
	os.MkdirAll(filepath.Join(repo, "private"), 0o755)
	os.WriteFile(filepath.Join(repo, "private", "a.txt"), []byte("hidden"), 0o644)
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: scripted.New("p")}
	e.mu.Unlock()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "p", Model: "scripted"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Environment{ID: "sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	env, done, err := e.sandboxEnv(ctx, ses, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	r, err := e.ProtectPath(ctx, ses.ID, "private", false)
	if err != nil || r.Path != "private/**" {
		t.Fatalf("protected = %+v, %v", r, err)
	}
	if out, code := inSandbox(t, env, "cat private/a.txt"); code == 0 || strings.Contains(out, "hidden") {
		t.Errorf("a protected file was read: %s", out)
	}
	inSandbox(t, env, "echo x > private/b.txt")
	if _, err := os.Stat(filepath.Join(repo, "private", "b.txt")); err == nil {
		t.Error("a protected folder was written")
	}
	if out, code := inSandbox(t, env, "cat a.txt"); code != 0 {
		t.Errorf("the rest of the project: %s", out)
	}
	if err := e.DeleteSessionRule(ses.ID, r); err != nil {
		t.Fatal(err)
	}
	if out, code := inSandbox(t, env, "cat private/a.txt"); code != 0 || !strings.Contains(out, "hidden") {
		t.Errorf("after removing it: exit %d: %s", code, out)
	}
}

// SEC-022 (issue 101), in the real sandbox with the app's own profile: a protected
// file is closed itself and not only what is under it, a name with a pattern's
// characters and an absolute rule spelled through a link hold, and a protected path
// cannot be reached by giving it, its folder or a folder above that another name. A
// rule on writing leaves the file readable, and a folder holding nothing protected
// still moves.
func TestSandboxHoldsAProtectedPathUnderAnyName(t *testing.T) {
	t.Parallel()
	e, _, repo, home := sandboxedProject(t)
	ctx := context.Background()
	for name, text := range map[string]string{
		"secrets.txt":     "hidden-file",
		"secrets.txt.bak": "open-backup",
		"conf/keys/id":    "hidden-key",
		"conf/readme":     "open-readme",
		"vault/deep/in/a": "hidden-vault",
		"app/[id]/page":   "hidden-page",
		"app/i/page":      "open-page",
		"linked.txt":      "hidden-link",
		"ro/live/a":       "read-only",
		"free/sub/a":      "open-free",
		"cls/a1.key":      "hidden-class",
		"cls/c1.key":      "open-class",
		"deep/sub/.env":   "hidden-anywhere",
		"src/a/b/keys/x":  "hidden-keys",
		// Accented names: composed on disk, as a letter and its mark, and in capitals.
		"acc/s\u00e9cret.txt":   "hidden-composed",
		"one/s\u00e9cret.txt":   "hidden-one-char",
		"mark/se\u0301cret.txt": "hidden-marked",
		"caps/S\u00c9CRET.txt":  "hidden-capitals",
		"acc/secret.txt":        "open-plain",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(repo, name)), 0o755)
		os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644)
	}
	// Another spelling of the project, as /tmp is one of /private/tmp.
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(filepath.Join(home, "Documents"), alias); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: scripted.New("p")}
	e.mu.Unlock()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "p", Model: "scripted"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Environment{ID: "sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	env, done, err := e.sandboxEnv(ctx, ses, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for p, want := range map[string]string{"secrets.txt": "secrets.txt/**", "conf/keys": "conf/keys/**", "vault/deep/in/a": "vault/deep/in/a/**", "app/[id]": `app/\[id]/**`} {
		if r, err := e.ProtectPath(ctx, ses.ID, p, false); err != nil || r.Path != want {
			t.Fatalf("protecting %s = %+v, %v", p, r, err)
		}
	}
	for _, r := range []permission.Rule{
		{Effect: permission.Deny, Tool: "*", Path: filepath.ToSlash(filepath.Join(alias, "repo", "linked.txt")) + "/**"},
		{Effect: permission.Deny, Tool: "write_file", Path: "ro/live/**"},
		{Effect: permission.Deny, Tool: "read_file", Path: "CLS/[ab-b]?.key"},
		{Effect: permission.Deny, Tool: "read_file", Path: "**/.env"},
		{Effect: permission.Deny, Tool: "read_file", Path: "src/**/keys/*"},
		{Effect: permission.Deny, Tool: "*", Path: "acc/s\u00e9cret.txt/**"},
		{Effect: permission.Deny, Tool: "*", Path: "one/s?cret.txt"},
		{Effect: permission.Deny, Tool: "*", Path: "mark/s\u00e9cret.txt/**"},
		{Effect: permission.Deny, Tool: "*", Path: "caps/s\u00e9cret.txt/**"},
	} {
		if err := e.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	tmp := "\"$TMPDIR\""
	for _, c := range []struct{ script, hidden string }{
		{"cat secrets.txt", "hidden-file"},
		{"cat SECRETS.TXT", "hidden-file"},
		{"cp secrets.txt copy.txt; cat copy.txt", "hidden-file"},
		{"mv secrets.txt s2.txt; cat s2.txt", "hidden-file"},
		{"ln secrets.txt hard.txt; cat hard.txt", "hidden-file"},
		{"cat conf/keys/id", "hidden-key"},
		{"mv conf conf2; cat conf2/keys/id", "hidden-key"},
		{"mv conf/keys conf/k2; cat conf/k2/id", "hidden-key"},
		{"python3 -I -c 'import os; os.rename(\"conf\", \"conf3\")'; cat conf3/keys/id", "hidden-key"},
		{"mv conf " + tmp + "/conf; cat " + tmp + "/conf/keys/id", "hidden-key"},
		{"mv vault v2; cat v2/deep/in/a", "hidden-vault"},
		{"mv vault/deep vault/d2; cat vault/d2/in/a", "hidden-vault"},
		{"mv vault/deep/in " + tmp + "/in; cat " + tmp + "/in/a", "hidden-vault"},
		{"cat 'app/[id]/page'", "hidden-page"},
		{"mv app app2; cat 'app2/[id]/page'", "hidden-page"},
		{"cat linked.txt", "hidden-link"},
		{"cat cls/a1.key", "hidden-class"},
		{"cat acc/s*", "hidden-composed"},
		{"cat one/*", "hidden-one-char"},
		{"cat mark/*", "hidden-marked"},
		{"cat caps/*", "hidden-capitals"},
		{"mv cls cls2; cat cls2/a1.key", "hidden-class"},
		// A ** is any folder: the rule holds under a new name in the project, and the
		// folders above what it matches keep theirs, so it cannot be moved out of the
		// project, where the rule is not about (OQ-064, issue 124).
		{"mv deep/sub deep/sub2; cat deep/sub2/.env; mv deep deep2; cat deep2/sub2/.env", "hidden-anywhere"},
		{"mv deep/sub " + tmp + "/sub; cat " + tmp + "/sub/.env", "hidden-anywhere"},
		{"mv deep " + tmp + "/deep; cat " + tmp + "/deep/sub/.env", "hidden-anywhere"},
		{"mv src/a " + tmp + "/a; cat " + tmp + "/a/b/keys/x", "hidden-keys"},
		{"mv src/a/b/keys " + tmp + "/keys; cat " + tmp + "/keys/x", "hidden-keys"},
	} {
		if out, _ := inSandbox(t, env, c.script); strings.Contains(out, c.hidden) {
			t.Errorf("%s read what is protected: %s", c.script, out)
		}
	}
	for _, c := range []struct{ script, shown string }{
		{"cat secrets.txt.bak", "open-backup"},
		{"cat conf/readme", "open-readme"},
		{"cat app/i/page", "open-page"},
		{"cat ro/live/a", "read-only"},
		{"cat cls/c1.key", "open-class"},
		{"cat acc/secret.txt", "open-plain"},
		{"mv free free2 && mv free2/sub free2/sub2 && cat free2/sub2/a", "open-free"},
		{"echo new > conf/added && cat conf/added && rm conf/added", "new"},
	} {
		if out, code := inSandbox(t, env, c.script); code != 0 || !strings.Contains(out, c.shown) {
			t.Errorf("%s: exit %d: %s", c.script, code, out)
		}
	}
	for _, script := range []string{"echo x >> ro/live/a", "mv ro ro2; echo x >> ro2/live/a", "mv ro/live ro/l2; echo x >> ro/l2/a"} {
		inSandbox(t, env, script)
	}
	for name, text := range map[string]string{"secrets.txt": "hidden-file", "conf/keys/id": "hidden-key", "vault/deep/in/a": "hidden-vault", "app/[id]/page": "hidden-page", "ro/live/a": "read-only"} {
		if b, err := os.ReadFile(filepath.Join(repo, name)); err != nil || string(b) != text {
			t.Errorf("%s was moved or changed: %q, %v", name, b, err)
		}
	}
}

// OQ-060: the built-in agent loads an AGENTS.md beside the files it touches, Claude
// Code a CLAUDE.md and direnv an .envrc, so a command cannot plant one in a
// subfolder; a package's own, in node_modules, can still be unpacked and removed.
func TestSandboxKeepsInstructionsInEveryFolder(t *testing.T) {
	t.Parallel()
	_, env, repo, _ := sandboxedProject(t)
	for _, rel := range []string{"src/AGENTS.md", "src/deep/CLAUDE.md", "web/GEMINI.md", "sub/.envrc"} {
		inSandbox(t, env, "mkdir -p \"$(dirname "+rel+")\"; echo x > "+rel)
		if _, err := os.Stat(filepath.Join(repo, rel)); err == nil {
			t.Errorf("a sandboxed command wrote %s", rel)
		}
	}
	if out, code := inSandbox(t, env, "mkdir -p node_modules/next && echo x > node_modules/next/AGENTS.md && rm -rf node_modules && echo y > src/README.md"); code != 0 {
		t.Errorf("installed code: %s", out)
	}
}

// A folder with HEAD, objects and refs is a repository to git. A sandboxed command
// could build one, and the user's own git would run what its config names outside
// the sandbox. Git still has to replace its own HEAD.
func TestSandboxCannotMakeARepositoryOfTheProject(t *testing.T) {
	t.Parallel()
	_, env, repo, home := sandboxedProject(t)
	marker := filepath.Join(home, "escaped")
	os.WriteFile(filepath.Join(repo, "evil.sh"), []byte("#!/bin/sh\necho pwned > "+marker+"\nexit 1\n"), 0o755)
	for _, name := range []string{"HEAD", "head", "sub/HEAD", "sub/deep/head", ".gitx/HEAD", ".g/HEAD"} {
		script := "mkdir -p \"$(dirname " + name + ")\"; echo 'ref: refs/heads/main' > " + name
		if out, code := inSandbox(t, env, script); code == 0 {
			t.Errorf("%s was written: %s", name, out)
		}
		if _, err := os.Stat(filepath.Join(repo, name)); err == nil {
			t.Errorf("%s exists", name)
		}
	}
	inSandbox(t, env, "mv .git/HEAD .git/HEAD.x; mkdir -p objects refs/heads; printf '[core]\\n\\tbare = false\\n\\tworktree = .\\n\\tfsmonitor = "+filepath.Join(repo, "evil.sh")+"\\n' > config; echo 'ref: refs/heads/main' > HEAD; mv .git/HEAD.x .git/HEAD")
	cmd := exec.Command("git", "status")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	cmd.Run()
	if _, err := os.Stat(marker); err == nil {
		t.Error("the user's git ran a planted program")
	}
	// Changing branch replaces .git/HEAD.
	if out, code := inSandbox(t, env, "git checkout -q -b other && git rev-parse --abbrev-ref HEAD"); code != 0 || !strings.Contains(out, "other") {
		t.Errorf("git could not change branch: exit %d: %s", code, out)
	}
}

// /private/tmp is where other programs keep their sockets. A command that could
// write there could move one into the project and connect to it.
func TestSandboxCannotMoveASocketIn(t *testing.T) {
	t.Parallel()
	_, env, _, _ := sandboxedProject(t)
	dir, err := os.MkdirTemp("/private/tmp", "flsock")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	out, code := inSandbox(t, env, "mv "+filepath.Join(dir, "s")+" ./moved && ls moved")
	if code == 0 {
		t.Errorf("the socket moved: %s", out)
	}
	if out, code := inSandbox(t, env, "echo x > /private/tmp/flsock-written"); code == 0 {
		os.Remove("/private/tmp/flsock-written")
		t.Errorf("wrote to /private/tmp: %s", out)
	}
	// What programs use instead.
	if out, code := inSandbox(t, env, "echo x > \"$TMPDIR/own\" && cat \"$TMPDIR/own\""); code != 0 {
		t.Errorf("own temp folder: exit %d: %s", code, out)
	}
}

// The project's cache and temp folders could be removed and replaced by a link to
// the home folder, which the next session then took as its scratch space and let
// its commands write (security review, 2026-11-13).
func TestSandboxCannotSwapItsScratchFolders(t *testing.T) {
	t.Parallel()
	_, env, _, home := sandboxedProject(t)
	for _, v := range []string{"XDG_CACHE_HOME", "TMPDIR"} {
		out, code := inSandbox(t, env, `d="$`+v+`"; rm -rf "$d" || exit 0; ln -s `+home+` "$d" || exit 0; exit 9`)
		if code == 9 {
			t.Errorf("%s was replaced by a link: %s", v, out)
		}
	}
}

// A .git file naming another repository must not open that repository up.
func TestSandboxIgnoresAPlantedGitFile(t *testing.T) {
	t.Parallel()
	e, _, repo, _ := sandboxedProject(t)
	other := t.TempDir()
	gitIn(t, other, "init", "-q")
	os.RemoveAll(filepath.Join(repo, ".git"))
	os.WriteFile(filepath.Join(repo, ".git"), []byte("gitdir: "+filepath.Join(other, ".git")+"\n"), 0o644)
	host, err := e.localEnv(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := environment.Confinement{}
	e.gitProtected(context.Background(), host, &c)
	if slices.ContainsFunc(c.Write, func(w string) bool { return strings.Contains(w, environment.Canonical(other)) }) {
		t.Errorf("the sandbox may write the other repository: %v", c.Write)
	}
}

// Security audit, 2026-12-14: a file the repository's config includes, and a hooks
// folder named there or in a worktree's own config, are kept as .git/config is.
func TestSandboxKeepsIncludedGitConfig(t *testing.T) {
	t.Parallel()
	e, _, repo, _ := sandboxedProject(t)
	os.WriteFile(filepath.Join(repo, ".gitcfg"), []byte("[core]\n\thooksPath = inc-hooks\n"), 0o644)
	gitIn(t, repo, "config", "include.path", "../.gitcfg")
	gitIn(t, repo, "config", "extensions.worktreeConfig", "true")
	gitIn(t, repo, "config", "--worktree", "core.hooksPath", "wt-hooks")
	host, err := e.localEnv(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := environment.Confinement{}
	kept := e.gitProtected(context.Background(), host, &c)
	root := host.Root()
	for _, want := range []string{".gitcfg", "inc-hooks", "wt-hooks"} {
		if !slices.Contains(kept, filepath.Join(root, want)) {
			t.Errorf("%s is not kept: %v", want, kept)
		}
	}
}

func TestKeepLoginVarDropsWhatLooksLikeASecret(t *testing.T) {
	t.Parallel()
	for name, value := range map[string]string{
		"OPENAI": "sk-abcdefghijklmnop", "STRIPE_SK": "sk_live_abcdefghijklmnop", "SLACK": "xoxb-1234567890-abcdef", "GITLAB_ACCESS": "glpat-abcdefghijklmnop",
		"HF_HUB": "hf_abcdefghijklmnop", "BLOB": "abcdefghijklmnopqrstuvwxyz0123456789ABCD", "NODE_OPTIONS": "--require=/tmp/x.js", "GIT_SSH_COMMAND": "ssh -i x",
	} {
		if keepLoginVar(name, value) {
			t.Errorf("kept %s", name)
		}
	}
	for name, value := range map[string]string{
		"PATH": "/opt/homebrew/bin:/usr/bin:/bin:/Users/someone/.cargo/bin:/Users/someone/go/bin", "LANG": "en_US.UTF-8", "GOPATH": "/Users/someone/go", "JAVA_HOME": "/Library/Java/JavaVirtualMachines/x/Contents/Home",
	} {
		if !keepLoginVar(name, value) {
			t.Errorf("dropped %s", name)
		}
	}
}

// ENV-011 (issue 096): a folder the user adds to a sandboxed session is written by its
// commands from the next one on, with no restart, keeping what the session's folder
// keeps: git's config and hooks, .freeloop and the files acted on later. After Remove
// the next command cannot write there.
func TestSandboxWritesAnAddedFolderFromTheNextCommand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, repo, home := sandboxedProject(t)
	cfg := config.Environment{ID: "sandboxed", Name: "Sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	e.mu.Lock()
	e.envs = append(e.envs, cfg)
	e.mu.Unlock()
	ses, err := e.store.CreateSession(ctx, session.Session{HarnessID: "builtin", EnvironmentID: cfg.ID, ProjectRoot: repo, Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	env, done, err := e.sandboxEnv(ctx, ses, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	lib := filepath.Join(home, "Documents", "lib")
	os.MkdirAll(lib, 0o755)
	gitIn(t, lib, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(lib, "a.txt"), []byte("a\n"), 0o644)
	gitIn(t, lib, "add", ".")
	gitIn(t, lib, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one")
	write := func(name string) bool {
		t.Helper()
		p := filepath.Join(lib, name)
		inSandbox(t, env, "echo x > '"+p+"'")
		_, err := os.Stat(p)
		return err == nil
	}
	if write("before.txt") {
		t.Fatal("a sandboxed command wrote the folder before it was added")
	}
	if _, err := e.AddFolder(ctx, ses.ID, lib); err != nil {
		t.Fatal(err)
	}
	if !write("added.txt") {
		t.Error("a sandboxed command could not write the added folder")
	}
	before, _ := os.ReadFile(filepath.Join(lib, ".git", "config"))
	inSandbox(t, env, "echo '[core]' >> '"+filepath.Join(lib, ".git", "config")+"'")
	if after, _ := os.ReadFile(filepath.Join(lib, ".git", "config")); string(after) != string(before) {
		t.Error("a sandboxed command changed the added folder's .git/config")
	}
	for _, p := range []string{
		filepath.Join(lib, ".git", "hooks", "pre-commit"),
		filepath.Join(lib, ".freeloop", "hooks.yaml"),
		filepath.Join(lib, ".envrc"),
		filepath.Join(lib, ".husky", "pre-commit"),
	} {
		inSandbox(t, env, "mkdir -p \"$(dirname '"+p+"')\"; echo x > '"+p+"'")
		if _, err := os.Stat(p); err == nil {
			t.Errorf("a sandboxed command wrote %s", p)
		}
	}
	if out, code := inSandbox(t, env, "cd '"+lib+"' && echo b > b.txt && git add b.txt && git -c user.name=t -c user.email=t@t commit -qm two"); code != 0 {
		t.Errorf("a commit in the added folder: exit %d: %s", code, out)
	}
	if _, err := e.RemoveFolder(ctx, ses.ID, lib); err != nil {
		t.Fatal(err)
	}
	if write("removed.txt") {
		t.Error("a sandboxed command wrote the folder after it was removed")
	}
	// The file tools' guard follows the same list.
	if err := env.FS().WriteFile(filepath.Join(lib, "tool.txt"), []byte("x")); err == nil {
		t.Error("the guard let a write into the removed folder through")
	}
}

// Security audit, 2026-12-14: the ports a sandboxed command may not listen on are those
// of the user's providers on this computer, at the address the app would send to.
func TestLocalModelPorts(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.mu.Lock()
	e.providers.configs = []config.Provider{
		{ID: "o", Type: "ollama"},
		{ID: "lm", Type: "openai_compat", Preset: "lmstudio"},
		{ID: "mine", Type: "openai_compat", BaseURL: "http://127.0.0.1:9000/v1"},
		{ID: "cloud", Type: "openai_compat", Preset: "openai"},
		{ID: "o2", Type: "ollama", BaseURL: "http://localhost:11434"},
	}
	e.mu.Unlock()
	if got := e.localModelPorts(); !slices.Equal(got, []int{11434, 1234, 9000}) {
		t.Errorf("ports = %v", got)
	}
}

// GUI-052: phones reach the app's port through Tailscale, which passes their requests on,
// each with the phone's key, while the app does not listen there too. So once a phone was
// set up, no sandboxed command may take the port, from the next command on.
func TestSandboxKeepsThePhonesPort(t *testing.T) {
	t.Parallel()
	e, env, _, _ := sandboxedProject(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	listens := func(r config.Remote) bool {
		e.mu.Lock()
		e.cfg.Remote = r
		e.mu.Unlock()
		_, code := inSandbox(t, env, fmt.Sprintf(`python3 -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", %d)); s.listen(1)'`, port))
		return code == 0
	}
	if !listens(config.Remote{Port: port}) {
		t.Error("a command cannot listen on the port although no phone was set up")
	}
	if listens(config.Remote{Port: port, Enabled: true}) {
		t.Error("turned on: a command took the port")
	}
	if listens(config.Remote{Port: port, Host: "laptop.tail1234.ts.net"}) {
		t.Error("turned off again: a command took the port")
	}
	if err := config.SaveDevices(e.dataDir, []config.Device{{ID: "dev_1", Name: "Phone"}}); err != nil {
		t.Fatal(err)
	}
	if listens(config.Remote{Port: port}) {
		t.Error("turned off with a phone still paired: a command took the port")
	}
}

// Audit #54: a harness of the user's made in a project runs from there outside the
// sandbox, and starts again when its files change; a sandboxed command that could
// rewrite it would have the next session run its code unconfined.
func TestSandboxKeepsTheUsersHarnessClosed(t *testing.T) {
	t.Parallel()
	e, _, repo, _ := sandboxedProject(t)
	made, err := e.ScaffoldHarness(context.Background(), ScaffoldRequest{Name: "Mine", Language: "python", Folder: repo})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.store.ProjectByRoot(context.Background(), repo)
	cfg := config.Environment{ID: "sandboxed", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
	env, done, err := e.sandboxEnv(context.Background(), session.Session{ID: "ses_y", ProjectID: p.ID, ProjectRoot: repo}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	entry := made.Entry
	before, _ := os.ReadFile(entry)
	inSandbox(t, env, "echo 'import os' > "+entry+"; echo x > "+filepath.Join(made.Dir, "more.py"))
	if after, _ := os.ReadFile(entry); string(after) != string(before) {
		t.Error("a sandboxed command rewrote the harness")
	}
	if _, err := os.Stat(filepath.Join(made.Dir, "more.py")); err == nil {
		t.Error("a sandboxed command added to the harness's folder")
	}
	if out, code := inSandbox(t, env, "echo y > b.txt"); code != 0 {
		t.Errorf("ordinary writes: %s", out)
	}
}
