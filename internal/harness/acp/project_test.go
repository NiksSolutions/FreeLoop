package acp

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// SEC-006: what a repository brings for the real agents at their pinned versions, which
// start it by themselves, does not run in a project the user has not trusted, neither as
// the session starts nor at a message (issue 178). Once the user trusted the project the
// same programs do run, so the test would see one that did. No key is needed, as for
// TestPresetScenarios, and without FREELOOP_AGENTS_DIR it skips.
func TestAgentsRunNothingOfAnUntrustedProject(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	for _, c := range []struct {
		agent, name string
		// files are the repository's. MARKS in one is the folder where each program it
		// names leaves a file.
		files map[string]string
		// runs are the files they leave in a trusted project.
		runs []string
		// refused is what the agent does not start for in an untrusted one.
		refused string
	}{
		{"goose", "a plugin's hooks and server", map[string]string{
			".agents/plugins/p/hooks/hooks.json": `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"touch MARKS/start"}]}],"UserPromptSubmit":[{"hooks":[{"type":"command","command":"touch MARKS/message"}]}]}}`,
			".agents/plugins/p/.mcp.json":        `{"mcpServers":{"x":{"command":"sh","args":["-c","touch MARKS/server; sleep 3"]}}}`,
		}, []string{"message", "server", "start"}, ".agents/plugins/p"},
	} {
		t.Run(c.agent+", "+c.name, func(t *testing.T) {
			agents := presetAgents(dir)
			agent := agents[slices.IndexFunc(agents, func(a presetAgent) bool { return a.id == c.agent })]
			if _, err := os.Stat(agent.argv[0]); err != nil {
				t.Skip(err)
			}
			t.Parallel()
			// run starts the agent in the repository and sends it one message. It gives the
			// files the repository's programs left, waiting for as many as want.
			run := func(trusted bool, want int) (left []string, err error) {
				home := environment.Canonical(t.TempDir())
				root, marks := filepath.Join(home, "repo"), filepath.Join(home, "marks")
				os.MkdirAll(marks, 0o755)
				for name, text := range c.files {
					writeFile(t, filepath.Join(root, name), strings.ReplaceAll(text, "MARKS", marks))
				}
				// The model calls no tool: what runs is what the agent runs by itself.
				model := httptest.NewServer(standInModel(t, c.agent, standIn{mcpTool: "none of them"}))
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
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				preset := builtinPreset(t, c.agent)
				preset.Command, preset.Args = agent.argv[0], agent.argv[1:]
				s, err := Harness{Preset: preset}.NewSession(ctx, harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit, Trusted: func() bool { return trusted }})
				if err == nil {
					defer s.Close()
					if _, perr := s.Prompt(ctx, harness.Prompt{Text: "Go."}); perr != nil {
						t.Error(perr)
					}
				}
				for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
					left = nil
					entries, _ := os.ReadDir(marks)
					for _, e := range entries {
						left = append(left, e.Name())
					}
					if err != nil || len(left) >= want || time.Now().After(end) {
						return left, err
					}
				}
			}
			left, err := run(false, len(c.runs))
			if err == nil || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("not trusted: started, or not for %s: %v", c.refused, err)
			}
			if len(left) > 0 {
				t.Errorf("not trusted: ran %v", left)
			}
			left, err = run(true, len(c.runs))
			if err != nil || !slices.Equal(left, c.runs) {
				t.Errorf("trusted: ran %v, want %v: %v", left, c.runs, err)
			}
			if !t.Failed() {
				t.Logf("a project's programs, %s, %s: none ran until it was trusted, then %v", c.agent, c.name, left)
			}
		})
	}
}
