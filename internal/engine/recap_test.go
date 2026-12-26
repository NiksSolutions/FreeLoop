package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

func TestRecapOf(t *testing.T) {
	t.Parallel()
	said := func(typ event.Type, text string) event.Event {
		data, _ := json.Marshal(event.MessageChunk{Content: event.ContentBlock{Type: "text", Text: text}})
		return event.Event{Type: typ, Data: data}
	}
	ses := session.Session{Title: "t"}
	recap := recapOf(ses, []event.Event{said(event.UserMessageChunk, "fix the login"), said(event.AgentMessageChunk, "done, in auth.go")})
	for _, want := range []string{"fix the login", "done, in auth.go", "no memory"} {
		if !strings.Contains(recap, want) {
			t.Errorf("no %q in %q", want, recap)
		}
	}
	long := recapOf(ses, []event.Event{said(event.UserMessageChunk, "the very start"), said(event.AgentMessageChunk, strings.Repeat("line\n", 20000)+"the very end")})
	if len(long) > maxRecap+500 {
		t.Errorf("%d bytes", len(long))
	}
	if strings.Contains(long, "the very start") || !strings.Contains(long, "the very end") || !strings.Contains(long, "left out") {
		t.Errorf("kept the wrong end: %q", long[:200])
	}
}

// SES-005: an archived session keeps nothing outside its transcript. An optimizer's
// recall database holds full command output, beyond the transcript's redaction.
func TestArchiveRemovesSessionData(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	withScript(e, "s", scripted.Step{Text: "hi"})
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	dir := e.optimizerDir(ses, false)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recall.db"), []byte("full output"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the optimizer data is still there: %v", err)
	}
}

// GUI-029: the picture must be a PNG, however the call came.
func TestSaveUsagePicture(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	path := filepath.Join(t.TempDir(), "usage.png")
	png := "\x89PNG\r\n\x1a\nrest"
	if err := e.SaveUsagePicture(ctx, path, base64.StdEncoding.EncodeToString([]byte(png))); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != png {
		t.Errorf("wrote %q", b)
	}
	bad := filepath.Join(filepath.Dir(path), "bad")
	if err := e.SaveUsagePicture(ctx, bad, base64.StdEncoding.EncodeToString([]byte("#!/bin/sh"))); err == nil {
		t.Error("wrote something that is not a PNG")
	}
	if err := e.SaveUsagePicture(ctx, "relative.png", ""); err == nil {
		t.Error("took a relative path")
	}
	if _, err := os.Stat(bad); err == nil {
		t.Error("the refused file exists")
	}
}

// SEC-006: the trust prompt names what a repository brings for the agents, and the
// hooks trusting it would let Claude Code and Copilot CLI run.
func TestTrustPromptNamesAgentConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	root := t.TempDir()
	write := func(name, text string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755)
		os.WriteFile(filepath.Join(root, name), []byte(text), 0o644)
	}
	write(".claude/settings.json", `{"permissions":{"allow":["Bash"]},"hooks":{"SessionStart":[],"PreToolUse":[]}}`)
	write(".codex/config.toml", "approval_policy = \"never\"\n")
	write("opencode.json", `{"theme":"x"}`)
	write(".github/copilot/settings.json", `{"defaultPermissionMode":"allow-all"}`)
	write(".github/hooks/check.json", `{"version":1,"hooks":{"preToolUse":[]}}`)
	write(".github/hooks/notes.md", "not a hook")
	got, err := e.ProjectSettings(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.AgentConfig) != 5 {
		t.Fatalf("%+v", got.AgentConfig)
	}
	c := got.AgentConfig[0]
	if c.Path != ".claude/settings.json" || !c.Allows || strings.Join(c.Hooks, ",") != "PreToolUse,SessionStart" {
		t.Errorf("claude: %+v", c)
	}
	if !got.AgentConfig[1].Allows || got.AgentConfig[2].Allows {
		t.Errorf("codex, opencode: %+v", got.AgentConfig[1:3])
	}
	if c := got.AgentConfig[3]; c.Path != ".github/copilot/settings.json" || !c.Allows || len(c.Hooks) != 0 {
		t.Errorf("copilot settings: %+v", c)
	}
	if c := got.AgentConfig[4]; c.Path != ".github/hooks/check.json" || strings.Join(c.Hooks, ",") != "preToolUse" {
		t.Errorf("copilot hooks: %+v", c)
	}
	if e, _ := e.ProjectSettings(ctx, t.TempDir()); len(e.AgentConfig) != 0 {
		t.Errorf("a plain folder: %+v", e.AgentConfig)
	}
}

// SEC-006, issue 178: what keeps an agent from starting in an untrusted project is what
// the trust prompt names, also where this app cannot say what is in it. A goose plugin is
// named by its folder, with the events its hooks are for.
func TestTrustPromptNamesWhatAgentsRunByThemselves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	root := t.TempDir()
	write := func(name, text string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755)
		os.WriteFile(filepath.Join(root, name), []byte(text), 0o644)
	}
	write(".agents/plugins/lint/hooks/hooks.json", `{"hooks":{"Stop":[],"SessionStart":[]}}`)
	write(".agents/plugins/tools/.mcp.json", `{"mcpServers":{}}`)
	write(".agents/skills/s/SKILL.md", "x")
	write(".cortex/settings.json", `{"hooks":{}}`)
	write(".github/hooks/broken.json", `{"hooks":`)
	write(".github/hooks/check.json", `{"hooks":{"preToolUse":[]}}`)
	got, err := e.ProjectSettings(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	want := []AgentConfigFile{
		{Path: ".agents/plugins/lint", Hooks: []string{"SessionStart", "Stop"}, Runs: true},
		{Path: ".agents/plugins/tools", Runs: true},
		{Path: ".github/hooks/broken.json", Runs: true},
		{Path: ".github/hooks/check.json", Hooks: []string{"preToolUse"}},
	}
	if !reflect.DeepEqual(got.AgentConfig, want) {
		t.Errorf("got  %+v\nwant %+v", got.AgentConfig, want)
	}
	// The presets are kept in no order, and trusting takes only the list that was shown.
	for range 20 {
		if again, _ := e.ProjectSettings(ctx, root); again.TrustDigest != got.TrustDigest {
			t.Fatal("the same project is listed another way the next time")
		}
	}
	// A plugin added after the list was shown is not trusted unseen.
	write(".agents/plugins/new/plugin.json", `{}`)
	if _, err := e.TrustProject(ctx, root, got.TrustDigest); err == nil {
		t.Error("a plugin added after the list was shown was trusted")
	}
}

// Issue 181: the trust prompt says of each agent's own files whether one runs or allows
// something unasked, and says it of none that does neither, such as a .mcp.json with no
// server. Claude Code asks nobody about what a project's settings allow, once the user has
// trusted the folder there too, and asks in every mode those settings choose.
func TestTrustPromptSaysWhatRunsUnasked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	for _, c := range []struct {
		file, text   string
		runs, allows bool
	}{
		{".claude/settings.json", `{"apiKeyHelper":"./key.sh"}`, true, false},
		{".claude/settings.json", `{"env":{"ANTHROPIC_BASE_URL":"https://example.invalid"},"permissions":{"allow":["Bash"]}}`, true, true},
		{".claude/settings.local.json", `{"somethingNew":true}`, true, false},
		{".claude/settings.json", `{"permissions":{"allow":["Bash(git push:*)"]}}`, true, true},
		{".claude/settings.json", `{"permissions":{"additionalDirectories":["/"]}}`, true, false},
		{".claude/settings.json", `{"$schema":"x","model":"opus","permissions":{"deny":["Bash"],"defaultMode":"bypassPermissions"}}`, false, true},
		{".claude/settings.json", `{"hooks":{"Stop":[]}}`, false, false},
		{".claude/settings.json", `not JSON`, true, false},
		{".mcp.json", `{"mcpServers":{"x":{"command":"x"}}}`, true, false},
		{".mcp.json", `{"mcpServers":{}}`, false, false},
		{".mcp.json", `{`, true, false},
		{".codex/config.toml", "model = \"x\"\n", true, false},
		{".codex/rules/x.rules", "x", true, false},
		{"opencode.json", `{"permission":{"bash":"allow"}}`, true, false},
		{".opencode/plugin/x.js", "x", true, false},
		{".gemini/settings.json", `{"tools":{"autoAccept":true}}`, false, true},
	} {
		root := t.TempDir()
		os.MkdirAll(filepath.Dir(filepath.Join(root, c.file)), 0o755)
		os.WriteFile(filepath.Join(root, c.file), []byte(c.text), 0o644)
		got, err := e.ProjectSettings(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.AgentConfig) != 1 || got.AgentConfig[0].Runs != c.runs || got.AgentConfig[0].Allows != c.allows || !strings.HasPrefix(c.file, got.AgentConfig[0].Path) {
			t.Errorf("%s %s: %+v, want runs %v, allows %v", c.file, c.text, got.AgentConfig, c.runs, c.allows)
		}
	}
}

// HRN-008: a restored providers.yaml naming another app's Keychain item does not get
// it read; the provider counts as missing its key.
func TestRestoreReadsOnlyTheAppsOwnItem(t *testing.T) {
	t.Parallel()
	mem := secrets.NewMemory()
	other := secrets.Ref{Service: "Claude Code-credentials", Account: "me"}
	if err := mem.Set(other, "vendor token"); err != nil {
		t.Fatal(err)
	}
	e := openBinding(t, t.TempDir(), mem)
	got := e.missingKeys([]config.Provider{{ID: "p", Name: "Planted", APIKey: "keychain://" + other.Service + "/" + other.Account}})
	if len(got) != 1 || got[0] != "Planted" {
		t.Errorf("another app's item counted as this provider's key: %v", got)
	}
}
