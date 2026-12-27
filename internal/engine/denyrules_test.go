package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// SEC-002, issue 186: an external agent's hook asks about each command before the agent runs
// it, asked about or not. The rules read it as they do any other command, one added a moment
// ago counts, and a refusal is in the session under the agent's call.
func TestRefuseForAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	sid := scriptedSession(t, e, t.TempDir())
	refused := func(command string) string {
		t.Helper()
		why, err := e.RefuseForAgent(ctx, sid, "toolu_1", command)
		if err != nil {
			t.Fatal(err)
		}
		return why
	}
	if why := refused("rm -fr build"); why != "" {
		t.Errorf("without a rule: %q", why)
	}
	for _, r := range []permission.Rule{
		{Effect: permission.Deny, Tool: "shell", Command: "rm -rf *"},
		{Effect: permission.Deny, Tool: "shell", Command: "git push --force *"},
		{Effect: permission.Allow, Tool: "shell", Command: "ls *"},
	} {
		if err := e.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	// What Claude Code's own reading of the same rules lets through.
	for _, command := range []string{"rm -fr build", "cd x && rm -r -f build", "sh -c 'rm -rf build'", "git push origin main --force", "git push -f origin"} {
		if why := refused(command); !strings.Contains(why, "deny shell(") {
			t.Errorf("%s: %q", command, why)
		}
	}
	// Not one that hides what it runs, which asks where the agent asks: auto mode would stop
	// at every loop with a variable.
	for _, command := range []string{"ls -la", "rm build/x", "git push origin main", `for f in a b; do $run "$f"; done`} {
		if why := refused(command); why != "" {
			t.Errorf("%s: %q", command, why)
		}
	}
	evs, _ := e.Events(ctx, sid, 0, 0)
	var decided []permission.Decision
	for _, ev := range evs {
		var d permission.Decision
		if ev.Type == event.PermissionDecided && json.Unmarshal(ev.Data, &d) == nil {
			decided = append(decided, d)
		}
	}
	if len(decided) != 5 || decided[0].Outcome != permission.Denied || decided[0].Actor != permission.ActorRule || decided[0].ToolCallID != "toolu_1" || decided[0].Rule == nil || decided[0].Rule.Command != "rm -rf *" {
		t.Errorf("recorded: %+v", decided)
	}
	if _, err := e.RefuseForAgent(ctx, "ses_none", "toolu_1", "rm -rf x"); err == nil {
		t.Error("a session that is not there was judged")
	}
}

// SES-026, issue 186: a deny rule reaches a running agent that takes them when it starts
// again, so the session says that something changed since it started, for a rule taken away
// too, and offers the restart.
func TestADenyRuleChangesWhatAnAgentStartedWith(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	for id, skills := range map[string]string{"takes": "skills: " + config.SkillsClaudePlugin + "\n", "other": ""} {
		os.WriteFile(filepath.Join(dir, config.PresetsDir, id+".yaml"), []byte("name: "+id+"\ncommand: "+exe+"\n"+skills+"env:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.LoadVar+": \"1\"\n"), 0o600)
	}
	e := openTest(t, dir)
	defer e.Close()
	approvePending(t, e)
	ch, cancel := e.Subscribe()
	defer cancel()
	rule := permission.Rule{Effect: permission.Deny, Tool: "edit_file", Path: "go.mod", Scope: permission.ScopeGlobal}
	for id, takes := range map[string]bool{"takes": true, "other": false} {
		ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: id})
		if err != nil {
			t.Fatal(err)
		}
		changed := func(when string, want bool) {
			t.Helper()
			if tools, err := e.SessionTools(ctx, ses.ID); err != nil || !tools.Started || tools.Changed != want {
				t.Errorf("%s, %s: %+v, %v; want changed %v", id, when, tools, err, want)
			}
		}
		start := func() {
			t.Helper()
			if _, err := e.Prompt(ctx, ses.ID, "managed settings"); err != nil {
				t.Fatal(err)
			}
			waitIdle(t, e, ch, ses.ID)
		}
		start()
		changed("as it started", false)
		if err := e.AddRule(rule); err != nil {
			t.Fatal(err)
		}
		changed("with a rule added", takes)
		if err := e.RestartAgent(ctx, ses.ID); err != nil {
			t.Fatal(err)
		}
		start()
		changed("started again", false)
		if got := said(t, e, ses.ID); strings.Contains(got, "/go.mod)") != takes {
			t.Errorf("%s was told %s", id, got)
		}
		if err := e.DeleteRule(rule); err != nil {
			t.Fatal(err)
		}
		changed("with the rule taken away", takes)
	}
}

// SEC-018, issue 186: the policy page names the deny rules the agent has no word for. One for
// commands is not among them where Freeloop looks at each command itself.
func TestPolicyNamesTheRulesAnAgentHasNoWordFor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.hookProgram = "/app/freeloop"
	root := gitRepo(t)
	for _, r := range []permission.Rule{
		{Effect: permission.Deny, Tool: "shell", Command: "git push *"},
		{Effect: permission.Deny, Tool: "shell", Command: "git * main"},
		{Effect: permission.Deny, Tool: "mcp__github__delete_repositor?"},
	} {
		if err := e.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	named := func(profile string) string {
		t.Helper()
		o, err := e.PolicyOverview(ctx, PolicyQuery{ProjectRoot: root, ProfileID: profile})
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(o.Agent, func(n string) bool { return strings.Contains(n, "no way to be told") })
		if i < 0 {
			return ""
		}
		return o.Agent[i]
	}
	if got := named(config.ClaudeCodePresetID); !strings.Contains(got, "shell(git * main)") || !strings.Contains(got, "delete_repositor?") || strings.Contains(got, "git push") {
		t.Errorf("in a project that is not trusted: %q", got)
	}
	if got := named("codex"); got != "" {
		t.Errorf("Codex, which takes none: %q", got)
	}
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	if got := named(config.ClaudeCodePresetID); strings.Contains(got, "git * main") || !strings.Contains(got, "delete_repositor?") {
		t.Errorf("in a trusted project: %q", got)
	}
}
