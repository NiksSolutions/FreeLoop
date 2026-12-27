package skill

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

type allow struct{}

func (allow) CheckRead(string) error  { return nil }
func (allow) CheckWrite(string) error { return nil }

func tree(t *testing.T, files map[string]string) (FS, string) {
	t.Helper()
	root := t.TempDir()
	for p, body := range files {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(body), 0o644)
	}
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: allow{}})
	if err != nil {
		t.Fatal(err)
	}
	return env.FS(), env.Root()
}

// SKL-001: a skill written for Claude Code, with fields beyond the spec and
// a comma-separated allowed-tools, loads unchanged.
func TestDiscoverAndParse(t *testing.T) {
	fs, root := tree(t, map[string]string{
		"skills/pdf-tools/SKILL.md":           "---\nname: pdf-tools\ndescription: Fill and merge PDF forms.\nallowed-tools: Read, Bash(python:*)\nargument-hint: <file>\nmetadata:\n  version: 2\n---\n\n# PDF tools\n\nRun scripts/fill.py.\n",
		"skills/pdf-tools/scripts/fill.py":    "print('x')\n",
		"skills/pdf-tools/references/spec.md": "spec",
		"skills/no-name/SKILL.md":             "---\ndescription: Uses the folder name.\n---\nBody\n",
		"skills/wrong/SKILL.md":               "---\nname: other\ndescription: x\n---\n",
		"skills/nodesc/SKILL.md":              "---\nname: nodesc\n---\n",
		"skills/Bad_Name/SKILL.md":            "---\ndescription: x\n---\n",
		"skills/plain-folder/readme.md":       "not a skill",
	})
	list, issues := Discover(fs, "skills", SourceApp, filepath.Join(root, "skills"))
	var names []string
	for _, s := range list {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"no-name", "pdf-tools"}) {
		t.Fatalf("skills = %v, issues = %v", names, issues)
	}
	if len(issues) != 3 {
		t.Errorf("issues = %v", issues)
	}
	pdf := list[1]
	if pdf.Description != "Fill and merge PDF forms." || !slices.Equal(pdf.AllowedTools, []string{"Read", "Bash(python:*)"}) || pdf.Metadata["version"] != "2" {
		t.Errorf("pdf-tools = %+v", pdf)
	}
	body, err := Body(fs, pdf)
	if err != nil || !strings.HasPrefix(body, "# PDF tools") || strings.Contains(body, "description:") {
		t.Errorf("body = %q, %v", body, err)
	}
	if files := Files(fs, pdf, 10); !slices.Equal(files, []string{"references/spec.md", "scripts/fill.py"}) {
		t.Errorf("files = %v", files)
	}
}

func TestMergePrecedence(t *testing.T) {
	a := []Skill{{Name: "x", Source: SourceFreeloop}, {Name: "y", Source: SourceFreeloop}}
	b := []Skill{{Name: "x", Source: SourceApp}, {Name: "z", Source: SourceApp}}
	got := Merge(a, b)
	if len(got) != 3 || got[0].Source != SourceFreeloop || got[2].Name != "z" {
		t.Errorf("merge = %+v", got)
	}
}

func TestSplitNeedsFrontmatter(t *testing.T) {
	for _, in := range []string{"# no frontmatter", "---\nname: x\n"} {
		if _, _, err := Split([]byte(in)); err == nil {
			t.Errorf("Split(%q) accepted", in)
		}
	}
	if f, b, err := Split([]byte("\ufeff---\r\nname: x\r\n---\r\nbody\r\n")); err != nil || string(f) != "name: x" || string(b) != "body\n" {
		t.Errorf("CRLF and BOM: %q %q %v", f, b, err)
	}
}

// SEC-015, issue 182: an agent that reads skills by itself would run what a skill's
// allowed-tools name, or its hooks approve, without asking. The copy it is handed has
// neither, however they are spelled, and is otherwise what the user has. One that cannot be
// told to be free of them is not handed over.
func TestWithoutGrants(t *testing.T) {
	const rest = "\nDo it.\n\n---\nallowed-tools: text of the skill\n"
	for _, c := range []struct{ name, front, want string }{
		{"plain", "name: a\ndescription: \"A: b\"  # mine\n", "name: a\ndescription: \"A: b\"  # mine\n"},
		{"a list", "name: a\nallowed-tools:\n  - Bash(git *)\n  - Read\ndescription: d\n", "name: a\ndescription: d\n"},
		{"in one line", "allowed-tools: Bash(git *), Read\nname: a\ndescription: d\nmetadata:\n  allowed-tools: \"1.0\"\n", "name: a\ndescription: d\nmetadata:\n    allowed-tools: \"1.0\"\n"},
		{"hooks", "name: a\ndescription: |\n  two\n  lines\nhooks:\n  PreToolUse:\n    - matcher: Bash\n", "name: a\ndescription: |\n    two\n    lines\n"},
		{"in another spelling", "name: a\ndescription: d\nAllowed_Tools: Bash\nallowedTools: Bash\n\"allowed-tools\": Bash\n", "name: a\ndescription: d\n"},
		{"behind an alias", "name: a\ndescription: d\nmetadata: {k: &k allowed-tools}\n*k : Bash\n", ""},
		{"merged in", "name: a\ndescription: d\nmetadata: &m {allowed-tools: Bash}\n<<: *m\n", ""},
		{"broken", "name: [a\n", ""},
	} {
		got, err := WithoutGrants([]byte("---\n" + c.front + "---\n" + rest))
		if c.want == "" {
			if err == nil {
				t.Errorf("%s: want an error, got\n%s", c.name, got)
			}
			continue
		}
		if want := "---\n" + c.want + "---\n" + rest; err != nil || string(got) != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.name, err, got, want)
		}
	}
	// With Windows' line ends the header is found as well.
	if got, err := WithoutGrants([]byte("---\r\nname: a\r\nallowed-tools: Bash\r\n---\r\nDo it.\r\n")); err != nil || strings.Contains(string(got), "Bash") || !strings.Contains(string(got), "Do it.") {
		t.Errorf("with CRLF: %v\n%s", err, got)
	}
}
