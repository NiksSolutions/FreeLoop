package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Walked are the paths there are that a confinement's patterns match, for a sandbox made of
// mounts, which holds nothing but paths: bubblewrap's, and a box (ENV-012).
// Named are those of Protected that are so for their name alone (ProtectedNames), and Closed
// the folders that nobody can look into but by changing their rights.
type Walked struct{ Protected, Named, NoMove, NoAccess, Closed []string }

// Walk finds what the patterns of c match under roots, when there are any, without looking in
// folders named in skip. It goes through at most most files, and past them fails: a sandbox
// that does not know what to protect is not to start.
func (c Confinement) Walk(roots []string, most int, skip []string) (Walked, error) {
	var w Walked
	compile := func(res []string) ([]*regexp.Regexp, error) {
		var out []*regexp.Regexp
		for _, re := range res {
			r, err := regexp.Compile(re)
			if err != nil {
				return nil, fmt.Errorf("a path pattern does not compile: %w", err)
			}
			out = append(out, r)
		}
		return out, nil
	}
	var compiled [4][]*regexp.Regexp
	var patterns []string
	for i, res := range [][]string{c.ProtectedPatterns, c.FolderPatterns, c.NoMovePatterns, c.NoAccessPatterns} {
		var err error
		if compiled[i], err = compile(res); err != nil {
			return w, err
		}
		patterns = append(patterns, res...)
	}
	protected, folder, noMove, noAccess := compiled[0], compiled[1], compiled[2], compiled[3]
	if len(patterns)+len(c.ProtectedNames) == 0 {
		return w, nil
	}
	any := func(rs []*regexp.Regexp, p string) bool {
		return slices.ContainsFunc(rs, func(r *regexp.Regexp) bool { return r.MatchString(p) })
	}
	named := func(names []string, name string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
	}
	// A folder's patterns spare the repositories with rules of their own.
	spared := func(p string) bool {
		return slices.ContainsFunc(c.Repositories, func(r string) bool { return below(p, filepath.ToSlash(r)) })
	}
	// One of ProtectedNames under Write and not inside installed code.
	kept := func(p string) bool {
		if !named(c.ProtectedNames, path.Base(p)) {
			return false
		}
		for _, root := range c.Write {
			if rest, ok := strings.CutPrefix(p, strings.TrimSuffix(filepath.ToSlash(root), "/")+"/"); ok {
				return !slices.ContainsFunc(strings.Split(path.Dir(rest), "/"), func(part string) bool { return named(c.Installed, part) })
			}
		}
		return false
	}
	// The patterns are about paths with slashes, on Windows too.
	slashed := func(paths []string) []string {
		out := make([]string, len(paths))
		for i, p := range paths {
			out[i] = filepath.ToSlash(p)
		}
		return out
	}
	starts := WalkStarts(patterns, slashed(roots))
	if len(c.ProtectedNames) > 0 {
		starts = Outermost(append(starts, slashed(c.Write)...))
	}
	// covered is the protected folder the walk is in, whose mount holds for all below it: one
	// for each file of a nested repository would pass the 9,000 options bwrap takes.
	n, covered := 0, ""
	for _, start := range starts {
		root := filepath.FromSlash(start)
		if !Exists(root) {
			continue
		}
		err := filepath.WalkDir(root, func(at string, d fs.DirEntry, err error) error {
			if err != nil {
				if at != root && errors.Is(err, fs.ErrPermission) {
					w.Closed = append(w.Closed, at)
				}
				return nil
			}
			if n++; n > most {
				return fmt.Errorf("the sandbox would have to look through more than %d files in %s for the paths it protects (nested repositories, instruction files, what a deny rule names), so commands do not run in it here", most, root)
			}
			p := filepath.ToSlash(at)
			if any(noAccess, p) {
				w.NoAccess = append(w.NoAccess, at)
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if covered == "" || !strings.HasPrefix(p, covered) {
				matched := any(protected, p) || (any(folder, p) && !spared(p))
				named := !matched && kept(p)
				if named {
					w.Named = append(w.Named, at)
				}
				if matched || named {
					w.Protected = append(w.Protected, at)
					if d.IsDir() {
						covered = p + "/"
					}
				}
			}
			if d.IsDir() && any(noMove, p) {
				w.NoMove = append(w.NoMove, at)
			}
			if d.IsDir() && at != root && named(skip, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil {
			return w, err
		}
	}
	return w, nil
}
