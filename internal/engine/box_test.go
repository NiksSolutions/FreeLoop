package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/netguard"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// sharedDir is a folder that Docker's virtual machine shares with this computer.
func sharedDir(t *testing.T) string {
	t.Helper()
	cache, _ := os.UserCacheDir()
	dir, err := os.MkdirTemp(cache, "freeloop-box-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// boxProject is a Git repository in such a folder.
func boxProject(t *testing.T) string {
	t.Helper()
	root := filepath.Join(sharedDir(t), "app")
	os.MkdirAll(root, 0o755)
	gitIn(t, root, "init", "-q")
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello\n"), 0o644)
	gitIn(t, root, "add", "notes.txt")
	gitIn(t, root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	return environment.Canonical(root)
}

// sandboxFile writes the sandboxed environment with vars and more of its settings.
func sandboxFile(t *testing.T, e *Engine, vars map[string]string, more string) {
	t.Helper()
	text := "name: Sandbox\nkind: local\nsandbox:\n  enabled: true\n" + more
	if len(vars) > 0 {
		text += "env:\n"
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		text += fmt.Sprintf("  %s: %q\n", k, vars[k])
	}
	os.MkdirAll(filepath.Join(e.dataDir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(e.dataDir, config.EnvironmentsDir, SandboxedEnvironmentID+".yaml"), []byte(text), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
}

// told is what a session's transcript says of its environment, its notices and its errors.
func told(t *testing.T, e *Engine, sid string) string {
	t.Helper()
	events, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range events {
		switch ev.Type {
		case event.EnvHealth, event.Error, event.Notice, event.ToolCall, event.ToolCallUpdate, event.PermissionRequested, event.PermissionDecided, event.TurnEnded, event.AgentMessageChunk:
			out = append(out, fmt.Sprintf("%s %.700s", ev.Type, ev.Data))
		}
	}
	return strings.Join(out, "\n")
}

// boxAgentCase is an agent in TestAgentsInTheSandbox: its variables and files in the home folder,
// for the stand-in model at url.
type boxAgentCase struct {
	id    string
	vars  func(url string) map[string]string
	files func(url string) map[string]string
	// login is a file that signs it in, in the folder for logins, and sent what the model
	// gets from it.
	login map[string]string
	sent  string
	// asks says it does not name the command it asks about where the app's rules look, so
	// that while there is a deny rule for one the user is asked about each.
	asks bool
	// golang has the project be one in Go, for whose image the agent is put on Go's.
	golang bool
}

func boxAgents() []boxAgentCase {
	none := func(string) map[string]string { return nil }
	return []boxAgentCase{{
		id: config.ClaudeCodePresetID, files: none, golang: true,
		vars: func(url string) map[string]string {
			return map[string]string{"ANTHROPIC_BASE_URL": url, "ENABLE_TOOL_SEARCH": "false"}
		},
		login: map[string]string{".credentials.json": fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-standin","refreshToken":"sk-ant-ort01-standin","expiresAt":%d,"scopes":["user:inference","user:profile"],"subscriptionType":"max"}}`, time.Now().Add(24*time.Hour).UnixMilli())},
		sent:  "Bearer sk-ant-oat01-standin",
	}, {
		id: "gemini-cli", files: none, asks: true,
		vars: func(url string) map[string]string {
			return map[string]string{"GEMINI_API_KEY": "stand-in", "GOOGLE_GEMINI_BASE_URL": url, "GEMINI_MODEL": "gemini-2.5-pro"}
		},
	}, {
		id:   "codex",
		vars: func(string) map[string]string { return map[string]string{"CODEX_API_KEY": "stand-in"} },
		files: func(url string) map[string]string {
			return map[string]string{".codex/config.toml": "model = \"stand-in\"\nmodel_provider = \"local\"\n[model_providers.local]\nname = \"local\"\nbase_url = \"" + url + "/v1\"\nwire_api = \"responses\"\nenv_key = \"CODEX_API_KEY\"\n"}
		},
	}, {
		id: "opencode", vars: none,
		files: func(url string) map[string]string {
			return map[string]string{
				".npmrc":                       "registry=http://127.0.0.1:9/\nfetch-retries=0\n",
				".config/opencode/config.json": `{"model":"local/stand-in","provider":{"local":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"` + url + `/v1","apiKey":"stand-in"},"models":{"stand-in":{"tool_call":true}}}}}`,
			}
		},
	}, {
		id: "copilot", files: none,
		vars: func(url string) map[string]string {
			return map[string]string{"COPILOT_OFFLINE": "true", "COPILOT_PROVIDER_BASE_URL": url + "/v1", "COPILOT_PROVIDER_API_KEY": "stand-in", "COPILOT_MODEL": "stand-in"}
		},
	}}
}

// ENV-012: each agent that npm has starts in the container of a sandboxed session, at its
// pinned version, on a stand-in model that runs in there too. What its model has it run runs
// without a question, in there: it writes the project and sees nothing else of this computer.
// Once the box has gone and come back the agent goes on with its conversation, and one that
// signs in by itself is signed in by what its login folder has.
func TestAgentsInTheSandbox(t *testing.T) {
	linuxDocker(t)
	const url = "http://127.0.0.1:9999"
	model, err := os.ReadFile(filepath.Join("testdata", "standin.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range boxAgents() {
		t.Run(c.id, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := environment.Canonical(sharedDir(t))
			e := openTest(t, data)
			t.Cleanup(func() { e.Close() })
			sandboxFile(t, e, c.vars(url), "")
			// Nothing here goes to the agent's vendor.
			e.mu.Lock()
			for i, p := range e.presets {
				if p.Sandbox != nil {
					closed := *p.Sandbox
					closed.Hosts = nil
					e.presets[i].Sandbox = &closed
				}
			}
			e.mu.Unlock()
			root := boxProject(t)
			if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
				t.Fatal(err)
			}
			if c.golang {
				os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n\ngo 1.24\n"), 0o644)
				os.WriteFile(filepath.Join(root, "x_test.go"), []byte("package x\n\nimport \"testing\"\n\nfunc TestX(*testing.T) {}\n"), 0o644)
			}
			ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: c.id, EnvironmentID: SandboxedEnvironmentID, Mode: "ask"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				e.DeleteSession(ctx, ses.ID)
				if p, err := e.preset(c.id); err == nil {
					hostOutput("docker", "volume", "rm", e.loginVolume(p))
				}
			})
			var d *environment.Docker
			var leave func()
			// enter gets into the box before the agent does, and starts the model there.
			enter := func() {
				t.Helper()
				cfg, err := e.usableEnvironmentOf(ses)
				if err != nil || !cfg.Boxed {
					t.Fatalf("the session's sandbox is no container: %+v, %v", cfg, err)
				}
				if d, leave, err = e.joinContainer(ctx, ses, cfg); err != nil {
					t.Fatal(err)
				}
				write := func(at, text string) {
					t.Helper()
					if res, err := d.Exec(ctx, environment.ExecSpec{Argv: []string{"sh", "-c", `mkdir -p "$(dirname "$1")" && cat > "$1"`, "sh", at}, Stdin: []byte(text)}); err != nil || res.ExitCode != 0 {
						t.Fatalf("write %s: %v %s", at, err, res.Output)
					}
				}
				write("/tmp/standin.js", string(model))
				for name, text := range c.files(url) {
					write("/home/agent/"+name, text)
				}
				for name, text := range c.login {
					write(config.LoginDir+"/"+name, text)
				}
				p, err := d.Spawn(ctx, environment.SpawnSpec{Argv: []string{"node", "/tmp/standin.js", "9999", "/home/agent/standin.log"}})
				if err != nil {
					t.Fatal(err)
				}
				up := make([]byte, 3)
				if _, err := p.Stdout().Read(up); err != nil {
					t.Fatalf("the stand-in model did not start: %v %s", err, environment.StderrAfterExit(p))
				}
			}
			prompt := func(text string, asks bool) {
				t.Helper()
				if _, err := e.Prompt(ctx, ses.ID, text); err != nil {
					t.Fatalf("%v\n%s", err, told(t, e, ses.ID))
				}
				untilWithin(t, time.Minute, "the turn's end", func() bool {
					if asked := e.PendingPermissions(); len(asked) > 0 {
						if !asks {
							b, _ := json.Marshal(asked[0])
							t.Fatalf("asked about a command in the sandbox: %s", b)
						}
						for _, o := range asked[0].Options {
							if o.Kind == "reject_once" {
								e.DecideOnce(asked[0].ID, o.ID, "")
							}
						}
					}
					r := e.live(ses.ID)
					if r == nil {
						return true
					}
					r.mu.Lock()
					defer r.mu.Unlock()
					return !r.busy
				})
			}
			made := func(name string) string {
				b, _ := os.ReadFile(filepath.Join(root, name))
				return string(b)
			}

			defer func() {
				if t.Failed() || os.Getenv("FREELOOP_TEST_BOX") == "2" {
					res, _ := d.Exec(ctx, environment.ExecSpec{Argv: []string{"cat", "/home/agent/standin.log"}})
					t.Logf("%s\n%s", told(t, e, ses.ID), res.Output)
				}
			}()
			enter()
			prompt("RUN uname -s > made.txt; id -un >> made.txt; pwd >> made.txt END", false)
			if got := made("made.txt"); got != "Linux\nagent\n"+root+"\n" {
				t.Fatalf("the command wrote %q\n%s", got, told(t, e, ses.ID))
			}
			// Both are in one folder. Of the app's own an agent sees the skills it takes, or the
			// files its preset has for it.
			sees := func(dir string) []string {
				t.Helper()
				res, err := d.Exec(ctx, environment.ExecSpec{Argv: []string{"ls", "-A", dir}, SeparateStderr: true})
				if err != nil {
					t.Fatal(err)
				}
				return strings.Fields(res.Output)
			}
			base := filepath.Dir(root)
			beside, skills := []string{filepath.Base(base)}, []string(nil)
			if p, err := e.preset(c.id); err != nil || p.Skills != "" {
				beside, skills = append(beside, filepath.Base(data)), []string{"session-skills"}
			} else if len(p.Files) > 0 {
				beside, skills = append(beside, filepath.Base(data)), []string{"agent-files"}
			}
			if got := sees(filepath.Dir(base)); !slices.Equal(got, slices.Sorted(slices.Values(beside))) {
				t.Errorf("beside the project it sees %q", got)
			}
			if got := sees(data); !slices.Equal(got, skills) {
				t.Errorf("of the app's data folder it sees %q", got)
			}
			hold, err := e.SessionHold(ctx, ses.ID)
			if err != nil || hold.By != HeldSandbox || !hold.Container || hold.Changed {
				t.Errorf("the session is held by %+v, %v", hold, err)
			}
			res, err := d.Exec(ctx, environment.ExecSpec{Argv: []string{"cat", "/home/agent/standin.log"}})
			if err != nil || c.sent != "" && !strings.Contains(res.Output, c.sent) {
				t.Errorf("the model was not asked with %q: %v\n%s", c.sent, err, res.Output)
			}

			if c.golang {
				prompt("RUN go test ./... > go.txt 2>&1 END", false)
				if got := made("go.txt"); !strings.HasPrefix(got, "ok  \tx\t") {
					t.Errorf("go test in the sandbox says %q", got)
				}
			}

			// The box goes with the last one in it, and its agent's conversation stays.
			e.stopRuntime(ses.ID)
			leave()
			if out, _ := hostOutput("docker", "ps", "-aq", "--filter", "name="+containerName(ses.ID)); strings.TrimSpace(out) != "" {
				t.Errorf("containers are left: %s", out)
			}
			ses, _ = e.GetSession(ctx, ses.ID)
			enter()
			defer func() { leave() }()
			prompt("RUN echo again > again.txt END", false)
			if got := made("again.txt"); got != "again\n" {
				t.Fatalf("the second command wrote %q\n%s", got, told(t, e, ses.ID))
			}
			// One that ends by itself, as when Docker stops, takes the agent with it. The next
			// message starts both.
			hostOutput("docker", "kill", containerName(ses.ID))
			untilWithin(t, time.Minute, "the agent's end", func() bool { return e.live(ses.ID) == nil })
			leave()
			enter()
			prompt("RUN echo back > back.txt END", false)
			if got := made("back.txt"); got != "back\n" {
				t.Fatalf("after the sandbox's end the command wrote %q\n%s", got, told(t, e, ses.ID))
			}
			if s := told(t, e, ses.ID); strings.Contains(s, "started a new session") || strings.Contains(s, "the agent exited") {
				t.Errorf("the agent lost its conversation:\n%s", s)
			}

			// The user's deny rules hold in there too, for a command that needs no approval.
			// Claude Code gets them when it starts.
			e.stopRuntime(ses.ID)
			if err := e.AddRule(permission.Rule{Effect: permission.Deny, Tool: "shell", Command: "touch *"}); err != nil {
				t.Fatal(err)
			}
			prompt("RUN cd . && touch denied.txt END", c.asks)
			if _, err := os.Stat(filepath.Join(root, "denied.txt")); err == nil {
				t.Errorf("a command that a rule denies ran\n%s", told(t, e, ses.ID))
			}
			// While it plans it changes nothing, and still reads.
			if err := e.SetMode(ctx, ses.ID, "plan"); err != nil {
				t.Fatal(err)
			}
			prompt("RUN echo planned > planned.txt END", c.asks)
			if got := made("planned.txt"); got != "" {
				t.Errorf("while it planned the command wrote %q\n%s", got, told(t, e, ses.ID))
			}
			prompt("RUN cat notes.txt | head -3 END", c.asks)

			// Signed out by the user, the agent is so in a box that runs, too.
			p, _ := e.preset(c.id)
			kept := e.SandboxLogins(ctx)
			if len(p.Sandbox.SignIn) == 0 {
				if len(kept) != 0 {
					t.Errorf("a login is kept for one that has none: %+v", kept)
				}
				return
			}
			if len(kept) != 1 || kept[0].Name != p.Name {
				t.Fatalf("logins kept: %+v", kept)
			}
			if err := e.ForgetSandboxLogin(ctx, kept[0].Agent); err != nil {
				t.Error(err)
			}
			if got := sees(config.LoginDir); len(got) != 0 {
				t.Errorf("signed out, its login's folder has %q", got)
			}

			// Its own sign-in ends as one that failed when the user gives it up: that it ended
			// well is how the app knows of a login (HRN-022).
			out, cancel := e.SubscribeTerminals()
			defer cancel()
			info := must(e.SignInAgent(ctx, ses.ID))(t)
			giveUp := time.NewTicker(3 * time.Second)
			defer giveUp.Stop()
			for ended := false; !ended; {
				select {
				case o := <-out:
					if ended = o.ID == info.ID && o.Exited; ended && o.ExitCode == 0 {
						t.Error("its sign-in ended well with no login")
					}
				case <-giveUp.C:
					e.WriteTerminal(info.ID, []byte{3}) // ^C
				}
			}
		})
	}
}

// ENV-012: when a sandbox ends by itself the next message starts its agent again, and does not
// go to one that is gone. A turn of the built-in agent, which runs outside, ends with it.
func TestASandboxThatEnded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	says := func(e *Engine, sid, what string) bool { return strings.Contains(told(t, e, sid), what) }
	t.Run("external", func(t *testing.T) {
		t.Parallel()
		e, ses := referenceAgentSession(t, t.TempDir())
		defer e.Close()
		ch, cancel := e.Subscribe()
		defer cancel()
		e.Prompt(ctx, ses.ID, "one")
		stopEarlyIn(t, e, ch, ses.ID)
		first := e.live(ses.ID)
		first.hs.Close()
		e.boxEnded(ses.ID, "sandbox", "its container ended")
		until(t, "the agent's end", func() bool { return e.live(ses.ID) == nil })
		if _, err := e.Prompt(ctx, ses.ID, "two"); err != nil {
			t.Fatal(err)
		}
		stopEarlyIn(t, e, ch, ses.ID)
		if again := e.live(ses.ID); again == nil || again == first || says(e, ses.ID, "the agent exited") {
			t.Errorf("the next message did not start it again:\n%s", told(t, e, ses.ID))
		}
	})
	t.Run("built-in", func(t *testing.T) {
		t.Parallel()
		e := openTest(t, t.TempDir())
		defer e.Close()
		ses, _ := demoSession(t, e, "s", "ask")
		if _, err := e.Prompt(ctx, ses.ID, "one"); err != nil {
			t.Fatal(err)
		}
		until(t, "a request", func() bool { return len(e.PendingPermissions()) > 0 })
		e.boxEnded(ses.ID, "sandbox", "its container ended")
		until(t, "the agent's end", func() bool { return e.live(ses.ID) == nil })
		if !says(e, ses.ID, "its container ended") || !says(e, ses.ID, "The turn was stopped with its sandbox.") {
			t.Errorf("the user is told:\n%s", told(t, e, ses.ID))
		}
	})
}

// ENV-012: the user is told which host the sandbox kept a program from, and may allow it for
// the environment. The sandboxes that run then reach it, without a new start. One without a
// network offers nothing to allow.
func TestAllowHost(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.confiner = anyConfiner{}
	ses, err := e.store.CreateSession(ctx, session.Session{ProjectRoot: t.TempDir(), HarnessID: builtin.ID, EnvironmentID: SandboxedEnvironmentID})
	if err != nil {
		t.Fatal(err)
	}
	// Of a listed host that does not exist the proxy says so itself.
	const host = "nothing.invalid"
	egress, err := netguard.StartEgress([]string{"example.com"}, func(r netguard.Refused) { e.tellRefused(ses.ID, r) })
	if err != nil {
		t.Fatal(err)
	}
	defer egress.Close()
	e.egresses.Store(ses.ID, egress)
	reach := func(want int) {
		t.Helper()
		way, _ := url.Parse(egress.URL())
		res, err := (&http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(way)}}).Get("http://" + host + "/")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: %s, not %d", host, res.Status, want)
		}
	}
	notices := func() (out []event.NoticeData) {
		t.Helper()
		events, _ := e.Events(ctx, ses.ID, 0, 0)
		for _, ev := range events {
			var d event.NoticeData
			if ev.Type == event.Notice && json.Unmarshal(ev.Data, &d) == nil {
				out = append(out, d)
			}
		}
		return out
	}

	reach(http.StatusForbidden)
	if n := notices(); len(n) != 1 || n[0].Host != host || n[0].Allowed || !strings.Contains(n[0].Message, host) {
		t.Fatalf("told: %+v", n)
	}
	if err := e.AllowHost(ctx, ses.ID, "not a host"); err == nil {
		t.Error("allowed what no list of hosts can have")
	}
	for range 2 {
		if err := e.AllowHost(ctx, ses.ID, host); err != nil {
			t.Fatal(err)
		}
	}
	reach(http.StatusBadGateway)
	if n := notices(); len(n) != 3 || n[1].Host != host || !n[1].Allowed {
		t.Errorf("told: %+v", n)
	}
	saved, _, err := config.LoadEnvironments(e.dataDir)
	if err != nil || len(saved) != 1 || saved[0].Sandbox.Network != "hosts" || !slices.Equal(saved[0].Sandbox.Hosts, []string{host}) || !e.environmentApproved(saved[0]) {
		t.Errorf("saved: %+v, %v", saved, err)
	}

	sandboxFile(t, e, nil, "  network: none\n")
	if err := e.AllowHost(ctx, ses.ID, "example.com"); err == nil {
		t.Error("allowed a host for a sandbox without a network")
	}
	reach(http.StatusForbidden)
	if n := notices(); len(n) != 4 || n[3].Host != "" {
		t.Errorf("without a network it says %+v", n[len(n)-1])
	}
	sandboxFile(t, e, nil, "")
	for want, r := range map[string]netguard.Refused{
		"public addresses only":       {Host: "example.com", Port: 443, Private: true},
		"hid which site":              {Host: "example.com", Port: 443, Hidden: true},
		"says nothing of more until ": {Host: "example.com", Port: 443, Last: true},
	} {
		e.tellRefused(ses.ID, r)
		if n := notices(); n[len(n)-1].Host != "" && !r.Last || !strings.Contains(n[len(n)-1].Message, want) {
			t.Errorf("of %+v it says %+v", r, n[len(n)-1])
		}
	}
}

// ENV-012: the form that starts a session is told what the sandbox is for its agent, and why
// it could not start. The system's own holds the commands of the app's agent. For one that
// runs its own it is a container, from an image with the tools the project needs.
func TestSandboxFor(t *testing.T) {
	dockerHere(t)
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.confiner = anyConfiner{}
	ctx := context.Background()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644)
	if s, err := e.SandboxFor(ctx, SandboxedEnvironmentID, "", root); err != nil || s != (SandboxInfo{}) {
		t.Errorf("the app's own agent goes by the system's sandbox: %+v, %v", s, err)
	}
	if s, err := e.SandboxFor(ctx, DefaultEnvironmentID, config.ClaudeCodePresetID, root); err != nil || s != (SandboxInfo{}) {
		t.Errorf("an environment without a sandbox: %+v, %v", s, err)
	}
	s, err := e.SandboxFor(ctx, SandboxedEnvironmentID, config.ClaudeCodePresetID, root)
	if err != nil || !s.Container || s.Image != "golang:1" || s.Tools != "Go" {
		t.Errorf("Claude Code in a project with a go.mod: %+v, %v", s, err)
	}
	if s, err := e.SandboxFor(ctx, SandboxedEnvironmentID, config.ClaudeCodePresetID, t.TempDir()); err != nil || !s.Container || s.Image != "" {
		t.Errorf("Claude Code in an empty project: %+v, %v", s, err)
	}
	if s, err := e.SandboxFor(ctx, SandboxedEnvironmentID, "goose", root); err != nil || !strings.Contains(s.Missing, "goose is a program of its own") {
		t.Errorf("goose, which npm does not have: %+v, %v", s, err)
	}
	// Without a sandbox of the system's own the app's agent gets a container too.
	e.confiner = nil
	if s, err := e.SandboxFor(ctx, SandboxedEnvironmentID, "", root); err != nil || !s.Container {
		t.Errorf("on a system without a sandbox: %+v, %v", s, err)
	}
}

// ENV-012: nobody is at an unattended run to sign an agent in, so where only the workflow asks
// for a sandbox its agent is in the container once it has worked in one in the project, and
// the run says until then that it stays outside. Where the user chose the sandbox for the
// project none does.
func TestAFKAgentInTheSandbox(t *testing.T) {
	dockerHere(t)
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.confiner = anyConfiner{}
	_, root := afkProject(t, e)
	project := mustProject(t, e, root)
	claude := config.ClaudeCodePresetID
	outside := func() map[string]string {
		t.Helper()
		plan, err := e.PrepareAFK(ctx, root, "")
		if err != nil || plan.EnvironmentID != SandboxedEnvironmentID || !strings.HasPrefix(plan.EnvironmentNote, "Sandboxed:") {
			t.Fatalf("the run's sessions go in %s: %s, %v", plan.EnvironmentID, plan.EnvironmentNote, err)
		}
		return plan.Outside
	}
	if out := outside(); !strings.Contains(out[claude], "has not worked in the sandbox") || out[builtin.ID] != "" {
		t.Errorf("before a session worked in it: %q", out)
	}
	for _, s := range []struct {
		name, project, env, stop string
		outside, in              bool
	}{
		{"one outside it", project.ID, SandboxedEnvironmentID, "end_turn", true, false},
		{"one of another project", "prj_other", SandboxedEnvironmentID, "end_turn", false, false},
		{"one in another environment", project.ID, DefaultEnvironmentID, "end_turn", false, false},
		{"one that failed", project.ID, SandboxedEnvironmentID, "error", false, false},
		{"one that worked", project.ID, SandboxedEnvironmentID, "end_turn", false, true},
	} {
		ses, err := e.store.CreateSession(ctx, session.Session{ProjectID: s.project, ProjectRoot: root, HarnessID: claude, EnvironmentID: s.env, Outside: s.outside})
		if err != nil {
			t.Fatal(err)
		}
		e.emit(ses.ID, event.TurnEnded, event.TurnEndedData{StopReason: s.stop})
		if out := outside(); (out[claude] == "") != s.in {
			t.Errorf("after %s: %q", s.name, out[claude])
		}
	}

	// A run's session as its plan said it: outside, and marked so. The app's own agent keeps
	// the system's sandbox, or has the plain environment where there is none.
	make := func(profile string) session.Session {
		t.Helper()
		ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: profile, EnvironmentID: SandboxedEnvironmentID, outside: []string{claude, builtin.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return ses
	}
	if ses := make(claude); !ses.Outside || ses.HeldBy != HeldOutside {
		t.Errorf("Claude Code's session: outside %v, held by %q", ses.Outside, ses.HeldBy)
	}
	if ses := make("main"); ses.Outside || ses.HeldBy != HeldSandbox {
		t.Errorf("the app's own agent: outside %v, held by %q", ses.Outside, ses.HeldBy)
	}
	e.confiner = nil
	if ses := make("main"); ses.Outside || ses.EnvironmentID != DefaultEnvironmentID {
		t.Errorf("without a sandbox of the system's: outside %v in %s", ses.Outside, ses.EnvironmentID)
	}

	cfg := e.Config()
	cfg.Defaults.EnvironmentID = SandboxedEnvironmentID
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if out := outside(); len(out) != 0 {
		t.Errorf("for a user whose sessions are sandboxed: %q", out)
	}
	// Its record says that none is outside. One that says nothing is an earlier build's.
	if _, err := e.SetQueue(true, 0); err != nil {
		t.Fatal(err)
	}
	if run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow}); err != nil {
		t.Error(err)
	} else if kept := runNow(t, e, run.ID); kept.Outside == nil || len(kept.Outside) != 0 {
		t.Errorf("the run's record has outside the sandbox %#v", kept.Outside)
	}
	if ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: claude}); err != nil || ses.HeldBy != HeldSandbox {
		t.Errorf("a session of theirs that names no environment is held by %q, %v", ses.HeldBy, err)
	}
}
