package darwin

import (
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// This file has no build constraint, unlike most of the package, so that its tests run
// on every system.

// maxFindWalk bounds how many entries a command's start looks through for what a deny
// rule with a ** names, as many as Linux's sandbox looks through for its patterns.
var maxFindWalk = 200_000

// noMoveFound is the folders that keep their names for c.NoMoveFinds (issue 124): those
// above each path one of them matches in the folders commands can write, up to that
// folder, which keeps its own as the project. Seatbelt judges a path by its name, so a
// folder above what such a rule closes, moved out of the project, would take it where
// the rule is not about. Only where a pattern's matches can lie is looked through, and
// a walk too long to make refuses the command, as Linux's sandbox does, rather than
// leave the rule open.
func noMoveFound(c environment.Confinement) ([]string, error) {
	if len(c.NoMoveFinds) == 0 {
		return nil, nil
	}
	var res []*regexp.Regexp
	var starts []string
	for _, re := range c.NoMoveFinds {
		r, err := regexp.Compile(re)
		if err != nil {
			return nil, fmt.Errorf("a path pattern does not compile: %w", err)
		}
		res = append(res, r)
		start := findStart(re)
		for _, root := range c.Write {
			switch {
			case start == "" || within(root, start):
				starts = append(starts, root)
			case within(start, root):
				starts = append(starts, start)
			}
		}
	}
	kept, n := map[string]bool{}, 0
	for _, start := range outermost(starts) {
		root := start
		for _, w := range c.Write {
			if within(start, w) {
				root = w
			}
		}
		err := filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // what cannot be read is passed over
			}
			if n++; n > maxFindWalk {
				return fmt.Errorf("the sandbox would have to look through more than %d files in %s for what a deny rule with ** names, so commands do not run in it here", maxFindWalk, start)
			}
			if !slices.ContainsFunc(res, func(r *regexp.Regexp) bool { return r.MatchString(p) }) {
				return nil
			}
			for dir := filepath.Dir(p); dir != root && within(dir, root); dir = filepath.Dir(dir) {
				kept[dir] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(kept)), nil
}

// findStart is the folder every match of re lies in: its plain text after the leading
// ^ up to the last slash in it, or "" for a pattern whose start is not plain text.
func findStart(re string) string {
	t, err := syntax.Parse(re, syntax.Perl)
	if err != nil {
		return ""
	}
	t = t.Simplify()
	if t.Op != syntax.OpConcat || len(t.Sub) == 0 || t.Sub[0].Op != syntax.OpBeginText {
		return ""
	}
	var lit strings.Builder
	for _, s := range t.Sub[1:] {
		if s.Op != syntax.OpLiteral || s.Flags&syntax.FoldCase != 0 {
			break
		}
		lit.WriteString(string(s.Rune))
	}
	text := lit.String()
	if i := strings.LastIndex(text, "/"); i > 0 {
		return text[:i]
	}
	return ""
}

// within reports whether p is dir or below it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// outermost drops the folders inside another of folders, which is looked through with
// it.
func outermost(folders []string) []string {
	folders = slices.Clone(folders)
	slices.Sort(folders)
	var out []string
	for _, f := range slices.Compact(folders) {
		if !slices.ContainsFunc(out, func(o string) bool { return within(f, o) }) {
			out = append(out, f)
		}
	}
	return out
}
