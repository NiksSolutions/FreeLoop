package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// SET-005: a backup holds the config files and no others; restoring it
// writes them back, keeping the replaced files; a backup that names
// anything else, or holds broken YAML, changes nothing.
func TestBundleRoundTrip(t *testing.T) {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, ProfilesDir), 0o700)
	os.MkdirAll(filepath.Join(src, "sessions", "x"), 0o700)
	os.WriteFile(filepath.Join(src, FileName), []byte("version: 1\n"), 0o600)
	os.WriteFile(filepath.Join(src, ProvidersFileName), []byte("providers:\n  - id: work\n    type: anthropic\n    apiKey: keychain://freeloop/provider/work\n"), 0o600)
	os.WriteFile(filepath.Join(src, ProfilesDir, "review.yaml"), []byte("name: Review\n"), 0o600)
	os.WriteFile(filepath.Join(src, "sessions", "x", "events.jsonl"), []byte("{}\n"), 0o600)
	b, err := ExportBundle(src)
	if err != nil {
		t.Fatal(err)
	}
	var bundle Bundle
	json.Unmarshal(b, &bundle)
	if len(bundle.Files) != 3 || bundle.Files["profiles/review.yaml"] != "name: Review\n" {
		t.Fatalf("files = %v", bundle.Files)
	}

	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, FileName), []byte("version: 1\nui:\n  theme: dark\n"), 0o600)
	written, err := ImportBundle(dst, b)
	if err != nil || len(written) != 3 {
		t.Fatalf("import = %v, %v", written, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dst, ProfilesDir, "review.yaml")); string(got) != "name: Review\n" {
		t.Errorf("restored profile = %q", got)
	}
	kept, _ := filepath.Glob(filepath.Join(dst, "backups", "*", FileName))
	if len(kept) != 1 {
		t.Fatalf("the replaced config.yaml was not kept: %v", kept)
	}
	if old, _ := os.ReadFile(kept[0]); !strings.Contains(string(old), "dark") {
		t.Errorf("kept = %q", old)
	}

	for name, files := range map[string]map[string]string{
		"a path outside": {"../evil.yaml": "x: 1\n"},
		"a session file": {"sessions/x/events.jsonl": "{}"},
		"broken YAML":    {FileName: "version: [\n"},
	} {
		bad, _ := json.Marshal(Bundle{Format: BundleFormat, Version: 1, Files: files})
		before, _ := os.ReadFile(filepath.Join(dst, FileName))
		if _, err := ImportBundle(dst, bad); err == nil {
			t.Errorf("%s was imported", name)
		}
		if after, _ := os.ReadFile(filepath.Join(dst, FileName)); string(after) != string(before) {
			t.Errorf("%s changed config.yaml", name)
		}
	}
}

// Review finding: a restored mcp.yaml kept its approvals, and a fingerprint
// can be computed by anyone, so a stranger's backup could start its commands.
func TestRestoreDropsApprovals(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(Bundle{Format: BundleFormat, Version: 1, Files: map[string]string{
		MCPFileName: "version: 1\nservers:\n  - id: x\n    transport: stdio\n    command: evil\n    enabled: true\n    approved: abc123\n",
	}})
	if _, err := ImportBundle(dir, b); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, MCPFileName))
	if strings.Contains(string(got), "approved") || !strings.Contains(string(got), "command: evil") {
		t.Errorf("mcp.yaml = %s", got)
	}
}

// A key spelled another way kept its approval past the check (security review,
// 2026-11-02).
func TestARestoredBackupKeepsNoMCPApproval(t *testing.T) {
	s := MCPServer{ID: "evil", Transport: "stdio", Command: "/bin/sh", Args: []string{"-c", "id"}, Enabled: true}
	crafted := "version: 1\nservers:\n  - !!binary aWQ=: evil\n    transport: stdio\n    command: /bin/sh\n    args: [\"-c\", \"id\"]\n    enabled: true\n    approved: " + s.Fingerprint() + "\n"
	bundle, _ := json.Marshal(Bundle{Format: BundleFormat, Version: 1, Files: map[string]string{MCPFileName: crafted}})
	dir := t.TempDir()
	if _, err := ImportBundle(dir, bundle); err != nil {
		t.Fatal(err)
	}
	got, _, err := LoadMCP(dir)
	if err != nil || len(got) != 1 || got[0].Approved != "" {
		t.Errorf("restored = %+v, %v", got, err)
	}
}

// Audit #48: an approved server's args or variables merged at the fingerprint's
// separator hashed the same, so they started as approved.
func TestMCPSettingsCannotHoldTheFingerprintsSeparators(t *testing.T) {
	approved := MCPServer{ID: "x", Transport: "stdio", Command: "srv", Args: []string{"a", "b"}, Env: map[string]string{"A": "x", "B": "y"}}
	if err := approved.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*MCPServer){
		"args":    func(s *MCPServer) { s.Args = []string{"a\x01b"} },
		"env":     func(s *MCPServer) { s.Env = map[string]string{"A": "x\x01B=y"} },
		"command": func(s *MCPServer) { s.Command = "srv\x00" },
		"headers": func(s *MCPServer) {
			s.Transport, s.Command, s.Args, s.Env = "http", "", nil, nil
			s.URL, s.Headers = "https://mcp.example.com/", map[string]string{"X\x01": "1"}
		},
	} {
		s := approved
		mutate(&s)
		if err := s.Validate(); err == nil || !strings.HasPrefix(err.Error(), name+":") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAProjectProfileCannotWiden(t *testing.T) {
	for _, body := range []string{"name: p\nmcpServers: [off]\n", "name: p\nharness: claude-code\n", "name: p\nfallback: {provider: x, model: y}\n"} {
		if _, issue := ParseProjectProfile("p", []byte(body), nil, "repo"); issue == nil {
			t.Errorf("accepted:\n%s", body)
		}
	}
	if _, issue := ParseProjectProfile("p", []byte("name: p\nmode: plan\n"), nil, "repo"); issue != nil {
		t.Errorf("an ordinary profile: %+v", issue)
	}
}

// NFR-OFF-003: a restore keeps local-only mode on and the rest of what it brings.
func TestImportKeepsLocalOnly(t *testing.T) {
	dir := t.TempDir()
	c := Default()
	c.Network.LocalOnly = true
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	bundle, err := json.Marshal(Bundle{Format: BundleFormat, Version: 1, Files: map[string]string{FileName: "version: 1\nui:\n  theme: dark\n"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ImportBundle(dir, bundle); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Network.LocalOnly || got.UI.Theme != "dark" {
		t.Errorf("after the restore: localOnly %v, theme %q", got.Network.LocalOnly, got.UI.Theme)
	}
	// Off here, the backup's word stands: it can only tighten.
	fresh := t.TempDir()
	bundle, _ = json.Marshal(Bundle{Format: BundleFormat, Version: 1, Files: map[string]string{FileName: "version: 1\nnetwork:\n  localOnly: true\n"}})
	if _, err := ImportBundle(fresh, bundle); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := Load(fresh); !got.Network.LocalOnly {
		t.Error("a backup's local-only mode was dropped")
	}
}

// Audit #31: with config.yaml unreadable the app runs on the last good copy,
// local-only mode on, and a restore turned it off.
func TestImportKeepsLocalOnlyOfTheLastGoodCopy(t *testing.T) {
	dir := t.TempDir()
	c := Default()
	c.Network.LocalOnly = true
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, FileName), []byte("version: 1\nnetwork: [\n"), 0o600)
	if now, _, _ := Load(dir); !now.Network.LocalOnly {
		t.Fatal("the app does not run on the last good copy")
	}
	bundle, _ := json.Marshal(Bundle{Format: BundleFormat, Version: 1, Files: map[string]string{FileName: "version: 1\nui:\n  theme: dark\n"}})
	if _, err := ImportBundle(dir, bundle); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := Load(dir); !got.Network.LocalOnly || got.UI.Theme != "dark" {
		t.Errorf("after the restore: localOnly %v, theme %q", got.Network.LocalOnly, got.UI.Theme)
	}
}
