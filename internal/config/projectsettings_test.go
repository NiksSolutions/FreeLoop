package config

import (
	"strings"
	"testing"
)

// SET-002: a project's .freeloop/settings.yaml names an environment; what is wrong in
// it is reported, never fatal, and the rest of the file kept.
func TestParseProjectSettings(t *testing.T) {
	const file = ".freeloop/settings.yaml"
	s, issues := ParseProjectSettings([]byte("version: 1\nenvironment: sandboxed\n"), file)
	if s.Environment != "sandboxed" || len(issues) != 0 {
		t.Fatalf("settings = %+v, issues = %+v", s, issues)
	}
	if is := s.EnvironmentIssue("why"); is.File != file || is.Field != "environment" || is.Line != 2 || is.Message != "why" {
		t.Errorf("environment issue = %+v", is)
	}
	if s, issues := ParseProjectSettings(nil, file); s.Environment != "" || len(issues) != 0 {
		t.Errorf("empty file = %+v, %+v", s, issues)
	}

	// An unknown key is reported on its line, and the environment still read.
	s, issues = ParseProjectSettings([]byte("environment: docker\nmode: bypass\nprofile: loose\n"), file)
	if s.Environment != "docker" || len(issues) != 2 || issues[0].Line != 2 || !strings.Contains(issues[0].Message, `unknown field "mode"`) || issues[0].File != file || issues[0].Unreadable {
		t.Errorf("unknown keys = %+v, %+v", s, issues)
	}
	// A value of the wrong kind suggests nothing.
	s, issues = ParseProjectSettings([]byte("environment: [local, sandboxed]\n"), file)
	if s.Environment != "" || len(issues) != 1 || issues[0].Unreadable {
		t.Errorf("a list = %+v, %+v", s, issues)
	}
	// A file that cannot be read suggests nothing and says so.
	s, issues = ParseProjectSettings([]byte("environment: [\n"), file)
	if s.Environment != "" || len(issues) != 1 || !issues[0].Unreadable || !strings.Contains(issues[0].Message, "nothing in the file applies") {
		t.Errorf("broken YAML = %+v, %+v", s, issues)
	}
	// An ID is a file's name in environments/, never a path.
	for _, bad := range []string{"../local", "a/b", `a\b`, "..", " local", "c:x"} {
		b := "environment: '" + bad + "'\n"
		s, issues := ParseProjectSettings([]byte(b), file)
		if s.Environment != "" || len(issues) != 1 || issues[0].Field != "environment" || issues[0].Line != 1 {
			t.Errorf("%q = %+v, %+v", bad, s, issues)
		}
	}
}
