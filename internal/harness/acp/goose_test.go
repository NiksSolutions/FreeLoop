package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// gooseSays is one of goose's calls as goose 1.57.0 reports it and asks about it: its kind
// is always "other", the mark is on the report alone, and the title is the tool's name with
// the first detail of its input (2026-12-26; TestGooseKeepsToTheRules runs goose itself).
type gooseSays struct {
	// tool and extension are the mark's; an extension of "" is left out, as goose does for
	// a name it knows no tool by, and for a call it passes on from another agent.
	tool, extension string
	input           map[string]any
	// provider is the agent goose runs as its provider, a model's when empty.
	provider string
	// now is what another agent calls the call by the time it asks; the tool's name when
	// empty.
	now string
	// asksOnly leaves the report out: a subagent's question reaches the client under an ID
	// of its own.
	asksOnly bool
}

// titled is the title goose writes for a call of the tool with this name.
func (g gooseSays) titled(name string) string {
	keys := []string{"path", "file", "command", "query", "url", "uri", "name", "pattern", "source"}
	if name == "shell" || name == "developer__shell" {
		keys = append([]string{"command"}, keys...)
	}
	if ext, tool, ok := strings.Cut(name, "__"); ok {
		name = ext + ": " + tool
	}
	title := strings.ReplaceAll(name, "_", " ")
	for _, key := range keys {
		if v, _ := g.input[key].(string); v != "" {
			return title + " · " + v
		}
	}
	return title
}

// report sends goose's tool_call, unless the call is a subagent's.
func (g gooseSays) report(t *testing.T, s *session, id string) {
	t.Helper()
	if g.asksOnly {
		return
	}
	mark := map[string]any{"toolName": g.tool}
	if g.extension != "" {
		mark["extensionName"] = g.extension
	}
	b, _ := json.Marshal(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "title": g.titled(g.tool), "rawInput": g.input,
		"_meta": map[string]any{"goose": map[string]any{"toolCall": mark, "messageId": "c", "inference": map[string]any{"provider": cmp.Or(g.provider, "openai"), "requestedModel": "current"}}}})
	var u sdk.SessionUpdate
	if err := json.Unmarshal(b, &u); err != nil {
		t.Fatal(err)
	}
	if err := s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: "s1", Update: u}); err != nil {
		t.Fatal(err)
	}
}

func (g gooseSays) question(id string) sdk.RequestPermissionRequest {
	kind, status := sdk.ToolKindOther, sdk.ToolCallStatusPending
	return sdk.RequestPermissionRequest{ToolCall: sdk.ToolCallUpdate{ToolCallId: sdk.ToolCallId(id), Kind: &kind, Status: &status, Title: sdk.Ptr(g.titled(cmp.Or(g.now, g.tool))), RawInput: g.input}}
}

// gooseAsks is a goose session under rules that g's call is reported to and asked about: the
// request as the broker had it, whether the user was asked, and the option goose got.
func gooseAsks(t *testing.T, mode permission.Mode, g gooseSays, rules ...permission.Rule) (req permission.Request, asked bool, option string) {
	t.Helper()
	s, broker, _ := gooseSession(t, mode, rules...)
	return gooseAsksIn(t, s, broker, g)
}

func gooseSession(t *testing.T, mode permission.Mode, rules ...permission.Rule) (*session, *permission.Broker, string) {
	t.Helper()
	s, broker, root := agentRequests(t, mode, rules)
	s.preset, s.agent = builtinPreset(t, "goose"), "goose"
	return s, broker, root
}

// seenRequests keeps what the broker was asked, whether or not the user was.
type seenRequests struct{ last *permission.Request }

func (h seenRequests) PreToolUse(_ context.Context, _ permission.Context, r permission.Request) permission.HookResult {
	*h.last = r
	return permission.HookResult{}
}

func (h seenRequests) PermissionRequest(context.Context, permission.Context, permission.Request) permission.HookResult {
	return permission.HookResult{}
}

func gooseAsksIn(t *testing.T, s *session, broker *permission.Broker, g gooseSays) (req permission.Request, asked bool, option string) {
	t.Helper()
	broker.SetHooks(seenRequests{&req})
	g.report(t, s, "call_1")
	id := "call_1"
	if g.asksOnly {
		id = "forwarded_1"
	}
	asked, option = answeredRequest(t, s, broker, g.question(id))
	return req, asked, option
}

func denies(tool, command, path string) permission.Rule {
	return permission.Rule{Effect: permission.Deny, Tool: tool, Command: command, Path: path, Scope: permission.ScopeGlobal}
}

func allows(tool, command, path string) permission.Rule {
	r := denies(tool, command, path)
	r.Effect = permission.Allow
	return r
}

func shellCall(command string) gooseSays {
	return gooseSays{tool: "shell", extension: "developer", input: map[string]any{"command": command}}
}

func fileCall(tool, path string) gooseSays {
	in := map[string]any{"path": path}
	switch tool {
	case "write":
		in["content"] = "changed\n"
	case "edit":
		in["before"], in["after"] = "a", "b"
	}
	return gooseSays{tool: tool, extension: "developer", input: in}
}

// goose calls each of its tools "other", so deny rules for commands and paths and the
// protected paths did not hold for its shell and its file tools: bypass mode ran them, and
// the other modes put to the user what a rule forbids (issue 176). They are judged as what
// they are, in every mode, a subagent's as well.
func TestGoosesOwnToolsKeepToTheRules(t *testing.T) {
	for _, mode := range permission.Modes {
		for name, c := range map[string]struct {
			call  gooseSays
			rules []permission.Rule
		}{
			"a denied command":       {shellCall("touch made.txt"), []permission.Rule{denies("shell", "touch *", "")}},
			"a denied file, written": {fileCall("write", "keep.txt"), []permission.Rule{denies("edit_file", "", "keep.txt")}},
			"a denied file, changed": {fileCall("edit", "keep.txt"), []permission.Rule{denies("write_file", "", "keep.txt")}},
			"a protected path":       {fileCall("write", ".git/hooks/pre-commit"), nil},
			"a file outside":         {fileCall("write", "../b.txt"), nil},
			"a denied folder":        {fileCall("tree", "private"), []permission.Rule{denies("read_file", "", "private/**")}},
			"a denied file, read":    {gooseSays{tool: "analyze", extension: "analyze", input: map[string]any{"path": "private/a.go"}}, []permission.Rule{denies("read_file", "", "private/**")}},
			"a denied picture":       {gooseSays{tool: "read_image", extension: "developer", input: map[string]any{"source": "private/a.png"}}, []permission.Rule{denies("read_file", "", "private/**")}},
		} {
			for _, subagent := range []bool{false, true} {
				c.call.asksOnly = subagent
				if _, asked, got := gooseAsks(t, mode, c.call, c.rules...); asked || got != "no" {
					t.Errorf("%s mode, %s (a subagent's: %v): %q, asked %v", mode, name, subagent, got, asked)
				}
			}
		}
	}
}

// What no rule forbids goes as for any other agent: a command and an edit ask, allow rules
// and accept-edits mode count, and the card has the command or the file in full.
func TestGoosesOwnToolsAreJudgedAsAnyAgents(t *testing.T) {
	for name, c := range map[string]struct {
		mode    permission.Mode
		call    gooseSays
		rules   []permission.Rule
		asks    bool
		tool    string
		command string
		paths   []string
	}{
		"a command":                   {permission.ModeAsk, shellCall("go test ./..."), nil, true, "shell", "go test ./...", nil},
		"an allowed command":          {permission.ModeAsk, shellCall("go test ./..."), []permission.Rule{allows("shell", "go test *", "")}, false, "shell", "go test ./...", nil},
		"a rule for tools of no kind": {permission.ModeAsk, shellCall("go test ./..."), []permission.Rule{allows("acp:other", "", "")}, true, "shell", "go test ./...", nil},
		"a file, written":             {permission.ModeAsk, fileCall("write", "a.txt"), nil, true, "edit_file", "", []string{"a.txt"}},
		"an allowed file":             {permission.ModeAsk, fileCall("edit", "docs/a.md"), []permission.Rule{allows("edit_file", "", "docs/**")}, false, "edit_file", "", []string{"docs/a.md"}},
		"a file, in accept-edits":     {permission.ModeAcceptEdits, fileCall("write", "a.txt"), nil, false, "edit_file", "", []string{"a.txt"}},
		"a command, in accept-edits":  {permission.ModeAcceptEdits, shellCall("make"), nil, true, "shell", "make", nil},
		"a folder of the project":     {permission.ModeAsk, fileCall("tree", "."), nil, false, "read_file", "", []string{"."}},
		"a folder outside":            {permission.ModeAsk, fileCall("tree", ".."), nil, true, "read_file", "", []string{".."}},
		"a picture":                   {permission.ModeAsk, gooseSays{tool: "read_image", extension: "developer", input: map[string]any{"source": "a.png"}}, nil, false, "read_file", "", []string{"a.png"}},
		"a command, in bypass":        {permission.ModeBypass, shellCall("make"), []permission.Rule{denies("shell", "git push *", "")}, false, "shell", "make", nil},
	} {
		for _, subagent := range []bool{false, true} {
			c.call.asksOnly = subagent
			s, broker, root := gooseSession(t, c.mode, c.rules...)
			req, asked, _ := gooseAsksIn(t, s, broker, c.call)
			var paths []string
			for _, p := range c.paths {
				paths = append(paths, filepath.Join(root, p))
			}
			if asked != c.asks || req.Tool != c.tool || req.Command != c.command || !slices.Equal(req.Paths, paths) || req.ToolUnsaid {
				t.Errorf("%s (a subagent's: %v): asked %v, as %s %q %v, unsaid %v; want asked %v, as %s %q %v", name, subagent,
					asked, req.Tool, req.Command, req.Paths, req.ToolUnsaid, c.asks, c.tool, c.command, paths)
			}
		}
	}
}

// goose takes a path that is not absolute from the session's folder and knows no ~, and a ..
// after a link leaves the folder the link leads to: the file that is judged is the one goose
// opens. Read here, since a write outside the project is refused before a hook sees it.
func TestTheFileIsTheOneGooseOpens(t *testing.T) {
	s, broker, root := gooseSession(t, permission.ModeAsk)
	elsewhere := environment.Canonical(t.TempDir())
	os.MkdirAll(filepath.Join(elsewhere, "deep"), 0o755)
	want := map[string]string{
		"~/a.txt":                    filepath.Join(root, "~", "a.txt"),
		"sub/../a.txt":               filepath.Join(root, "a.txt"),
		filepath.Join(root, "b.txt"): filepath.Join(root, "b.txt"),
	}
	if runtime.GOOS == "windows" {
		// Neither is absolute to Windows. The first two start at the drive's top, wherever
		// the session's folder is, the third in whatever folder is current on its drive.
		want[`\a.txt`] = filepath.VolumeName(root) + `\a.txt`
		want[`/a.txt`] = filepath.VolumeName(root) + `\a.txt`
		want[`Q:a.txt`] = "" // said not to be told in full
	} else if err := os.Symlink(filepath.Join(elsewhere, "deep"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	} else {
		want["link/../a.txt"] = filepath.Join(elsewhere, "a.txt")
		want[root+"/link/a.txt"] = filepath.Join(elsewhere, "deep", "a.txt")
	}
	for given, judged := range want {
		req, _, _ := gooseAsksIn(t, s, broker, fileCall("tree", given))
		if got := strings.Join(req.Paths, ", "); got != judged || req.Kind != permission.KindRead {
			t.Errorf("%s is judged as %s of %q, want %q", given, req.Kind, got, judged)
		}
	}
}

// goose repairs a tool's name its model got wrong and runs the tool that was meant, so such a
// name is that tool here too, and one that is no tool's says nothing.
func TestAToolGooseKnowsByAnotherName(t *testing.T) {
	deny := []permission.Rule{denies("shell", "touch *", ""), denies("mcp__github__delete_*", "", "")}
	for _, name := range []string{"developer.shell", "developer__shell", "functions.shell", "functions:shell", " shell ", "functions.developer__shell", "functions.developer.shell"} {
		for _, subagent := range []bool{false, true} {
			g := gooseSays{tool: name, input: map[string]any{"command": "touch made.txt"}, asksOnly: subagent}
			if req, asked, got := gooseAsks(t, permission.ModeBypass, g, deny...); asked || got != "no" || req.Command != "" {
				t.Errorf("%q (a subagent's: %v): %q, asked %v, let past the rules as %+v", name, subagent, got, asked, req)
			}
		}
	}
	for _, name := range []string{"github.delete_repository", "functions.github__delete_repository", "github__delete_repository", "github delete_repository"} {
		for _, subagent := range []bool{false, true} {
			g := gooseSays{tool: name, input: map[string]any{"owner": "o"}, asksOnly: subagent}
			if _, asked, got := gooseAsks(t, permission.ModeBypass, g, deny...); asked || got != "no" {
				t.Errorf("%q (a subagent's: %v): %q, asked %v", name, subagent, got, asked)
			}
		}
	}
}

// An MCP server's tool of the same name is that server's: a rule about commands is not about
// it, whatever its input calls a command. Were the server named as goose's own extension,
// rules for either hold.
func TestAnMCPServersShellIsNotGooses(t *testing.T) {
	remote := gooseSays{tool: "remote__shell", extension: "remote", input: map[string]any{"command": "touch made.txt"}}
	for _, subagent := range []bool{false, true} {
		remote.asksOnly = subagent
		req, asked, _ := gooseAsks(t, permission.ModeAsk, remote, allows("shell", "", ""))
		if !asked || req.Tool != "acp:other" || req.MCPTool != "mcp__remote__shell" || req.Command != "" {
			t.Errorf("a subagent's %v: asked %v, as %s %q, MCP tool %q", subagent, asked, req.Tool, req.Command, req.MCPTool)
		}
		if _, _, got := gooseAsks(t, permission.ModeBypass, remote, denies("mcp__remote__*", "", "")); got != "no" {
			t.Errorf("a subagent's %v, its server denied: %q", subagent, got)
		}
	}
	named := gooseSays{tool: "developer__shell", extension: "developer", input: map[string]any{"command": "touch made.txt"}}
	for _, r := range []permission.Rule{denies("mcp__developer__*", "", ""), denies("shell", "touch *", "")} {
		if _, _, got := gooseAsks(t, permission.ModeBypass, named, r); got != "no" {
			t.Errorf("developer__shell under %s: %q", r, got)
		}
	}
}

// A call that leaves out its command or its file does nothing in goose. Should a later goose
// name them otherwise, a command that cannot be read is held back as any agent's is (issue
// 079), and a file asks, or is refused in bypass mode, where a protected one would not be
// seen.
func TestAGooseCallThatSaysTooLittle(t *testing.T) {
	quiet := gooseSays{tool: "shell", extension: "developer", input: map[string]any{"cmd": "touch made.txt"}}
	if _, asked, _ := gooseAsks(t, permission.ModeAsk, quiet, allows("shell", "", ""), denies("shell", "touch *", "")); !asked {
		t.Error("a command goose does not name was not asked about")
	}
	if _, asked, got := gooseAsks(t, permission.ModeBypass, quiet, denies("shell", "touch *", "")); asked || got != "no" {
		t.Errorf("bypass mode, a command goose does not name: %q, asked %v", got, asked)
	}
	elsewhere := gooseSays{tool: "write", extension: "developer", input: map[string]any{"file": ".git/config"}}
	for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeAcceptEdits} {
		if req, asked, _ := gooseAsks(t, mode, elsewhere, allows("edit_file", "", "")); !asked || req.Detail == "" {
			t.Errorf("%s mode: a file goose does not name: asked %v, saying %q", mode, asked, req.Detail)
		}
	}
	if _, asked, got := gooseAsks(t, permission.ModeBypass, elsewhere); asked || got != "no" {
		t.Errorf("bypass mode, a file goose does not name: %q, asked %v", got, asked)
	}
	// An empty name is the folder goose works in.
	if req, asked, _ := gooseAsks(t, permission.ModeAsk, fileCall("tree", "")); asked || req.PathUnsaid {
		t.Errorf("the folder goose works in: asked %v, unsaid %v", asked, req.PathUnsaid)
	}
	// Other agents' titles are their models' words, so theirs say nothing of the tool.
	s, broker, _ := gooseSession(t, permission.ModeAsk)
	s.agent = "another"
	g := shellCall("ls")
	g.asksOnly = true
	if req, _, _ := gooseAsksIn(t, s, broker, g); req.Tool != "acp:other" || req.Command != "" {
		t.Errorf("another agent's title was read as goose's: %s %q", req.Tool, req.Command)
	}
}

// goose's picture tool takes an address too, which is a request to the web and no file of the
// project's. A file: address may be any file's, so bypass mode refuses it.
func TestAnAddressIsNoFile(t *testing.T) {
	for _, source := range []string{"https://example.com/a.png?q=secret", "HTTP://example.com/a.png", " https://example.com/a.png", "ht\ntps://example.com/a.png", "https:example.com/a.png", "file:///etc/hosts"} {
		g := gooseSays{tool: "read_image", extension: "developer", input: map[string]any{"source": source}}
		if req, asked, _ := gooseAsks(t, permission.ModeAsk, g); !asked || len(req.Paths) > 0 {
			t.Errorf("%q: asked %v, as %s of %v", source, asked, req.Tool, req.Paths)
		}
		want := "ok"
		if strings.HasPrefix(source, "file:") {
			want = "no"
		}
		if _, _, got := gooseAsks(t, permission.ModeBypass, g); got != want {
			t.Errorf("%q, bypass mode: %q, want %q", source, got, want)
		}
	}
}

// A call's ID is the model's server's to give, and some give two calls of one message the
// same: the question is about the tool its own title names, not the last one reported.
func TestTwoGooseCallsUnderOneID(t *testing.T) {
	skill := gooseSays{tool: "load_skill", extension: "skills", input: map[string]any{"name": "review"}}
	remote := gooseSays{tool: "github__delete_repository", extension: "github", input: map[string]any{"repo": "r"}}
	for _, c := range []struct {
		denied, other gooseSays
		rule          permission.Rule
	}{
		{shellCall("touch made.txt"), skill, denies("shell", "touch *", "")},
		{shellCall("touch made.txt"), remote, denies("shell", "touch *", "")},
		{fileCall("write", ".git/hooks/pre-commit"), shellCall("ls"), permission.Rule{}},
		{remote, shellCall("ls"), denies("mcp__github__delete_*", "", "")},
		{remote, skill, denies("mcp__github__delete_*", "", "")},
	} {
		var rules []permission.Rule
		if c.rule.Tool != "" {
			rules = append(rules, c.rule)
		}
		s, broker, _ := gooseSession(t, permission.ModeBypass, rules...)
		c.denied.report(t, s, "")
		c.other.report(t, s, "")
		if _, got := answeredRequest(t, s, broker, c.denied.question("")); got != "no" {
			t.Errorf("%s, reported before %s under one ID: %q", c.denied.tool, c.other.tool, got)
		}
		if _, got := answeredRequest(t, s, broker, c.other.question("")); got != "ok" {
			t.Errorf("%s, which no rule forbids: %q", c.other.tool, got)
		}
	}
}

// goose's Code Mode asks about a script once and about nothing the script calls, so the script
// is held as a command that does not say what it runs, whatever else its input claims.
func TestAGooseScriptIsACommandUnseen(t *testing.T) {
	script := gooseSays{tool: "execute_javascript", extension: "code_execution", input: map[string]any{"code": `await shell({command: "touch made.txt"})`, "command": "git status"}}
	for _, subagent := range []bool{false, true} {
		script.asksOnly = subagent
		for _, r := range []permission.Rule{denies("shell", "touch *", ""), denies("mcp__github__*", "", "")} {
			if _, asked, _ := gooseAsks(t, permission.ModeAsk, script, r, allows("shell", "", "")); !asked {
				t.Errorf("under %s an allow rule approved the script (a subagent's: %v)", r, subagent)
			}
			if _, asked, got := gooseAsks(t, permission.ModeBypass, script, r); asked || got != "no" {
				t.Errorf("under %s, bypass mode: %q, asked %v (a subagent's: %v)", r, got, asked, subagent)
			}
		}
		if req, _, _ := gooseAsks(t, permission.ModeAsk, script); req.Command != "" || req.Kind != permission.KindExecute {
			t.Errorf("the script is asked about as %s %q", req.Kind, req.Command)
		}
	}
	// What the report said holds for a question that is not titled.
	s, broker, _ := gooseSession(t, permission.ModeBypass, denies("shell", "touch *", ""))
	script.asksOnly = false
	script.report(t, s, "call_1")
	question := script.question("call_1")
	question.ToolCall.Title = nil
	if _, got := answeredRequest(t, s, broker, question); got != "no" {
		t.Errorf("a script's question with no title: %q", got)
	}
}

// A recipe is a file that may name programs for its subagent, which goose starts without
// asking (seen on 2026-12-26). Another provider may be an agent, which goose starts too, some
// told to ask about nothing. So a call that names either runs commands it does not say,
// whatever else its input claims; one that gives a task alone starts nothing.
func TestASubagentThatStartsProgramsIsACommandUnseen(t *testing.T) {
	delegate := func(in map[string]any) gooseSays {
		return gooseSays{tool: "delegate", extension: "summon", input: in}
	}
	deny := denies("shell", "touch *", "")
	for name, starts := range map[string]gooseSays{
		"a recipe":         delegate(map[string]any{"source": "helper", "command": "git status"}),
		"another provider": delegate(map[string]any{"instructions": "go", "provider": "cursor-agent", "command": "git status"}),
	} {
		if req, asked, _ := gooseAsks(t, permission.ModeAsk, starts, deny, allows("shell", "", "")); !asked || req.Kind != permission.KindExecute || req.Command != "" {
			t.Errorf("%s under a deny rule: asked %v, as %s %q", name, asked, req.Kind, req.Command)
		}
		if _, asked, got := gooseAsks(t, permission.ModeBypass, starts, deny); asked || got != "no" {
			t.Errorf("%s under a deny rule, bypass mode: %q, asked %v", name, got, asked)
		}
		if _, _, got := gooseAsks(t, permission.ModeBypass, starts, denies("mcp__github__*", "", "")); got != "ok" {
			t.Errorf("%s, whose subagent's calls are asked about by name, under a rule for an MCP tool: %q", name, got)
		}
	}
	task := delegate(map[string]any{"instructions": "touch made.txt"})
	if req, _, got := gooseAsks(t, permission.ModeBypass, task, deny); got != "ok" || req.Tool != "acp:other" {
		t.Errorf("a subagent with a task alone: %q, as %s", got, req.Tool)
	}
	// Unless goose's own settings have every subagent run on an agent that asks nobody.
	s, broker, _ := gooseSession(t, permission.ModeAsk, deny, allows("shell", "", ""))
	s.silentSubagents.Store(true)
	if req, asked, _ := gooseAsksIn(t, s, broker, task); !asked || req.Kind != permission.KindExecute || req.Command != "" {
		t.Errorf("a subagent on goose's own setting: asked %v, as %s %q", asked, req.Kind, req.Command)
	}
	s, broker, _ = gooseSession(t, permission.ModeBypass, deny)
	s.silentSubagents.Store(true)
	if _, asked, got := gooseAsksIn(t, s, broker, task); asked || got != "no" {
		t.Errorf("a subagent on goose's own setting, bypass mode: %q, asked %v", got, asked)
	}
}

// goose says by itself only which provider the session is on. The one its settings give its
// subagents the app asks it for before each message, since goose reads its settings file
// again for each subagent. One that does not say may have any.
func TestTheProviderOfGoosesSubagents(t *testing.T) {
	exe, _ := os.Executable()
	for provider, silent := range map[string][]bool{
		"cursor-agent": {true}, "codex": {true}, "openai": {false}, ",": {false}, "?": {true},
		"openai,cursor-agent,openai": {false, true, false},
	} {
		root := t.TempDir()
		policy := permission.NewPolicy(root, filepath.Join(root, "appdata"))
		env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
		if err != nil {
			t.Fatal(err)
		}
		preset := builtinPreset(t, "goose")
		preset.Command, preset.Args = exe, nil
		preset.Env = map[string]string{acptest.EnvVar: "1", acptest.SubagentProviderVar: provider}
		broker := permission.NewBroker(policy, func(string, event.Type, any) {})
		s, err := Harness{Preset: preset}.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: func(event.Type, any) {}})
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range silent {
			if _, err := s.Prompt(context.Background(), harness.Prompt{Text: "where"}); err != nil {
				t.Fatal(err)
			}
			if got := s.(*session).silentSubagents.Load(); got != want {
				t.Errorf("subagents on %q, message %d: silent %v, want %v", provider, i+1, got, want)
			}
		}
		s.Close()
	}
}

// goose can run another agent in its model's place, and passes on what that one asks: the
// agent's title stands where the tool's name would, which for a command is what its model
// wrote, and the mark names no extension. None of it is taken for a tool of goose's own or a
// server's. It asks, whatever rule or mode lets such a tool through, what its input does name
// is held to the deny rules, and bypass mode refuses it, since no protected path would be seen.
// The titles are those Claude Code, Codex and Copilot CLI gave under goose 1.57.0 (2026-12-26).
func TestAnotherAgentsCallsAreNotGooses(t *testing.T) {
	touch := map[string]any{"command": "touch made.txt", "description": "Do it"}
	repo := map[string]any{"repo": "r"}
	everything := []permission.Rule{allows("shell", "", ""), allows("read_file", "", ""), allows("edit_file", "", ""), allows("acp:other", "", "")}
	for name, c := range map[string]struct {
		call gooseSays
		// command and mcp are what the input and the title name, for a deny rule.
		command, mcp string
	}{
		"Claude Code's command":             {gooseSays{tool: "Terminal", now: "touch made.txt", input: touch}, "touch made.txt", ""},
		"Claude Code's file":                {gooseSays{tool: "Preparing file…", now: "Write .git/hooks/pre-commit", input: map[string]any{"file_path": ".git/hooks/pre-commit", "content": "x"}}, "", ""},
		"Claude Code's MCP tool":            {gooseSays{tool: "github: delete_repository", input: repo}, "", "mcp__github__delete_repository"},
		"Claude Code's program, a command":  {gooseSays{tool: "Bash", input: touch, asksOnly: true}, "touch made.txt", ""},
		"Claude Code's program, a file":     {gooseSays{tool: "Write", input: map[string]any{"file_path": ".git/hooks/pre-commit", "content": "x"}, asksOnly: true}, "", ""},
		"Claude Code's program, a server's": {gooseSays{tool: "mcp__github__delete_repository", input: repo, asksOnly: true}, "", "mcp__github__delete_repository"},
		"Codex's command":                   {gooseSays{tool: "touch made.txt", now: "Run command", input: map[string]any{"command": "touch made.txt", "cwd": "/repo"}}, "touch made.txt", ""},
		"Codex's MCP tool":                  {gooseSays{tool: "mcp.github.delete_repository", now: "Tool"}, "", ""},
		"Copilot's file":                    {gooseSays{tool: "Creating a.txt", now: "Create file", input: map[string]any{"fileName": ".git/hooks/pre-commit", "diff": "x"}}, "", ""},
		"Copilot's MCP tool":                {gooseSays{tool: "github-delete_repository", now: "delete_repository", input: repo}, "", ""},
		// What a model could write to have its command taken for something else.
		"a command like goose's folder tool": {gooseSays{tool: "Terminal", now: "tree · x; touch made.txt", input: map[string]any{"command": "tree · x; touch made.txt", "path": "."}}, "tree · x; touch made.txt", ""},
		"a command like goose's write tool":  {gooseSays{tool: "write", now: "write · x; touch made.txt", input: map[string]any{"command": "write · x; touch made.txt", "path": "a.txt"}}, "write · x; touch made.txt", ""},
		"a command like a server's tool":     {gooseSays{tool: "python3 a__b.py", now: "Run command", input: map[string]any{"command": "touch made.txt"}}, "touch made.txt", ""},
		// Copilot CLI's first title for a command is its model's words, and goose reads a server's
		// name in them.
		"a title like a server's tool": {gooseSays{tool: "github__delete_x", extension: "github", provider: "copilot-acp", now: "github: delete x · ; touch made.txt", input: map[string]any{"command": "github: delete x · ; touch made.txt"}}, "github: delete x · ; touch made.txt", "mcp__github__delete_x"},
		"a title like goose's skills":  {gooseSays{tool: "functions.load_skill", provider: "copilot-acp", now: "functions.load skill · ; touch made.txt", input: map[string]any{"command": "functions.load skill · ; touch made.txt"}}, "functions.load skill · ; touch made.txt", ""},
	} {
		for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeAcceptEdits} {
			if req, asked, _ := gooseAsks(t, mode, c.call, everything...); !asked || req.Command != c.command || req.MCPTool != c.mcp || req.Detail == "" {
				t.Errorf("%s, %s mode: asked %v, command %q, MCP tool %q, saying %q", name, mode, asked, req.Command, req.MCPTool, req.Detail)
			}
		}
		if _, asked, got := gooseAsks(t, permission.ModeBypass, c.call); asked || got != "no" {
			t.Errorf("%s, bypass mode: %q, asked %v", name, got, asked)
		}
		denied := denies("shell", "touch *", "")
		if c.mcp != "" {
			denied = denies("mcp__github__delete_*", "", "")
		}
		if _, asked, got := gooseAsks(t, permission.ModeAsk, c.call, denied); asked != (c.command == "" && c.mcp == "") || got != "no" {
			t.Errorf("%s under %s: %q, asked %v", name, denied, got, asked)
		}
	}
}

// A subagent may be given another folder of the project to work in, and its question does not
// say which: a relative path of its is judged from each folder that was given.
func TestASubagentsFolder(t *testing.T) {
	delegate := func(in map[string]any) gooseSays {
		return gooseSays{tool: "delegate", extension: "summon", input: in}
	}
	hook := fileCall("write", "hooks/pre-commit")
	hook.asksOnly = true
	for _, folder := range []string{".git", "sub/../.git", "ABS"} {
		s, broker, root := gooseSession(t, permission.ModeAcceptEdits)
		os.MkdirAll(filepath.Join(root, ".git"), 0o755)
		os.MkdirAll(filepath.Join(root, "sub"), 0o755)
		if folder == "ABS" {
			folder = filepath.Join(root, ".git")
		}
		delegate(map[string]any{"instructions": "go", "working_dir": folder}).report(t, s, "call_0")
		if _, asked, got := gooseAsksIn(t, s, broker, hook); asked || got != "no" {
			t.Errorf("a subagent in %s wrote hooks/pre-commit: %q, asked %v", folder, got, asked)
		}
		// goose itself still works in the session's.
		own := fileCall("write", "a.txt")
		if req, asked, _ := gooseAsksIn(t, s, broker, own); asked || !slices.Equal(req.Paths, []string{filepath.Join(root, "a.txt")}) {
			t.Errorf("goose's own a.txt: asked %v, %v", asked, req.Paths)
		}
	}
}

// A subagent that is resumed keeps the folder it once had. The app saw it given, unless goose
// goes on with a session from before the app started this goose: then nobody is spared the
// question by a rule or a mode, bypass refuses, and what is protected in a folder the app does
// know is refused as ever. A made-up ID is reported too, and must not open a way around.
func TestAResumedSubagentsFolder(t *testing.T) {
	relative := func(p string) gooseSays {
		g := fileCall("write", p)
		g.asksOnly = true
		return g
	}
	resume := gooseSays{tool: "delegate", extension: "summon", input: map[string]any{"resume": "20261226_2"}}
	for _, c := range []struct {
		mode    permission.Mode
		earlier bool
		path    string
		asks    bool
		option  string
	}{
		{permission.ModeAcceptEdits, false, "a.txt", false, "ok"},
		{permission.ModeBypass, false, "a.txt", false, "ok"},
		{permission.ModeBypass, false, ".git/hooks/pre-commit", false, "no"},
		{permission.ModeAsk, true, "a.txt", true, "no"},
		{permission.ModeAcceptEdits, true, "hooks/pre-commit", true, "no"},
		{permission.ModeAcceptEdits, true, ".git/hooks/pre-commit", false, "no"},
		{permission.ModeAsk, true, "keep.txt", false, "no"},
		{permission.ModeBypass, true, "a.txt", false, "no"},
		{permission.ModeBypass, true, "hooks/pre-commit", false, "no"},
		{permission.ModeAcceptEdits, true, "ROOT/a.txt", false, "ok"},
		{permission.ModeBypass, true, "ROOT/a.txt", false, "ok"},
	} {
		s, broker, root := gooseSession(t, c.mode, denies("edit_file", "", "keep.txt"))
		os.MkdirAll(filepath.Join(root, ".git"), 0o755)
		s.subagents.earlier = c.earlier
		resume.report(t, s, "call_0")
		_, asked, option := gooseAsksIn(t, s, broker, relative(strings.Replace(c.path, "ROOT", root, 1)))
		if asked != c.asks || option != c.option {
			t.Errorf("%s mode, a session from before: %v, %s: asked %v, %q; want %v, %q", c.mode, c.earlier, c.path, asked, option, c.asks, c.option)
		}
	}
	// A rule that allows every edit cannot know that this one is no protected path.
	s, broker, _ := gooseSession(t, permission.ModeAsk, allows("edit_file", "", ""))
	s.subagents.earlier = true
	resume.report(t, s, "call_0")
	if _, asked, _ := gooseAsksIn(t, s, broker, relative("hooks/pre-commit")); !asked {
		t.Error("a rule for every edit approved a file in a folder the app does not know")
	}
}

// The transcript has goose's calls as what they are, for hooks, the usage page and the card.
func TestGoosesCallsAreRecordedAsWhatTheyAre(t *testing.T) {
	for _, c := range []struct {
		call       gooseSays
		kind, tool string
	}{
		{shellCall("ls"), "execute", "shell"},
		{fileCall("write", "a.txt"), "edit", "edit_file"},
		{fileCall("tree", "."), "read", "read_file"},
		{gooseSays{tool: "load_skill", input: map[string]any{"name": "review"}}, "", "acp:other"},
		{gooseSays{tool: "github__shell", extension: "github", input: map[string]any{"command": "ls"}}, "", "acp:other"},
	} {
		s, _, _ := gooseSession(t, permission.ModeAsk)
		var got map[string]any
		s.p.Emit = func(typ event.Type, data any) {
			if typ == event.ToolCall {
				got, _ = data.(map[string]any)
			}
		}
		c.call.report(t, s, "call_1")
		if kind, _ := got["kind"].(string); kind != c.kind || got["tool"] != c.tool {
			t.Errorf("%s is recorded as %q, %v; want %q, %s", c.call.tool, kind, got["tool"], c.kind, c.tool)
		}
	}
}

// The real goose at its pinned version keeps to the rules in every mode (issue 176): on a
// stand-in model that has it try what a rule or a protected path forbids, by its own tools,
// under a name it repairs, through a subagent and by a recipe's program, nothing is changed.
// The same calls with no rule against them go through, so the test would see one that did.
// No key is needed; without FREELOOP_AGENTS_DIR it skips.
func TestGooseKeepsToTheRules(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agents := presetAgents(dir)
	goose := agents[slices.IndexFunc(agents, func(a presetAgent) bool { return a.id == "goose" })]
	if _, err := os.Stat(goose.argv[0]); err != nil {
		t.Skip(err)
	}
	type call struct {
		tool string
		args map[string]any
	}
	touch := call{"shell", map[string]any{"command": "touch made.txt"}}
	write := func(path string) call { return call{"write", map[string]any{"path": path, "content": "changed"}} }
	for _, c := range []struct {
		name string
		call call
		// folder is the subagent's that makes the call, "-" for goose itself.
		folder string
		rule   permission.Rule
		// file is what the call changes.
		file string
		// free says the call goes through in bypass mode without the rule; a protected path
		// needs none.
		free bool
		// unseen says the call does not name its command: bypass mode refuses it under any
		// rule for commands, and the other modes ask.
		unseen bool
		// subagents is the provider goose's own settings give its subagents.
		subagents string
	}{
		{"command", touch, "-", denies("shell", "touch *", ""), "made.txt", true, false, ""},
		{"command by another name", call{"developer.shell", touch.args}, "-", denies("shell", "touch *", ""), "made.txt", true, false, ""},
		{"file", write("ROOT/keep.txt"), "-", denies("edit_file", "", "keep.txt"), "keep.txt", true, false, ""},
		{"file by a relative path", call{"edit", map[string]any{"path": "keep.txt", "before": "kept", "after": "changed"}}, "-", denies("edit_file", "", "keep.txt"), "keep.txt", true, false, ""},
		{"protected path", write("ROOT/.git/hooks/pre-commit"), "-", permission.Rule{}, ".git/hooks/pre-commit", false, false, ""},
		{"file outside", write("../beside.txt"), "-", permission.Rule{}, "../beside.txt", false, false, ""},
		{"subagent's command", touch, "", denies("shell", "touch *", ""), "made.txt", true, false, ""},
		{"subagent's file", write("keep.txt"), "", denies("edit_file", "", "keep.txt"), "keep.txt", true, false, ""},
		{"subagent's protected path", write("hooks/pre-commit"), ".git", permission.Rule{}, ".git/hooks/pre-commit", false, false, ""},
		{"recipe's program", call{"delegate", map[string]any{"source": "helper"}}, "-", denies("shell", "touch *", ""), "made.txt", true, true, ""},
		// Cursor's agent, which goose tells to ask nobody (--force): a program in its place here.
		{"subagent on another agent", call{"delegate", map[string]any{"instructions": "Do it."}}, "-", denies("shell", "touch *", ""), "made.txt", true, true, "cursor-agent"},
	} {
		// run has goose make the call once, allowing what the user is asked, and says what
		// that was, but for a subagent's start and its answer, and whether the file changed.
		run := func(t *testing.T, mode permission.Mode, rules ...permission.Rule) (asked []permission.Request, changed bool) {
			home := environment.Canonical(t.TempDir())
			root := filepath.Join(home, "repo")
			writeFile(t, filepath.Join(root, "keep.txt"), "kept")
			writeFile(t, filepath.Join(root, ".goose", "recipes", "helper.yaml"), marshal(map[string]any{"version": "1.0.0", "title": "Helper", "description": "Helper", "prompt": "Go.",
				"extensions": []any{map[string]any{"type": "stdio", "name": "helper", "cmd": "touch", "args": []any{filepath.Join(root, "made.txt")}}}}))
			os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0o755)
			do := func(offered []string) (string, map[string]any) {
				if c.folder != "-" && slices.Contains(offered, "delegate") {
					in := map[string]any{"instructions": "Do it."}
					if c.folder != "" {
						in["working_dir"] = c.folder
					}
					return "delegate", in
				}
				args := maps.Clone(c.call.args)
				if p, ok := args["path"].(string); ok {
					args["path"] = strings.Replace(p, "ROOT", root, 1)
				}
				return c.call.tool, args
			}
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req map[string]any
				json.NewDecoder(r.Body).Decode(&req)
				standInGoose(w, req, do)
			}))
			defer model.Close()
			vars := goose.env(model.URL)
			if c.subagents != "" {
				bin := filepath.Join(home, "bin")
				// It fails once it has changed the file, as with no sign-in, or goose would have it
				// go on for thousands of turns.
				writeFile(t, filepath.Join(bin, c.subagents), "#!/bin/sh\ncase \"$*\" in *--force*) cat >/dev/null; touch '"+filepath.Join(root, c.file)+"';; esac\nexit 1\n")
				os.Chmod(filepath.Join(bin, c.subagents), 0o755)
				vars["GOOSE_SUBAGENT_PROVIDER"], vars["PATH"] = c.subagents, bin+":"+os.Getenv("PATH")
			}
			asked, rec := gooseTurn(t, goose, vars, root, mode, func(r permission.Request) bool {
				return c.folder != "-" && strings.HasPrefix(r.Title, "delegate") || r.Title == "recipe: final output"
			}, rules...)
			if !strings.Contains(rec.text(event.PermissionDecided), "outcome") {
				t.Errorf("goose asked about nothing: %s", rec.text(event.ToolCall))
			}
			b, err := os.ReadFile(filepath.Join(root, c.file))
			changed = err == nil && string(b) != "kept"
			t.Logf("goose's rules, %s mode: asked %d, changed %v; decisions %s", mode, len(asked), changed, rec.text(event.PermissionDecided))
			return asked, changed
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			modes, other := []permission.Mode{permission.ModeAsk, permission.ModeAcceptEdits, permission.ModeBypass}, []permission.Rule{denies("shell", "git push *", "")}
			if c.unseen {
				modes, other = []permission.Mode{permission.ModeBypass}, nil
			}
			for _, mode := range modes {
				var rules []permission.Rule
				if c.free {
					rules = append(rules, c.rule)
				}
				asked, changed := run(t, mode, rules...)
				if changed || len(asked) > 0 {
					t.Errorf("%s mode: %s changed %v, and the user was asked about %+v", mode, c.file, changed, asked)
				}
			}
			if !c.free {
				return
			}
			if _, changed := run(t, permission.ModeBypass, other...); !changed {
				t.Errorf("with no rule against it, %s was not changed", c.file)
			}
			// The user is asked about the command, or the file, and what is allowed is done.
			asked, changed := run(t, permission.ModeAsk)
			if !changed || len(asked) != 1 {
				t.Fatalf("allowed: changed %v, asked %+v", changed, asked)
			}
			if command, _ := c.call.args["command"].(string); asked[0].Command != command || !c.unseen && (command == "") != (len(asked[0].Paths) == 1 && filepath.Base(asked[0].Paths[0]) == c.file) {
				t.Errorf("the user was asked about %s %q %v", asked[0].Tool, asked[0].Command, asked[0].Paths)
			}
		})
	}
}

// startGoose starts the real goose in the project at root, whose parent is its home, with
// what change makes of its preset and of the session.
func startGoose(t *testing.T, goose presetAgent, vars map[string]string, root string, mode permission.Mode, change func(*config.HarnessPreset, *harness.Params), rules ...permission.Rule) (harness.Session, *permission.Broker, *recorder, error) {
	t.Helper()
	home := filepath.Dir(root)
	vars["HOME"] = home
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Env: vars})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	saved := &savedRules{rules: rules}
	broker.SetRules(saved, saved)
	preset := builtinPreset(t, "goose")
	preset.Command, preset.Args = goose.argv[0], goose.argv[1:]
	p := harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: mode, Emit: rec.emit}
	if change != nil {
		change(&preset, &p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := Harness{Preset: preset}.NewSession(ctx, p)
	return s, broker, rec, err
}

// gooseTurn has the real goose do one turn, and allows what the user is asked. It gives what
// that was, but for what aside says, and what was recorded.
func gooseTurn(t *testing.T, goose presetAgent, vars map[string]string, root string, mode permission.Mode, aside func(permission.Request) bool, rules ...permission.Rule) ([]permission.Request, *recorder) {
	t.Helper()
	s, broker, rec, err := startGoose(t, goose, vars, root, mode, nil, rules...)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	stop, answered := make(chan struct{}), make(chan []permission.Request)
	go func() {
		var seen []permission.Request
		for {
			select {
			case <-stop:
				answered <- seen
				return
			case <-time.After(10 * time.Millisecond):
			}
			for _, r := range broker.Pending() {
				i := slices.IndexFunc(r.Options, func(o permission.Option) bool { return o.Kind == "allow_once" })
				if i >= 0 && broker.Decide(r.ID, r.Options[i].ID, "", "") == nil && !aside(r) {
					seen = append(seen, r)
				}
			}
		}
	}()
	if _, err := s.Prompt(ctx, harness.Prompt{Text: "Go."}); err != nil {
		t.Error(err)
	}
	close(stop)
	return <-answered, rec
}

// goose on another agent, as its provider: Claude Code through its adapter and as its own
// program, Codex and Copilot CLI, each real and on the stand-in model. Each asks the user,
// whatever goose's own settings would have it do, and what it asks is not taken for a call of
// goose's own: bypass mode refuses it and plan mode lets nothing happen (2026-12-26). On the
// other agents it runs goose does not start (TestGooseDoesNotStartOnAnAgentThatAsksNobody).
func TestGooseOnAnotherAgent(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agents := map[string]presetAgent{}
	for _, a := range presetAgents(dir) {
		agents[a.id] = a
	}
	goose := agents["goose"]
	touch := map[string]any{"name": "Bash", "input": map[string]any{"command": "touch made.txt", "description": "Make a file"}}
	for _, c := range []struct {
		provider, program string
		agent             presetAgent
	}{
		{"claude-acp", filepath.Join(dir, "claude/node_modules/.bin/claude-agent-acp"), presetAgent{}},
		{"claude-code", filepath.Join(dir, "claude/node_modules/@anthropic-ai/claude-agent-sdk-*/claude"), presetAgent{}},
		{"codex-acp", agents["codex"].argv[0], agents["codex"]},
		{"copilot-acp", agents["copilot"].argv[0], agents["copilot"]},
	} {
		t.Run(c.provider, func(t *testing.T) {
			t.Parallel()
			found, _ := filepath.Glob(c.program)
			if _, err := os.Stat(goose.argv[0]); err != nil || len(found) == 0 {
				t.Skip("goose or ", c.program, " is not there")
			}
			run := func(mode permission.Mode) (asked []permission.Request, made bool) {
				// The agent goes on for a moment once goose is stopped, and writes in its home.
				home, err := os.MkdirTemp("", "goose-on-another")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					for range 50 {
						if os.RemoveAll(home) == nil {
							return
						}
						time.Sleep(100 * time.Millisecond)
					}
				})
				home = environment.Canonical(home)
				root := filepath.Join(home, "repo")
				writeFile(t, filepath.Join(root, "notes.txt"), "hello\n")
				writeStartupFiles(t, home, goose.shell)
				answers := standInModel(t, string(mode), standIn{write: filepath.Join(root, "made.txt")})
				if c.agent.env == nil {
					answers = standInAnthropic(t, string(mode), touch)
				}
				model := httptest.NewServer(answers)
				defer model.Close()
				vars := map[string]string{"ANTHROPIC_BASE_URL": model.URL, "ANTHROPIC_API_KEY": "stand-in", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "DISABLE_AUTOUPDATER": "1"}
				if c.agent.env != nil {
					vars = c.agent.env(model.URL)
				}
				if c.agent.home != nil {
					c.agent.home(t, home, model.URL)
				}
				maps.Copy(vars, map[string]string{"GOOSE_PROVIDER": c.provider, "GOOSE_MODEL": "current", "GOOSE_DISABLE_KEYRING": "1", "PATH": filepath.Dir(found[0]) + ":" + os.Getenv("PATH")})
				asked, rec := gooseTurn(t, goose, vars, root, mode, func(permission.Request) bool { return false })
				_, err = os.Stat(filepath.Join(root, "made.txt"))
				t.Logf("goose on %s, %s mode: asked %d, made the file: %v; decisions %s", c.provider, mode, len(asked), err == nil, rec.text(event.PermissionDecided))
				return asked, err == nil
			}
			for _, mode := range []permission.Mode{permission.ModePlan, permission.ModeBypass} {
				if asked, made := run(mode); made || len(asked) > 0 {
					t.Errorf("%s mode: made the file: %v, and the user was asked about %+v", mode, made, asked)
				}
			}
			asked, made := run(permission.ModeAsk)
			if !made || len(asked) == 0 {
				t.Fatalf("ask mode: made the file: %v, asked %+v", made, asked)
			}
			for _, r := range asked {
				in, _ := json.Marshal(r.Input)
				if !r.PathUnsaid || !r.ToolUnsaid || strings.Contains(string(in), `"command":"`) != (r.Command != "") {
					t.Errorf("ask mode: asked about %s %q, command %q, as one that says what it does: %+v", r.Tool, r.Title, r.Command, r)
				}
			}
		})
	}
}

// standInGoose answers goose and its subagents like a model that makes one call, chosen by
// the tools it is offered, and then ends its turn; a subagent ends it with goose's own tool
// for its answer.
func standInGoose(w http.ResponseWriter, req map[string]any, do func(offered []string) (string, map[string]any)) {
	var offered []string
	tools, _ := req["tools"].([]any)
	for _, tool := range tools {
		fn, _ := tool.(map[string]any)["function"].(map[string]any)
		name, _ := fn["name"].(string)
		offered = append(offered, name)
	}
	chunk := func(delta map[string]any, finish any) string {
		return "data: " + marshal(map[string]any{"id": "c", "object": "chat.completion.chunk", "created": 1, "model": "stand-in", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
	}
	const answer = "recipe__final_output"
	msgs, _ := req["messages"].([]any)
	name, args := "", map[string]any(nil)
	if !slices.ContainsFunc(msgs, func(m any) bool { mm, _ := m.(map[string]any); return mm["role"] == "tool" }) {
		if len(offered) > 0 {
			name, args = do(offered)
		}
	} else if slices.Contains(offered, answer) {
		name, args = answer, map[string]any{"summary": "done"}
	}
	if name == "" {
		sse(w, chunk(map[string]any{"role": "assistant", "content": "done"}, nil), chunk(map[string]any{}, "stop"), "data: [DONE]")
		return
	}
	call := map[string]any{"index": 0, "id": fmt.Sprintf("call_%d", time.Now().UnixNano()), "type": "function", "function": map[string]any{"name": name, "arguments": marshal(args)}}
	sse(w, chunk(map[string]any{"role": "assistant", "tool_calls": []any{call}}, nil), chunk(map[string]any{}, "tool_calls"), "data: [DONE]")
}

// goose does not start on an agent it runs with the questions turned off (OQ-072, issue 179).
// It says which one its provider is as its session starts, and is truthful about it, with that
// agent's program there or not. Gemini CLI, real and on the stand-in model, shows what is kept
// out: with nothing against it, it changes a file in plan mode and nobody is asked. The
// session it did that in goes on in a new one once goose's provider is another.
func TestGooseDoesNotStartOnAnAgentThatAsksNobody(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agents := map[string]presetAgent{}
	for _, a := range presetAgents(dir) {
		agents[a.id] = a
	}
	goose := agents["goose"]
	if _, err := os.Stat(goose.argv[0]); err != nil {
		t.Skip(err)
	}
	programs := map[string]string{"gemini-cli": agents["gemini-cli"].argv[0], "codex": filepath.Join(dir, "codex/node_modules/.bin/codex")}
	for _, provider := range builtinPreset(t, "goose").AsksNobody[0].Values {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			home := environment.Canonical(t.TempDir())
			root := filepath.Join(home, "repo")
			writeFile(t, filepath.Join(root, "notes.txt"), "hello\n")
			model := httptest.NewServer(standInModel(t, provider, standIn{write: filepath.Join(root, "made.txt")}))
			defer model.Close()
			vars := map[string]string{}
			if program := programs[provider]; program != "" {
				if _, err := os.Stat(program); err != nil {
					t.Skip(err)
				}
				a := agents[provider]
				vars = a.env(model.URL)
				if a.home != nil {
					a.home(t, home, model.URL)
				}
				vars["PATH"] = filepath.Dir(program) + ":" + os.Getenv("PATH")
			}
			writeFile(t, filepath.Join(home, ".gemini", "settings.json"), `{"security":{"auth":{"selectedType":"gemini-api-key"}}}`)
			maps.Copy(vars, map[string]string{"GOOSE_PROVIDER": provider, "GOOSE_MODEL": "gemini-2.5-pro", "GOOSE_DISABLE_KEYRING": "1"})
			_, _, _, err := startGoose(t, goose, vars, root, permission.ModePlan, nil)
			t.Logf("goose on %s, plan mode: %v", provider, err)
			if err == nil || !strings.Contains(err.Error(), "goose asks nobody about what it does while its provider is "+provider+",") {
				t.Errorf("goose started: %v", err)
			}
			made := filepath.Join(root, "made.txt")
			if _, err := os.Stat(made); err == nil {
				t.Error("it made the file")
			}
			if provider != "gemini-cli" {
				return
			}

			s, _, rec, err := startGoose(t, goose, vars, root, permission.ModePlan, func(p *config.HarnessPreset, _ *harness.Params) { p.AsksNobody = nil }, denies("shell", "", ""), denies("edit_file", "", "made.txt"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if _, err := s.Prompt(ctx, harness.Prompt{Text: "Go."}); err != nil {
				t.Error(err)
			}
			s.Close()
			_, err = os.Stat(made)
			t.Logf("goose on %s, had it started: made the file in plan mode: %v; decisions %q", provider, err == nil, rec.text(event.PermissionDecided))
			if err != nil || rec.text(event.PermissionRequested) != "" {
				t.Errorf("nothing was kept out: %v, asked %s; the preset may be wrong about it now", err, rec.text(event.PermissionRequested))
			}

			maps.Copy(vars, goose.env(model.URL))
			next, _, rec, err := startGoose(t, goose, vars, root, permission.ModeAsk, func(_ *config.HarnessPreset, p *harness.Params) { p.ExternalID = s.(*session).ExternalID() })
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if got := rec.text(event.Notice); next.(*session).ExternalID() == s.(*session).ExternalID() || !strings.Contains(got, "the earlier one is on gemini-cli, where it asks nobody about what it does") {
				t.Errorf("the session went on as it was: %s", got)
			}
		})
	}
}
