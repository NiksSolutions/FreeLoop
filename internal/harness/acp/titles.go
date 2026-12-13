package acp

import (
	"strings"

	"github.com/FinanceNik/Freeloop/internal/permission"
)

// callFiles is what a tool call said about itself that its later titles are read
// against: whether it runs a command, and the paths it named.
type callFiles struct {
	execute bool
	paths   []string
	// title is what the call was first called, which names an MCP tool's server for
	// an agent that asks about the call later by its ID alone (ownTool).
	title string
}

// nameFile puts the file a tool call is about in its title the way the app names
// files (fileTitle). An agent may name the file only in a call's first update and
// retitle the call in a later one, so what each call named is kept until it ends.
func (s *session) nameFile(m map[string]any) {
	if s.env == nil {
		return
	}
	id, _ := m["toolCallId"].(string)
	s.mu.Lock()
	if s.files == nil {
		s.files = map[string]callFiles{}
	}
	c := s.files[id]
	if kind, ok := m["kind"].(string); ok {
		c.execute = permission.Kind(kind) == permission.KindExecute
	}
	if paths := locationPaths(m["locations"]); len(paths) > 0 {
		c.paths = paths
	}
	if title, ok := m["title"].(string); ok && c.title == "" {
		c.title = title
	}
	if status, _ := m["status"].(string); status == "completed" || status == "failed" {
		delete(s.files, id)
	} else if c.execute || len(c.paths) > 0 {
		s.files[id] = c
	}
	s.mu.Unlock()
	// A command's title is the command, whatever folder the call names.
	if title, ok := m["title"].(string); ok && !c.execute {
		m["title"] = fileTitle(title, s.env.Root(), c.paths)
	}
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
