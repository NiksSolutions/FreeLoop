package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// boxed is an environment that says it is a container, and can start an agent as one can.
type boxed struct{ *environment.Local }

func (boxed) Kind() environment.Kind { return environment.KindDocker }

// SEC-015, issue 182: an agent is started with the files its preset has for it, or not at
// all. Gemini CLI goes on without a word when it cannot read the rules it is given, and then
// runs unasked what its own settings allow.
func TestAnAgentIsStartedWithItsFilesOrNotAtAll(t *testing.T) {
	exe, _ := os.Executable()
	files := map[string]string{"rules.toml": "ask"}
	for _, c := range []struct {
		name string
		// folder is where the files are, from the test's own folder, and made whether they are there.
		folder  string
		made    bool
		boxed   bool
		files   map[string]string
		args    []string
		says    string
		refused string
	}{
		{name: "in their folder", folder: "agent files", made: true, files: files, args: []string{"--x", "--rules={files}/rules.toml", "{files}"}, says: "arguments: --x|--rules=HOME/agent files/rules.toml|HOME/agent files"},
		{name: "in a container", folder: "agent files", made: true, boxed: true, files: files, args: []string{"--rules={files}/rules.toml"}, says: "arguments: --rules=HOME/agent files/rules.toml"},
		{name: "a preset without files", args: []string{"--rules={files}"}, says: "arguments: --rules={files}"},
		// Gemini CLI takes a comma for the end of a path.
		{name: "in a folder with a comma", folder: "a,b", made: true, files: files, args: []string{"--rules={files}/rules.toml"}, refused: "HOME/a,b"},
		{name: "in no folder", files: files, args: []string{"--rules={files}/rules.toml"}, refused: "Reference"},
		// The container was made before the app had files for the agent.
		{name: "in a container without them", folder: "agent files", boxed: true, files: files, args: []string{"--rules={files}/rules.toml"}, refused: "container"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := environment.Canonical(t.TempDir())
			root := filepath.Join(home, "repo")
			os.MkdirAll(root, 0o755)
			fill := func(text string) string { return strings.ReplaceAll(text, "HOME", filepath.ToSlash(home)) }
			folder := ""
			if c.folder != "" {
				folder = filepath.ToSlash(filepath.Join(home, c.folder))
			}
			if c.made {
				writeFile(t, filepath.Join(folder, "rules.toml"), "ask")
			}
			policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
			local, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Env: map[string]string{"HOME": home}})
			if err != nil {
				t.Fatal(err)
			}
			var env environment.Environment = local
			if c.boxed {
				env = boxed{local}
			}
			rec := &recorder{}
			broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
			h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Args: c.args, Files: c.files, Env: map[string]string{acptest.EnvVar: "1"}}, FilesDir: folder}
			s, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit})
			if c.refused != "" {
				if err == nil {
					s.Close()
				}
				if err == nil || !strings.Contains(err.Error(), fill(c.refused)) || !strings.Contains(err.Error(), "Reference") {
					t.Errorf("want a refusal that names %s, got %v", fill(c.refused), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			prompt(t, s, "arguments")
			if got := said(rec); !strings.Contains(got, fill(c.says)) {
				t.Errorf("the agent said %q, want %q in it", got, fill(c.says))
			}
		})
	}
}
