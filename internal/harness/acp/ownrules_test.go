package acp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// loginShell is a shell whose startup files do what startup says, as a user's may print
// something and choose a folder for Claude Code.
func loginShell(t *testing.T, startup string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shell")
	writeFile(t, path, startup+"\nexec sh \"$@\"\n")
	return []string{"sh", path, "-c"}
}

// inRules is a folder as the rules of Claude Code spell it: C:\Users\me is /c/Users/me.
func inRules(folder string) string {
	if folder = filepath.ToSlash(folder); len(folder) > 1 && folder[1] == ':' {
		folder = "/" + strings.ToLower(folder[:1]) + folder[2:]
	}
	return folder
}

// SEC-015, issue 182: Claude Code is told that no allow rule of its own settings counts. That
// leaves out what they deny and have it ask about too, so the app passes that on, as Claude
// Code itself reads it: from the user's settings, and in a trusted project from the project's,
// the local ones beside them and those at the top of the main checkout.
func TestClaudeCodesOwnDenialsArePassedOn(t *testing.T) {
	const user, shared, local = "HOME/.claude/settings.json", "ROOT/.claude/settings.json", "ROOT/.claude/settings.local.json"
	rules := func(deny, ask string) string {
		return `{"permissions":{"allow":["Bash"],"deny":[` + deny + `],"ask":[` + ask + `]}}`
	}
	for _, c := range []struct {
		name string
		// files are what the settings hold; HOME and ROOT stand for the user's folder and the session's.
		files map[string]string
		// in is the session's folder from the repository's top, linked a worktree of HOME/main.
		in      string
		linked  bool
		trusted bool
		startup string            // what the shell's startup files do
		vars    map[string]string // the environment's variables
		preset  map[string]string // and the preset's
		deny    []string
		ask     []string
		refused string // what the refusal to start names, "" when it starts
	}{
		{name: "none"},
		{name: "the user's", files: map[string]string{user: rules(`"Bash(curl *)","Read(.env)"`, `"WebFetch"`)}, deny: []string{"Bash(curl *)", "Read(.env)"}, ask: []string{"WebFetch"}},
		{name: "a path from the user's folder", files: map[string]string{user: rules(`"Edit(/notes/**)","Edit(//etc/**)","Edit(~/x)","Bash(/usr/bin/curl *)","Read(/)"`, ``)},
			deny: []string{"Edit(/HOME/.claude/notes/**)", "Edit(//etc/**)", "Edit(~/x)", "Bash(/usr/bin/curl *)", "Read(/HOME/.claude/)"}},
		{name: "a trusted project's", trusted: true, files: map[string]string{user: rules(`"Bash(a)"`, ``), shared: rules(`"Edit(/b)"`, `"Bash(c)"`), local: rules(`"Bash(a)","Bash(d)"`, ``)},
			deny: []string{"Bash(a)", "Edit(/b)", "Bash(d)"}, ask: []string{"Bash(c)"}},
		{name: "a project's that is not trusted", files: map[string]string{user: rules(`"Bash(a)"`, ``), shared: rules(`"Bash(b)"`, ``), local: "{"}, deny: []string{"Bash(a)"}},
		{name: "in a linked worktree", linked: true, trusted: true, files: map[string]string{
			"HOME/main/.claude/settings.local.json": rules(`"Bash(main)"`, ``), "HOME/main/.claude/settings.json": rules(`"Bash(not read)"`, ``), local: rules(`"Bash(own)"`, ``)},
			deny: []string{"Bash(own)", "Bash(main)"}},
		{name: "in a folder of the repository", in: "a/b", trusted: true, files: map[string]string{
			"HOME/repo/.claude/settings.local.json": rules(`"Bash(top)"`, ``), "HOME/repo/.claude/settings.json": rules(`"Bash(not read)"`, ``), "HOME/repo/a/.claude/settings.local.json": rules(`"Bash(not read)"`, ``)},
			deny: []string{"Bash(top)"}},
		{name: "in a folder the startup files name", startup: `echo "Welcome back"; export CLAUDE_CONFIG_DIR="$HOME/work"`, files: map[string]string{user: rules(`"Bash(home)"`, ``), "HOME/work/settings.json": rules(`"Edit(/x)"`, ``)},
			deny: []string{"Edit(/HOME/work/x)"}},
		{name: "in a folder the environment names", vars: map[string]string{"CLAUDE_CONFIG_DIR": "HOME/work"}, files: map[string]string{"HOME/work/settings.json": rules(`"Bash(work)"`, ``)}, deny: []string{"Bash(work)"}},
		{name: "in a folder the preset names", preset: map[string]string{"CLAUDE_CONFIG_DIR": "HOME/second"}, startup: `export CLAUDE_CONFIG_DIR="$HOME/work"`,
			files: map[string]string{"HOME/work/settings.json": rules(`"Bash(work)"`, ``), "HOME/second/settings.json": rules(`"Bash(second)"`, ``)}, deny: []string{"Bash(second)"}},
		// As the agent reads it: the last of a name, a byte order mark passed over, and an
		// entry that is no text.
		{name: "with a byte order mark", files: map[string]string{user: "\ufeff" + rules(`"Bash(a)"`, ``)}, deny: []string{"Bash(a)"}},
		{name: "with a name twice", files: map[string]string{user: `{"permissions":{"deny":["Bash(first)"]},"Permissions":{"deny":["Bash(other)"]},"permissions":{"deny":["Bash(last)"]}}`}, deny: []string{"Bash(last)"}},
		{name: "with an entry that is no rule", files: map[string]string{user: rules(`"Bash(a)",1,null,"Bash(b)"`, ``)}, deny: []string{"Bash(a)", "Bash(b)"}},
		{name: "empty", files: map[string]string{user: " \n"}},
		{name: "with nothing in it", files: map[string]string{user: `{"permissions":null}`}},
		// A denial is not lost in silence.
		{name: "with a comment", files: map[string]string{user: "{\n  // mine\n  \"permissions\": {}\n}"}, refused: "HOME/.claude/settings.json"},
		{name: "with rules that are no list", files: map[string]string{user: `{"permissions":{"deny":"Bash"}}`}, refused: "HOME/.claude/settings.json"},
		{name: "in a folder's place", files: map[string]string{user + "/x": ""}, refused: "HOME/.claude/settings.json"},
		{name: "a trusted project's that is broken", trusted: true, files: map[string]string{local: "{"}, refused: ".claude/settings.local.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := environment.Canonical(t.TempDir())
			git := func(dir string, args ...string) {
				t.Helper()
				if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			root := filepath.Join(home, "repo")
			if c.linked {
				os.MkdirAll(filepath.Join(home, "main"), 0o755)
				git(filepath.Join(home, "main"), "init", "-q")
				git(filepath.Join(home, "main"), "commit", "-q", "--allow-empty", "-m", "start")
				git(filepath.Join(home, "main"), "worktree", "add", "-q", root)
			} else {
				os.MkdirAll(root, 0o755)
				git(root, "init", "-q")
			}
			root = filepath.Join(root, filepath.FromSlash(c.in))
			os.MkdirAll(root, 0o755)
			fill := strings.NewReplacer("HOME", home, "ROOT", root).Replace
			filled := func(m map[string]string) map[string]string {
				out := map[string]string{}
				for k, v := range m {
					out[k] = fill(v)
				}
				return out
			}
			for name, text := range c.files {
				writeFile(t, fill(name), text)
			}
			vars := filled(c.vars)
			vars["HOME"] = home
			env, err := environment.NewLocal(environment.LocalOptions{Root: root, Env: vars, Shell: loginShell(t, c.startup), Guard: permission.NewPolicy(home, filepath.Join(home, "appdata")).Guard(root)})
			if err != nil {
				t.Fatal(err)
			}
			s := &session{env: env, preset: config.HarnessPreset{Name: "Claude Code", Env: filled(c.preset), Skills: config.SkillsClaudePlugin}, p: harness.Params{Trusted: func() bool { return c.trusted }}}
			err = s.readOwnRules(context.Background())()
			if c.refused != "" {
				if err == nil || !strings.Contains(err.Error(), filepath.ToSlash(fill(c.refused))) || !strings.Contains(err.Error(), "Claude Code") {
					t.Errorf("want a refusal that names %s, got %v", fill(c.refused), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(s.sessionMeta())
			var got struct {
				ClaudeCode struct {
					Options struct {
						ManagedSettings map[string]any `json:"managedSettings"`
					} `json:"options"`
				} `json:"claudeCode"`
			}
			json.Unmarshal(b, &got)
			want := map[string]any{"allowManagedPermissionRulesOnly": true, "sandbox": map[string]any{"autoAllowBashIfSandboxed": false}}
			lists := map[string]any{}
			for name, rules := range map[string][]string{"deny": c.deny, "ask": c.ask} {
				var list []any
				for _, r := range rules {
					list = append(list, strings.ReplaceAll(r, "HOME", inRules(home)))
				}
				if list != nil {
					lists[name] = list
				}
			}
			if len(lists) > 0 {
				want["permissions"] = lists
			}
			if !reflect.DeepEqual(got.ClaudeCode.Options.ManagedSettings, want) {
				t.Errorf("got  %s\nwant %s", marshal(got.ClaudeCode.Options.ManagedSettings), marshal(want))
			}
		})
	}
}

// SEC-015: the agent gets this as a session starts and as an earlier one is loaded, and does
// not start while the app cannot read what the agent's own settings deny. An agent the app
// cannot tell this gets nothing, and its settings are not looked at.
func TestAnAgentIsToldWhoseRulesCount(t *testing.T) {
	exe, _ := os.Executable()
	for _, c := range []struct {
		name, settings, skills, earlier string
		says, refused                   string
	}{
		{name: "a new session", settings: `{"permissions":{"deny":["Bash(curl *)"]}}`, skills: config.SkillsClaudePlugin, says: `"deny":["Bash(curl *)"]`},
		{name: "an earlier one", settings: `{"permissions":{"deny":["Bash(curl *)"]}}`, skills: config.SkillsClaudePlugin, earlier: "old", says: `"deny":["Bash(curl *)"]`},
		{name: "settings it cannot read", settings: `{`, skills: config.SkillsClaudePlugin, refused: "settings.json"},
		{name: "another agent", settings: `{`, says: "managed settings: null"},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := environment.Canonical(t.TempDir())
			root := filepath.Join(home, "repo")
			os.MkdirAll(root, 0o755)
			writeFile(t, filepath.Join(home, ".claude", "settings.json"), c.settings)
			policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
			env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}, Env: map[string]string{"HOME": home}})
			if err != nil {
				t.Fatal(err)
			}
			rec := &recorder{}
			broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
			h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1", acptest.LoadVar: "1"}, Skills: c.skills}}
			s, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit, ExternalID: c.earlier})
			if c.refused != "" {
				if err == nil {
					s.Close()
				}
				if err == nil || !strings.Contains(err.Error(), c.refused) {
					t.Errorf("want a refusal that names %s, got %v", c.refused, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			prompt(t, s, "managed settings")
			if got := said(rec); !strings.Contains(got, c.says) {
				t.Errorf("the agent was given %q, want %q in it", got, c.says)
			}
		})
	}
}
