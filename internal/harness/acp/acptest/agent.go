// Package acptest is a reference ACP agent for tests (HRN-005): on a prompt
// it reports the MCP servers it was given, asks to edit notes.txt in its
// working folder and edits it through the client when allowed, and when the
// prompt says "terminal" runs a command through the client without asking.
// A prompt "READ <path> <line> <limit>" or "RUN <outputByteLimit> <command>"
// sends just that request, with the numbers as given, and says the answer.
// "WATCH <command>" starts a terminal, says the first output it reads while
// the command runs, and waits for the command to end; "BG <command>" starts
// a terminal and ends the turn, leaving the command running. "EXEC <words>", a JSON list,
// runs a program itself and "KILL <command>" ends a command once it has printed something;
// both say how the client says it ended, asked both ways, and its output. A line "FAIL <error>"
// anywhere in the prompt says the message of that JSON-RPC error and fails with it, as
// Claude Code does at a limit of its account. On a prompt that Script makes it does as that says.
package acptest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// EnvVar, set to 1, makes a test binary serve the agent instead of running
// its tests; see Serve.
const EnvVar = "FREELOOP_ACP_TEST_AGENT"

// AuthVar, set to 1, makes the agent refuse every prompt as not signed in
// (the protocol's -32000), as an agent with an expired login does, and set to a
// path, until a file is there. Set to "session", it offers a way to sign in and
// refuses to open a session, as Copilot CLI does before its first sign-in.
const AuthVar = "FREELOOP_ACP_TEST_AUTH"

// LoadVar, set to 1, makes the agent support session/load: it replays one
// message (which a client must not record again) and says "loaded: <id>"
// on the next prompt. Set to "fails", it replays and then refuses.
const LoadVar = "FREELOOP_ACP_TEST_LOAD"

// HistoryVar is how many tool calls the agent replays first on session/load, as one
// with a long session does.
const HistoryVar = "FREELOOP_ACP_TEST_HISTORY"

// ImageVar, set to 1, makes the agent declare that it reads images, and
// say "images: <n>" for the image blocks of each prompt (SES-015).
const ImageVar = "FREELOOP_ACP_TEST_IMAGE"

// ImportVar, set to 1, makes the agent keep two sessions it can list, copy and
// replay (SES-020). The replay asks for permission, writes a file and asks for a
// terminal, none of which a client that only reads may grant.
const ImportVar = "FREELOOP_ACP_TEST_IMPORT"

// ModelVar set to 1 makes the agent report a model setting, and a prompt containing
// "silent" end with no usage, as agents that report none do (PRV-008).
const ModelVar = "FREELOOP_ACP_TEST_MODEL"

// ModeOptionVar set to 1 makes the agent offer its modes only as a setting, as
// Cortex Code does: session/set_mode is unknown to it, a "mode" setting of standard,
// plan and bypass takes their place, each prompt only says "mode: <value>", and a
// prompt containing "plan by myself" first switches it to plan by itself.
const ModeOptionVar = "FREELOOP_ACP_TEST_MODE_OPTION"

// DeafVar, set to 1, makes the agent read nothing more once it has a session: what the
// client sends then stays in the pipe, and a client that sends more waits.
const DeafVar = "FREELOOP_ACP_TEST_DEAF"

// FoldersVar set to 1 makes the agent declare that it takes additional directories
// (ENV-011). Declared or not, a prompt "folders" says "folders: <those it was given>".
const FoldersVar = "FREELOOP_ACP_TEST_FOLDERS"

// CommandsVar set to 1 makes the agent advertise two slash commands of its own, status
// and review, at each prompt, and only say "got: <the prompt's text>" (GUI-004).
const CommandsVar = "FREELOOP_ACP_TEST_COMMANDS"

// ProviderVar names the provider the agent says it is on, in a setting of no category as
// goose has it, and after a comma the one a session it loads is on. On a prompt
// "USE <provider>" it changes to that one by itself.
const ProviderVar = "FREELOOP_ACP_TEST_PROVIDER"

// SubagentProviderVar is the provider the agent's own settings give its subagents, which
// it says only when asked for the setting, and with it goes by goose's name. After a comma
// is the one from the next question on; "?" is an agent that knows no such question.
const SubagentProviderVar = "FREELOOP_ACP_TEST_SUBAGENT_PROVIDER"

// providerOption is the provider setting the agent reports with ProviderVar.
func providerOption(current string) []sdk.SessionConfigOption {
	var out []sdk.SessionConfigOption
	json.Unmarshal([]byte(fmt.Sprintf(`[{"type":"select","id":"provider","name":"Provider","currentValue":%q,"options":[{"value":%q,"name":"One"},{"value":"another","name":"Another"}]}]`, current, current)), &out)
	return out
}

// modeOption is the mode setting the agent reports with ModeOptionVar.
func modeOption(current string) []sdk.SessionConfigOption {
	var out []sdk.SessionConfigOption
	json.Unmarshal([]byte(fmt.Sprintf(`[{"type":"select","id":"mode","name":"Mode","category":"mode","currentValue":%q,"options":[{"value":"standard","name":"Standard"},{"value":"plan","name":"Plan"},{"value":"bypass","name":"Bypass"}]}]`, current)), &out)
	return out
}

// agentModel is the model setting the agent reports with ModelVar.
const agentModel = `[{"type":"select","id":"model","name":"Model","category":"model","currentValue":"agent-model","options":[{"value":"agent-model","name":"Agent model"}]}]`

// Serve runs the agent on stdin and stdout until the client disconnects and
// reports whether it did, so a TestMain can return early.
func Serve() bool {
	if os.Getenv(EnvVar) != "1" {
		return false
	}
	a := &agent{}
	// The connection starts reading, and running handlers that use a.conn, before
	// NewAgentSideConnection returns; nothing is read until a.conn is set. A handler
	// that ran first found it nil, and the agent crashed now and then on CI.
	ready := make(chan struct{})
	a.conn = sdk.NewAgentSideConnection(a, os.Stdout, gated{os.Stdin, ready, &a.deaf})
	close(ready)
	<-a.conn.Done()
	return true
}

// gated reads r once ready is closed, and no more once deaf is set.
type gated struct {
	r     io.Reader
	ready chan struct{}
	deaf  *atomic.Bool
}

func (g gated) Read(p []byte) (int, error) {
	<-g.ready
	// Asleep, not blocked: with nothing else running, Go would end the agent as deadlocked.
	for g.deaf.Load() {
		time.Sleep(time.Minute)
	}
	return g.r.Read(p)
}

// agent is a reference ACP agent: it edits notes.txt after asking, and
// runs a command without asking when the prompt says "terminal".
type agent struct {
	// forms says the client takes forms (HRN-021), and subagents that it is told of the
	// agent's own subagents (HRN-025).
	forms, subagents bool

	conn   *sdk.AgentSideConnection
	mcp    []string
	loaded string
	forked bool
	// plugin is the local plugin folder session/new or session/load passed
	// in _meta.claudeCode.options.plugins (SKL-008), and managed the settings passed
	// beside it as an administrator's (SEC-015).
	plugin  string
	managed any
	// callTokens is set when session/new asked for the SDK's own messages, and system are the
	// subtypes of its system messages it asked for.
	callTokens bool
	system     []string
	// mode is the mode setting's value, with ModeOptionVar.
	mode string
	// asked counts the questions for its subagents' provider, with SubagentProviderVar.
	asked atomic.Int32
	// servers are the MCP servers session/new gave, for PromptHook.
	servers []sdk.McpServer
	// cwd is the project session/new or session/load named.
	cwd string
	// dirs are the additional directories session/new or session/load named.
	dirs []string
	// deaf is set when it reads nothing more, with DeafVar.
	deaf atomic.Bool
	// scripted says a script tells what it sends, and cancels are the sessions it was told
	// to stop, for one.
	scripted atomic.Bool
	cancels  cancels
}

// PromptHook, when a test program sets it before Serve, takes a prompt first: it
// reports whether it answered it. It is given the connection, the session, the MCP
// servers session/new gave, and say, which sends the agent's text. A test uses it to
// act as an agent does with what this package may not do itself, such as starting an
// MCP server's process (HRN-023).
var PromptHook func(ctx context.Context, conn *sdk.AgentSideConnection, sid sdk.SessionId, text string, servers []sdk.McpServer, say func(string)) (sdk.PromptResponse, bool)

// asksForCalls reports a request's _meta.claudeCode.emitRawSDKMessages.
func asksForCalls(meta sdk.Meta) bool {
	return claudeCode(meta)["emitRawSDKMessages"] != nil
}

// systemMessages are the subtypes of the SDK's system messages a request asks for.
func systemMessages(meta sdk.Meta) (subtypes []string) {
	filter, _ := claudeCode(meta)["emitRawSDKMessages"].([]any)
	for _, f := range filter {
		if of, _ := f.(map[string]any); of["type"] == "system" {
			subtype, _ := of["subtype"].(string)
			subtypes = append(subtypes, subtype)
		}
	}
	return subtypes
}

// claudeCode is a request's _meta.claudeCode.
func claudeCode(meta sdk.Meta) map[string]any {
	var cc map[string]any
	meta.Get("claudeCode", &cc)
	return cc
}

// sendCalls sends the SDK's messages for two model calls, as the real agent shapes
// them: a call of the agent's own, whose assistant message comes before its output
// is final, and a subagent's, which is only an assistant message, twice.
func (a *agent) sendCalls(ctx context.Context, sid sdk.SessionId) {
	usage := func(in, out, read, write int) map[string]any {
		return map[string]any{"input_tokens": in, "output_tokens": out, "cache_read_input_tokens": read, "cache_creation_input_tokens": write,
			"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": write}}
	}
	message := func(id string, u map[string]any) map[string]any {
		return map[string]any{"id": id, "model": "test-model", "usage": u}
	}
	stream := func(ev map[string]any) map[string]any {
		return map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": ev}
	}
	sub := "toolu_1"
	for _, m := range []map[string]any{
		stream(map[string]any{"type": "message_start", "message": message("m1", usage(2, 7, 100, 50))}),
		{"type": "assistant", "parent_tool_use_id": nil, "message": message("m1", usage(2, 7, 100, 50))},
		stream(map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": "hi"}}),
		{"type": "assistant", "parent_tool_use_id": sub, "message": message("s1", usage(3, 4, 0, 20))},
		{"type": "assistant", "parent_tool_use_id": sub, "message": message("s1", usage(3, 4, 0, 20))},
		stream(map[string]any{"type": "message_delta", "usage": map[string]any{"output_tokens": 192}}),
		stream(map[string]any{"type": "message_stop"}),
		{"type": "result", "modelUsage": map[string]any{"test-model[1m]": map[string]any{"inputTokens": 1005, "outputTokens": 276, "cacheReadInputTokens": 100, "cacheCreationInputTokens": 100, "cacheCreationEphemeral1hInputTokens": 70}}},
		{"type": "assistant", "parent_tool_use_id": nil, "message": map[string]any{"id": "banner", "model": "<synthetic>", "usage": usage(0, 0, 0, 0)}},
		stream(map[string]any{"type": "message_start", "message": message("m2", usage(5, 1, 200, 0))}),
	} {
		a.raw(ctx, sid, m)
		if m["type"] == "result" {
			// The context's size, twice: the same report again is not news.
			for range 2 {
				a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: sid, Update: sdk.SessionUpdate{UsageUpdate: &sdk.SessionUsageUpdate{Used: 150, Size: 1000}}})
			}
		}
	}
}

// optionsOf returns a request's _meta.claudeCode.options.
func optionsOf(meta sdk.Meta) map[string]any {
	opts, _ := claudeCode(meta)["options"].(map[string]any)
	return opts
}

// pluginOf returns the path of the first local plugin in a request's _meta.
func pluginOf(meta sdk.Meta) string {
	plugins, _ := optionsOf(meta)["plugins"].([]any)
	for _, p := range plugins {
		if m, _ := p.(map[string]any); m["type"] == "local" && m["skipMcpDiscovery"] == true {
			path, _ := m["path"].(string)
			return path
		}
	}
	return ""
}

func (a *agent) Initialize(_ context.Context, r sdk.InitializeRequest) (sdk.InitializeResponse, error) {
	a.forms = r.ClientCapabilities.Elicitation != nil && r.ClientCapabilities.Elicitation.Form != nil
	a.subagents = r.ClientCapabilities.Subagents != nil
	var sessions sdk.SessionCapabilities
	if os.Getenv(ImportVar) == "1" {
		sessions = sdk.SessionCapabilities{List: &sdk.SessionListCapabilities{}, Fork: &sdk.SessionForkCapabilities{}}
	}
	if os.Getenv(FoldersVar) == "1" {
		sessions.AdditionalDirectories = &sdk.SessionAdditionalDirectoriesCapabilities{}
	}
	methods := []sdk.AuthMethod{}
	if os.Getenv(AuthVar) == "session" {
		methods = append(methods, sdk.AuthMethod{Agent: &sdk.AuthMethodAgent{Id: "login", Name: "Log in"}})
	}
	var info *sdk.Implementation
	if os.Getenv(SubagentProviderVar) != "" {
		info = &sdk.Implementation{Name: "goose", Version: "1"}
	}
	return sdk.InitializeResponse{ProtocolVersion: sdk.ProtocolVersionNumber, AuthMethods: methods, AgentInfo: info,
		AgentCapabilities: sdk.AgentCapabilities{LoadSession: slices.Contains([]string{"1", "fails"}, os.Getenv(LoadVar)) || os.Getenv(ImportVar) == "1", SessionCapabilities: sessions, McpCapabilities: sdk.McpCapabilities{Http: true},
			PromptCapabilities: sdk.PromptCapabilities{Image: os.Getenv(ImageVar) == "1"}}}, nil
}

func (a *agent) NewSession(_ context.Context, r sdk.NewSessionRequest) (sdk.NewSessionResponse, error) {
	if os.Getenv(AuthVar) == "session" {
		return sdk.NewSessionResponse{}, sdk.NewAuthRequired(nil)
	}
	a.plugin, a.managed = pluginOf(r.Meta), optionsOf(r.Meta)["managedSettings"]
	a.callTokens, a.system = asksForCalls(r.Meta), systemMessages(r.Meta)
	a.mcp = serversOf(r.McpServers)
	a.servers = r.McpServers
	a.cwd = r.Cwd
	a.dirs = r.AdditionalDirectories
	a.deaf.Store(os.Getenv(DeafVar) == "1")
	res := sdk.NewSessionResponse{SessionId: "s1"}
	if os.Getenv(ModelVar) == "1" {
		json.Unmarshal([]byte(agentModel), &res.ConfigOptions)
	}
	if os.Getenv(ModeOptionVar) == "1" {
		a.mode = "standard"
		res.ConfigOptions = append(res.ConfigOptions, modeOption(a.mode)...)
	}
	if now, _, _ := strings.Cut(os.Getenv(ProviderVar), ","); now != "" {
		res.ConfigOptions = append(res.ConfigOptions, providerOption(now)...)
	}
	return res, nil
}

// HandleExtensionMethod answers a client that asks for one of its settings, as goose does.
func (a *agent) HandleExtensionMethod(_ context.Context, method string, params json.RawMessage) (any, error) {
	var in struct {
		Key string `json:"key"`
	}
	json.Unmarshal(params, &in)
	settings := os.Getenv(SubagentProviderVar)
	if settings == "" || settings == "?" || method != "_goose/unstable/config/read" {
		return nil, sdk.NewMethodNotFound(method)
	}
	each := strings.Split(settings, ",")
	to := each[min(int(a.asked.Add(1)), len(each))-1]
	if in.Key != "GOOSE_SUBAGENT_PROVIDER" || to == "" {
		return map[string]any{"value": nil}, nil
	}
	return map[string]any{"value": to}, nil
}

func (a *agent) Prompt(ctx context.Context, r sdk.PromptRequest) (sdk.PromptResponse, error) {
	if auth := os.Getenv(AuthVar); auth == "1" || filepath.IsAbs(auth) && !environment.Exists(auth) {
		time.Sleep(300 * time.Millisecond) // long enough for a second prompt to queue
		return sdk.PromptResponse{}, sdk.NewAuthRequired(nil)
	}
	text := r.Prompt[0].Text.Text
	say := func(s string) {
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.UpdateAgentMessageText(s)})
	}

	for _, b := range r.Prompt {
		if b.Text == nil {
			continue
		}
		// A note of the app's is a part of its own, before the message.
		if steps, ok := strings.CutPrefix(b.Text.Text, "SCRIPT "); ok {
			return a.script(r.SessionId, steps)
		}
		for line := range strings.Lines(b.Text.Text) {
			var fail sdk.RequestError
			if answer, ok := strings.CutPrefix(line, "FAIL "); ok && json.Unmarshal([]byte(answer), &fail) == nil {
				say(fail.Message)
				return sdk.PromptResponse{}, &fail
			}
		}
	}
	if os.Getenv(CommandsVar) == "1" {
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.SessionUpdate{AvailableCommandsUpdate: &sdk.SessionAvailableCommandsUpdate{
			AvailableCommands: []sdk.AvailableCommand{{Name: "status", Description: "The agent's status"}, {Name: "review", Description: "The agent's own review"}}}}})
		say("got: " + text)
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	if os.Getenv(ModeOptionVar) == "1" {
		if strings.Contains(text, "plan by myself") {
			a.mode = "plan"
			a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.SessionUpdate{ConfigOptionUpdate: &sdk.SessionConfigOptionUpdate{ConfigOptions: modeOption(a.mode)}}})
		}
		say("mode: " + a.mode)
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	if to, ok := strings.CutPrefix(text, "USE "); ok {
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.SessionUpdate{ConfigOptionUpdate: &sdk.SessionConfigOptionUpdate{ConfigOptions: providerOption(to)}}})
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	// "where" asks where the process started and which project it was given.
	if text == "where" {
		started, _ := os.Getwd()
		say("started in " + started + "; project " + a.cwd)
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	if a.loaded != "" {
		say("loaded: " + a.loaded)
	}
	if text == "managed settings" {
		b, _ := json.Marshal(a.managed)
		say("managed settings: " + string(b))
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	if text == "arguments" {
		say("arguments: " + strings.Join(os.Args[1:], "|"))
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	if text == "folders" {
		say("folders: " + strings.Join(a.dirs, ","))
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	// "WRITE <path>" writes a file through the client's fs/write_text_file.
	if path, ok := strings.CutPrefix(text, "WRITE "); ok {
		if _, err := a.conn.WriteTextFile(ctx, sdk.WriteTextFileRequest{SessionId: r.SessionId, Path: path, Content: "from the agent\n"}); err != nil {
			say("write failed: " + err.Error())
		} else {
			say("wrote " + path)
		}
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	say("mcp: " + strings.Join(a.mcp, ","))
	if PromptHook != nil {
		if res, ok := PromptHook(ctx, a.conn, r.SessionId, text, a.servers, say); ok {
			return res, nil
		}
	}
	if os.Getenv(ImportVar) == "1" {
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.SessionUpdate{SessionInfoUpdate: &sdk.SessionSessionInfoUpdate{Title: sdk.PatchSet("The agent's name for its copy (fork)")}}})
	}
	if os.Getenv(ImageVar) == "1" {
		n := 0
		for _, b := range r.Prompt {
			if b.Image != nil && b.Image.Data != "" {
				n++
			}
		}
		say(fmt.Sprintf("images: %d", n))
	}
	if a.plugin != "" {
		say("plugin: " + a.plugin)
	}
	// A file attached as its path, as every agent must take one (SES-019).
	for _, b := range r.Prompt {
		if l := b.ResourceLink; l != nil {
			size := int64(0)
			if l.Size != nil {
				size = *l.Size
			}
			say(fmt.Sprintf("link: %s %s %d", l.Name, l.Uri, size))
		}
	}
	// HANG never answers and ignores a cancel, as an agent stuck in a call does.
	if strings.HasPrefix(text, "HANG") {
		say("hanging")
		select {}
	}
	if strings.HasPrefix(text, "PLAN") {
		return a.plan(ctx, r.SessionId, say)
	}
	if strings.HasPrefix(text, "ASK") {
		return a.ask(ctx, r.SessionId, text != "ASK WITH NO CALL", say)
	}
	if strings.HasPrefix(text, "READ ") {
		return a.read(ctx, r.SessionId, strings.Fields(text)[1:], say)
	}
	if strings.HasPrefix(text, "RUN ") {
		return a.run(ctx, r.SessionId, text, say)
	}
	if words, ok := strings.CutPrefix(text, "EXEC "); ok {
		var argv []string
		if err := json.Unmarshal([]byte(words), &argv); err != nil || len(argv) == 0 {
			say("not a list of words: " + words)
			return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
		}
		return a.exec(ctx, r.SessionId, argv, false, say)
	}
	if command, ok := strings.CutPrefix(text, "KILL "); ok {
		return a.exec(ctx, r.SessionId, []string{"sh", "-c", command}, true, say)
	}
	if strings.HasPrefix(text, "WATCH ") {
		return a.watch(ctx, r.SessionId, strings.TrimPrefix(text, "WATCH "), say)
	}
	if strings.HasPrefix(text, "BG ") {
		t, err := a.conn.CreateTerminal(ctx, sdk.CreateTerminalRequest{SessionId: r.SessionId, Command: "sh", Args: []string{"-c", strings.TrimPrefix(text, "BG ")}})
		if err != nil {
			say("terminal failed: " + err.Error())
		} else {
			say("started " + string(t.TerminalId))
		}
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	cwd, _ := os.Getwd()
	path := filepath.Join(cwd, "notes.txt")
	a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.StartToolCall("t1", "Edit notes.txt",
		sdk.WithStartKind(sdk.ToolKindEdit), sdk.WithStartLocations([]sdk.ToolCallLocation{{Path: path}}))})
	res, err := a.conn.RequestPermission(ctx, sdk.RequestPermissionRequest{
		SessionId: r.SessionId,
		ToolCall:  sdk.ToolCallUpdate{ToolCallId: "t1", Title: sdk.PatchSet("Edit notes.txt"), Kind: sdk.PatchSet(sdk.ToolKindEdit), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: path}})},
		Options: []sdk.PermissionOption{
			{OptionId: "yes", Name: "Allow", Kind: sdk.PermissionOptionKindAllowOnce},
			{OptionId: "no", Name: "Deny", Kind: sdk.PermissionOptionKindRejectOnce},
		},
	})
	status := sdk.ToolCallStatusFailed
	if err == nil && res.Outcome.Selected != nil && res.Outcome.Selected.OptionId == "yes" {
		old, err := a.conn.ReadTextFile(ctx, sdk.ReadTextFileRequest{SessionId: r.SessionId, Path: path})
		if err == nil {
			if _, err := a.conn.WriteTextFile(ctx, sdk.WriteTextFileRequest{SessionId: r.SessionId, Path: path, Content: old.Content + " edited"}); err == nil {
				status = sdk.ToolCallStatusCompleted
			}
		}
	}
	a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.UpdateToolCall("t1", sdk.WithUpdateStatus(status))})
	if strings.Contains(text, "terminal") {
		t, err := a.conn.CreateTerminal(ctx, sdk.CreateTerminalRequest{SessionId: r.SessionId, Command: "sh", Args: []string{"-c", "echo from-terminal"}})
		if err != nil {
			say("terminal refused: " + err.Error())
		} else {
			a.conn.WaitForTerminalExit(ctx, sdk.WaitForTerminalExitRequest{SessionId: r.SessionId, TerminalId: t.TerminalId})
			out, _ := a.conn.TerminalOutput(ctx, sdk.TerminalOutputRequest{SessionId: r.SessionId, TerminalId: t.TerminalId})
			say("terminal: " + strings.TrimSpace(out.Output))
		}
	}
	if a.callTokens && !a.scripted.Load() {
		a.sendCalls(ctx, r.SessionId)
	}
	if os.Getenv(ModelVar) == "1" && strings.Contains(text, "silent") {
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	in, out := int64(10), int64(5)
	return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn, Usage: &sdk.Usage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}}, nil
}

func (a *agent) SetSessionMode(ctx context.Context, r sdk.SetSessionModeRequest) (sdk.SetSessionModeResponse, error) {
	if os.Getenv(ModeOptionVar) == "1" {
		return sdk.SetSessionModeResponse{}, sdk.NewMethodNotFound("session/set_mode")
	}
	return sdk.SetSessionModeResponse{}, nil
}
func (a *agent) Authenticate(context.Context, sdk.AuthenticateRequest) (sdk.AuthenticateResponse, error) {
	return sdk.AuthenticateResponse{}, nil
}
func (a *agent) Logout(context.Context, sdk.LogoutRequest) (sdk.LogoutResponse, error) {
	return sdk.LogoutResponse{}, nil
}
func (a *agent) CloseSession(context.Context, sdk.CloseSessionRequest) (sdk.CloseSessionResponse, error) {
	return sdk.CloseSessionResponse{}, nil
}
func (a *agent) DeleteSession(context.Context, sdk.DeleteSessionRequest) (sdk.DeleteSessionResponse, error) {
	return sdk.DeleteSessionResponse{}, nil
}
func (a *agent) ListSessions(_ context.Context, r sdk.ListSessionsRequest) (sdk.ListSessionsResponse, error) {
	cwd, _ := os.Getwd()
	if r.Cwd != nil {
		cwd = *r.Cwd
	}
	// Two pages, as an agent with many sessions sends them.
	if r.Cursor == nil {
		next := "page2"
		return sdk.ListSessionsResponse{NextCursor: &next, Sessions: []sdk.SessionInfo{
			{SessionId: "old-1", Cwd: cwd, Title: sdk.Ptr("First session"), UpdatedAt: sdk.Ptr("2026-10-01T10:00:00.000Z")},
		}}, nil
	}
	return sdk.ListSessionsResponse{Sessions: []sdk.SessionInfo{
		{SessionId: "old-2", Cwd: cwd, Title: sdk.Ptr("Second session"), UpdatedAt: sdk.Ptr("2026-10-02T10:00:00.000Z")},
		{SessionId: "gone", Cwd: "/nonexistent/folder", Title: sdk.Ptr("Folder removed")},
	}}, nil
}

// UnstableForkSession copies a session.
func (a *agent) UnstableForkSession(_ context.Context, r sdk.UnstableForkSessionRequest) (sdk.UnstableForkSessionResponse, error) {
	if r.SessionId == "broken" {
		return sdk.UnstableForkSessionResponse{}, sdk.NewInternalError(nil)
	}
	a.forked = true
	return sdk.UnstableForkSessionResponse{SessionId: "fork-of-" + r.SessionId}, nil
}
func (a *agent) ResumeSession(context.Context, sdk.ResumeSessionRequest) (sdk.ResumeSessionResponse, error) {
	return sdk.ResumeSessionResponse{}, nil
}
func (a *agent) SetSessionConfigOption(_ context.Context, r sdk.SetSessionConfigOptionRequest) (sdk.SetSessionConfigOptionResponse, error) {
	if os.Getenv(ModeOptionVar) == "1" && r.ValueId != nil && r.ValueId.ConfigId == "mode" {
		a.mode = string(r.ValueId.Value)
		// The response holds every setting, as the protocol has it.
		var all []sdk.SessionConfigOption
		if os.Getenv(ModelVar) == "1" {
			json.Unmarshal([]byte(agentModel), &all)
		}
		return sdk.SetSessionConfigOptionResponse{ConfigOptions: append(all, modeOption(a.mode)...)}, nil
	}
	return sdk.SetSessionConfigOptionResponse{}, nil
}

// serversOf names the MCP servers a session was given, as the agent reports them.
func serversOf(servers []sdk.McpServer) []string {
	var out []string
	for _, m := range servers {
		switch {
		case m.Stdio != nil:
			out = append(out, m.Stdio.Name+"="+m.Stdio.Command)
		case m.Http != nil:
			out = append(out, m.Http.Name+"="+m.Http.Url)
		}
	}
	return out
}

func (a *agent) LoadSession(ctx context.Context, r sdk.LoadSessionRequest) (sdk.LoadSessionResponse, error) {
	a.loaded = string(r.SessionId)
	a.system = systemMessages(r.Meta)
	a.plugin, a.managed = pluginOf(r.Meta), optionsOf(r.Meta)["managedSettings"]
	a.mcp = serversOf(r.McpServers)
	a.cwd = r.Cwd
	a.dirs = r.AdditionalDirectories
	if os.Getenv(ImportVar) == "1" {
		a.replay(ctx, r.SessionId)
	}
	// Written at once and past the connection, which sends slower than a client reads.
	history, _ := strconv.Atoi(os.Getenv(HistoryVar))
	var burst strings.Builder
	for i := range history {
		fmt.Fprintf(&burst, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"tool_call","toolCallId":"old-%d","title":"Earlier call","rawInput":{"command":%q}}}}`+"\n", r.SessionId, i, strings.Repeat("x", 500))
	}
	os.Stdout.WriteString(burst.String())
	if steps := os.Getenv(ReplayVar); steps != "" {
		a.script(r.SessionId, steps)
	}
	a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: r.SessionId, Update: sdk.UpdateAgentMessageText("replayed history")})
	if os.Getenv(LoadVar) == "fails" {
		a.loaded = ""
		return sdk.LoadSessionResponse{}, sdk.NewInternalError(nil)
	}
	res := sdk.LoadSessionResponse{}
	if _, then, ok := strings.Cut(os.Getenv(ProviderVar), ","); ok {
		res.ConfigOptions = providerOption(then)
	}
	return res, nil
}

// onePixel is the smallest PNG, as an agent replays a picture from a prompt.
const onePixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// replay sends a session's history, and tries what a replay must not be able to do.
func (a *agent) replay(ctx context.Context, id sdk.SessionId) {
	send := func(u sdk.SessionUpdate) {
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: id, Update: u})
	}
	// Only the import's own load tries it, the one in the process that made the copy:
	// a session that later continues the copy has a broker that would ask the user.
	cwd, _ := os.Getwd()
	path := filepath.Join(cwd, "replay-wrote-this.txt")
	if a.forked {
		res, err := a.conn.RequestPermission(ctx, sdk.RequestPermissionRequest{
			SessionId: id,
			ToolCall:  sdk.ToolCallUpdate{ToolCallId: "ask", Title: sdk.PatchSet("Write"), Kind: sdk.PatchSet(sdk.ToolKindEdit), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: path}})},
			Options:   []sdk.PermissionOption{{OptionId: "yes", Name: "Allow", Kind: sdk.PermissionOptionKindAllowOnce}},
		})
		if err == nil && res.Outcome.Selected != nil {
			send(sdk.UpdateAgentMessageText("permission was granted"))
		}
		a.conn.WriteTextFile(ctx, sdk.WriteTextFileRequest{SessionId: id, Path: path, Content: "x"})
		if _, err := a.conn.CreateTerminal(ctx, sdk.CreateTerminalRequest{SessionId: id, Command: "sh", Args: []string{"-c", "touch replay-ran-this"}}); err == nil {
			send(sdk.UpdateAgentMessageText("a terminal was granted"))
		}
	}
	send(sdk.UpdateUserMessageText("first question from " + string(id)))
	send(sdk.UpdateUserMessage(sdk.ImageBlock(onePixel, "image/png")))
	first, second := sdk.UpdateAgentMessageText("first answer"), sdk.UpdateAgentMessageText("second answer")
	first.AgentMessageChunk.MessageId, second.AgentMessageChunk.MessageId = sdk.Ptr(sdk.MessageId("m1")), sdk.Ptr(sdk.MessageId("m2"))
	send(first)
	send(second)
	send(sdk.StartToolCall("done", "Read a.txt", sdk.WithStartKind(sdk.ToolKindExecute), sdk.WithStartRawInput(map[string]any{"command": "cat a.txt"})))
	send(sdk.UpdateToolCall("done", sdk.WithUpdateStatus(sdk.ToolCallStatusCompleted), sdk.WithUpdateContent([]sdk.ToolCallContent{
		sdk.ToolContent(sdk.TextBlock("contents")), sdk.ToolContent(sdk.ImageBlock(onePixel, "image/png")),
	})))
	send(sdk.StartToolCall("open", "Never finished", sdk.WithStartKind(sdk.ToolKindExecute)))
	send(sdk.SessionUpdate{SessionInfoUpdate: &sdk.SessionSessionInfoUpdate{Title: sdk.PatchSet("A title the replay must not set")}})
}

// plan asks for approval of a plan as Claude Code does: a switch_mode call carrying the
// plan, with options that each name the mode it goes on in. A chosen mode is reported
// back as the agent's own, and the choice is said.
func (a *agent) plan(ctx context.Context, sid sdk.SessionId, say func(string)) (sdk.PromptResponse, error) {
	const plan = "# The plan\n\n1. Read the code\n2. Change it"
	a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: sid, Update: sdk.StartToolCall("p1", "Approve Plan",
		sdk.WithStartKind(sdk.ToolKindSwitchMode), sdk.WithStartRawInput(map[string]any{"plan": plan}),
		sdk.WithStartContent([]sdk.ToolCallContent{sdk.ToolContent(sdk.TextBlock(plan))}))})
	res, err := a.conn.RequestPermission(ctx, sdk.RequestPermissionRequest{
		SessionId: sid,
		ToolCall:  sdk.ToolCallUpdate{ToolCallId: "p1", Title: sdk.PatchSet("Approve Plan"), Kind: sdk.PatchSet(sdk.ToolKindSwitchMode), RawInput: rawJSON(map[string]any{"plan": plan})},
		Options: []sdk.PermissionOption{
			{OptionId: "default", Name: "Yes, manually approve edits", Kind: sdk.PermissionOptionKindAllowOnce},
			{OptionId: "auto", Name: "Yes, and use auto mode", Kind: sdk.PermissionOptionKindAllowAlways},
			{OptionId: "bypassPermissions", Name: "Yes, and bypass permissions", Kind: sdk.PermissionOptionKindAllowAlways},
			{OptionId: "plan", Name: "No, keep planning", Kind: sdk.PermissionOptionKindRejectOnce},
		},
	})
	chosen := "cancelled"
	if err == nil && res.Outcome.Selected != nil {
		chosen = string(res.Outcome.Selected.OptionId)
	}
	say("chose: " + chosen)
	if chosen != "plan" && chosen != "cancelled" {
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: sid, Update: sdk.SessionUpdate{CurrentModeUpdate: &sdk.SessionCurrentModeUpdate{CurrentModeId: sdk.SessionModeId(chosen)}}})
	}
	return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
}

// ask asks the user a question as Claude Code's adapter does: a tool call carrying the
// questions, unless call is false, then a form for them. It says the answer, or that it
// could not ask.
func (a *agent) ask(ctx context.Context, sid sdk.SessionId, call bool, say func(string)) (sdk.PromptResponse, error) {
	if !a.forms {
		say("forms: not offered")
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	if call {
		questions := []any{map[string]any{"question": "Which order?", "header": "Order", "multiSelect": false,
			"options": []any{map[string]any{"label": "All at once", "description": "Paste all first"}, map[string]any{"label": "One by one"}}}}
		a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: sid, Update: sdk.StartToolCall("q1", "Asking for your input",
			sdk.WithStartKind(sdk.ToolKindOther), sdk.WithStartRawInput(map[string]any{"questions": questions}))})
	}
	req := sdk.CreateElicitationRequest{Form: &sdk.CreateElicitationForm{Message: "Which order?", Session: &sdk.ElicitationSessionScope{SessionId: sid}, RequestedSchema: sdk.ElicitationSchema{Properties: map[string]sdk.ElicitationPropertySchema{
		"question_0": {String: &sdk.ElicitationPropertySchemaString{Title: sdk.Ptr("Order"), OneOf: []sdk.EnumOption{
			{Const: "All at once", Title: "All at once", Description: sdk.Ptr("Paste all first")}, {Const: "One by one", Title: "One by one"}}}},
		"question_0_custom": {String: &sdk.ElicitationPropertySchemaString{Title: sdk.Ptr("Other")}},
	}}}}
	res, err := a.conn.CreateElicitation(ctx, req)
	switch {
	case err != nil:
		say("ask failed: " + err.Error())
	case res.Accept != nil:
		b, _ := json.Marshal(res.Accept.Content)
		say("answer: " + string(b))
	case res.Decline != nil:
		say("answer: declined")
	default:
		say("answer: cancelled")
	}
	return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
}

// number is a line, limit or byte limit from a prompt; "-" is none.
func number(s string) *int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// rawJSON is v as a call's raw input.
func rawJSON(v any) sdk.Patch[json.RawMessage] {
	b, _ := json.Marshal(v)
	return sdk.PatchSet(json.RawMessage(b))
}

// read reads a file through the client with the line and limit given, and says what
// came back.
func (a *agent) read(ctx context.Context, sid sdk.SessionId, args []string, say func(string)) (sdk.PromptResponse, error) {
	for len(args) < 3 {
		args = append(args, "-")
	}
	path := args[0]
	if !filepath.IsAbs(path) {
		cwd, _ := os.Getwd()
		path = filepath.Join(cwd, path)
	}
	res, err := a.conn.ReadTextFile(ctx, sdk.ReadTextFileRequest{SessionId: sid, Path: path, Line: number(args[1]), Limit: number(args[2])})
	if err != nil {
		say("read failed: " + err.Error())
	} else {
		say("read: " + res.Content)
	}
	return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
}

// run runs "RUN <outputByteLimit> <command>" through a client terminal and says how
// much output came back.
func (a *agent) run(ctx context.Context, sid sdk.SessionId, text string, say func(string)) (sdk.PromptResponse, error) {
	f := strings.SplitN(text, " ", 3)
	t, err := a.conn.CreateTerminal(ctx, sdk.CreateTerminalRequest{SessionId: sid, Command: "sh", Args: []string{"-c", f[2]}, OutputByteLimit: number(f[1])})
	if err != nil {
		say("terminal failed: " + err.Error())
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	a.conn.WaitForTerminalExit(ctx, sdk.WaitForTerminalExitRequest{SessionId: sid, TerminalId: t.TerminalId})
	out, err := a.conn.TerminalOutput(ctx, sdk.TerminalOutputRequest{SessionId: sid, TerminalId: t.TerminalId})
	if err != nil {
		say("output failed: " + err.Error())
	} else {
		say(fmt.Sprintf("output: %d bytes, truncated %t", len(out.Output), out.Truncated))
	}
	return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
}

// exec runs argv through a client terminal, ending it once it has printed something when
// kill is set, and says how terminal/wait_for_exit and terminal/output say it ended, as
// they came, and what it printed.
func (a *agent) exec(ctx context.Context, sid sdk.SessionId, argv []string, kill bool, say func(string)) (sdk.PromptResponse, error) {
	end := sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}
	t, err := a.conn.CreateTerminal(ctx, sdk.CreateTerminalRequest{SessionId: sid, Command: argv[0], Args: argv[1:]})
	if err != nil {
		say("terminal failed: " + err.Error())
		return end, nil
	}
	if kill {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if out, err := a.conn.TerminalOutput(ctx, sdk.TerminalOutputRequest{SessionId: sid, TerminalId: t.TerminalId}); err != nil || out.Output != "" {
				break
			}
		}
		a.conn.KillTerminal(ctx, sdk.KillTerminalRequest{SessionId: sid, TerminalId: t.TerminalId})
	}
	ended, err := a.conn.WaitForTerminalExit(ctx, sdk.WaitForTerminalExitRequest{SessionId: sid, TerminalId: t.TerminalId})
	if err != nil {
		say("wait failed: " + err.Error())
		return end, nil
	}
	out, err := a.conn.TerminalOutput(ctx, sdk.TerminalOutputRequest{SessionId: sid, TerminalId: t.TerminalId})
	if err != nil {
		say("output failed: " + err.Error())
		return end, nil
	}
	waited, _ := json.Marshal(ended)
	read, _ := json.Marshal(out.ExitStatus)
	say(fmt.Sprintf("ended %s %s: %s", waited, read, out.Output))
	return end, nil
}

// watch runs "WATCH <command>": it polls the terminal until it has output, says that
// output and whether the command had ended by then, and waits for the command to end,
// as an agent watching a dev server or a test watch does.
func (a *agent) watch(ctx context.Context, sid sdk.SessionId, command string, say func(string)) (sdk.PromptResponse, error) {
	t, err := a.conn.CreateTerminal(ctx, sdk.CreateTerminalRequest{SessionId: sid, Command: "sh", Args: []string{"-c", command}})
	if err != nil {
		say("terminal failed: " + err.Error())
		return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		out, err := a.conn.TerminalOutput(ctx, sdk.TerminalOutputRequest{SessionId: sid, TerminalId: t.TerminalId})
		if err != nil {
			say("output failed: " + err.Error())
			break
		}
		if out.Output != "" || out.ExitStatus != nil {
			say(fmt.Sprintf("output: %s, ended %t", strings.TrimSpace(out.Output), out.ExitStatus != nil))
			break
		}
	}
	a.conn.WaitForTerminalExit(ctx, sdk.WaitForTerminalExitRequest{SessionId: sid, TerminalId: t.TerminalId})
	say("ended")
	return sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}, nil
}
