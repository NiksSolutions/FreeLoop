package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

func toolNames(req provider.ChatRequest) []string {
	var out []string
	for _, t := range req.Tools {
		out = append(out, t.Name)
	}
	return out
}

// HRN-003: two profiles that differ in model and tool set run side by side,
// each session getting its own model, tools, prompt and rules.
func TestProfilesRunSideBySide(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	prov := scripted.New("p", scripted.Step{Text: "hello"})
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: prov}
	e.mu.Unlock()

	if _, err := e.SaveProfile(config.Profile{
		ID: "reader", Name: "Reader", Provider: "p", Model: "small", Mode: "plan",
		SystemPrompt: "Answer like a librarian.", Tools: []string{"read_file", "grep"}, Instructions: "none",
		Rules: []permission.Rule{{Effect: permission.Deny, Tool: "shell", Command: "git push *"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveProfile(config.Profile{ID: "writer", Name: "Writer", Provider: "p", Model: "large", Effort: "max"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveProfile(config.Profile{ID: "bad", Name: "Bad", Tools: []string{"teleport"}}); err == nil {
		t.Error("saved a profile with an unknown tool")
	}
	if got := len(e.ListProfiles()); got != 3+len(config.BuiltinPresets()) { // default, reader, writer and the presets'
		t.Fatalf("profiles = %d", got)
	}

	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("Project rule: tabs."), 0o644)
	e.SetProjectTrust(ctx, root, true)
	r, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "writer"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "small" || r.Mode != "plan" || r.ProfileID != "reader" || w.Model != "large" || w.Mode != "ask" || w.ProfileID != "writer" {
		t.Fatalf("sessions = %+v / %+v", r, w)
	}
	e.Prompt(ctx, r.ID, "hi")
	e.Prompt(ctx, w.ID, "hi")
	waitIdle(t, e, ch, r.ID, w.ID)

	var reader, writer provider.ChatRequest
	for _, req := range prov.Requests() {
		switch req.Model {
		case "small":
			reader = req
		case "large":
			writer = req
		}
	}
	// Plan mode offers the read-only tools of the profile plus present_plan.
	if got := toolNames(reader); !slices.Equal(got, []string{"read_file", "grep", "present_plan"}) {
		t.Errorf("reader tools = %v", got)
	}
	if !strings.Contains(reader.System, "librarian") || strings.Contains(reader.System, "Project rule") {
		t.Errorf("reader system prompt lacks the profile prompt or has the project's instructions:\n%s", reader.System)
	}
	if len(toolNames(writer)) < 6 || writer.Effort != "max" || !strings.Contains(writer.System, "Project rule") {
		t.Errorf("writer tools = %v, effort %q", toolNames(writer), writer.Effort)
	}

	rules := e.ListRules(r.ID)
	if !slices.ContainsFunc(rules, func(x permission.Rule) bool { return x.Scope == permission.ScopeProfile && x.Command == "git push *" }) {
		t.Errorf("reader rules = %+v", rules)
	}
	if slices.ContainsFunc(e.ListRules(w.ID), func(x permission.Rule) bool { return x.Scope == permission.ScopeProfile }) {
		t.Error("writer sees the reader's profile rules")
	}

	// The project's default profile is used when none is named.
	p, _ := e.AddProject(ctx, root)
	if err := e.SetProjectProfile(ctx, p.ID, "writer"); err != nil {
		t.Fatal(err)
	}
	if s, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root}); err != nil || s.ProfileID != "writer" || s.Model != "large" {
		t.Errorf("default-profile session = %+v, %v", s, err)
	}
}

// GUI-004: a profile's slash commands are advertised to the UI and a prompt
// that starts with one sends the command's prompt, with the rest appended;
// the transcript keeps what the user typed.
func TestProfileSlashCommands(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	prov := scripted.New("p", scripted.Step{Text: "ok"})
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: prov}
	e.mu.Unlock()
	if _, err := e.SaveProfile(config.Profile{ID: "rev", Name: "Rev", Provider: "p", Model: "m",
		Commands: []config.Command{{Name: "review", Description: "Review changes", Prompt: "Review the uncommitted changes."}}}); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "rev"})
	if err != nil {
		t.Fatal(err)
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	if last := evs[len(evs)-1]; last.Type != event.AvailableCommandsUpdate || !strings.Contains(string(last.Data), `"name":"review"`) {
		t.Fatalf("last event = %s %s", last.Type, last.Data)
	}
	e.Prompt(ctx, ses.ID, "/review  focus on auth")
	waitIdle(t, e, ch, ses.ID)
	reqs := prov.Requests()
	got := reqs[len(reqs)-1].Messages[0].Parts[0].Text
	if got != "Review the uncommitted changes.\n\nfocus on auth" {
		t.Errorf("model got %q", got)
	}
	evs, _ = e.Events(ctx, ses.ID, 0, 0)
	if !slices.ContainsFunc(evs, func(ev event.Event) bool {
		return ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), "/review  focus on auth")
	}) {
		t.Error("the transcript lost what the user typed")
	}
}

// GUI-004: a profile's slash commands work on an external agent as on the built-in
// one. The engine writes the command out before the agent gets the message, the list
// shows the profile's commands with the agent's own, a profile's taking a name both
// have, and the agent's stay listed when it is started again. Found by reading on
// 2026-12-09: only the built-in harness wrote a command out, so /review reached Claude
// Code as typed, and a start replaced an agent's list with the profile's.
func TestProfileSlashCommandsOnAnExternalAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
		[]byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.CommandsVar+": \"1\"\n"), 0o600)
	e := openTest(t, dir)
	defer e.Close()
	approvePending(t, e)
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.SaveProfile(config.Profile{ID: "rev", Name: "Rev", Harness: "ref",
		Commands: []config.Command{{Name: "review", Description: "Review changes", Prompt: "Review the uncommitted changes."}}}); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "rev"})
	if err != nil {
		t.Fatal(err)
	}
	// lists are the command lists the session advertised, in order.
	lists := func() [][]event.AvailableCommand {
		evs, _ := e.Events(ctx, ses.ID, 0, 0)
		var out [][]event.AvailableCommand
		for _, ev := range evs {
			var d event.AvailableCommandsData
			if ev.Type == event.AvailableCommandsUpdate && json.Unmarshal(ev.Data, &d) == nil {
				out = append(out, d.AvailableCommands)
			}
		}
		return out
	}
	prompt := func(text string) {
		t.Helper()
		if _, err := e.Prompt(ctx, ses.ID, text); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, e, ch, ses.ID)
	}
	prompt("/review  focus on auth")
	if got := said(t, e, ses.ID); !strings.Contains(got, "got: Review the uncommitted changes.\n\nfocus on auth") {
		t.Errorf("the agent got: %s", got)
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	if !slices.ContainsFunc(evs, func(ev event.Event) bool {
		return ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), "/review  focus on auth")
	}) {
		t.Error("the transcript lost what the user typed")
	}
	all := lists()
	last := all[len(all)-1]
	if len(last) != 2 || last[0].Name != "review" || !last[0].Profile || last[0].Description != "Review changes" || last[1].Name != "status" || last[1].Profile {
		t.Errorf("listed = %+v", last)
	}
	// The agent's own command reaches it as typed.
	prompt("/status")
	if got := said(t, e, ses.ID); !strings.Contains(got, "got: /status") {
		t.Errorf("the agent got: %s", got)
	}
	// Started again, the agent's commands are listed until it advertises them anew.
	seen := len(lists())
	if err := e.RestartAgent(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	prompt("again")
	for _, l := range lists()[seen:] {
		if !slices.ContainsFunc(l, func(c event.AvailableCommand) bool { return c.Name == "status" }) || !slices.ContainsFunc(l, func(c event.AvailableCommand) bool { return c.Name == "review" && c.Profile }) {
			t.Errorf("after a restart the session listed %+v", l)
		}
	}
}

// GUI-009: the YAML editor reports problems with their line and saves a
// valid file as written, comments included.
func TestProfileYAMLEditor(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	bad := "name: Quick\nmode: plan\ntools:\n  - read_file\n  - nope\n"
	issues := e.CheckProfileYAML("quick", bad)
	if len(issues) != 1 || issues[0].Line != 5 || issues[0].Field != "tools[1]" {
		t.Fatalf("issues = %+v", issues)
	}
	if err := e.SaveProfileYAML("quick", bad); err == nil || !strings.Contains(err.Error(), "line 5") {
		t.Errorf("saving an invalid file = %v", err)
	}
	good := "# A quick profile.\nname: Quick\nmode: plan # read only\n"
	if len(e.CheckProfileYAML("quick", good)) != 0 {
		t.Fatal("a valid file has problems")
	}
	if err := e.SaveProfileYAML("quick", good); err != nil {
		t.Fatal(err)
	}
	if text, _ := e.ProfileYAML("quick"); text != good {
		t.Errorf("file = %q", text)
	}
	if p, err := e.profile("quick"); err != nil || p.Mode != "plan" {
		t.Errorf("profile = %+v, %v", p, err)
	}
	if text, _ := e.ProfileYAML("default"); !strings.Contains(text, "name: Default") {
		t.Errorf("default as YAML = %q", text)
	}
}
