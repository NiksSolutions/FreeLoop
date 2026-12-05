package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ProjectSettingsFileName is a project's .freeloop/settings.yaml (SET-002).
const ProjectSettingsFileName = "settings.yaml"

// ProjectSettings is a project's .freeloop/settings.yaml: what the repository
// suggests for its sessions. It suggests and never applies (decided 2026-12-05):
// Environment names one of the user's own environments, which the new-session
// form preselects once the project is trusted, unless the user chose a default
// environment; nothing else reads it, so a repository cannot move its sessions
// out of the environment the user starts them in.
type ProjectSettings struct {
	Version int `yaml:"version,omitempty"`
	// Environment is the ID of one of the user's environments, as the file in
	// environments/ is named.
	Environment string `yaml:"environment,omitempty"`

	// source and environmentLine place an issue about the environment.
	source          string
	environmentLine int
}

// Validate reports a setting that cannot name anything: an environment is one
// file in the app's environments/ folder, so its ID is a plain name.
func (s ProjectSettings) Validate() error {
	id := s.Environment
	if id != "" && (id == "." || id == ".." || strings.ContainsAny(id, "/\\:") || strings.TrimSpace(id) != id || strings.ContainsFunc(id, func(r rune) bool { return r < ' ' })) {
		return fmt.Errorf("%q is not an environment's ID; give the ID of one of your environments, such as sandboxed", id)
	}
	return nil
}

// EnvironmentIssue is an issue on the file's environment, saying why it is not
// suggested.
func (s ProjectSettings) EnvironmentIssue(why string) Issue {
	return Issue{File: s.source, Field: "environment", Line: s.environmentLine, Message: why}
}

// ParseProjectSettings reads a project's .freeloop/settings.yaml. Nothing in it is
// fatal: an unknown key or a value of the wrong kind is reported and the rest
// kept, and a file that cannot be read suggests nothing.
func ParseProjectSettings(b []byte, source string) (ProjectSettings, []Issue) {
	var s ProjectSettings
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var issues []Issue
	if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		var te *yaml.TypeError
		if !errors.As(err, &te) {
			return ProjectSettings{source: source}, []Issue{{File: source, Line: yamlErrorLine(err), Message: yamlMessage(err) + "; nothing in the file applies", Unreadable: true}}
		}
		// The decoder fills in what it could and lists the rest, one line each.
		for _, msg := range te.Errors {
			e := errors.New(msg)
			issues = append(issues, Issue{File: source, Line: yamlErrorLine(e), Message: yamlMessage(e) + " (ignored; the rest of the file applies)"})
		}
	}
	s.source, s.environmentLine = source, fieldLine(b, "environment")
	if err := s.Validate(); err != nil {
		issues = append(issues, s.EnvironmentIssue(err.Error()))
		s.Environment = ""
	}
	return s, issues
}
