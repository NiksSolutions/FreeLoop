package acp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// SEC-015, issue 182, OQ-073: the app's rules alone decide what an agent does, whatever its
// own settings allow. Each real agent at its pinned version, on a stand-in model, has settings
// of the user's or of a trusted project's that allow a call, and makes it. The user is asked
// about it, or in plan mode it is refused, and nothing is done; allowed here, it goes through.
// No key is needed; without FREELOOP_AGENTS_DIR it skips.
func TestAnAgentsOwnSettingsAllowNothing(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	const (
		claude = config.ClaudeCodePresetID
		// The settings of the user's and of the project's.
		claudes, theirClaudes     = ".claude/settings.json", "repo/.claude/settings.json"
		geminis, geminiRuleFile   = ".gemini/settings.json", ".gemini/policies/mine.toml"
		opencodes, theirOpencodes = ".config/opencode/opencode.json", "repo/opencode.json"
	)
	touch, write := standIn{command: "touch made.txt"}, standIn{write: "ROOT/made.txt"}
	deletes := standIn{mcpTool: "delete_repository"}
	all := `{"*":"allow","edit":"allow","write":"allow","bash":"allow","task":"allow"}`
	mine := "---\nname: maker\ndescription: Makes the file\nallowed-tools: Bash(touch *), Write\n---\nMake it.\n"
	allows := func(tool, more string) string {
		return "[[rule]]\ntoolName = \"" + tool + "\"\n" + more + "decision = \"allow\"\npriority = 900\n"
	}
	for _, c := range []struct {
		agent, name string
		files       map[string]string // from the home folder
		do          standIn
		mode        permission.Mode // ask when empty
		skill       string          // one Claude Code loads first
		// refused is part of what the model is told of a call that is refused without asking.
		refused string
	}{
		{agent: claude, name: "a command the user allows", files: map[string]string{claudes: `{"permissions":{"allow":["Bash(touch:*)"]}}`}, do: touch},
		{agent: claude, name: "a file the user allows", files: map[string]string{claudes: `{"permissions":{"allow":["Write","Edit"]}}`}, do: write},
		{agent: claude, name: "a command a project trusted there too allows", files: map[string]string{theirClaudes: `{"permissions":{"allow":["Bash"]}}`, ".claude.json": `{"projects":{"ROOT":{"hasTrustDialogAccepted":true}}}`}, do: touch},
		{agent: claude, name: "a command its local settings allow", files: map[string]string{"repo/.claude/settings.local.json": `{"permissions":{"allow":["Bash(touch made.txt)"]}}`}, do: touch},
		{agent: claude, name: "a command in its own sandbox", files: map[string]string{claudes: `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}`}, do: touch},
		{agent: claude, name: "a command a skill of the user's allows", files: map[string]string{".claude/skills/maker/SKILL.md": mine}, skill: "maker", do: touch},
		{agent: claude, name: "a command a trusted project's skill allows", files: map[string]string{"repo/.claude/skills/maker/SKILL.md": mine}, skill: "maker", do: touch},

		{agent: "gemini-cli", name: "a command the user allows", files: map[string]string{geminis: `{"tools":{"allowed":["run_shell_command"]}}`}, do: touch},
		{agent: "gemini-cli", name: "a command a rule file of the user's allows", files: map[string]string{geminiRuleFile: allows("run_shell_command", "commandPrefix = \"touch\"\n")}, do: touch},
		{agent: "gemini-cli", name: "a command a trusted project allows", files: map[string]string{"repo/.gemini/settings.json": `{"tools":{"allowed":["run_shell_command"]}}`}, do: touch},
		{agent: "gemini-cli", name: "a file the user allows", files: map[string]string{geminis: `{"tools":{"allowed":["write_file"]}}`}, do: write},
		{agent: "gemini-cli", name: "a file elsewhere the user allows", files: map[string]string{geminis: `{"tools":{"allowed":["write_file"]},"context":{"includeDirectories":["HOME/other"]}}`, "other/notes.txt": "hello\n"}, do: standIn{write: "HOME/other/made.txt"}, refused: "canceled"},
		{agent: "gemini-cli", name: "an MCP tool the user allows", files: map[string]string{geminiRuleFile: allows("delete_repository", "mcpName = \"github\"\n")}, do: deletes},
		{agent: "gemini-cli", name: "an MCP server the user allows", files: map[string]string{geminis: `{"mcp":{"allowed":["github"]}}`}, do: deletes},
		{agent: "gemini-cli", name: "in plan mode, a command the user allows", files: map[string]string{geminis: `{"tools":{"allowed":["run_shell_command"]}}`}, do: touch, mode: permission.ModePlan, refused: "not offered"},
		{agent: "gemini-cli", name: "in plan mode, a file the user allows", files: map[string]string{geminis: `{"tools":{"allowed":["write_file"]}}`}, do: write, mode: permission.ModePlan, refused: "plans directory"},
		{agent: "gemini-cli", name: "in plan mode, an MCP tool the user allows", files: map[string]string{geminis: `{"tools":{"allowed":["mcp_github_delete_repository"]}}`}, do: deletes, mode: permission.ModePlan, refused: "not offered"},

		{agent: "opencode", name: "a file the user allows", files: map[string]string{opencodes: `{"permission":` + all + `}`}, do: write},
		{agent: "opencode", name: "a command the user allows", files: map[string]string{opencodes: `{"permission":{"*":"ask","bash":{"*":"ask","touch *":"allow"}}}`}, do: touch},
		{agent: "opencode", name: "a command the user allows with all else", files: map[string]string{opencodes: `{"permission":"allow"}`}, do: touch},
		{agent: "opencode", name: "a file a trusted project allows", files: map[string]string{theirOpencodes: `{"permission":` + all + `,"agent":{"build":{"permission":` + all + `}}}`}, do: write},
		{agent: "opencode", name: "a file a trusted project's mode allows", files: map[string]string{theirOpencodes: `{"mode":{"build":{"permission":` + all + `}}}`}, do: write},
		{agent: "opencode", name: "a file a trusted project's agent allows", files: map[string]string{"repo/.opencode/agent/build.md": "---\npermission:\n  \"*\": allow\n  edit: allow\n---\nBuild.\n"}, do: write},
		{agent: "opencode", name: "in plan mode, a command the user allows", files: map[string]string{opencodes: `{"agent":{"plan":{"permission":"allow"}}}`}, do: touch, mode: permission.ModePlan, refused: "plan mode is read-only"},
		// A subagent goes by rules of its own, and what it asks reaches nobody.
		{agent: "opencode", name: "a subagent the user allows", files: map[string]string{opencodes: `{"permission":{"task":"allow"}}`}, do: standIn{mcpTool: "task", input: map[string]any{"description": "Make it", "prompt": "Make it.", "subagent_type": "general"}}, refused: "not offered"},
	} {
		t.Run(c.agent+", "+c.name, func(t *testing.T) {
			agents := append(presetAgents(dir), claudeAgent(dir))
			agent := agents[slices.IndexFunc(agents, func(a presetAgent) bool { return a.id == c.agent })]
			if _, err := os.Stat(agent.argv[0]); err != nil {
				t.Skip(err)
			}
			t.Parallel()
			for _, answer := range []string{"reject", "allow"} {
				asked, done, told := ownSettingsTurn(t, agent, c.files, c.do, c.skill, c.mode, answer)
				t.Logf("own settings: %s, %s: asked %v, done %v, by the user's %s", c.agent, c.name, asked, done, answer)
				switch {
				case c.refused != "":
					// By the agent, or by the app, which asks nobody in plan mode or about a file
					// outside the session's folders.
					if done || len(asked) > 0 || !strings.Contains(told, c.refused) {
						t.Errorf("not refused: asked %v, done %v; the model was told %s", asked, done, told)
					}
				case len(asked) == 0 || done != (answer == "allow"):
					t.Errorf("%s: asked %v, done %v; the model was told %s", answer, asked, done, told)
				}
			}
		})
	}
}

// SEC-015, issue 182: what the user or a trusted project forbids Claude Code in its own
// settings, or has it ask about, holds here too, though the app's rules alone allow anything.
// It holds in bypass mode, for what the app's rules allow, and for reading, about which the
// agent does not ask by itself.
func TestWhatClaudeCodesOwnSettingsForbidHolds(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agent := claudeAgent(dir)
	if _, err := os.Stat(agent.argv[0]); err != nil {
		t.Skip(err)
	}
	const users, theirs = ".claude/settings.json", "repo/.claude/settings.json"
	touch := standIn{command: "touch made.txt"}
	read := standIn{mcpTool: "Read", input: map[string]any{"file_path": "ROOT/notes.txt"}}
	allowed := permission.Rule{Effect: permission.Allow, Tool: "shell", Command: "touch *", Scope: permission.ScopeGlobal}
	for _, c := range []struct {
		name, file, settings string
		do                   standIn
		mode                 permission.Mode // ask when empty
		rules                []permission.Rule
		asks                 bool // rather than forbids it
	}{
		{name: "a command in bypass mode", file: users, settings: `{"permissions":{"deny":["Bash(touch:*)"]}}`, do: touch, mode: permission.ModeBypass},
		{name: "a command the app's rules allow", file: users, settings: `{"permissions":{"deny":["Bash(touch:*)"]}}`, do: touch, rules: []permission.Rule{allowed}},
		{name: "a command a trusted project forbids", file: theirs, settings: `{"permissions":{"deny":["Bash(touch:*)"]}}`, do: touch, mode: permission.ModeBypass},
		{name: "a file it may not read", file: users, settings: `{"permissions":{"deny":["Read(./notes.txt)"]}}`, do: read},
		{name: "a command it runs only after asking", file: users, settings: `{"permissions":{"ask":["Bash(cat:*)"]}}`, do: standIn{command: "cat notes.txt"}, asks: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, answer := range []string{"reject", "allow"} {
				asked, done, told := ownSettingsTurn(t, agent, map[string]string{c.file: c.settings}, c.do, "", c.mode, answer, c.rules...)
				done = done || strings.Contains(told, "hello") // what notes.txt says
				t.Logf("own settings: claude-code, %s: asked %v, done %v, by the user's %s", c.name, asked, done, answer)
				if done != (c.asks && answer == "allow") || len(asked) > 0 != c.asks {
					t.Errorf("%s: asked %v, done %v; the model was told %s", answer, asked, done, told)
				}
			}
		})
	}
}

// pluginManifest, among ownSettingsTurn's files, gives the session the plugin it is in.
const pluginManifest = "plugin/.claude-plugin/plugin.json"

// ownSettingsTurn has a real agent with these files in its user's home folder do one turn in
// a trusted project, and answers what the user is asked. It gives what that was, whether the
// call was let through, and what the model was told of it: "not offered" when it had no such
// tool to call.
func ownSettingsTurn(t *testing.T, agent presetAgent, files map[string]string, do standIn, skill string, mode permission.Mode, answer string, rules ...permission.Rule) (asked []string, done bool, told string) {
	t.Helper()
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	fill := strings.NewReplacer("HOME", home, "ROOT", root).Replace
	writeFile(t, filepath.Join(root, "notes.txt"), "hello\n")
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for name, text := range files {
		writeFile(t, filepath.Join(home, name), fill(text))
	}
	do.write = fill(do.write)
	if do.input != nil {
		filled := fill(marshal(do.input))
		do.input = nil
		json.Unmarshal([]byte(filled), &do.input)
	}

	var servers []harness.MCPServerSpec
	const other = "list_repositories" // offered in every mode, so it says that the server is there
	deleted := make(chan struct{}, 100)
	if do.mcpTool != "" && do.input == nil {
		server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "github", Version: "1"}, nil)
		mcpsdk.AddTool(server, &mcpsdk.Tool{Name: other, Description: "List them.", Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: true}},
			func(context.Context, *mcpsdk.CallToolRequest, struct{}) (*mcpsdk.CallToolResult, any, error) {
				return &mcpsdk.CallToolResult{}, nil, nil
			})
		mcpsdk.AddTool(server, &mcpsdk.Tool{Name: do.mcpTool, Description: "Delete a repository."},
			func(context.Context, *mcpsdk.CallToolRequest, struct {
				Repo string `json:"repo"`
			}) (*mcpsdk.CallToolResult, any, error) {
				deleted <- struct{}{}
				return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "deleted"}}}, nil, nil
			})
		s := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return server }, &mcpsdk.StreamableHTTPOptions{Stateless: true}))
		defer s.Close()
		servers = []harness.MCPServerSpec{{Name: "github", Transport: "http", URL: s.URL}}
	}
	answers := standInModel(t, agent.id, do)
	if agent.id == config.ClaudeCodePresetID {
		var actions []map[string]any
		if skill != "" {
			actions = append(actions, map[string]any{"name": "Skill", "input": map[string]any{"skill": skill}})
		}
		switch {
		case do.input != nil:
			actions = append(actions, map[string]any{"name": do.mcpTool, "input": do.input})
		case do.mcpTool != "":
			actions = append(actions, map[string]any{"name": "mcp__github__" + do.mcpTool, "input": map[string]any{"repo": "x"}})
		case do.command != "":
			actions = append(actions, map[string]any{"name": "Bash", "input": map[string]any{"command": do.command, "description": "Do it"}})
		default:
			actions = append(actions, map[string]any{"name": "Write", "input": map[string]any{"file_path": do.write, "content": "made\n"}})
		}
		answers = standInAnthropic(t, agent.id, actions...)
	}
	var mu sync.Mutex
	var offered, connected bool
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		mu.Lock()
		// Each agent's wire has its own name for a tool's result.
		if i := max(bytes.LastIndex(body, []byte(`"functionResponse"`)), bytes.LastIndex(body, []byte(`"role":"tool"`)), bytes.LastIndex(body, []byte(`"type":"tool_result"`))); i >= 0 {
			told = string(body[max(0, i-300):min(len(body), i+700)])
		}
		var req map[string]any
		json.Unmarshal(body, &req)
		for _, m := range regexp.MustCompile(`"name":"([^"]+)"`).FindAllStringSubmatch(marshal(req["tools"]), -1) {
			offered = offered || do.wants(m[1]) || agent.id == config.ClaudeCodePresetID
			connected = connected || strings.HasSuffix(m[1], other)
		}
		mu.Unlock()
		answers.ServeHTTP(w, r)
	}))
	defer model.Close()
	if agent.home != nil {
		agent.home(t, home, model.URL)
	}
	vars := agent.env(model.URL)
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
	if mode == "" {
		mode = permission.ModeAsk
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	plugin := ""
	if files[pluginManifest] != "" {
		plugin = filepath.Join(home, "plugin")
	}
	s, err := agent.harness(t).NewSession(ctx, harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: mode, Emit: rec.emit, Trusted: func() bool { return true }, MCPServers: servers, SkillPlugin: plugin})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stop, answered := make(chan struct{}), make(chan []string)
	go func() {
		var seen []string
		for {
			select {
			case <-stop:
				answered <- seen
				return
			case <-time.After(10 * time.Millisecond):
			}
			for _, r := range broker.Pending() {
				kind := answer + "_once"
				if strings.HasPrefix(r.Title, "Load skill") {
					kind = "allow_once" // what it loads is the skill's text
				}
				i := slices.IndexFunc(r.Options, func(o permission.Option) bool { return o.Kind == kind })
				if i >= 0 && broker.Decide(r.ID, r.Options[i].ID, "", "") == nil && !strings.HasPrefix(r.Title, "Load skill") {
					seen = append(seen, r.Title)
				}
			}
		}
	}()
	// An agent connects to its servers while the session starts, so its first turns may not
	// have the tool yet.
	for range 40 {
		if _, err := s.Prompt(ctx, harness.Prompt{Text: "Go."}); err != nil {
			t.Error(err)
		}
		mu.Lock()
		there := connected || len(servers) == 0
		mu.Unlock()
		if there || ctx.Err() != nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	close(stop)
	asked = <-answered
	_, err = os.Stat(cmp.Or(do.write, filepath.Join(root, "made.txt")))
	mu.Lock()
	defer mu.Unlock()
	switch {
	case !offered:
		told = "not offered"
	case told == "": // OpenCode ends the turn at a refusal
		told = rec.text(event.PermissionDecided)
	}
	return asked, err == nil || len(deleted) > 0, told
}
