package builtin

import (
	"strings"
	"testing"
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
