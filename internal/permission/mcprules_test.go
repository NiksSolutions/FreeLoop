package permission

import (
	"path/filepath"
	"testing"
)

// An external agent's call of an MCP tool reached the broker under its kind alone
// (acp:other), so `deny mcp__github__*` never matched it: ask mode put it to the user
// and bypass mode let it run (SEC-002). Such a call names its tool now, and a deny rule
// holds by either name. An allow rule still goes by the kind alone (OQ-069).
func TestARuleForAnMCPToolInAnExternalAgentsSession(t *testing.T) {
	b, _, _, root := setup(t)
	call := func(tool string) Request {
		return Request{SessionID: "s", Tool: "acp:other", MCPTool: tool, Kind: KindOther, Title: "delete_repository", External: true}
	}
	github := call("mcp__github__delete_repository")
	deny := func(tool string) Rule { return Rule{Effect: Deny, Tool: tool, Scope: ScopeGlobal} }
	allow := func(tool string) Rule { return Rule{Effect: Allow, Tool: tool, Scope: ScopeGlobal} }
	for _, c := range []struct {
		name        string
		req         Request
		rules       []Rule
		ask, bypass string // what each mode does
	}{
		{"no rule", github, nil, Ask, "allowed"},
		{"the server denied", github, []Rule{deny("mcp__github__*")}, "denied", "denied"},
		{"the tool denied", github, []Rule{deny("mcp__github__delete_*")}, "denied", "denied"},
		{"every MCP tool denied", github, []Rule{deny("mcp__*")}, "denied", "denied"},
		{"another tool denied", github, []Rule{deny("mcp__github__create_issue")}, Ask, "allowed"},
		{"another server denied", github, []Rule{deny("mcp__docs__*")}, Ask, "allowed"},
		{"its kind denied, as before", github, []Rule{deny("acp:other")}, "denied", "denied"},
		{"deny beats allow", github, []Rule{allow("acp:*"), deny("mcp__github__*")}, "denied", "denied"},
		{"allowed by its kind, as before", github, []Rule{allow("acp:other")}, "allowed", "allowed"},
		{"allowed by its name", github, []Rule{allow("mcp__github__*")}, Ask, "allowed"},
		{"a path denied to every tool", github, []Rule{{Effect: Deny, Tool: "*", Path: "secrets/**"}}, Ask, "allowed"},
	} {
		for mode, want := range map[Mode]string{ModeAsk: c.ask, ModeBypass: c.bypass} {
			if v := b.Explain(Context{Mode: mode, Root: root}, c.req, c.rules, nil); v.Outcome != want {
				t.Errorf("%s, %s mode: %s (%s), want %s", c.name, mode, v.Outcome, v.Reason, want)
			}
		}
	}
}

// Some agents ask about "delete_repository" and do not say whose it is. While a deny
// rule for MCP tools is in force such a call cannot be compared with it, so no allow rule
// approves it and bypass mode, which asks no one, refuses it: as for a command that is
// not shown (issue 079, SEC-003).
func TestACallThatDoesNotSayItsToolIsNotWavedThrough(t *testing.T) {
	b, _, _, root := setup(t)
	unsaid := Request{SessionID: "s", Tool: "acp:other", Kind: KindOther, Title: "delete_repository", External: true, ToolUnsaid: true}
	own := unsaid
	own.ToolUnsaid = false // the agent said it is a tool of its own
	anyway := Rule{Effect: Allow, Tool: "acp:*", Scope: ScopeGlobal}
	for _, c := range []struct {
		name        string
		req         Request
		rules       []Rule
		ask, bypass string
	}{
		{"no rule", unsaid, nil, Ask, "allowed"},
		{"an allow rule", unsaid, []Rule{anyway}, "allowed", "allowed"},
		{"a deny rule for one tool", unsaid, []Rule{anyway, {Effect: Deny, Tool: "mcp__github__delete_repository"}}, Ask, "denied"},
		{"a deny rule for a server", unsaid, []Rule{anyway, {Effect: Deny, Tool: "mcp__github__*"}}, Ask, "denied"},
		{"a pattern that may mean one", unsaid, []Rule{anyway, {Effect: Deny, Tool: "*__delete_*"}}, Ask, "denied"},
		{"a deny rule for commands", unsaid, []Rule{anyway, {Effect: Deny, Tool: "shell", Command: "git push *"}}, "allowed", "allowed"},
		{"a deny rule for a path", unsaid, []Rule{anyway, {Effect: Deny, Tool: "*", Path: "secrets/**"}}, "allowed", "allowed"},
		{"a deny rule for a built-in tool", unsaid, []Rule{anyway, {Effect: Deny, Tool: "web_fetch"}}, "allowed", "allowed"},
		{"the agent's own tool", own, []Rule{anyway, {Effect: Deny, Tool: "mcp__github__*"}}, "allowed", "allowed"},
	} {
		for mode, want := range map[Mode]string{ModeAsk: c.ask, ModeBypass: c.bypass} {
			if v := b.Explain(Context{Mode: mode, Root: root}, c.req, c.rules, nil); v.Outcome != want {
				t.Errorf("%s, %s mode: %s (%s), want %s", c.name, mode, v.Outcome, v.Reason, want)
			}
		}
	}
}

// A call may name a file and not the folder it takes it from (goose's resumed subagent). Paths
// are then those it may mean, of which a forbidden one is refused, and no rule and no mode can
// know it is not another.
func TestACallThatDoesNotSayItsFileInFullIsNotWavedThrough(t *testing.T) {
	b, _, _, root := setup(t)
	at := func(kind Kind, tool, path string) Request {
		return Request{SessionID: "s", Tool: tool, Kind: kind, Paths: []string{filepath.Join(root, path)}, External: true, PathUnsaid: true}
	}
	for _, c := range []struct {
		name string
		req  Request
		rule Rule
		// want is the outcome in ask, accept-edits and bypass mode.
		want [3]string
	}{
		{"an edit", at(KindEdit, "edit_file", "a.txt"), Rule{}, [3]string{Ask, Ask, "denied"}},
		{"an edit under a rule for every edit", at(KindEdit, "edit_file", "a.txt"), Rule{Effect: Allow, Tool: "edit_file"}, [3]string{Ask, Ask, "denied"}},
		{"an edit under a rule for the file it may mean", at(KindEdit, "edit_file", "a.txt"), Rule{Effect: Allow, Tool: "edit_file", Path: "a.txt"}, [3]string{Ask, Ask, "denied"}},
		{"a read", at(KindRead, "read_file", "a.txt"), Rule{}, [3]string{Ask, Ask, "denied"}},
		{"a file it may mean that is denied", at(KindEdit, "edit_file", "keep.txt"), Rule{Effect: Deny, Tool: "edit_file", Path: "keep.txt"}, [3]string{"denied", "denied", "denied"}},
		{"a file it may mean that is protected", at(KindEdit, "edit_file", ".git/config"), Rule{}, [3]string{"denied", "denied", "denied"}},
		{"no folder known", Request{SessionID: "s", Tool: "edit_file", Kind: KindEdit, External: true, PathUnsaid: true}, Rule{Effect: Allow, Tool: "edit_file"}, [3]string{Ask, Ask, "denied"}},
	} {
		var rules []Rule
		if c.rule.Tool != "" {
			rules = append(rules, c.rule)
		}
		for i, mode := range []Mode{ModeAsk, ModeAcceptEdits, ModeBypass} {
			if v := b.Explain(Context{Mode: mode, Root: root}, c.req, rules, nil); v.Outcome != c.want[i] {
				t.Errorf("%s, %s mode: %s (%s), want %s", c.name, mode, v.Outcome, v.Reason, c.want[i])
			}
		}
	}
}

// A server is closed only by a rule for all its tools. The rest of its tools stay in
// reach under a rule for some, a rule on a path or a command, or an allow rule.
func TestClosesMCPServer(t *testing.T) {
	for _, c := range []struct {
		rule Rule
		want bool
	}{
		{Rule{Effect: Deny, Tool: "mcp__my-github__*"}, true},
		{Rule{Effect: Deny, Tool: "mcp__my-*"}, true},
		{Rule{Effect: Deny, Tool: "mcp__*"}, true},
		{Rule{Effect: Deny, Tool: "*"}, true},
		{Rule{Effect: Deny, Tool: "mcp__my-github__delete_*"}, false},
		{Rule{Effect: Deny, Tool: "mcp__my-github__delete_repository"}, false},
		{Rule{Effect: Deny, Tool: "mcp__my-github__[a-z]*"}, false},
		{Rule{Effect: Deny, Tool: `mcp__my-github__\*`}, false},
		{Rule{Effect: Deny, Tool: "mcp__github__*"}, false},
		{Rule{Effect: Deny, Tool: "mcp__my-github-2__*"}, false},
		{Rule{Effect: Deny, Tool: "*", Path: filepath.ToSlash("secrets/**")}, false},
		{Rule{Effect: Deny, Tool: "*", Command: "git push *"}, false},
		{Rule{Effect: Allow, Tool: "mcp__my-github__*"}, false},
	} {
		if got := ClosesMCPServer([]Rule{{Effect: Deny, Tool: "shell", Command: "x"}, c.rule}, "my-github"); got != c.want {
			t.Errorf("%s %s path %q command %q: %v, want %v", c.rule.Effect, c.rule.Tool, c.rule.Path, c.rule.Command, got, c.want)
		}
	}
	if ClosesMCPServer(nil, "my-github") {
		t.Error("closed by no rule")
	}
}
