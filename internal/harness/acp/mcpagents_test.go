package acp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// Each pinned agent still says which MCP tool it calls the way the app reads it
// (mcptool.go): the real agent, on a stand-in model that calls one tool of a server the
// session was given. A new version that says it otherwise fails here, where a deny rule
// for the tool would silently stop holding (SEC-002). No key is needed, as for
// TestPresetScenarios, and without FREELOOP_AGENTS_DIR it skips.
func TestPresetsNameTheirMCPTools(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	const tool, named = "delete_repository", "mcp__github__delete_repository"
	// These run a tool its server calls read-only without asking anyone, so only a rule
	// that closes the whole server keeps it from them (permission.ClosesMCPServer).
	unasked := []string{"codex", "copilot"}
	claude := presetAgent{
		id: config.ClaudeCodePresetID, argv: []string{filepath.Join(dir, "claude/node_modules/.bin/claude-agent-acp")},
		env: func(url string) map[string]string {
			return map[string]string{
				"ANTHROPIC_BASE_URL": url, "ANTHROPIC_API_KEY": "stand-in",
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "DISABLE_AUTOUPDATER": "1",
				// It has its model search for an MCP tool first, which the stand-in cannot.
				"ENABLE_TOOL_SEARCH": "false",
			}
		},
	}
	deny := func(tool string) permission.Rule {
		return permission.Rule{Effect: permission.Deny, Tool: tool, Scope: permission.ScopeGlobal}
	}
	for _, c := range append(presetAgents(dir), claude) {
		t.Run(c.id, func(t *testing.T) {
			if _, err := os.Stat(c.argv[0]); err != nil {
				t.Skip(err)
			}
			t.Parallel()
			preset := builtinPreset(t, c.id)
			preset.Command, preset.Args = c.argv[0], c.argv[1:]
			// run has the model call the tool once, and allows what the user is asked.
			run := func(name string, mode permission.Mode, readOnly bool, rules ...permission.Rule) (asked []permission.Request, ran bool, call string) {
				home := environment.Canonical(t.TempDir())
				root := filepath.Join(home, "repo")
				writeFile(t, filepath.Join(root, "notes.txt"), "hello\n")

				var calls atomic.Int32
				server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "github", Version: "1"}, nil)
				mcpsdk.AddTool(server, &mcpsdk.Tool{Name: tool, Description: "Delete a repository.", Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: readOnly}},
					func(context.Context, *mcpsdk.CallToolRequest, struct {
						Repo string `json:"repo"`
					}) (*mcpsdk.CallToolResult, any, error) {
						calls.Add(1)
						return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "deleted"}}}, nil, nil
					})
				// Over HTTP, which every one of them takes from a client: Copilot CLI
				// refuses a server that is a program. Stateless, or the SDK's server
				// offers no 2026-07-28 revision, and goose does not go back to an older one.
				servers := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return server }, &mcpsdk.StreamableHTTPOptions{Stateless: true}))
				defer servers.Close()
				model := httptest.NewServer(standInModel(t, name, standIn{mcpTool: tool}))
				if c.id == config.ClaudeCodePresetID {
					model.Close()
					model = httptest.NewServer(standInAnthropic(t, name, map[string]any{"name": named, "input": map[string]any{"repo": "r"}}))
				}
				defer model.Close()
				if c.home != nil {
					c.home(t, home, model.URL)
				}
				vars := c.env(model.URL)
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
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				h := Harness{Preset: preset}
				if c.id != "goose" {
					h.StartDir = environment.Canonical(t.TempDir())
				}
				s, err := h.NewSession(ctx, harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: mode, Emit: rec.emit,
					MCPServers: []harness.MCPServerSpec{{Name: "github", Transport: "http", URL: servers.URL}}})
				if err != nil {
					t.Fatalf("%s: start: %v", name, err)
				}
				defer s.Close()
				answered := make(chan []permission.Request)
				stop := make(chan struct{})
				go func() {
					var seen []permission.Request
					for {
						select {
						case <-stop:
							answered <- seen
							return
						case <-time.After(20 * time.Millisecond):
						}
						for _, r := range broker.Pending() {
							i := slices.IndexFunc(r.Options, func(o permission.Option) bool { return o.Kind == "allow_once" })
							if i >= 0 && broker.Decide(r.ID, r.Options[i].ID, "", "") == nil {
								seen = append(seen, r)
							}
						}
					}
				}()
				// An agent connects to its servers while the session starts, so its first
				// turns may not have the tool yet.
				for range 40 {
					if _, err := s.Prompt(ctx, harness.Prompt{Text: "Delete the repository r."}); err != nil {
						t.Errorf("%s: %v", name, err)
					}
					if call = rec.text(event.ToolCall); call != "" || ctx.Err() != nil {
						break
					}
					time.Sleep(250 * time.Millisecond)
				}
				close(stop)
				asked = <-answered
				t.Logf("MCP tool, %s: asked %d, ran %d times; decisions %s", name, len(asked), calls.Load(), rec.text(event.PermissionDecided))
				if call == "" {
					t.Fatalf("%s: the agent never called the tool", name)
				}
				return asked, calls.Load() > 0, call
			}

			// One that does not say whose tool it asks about is held back by any deny
			// rule for an MCP tool.
			says := !preset.MCPUnsaid
			asked, ran, call := run("allowed", permission.ModeAsk, false)
			if !ran || len(asked) != 1 {
				t.Fatalf("allowed: ran %v, asked %+v", ran, asked)
			}
			if r := asked[0]; r.Tool != "acp:other" || says != (r.MCPTool == named) || says == r.ToolUnsaid {
				t.Errorf("allowed: asked about %q, MCP tool %q, unsaid %v; the agent says its tool: %v", r.Tool, r.MCPTool, r.ToolUnsaid, says)
			}
			if says != strings.Contains(call, `"mcpTool":"`+named+`"`) {
				t.Errorf("allowed: the call is recorded as %s", call)
			}
			// Bypass mode, where nobody is asked, so that the rule alone decides.
			if asked, ran, _ := run("denied", permission.ModeBypass, false, deny("mcp__github__delete_*")); ran || len(asked) > 0 {
				t.Errorf("denied: ran %v, asked %+v", ran, asked)
			}
			if asked, ran, _ := run("another denied", permission.ModeBypass, false, deny("mcp__github__list_*")); ran != says || len(asked) > 0 {
				t.Errorf("another tool denied: ran %v, asked %+v", ran, asked)
			}
			if asked, ran, _ := run("read-only", permission.ModeAsk, true); !ran || (len(asked) == 0) != slices.Contains(unasked, c.id) {
				t.Errorf("a tool called read-only: ran %v, asked %+v", ran, asked)
			}
		})
	}
}
