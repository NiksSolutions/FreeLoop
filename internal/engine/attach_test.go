package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// SES-019: files dropped on a session or chosen with Attach go by their paths. A
// picture and small text come back for the window to add as before; a larger file, or
// one that is not text, is copied into the session's folder and goes as its path (the
// user found the 256 KB limit too small, 2026-12-01).
func TestAttachFilesTakesEachKind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	root := t.TempDir()
	sid := scriptedSession(t, e, root)
	from := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(from, name)
		os.WriteFile(p, b, 0o600)
		return p
	}
	big := bytes.Repeat([]byte("id;name;value\n"), 30_000)
	got, err := e.AttachFiles(ctx, sid, []string{
		write("shot.png", []byte("\x89PNG\r\n\x1a\n")),
		write("notes.md", []byte("a note")),
		write("export.csv", big),
		write("report.pdf", []byte("%PDF-1.7\x00\x01")),
		from,
	})
	if err != nil || len(got) != 5 {
		t.Fatalf("%d files, %v", len(got), err)
	}
	if g := got[0]; g.Kind != "picture" || g.Type != "image/png" || g.Data == "" {
		t.Errorf("the picture came back as %+v", g)
	}
	if g := got[1]; g.Kind != "text" || g.Text != "a note" {
		t.Errorf("the note came back as %+v", g)
	}
	for _, g := range got[2:4] {
		if g.Kind != "copied" || g.Path != ".freeloop-attachments/"+g.Name || g.Error != "" {
			t.Errorf("%s came back as %+v", g.Name, g)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".freeloop-attachments", "export.csv")); !bytes.Equal(b, big) {
		t.Error("the copy differs from the file")
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".freeloop-attachments", ".gitignore")); !strings.Contains(string(b), "\n*\n") {
		t.Errorf("the folder does not ignore itself: %q", b)
	}
	if got[4].Kind != "" || !strings.Contains(got[4].Error, "folder") {
		t.Errorf("a folder came back as %+v", got[4])
	}

	// The same file again is the same copy; another with its name gets its own.
	again, _ := e.AttachFiles(ctx, sid, []string{filepath.Join(from, "export.csv")})
	if again[0].Path != ".freeloop-attachments/export.csv" {
		t.Errorf("attached again: %+v", again[0])
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "export.csv"), append(big[:len(big)-1], '!'), 0o600)
	second, _ := e.AttachFiles(ctx, sid, []string{filepath.Join(other, "export.csv")})
	if second[0].Path != ".freeloop-attachments/export (2).csv" {
		t.Errorf("another file with the name: %+v", second[0])
	}

	// Over the limit nothing is copied, and the message says so.
	defer func(was int64) { maxAttachBytes = was }(maxAttachBytes)
	maxAttachBytes = 300 << 10
	over, _ := e.AttachFiles(ctx, sid, []string{write("huge.log", bytes.Repeat([]byte("x"), 400<<10))})
	if over[0].Kind != "" || over[0].Error == "" {
		t.Errorf("a file over the limit came back as %+v", over[0])
	}
	if _, err := os.Stat(filepath.Join(root, ".freeloop-attachments", "huge.log")); err == nil {
		t.Error("a file over the limit was copied")
	}
	// A session working over SSH gets no copy, which would not reach the other machine.
	host, _ := e.localEnv(root, nil)
	if a := e.attachOne(host, filepath.Join(from, "report.pdf"), "build-box"); a.Kind != "" || !strings.Contains(a.Error, "build-box") {
		t.Errorf("an SSH session's copy: %+v", a)
	}
	if _, err := e.AttachFiles(ctx, sid, make([]string, maxMentions+1)); err == nil {
		t.Error("more files than a message carries were taken")
	}
}

// A copy goes to the agent as its path, which the built-in agent's model reads as a
// note, and the transcript names it; a path outside the attachments is refused.
func TestACopiedFileGoesAsItsPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	model := scripted.New("a", scripted.Step{Text: "Read it."})
	e.mu.Lock()
	e.providers.built["a"] = &configuredProvider{cfg: config.Provider{ID: "a", Name: "a", Type: "scripted"}, p: model}
	e.mu.Unlock()
	root := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "a", Model: "small"})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "data.xlsx")
	os.WriteFile(src, []byte("PK\x03\x04\x00 a workbook"), 0o600)
	got, _ := e.AttachFiles(ctx, ses.ID, []string{src})
	if got[0].Kind != "copied" {
		t.Fatalf("attached as %+v", got[0])
	}
	if _, err := e.PromptWith(ctx, ses.ID, PromptRequest{Text: "Sum the second column", Copied: []CopiedInput{{Name: got[0].Name, Path: got[0].Path}}}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	var sent strings.Builder
	for _, p := range model.Requests()[0].Messages[len(model.Requests()[0].Messages)-1].Parts {
		sent.WriteString(p.Text)
	}
	if !strings.Contains(sent.String(), `<attachment path=".freeloop-attachments/data.xlsx" bytes="16">`) || strings.Contains(sent.String(), "a workbook") {
		t.Errorf("the model was sent %q", sent.String())
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	named := false
	for _, ev := range evs {
		if ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), `"resource_link"`) && strings.Contains(string(ev.Data), "data.xlsx") {
			named = true
		}
	}
	if !named {
		t.Error("the transcript does not name the file")
	}
	os.WriteFile(filepath.Join(root, "notes.md"), []byte("x"), 0o600)
	for _, p := range []string{"notes.md", ".freeloop-attachments/../notes.md", ".freeloop-attachments/.gitignore", ".freeloop-attachments/gone.csv"} {
		if _, err := e.PromptWith(ctx, ses.ID, PromptRequest{Text: "x", Copied: []CopiedInput{{Name: "x", Path: p}}}); err == nil {
			t.Errorf("%s was sent as an attachment", p)
		}
	}
}

// An ACP agent gets a copy as a resource_link with its path and size, which every
// agent takes, not its content.
func TestAnAgentGetsACopyAsALink(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"), []byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), 0o600)
	e.loadPresets()
	e.loadProfiles()
	approvePending(t, e)
	root := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "ref", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "report.pdf")
	os.WriteFile(src, []byte("%PDF-1.7\x00 twelve"), 0o600)
	got, _ := e.AttachFiles(ctx, ses.ID, []string{src})
	if _, err := e.PromptWith(ctx, ses.ID, PromptRequest{Text: "summarise it", Copied: []CopiedInput{{Name: got[0].Name, Path: got[0].Path}}}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	var text string
	for _, ev := range evs {
		if ev.Type == event.AgentMessageChunk {
			text += string(ev.Data)
		}
	}
	if !strings.Contains(text, "link: .freeloop-attachments/report.pdf file://") || !strings.Contains(text, "report.pdf 16") {
		t.Errorf("the agent saw: %s", text)
	}
}
