package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Hooks (EXT-005) are shell commands the app runs at points of a session's
// life, with the event as JSON on stdin. They come from config.yaml (every
// session), a profile (its sessions) and a trusted project's
// .freeloop/hooks.yaml (its sessions), in that order.
//
// The exit code decides: 0 continues; 2 blocks, with standard error as the
// reason (a pre_tool_use or permission_request hook denies the call, a
// session_start hook stops the session from starting); any other code, a
// timeout, a kill or a hook that cannot start is reported in the transcript
// and the session continues. A pre_tool_use or permission_request hook is a
// guard, and one that fails like that has not let the call through: the user
// is asked, with the reason, whatever the mode or an allow rule says. A hook
// can block but never approve: approval stays with the rules, the mode and the
// user (SEC-003).
type Hook struct {
	Event string `yaml:"event" json:"event"`
	// Match is a glob on the tool name (pre_tool_use, post_tool_use,
	// permission_request); empty matches every tool.
	Match   string `yaml:"match,omitempty" json:"match"`
	Command string `yaml:"command" json:"command"`
	// Timeout in seconds; DefaultHookTimeout when 0.
	Timeout int `yaml:"timeout,omitempty" json:"timeout"`
	// Source is where the hook came from, for the transcript.
	Source string `yaml:"-" json:"source"`
}

// Hook events.
const (
	HookSessionStart      = "session_start"
	HookPreToolUse        = "pre_tool_use"
	HookPostToolUse       = "post_tool_use"
	HookPermissionRequest = "permission_request"
)

// HookEvents lists the events in the order a tool call meets them.
var HookEvents = []string{HookSessionStart, HookPreToolUse, HookPermissionRequest, HookPostToolUse}

// DefaultHookTimeout and MaxHookTimeout bound a hook, in seconds.
const (
	DefaultHookTimeout = 30
	MaxHookTimeout     = 600
)

// HooksFileName is a project's hooks file in .freeloop/.
const HooksFileName = "hooks.yaml"

// Fingerprint identifies what a hook runs, wherever it is listed. A hook from
// the app's config files runs only after the user approved exactly this.
func (h Hook) Fingerprint() string {
	h.Source = ""
	return commandFingerprint("hook", h)
}

// ProjectHooksFingerprint identifies a project's hooks as one set, with the file
// each is in: trusting the project approves exactly this, and a set that differs
// waits for approval. "" for a project with none, which needs nothing.
func ProjectHooksFingerprint(projectID, root string, hooks []Hook) string {
	if len(hooks) == 0 {
		return ""
	}
	return commandFingerprint("project-hooks", struct {
		Project string `json:"project"`
		Root    string `json:"root"`
		Hooks   []Hook `json:"hooks"`
	}{projectID, root, hooks})
}

// commandFingerprint hashes a command's settings; kind keeps a mark for one kind
// from counting for another.
func commandFingerprint(kind string, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte(kind+"\x00"), b...))
	return hex.EncodeToString(sum[:])
}

// Validate reports the first setting that cannot work.
func (h Hook) Validate() error {
	switch {
	case !slices.Contains(HookEvents, h.Event):
		return fmt.Errorf("event %q must be one of %s", h.Event, strings.Join(HookEvents, ", "))
	case strings.TrimSpace(h.Command) == "":
		return errors.New("a hook needs a command")
	case h.Timeout < 0 || h.Timeout > MaxHookTimeout:
		return fmt.Errorf("timeout %d must be between 1 and %d seconds", h.Timeout, MaxHookTimeout)
	case h.Match != "" && h.Event == HookSessionStart:
		return errors.New("a session_start hook has no tool to match")
	}
	if _, err := path.Match(h.Match, ""); err != nil {
		return fmt.Errorf("match %q is not a valid pattern", h.Match)
	}
	return nil
}

// Matches reports whether the hook runs for event and tool.
func (h Hook) Matches(event, tool string) bool {
	if h.Event != event {
		return false
	}
	if h.Match == "" {
		return true
	}
	ok, _ := path.Match(h.Match, tool)
	return ok
}

// validateHooks drops hooks that cannot work and reports them.
func validateHooks(hooks []Hook) ([]Hook, []Issue) {
	var issues []Issue
	out := hooks[:0:0]
	for i, h := range hooks {
		if err := h.Validate(); err != nil {
			issues = append(issues, Issue{Field: fmt.Sprintf("hooks[%d]", i), Message: err.Error()})
			continue
		}
		out = append(out, h)
	}
	return out, issues
}

type hooksFile struct {
	Version int    `yaml:"version"`
	Hooks   []Hook `yaml:"hooks"`
}

// ParseHooks reads a project's .freeloop/hooks.yaml; hooks with errors are
// left out and reported.
func ParseHooks(b []byte, source string) ([]Hook, []Issue) {
	var f hooksFile
	if err := strictDecode(b, &f); err != nil {
		return nil, []Issue{{File: source, Line: yamlErrorLine(err), Message: err.Error()}}
	}
	hooks, issues := validateHooks(f.Hooks)
	for i := range issues {
		issues[i].File = source
		issues[i].Line = fieldLine(b, issues[i].Field)
	}
	for i := range hooks {
		hooks[i].Source = source
	}
	return hooks, issues
}
