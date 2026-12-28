package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// MCP-002 and SET-003: Claude Code's MCP servers and permission rules are
// previewed with their destination, secrets in env and headers move to the
// Keychain, rules convert or say why not, importing twice changes nothing,
// and Claude Code's files are untouched.
func TestClaudeImport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, dir := t.TempDir(), t.TempDir()
	store := secrets.NewMemory()
	e, err := Open(Options{DataDir: dir, Secrets: store, Home: home, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	claudeJSON := `{
	  "mcpServers": {
	    "GitHub": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_PERSONAL_ACCESS_TOKEN": "ghp_secretvalue123", "LOG_LEVEL": "info"}},
	    "linear": {"type": "http", "url": "https://mcp.linear.app/mcp", "headers": {"Authorization": "Bearer lin_secret_456"}},
	    "old": {"type": "sse", "url": "https://example.com/sse"}
	  },
	  "projects": {"/work/app": {"mcpServers": {"db": {"command": "/usr/local/bin/db-mcp"}}}}
	}`
	settings := `{"permissions": {
	  "allow": ["Bash(npm run test:*)", "Bash(git status)", "Read(~/notes/**)", "Edit(src/**)", "mcp__github__get_issue", "WebFetch(domain:example.com)"],
	  "deny": ["Bash(git push:*)", "Bash(git reset*)"],
	  "ask": ["Bash(rm:*)"]
	}}`
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(claudeJSON), 0o600)
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o600)
	trusted, untrusted := t.TempDir(), t.TempDir()
	for _, root := range []string{trusted, untrusted} {
		os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers": {"sentry": {"type": "http", "url": "https://mcp.sentry.dev/mcp"}}}`), 0o644)
	}
	e.SetProjectTrust(ctx, trusted, true)
	e.AddProject(ctx, untrusted)

	p, err := e.PreviewClaudeImport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sources) != 3 || len(p.Missing) != 0 || !slices.Contains(p.Sources, filepath.Join(environment.Canonical(trusted), ".mcp.json")) {
		t.Fatalf("sources = %v, missing = %v", p.Sources, p.Missing)
	}
	by := map[string]ImportItem{}
	for _, it := range p.Items {
		by[it.Label] = it
	}
	gh := by["GitHub"]
	if gh.Status != "new" || gh.Destination != "mcp.yaml as github" || !slices.Equal(gh.Secrets, []string{"GITHUB_PERSONAL_ACCESS_TOKEN"}) {
		t.Errorf("github = %+v", gh)
	}
	if by["linear"].Status != "new" || !slices.Equal(by["linear"].Secrets, []string{"Authorization"}) {
		t.Errorf("linear = %+v", by["linear"])
	}
	if by["sentry"].Status != "new" || by["sentry"].server.Server.Enabled {
		t.Errorf("project server = %+v", by["sentry"])
	}
	if by["old"].Status != "unsupported" || by["db"].Status != "new" {
		t.Errorf("old = %+v, db = %+v", by["old"], by["db"])
	}
	for label, dest := range map[string]string{
		"allow Bash(npm run test:*)": "allow shell(npm run test *)",
		"allow Bash(git status)":     "allow shell(git status)",
		"allow Read(~/notes/**)":     "allow read_file(" + filepath.Join(home, "notes/**") + ")",
		"allow Edit(src/**)":         "allow edit_file(src/**), allow write_file(src/**)",
		"deny Bash(git push:*)":      "deny shell(git push *)",
	} {
		if it := by[label]; it.Status != "new" || !strings.Contains(it.Destination, dest) {
			t.Errorf("%s = %+v, want destination with %q", label, it, dest)
		}
	}
	// Claude Code reads that * as any text and a rule here does not, so the preview says so.
	if it := by["deny Bash(git reset*)"]; it.Status != "new" || !strings.Contains(it.Note, "only one at the end, after a space") {
		t.Errorf("a star with no space before it = %+v", it)
	}
	if it := by["deny Bash(git push:*)"]; it.Note != "" {
		t.Errorf("a prefix has the note %q", it.Note)
	}
	if by["allow WebFetch(domain:example.com)"].Status != "unsupported" || by["ask Bash(rm:*)"].Status != "unsupported" {
		t.Error("unsupported rules are not reported")
	}

	var keys []string
	for _, it := range p.Items {
		keys = append(keys, it.Key)
	}
	n, err := e.ApplyClaudeImport(ctx, keys)
	if err != nil || n != 11 { // 4 servers, 7 rules
		t.Fatalf("applied %d, %v", n, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, config.MCPFileName))
	if strings.Contains(string(b), "ghp_secretvalue123") || strings.Contains(string(b), "lin_secret_456") {
		t.Fatal("a secret is in mcp.yaml")
	}
	if v, err := store.Get(mcpSecretRef("github", "GITHUB_PERSONAL_ACCESS_TOKEN")); err != nil || v != "ghp_secretvalue123" {
		t.Errorf("keychain = %q, %v", v, err)
	}
	gs, _ := e.mcpServer("github")
	if gs.Env["LOG_LEVEL"] != "info" || gs.Approved != "" || !gs.Enabled || !strings.HasSuffix(gs.Source, ".claude.json") {
		t.Errorf("github server = %+v", gs)
	}
	if db, _ := e.mcpServer("db"); db.Enabled {
		t.Error("a project-only server is on for everyone")
	}
	if !slices.ContainsFunc(e.ListRules(""), func(r permission.Rule) bool { return r.Effect == permission.Deny && r.Command == "git push *" }) {
		t.Error("the deny rule was not imported")
	}

	// Again: nothing new.
	p, _ = e.PreviewClaudeImport(ctx)
	for _, it := range p.Items {
		if it.Status == "new" || it.Status == "changed" {
			t.Errorf("after import %s is %s", it.Label, it.Status)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(home, ".claude.json")); string(after) != claudeJSON {
		t.Error("~/.claude.json changed")
	}
}

// MCP-002: servers imported from ~/.claude.json run without an edit once approved: a
// stdio server gets the secret in its env back from the Keychain, and a remote one the
// secret in its header.
func TestImportedServersRunWithoutEdits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, dir := t.TempDir(), t.TempDir()
	store := secrets.NewMemory()
	e, err := Open(Options{DataDir: dir, Secrets: store, Home: home, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		s := sdk.NewServer(&sdk.Implementation{Name: "remote", Version: "1"}, nil)
		sdk.AddTool(s, &sdk.Tool{Name: "lookup"},
			func(context.Context, *sdk.CallToolRequest, struct{}) (*sdk.CallToolResult, struct{}, error) {
				return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "found"}}}, struct{}{}, nil
			})
		return s
	}, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer remote-secret-456" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	exe, _ := os.Executable()
	claudeJSON, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"local":  map[string]any{"command": exe, "env": map[string]string{"FREELOOP_MCP_TEST_SERVER": "1", "TOKEN": "local-secret-123"}},
		"remote": map[string]any{"type": "http", "url": srv.URL, "headers": map[string]string{"Authorization": "Bearer remote-secret-456"}},
	}})
	os.WriteFile(filepath.Join(home, ".claude.json"), claudeJSON, 0o600)

	p, err := e.PreviewClaudeImport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, it := range p.Items {
		keys = append(keys, it.Key)
	}
	if n, err := e.ApplyClaudeImport(ctx, keys); err != nil || n != 2 {
		t.Fatalf("applied %d, %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, config.MCPFileName)); strings.Contains(string(b), "local-secret-123") || strings.Contains(string(b), "remote-secret-456") {
		t.Fatalf("a secret is in mcp.yaml:\n%s", b)
	}
	for id, call := range map[string]struct{ tool, args, want string }{
		"local":  {"echo", `{"text":"hi"}`, "echo: hi local-secret-123"},
		"remote": {"lookup", `{}`, "found"},
	} {
		s, err := e.mcpServer(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.ApproveMCPServer(ctx, id, s.Fingerprint()); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		res, err := e.mcp.Call(ctx, id, call.tool, []byte(call.args))
		if err != nil || res.Text != call.want {
			t.Errorf("%s: %q, %v", id, res.Text, err)
		}
	}
}

// SET-003: Claude Code's documentation writes deny rules as Read(./.env). The import
// writes them without the ./, and they deny reading .env and what is under secrets/; a
// rule already saved with ./ in rules.yaml holds too.
func TestImportedDotSlashRulesMatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, dir := t.TempDir(), t.TempDir()
	e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: home, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"permissions": {"deny": ["Read(./.env)", "Read(./secrets/**)"]}}`), 0o600)
	p, err := e.PreviewClaudeImport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, it := range p.Items {
		keys = append(keys, it.Key)
		if want := map[string]string{"deny Read(./.env)": "deny read_file(.env)", "deny Read(./secrets/**)": "deny read_file(secrets/**)"}[it.Label]; want == "" || !strings.Contains(it.Destination, want) {
			t.Errorf("%s goes to %q", it.Label, it.Destination)
		}
	}
	if _, err := e.ApplyClaudeImport(ctx, keys); err != nil {
		t.Fatal(err)
	}
	if err := e.AddRule(permission.Rule{Effect: permission.Deny, Tool: "read_file", Path: "./private/**"}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, path := range []string{".env", "secrets/a/b", "private/key"} {
		c, err := e.CheckPolicy(ctx, PolicyQuery{ProjectRoot: root, Tool: "read", Path: path, Mode: "bypass"})
		if err != nil {
			t.Fatal(err)
		}
		if c.Outcome != string(permission.Denied) || c.Actor != permission.ActorRule {
			t.Errorf("reading %s: %s by %s (%s)", path, c.Outcome, c.Actor, c.Reason)
		}
	}
	if c, _ := e.CheckPolicy(ctx, PolicyQuery{ProjectRoot: root, Tool: "read", Path: "public/a", Mode: "bypass"}); c.Outcome != string(permission.Allowed) {
		t.Errorf("reading public/a: %s by %s", c.Outcome, c.Actor)
	}
}
