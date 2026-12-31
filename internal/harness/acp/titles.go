package acp

import (
	"strings"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// callSaid is what a tool call said about itself, kept until it ends: what its later
// titles are read against, whether it runs a command and the paths it named, and what the
// agent's question about it may leave out.
type callSaid struct {
	execute bool
	paths   []string
	// title is what the call was first called, which names an MCP tool's server for
	// an agent that asks about the call later by its ID alone (ownTool, titledTool).
	title string
	// tool is the tool it uses, once the agent said (mcptool.go).
	tool calledTool
	// turn is the turn the agent reported the call in, 0 for one it did not report or whose
	// turn was stopped, and given what one of Claude Code's own tools was given (afterturn.go).
	turn  int
	given map[string]any
}

// noteCall keeps what an update says about its call, and puts the file the call is about
// in its title the way the app names files (fileTitle). An agent may name the file only in
// a call's first update and retitle the call in a later one. in is the conversation the call
// was made in, and meta the update's _meta.
func (s *session) noteCall(in *conversation, t event.Type, m, meta map[string]any) callSaid {
	if s.env == nil {
		return callSaid{}
	}
	id, _ := m["toolCallId"].(string)
	s.mu.Lock()
	if in.calling == nil {
		in.calling = map[string]callSaid{}
	}
	c, known := in.calling[id]
	if t == event.ToolCall {
		// A new call, whatever an earlier one of the same ID said.
		c, known = callSaid{turn: s.turns}, true
	}
	if kind, ok := m["kind"].(string); ok {
		c.execute = permission.Kind(kind) == permission.KindExecute
	}
	if paths := locationPaths(m["locations"]); len(paths) > 0 {
		c.paths = paths
	}
	if title, ok := m["title"].(string); ok && c.title == "" {
		c.title = title
	}
	if c.tool == (calledTool{}) {
		c.tool = markedTool(meta, m["rawInput"])
	}
	if in, ok := m["rawInput"].(map[string]any); ok && c.tool.claude != "" {
		c.given = in
	}
	if does, _ := s.gooseDoes(c.tool.goose, m["rawInput"]); does != "" && t == event.ToolCall {
		m["kind"] = string(does)
		c.execute = does == permission.KindExecute
	}
	if c.tool == (calledTool{}) && t == event.ToolCall {
		c.tool = titledTool(c.title, s.preset.MCPTitle, s.p.MCPServers)
	}
	if status, _ := m["status"].(string); status == "completed" || status == "failed" {
		if status == "completed" {
			s.after.sets(c.tool.claude, id, c.given, m["rawOutput"])
		}
		delete(in.calling, id)
	} else if known || c.execute || len(c.paths) > 0 || c.tool.said {
		// Not for an update that only retitles a call that ended.
		in.calling[id] = c
	}
	s.mu.Unlock()
	if c.tool.goose.delegates {
		s.noteDelegate(m["rawInput"])
	}
	// A command's title is the command, whatever folder the call names.
	if title, ok := m["title"].(string); ok && !c.execute {
		m["title"] = s.titleOf(title, c.paths)
	}
	return c
}

// locationPaths is the paths of an update's locations, as the agent wrote them.
func locationPaths(v any) []string {
	list, _ := v.([]any)
	var paths []string
	for _, l := range list {
		if l, ok := l.(map[string]any); ok {
			if p, _ := l["path"].(string); p != "" {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// fileTitle is title, or, when the title is one of paths written in full or by its
// last parts, that path as the app shows files: relative to root with / when it is
// inside, as git writes it, else in full. OpenCode titles a file relative to the
// folder it takes for the project, which outside a git repository is /, so on
// Windows C:\Users\me\proj\a.txt was titled Users\me\proj\a.txt, its drive cut off,
// and on macOS /Users/me/proj/a.txt Users/me/proj/a.txt. A Windows path is
// compared with either separator and without regard to case, as Windows does; the
// strings are read whatever the system the app runs on, so a test on one covers
// the others.
func fileTitle(title, root string, paths []string) string {
	t := strings.TrimSpace(title)
	if t == "" || root == "" {
		return title
	}
	win := windowsLike(root)
	t = slashed(t, win)
	r := strings.TrimSuffix(slashed(root, win), "/") + "/"
	for _, p := range paths {
		// A relative path, or one of another system, has nothing to name the file by.
		if windowsLike(p) != win || !win && !strings.HasPrefix(p, "/") {
			continue
		}
		sp := slashed(p, win)
		if !samePath(sp, t, win) && !(len(sp) > len(t) && samePath(sp[len(sp)-len(t)-1:], "/"+t, win)) {
			continue
		}
		if len(sp) > len(r) && samePath(sp[:len(r)], r, win) {
			return sp[len(r):]
		}
		return p
	}
	return title
}

// windowsLike says whether p is a Windows path: on a drive (C:\ or C:/) or a share
// (\\server\share).
func windowsLike(p string) bool {
	drive := len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z')
	return drive || strings.HasPrefix(p, `\\`)
}

// slashed writes a Windows path with /, which Windows takes as a separator too. On
// macOS and Linux a backslash is part of a name.
func slashed(p string, win bool) string {
	if win {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// samePath compares two paths as their system does: on Windows without regard to case.
func samePath(a, b string, win bool) bool {
	if win {
		return strings.EqualFold(a, b)
	}
	return a == b
}
