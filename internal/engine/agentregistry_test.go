package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// agentArchive is a .tar.gz holding one program at its top, as amp-acp's does.
func agentArchive(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho agent\n"
	tw.WriteHeader(&tar.Header{Name: "./" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	io.WriteString(tw, body)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// HRN-015: the registry's agents are listed with how each would run here or why it
// cannot; one is added only as it was shown, pinned, and a program only with the
// SHA-256 the registry gives; added agents are marked, updated and removed, and a
// preset of the app's is never replaced.
func TestAgentRegistry(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if _, err := e.AgentRegistry(ctx); err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Errorf("with no address: %v", err)
	}

	archive := agentArchive(t, "amp")
	sum := sha256.Sum256(archive)
	good := hex.EncodeToString(sum[:])
	files := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer files.Close()
	was := agentDownloads
	agentDownloads = files.Client
	defer func() { agentDownloads = was }()

	here := registryPlatform(goruntime.GOOS, goruntime.GOARCH)
	var mu sync.Mutex
	qwen := "0.1.0"
	index := func() string {
		mu.Lock()
		defer mu.Unlock()
		bin := func(id, archive, sha string) string {
			return fmt.Sprintf(`{"id":%q,"name":%q,"version":"1.0.0","description":"d","distribution":{"binary":{%q:{"archive":%q,"cmd":"./amp","sha256":%q}}}}`, id, id, here, archive, sha)
		}
		return `{"version":"1.0.0","agents":[` + strings.Join([]string{
			`{"id":"qwen-code","name":"Qwen Code","version":"` + qwen + `","description":"Qwen's agent","distribution":{"npx":{"package":"@qwen-code/qwen-code@` + qwen + `","args":["--acp"],"env":{"QWEN_NO_UPDATE":"1"}}}}`,
			bin("amp-acp", files.URL+"/amp.tar.gz", good),
			bin("nosum", files.URL+"/amp.tar.gz", ""),
			bin("badsum", files.URL+"/amp.tar.gz", strings.Repeat("0", 64)),
			bin("plain", strings.Replace(files.URL, "https", "http", 1)+"/amp.tar.gz", good),
			bin("installer", files.URL+"/amp.dmg", good),
			`{"id":"elsewhere","name":"Elsewhere","version":"1.0.0","description":"d","distribution":{"binary":{"plan9-mips":{"archive":"https://x.example/a.zip","cmd":"a","sha256":"` + good + `"}}}}`,
			`{"id":"codex-acp","name":"Codex","version":"9.9.9","description":"d","distribution":{"npx":{"package":"@agentclientprotocol/codex-acp@9.9.9"}}}`,
			`{"id":"fast-agent","name":"fast-agent","version":"0.10.66","description":"d","distribution":{"uvx":{"package":"fast-agent-acp==0.10.66","args":["--acp"]}}}`,
			`{"id":"floating","name":"Floating","version":"1.0.0","description":"d","distribution":{"npx":{"package":"@x/y@latest"}}}`,
		}, ",") + `],"extensions":[]}`
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, index())
	}))
	defer srv.Close()
	if calls != 0 {
		t.Fatal("connected before an address was set")
	}
	if err := e.SetAgentRegistryAddress("http://example.com/registry.json"); err == nil {
		t.Error("a plain http address was accepted")
	}
	if err := e.SetAgentRegistryAddress(srv.URL + "/registry.json"); err != nil {
		t.Fatal(err)
	}
	netguard.SetLocalOnly(true)
	_, err := e.AgentRegistry(ctx)
	netguard.SetLocalOnly(false)
	if err == nil {
		t.Error("browsed in local-only mode")
	}

	list, err := e.AgentRegistry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]RegistryAgent{}
	for _, a := range list {
		by[a.ID] = a
	}
	for id, want := range map[string]string{
		"qwen-code": "", "amp-acp": "", "fast-agent": "",
		"nosum": "no SHA-256", "plain": "https", "installer": "installer", "elsewhere": "no program for this system", "floating": "not pinned",
	} {
		if got := by[id].Unavailable; want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("%s: unavailable = %q, want %q", id, got, want)
		}
	}
	if !by["codex-acp"].BuiltIn {
		t.Error("Codex, which comes with the app, is not marked built in")
	}
	if a := by["qwen-code"]; a.How != "npx" || a.Package != "@qwen-code/qwen-code@0.1.0" || a.Digest == "" {
		t.Errorf("qwen-code = %+v", a)
	}

	// Added as shown, and only so.
	if _, err := e.AddRegistryAgent(ctx, "qwen-code", "not what was shown"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("a changed entry: %v", err)
	}
	h, err := e.AddRegistryAgent(ctx, "qwen-code", by["qwen-code"].Digest)
	if err != nil || h.Registry != "0.1.0" {
		t.Fatalf("add npx = %+v, %v", h, err)
	}
	p, _ := e.preset("qwen-code")
	if p.Command != "npx" || strings.Join(p.Args, " ") != "-y @qwen-code/qwen-code@0.1.0 --acp" || p.Env["QWEN_NO_UPDATE"] != "1" || !e.commandApproved(p.Fingerprint()) {
		t.Errorf("npx preset = %+v, approved %v", p, e.commandApproved(p.Fingerprint()))
	}
	if !strings.Contains(p.Notes, "Not tried with Freeloop") {
		t.Errorf("notes = %q", p.Notes)
	}
	if _, err := e.AddRegistryAgent(ctx, "codex-acp", by["codex-acp"].Digest); err == nil {
		t.Error("a preset of the app's was replaced")
	}
	if _, err := e.AddRegistryAgent(ctx, "fast-agent", by["fast-agent"].Digest); err != nil {
		t.Errorf("add uvx: %v", err)
	}

	// A program is kept only as the registry's SHA-256 names it.
	if _, err := e.AddRegistryAgent(ctx, "badsum", by["badsum"].Digest); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("a download that is not the file named: %v", err)
	}
	if _, err := os.Stat(e.agentFolder("badsum", "1.0.0")); err == nil {
		t.Error("a download that is not the file named was kept")
	}
	if _, err := e.AddRegistryAgent(ctx, "amp-acp", by["amp-acp"].Digest); err != nil {
		t.Fatal(err)
	}
	amp, _ := e.preset("amp-acp")
	fi, err := os.Stat(amp.Command)
	if err != nil || !environment.Within(amp.Command, e.agentFolder("amp-acp", "1.0.0")) || goruntime.GOOS != "windows" && fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("program %s: %v %v", amp.Command, fi, err)
	}
	if amp.Registry == nil || amp.Registry.SHA256 != good || !e.commandApproved(amp.Fingerprint()) {
		t.Errorf("binary preset = %+v", amp)
	}

	// An update re-reads the entry; the added version is said until then.
	mu.Lock()
	qwen = "0.2.0"
	mu.Unlock()
	list, _ = e.AgentRegistry(ctx)
	for _, a := range list {
		if a.ID == "qwen-code" {
			if a.Added != "0.1.0" || a.Version != "0.2.0" {
				t.Errorf("update offered = %+v", a)
			}
			if _, err := e.AddRegistryAgent(ctx, a.ID, a.Digest); err != nil {
				t.Fatal(err)
			}
		}
	}
	if p, _ := e.preset("qwen-code"); p.Registry.Version != "0.2.0" || !e.commandApproved(p.Fingerprint()) {
		t.Errorf("after the update = %+v", p)
	}

	if err := e.RemoveRegistryAgent("codex"); err == nil {
		t.Error("a preset of the app's was removed")
	}
	if err := e.RemoveRegistryAgent("amp-acp"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.preset("amp-acp"); err == nil {
		t.Error("the removed agent is still a preset")
	}
	if _, err := os.Stat(e.agentFolder("amp-acp", "1.0.0")); err == nil {
		t.Error("the removed agent's program is still there")
	}
}

// HRN-015: a session on an agent from the registry starts by saying it was not
// tried with Freeloop.
func TestARegistryAgentsSessionSaysSo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	if err := config.SavePreset(dir, config.HarnessPreset{ID: "kimi", Name: "Kimi", Command: "kimi", Registry: &config.RegistrySource{ID: "kimi", Version: "1.0.0"}}); err != nil {
		t.Fatal(err)
	}
	e.loadPresets()
	e.loadProfiles()
	approvePending(t, e)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "kimi"})
	if err != nil {
		t.Fatal(err)
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	said := false
	for _, ev := range evs {
		said = said || ev.Type == event.Notice && strings.Contains(string(ev.Data), "not been tried with Freeloop")
	}
	if !said {
		t.Error("the session does not say its agent was not tried with Freeloop")
	}
}

// HRN-015: the link to an agent's repository opens in the browser, so an entry gives an
// https address or none.
func TestARegistryAgentsRepositoryIsHTTPS(t *testing.T) {
	for given, want := range map[string]string{
		"https://github.com/a/b": "https://github.com/a/b", "http://a.example": "", "file:///etc/passwd": "", "x-app://run": "", "": "",
	} {
		en := registryEntry{ID: "a", Name: "A", Version: "1.0.0", Repository: given}
		if got := describe(en, nil, "darwin", "arm64").Repository; got != want {
			t.Errorf("%q gives %q, want %q", given, got, want)
		}
	}
}
