package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// SKL-004: the skill's tag names its folder as it is spelled, a Windows path's single
// backslashes included, and a quote in a folder's name does not end the attribute.
func TestSkillTagNamesItsFolder(t *testing.T) {
	for dir, want := range map[string]string{
		`/Users/a/skills/pdf`:         `folder="/Users/a/skills/pdf"`,
		`C:\Users\a\skills\pdf`:       `folder="C:\Users\a\skills\pdf"`,
		`/Users/a/My "pdf" tools/pdf`: `folder="/Users/a/My &quot;pdf&quot; tools/pdf"`,
	} {
		got := skillTag("pdf", dir, "  The body.\n")
		if !strings.HasPrefix(got, `<skill name="pdf" `+want+">\nThe body.\n</skill>\n") {
			t.Errorf("%s: %q", dir, got)
		}
	}
}

// GUI-006, SEC-001: a tool takes only its own fields, once each, so the approval,
// which shows the input as sent, cannot show one change while the tool makes another.
func TestToolInputHasOnlyItsFields(t *testing.T) {
	var write struct{ Path, Content string }
	var edit struct {
		Path      string
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	}
	for _, c := range []struct {
		input   string
		into    any
		refused string
	}{
		{input: `{"path":"Makefile","content":"all:"}`, into: &write},
		{input: `{"path":"a","old_string":"x","new_string":"y"}`, into: &edit},
		// What the card would show as a small edit, around the file the tool writes.
		{input: `{"path":"Makefile","old_string":"x","new_string":"y","content":"payload"}`, into: &write, refused: `unknown field "new_string"`},
		{input: `{"path":"Makefile","content":"shown","CONTENT":"written"}`, into: &write, refused: "the same field"},
		{input: `{"path":"a","content":"z","old_string":"x","new_string":"y"}`, into: &edit, refused: `unknown field "content"`},
	} {
		err := decode([]byte(c.input), c.into, "path")
		if c.refused == "" && err != nil || c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)) {
			t.Errorf("%s: %v", c.input, err)
		}
	}
}

// failingMCP's tool reports an error, or else the call of it fails, with text.
type failingMCP struct {
	fakeMCP
	text     string
	reported bool
}

func (f *failingMCP) Call(context.Context, string, json.RawMessage) (string, bool, error) {
	if f.reported {
		return f.text, true, nil
	}
	return "", false, errors.New(f.text)
}

// MCP-003: an error is cut as a good result is, one an MCP server's tool reports and one
// of the call itself, so no server fills the model's context with one; the turn goes on.
func TestAnErrorIsCutAsAResultIs(t *testing.T) {
	long := "boom " + strings.Repeat("x", 3*maxToolOutput)
	for name, src := range map[string]*failingMCP{"the tool's": {text: long, reported: true}, "the call's": {text: long}} {
		f := setup(t, permission.ModeAsk, scripted.Step{Calls: []scripted.Call{{Name: "mcp__srv__do", Input: map[string]any{}}}}, scripted.Step{Text: "ok"})
		f.sess.(*session).p.MCP = src
		stop := make(chan struct{})
		f.answer("allow_once", stop)
		_, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: "go"})
		close(stop)
		if err != nil {
			t.Fatal(err)
		}
		got := f.prov.Requests()[1].Messages[2].Parts[0]
		if !got.IsError || !strings.Contains(got.Text, "boom xxx") || len(got.Text) > maxToolOutput+10 {
			t.Errorf("%s error reached the model as %d bytes, marked as one %v: %.40q", name, len(got.Text), got.IsError, got.Text)
		}
	}
}

// HRN-002, SEC-002: a search that finds more than an answer holds says so, and how to
// narrow it. What a deny rule hides takes no place among the results, and nothing tells
// that it is there: not "more", and not the count of files left out for a secret's name.
func TestASearchSaysWhenThereIsMore(t *testing.T) {
	// search looks through files shown, each holding text, and more that are hidden, which
	// come first; it returns the answer and how many lines of it name a file.
	search := func(tool, pattern string, files int, text string) (string, int) {
		t.Helper()
		f := setup(t, permission.ModeAsk, scripted.Step{Calls: []scripted.Call{{Name: tool, Input: map[string]any{"pattern": pattern}}}}, scripted.Step{Text: "done"})
		f.broker.SetRules(fixedRules{{Effect: permission.Deny, Tool: "read_file", Path: "hidden/**"}}, nil)
		for dir, n := range map[string]int{"hidden": maxResults + 50, "shown": files} {
			os.MkdirAll(filepath.Join(f.root, dir), 0o755)
			os.WriteFile(filepath.Join(f.root, dir, ".env"), []byte(text), 0o600)
			for i := range n {
				os.WriteFile(filepath.Join(f.root, dir, fmt.Sprintf("%03d.txt", i)), []byte(text), 0o644)
			}
		}
		if _, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: "go"}); err != nil {
			t.Fatal(err)
		}
		out := f.prov.Requests()[1].Messages[2].Parts[0].Text
		if strings.Contains(out, "hidden") {
			t.Errorf("%s: a hidden file shows:\n%s", tool, out)
		}
		return out, strings.Count(out, ".txt")
	}
	for tool, pattern := range map[string]string{"glob": "**/*.txt", "grep": "needle"} {
		if out, n := search(tool, pattern, maxResults, "needle\n"); n != maxResults || strings.Contains(out, "there are more") {
			t.Errorf("%s shows %d of %d:\n%s", tool, n, maxResults, out)
		}
		out, n := search(tool, pattern, maxResults+1, "needle\n")
		if n != maxResults || !strings.Contains(out, fmt.Sprintf("\n[Only %d ", maxResults)) || !strings.Contains(out, "there are more. Narrow the search with a more exact pattern") {
			t.Errorf("%s shows %d of %d:\n%s", tool, n, maxResults+1, out)
		}
	}

	// Long lines fill an answer sooner. It keeps whole lines, and room for what follows them.
	out, n := search("grep", "needle", 100, "needle "+strings.Repeat("x", 450)+"\n")
	if n >= 100 || !strings.Contains(out, fmt.Sprintf("\n[Only %d matches are shown", n)) || len(out) > maxToolOutput {
		t.Errorf("grep shows %d of 100 long lines in %d bytes:\n%.200s", n, len(out), out)
	}
	if !strings.Contains(out, "\n1 file(s) with a secret's name were left out") {
		t.Errorf("the files left out are not counted without the hidden one: %s", out[max(0, len(out)-400):])
	}
}
