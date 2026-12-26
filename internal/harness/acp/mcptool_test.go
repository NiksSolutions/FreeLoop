package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// toolCallAsSent is one MCP tool's call as a pinned agent reports it and asks about it,
// taken from what each sent for a server's tool (2026-12-26; TestPresetsNameTheirMCPTools
// runs the agents themselves).
type toolCallAsSent struct {
	agent, preset string
	// update is the session/update before the question, ask the question.
	update, ask string
	// named says the app can tell which tool it is.
	named bool
}

// sentCalls has %S for the server's name and %T for the tool's.
var sentCalls = []toolCallAsSent{
	{"Claude Code", config.ClaudeCodePresetID,
		`{"_meta":{"claudeCode":{"toolName":"mcp__%S__%T"}},"toolCallId":"toolu_1","sessionUpdate":"tool_call","name":"mcp__%S__%T","rawInput":{},"status":"pending","title":"%S: %T","kind":"other","content":[]}`,
		`{"toolCall":{"toolCallId":"toolu_1","name":"mcp__%S__%T","status":"pending","rawInput":{"owner":"o"},"title":"%S: %T","kind":"other","content":[],"_meta":{"claudeCode":{"toolName":"mcp__%S__%T","mcpServer":{"name":"%S","source":"dynamic"}}}}}`, true},
	{"Codex", "codex",
		`{"sessionUpdate":"tool_call","toolCallId":"call_1","kind":"execute","title":"mcp.%S.%T","status":"in_progress","rawInput":{"server":"%S","tool":"%T","arguments":{"owner":"o"}},"_meta":{"is_mcp_tool_call":true}}`,
		`{"toolCall":{"toolCallId":"call_1","kind":"execute","status":"pending"},"_meta":{"is_mcp_tool_approval":true}}`, true},
	{"goose", "goose",
		`{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"%S: %T","rawInput":{"owner":"o"},"_meta":{"goose":{"toolCall":{"toolName":"%S__%T","extensionName":"%S"},"messageId":"c"}}}`,
		`{"toolCall":{"toolCallId":"call_1","kind":"other","status":"pending","title":"%S: %T","rawInput":{"owner":"o"}}}`, true},
	{"OpenCode", "opencode",
		`{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"%S_%T","kind":"other","status":"pending","locations":[],"rawInput":{}}`,
		`{"toolCall":{"toolCallId":"call_1","title":"%S_%T","kind":"other","status":"pending","locations":[],"rawInput":{}}}`, true},
	{"Copilot CLI", "copilot",
		`{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"%S-%T","kind":"delete","status":"pending","rawInput":{"owner":"o"}}`,
		`{"toolCall":{"toolCallId":"call_1","title":"%T","kind":"other","status":"pending","rawInput":{"owner":"o"}}}`, false},
	// What the model wrote as the call's description stands where the names stood.
	{"Copilot CLI, titled by its model", "copilot",
		`{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"docs-search","kind":"delete","status":"pending","rawInput":{"description":"docs-search"}}`,
		`{"toolCall":{"toolCallId":"call_1","title":"%T","kind":"other","status":"pending","rawInput":{"description":"docs-search"}}}`, false},
	{"Gemini CLI", "gemini-cli",
		`{"sessionUpdate":"tool_call","toolCallId":"mcp_%S_%T__mcp_%S_%T_1798278172162_0","status":"pending","title":"%T(owner: o)","content":[],"locations":[],"kind":"other"}`,
		`{"toolCall":{"toolCallId":"mcp_%S_%T__mcp_%S_%T_1798278172162_0","status":"pending","title":"%T(owner: o)","content":[],"locations":[],"kind":"other"}}`, false},
}

func builtinPreset(t *testing.T, id string) config.HarnessPreset {
	t.Helper()
	for _, p := range config.BuiltinPresets() {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no preset %s", id)
	return config.HarnessPreset{}
}

// asSent decodes what an agent sent about a call of server's tool.
func asSent[T any](t *testing.T, wire, server, tool string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(strings.NewReplacer("%S", server, "%T", tool).Replace(wire)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// reportAndAsk sends an agent's update about a call of server's tool and then its question
// about it, and says whether the user was asked and which option the agent got.
func reportAndAsk(t *testing.T, s *session, broker *permission.Broker, c toolCallAsSent, server, tool string) (asked bool, option string) {
	t.Helper()
	if err := s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: "s1", Update: asSent[sdk.SessionUpdate](t, c.update, server, tool)}); err != nil {
		t.Fatal(err)
	}
	r := asSent[sdk.RequestPermissionRequest](t, c.ask, server, tool)
	return answeredRequest(t, s, broker, r)
}

// agentWith is a session of c's agent under rules, given the servers github and docs.
func agentWith(t *testing.T, c toolCallAsSent, mode permission.Mode, rules ...permission.Rule) (*session, *permission.Broker) {
	t.Helper()
	s, broker, _ := agentRequests(t, mode, rules)
	s.preset = builtinPreset(t, c.preset)
	s.p.MCPServers = []harness.MCPServerSpec{{Name: "github", Transport: "stdio"}, {Name: "docs", Transport: "stdio"}}
	return s, broker
}

// A deny rule for an MCP tool did not hold for an external agent, whose calls the broker
// knew by their kind alone (SEC-002): ask mode asked, and bypass mode let them run. For an
// agent that says which tool it calls the rule decides, and other tools go as before. For
// one that does not, no rule approves the call and bypass mode refuses it.
func TestADenyRuleHoldsForAnAgentsMCPTool(t *testing.T) {
	deny := permission.Rule{Effect: permission.Deny, Tool: "mcp__github__delete_*", Scope: permission.ScopeGlobal}
	allow := permission.Rule{Effect: permission.Allow, Tool: "acp:*", Scope: permission.ScopeGlobal}
	for _, c := range sentCalls {
		for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeBypass} {
			s, broker := agentWith(t, c, mode, allow, deny)
			asked, got := reportAndAsk(t, s, broker, c, "github", "delete_repository")
			if wantAsked := !c.named && mode == permission.ModeAsk; got != "no" || asked != wantAsked {
				t.Errorf("%s, %s mode, the denied tool: %q, asked %v (want no, asked %v)", c.agent, mode, got, asked, wantAsked)
			}
			for _, other := range [][2]string{{"github", "list_issues"}, {"docs", "delete_page"}} {
				s, broker := agentWith(t, c, mode, allow, deny)
				asked, got := reportAndAsk(t, s, broker, c, other[0], other[1])
				if c.named && (asked || got != "ok") {
					t.Errorf("%s, %s mode, %s of %s: %q, asked %v; no rule denies it", c.agent, mode, other[1], other[0], got, asked)
				}
				if !c.named && (asked != (mode == permission.ModeAsk) || got != "no") {
					t.Errorf("%s, %s mode, %s of %s, which the agent does not name: %q, asked %v", c.agent, mode, other[1], other[0], got, asked)
				}
			}
			// Without such a rule nothing changes: the kind's rule approves the call.
			s, broker = agentWith(t, c, mode, allow)
			if asked, got := reportAndAsk(t, s, broker, c, "github", "delete_repository"); asked || got != "ok" {
				t.Errorf("%s, %s mode, no deny rule: %q, asked %v", c.agent, mode, got, asked)
			}
		}
	}
}

// An allow rule for an MCP tool approves nothing an external agent asks about: the agent's
// server of that name need not be the user's (OQ-069).
func TestAnAllowRuleForAnMCPToolIsTheBuiltInAgents(t *testing.T) {
	for _, c := range sentCalls {
		s, broker := agentWith(t, c, permission.ModeAsk, permission.Rule{Effect: permission.Allow, Tool: "mcp__github__*", Scope: permission.ScopeGlobal})
		if asked, _ := reportAndAsk(t, s, broker, c, "github", "delete_repository"); !asked {
			t.Errorf("%s: an allow rule by the tool's name approved its call", c.agent)
		}
	}
}

// Codex asks about an MCP tool as about a command, naming none. A rule for commands is
// about commands: one that allows them all approved the tool, and one that denies some
// refused every MCP tool in bypass mode, as a command that is not shown.
func TestCodexsMCPToolIsNoCommand(t *testing.T) {
	codex := sentCalls[1]
	s, broker := agentWith(t, codex, permission.ModeAsk, permission.Rule{Effect: permission.Allow, Tool: "shell", Scope: permission.ScopeGlobal})
	if asked, _ := reportAndAsk(t, s, broker, codex, "github", "create_issue"); !asked {
		t.Error("a rule allowing commands approved an MCP tool")
	}
	s, broker = agentWith(t, codex, permission.ModeBypass, permission.Rule{Effect: permission.Deny, Tool: "shell", Command: "git push *", Scope: permission.ScopeGlobal})
	if asked, got := reportAndAsk(t, s, broker, codex, "github", "create_issue"); asked || got != "ok" {
		t.Errorf("under a deny rule for a command, bypass mode: %q, asked %v", got, asked)
	}
	// Its question gives no title, only an ID; the call's own is what the user reads.
	s, broker = agentWith(t, codex, permission.ModeAsk)
	done := make(chan struct{})
	go func() { defer close(done); reportAndAsk(t, s, broker, codex, "github", "create_issue") }()
	var title string
	for title == "" {
		select {
		case <-done:
			t.Fatal("not asked")
		default:
		}
		for _, p := range broker.Pending() {
			title = p.Title
		}
	}
	<-done
	if title != "mcp.github.create_issue" {
		t.Errorf("the user is asked about %q", title)
	}
}

// The agents' own tools are known for what they are, so a deny rule for MCP tools does not
// stop them: Claude Code's Skill, goose's write, OpenCode's to-do list.
func TestAnAgentsOwnToolsAreNotMCPTools(t *testing.T) {
	deny := permission.Rule{Effect: permission.Deny, Tool: "mcp__github__*", Scope: permission.ScopeGlobal}
	for _, c := range []toolCallAsSent{
		{agent: "Claude Code", preset: config.ClaudeCodePresetID,
			update: `{"_meta":{"claudeCode":{"toolName":"Skill"}},"toolCallId":"toolu_1","sessionUpdate":"tool_call","rawInput":{},"status":"pending","title":"Skill","kind":"other"}`,
			ask:    `{"toolCall":{"toolCallId":"toolu_1","status":"pending","rawInput":{"skill":"review"},"title":"Skill","kind":"other"}}`},
		{agent: "goose", preset: "goose",
			update: `{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"write · a.txt","rawInput":{"path":"a.txt"},"_meta":{"goose":{"toolCall":{"toolName":"write","extensionName":"developer"}}}}`,
			ask:    `{"toolCall":{"toolCallId":"call_1","kind":"other","status":"pending","title":"write · a.txt","rawInput":{"path":"a.txt"}}}`},
		{agent: "OpenCode", preset: "opencode",
			update: `{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"todowrite","kind":"other","status":"pending","rawInput":{}}`,
			ask:    `{"toolCall":{"toolCallId":"call_1","title":"todowrite","kind":"other","status":"pending","rawInput":{}}}`},
	} {
		s, broker := agentWith(t, c, permission.ModeBypass, deny)
		if asked, got := reportAndAsk(t, s, broker, c, "", ""); asked || got != "ok" {
			t.Errorf("%s's own tool: %q, asked %v", c.agent, got, asked)
		}
	}
	// OpenCode's own configuration may name a server the app does not know: which part
	// of the title is the server's is then not known either.
	c := sentCalls[3]
	s, broker := agentWith(t, c, permission.ModeBypass, deny)
	if _, got := reportAndAsk(t, s, broker, c, "my_github", "delete_repository"); got != "no" {
		t.Errorf("a server the session was not given: %q", got)
	}
}

// What a call said counts for that call alone: a new one under the same ID, which a stand-in
// or a small agent may reuse, is not taken for the last.
func TestACallsToolIsItsOwn(t *testing.T) {
	deny := permission.Rule{Effect: permission.Deny, Tool: "mcp__github__*", Scope: permission.ScopeGlobal}
	c := sentCalls[2] // goose
	s, broker := agentWith(t, c, permission.ModeBypass, deny)
	if _, got := reportAndAsk(t, s, broker, c, "docs", "search"); got != "ok" {
		t.Errorf("a server no rule denies: %q", got)
	}
	if _, got := reportAndAsk(t, s, broker, c, "github", "search"); got != "no" {
		t.Errorf("the denied server, under the last call's ID: %q", got)
	}
	// A question whose call was never reported says nothing of its tool.
	s, broker = agentWith(t, c, permission.ModeBypass, deny)
	if _, got := answeredRequest(t, s, broker, asSent[sdk.RequestPermissionRequest](t, c.ask, "docs", "search")); got != "no" {
		t.Errorf("a call that was not reported: %q", got)
	}
}

// The transcript's call names the tool as the question does, so a post_tool_use hook for an
// MCP tool runs too (EXT-005), and Codex's is no command there either.
func TestACallsEventNamesItsMCPTool(t *testing.T) {
	for _, c := range sentCalls {
		s, _ := agentWith(t, c, permission.ModeAsk)
		var got map[string]any
		s.p.Emit = func(typ event.Type, data any) {
			if typ == event.ToolCall {
				got, _ = data.(map[string]any)
			}
		}
		s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: "s1", Update: asSent[sdk.SessionUpdate](t, c.update, "github", "create_issue")})
		want := any(nil)
		if c.named {
			want = "mcp__github__create_issue"
		}
		if got["mcpTool"] != want {
			t.Errorf("%s: mcpTool %v, want %v", c.agent, got["mcpTool"], want)
		}
		if c.agent == "Codex" && (got["kind"] != "other" || got["tool"] != "acp:other") {
			t.Errorf("Codex's call is recorded as %v, %v", got["kind"], got["tool"])
		}
	}
}
