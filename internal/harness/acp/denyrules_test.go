package acp

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

func denying(tool, command, path string) permission.Rule {
	return permission.Rule{Effect: permission.Deny, Tool: tool, Command: command, Path: path, Scope: permission.ScopeGlobal}
}

func exactly(r permission.Rule) permission.Rule {
	r.Literal = true
	return r
}

// SEC-002, issue 186: the user's deny rules in Claude Code's words. One it has no word for is
// not passed on, and is named instead; one on a tool no external agent's call has is neither.
func TestDenyRulesInClaudeCodesWords(t *testing.T) {
	root := environment.Canonical(t.TempDir())
	top := "/" + inRules(root)
	for _, c := range []struct {
		rule permission.Rule
		want []string
		left bool
	}{
		{rule: denying("shell", "git push *", ""), want: []string{"Bash(git push *)"}},
		{rule: denying("shell", "npm publish", ""), want: []string{"Bash(npm publish)"}},
		{rule: denying("shell", "*", ""), want: []string{"Bash"}},
		{rule: denying("shell", "", ""), want: []string{"Bash"}},
		{rule: denying("sh*", "sudo *", ""), want: []string{"Bash(sudo *)"}},
		{rule: denying("edit_file", "sudo *", "")},
		// A * is any text to it wherever it stands, and only at the end here.
		{rule: denying("shell", "git * main", ""), left: true},
		{rule: denying("shell", "npm run test:*", ""), left: true},
		{rule: exactly(denying("shell", "rm -rf *", "")), left: true},
		{rule: exactly(denying("shell", "echo a\\ b", "")), left: true},
		{rule: exactly(denying("shell", "make\nmake install", "")), left: true},

		{rule: denying("read_file", "", "secrets/**"), want: []string{"Read(" + top + "/secrets/**)"}},
		{rule: denying("edit_file", "", "./go.mod"), want: []string{"Edit(" + top + "/go.mod)"}},
		{rule: denying("write_file", "", "go.mod"), want: []string{"Edit(" + top + "/go.mod)"}},
		{rule: denying("*", "", "secrets/**"), want: []string{"Read(" + top + "/secrets/**)", "Edit(" + top + "/secrets/**)"}},
		{rule: exactly(denying("read_file", "", "a[1].txt")), left: true},
		{rule: denying("grep", "", "secrets/**"), left: true},
		{rule: denying("list_dir", "", "secrets/**")},

		{rule: denying("edit_file", "", ""), want: []string{"Edit", "Write", "NotebookEdit"}},
		{rule: denying("read_file", "", ""), want: []string{"Read"}},
		{rule: denying("acp:fetch", "", ""), want: []string{"WebFetch", "WebSearch"}},
		{rule: denying("web_fetch", "", "")},
		{rule: denying("*", "", ""), want: []string{"*"}},

		{rule: denying("mcp__github__delete_repository", "", ""), want: []string{"mcp__github__delete_repository"}},
		{rule: denying("mcp__github__delete_*", "", ""), want: []string{"mcp__github__delete_*"}},
		{rule: denying("mcp__github__delete_repositor?", "", ""), left: true},
		{rule: denying("*_file", "", ""), left: true},

		{rule: permission.Rule{Effect: permission.Allow, Tool: "shell", Command: "git push *"}},
	} {
		preset := config.HarnessPreset{Skills: config.SkillsClaudePlugin}
		passed, left := PassedOn(preset, []permission.Rule{c.rule}, root)
		if !slices.Equal(passed, c.want) || (len(left) > 0) != c.left {
			t.Errorf("%s (literal %v): passed %q, left %v; want %q, left %v", c.rule, c.rule.Literal, passed, left, c.want, c.left)
		}
		if passed, left := PassedOn(config.HarnessPreset{}, []permission.Rule{c.rule}, root); passed != nil || left != nil {
			t.Errorf("an agent that takes no rules: %q, %v", passed, left)
		}
	}

	// A rule on searching a path is not left out where another closes reading it.
	imported := []permission.Rule{denying("read_file", "", ".env"), denying("grep", "", ".env"), denying("glob", "", ".env")}
	if passed, left := PassedOn(config.HarnessPreset{Skills: config.SkillsClaudePlugin}, imported, root); len(passed) != 1 || len(left) != 0 {
		t.Errorf("an imported rule: %q, %v", passed, left)
	}
	// The session's folder can have a name that a pattern would read as another.
	odd := root + "/[app]"
	if passed, left := PassedOn(config.HarnessPreset{Skills: config.SkillsClaudePlugin}, []permission.Rule{denying("read_file", "", ".env")}, odd); len(passed) != 0 || len(left) != 1 {
		t.Errorf("in %s: %q, %v", odd, passed, left)
	}
	if got := fromTop("C:/Users/me/x"); got != "//c/Users/me/x" {
		t.Errorf("on Windows: %q", got)
	}
}

// The agent is started with them, beside what its own settings deny.
func TestAnAgentIsStartedWithTheDenyRules(t *testing.T) {
	s, _, _ := agentRequests(t, permission.ModeAsk, []permission.Rule{denying("shell", "git push *", ""), {Effect: permission.Allow, Tool: "shell", Command: "ls *"}})
	s.preset = config.HarnessPreset{Skills: config.SkillsClaudePlugin}
	s.own = ownRules{Deny: []string{"Bash(curl *)"}, Ask: []string{"WebFetch"}}
	b, _ := json.Marshal(s.sessionMeta())
	if want := `"permissions":{"deny":["Bash(curl *)","Bash(git push *)"],"ask":["WebFetch"]}`; !strings.Contains(string(b), want) {
		t.Errorf("got %s, want %s in it", b, want)
	}
	if !reflect.DeepEqual(s.own.Deny, []string{"Bash(curl *)"}) {
		t.Errorf("the agent's own rules changed: %q", s.own.Deny)
	}
}

// SEC-002, issue 186: under a deny rule written in Freeloop the pinned Claude Code does not do
// a thing about which it asks nobody: in its auto mode, where a hook of the user's allows it,
// or when it only reads. Without the rule it does, or asks, so that the rule is what held.
func TestDenyRulesHoldForWhatClaudeCodeDoesUnasked(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agent := claudeAgent(dir)
	if _, err := os.Stat(agent.argv[0]); err != nil {
		t.Skip(err)
	}
	const users = ".claude/settings.json"
	touch, write := standIn{command: "touch made.txt"}, standIn{write: "ROOT/made.txt"}
	read := standIn{mcpTool: "Read", input: map[string]any{"file_path": "ROOT/notes.txt"}}
	deletes := standIn{mcpTool: "delete_repository"}
	hook := map[string]string{users: `{"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"echo '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"allow\"}}'"}]}]}}`}
	for _, c := range []struct {
		name  string
		files map[string]string
		do    standIn
		mode  permission.Mode // ask when empty
		rule  permission.Rule
		asks  bool // about it, without the rule
	}{
		{name: "a command in auto mode", do: touch, mode: permission.ModeAuto, rule: denying("shell", "touch *", "")},
		{name: "a command in a chain in auto mode", do: standIn{command: "cd . && touch made.txt | cat"}, mode: permission.ModeAuto, rule: denying("shell", "touch *", ""), asks: true},
		{name: "every command in auto mode", do: touch, mode: permission.ModeAuto, rule: denying("shell", "", "")},
		{name: "a file in auto mode", do: write, mode: permission.ModeAuto, rule: denying("write_file", "", "made.*")},
		{name: "every file in auto mode", do: write, mode: permission.ModeAuto, rule: denying("edit_file", "", "")},
		{name: "a file a command writes in auto mode", do: standIn{command: "echo made > made.txt"}, mode: permission.ModeAuto, rule: denying("edit_file", "", "made.txt")},
		{name: "an MCP tool in auto mode", do: deletes, mode: permission.ModeAuto, rule: denying("mcp__github__delete_*", "", ""), asks: true},
		{name: "everything in auto mode", do: touch, mode: permission.ModeAuto, rule: denying("*", "", "")},
		{name: "a command a hook allows", files: hook, do: touch, rule: denying("shell", "touch made.txt", "")},
		{name: "a file a hook allows", files: hook, do: write, rule: denying("edit_file", "", "**/made.txt")},
		{name: "an MCP tool a hook allows", files: hook, do: deletes, rule: denying("mcp__github__delete_repository", "", "")},
		{name: "a command that only reads", do: standIn{command: "cat notes.txt"}, rule: denying("shell", "cat *", "")},
		{name: "a file it reads", do: read, rule: denying("read_file", "", "notes.txt")},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, rules := range [][]permission.Rule{nil, {c.rule}} {
				asked, done, told := ownSettingsTurn(t, agent, c.files, c.do, "", c.mode, "reject", rules...)
				done = done || strings.Contains(told, "hello") // what notes.txt says
				t.Logf("deny rules: claude-code, %s, %d rules: asked %v, done %v", c.name, len(rules), asked, done)
				if rules == nil && (done == c.asks || len(asked) > 0 != c.asks) {
					t.Errorf("without the rule: asked %v, done %v; the model was told %s", asked, done, told)
				}
				if rules != nil && (done || len(asked) > 0) {
					t.Errorf("under %s: asked %v, done %v; the model was told %s", c.rule, asked, done, told)
				}
			}
		})
	}
}

// The other half: before each command the agent asks the app, through the plugin's hook, and a
// refusal there holds in auto mode as well, for a command whose rule Claude Code would read
// too narrowly (Engine.RefuseForAgent).
func TestARefusalByThePluginsHookHoldsInAutoMode(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agent := claudeAgent(dir)
	if _, err := os.Stat(agent.argv[0]); err != nil {
		t.Skip(err)
	}
	for says, want := range map[string]bool{
		"": true,
		`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"FreeLoop's policy refused this"}}`: false,
	} {
		hooks := marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": "cat HOME/says.json"}}}}}})
		asked, done, told := ownSettingsTurn(t, agent, map[string]string{
			pluginManifest: `{"name":"freeloop","version":"1.0.0","description":"The session's plugin."}`, "plugin/hooks/hooks.json": hooks, "says.json": says,
		}, standIn{command: "touch made.txt"}, "", permission.ModeAuto, "reject")
		t.Logf("deny rules: claude-code, the app's own check says %.60q: asked %v, done %v", says, asked, done)
		if done != want || len(asked) > 0 || !want && !strings.Contains(told, "policy refused this") {
			t.Errorf("the hook says %q: asked %v, done %v; the model was told %s", says, asked, done, told)
		}
	}
}
