package rpc_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/helpermcp"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/rpc"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// The test program is also the reference agent, and the app's own MCP server for an
// agent's helper tools, which the agent starts as this program with helper-mcp.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == engine.HelperMCPArg {
		os.Exit(helpermcp.Main(os.Args[2:]))
	}
	acptest.PromptHook = helperAgent
	if acptest.Serve() {
		return
	}
	os.Exit(m.Run())
}

// helperAgent is what the reference agent does with two prompts: ECHO says its text,
// and HELPER does as Claude Code does with the app's helper tools. It asks about
// start_helper with the marks Claude Code's adapter puts on an MCP tool's question,
// starts the server session/new gave, starts a helper told to ECHO the rest, waits
// for it, and says what it answered.
func helperAgent(ctx context.Context, conn *acpsdk.AgentSideConnection, sid acpsdk.SessionId, text string, servers []acpsdk.McpServer, say func(string)) (acpsdk.PromptResponse, bool) {
	end := acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}
	if rest, ok := strings.CutPrefix(text, "ECHO "); ok {
		say(rest)
		return end, true
	}
	rest, ok := strings.CutPrefix(text, "HELPER ")
	if !ok {
		return acpsdk.PromptResponse{}, false
	}
	var own *acpsdk.McpServerStdio
	for _, s := range servers {
		if s.Stdio != nil && s.Stdio.Name == harness.HelperServer {
			own = s.Stdio
		}
	}
	if own == nil {
		say("no helper server")
		return end, true
	}
	input, _ := json.Marshal(map[string]any{"description": "Echo", "prompt": "ECHO " + rest})
	mark, _ := acpsdk.NewMeta(map[string]any{"claudeCode": map[string]any{"toolName": "mcp__" + harness.HelperServer + "__start_helper", "mcpServer": map[string]any{"name": harness.HelperServer, "source": "client"}}})
	res, err := conn.RequestPermission(ctx, acpsdk.RequestPermissionRequest{
		SessionId: sid,
		ToolCall: acpsdk.ToolCallUpdate{ToolCallId: "h1", Title: acpsdk.PatchSet("start_helper"), Kind: acpsdk.PatchSet(acpsdk.ToolKindOther),
			RawInput: acpsdk.PatchSet(json.RawMessage(input)), Meta: acpsdk.PatchSet(mark)},
		Options: []acpsdk.PermissionOption{
			{OptionId: "yes", Name: "Allow", Kind: acpsdk.PermissionOptionKindAllowOnce},
			{OptionId: "no", Name: "Deny", Kind: acpsdk.PermissionOptionKindRejectOnce},
		},
	})
	if err != nil || res.Outcome.Selected == nil || res.Outcome.Selected.OptionId != "yes" {
		say("start_helper was refused")
		return end, true
	}
	cmd := exec.CommandContext(ctx, own.Command, own.Args...)
	cmd.Env = os.Environ()
	for _, v := range own.Env {
		cmd.Env = append(cmd.Env, v.Name+"="+v.Value)
	}
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "reference", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcpsdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		say("the helper server failed: " + err.Error())
		return end, true
	}
	defer cs.Close()
	textOf := func(r *mcpsdk.CallToolResult, err error) string {
		if err != nil {
			return "error: " + err.Error()
		}
		var parts []string
		for _, c := range r.Content {
			if t, ok := c.(*mcpsdk.TextContent); ok {
				parts = append(parts, t.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	started := textOf(cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: "start_helper", Arguments: map[string]any{"description": "Echo", "prompt": "ECHO " + rest}}))
	m := regexp.MustCompile(`Helper (\S+) started`).FindStringSubmatch(started)
	if m == nil {
		say("start_helper said: " + started)
		return end, true
	}
	say("helper said: " + textOf(cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: "wait_helpers", Arguments: map[string]any{"helpers": []string{m[1]}, "timeout_seconds": 60}})))
	return end, true
}

// socketDir is a short folder for a socket: macOS limits a socket's path to 104 bytes.
func socketDir(t *testing.T) string {
	t.Helper()
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "fl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// transcriptText is a session's transcript as one string.
func transcriptText(t *testing.T, e *engine.Engine, sid string) string {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(evs)
	return string(b)
}

// HRN-023: an external agent's session gets the app's own MCP server, and through it
// the agent starts a helper, waits for it and has its answer. The start is asked once,
// on the engine's card: the agent's own question about the tool is not put to the
// user. The helper's session gets no helper server.
func TestAnExternalAgentStartsAHelper(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"), []byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), 0o600)
	e, err := engine.Open(engine.Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: t.TempDir(), Dev: true, HookProgram: exe})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for _, c := range e.PendingCommands() {
		if _, err := e.ApproveCommand(c.Fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(socketDir(t), "s.sock")
	srv, err := rpc.Listen(e, sock)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()
	e.SetHeadlessSocket(sock)

	root := t.TempDir()
	parent, err := e.CreateSession(ctx, engine.CreateSessionRequest{ProjectRoot: root, ProfileID: "ref", Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Prompt(ctx, parent.ID, "HELPER hello from the helper"); err != nil {
		t.Fatal(err)
	}
	var asked permission.Request
	deadline := time.Now().Add(30 * time.Second)
	for asked.ID == "" {
		for _, p := range e.PendingPermissions() {
			if p.SessionID != parent.ID || !strings.HasPrefix(p.Tool, permission.HelperTool+":") {
				t.Fatalf("asked something other than the helper's start: %+v", p)
			}
			asked = p
		}
		if time.Now().After(deadline) {
			t.Fatalf("no helper's start was asked; the parent's transcript:\n%s", transcriptText(t, e, parent.ID))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if asked.Tool != "helper:ref" || !strings.Contains(asked.Detail, "Reference agent") || !strings.Contains(asked.Detail, "ECHO hello from the helper") {
		t.Errorf("asked %+v", asked)
	}
	if err := e.Decide(engine.DecideRequest{RequestID: asked.ID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	for !strings.Contains(transcriptText(t, e, parent.ID), "helper said: ") {
		if time.Now().After(deadline.Add(30 * time.Second)) {
			t.Fatalf("no answer; the parent's transcript:\n%s", transcriptText(t, e, parent.ID))
		}
		time.Sleep(50 * time.Millisecond)
	}
	saw := transcriptText(t, e, parent.ID)
	if !strings.Contains(saw, "hello from the helper") || !strings.Contains(saw, `state=\"done\"`) {
		t.Errorf("the parent's transcript:\n%s", saw)
	}
	// The transcript is JSON, which doubles a Windows path's backslashes.
	quoted, _ := json.Marshal(exe)
	if !strings.Contains(saw, "mcp: "+harness.HelperServer+"="+strings.Trim(string(quoted), `"`)) {
		t.Errorf("the parent's agent was not given the app's server:\n%s", saw)
	}
	if n := strings.Count(saw, `"type":"`+string(event.PermissionRequested)+`"`); n != 1 {
		t.Errorf("the user was asked %d times", n)
	}
	list, _ := e.ListSessions(ctx)
	for _, s := range list {
		if s.ParentID == parent.ID {
			if helper := transcriptText(t, e, s.ID); strings.Contains(helper, harness.HelperServer) {
				t.Errorf("the helper was given the app's server:\n%s", helper)
			}
		}
	}
}

// HRN-023: the socket's helper methods act for the session named, on its own helpers
// only; a helper has none of its own, and a call names its session.
func TestHelperMethodsAreTheSessionsOwn(t *testing.T) {
	ctx := context.Background()
	e, err := engine.Open(engine.Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sock := filepath.Join(socketDir(t), "s.sock")
	srv, err := rpc.Listen(e, sock)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()
	c, err := rpc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	parent, err := e.CreateSession(ctx, engine.CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: engine.DemoProviderID, Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.CreateSession(ctx, engine.CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: engine.DemoProviderID})
	if err != nil {
		t.Fatal(err)
	}
	// The start asks on the parent's card, here as when its agent is not running.
	go func() {
		for i := 0; i < 500; i++ {
			for _, p := range e.PendingPermissions() {
				if p.SessionID == parent.ID {
					e.Decide(engine.DecideRequest{RequestID: p.ID, OptionID: "allow_once"})
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	var h harness.Helper
	if err := c.Call("helpers.start", map[string]any{"session": parent.ID, "description": "Look", "prompt": "What is here?"}, &h); err != nil {
		t.Fatal(err)
	}
	if h.SessionID == "" || h.Name != "Look" {
		t.Fatalf("started %+v", h)
	}
	var profiles []harness.HelperProfile
	if err := c.Call("helpers.profiles", map[string]any{"session": parent.ID}, &profiles); err != nil || len(profiles) == 0 {
		t.Errorf("profiles = %+v, %v", profiles, err)
	}
	for name, call := range map[string]func() error{
		"another session's helper": func() error {
			return c.Call("helpers.send", map[string]any{"session": other.ID, "helper": h.SessionID, "message": "More."}, nil)
		},
		"another session's stop": func() error {
			return c.Call("helpers.stop", map[string]any{"session": other.ID, "helper": h.SessionID}, nil)
		},
		"another session's wait": func() error {
			return c.Call("helpers.wait", map[string]any{"session": other.ID, "helpers": []string{h.SessionID}, "timeoutSeconds": 1}, nil)
		},
		"a helper's own helper": func() error {
			return c.Call("helpers.start", map[string]any{"session": h.SessionID, "description": "Deeper", "prompt": "x"}, nil)
		},
		"no session": func() error {
			return c.Call("helpers.start", map[string]any{"description": "X", "prompt": "x"}, nil)
		},
	} {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	var list []harness.Helper
	if err := c.Call("helpers.wait", map[string]any{"session": parent.ID, "helpers": []string{h.SessionID}, "timeoutSeconds": 60}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].SessionID != h.SessionID || !list[0].Settled() {
		t.Errorf("waited: %+v", list)
	}
}
