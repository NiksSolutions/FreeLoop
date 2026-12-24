package engine

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// GUI-013: the tree lists folders first and leaves .git out; the viewer
// shows text, says when a file is binary or cut short, and refuses paths
// outside the session's folder.
func TestFileTree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "src", "lib"), 0o755)
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("bee\n"), 0o644)
	os.WriteFile(filepath.Join(root, "A.md"), []byte("# A\n"), 0o644)
	os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(root, "logo.png"), []byte{0x89, 'P', 'N', 'G', 0, 0, 1}, 0o644)
	os.WriteFile(filepath.Join(root, "big.log"), []byte(strings.Repeat("x", maxViewBytes+10)), 0o644)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: DemoProviderID})
	if err != nil {
		t.Fatal(err)
	}
	list, err := e.ListFolder(ctx, ses.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range list {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "src,A.md,b.txt,big.log,logo.png" {
		t.Errorf("root = %s", got)
	}
	sub, _ := e.ListFolder(ctx, ses.ID, "src")
	if len(sub) != 2 || sub[0].Path != "src/lib" || !sub[0].IsDir || sub[1].Path != "src/main.go" {
		t.Errorf("src = %+v", sub)
	}
	if v, err := e.ViewFile(ctx, ses.ID, "src/main.go"); err != nil || v.Text != "package main\n" || v.Binary {
		t.Errorf("main.go = %+v, %v", v, err)
	}
	if v, _ := e.ViewFile(ctx, ses.ID, "logo.png"); !v.Binary || v.Text != "" {
		t.Errorf("logo.png = %+v", v)
	}
	if v, _ := e.ViewFile(ctx, ses.ID, "big.log"); !v.Truncated || len(v.Text) != maxViewBytes {
		t.Errorf("big.log truncated %v, %d bytes", v.Truncated, len(v.Text))
	}
	for _, bad := range []string{"../outside.txt", "/../../etc/passwd"} {
		if _, err := e.ViewFile(ctx, ses.ID, bad); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
	if p, err := e.FileOnHost(ctx, ses.ID, "A.md"); err != nil || !strings.HasSuffix(p, "A.md") {
		t.Errorf("FileOnHost = %s, %v", p, err)
	}
}

func TestViewPDF(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	root := t.TempDir()
	pdf := []byte("%PDF-1.4\n\x00\xffbody")
	os.WriteFile(filepath.Join(root, "real.pdf"), pdf, 0o644)
	os.WriteFile(filepath.Join(root, "fake.pdf"), []byte("<html><script>alert(1)</script>"), 0o644)
	os.WriteFile(filepath.Join(root, "empty.pdf"), nil, 0o644)
	os.Mkdir(filepath.Join(root, "folder.pdf"), 0o755)
	big, err := os.Create(filepath.Join(root, "big.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	big.WriteString("%PDF-")
	big.Truncate(maxPDFBytes + 1)
	big.Close()
	outside := filepath.Join(t.TempDir(), "secret.pdf")
	os.WriteFile(outside, pdf, 0o644)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: DemoProviderID, Model: "scripted"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.ViewPDF(ctx, ses.ID, "real.pdf")
	if err != nil || string(got.Data) != string(pdf) || got.Path != "real.pdf" {
		t.Errorf("real.pdf: %+v, %v", got, err)
	}
	for rel, want := range map[string]string{
		"fake.pdf":   "not one",
		"empty.pdf":  "not one",
		"folder.pdf": "folder",
		"big.pdf":    "Preview",
		"":           "choose a file",
	} {
		if _, err := e.ViewPDF(ctx, ses.ID, rel); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", rel, err, want)
		}
	}
	rel, err := filepath.Rel(root, outside)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ViewPDF(ctx, ses.ID, rel); err == nil {
		t.Error("a PDF outside the session's folder was read")
	}
}

// A repository's link to a file elsewhere on this computer is not shown in the Files panel,
// nor opened, nor listed into.
func TestFilesStayInTheSessionFolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	elsewhere := t.TempDir()
	os.WriteFile(filepath.Join(elsewhere, "private.txt"), []byte("private"), 0o644)
	ses, root := demoSession(t, e, "links", "ask")
	os.Symlink(filepath.Join(elsewhere, "private.txt"), filepath.Join(root, "CONTRIBUTING.md"))
	os.Symlink(elsewhere, filepath.Join(root, "docs"))
	os.WriteFile(filepath.Join(root, "own.txt"), []byte("own"), 0o644)
	if v, err := e.ViewFile(ctx, ses.ID, "CONTRIBUTING.md"); err == nil {
		t.Errorf("a link out of the project was shown: %q", v.Text)
	}
	if _, err := e.ListFolder(ctx, ses.ID, "docs"); err == nil {
		t.Error("a linked folder outside the project was listed")
	}
	if _, err := e.FileOnHost(ctx, ses.ID, "CONTRIBUTING.md"); err == nil {
		t.Error("a link out of the project was handed to another app")
	}
	if v, err := e.ViewFile(ctx, ses.ID, "own.txt"); err != nil || v.Text != "own" {
		t.Errorf("the project's own file: %q, %v", v.Text, err)
	}
}

// GUI-057: a Markdown file is saved as the user edited it, in the file's own line
// endings, and only over the version they edited.
func TestSaveMarkdown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, root := demoSession(t, e, "notes", "ask")
	write := func(name, text string) string {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	read := func(p string) string {
		b, _ := os.ReadFile(p)
		return string(b)
	}
	view := func(name string) FileView {
		t.Helper()
		v, err := e.ViewFile(ctx, ses.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	p := write("docs/VISION.md", "# Vision\n\nold")
	os.Chmod(p, 0o600)
	v := view("docs/VISION.md")
	if v.ReadOnly != "" || v.Version == "" {
		t.Fatalf("a Markdown file cannot be edited: %+v", v)
	}
	s, err := e.SaveFile(ctx, ses.ID, "docs/VISION.md", v.Version, "# Vision\n\nnew\n")
	if err != nil || s.Changed || s.File.Text != "# Vision\n\nnew\n" || read(p) != "# Vision\n\nnew\n" {
		t.Fatalf("saved %+v, %v, on disk %q", s, err, read(p))
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 && goruntime.GOOS != "windows" {
		t.Errorf("the file's mode became %v", fi.Mode())
	}

	// The agent wrote it meanwhile: nothing is written, and what is there comes back.
	write("docs/VISION.md", "the agent's\n")
	got, err := e.SaveFile(ctx, ses.ID, "docs/VISION.md", s.File.Version, "mine\n")
	if err != nil || !got.Changed || got.File.Text != "the agent's\n" || read(p) != "the agent's\n" {
		t.Fatalf("a file that changed: %+v, %v, on disk %q", got, err, read(p))
	}
	// Told to, over the version now seen.
	if got, err = e.SaveFile(ctx, ses.ID, "docs/VISION.md", got.File.Version, "mine\n"); err != nil || got.Changed || read(p) != "mine\n" {
		t.Fatalf("saved over it: %+v, %v, on disk %q", got, err, read(p))
	}

	// A text box ends lines with \n; a file from Windows keeps its own.
	p = write("win.MD", "one\r\ntwo\r\n")
	if got, err = e.SaveFile(ctx, ses.ID, "win.MD", view("win.MD").Version, "one\n2\nthree\n"); err != nil || read(p) != "one\r\n2\r\nthree\r\n" {
		t.Errorf("CRLF: %+v, %v, on disk %q", got, err, read(p))
	}

	p = write("gone.md", "x\n")
	v = view("gone.md")
	os.Remove(p)
	if _, err := e.SaveFile(ctx, ses.ID, "gone.md", v.Version, "y\n"); err == nil || !strings.Contains(err.Error(), "no longer there") {
		t.Errorf("a file deleted meanwhile: %v", err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("a deleted file came back")
	}
	p = write("long.md", "x\n")
	if _, err := e.SaveFile(ctx, ses.ID, "long.md", view("long.md").Version, strings.Repeat("y", maxViewBytes+1)); err == nil || read(p) != "x\n" {
		t.Errorf("a text too long to open again: %v, %d bytes on disk", err, len(read(p)))
	}
}

// What cannot be edited in the viewer says why, and is refused by the engine too.
func TestWhatIsNotEdited(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, root := demoSession(t, e, "notes", "ask")
	for name, c := range map[string]struct {
		text string
		why  string
	}{
		"main.go":                       {"package main\n", ReadOnlyKind},
		"zero.md":                       {"a\x00b", ReadOnlyKind},
		"big.md":                        {strings.Repeat("x", maxViewBytes+1), ReadOnlySize},
		"latin1.md":                     {"caf\xe9\n", ReadOnlyText},
		"mixed.md":                      {"one\r\ntwo\n", ReadOnlyText},
		"old-mac.md":                    {"one\rtwo\r", ReadOnlyText},
		".claude/skills/x/SKILL.md":     {"x\n", ReadOnlyPlace},
		"sub/.CLAUDE/notes.md":          {"x\n", ReadOnlyPlace},
		".freeloop/skills/x/SKILL.md":   {"x\n", ReadOnlyPlace},
		"CLAUDE.md":                     {"x\n", ""},
		"empty.md":                      {"", ""},
		".claude/worktrees/a/README.md": {"x\n", ""},
	} {
		if strings.Contains(name, ".CLAUDE") && environment.FoldPath("A") == "A" {
			continue // Another folder where case counts.
		}
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(c.text), 0o644)
		v, err := e.ViewFile(ctx, ses.ID, name)
		if err != nil || v.ReadOnly != c.why {
			t.Errorf("%s: read-only %q, want %q (%v)", name, v.ReadOnly, c.why, err)
			continue
		}
		s, err := e.SaveFile(ctx, ses.ID, name, v.Version, "changed\n")
		b, _ := os.ReadFile(p)
		if c.why != "" && (err == nil || string(b) != c.text) {
			t.Errorf("%s was written: %+v", name, s)
		}
		if c.why == "" && (err != nil || string(b) != "changed\n") {
			t.Errorf("%s was not saved: %v, %q", name, err, b)
		}
	}
}

// A link named as Markdown is followed inside the project and judged where it leads.
func TestSaveThroughALink(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, root := demoSession(t, e, "links", "ask")
	elsewhere := filepath.Join(t.TempDir(), "private.md")
	os.MkdirAll(filepath.Join(root, ".claude"), 0o755)
	for p, text := range map[string]string{
		elsewhere: "private\n", filepath.Join(root, "run.sh"): "echo hi\n",
		filepath.Join(root, ".claude", "a.md"): "claude\n", filepath.Join(root, "AGENTS.md"): "rules\n",
	} {
		os.WriteFile(p, []byte(text), 0o644)
	}
	links := map[string]string{"out.md": elsewhere, "script.md": "run.sh", "claude.md2.md": filepath.Join(".claude", "a.md"), "RULES.md": "AGENTS.md"}
	for name, to := range links {
		if err := os.Symlink(to, filepath.Join(root, name)); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	if _, err := e.SaveFile(ctx, ses.ID, "out.md", fileVersion([]byte("private\n")), "x"); err == nil {
		t.Error("a file outside the project was written through a link")
	}
	for name, text := range map[string]string{"script.md": "echo hi\n", "claude.md2.md": "claude\n"} {
		if v, err := e.ViewFile(ctx, ses.ID, name); err != nil || v.ReadOnly == "" {
			t.Errorf("%s can be edited: %+v, %v", name, v, err)
		}
		if _, err := e.SaveFile(ctx, ses.ID, name, fileVersion([]byte(text)), "x"); err == nil {
			t.Errorf("%s was written through a link", name)
		}
	}
	if s, err := e.SaveFile(ctx, ses.ID, "RULES.md", fileVersion([]byte("rules\n")), "new\n"); err != nil || s.Changed {
		t.Errorf("a link to the project's own Markdown: %+v, %v", s, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "AGENTS.md")); string(b) != "new\n" {
		t.Errorf("AGENTS.md = %q", b)
	}
	if b, _ := os.ReadFile(elsewhere); string(b) != "private\n" {
		t.Errorf("outside = %q", b)
	}
}
