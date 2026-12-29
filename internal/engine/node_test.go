package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// nodeArchive is a stand-in for a Node.js build: its top folder holding node, and
// npx linked to npm's script as the real one is.
func nodeArchive(t *testing.T, top string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name, body string, mode int64) {
		tw.WriteHeader(&tar.Header{Name: top + "/" + name, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	if goruntime.GOOS == "windows" {
		add("node.exe", "node", 0o755)
	} else {
		add("bin/node", "#!/bin/sh\necho node\n", 0o755)
		tw.WriteHeader(&tar.Header{Name: top + "/bin/npx", Typeflag: tar.TypeSymlink, Linkname: "../lib/node_modules/npm/bin/npx-cli.js"})
	}
	add("lib/node_modules/npm/bin/npx-cli.js", "npx", 0o755)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func waitNode(t *testing.T, e *Engine) NodeStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := e.NodeStatus(); st.State != "downloading" {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the download did not end")
	return NodeStatus{}
}

// HRN-022: the app's Node.js comes only as the pinned build, is unpacked whole into
// the app's caches, and goes again on Remove; local-only mode refuses it.
func TestNodeDownload(t *testing.T) {
	e := openTest(t, t.TempDir())
	defer e.Close()
	archive := nodeArchive(t, "node-v99.0.0-test")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/node-v99.0.0-test.tar.gz" {
			http.NotFound(w, r)
			return
		}
		w.Write(archive)
	}))
	defer srv.Close()
	sum := sha256.Sum256(archive)
	build := config.NodeBuild{URL: srv.URL + "/node-v99.0.0-test.tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(archive)), Folder: "node-v99.0.0-test"}
	e.node.pin = config.NodeRuntime{Version: "99.0.0", Builds: map[string]config.NodeBuild{config.AssetKey(): build}}

	if st := e.NodeStatus(); st.State != "missing" || st.Size != build.Size || st.Version != "99.0.0" {
		t.Fatalf("before: %+v", st)
	}
	netguard.SetLocalOnly(true)
	err := e.InstallNode()
	netguard.SetLocalOnly(false)
	if err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Fatalf("local-only: %v", err)
	}

	wrong := build
	wrong.SHA256 = strings.Repeat("0", 64)
	e.node.pin.Builds[config.AssetKey()] = wrong
	if err := e.InstallNode(); err != nil {
		t.Fatal(err)
	}
	if st := waitNode(t, e); st.State != "failed" || !strings.Contains(st.Error, "not the build Freeloop knows") || e.nodeReady() {
		t.Fatalf("a wrong build: %+v", st)
	}

	e.node.pin.Builds[config.AssetKey()] = build
	if err := e.InstallNode(); err != nil {
		t.Fatal(err)
	}
	if st := waitNode(t, e); st.State != "ready" {
		t.Fatalf("after: %+v", st)
	}
	if !strings.HasPrefix(e.nodeBin(), e.appCache("tools")) || !e.nodeReady() {
		t.Errorf("node is not in the app's caches: %s", e.nodeBin())
	}
	if goruntime.GOOS != "windows" {
		if b, _ := os.ReadFile(filepath.Join(e.nodeBin(), "npx")); string(b) != "npx" {
			t.Errorf("npx reads %q", b)
		}
	}
	if environment.IsFile(e.appCache("tools", "node-v99.0.0-test.tar.gz")) {
		t.Error("the archive was kept beside it")
	}
	if err := e.RemoveNode(); err != nil || e.NodeStatus().State != "missing" {
		t.Errorf("after Remove: %+v, %v", e.NodeStatus(), err)
	}

	e.node.pin.Builds = map[string]config.NodeBuild{}
	if st := e.NodeStatus(); st.State != "unsupported" {
		t.Errorf("without a build: %+v", st)
	}
	if err := e.InstallNode(); err == nil {
		t.Error("installed without a build")
	}
}

// HRN-022: on Linux a download that does not run is not ready: Node.js's own builds
// load libatomic, which Ubuntu 24.04's desktop lacks, and the error says to install it.
func TestADownloadedNodeThatDoesNotRunIsNotReady(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the stand-in node is a shell script")
	}
	defer func(was bool) { checkNodeRuns = was }(checkNodeRuns)
	checkNodeRuns = true
	e := openTest(t, t.TempDir())
	defer e.Close()
	serve := func(node string) {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		tw.WriteHeader(&tar.Header{Name: "node-v99.0.0-test/bin/node", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(node))})
		tw.Write([]byte(node))
		tw.Close()
		gz.Close()
		archive := buf.Bytes()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
		t.Cleanup(srv.Close)
		sum := sha256.Sum256(archive)
		e.node.pin = config.NodeRuntime{Version: "99.0.0", Builds: map[string]config.NodeBuild{config.AssetKey(): {URL: srv.URL + "/node-v99.0.0-test.tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(archive)), Folder: "node-v99.0.0-test"}}}
	}
	serve("#!/bin/sh\necho 'node: error while loading shared libraries: libatomic.so.1: cannot open shared object file' >&2\nexit 127\n")
	if err := e.InstallNode(); err != nil {
		t.Fatal(err)
	}
	if st := waitNode(t, e); st.State != "failed" || !strings.Contains(st.Error, "does not run") || !strings.Contains(st.Error, "sudo apt install libatomic1") || e.nodeReady() {
		t.Fatalf("a node that does not run: %+v", st)
	}
	serve("#!/bin/sh\necho v99.0.0\n")
	if err := e.InstallNode(); err != nil {
		t.Fatal(err)
	}
	if st := waitNode(t, e); st.State != "ready" {
		t.Fatalf("one that runs: %+v", st)
	}
}

// fakeNode stands in for the app's Node.js being unpacked.
func fakeNode(t *testing.T, e *Engine) {
	t.Helper()
	if err := environment.InstallTool(filepath.Join(e.nodeBin(), exeName(goruntime.GOOS, "node")), []byte("node")); err != nil {
		t.Fatal(err)
	}
}

// login says what the login PATH has, as the last minute's answer.
func login(e *Engine, l loginNode) {
	e.node.mu.Lock()
	e.node.login, e.node.asked = l, time.Now()
	e.node.mu.Unlock()
}

// HRN-022: an agent runs on the login PATH's Node.js when it is new enough, else on
// the app's; without either, it says what is there and what it needs, and that the
// app can download one.
func TestAgentNode(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if l := parseLoginNode("npx\nv18.19.1\n"); !l.npx || l.version != "v18.19.1" || l.major != 18 {
		t.Errorf("parseLoginNode = %+v", l)
	}
	if l := parseLoginNode(""); l.npx || l.version != "" {
		t.Errorf("nothing = %+v", l)
	}
	claude := config.HarnessPreset{ID: "c", Name: "Claude Code", Command: "npx", Node: 22}
	e.node.pin.Builds[config.AssetKey()] = config.NodeBuild{URL: "https://nodejs.invalid/x.tar.gz", Size: 1, Folder: "x"}

	login(e, loginNode{npx: true, version: "v24.1.0", major: 24})
	if first, missing, need := e.agentNode(claude); first != "" || missing != "" || need != nil {
		t.Errorf("a new enough one: %q %q %+v", first, missing, need)
	}
	login(e, loginNode{npx: true, version: "v18.19.1", major: 18})
	first, missing, need := e.agentNode(claude)
	if first != "" || !strings.Contains(missing, "Node.js v18.19.1 on your login PATH is too old for Claude Code, which needs 22 or later") || !strings.Contains(missing, "Freeloop can download Node.js") || need == nil || need.Found != "v18.19.1" || need.Needs != 22 {
		t.Errorf("too old: %q %q %+v", first, missing, need)
	}
	login(e, loginNode{})
	if _, missing, need := e.agentNode(claude); !strings.HasPrefix(missing, "npx is not on your login PATH") || need == nil || need.Found != "" {
		t.Errorf("none: %q %+v", missing, need)
	}
	// Any version does for an agent that names none.
	login(e, loginNode{npx: true, version: "v18.19.1", major: 18})
	if _, missing, _ := e.agentNode(config.HarnessPreset{ID: "o", Name: "Other", Command: "npx"}); missing != "" {
		t.Errorf("an agent that takes any: %q", missing)
	}

	fakeNode(t, e)
	if first, missing, need := e.agentNode(claude); first != e.nodeBin() || missing != "" || need != nil {
		t.Errorf("with the app's: %q %q %+v", first, missing, need)
	}
	host, _ := e.localEnv(t.TempDir(), nil)
	if e.agentPath(claude, host) != e.nodeBin() || e.agentPath(config.HarnessPreset{Command: "goose"}, host) != "" {
		t.Error("agentPath")
	}

	// The agent list says so, for the window to offer the download.
	e.RemoveNode()
	login(e, loginNode{})
	e.mu.Lock()
	e.presets = append(e.presets, claude)
	e.mu.Unlock()
	approvePending(t, e)
	for _, h := range e.ListHarnesses() {
		if h.ID == "c" && (h.Node == nil || h.Node.Needs != 22 || h.Missing == "") {
			t.Errorf("listed: %+v", h)
		}
	}
	// An agent that needs a newer Node.js than the app's gets no offer, and does
	// not run on the app's.
	fakeNode(t, e)
	future := config.HarnessPreset{ID: "f", Name: "Future", Command: "npx", Node: e.node.pin.NodeMajor() + 1}
	if first, missing, need := e.agentNode(future); first != "" || need != nil || strings.Contains(missing, "Freeloop can download") {
		t.Errorf("newer than the app's: %q %q %+v", first, missing, need)
	}
	e.RemoveNode()
	// Where the app has no build, it names only how to install one.
	e.node.pin.Builds = map[string]config.NodeBuild{}
	if _, missing, need := e.agentNode(claude); need != nil || strings.Contains(missing, "Freeloop can download") || !strings.Contains(missing, "22 or later") {
		t.Errorf("no build: %q %+v", missing, need)
	}
}

// HRN-022: Sign in opens a terminal tab in the session running the agent's own
// command, on the app's Node.js when the agent runs on it, without starting the
// agent; an error that says the agent is not signed in offers it.
func TestSignInAgent(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("the sign-in command here is a POSIX shell's")
	}
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.mu.Lock()
	e.presets = append(e.presets,
		config.HarnessPreset{ID: "agent", Name: "Agent", Command: "npx", Node: 22, Modes: map[string]string{"ask": "default"}, SignIn: []string{"sh", "-c", `echo "signing in on $PATH"`}},
		config.HarnessPreset{ID: "plain", Name: "Plain", Command: "npx", Modes: map[string]string{"ask": "default"}})
	e.mu.Unlock()
	approvePending(t, e)
	for _, id := range []string{"agent", "plain"} {
		if _, err := e.SaveProfile(config.Profile{ID: id, Name: id, Harness: id}); err != nil {
			t.Fatal(err)
		}
	}
	login(e, loginNode{npx: true, version: "v18.19.1", major: 18})
	fakeNode(t, e)
	project := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: project, ProfileID: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: project, ProfileID: "plain"})
	if err != nil {
		t.Fatal(err)
	}

	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.SignInAgent(ctx, ses.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := screenFor(t, out, info.ID, "signing in on "+e.nodeBin()+":")
	if !strings.Contains(got, "signing in on "+e.nodeBin()+":") {
		t.Errorf("screen:\n%s", got)
	}
	if list := e.SessionTerminals(ses.ID); len(list) != 1 || list[0].ID != info.ID {
		t.Errorf("not among the session's terminals: %+v", list)
	}
	e.mu.Lock()
	_, started := e.runtimes[ses.ID]
	e.mu.Unlock()
	if started {
		t.Error("signing in started the agent")
	}
	if _, err := e.SignInAgent(ctx, plain.ID); err == nil {
		t.Error("an agent without a command to sign in")
	}

	lastError := func(sid string) event.ErrorData {
		evs, _ := e.Events(ctx, sid, 0, 0)
		var d event.ErrorData
		for _, ev := range evs {
			if ev.Type == event.Error {
				json.Unmarshal(ev.Data, &d)
			}
		}
		return d
	}
	e.startFailed(ses.ID, fmt.Errorf("Agent: new session: %w", harness.ErrSignIn))
	if d := lastError(ses.ID); !d.SignIn {
		t.Errorf("not offered: %+v", d)
	}
	e.startFailed(plain.ID, fmt.Errorf("Plain: new session: %w", harness.ErrSignIn))
	if d := lastError(plain.ID); d.SignIn || d.Message == "" {
		t.Errorf("offered without a command: %+v", d)
	}
}

// Security audit, 2026-12-14: an agent npx starts runs from an empty folder of the
// app's own on this machine, not from the project, whose .npmrc and node_modules npx
// would otherwise take. Other agents start as before; for one in a container see
// TestAnAgentIsDownloadedBeforeItStarts.
func TestAnAgentNpxStartsRunsFromTheAppsFolder(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	project := t.TempDir()
	env, err := e.localEnv(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.agentHarness(config.HarnessPreset{ID: "claude", Name: "Claude Code", Command: "npx", Args: []string{"-y", "pkg@1.0.0"}}, env)
	if err != nil || h.StartDir == "" || !environment.IsDir(h.StartDir) {
		t.Fatalf("npx agent: start dir %q, %v", h.StartDir, err)
	}
	if h.StartDir != environment.Canonical(e.appCache("agents", "start")) || strings.HasPrefix(h.StartDir, environment.Canonical(project)) {
		t.Errorf("npx agent starts in %s", h.StartDir)
	}
	if h, _ := e.agentHarness(config.HarnessPreset{ID: "goose", Name: "goose", Command: "goose", Args: []string{"acp"}}, env); h.StartDir != "" {
		t.Errorf("goose starts in %s", h.StartDir)
	}
}

// HRN-022: signing in runs an agent's program too, so it starts from the app's folder as
// the agent does. In the session's, npx took the program from a node_modules the
// repository holds, and ran it outside the sandbox (found 2026-12-29).
func TestSigningInRunsNothingTheProjectChose(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("the stand-in npx is a shell script")
	}
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	npx := filepath.Join(t.TempDir(), "npx")
	if err := os.WriteFile(npx, []byte("#!/bin/sh\necho \"started in [$PWD] with $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.presets = append(e.presets, config.HarnessPreset{ID: "agent", Name: "Agent", Command: "agent", Modes: map[string]string{"ask": "default"}, SignIn: []string{npx, "-y", "pkg@1.0.0", "login"}})
	e.mu.Unlock()
	approvePending(t, e)
	if _, err := e.SaveProfile(config.Profile{ID: "agent", Name: "agent", Harness: "agent"}); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.SignInAgent(ctx, ses.ID)
	if err != nil {
		t.Fatal(err)
	}
	apart := environment.Canonical(e.appCache("agents", "start"))
	got, _ := screenFor(t, out, info.ID, "login")
	// A path longer than the terminal is wide is wrapped.
	if got = strings.NewReplacer("\r", "", "\n", "").Replace(got); !strings.Contains(got, "started in ["+apart+"] with -y pkg@1.0.0 login") {
		t.Errorf("not started in %s:\n%s", apart, got)
	}
	if info.Where != apart {
		t.Errorf("the tab says it runs in %s", info.Where)
	}
}
