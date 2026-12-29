package acp

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// An agent in a container on Windows has other names for the files of this computer:
// C:\Users\a\p is /c/Users/a/p there (environment.Renamer). It is told those, as it refuses a
// project folder that is no path of its own system. What it says of a file is recorded and
// shown by the file's name here, and judged by that already (Environment.Resolve).

// inside is what the agent calls the file p of this computer.
func (s *session) inside(p string) string { return environment.Inside(s.env, p) }

// outside is the file of this computer that the agent calls p, or p itself.
func (s *session) outside(p string) string {
	if r, ok := s.env.(environment.Renamer); ok {
		return r.Outside(p)
	}
	return p
}

// opened is the file the agent opens by a name from folder, one of this computer.
func (s *session) opened(folder, name string) (string, bool) {
	if r, ok := s.env.(environment.Renamer); ok {
		return r.Opened(folder, name)
	}
	return environment.Opened(folder, name)
}

// address is the URI of a file or resource that goes with a prompt, as the agent opens it.
func (s *session) address(r harness.Resource) string {
	root := s.env.Root()
	in := s.inside(root)
	if in == root || !strings.HasPrefix(r.URI, "file://") {
		return r.URI
	}
	return (&url.URL{Scheme: "file", Path: path.Join(in, filepath.ToSlash(r.Path))}).String()
}

// titleOf is a call's title as the app names files (fileTitle), told by the agent's own names
// for them; paths are the files it is about, by either name.
func (s *session) titleOf(title string, paths []string) string {
	theirs := make([]string, len(paths))
	for i, p := range paths {
		theirs[i] = s.inside(s.outside(p))
	}
	return s.outside(fileTitle(title, s.inside(s.env.Root()), theirs))
}

// nameHere has the places and changes of an update about a call name files as this computer
// does.
func (s *session) nameHere(m map[string]any) {
	for _, part := range []string{"locations", "content"} {
		list, _ := m[part].([]any)
		for _, l := range list {
			if l, ok := l.(map[string]any); ok {
				if p, ok := l["path"].(string); ok {
					l["path"] = s.outside(p)
				}
			}
		}
	}
}
