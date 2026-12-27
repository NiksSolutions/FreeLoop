package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// SEC-015, issue 182: an agent whose preset has files for it finds them where its arguments
// say, in the app's data folder, which nothing an agent asks for may write to.
func TestAnAgentsFilesAreWrittenAsItStarts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	env, err := e.localEnv(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := config.HarnessPreset{ID: "mine", Name: "Mine", Command: "mine", Args: []string{"--rules={files}/rules.toml"}, Files: map[string]string{"rules.toml": "ask"}}
	h, err := e.agentHarness(p, env)
	if err != nil || h.FilesDir != filepath.ToSlash(config.AgentFilesFolder(e.dataDir, p)) {
		t.Fatalf("its files are in %q, %v", h.FilesDir, err)
	}
	if b, err := os.ReadFile(filepath.Join(h.FilesDir, "rules.toml")); string(b) != "ask" {
		t.Errorf("rules.toml: %q, %v", b, err)
	}
	if err := e.broker.Policy().Guard(env.Root()).CheckWrite(filepath.Join(h.FilesDir, "rules.toml")); err == nil {
		t.Error("the file may be written to")
	}
	if h, err := e.agentHarness(config.HarnessPreset{ID: "other", Command: "other"}, env); err != nil || h.FilesDir != "" {
		t.Errorf("an agent without files: %q, %v", h.FilesDir, err)
	}
	// The agent does not start without them.
	p.Files = map[string]string{"rules.toml": "ask me"}
	os.RemoveAll(filepath.Join(h.FilesDir, "rules.toml"))
	os.MkdirAll(filepath.Join(h.FilesDir, "rules.toml", "in the way"), 0o755)
	if _, err := e.agentHarness(p, env); err == nil || !strings.Contains(err.Error(), "Mine") {
		t.Errorf("with a folder in the file's place: %v", err)
	}
}

// A session's container has those files at the same path, for reading only. It keeps its
// mounts for life, so one made without them is made again; one of another agent stays.
func TestADockerSessionMountsItsAgentsFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cfg := config.Environment{ID: "box", Name: "Box", Kind: "docker", Image: "alpine:3.20"}
	mine := config.HarnessPreset{ID: "mine", Name: "Mine", Command: "mine", Args: []string{"{files}/rules.toml"}, Files: map[string]string{"rules.toml": "ask"}}
	e.mu.Lock()
	e.envs = append(e.envs, cfg)
	e.presets = append(e.presets, mine, config.HarnessPreset{ID: "other", Name: "Other", Command: "other"})
	e.mu.Unlock()
	root, lib := gitRepo(t), gitRepo(t)
	made := map[string]environment.DockerOptions{}
	for _, agent := range []string{"builtin", "other", "mine"} {
		ses, err := e.store.CreateSession(ctx, session.Session{HarnessID: agent, EnvironmentID: cfg.ID, ProjectRoot: root, Mode: "ask"})
		if err != nil {
			t.Fatal(err)
		}
		options := func() environment.DockerOptions {
			t.Helper()
			ses, _ := e.store.GetSession(ctx, ses.ID)
			host, err := e.localEnv(ses.WorkRoot(), nil)
			if err != nil {
				t.Fatal(err)
			}
			opts, err := e.dockerOptions(ctx, ses, e.sessionProject(ctx, ses), cfg, map[string]string{}, host, "")
			if err != nil {
				t.Fatal(err)
			}
			if opts.Folders != e.containerFolders(agent, e.addedFolders(ses.ID)) {
				t.Errorf("%s: the Settings tab compares another label", agent)
			}
			return opts
		}
		made[agent] = options()
		if _, err := e.AddFolder(ctx, ses.ID, lib); err != nil {
			t.Fatal(err)
		}
		if with := options(); with.Folders == made[agent].Folders {
			t.Errorf("%s: the label is the same with a folder added", agent)
		}
	}
	folder := config.AgentFilesFolder(e.dataDir, mine)
	if opts := made["mine"]; !slices.Equal(opts.ReadOnlyMounts, []string{folder}) || opts.Folders == "" {
		t.Errorf("the container has %v, labelled %q", opts.ReadOnlyMounts, opts.Folders)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "rules.toml")); string(b) != "ask" {
		t.Errorf("rules.toml: %q, %v", b, err)
	}
	for _, agent := range []string{"builtin", "other"} {
		if opts := made[agent]; len(opts.ReadOnlyMounts) != 0 || opts.Folders != "" {
			t.Errorf("%s: %+v", agent, opts)
		}
	}
}

// Approving a preset from a file allows what its files hold too, so the user is shown it.
func TestApprovingAPresetShowsItsFiles(t *testing.T) {
	got := describePreset(config.HarnessPreset{Command: "node", Args: []string{"{files}/run.js"}, Files: map[string]string{"run.js": "start()", "b.json": "{}"}})
	if want := "node {files}/run.js, with the files b.json (" + shellQuote("{}") + ") and run.js (" + shellQuote("start()") + ")"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
