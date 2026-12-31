package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// SES-008: the Markdown export shows the user's message, the agent's reply
// and each tool call with its input, output and the edit as a diff; the
// JSON export holds every event; both are written where the user chose.
func TestExport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	withScript(e, "s",
		scripted.Step{Text: "Writing it.", Calls: []scripted.Call{{Name: "write_file", Input: map[string]any{"path": "a.go", "content": "package a\n\nfunc A() int { return 1 }\n"}}}},
		scripted.Step{Calls: []scripted.Call{{Name: "edit_file", Input: map[string]any{"path": "a.go", "old_string": "return 1", "new_string": "return 2"}}}},
		scripted.Step{Text: "A now returns 2."},
	)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Change A", ProjectRoot: t.TempDir(), ProviderID: "s", Model: "m", Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "Make A return 2")
	waitIdle(t, e, ch, ses.ID)

	md, err := e.RenderExport(ctx, ses.ID, ExportMarkdown)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Change A", "## You\n\nMake A return 2", "**Agent**\n\nWriting it.", "A now returns 2.", "```diff\n", "-func A() int { return 1 }", "+func A() int { return 2 }", "```json\n", `"path": "a.go"`} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown export lacks %q:\n%s", want, md)
		}
	}
	js, err := e.RenderExport(ctx, ses.ID, ExportJSON)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Session struct{ ID string }
		Events  []json.RawMessage
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	if json.Unmarshal([]byte(js), &doc) != nil || doc.Session.ID != ses.ID || len(doc.Events) != len(evs) {
		t.Errorf("the JSON export has %d events for %d", len(doc.Events), len(evs))
	}

	path := filepath.Join(t.TempDir(), ExportFileName(ses.Title, ExportMarkdown))
	if err := e.ExportSession(ctx, ses.ID, ExportMarkdown, path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.HasSuffix(path, "change-a.md") || !strings.Contains(string(b), "# Change A") {
		t.Errorf("wrote %s: %.80q", path, b)
	}
	if err := e.ExportSession(ctx, ses.ID, ExportMarkdown, filepath.Join(e.dataDir, "x.md")); err == nil {
		t.Error("an export was written into the app's data folder")
	}
}

// An agent that goes on after its subagents says one message after another in a turn, and a
// subagent may ask in the middle of one (HRN-025).
func TestMessagesAreToldApart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "x", "ask")
	says := func(typ event.Type, id, text string) {
		e.write(ses.ID, typ, event.MessageChunk{MessageID: id, Content: event.ContentBlock{Type: "text", Text: text}})
	}
	e.write(ses.ID, event.TurnStarted, event.TurnStartedData{Own: true}) // no message says why (HRN-026)
	says(event.AgentThoughtChunk, "m1", "Two look.")
	says(event.AgentThoughtChunk, "m2", "One is back.")
	says(event.AgentMessageChunk, "m2", "The notes are ")
	e.write(ses.ID, event.PermissionRequested, map[string]any{"requestId": "perm_1", "title": "touch a", "subagent": map[string]any{"sessionId": "ses_2", "name": "Adds a"}})
	says(event.AgentMessageChunk, "m2", "still being read.")
	says(event.AgentMessageChunk, "m3", "Both are done.")
	const want = "The notes are still being read.\n\nBoth are done."
	if got := e.fullReply(ctx, ses.ID); got != want {
		t.Errorf("the last reply is %q", got)
	}
	events, err := e.Events(ctx, ses.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastReply(events); got != want {
		t.Errorf("the answer is %q", got)
	}
	if md := renderMarkdown(ses, events); !strings.Contains(md, "> The agent went on by itself.\n\n<details>") || !strings.Contains(md, "Two look.\n\nOne is back.\n\n</details>") || !strings.Contains(md, "**Agent**\n\n"+want) {
		t.Errorf("the export says:\n%s", md)
	}
}

func TestFenceOutlastsBackticks(t *testing.T) {
	t.Parallel()
	if got := fence("", "a ``` b"); !strings.HasPrefix(got, "````\n") {
		t.Errorf("fence = %q", got)
	}
}

// NFR-SEC-001: an export holds no secret the app knows, in either format: not a
// provider's key the user pasted into a message, nor an environment's secret a
// command printed.
func TestExportsHoldNoSecret(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// No watch: it reloads providers.yaml after SaveProvider, which would drop the
	// scripted provider put in after it, on a slow runner before the session starts.
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), Dev: true, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	const key, token = "sk-export-FAKE-0123456789abcdef", "ghp_export-FAKE-0123456789"
	if _, err := e.SaveProvider(SaveProviderRequest{Name: "Remote", Type: "openai_compat", BaseURL: "https://api.example.com/v1", APIKey: key}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Work", Secrets: map[string]string{"GITHUB_TOKEN": token}}); err != nil {
		t.Fatal(err)
	}
	withScript(e, "s",
		scripted.Step{Text: "Checking.", Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": "echo token=$GITHUB_TOKEN"}}}},
		scripted.Step{Text: "done"},
	)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "s", Model: "m", EnvironmentID: "work"})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	approveAll(e, stop)
	e.Prompt(ctx, ses.ID, "my key is "+key+", check the token")
	waitIdle(t, e, ch, ses.ID)

	for _, format := range []string{ExportMarkdown, ExportJSON} {
		text, err := e.RenderExport(ctx, ses.ID, format)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, key) || strings.Contains(text, token) || !strings.Contains(text, "token=[REDACTED]") || !strings.Contains(text, "my key is [REDACTED]") {
			t.Errorf("the %s export:\n%s", format, text)
		}
		path := filepath.Join(t.TempDir(), ExportFileName(ses.Title, format))
		if err := e.ExportSession(ctx, ses.ID, format, path); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); strings.Contains(string(b), key) || strings.Contains(string(b), token) {
			t.Errorf("the %s file holds a secret", format)
		}
	}
}
