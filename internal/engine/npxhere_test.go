package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
)

// registry stands in for npm's, for the real npx to download the reference agent from as
// refPackage. The agent needs a second package and does not start without it, as those npx
// took half of did not.
type registry struct {
	*httptest.Server
	// cache is npm's, which the tests keep apart from the user's.
	cache string
	// holds keeps the second package back. held counts who waits for it, and lost who left.
	holds      atomic.Bool
	held, lost atomic.Int32

	mu    sync.Mutex
	asked []string
}

func npmRegistry(t *testing.T) *registry {
	t.Helper()
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("no npm")
	}
	r := &registry{cache: filepath.Join(t.TempDir(), "npm")}
	files := map[string]map[string]string{
		"@ref/agent": {
			"package.json": `{"name": "@ref/agent", "version": "1.0.0", "bin": {"agent": "cli.js"}, "dependencies": {"@ref/part": "1.0.0"}}`,
			"cli.js": `#!/usr/bin/env node
require("@ref/part");
if (process.argv[2] === "login") console.log("signing in");
else process.exitCode = require("child_process").spawnSync(process.env.REF_AGENT, { stdio: "inherit" }).status;
`,
		},
		"@ref/part": {"package.json": `{"name": "@ref/part", "version": "1.0.0", "main": "index.js"}`, "index.js": ""},
	}
	tarballs := map[string][]byte{}
	for name := range files {
		var out bytes.Buffer
		z := gzip.NewWriter(&out)
		w := tar.NewWriter(z)
		for file, text := range files[name] {
			w.WriteHeader(&tar.Header{Name: "package/" + file, Mode: 0o755, Size: int64(len(text))})
			io.WriteString(w, text)
		}
		w.Close()
		z.Close()
		tarballs[name] = out.Bytes()
	}
	r.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		r.asked = append(r.asked, q.URL.Path)
		r.mu.Unlock()
		name, tarball, _ := strings.Cut(strings.TrimPrefix(q.URL.Path, "/"), "/-/")
		switch {
		case files[name] == nil:
			http.NotFound(w, q)
		case tarball == "":
			var version map[string]any
			json.Unmarshal([]byte(files[name]["package.json"]), &version)
			sum := sha512.Sum512(tarballs[name])
			version["dist"] = map[string]any{
				"tarball":   r.URL + "/" + name + "/-/" + path.Base(name) + "-1.0.0.tgz",
				"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:]),
			}
			json.NewEncoder(w).Encode(map[string]any{"name": name, "dist-tags": map[string]string{"latest": "1.0.0"}, "versions": map[string]any{"1.0.0": version}})
		default:
			for waiting := false; name == "@ref/part" && r.holds.Load(); waiting = true {
				if !waiting {
					r.held.Add(1)
				}
				select {
				case <-q.Context().Done():
					r.lost.Add(1)
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
			w.Write(tarballs[name])
		}
	}))
	r.Start()
	t.Cleanup(r.Close)
	return r
}

// kept is the folder npx keeps the agent in.
func (r *registry) kept() string { return filepath.Join(r.cache, "_npx", npxFolder(refPackage)) }

// downloads is how often a package's file was asked for.
func (r *registry) downloads(file string) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.asked {
		if path.Base(p) == file {
			n++
		}
	}
	return n
}

// engine is one in dir whose reference agent the real npx starts from r, and signs in with.
// more is what the agent's variables have besides.
func (r *registry) engine(t *testing.T, dir string, more ...string) *Engine {
	t.Helper()
	e := openTest(t, dir)
	t.Cleanup(func() {
		if !e.isClosing() {
			e.Close()
		}
	})
	exe, _ := os.Executable()
	r.preset(t, e, "ref", "name: Reference agent\ncommand: npx\n"+refPreset+"\nsignIn: [npx, -y, \""+refPackage+"\", login]", append(more, acptest.EnvVar+"=1", "REF_AGENT="+exe)...)
	// What signs the agent in gets the environment's variables, and not the preset's.
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "local.yaml"), []byte("name: Local\nkind: local\n"+r.vars()), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	return e
}

// vars are the variables, as a file of e's has them, that keep npm to r and its cache.
func (r *registry) vars(more ...string) string {
	out := "env:\n"
	for _, v := range append(more, "npm_config_cache="+r.cache, "npm_config_registry="+r.URL+"/", "npm_config_update_notifier=false", "npm_config_fetch_retries=0") {
		name, value, _ := strings.Cut(v, "=")
		out += "  " + name + ": '" + value + "'\n"
	}
	return out
}

// preset gives e an agent.
func (r *registry) preset(t *testing.T, e *Engine, id, text string, vars ...string) {
	t.Helper()
	dir := filepath.Join(e.dataDir, config.PresetsDir)
	os.MkdirAll(dir, 0o700)
	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(text+"\n"+r.vars(vars...)), 0o600); err != nil {
		t.Fatal(err)
	}
	e.loadPresets()
	e.loadProfiles()
	approvePending(t, e)
}

func (r *registry) session(t *testing.T, e *Engine) string {
	t.Helper()
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	return ses.ID
}

// answers sends a message in session sid of e and waits for the answer.
func (r *registry) answers(t *testing.T, e *Engine, sid string) {
	t.Helper()
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(context.Background(), sid, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, sid)
}

// cutOff waits until npx was stopped in the middle of the download it left half of, a while
// ago as far as its lock says.
func (r *registry) cutOff(t *testing.T, n int32) {
	t.Helper()
	until(t, "npx to stop", func() bool { return r.lost.Load() == n })
	if !environment.IsDir(r.kept()) || environment.NpxWhole(r.kept()) {
		t.Fatal("npx left no half agent, so this tests nothing")
	}
	long := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(r.kept(), "concurrency.lock"), long, long)
}

// HRN-022: an agent npx starts is downloaded to this computer before it is started, so a slow
// download has a time of its own (it was cut off with the start, after two minutes). One
// session downloads it for all that wait for it, each of them says so, and a later one has
// nothing to download or to say.
func TestAnAgentIsDownloadedHereOnce(t *testing.T) {
	r := npmRegistry(t)
	e := r.engine(t, t.TempDir())
	ch, cancel := e.Subscribe()
	defer cancel()
	r.holds.Store(true)
	sids := []string{r.session(t, e), r.session(t, e)}
	var sent []<-chan error
	for _, sid := range sids {
		sent = append(sent, later(func() error { _, err := e.Prompt(context.Background(), sid, "hello"); return err }))
		until(t, "the notice", func() bool { return len(notices(t, e, sid, "Downloading Reference agent to this computer")) == 1 })
	}
	until(t, "the download", func() bool { return r.held.Load() > 0 })
	r.holds.Store(false)
	for _, s := range sent {
		if err := <-s; err != nil {
			t.Fatal(err)
		}
	}
	waitIdle(t, e, ch, sids...)
	if n := r.downloads("agent-1.0.0.tgz"); n != 1 || r.held.Load() != 1 {
		t.Errorf("the agent was downloaded %d times, what it needs %d", n, r.held.Load())
	}

	later := r.session(t, e)
	r.answers(t, e, later)
	if said := notices(t, e, later, "Downloading"); len(said) != 0 || r.downloads("agent-1.0.0.tgz") != 1 {
		t.Errorf("a later session said %q, and the agent was downloaded %d times", said, r.downloads("agent-1.0.0.tgz"))
	}
}

// Archiving or deleting the session, or quitting, ends a download on this computer too, and
// npx with it. The half that leaves, which npx took for the whole agent, goes before the next.
func TestADownloadHereEndsWithItsSession(t *testing.T) {
	for name, c := range sessionEnds {
		t.Run(name, func(t *testing.T) {
			r := npmRegistry(t)
			e := r.engine(t, t.TempDir())
			r.holds.Store(true)
			sid := r.session(t, e)
			sent := later(func() error { _, err := e.Prompt(context.Background(), sid, "hello"); return err })
			until(t, "the download", func() bool { return r.held.Load() == 1 })
			began := time.Now()
			if err := c.end(e, sid); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("it took %s", took)
			}
			if err := <-sent; !errors.Is(err, c.want) {
				t.Errorf("the message came to %v", err)
			}
			r.cutOff(t, 1)
			if name != "archive" {
				return
			}
			if d := lastError(t, e, sid); d.Message != "" {
				t.Errorf("the session says %q", d.Message)
			}
			r.holds.Store(false)
			r.answers(t, e, r.session(t, e))
		})
	}
}

// A download that takes too long says that the next one goes on with it, and one that fails
// says why in npm's own words. Reading an agent's sessions downloads it in the same way.
func TestADownloadHereSaysWhy(t *testing.T) {
	r := npmRegistry(t)
	e := r.engine(t, t.TempDir(), acptest.ImportVar+"=1")
	ctx := context.Background()
	whole := downloadTime
	defer func() { downloadTime = whole }()
	downloadTime = 50 * time.Millisecond
	sid := r.session(t, e)
	const slow = "Reference agent was not downloaded in 0 minutes; try again to go on with the download"
	if _, err := e.Prompt(ctx, sid, "hello"); err == nil || lastError(t, e, sid).Message != slow {
		t.Errorf("the message came to %v, and the session says %q", err, lastError(t, e, sid).Message)
	}
	if _, err := e.AgentSessions(ctx, "ref", ""); err == nil || err.Error() != slow {
		t.Errorf("its sessions came to %v", err)
	}
	downloadTime = whole
	if found, err := e.AgentSessions(ctx, "ref", t.TempDir()); err != nil || len(found) == 0 || !environment.NpxWhole(r.kept()) {
		t.Errorf("its sessions are %v, %v", found, err)
	}

	r.preset(t, e, "none", "name: No agent\ncommand: npx\nargs: [-y, \"@ref/none@1.0.0\"]")
	none, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Prompt(ctx, none.ID, "hello"); err == nil {
		t.Fatal("an agent started that is not there")
	}
	if d := lastError(t, e, none.ID); !strings.HasPrefix(d.Message, "No agent could not be downloaded: 404 Not Found") {
		t.Errorf("the session says %q", d.Message)
	}
}

// An agent the user has installed for the whole computer is the one npx starts, and nothing
// is downloaded.
func TestAnAgentInstalledHereIsNotDownloaded(t *testing.T) {
	r, prefix := npmRegistry(t), t.TempDir()
	install := exec.Command("npm", "install", "-g", "--prefix", prefix, "--cache", r.cache, "--registry", r.URL+"/", refPackage)
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	e := r.engine(t, t.TempDir(), "npm_config_prefix="+prefix)
	sid := r.session(t, e)
	r.answers(t, e, sid)
	if said := notices(t, e, sid, "Downloading"); len(said) != 0 || environment.IsDir(r.kept()) {
		t.Errorf("it was downloaded again; the session said %q", said)
	}
}

// Closing the tab an agent signs in in, while npx downloads for it there, leaves half of it
// too, which goes when the user signs in again. While the tab is open nobody takes away what
// it downloads.
func TestSigningInHereDownloadsAnew(t *testing.T) {
	r := npmRegistry(t)
	e := r.engine(t, t.TempDir())
	ctx := context.Background()
	sid := r.session(t, e)
	r.holds.Store(true)
	info, err := e.SignInAgent(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	untilWithin(t, 20*time.Second, "the download", func() bool { return r.held.Load() == 1 })
	if err := e.npxMend(ctx, config.HarnessPreset{}, refPackage, r.kept()); err != nil || !environment.IsDir(r.kept()) {
		t.Errorf("what the open tab downloads was taken away: %v", err)
	}
	if err := e.CloseTerminal(info.ID); err != nil {
		t.Fatal(err)
	}
	r.cutOff(t, 1)
	r.holds.Store(false)
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	if info, err = e.SignInAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if got, _ := screenFor(t, out, info.ID, "signing in"); !strings.Contains(got, "signing in") {
		t.Errorf("the tab shows\n%s", got)
	}
	until(t, "both tabs to end", func() bool {
		e.npx.mu.Lock()
		defer e.npx.mu.Unlock()
		return e.npx.signIns[refPackage] == 0
	})
}

func TestNpmCache(t *testing.T) {
	t.Parallel()
	for _, c := range [][3]string{{"darwin", "", ".npm"}, {"linux", "elsewhere", ".npm"}, {"windows", "", "npm-cache"}} {
		if got := npmCache(c[0], "home", c[1]); got != filepath.Join("home", c[2]) {
			t.Errorf("on %s: %s", c[0], got)
		}
	}
	if got := npmCache("windows", "home", "local"); got != filepath.Join("local", "npm-cache") {
		t.Errorf("on Windows: %s", got)
	}
	// It is what npm itself says where nobody told it otherwise.
	home, _ := os.UserHomeDir()
	none := t.TempDir()
	npm := exec.Command("npm", "config", "get", "cache", "--userconfig", filepath.Join(none, "user"), "--globalconfig", filepath.Join(none, "global"))
	npm.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(strings.ToLower(kv), "npm_") })
	said, err := npm.Output()
	if err != nil {
		t.Skip("no npm: ", err)
	}
	if got := npmCache(goruntime.GOOS, home, os.Getenv("LOCALAPPDATA")); got != strings.TrimSpace(string(said)) {
		t.Errorf("npm keeps it in %s, not %s", said, got)
	}
}
