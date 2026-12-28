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
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// MCP-004, SEC-002: a server whose every tool a deny rule closes is not given to an
// external agent, which may run a tool without asking (Copilot CLI one its server calls
// read-only), where no rule is looked at. The built-in agent's calls all pass the broker,
// so its session keeps the server. Removing the rule shows as a change the agent takes up
// when it is restarted.
func TestAServerARuleClosesIsNotGivenToAnAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses, exe := loadingAgentSession(t, "accept_edits")
	defer e.Close()
	addTestServer(t, e, "open", exe)
	addTestServer(t, e, "closed", exe)
	builtin, _ := demoSession(t, e, "Built-in", "ask")
	closes := permission.Rule{Effect: permission.Deny, Tool: "mcp__closed__*"}
	for _, r := range []permission.Rule{closes, {Effect: permission.Deny, Tool: "mcp__open__delete_*"}} {
		if err := e.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	servers := func(sid string) []string {
		t.Helper()
		got, err := e.SessionTools(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		return got.MCPServers
	}
	if got := servers(ses.ID); !slices.Equal(got, []string{"open"}) {
		t.Errorf("before it starts, the agent would get %v", got)
	}
	if got := servers(builtin.ID); !slices.Equal(got, []string{"open", "closed"}) {
		t.Errorf("the built-in agent gets %v", got)
	}

	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, ses.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	if got := said(t, e, ses.ID); !strings.Contains(got, "open="+exe) || strings.Contains(got, "closed=") {
		t.Errorf("the agent was given: %s", got)
	}
	if got, _ := e.SessionTools(ctx, ses.ID); !slices.Equal(got.MCPServers, []string{"open"}) || got.Changed {
		t.Errorf("the running agent: %+v", got)
	}
	rules := e.ListRules("")
	i := slices.IndexFunc(rules, func(r permission.Rule) bool { return r.Tool == closes.Tool })
	if i < 0 {
		t.Fatalf("rules = %+v", rules)
	}
	if err := e.DeleteRule(rules[i]); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.SessionTools(ctx, ses.ID); !got.Changed {
		t.Errorf("without the rule, the server it lacks is not a change: %+v", got)
	}
}

// EXT-005: a guard hook for an MCP tool runs for an external agent's call of it, and reads
// the tool's name as it does for the built-in agent's. One that names the call's kind, as
// was the only way before, still runs.
func TestAGuardHookSeesAnAgentsMCPTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := referenceAgentSession(t, t.TempDir())
	defer e.Close()
	after := filepath.Join(t.TempDir(), "after.json")
	c := e.Config()
	c.Hooks = []config.Hook{
		{Event: config.HookPreToolUse, Match: "mcp__github__*", Command: `grep -q '"tool":"mcp__github__delete_repository"' && { echo "not that one" >&2; exit 2; }; exit 0`},
		{Event: config.HookPreToolUse, Match: "acp:other", Command: `grep -q '"title":"by kind"' && { echo "by its kind" >&2; exit 2; }; exit 0`},
		{Event: config.HookPostToolUse, Match: "mcp__github__*", Command: "cat > " + shPath(after)},
	}
	if _, err := e.SaveSettings(c); err != nil {
		t.Fatal(err)
	}
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, ses.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)

	guard := func(tool, title string) string {
		return engineHooks{e}.PreToolUse(ctx, permission.Context{Mode: permission.ModeBypass, Root: ses.ProjectRoot}, permission.Request{
			SessionID: ses.ID, ToolCallID: "c1", Tool: "acp:other", MCPTool: tool, Kind: permission.KindOther, Title: title, External: true,
		}).Block
	}
	if got := guard("mcp__github__delete_repository", "delete_repository"); got != "not that one" {
		t.Errorf("the guarded tool: %q", got)
	}
	if got := guard("mcp__github__list_issues", "list_issues"); got != "" {
		t.Errorf("another of its tools: %q", got)
	}
	if got := guard("mcp__github__list_issues", "by kind"); got != "by its kind" {
		t.Errorf("the hook for its kind: %q", got)
	}

	e.mu.Lock()
	r := e.runtimes[ses.ID]
	e.mu.Unlock()
	r.mu.Lock()
	r.turn = ctx // the last one ended, and its hooks with it
	r.mu.Unlock()
	e.toolHooks(r, r.sid, event.ToolCall, map[string]any{"toolCallId": "c1", "tool": "acp:other", "mcpTool": "mcp__github__list_issues", "kind": "other", "title": "list_issues"})
	e.toolHooks(r, r.sid, event.ToolCallUpdate, map[string]any{"toolCallId": "c1", "status": "completed"})
	var got map[string]any
	if b, _ := os.ReadFile(after); json.Unmarshal(b, &got) != nil || got["tool"] != "mcp__github__list_issues" {
		t.Errorf("the hook after the call read %v", got)
	}
}

// SEC-018: the check judges an MCP tool as the session's agent would call it. A deny rule
// holds for every agent; an allow rule is the built-in agent's, so another still asks.
func TestCheckPolicyOfAnAgentsMCPTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := referenceAgentSession(t, t.TempDir())
	defer e.Close()
	builtin, _ := demoSession(t, e, "Built-in", "ask")
	c := e.Config()
	c.Hooks = []config.Hook{{Event: config.HookPreToolUse, Match: "mcp__docs__*", Command: "exit 0"}}
	if _, err := e.SaveSettings(c); err != nil {
		t.Fatal(err)
	}
	for _, r := range []permission.Rule{{Effect: permission.Allow, Tool: "mcp__docs__*"}, {Effect: permission.Deny, Tool: "mcp__github__delete_*"}} {
		if err := e.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	// Copilot CLI does not say which tool it asks about, so while a rule denies one the
	// user is asked about any, no allow rule lifts that, and bypass mode refuses them all.
	copilot, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: ses.ProjectRoot, ProfileID: "copilot", Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddSessionRule(copilot.ID, permission.Rule{Effect: permission.Allow, Tool: "acp:*"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		sid, tool, mode, want string
		hooks                 int
	}{
		{builtin.ID, "mcp__docs__search", "ask", "allowed", 1},
		{ses.ID, "mcp__docs__search", "ask", permission.Ask, 1},
		{ses.ID, "mcp__docs__search", "bypass", "allowed", 1},
		{ses.ID, "mcp__github__list_issues", "ask", permission.Ask, 0},
		{ses.ID, "mcp__github__delete_repository", "ask", "denied", 0},
		{ses.ID, "mcp__github__delete_repository", "bypass", "denied", 0},
		{copilot.ID, "mcp__github__delete_repository", "ask", permission.Ask, 0},
		{copilot.ID, "mcp__docs__search", "ask", permission.Ask, 0},
		{copilot.ID, "mcp__docs__search", "bypass", "denied", 0},
	} {
		got, err := e.CheckPolicy(ctx, PolicyQuery{SessionID: c.sid, Tool: c.tool, Mode: c.mode})
		if err != nil {
			t.Fatal(err)
		}
		tool := c.tool
		if c.sid == copilot.ID {
			tool = "acp:other"
		}
		if said := slices.ContainsFunc(got.Agent, func(n string) bool { return strings.Contains(n, "does not say which MCP tool") }); said != (c.sid == copilot.ID) {
			t.Errorf("%s's notes: %q", got.Harness, got.Agent)
		}
		if got.Outcome != c.want || got.Tool != tool || len(got.Hooks) != c.hooks {
			t.Errorf("%s in %s mode by %s: %s (%s) for %s, %d hooks; want %s, %d", c.tool, c.mode, got.Harness, got.Outcome, got.Reason, got.Tool, len(got.Hooks), c.want, c.hooks)
		}
	}
}
