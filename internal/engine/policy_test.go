package engine

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// SEC-018: the check says what the broker would do, in a project or a session,
// with the rule, the scope and what else holds.
func TestCheckPolicy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: scripted.New("p")}
	e.mu.Unlock()
	globalAllow := permission.Rule{Effect: permission.Allow, Tool: "shell"}
	if err := e.AddRule(globalAllow); err != nil {
		t.Fatal(err)
	}
	if err := e.AddRule(permission.Rule{Effect: permission.Deny, Tool: "shell", Command: "git push *"}); err != nil {
		t.Fatal(err)
	}
	root := gitRepo(t)
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	write(".freeloop/rules.yaml", "rules:\n  - effect: deny\n    tool: shell\n    command: make deploy\n")
	write(".freeloop/hooks.yaml", "version: 1\nhooks:\n  - event: pre_tool_use\n    match: shell\n    command: exit 0\n")

	check := func(q PolicyQuery) PolicyCheck {
		t.Helper()
		if q.SessionID == "" && q.ProjectRoot == "" {
			q.ProjectRoot = root
		}
		c, err := e.CheckPolicy(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return c
	}
	for _, c := range []struct {
		name  string
		q     PolicyQuery
		want  string
		actor permission.Actor
	}{
		{"a global deny", PolicyQuery{Tool: "shell", Command: "git push origin main"}, "denied", permission.ActorRule},
		{"a global deny in bypass", PolicyQuery{Tool: "shell", Command: "git push origin main", Mode: "bypass"}, "denied", permission.ActorRule},
		{"a global allow", PolicyQuery{Tool: "shell", Command: "make deploy"}, "allowed", permission.ActorRule},
		{"a read", PolicyQuery{Tool: "read", Path: "main.go"}, "allowed", permission.ActorPolicy},
		{"a secret", PolicyQuery{Tool: "read", Path: ".env"}, permission.Ask, ""},
		{"an ssh key", PolicyQuery{Tool: "read", Path: "~/.ssh/id_ed25519", Mode: "bypass"}, "denied", permission.ActorProtectedPath},
		{"a git hook in accept edits", PolicyQuery{Tool: "edit", Path: ".git/hooks/pre-commit", Mode: "accept_edits"}, "denied", permission.ActorProtectedPath},
		{"an envrc in accept edits", PolicyQuery{Tool: "edit", Path: ".envrc", Mode: "accept_edits"}, permission.Ask, ""},
		{"an edit in plan", PolicyQuery{Tool: "edit", Path: "main.go", Mode: "plan"}, "denied", permission.ActorMode},
	} {
		got := check(c.q)
		if got.Outcome != c.want || got.Actor != c.actor {
			t.Errorf("%s: %s by %s (%s), want %s by %s", c.name, got.Outcome, got.Actor, got.Reason, c.want, c.actor)
		}
	}
	got := check(PolicyQuery{Tool: "shell", Command: "git push origin main"})
	if got.Rule == nil || got.Rule.Scope != permission.ScopeGlobal || len(got.Overruled) != 1 || got.Overruled[0].Command != "" {
		t.Errorf("the deny's verdict = %+v", got)
	}
	// Untrusted, the project's rules and hooks do not apply.
	if got := check(PolicyQuery{Tool: "shell", Command: "make deploy"}); len(got.Hooks) != 0 {
		t.Errorf("an untrusted project's hook would run: %+v", got.Hooks)
	}

	// Trusted, the project's deny beats the global allow, and its hook would run.
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	got = check(PolicyQuery{Tool: "shell", Command: "make deploy"})
	if got.Outcome != "denied" || got.Rule == nil || got.Rule.Scope != permission.ScopeProject || !slices.ContainsFunc(got.Overruled, func(r permission.Rule) bool { return r.Scope == permission.ScopeGlobal && r.Effect == permission.Allow }) {
		t.Errorf("the project's deny = %+v", got)
	}
	if got := check(PolicyQuery{Tool: "shell", Command: "make test"}); len(got.Hooks) != 1 || got.Outcome != "allowed" {
		t.Errorf("the project's hook = %+v", got)
	}
	// From a subfolder, as `freeloop check` run there: the project is judged.
	os.MkdirAll(filepath.Join(root, "src", "deep"), 0o755)
	if got := check(PolicyQuery{ProjectRoot: filepath.Join(root, "src", "deep"), Tool: "shell", Command: "make deploy"}); got.Outcome != "denied" || got.Root != environment.Canonical(root) {
		t.Errorf("from a subfolder: %s in %s", got.Outcome, got.Root)
	}

	// In a session, its own rules count, and its mode is the default.
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "p", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	read := PolicyQuery{SessionID: ses.ID, Tool: "read", Path: ".env"}
	if got := check(read); got.Outcome != permission.Ask || got.Mode != "ask" || got.Root != ses.ProjectRoot {
		t.Errorf("before the session's rule: %+v", got)
	}
	if err := e.AddSessionRule(ses.ID, permission.Rule{Effect: permission.Allow, Tool: "read_file", Path: ".env"}); err != nil {
		t.Fatal(err)
	}
	if got := check(read); got.Outcome != "allowed" || got.Rule == nil || got.Rule.Scope != permission.ScopeSession {
		t.Errorf("after the session's rule: %+v", got)
	}

	// An external agent: what it decides itself is said, in the mode it applies to.
	cc := PolicyQuery{ProfileID: config.ClaudeCodePresetID, Tool: "shell", Command: "git status"}
	asks := check(cc)
	cc.Mode = "auto"
	auto := check(cc)
	says := func(notes []string, part string) bool {
		return slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, part) })
	}
	if asks.Harness != config.ClaudeCodePresetID || says(asks.Agent, "auto mode") || !says(auto.Agent, "auto mode") || !says(asks.Agent, "own settings allow") || !says(auto.Agent, "own settings allow") {
		t.Errorf("Claude Code's notes: ask %q, auto %q", asks.Agent, auto.Agent)
	}

	for _, q := range []PolicyQuery{{Tool: "shell"}, {Tool: "edit"}, {Command: "ls"}, {Tool: "shell", Command: "ls", Mode: "loose"}} {
		q.ProjectRoot = root
		if _, err := e.CheckPolicy(ctx, q); err == nil {
			t.Errorf("%+v was checked", q)
		}
	}
}

func TestPolicyOverview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if err := e.AddRule(permission.Rule{Effect: permission.Deny, Tool: "shell", Command: "git push *"}); err != nil {
		t.Fatal(err)
	}
	root := gitRepo(t)
	o, err := e.PolicyOverview(ctx, PolicyQuery{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if o.Trusted || o.Mode != "ask" || o.Harness != "builtin" || len(o.Scopes) != 4 || len(o.Scopes[0].Rules) != 1 {
		t.Errorf("overview = %+v", o)
	}
	if !slices.Contains(o.ActedOnLater, ".envrc") || !slices.Contains(o.NeverWritten, ".git") || !slices.ContainsFunc(o.Protected, func(p string) bool { return strings.HasSuffix(p, ".ssh") }) {
		t.Errorf("protected paths = %v, %v, %v", o.Protected, o.NeverWritten, o.ActedOnLater)
	}
}

// `freeloop check` and the broker answer the same for a protected file spelled through
// macOS's data volume: reproduced on 2026-11-11, where the plain path was denied and the
// other only asked, and in bypass mode was not asked at all (SEC-005).
func TestCheckPolicyHoldsThroughTheDataVolume(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS != "darwin" {
		t.Skip("the data volume is macOS's")
	}
	e := openTest(t, t.TempDir())
	defer e.Close()
	key := filepath.Join(e.home, ".ssh", "id_ed25519")
	for _, mode := range []string{"", "bypass", "accept_edits"} {
		for _, path := range []string{key, "/System/Volumes/Data" + key} {
			got, err := e.CheckPolicy(context.Background(), PolicyQuery{ProjectRoot: gitRepo(t), Tool: "read", Path: path, Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != "denied" || got.Actor != permission.ActorProtectedPath {
				t.Errorf("%s in mode %q: %s by %s (%s)", path, mode, got.Outcome, got.Actor, got.Reason)
			}
		}
	}
}

// ENV-012: where the system has no sandbox (Windows, OQ-044) a sandboxed environment's session
// is held by a container. That holds a command to the project and not to reading, so in plan
// mode it is not said to be held.
func TestCheckPolicyWithoutAConfiner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if e.confiner != nil {
		t.Fatal("the test engine has a sandbox")
	}
	root := gitRepo(t)
	for mode, contained := range map[string]bool{"plan": false, "ask": true} {
		got, err := e.CheckPolicy(ctx, PolicyQuery{ProjectRoot: root, EnvironmentID: SandboxedEnvironmentID, Tool: "shell", Command: "make thing", Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		if held := got.Actor == permission.ActorSandbox && got.Outcome == "allowed"; held != contained {
			t.Errorf("in %s mode: %s by %s (%s)", mode, got.Outcome, got.Actor, got.Reason)
		}
	}
	o, err := e.PolicyOverview(ctx, PolicyQuery{ProjectRoot: root, EnvironmentID: SandboxedEnvironmentID})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Sandboxed {
		t.Error("the overview does not say the session is sandboxed")
	}
}
