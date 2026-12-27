package acp

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// The user's deny rules for an agent on the Claude Agent SDK (SEC-002, issue 186). A rule here
// is judged when the agent asks, and Claude Code asks nobody in its auto mode, about commands
// it knows to only read, or about a call that a hook of the user's allows. So it gets the deny
// rules as it starts, as an administrator's: those hold there too.

// PassedOn are the deny rules among rules as an agent with this preset gets them when it
// starts in root, and those it has no word for, which hold only for what it asks about. A rule
// that no call of an agent's own matches here, such as one on a tool of the built-in agent's,
// is in neither.
func PassedOn(preset config.HarnessPreset, rules []permission.Rule, root string) (passed []string, left []permission.Rule) {
	if !preset.TakesRules() {
		return nil, nil
	}
	for _, r := range rules {
		if r.Effect != permission.Deny {
			continue
		}
		own, ok := claudeRules(r, root)
		if !ok {
			left = append(left, r)
			continue
		}
		passed = withRules(passed, own, "")
	}
	// Read with a path is about searching there too, so a rule on that alone is left only
	// where none closes reading: importing one of Claude Code's makes a rule of each.
	reads := func(r permission.Rule) bool {
		ok, _ := path.Match(r.Tool, "read_file")
		return ok
	}
	left = slices.DeleteFunc(left, func(l permission.Rule) bool {
		return l.Path != "" && !reads(l) && slices.ContainsFunc(rules, func(r permission.Rule) bool {
			return reads(r) && r.Effect == l.Effect && r.Path == l.Path && r.Literal == l.Literal
		})
	})
	return passed, left
}

// claudeRules spells one deny rule in Claude Code's words, tried with the pinned version. The
// tools are those whose calls the rule matches when the agent asks about them (toolName).
func claudeRules(r permission.Rule, root string) (out []string, ok bool) {
	names := func(tool string) bool {
		ok, _ := path.Match(r.Tool, tool)
		return ok
	}
	switch {
	case r.Command != "":
		if !names("shell") {
			return nil, true
		}
		if r.Command == "*" && !r.Literal {
			return []string{"Bash"}, true
		}
		// It reads a * anywhere as any text, and has no way to write one that is only itself.
		command := r.Command
		if !r.Literal {
			command = strings.TrimSuffix(command, " *")
		}
		if strings.ContainsAny(command, "*\\\n") {
			return nil, false
		}
		return []string{"Bash(" + r.Command + ")"}, true
	case r.Path != "":
		var tools []string
		if names("read_file") {
			tools = append(tools, "Read")
		}
		// A rule on a path that names one way to write a file holds for the other too, and
		// Edit with a path is every tool that writes one.
		if names("edit_file") || names("write_file") {
			tools = append(tools, "Edit")
		}
		if len(tools) == 0 {
			return nil, !names("grep")
		}
		// What a pattern reads as more than itself may be meant as it is: in a literal rule,
		// or in the name of the session's folder, which a relative path starts from.
		asIs := r.Literal || !filepath.IsAbs(r.Path) && strings.ContainsAny(root, "*?[")
		for _, p := range r.PathSpellings(root) {
			if strings.Contains(p, `\`) || asIs && strings.ContainsAny(p, "*?[") {
				return nil, false
			}
			for _, tool := range tools {
				out = append(out, tool+"("+fromTop(p)+")")
			}
		}
		return out, true
	case r.Tool == "*":
		return []string{"*"}, true
	case strings.HasPrefix(r.Tool, "mcp__"):
		return []string{r.Tool}, !strings.ContainsAny(r.Tool, `?[\`)
	}
	for _, t := range []struct {
		name string
		own  []string
	}{
		{"shell", []string{"Bash"}},
		// Without a path, Edit is that tool alone.
		{"edit_file", []string{"Edit", "Write", "NotebookEdit"}},
		{"read_file", []string{"Read"}},
		{"grep", []string{"Grep", "Glob"}},
		{"acp:fetch", []string{"WebFetch", "WebSearch"}},
	} {
		if names(t.name) {
			out = append(out, t.own...)
		}
	}
	// A pattern may name MCP tools as well, in a way it does not have.
	return out, !permission.DeniesSomeMCPTool(r)
}

// fromTop spells an absolute path as Claude Code's rules do, with two slashes from the top of
// the disk: /etc is //etc, and C:/Users/me is //c/Users/me.
func fromTop(p string) string {
	if len(p) > 1 && p[1] == ':' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return "/" + p
}
