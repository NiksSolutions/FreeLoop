package environment

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// boxTree makes files under a new folder, one that ends in / a folder, and "a -> b" a link.
func boxTree(t *testing.T, names ...string) string {
	t.Helper()
	root := Canonical(t.TempDir())
	for _, n := range names {
		link, to, isLink := strings.Cut(n, " -> ")
		p := filepath.Join(root, filepath.FromSlash(link))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		switch {
		case isLink:
			err = os.Symlink(filepath.FromSlash(to), p)
		case strings.HasSuffix(n, "/"):
			err = os.MkdirAll(p, 0o755)
		default:
			err = os.WriteFile(p, []byte(n), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// shown is what a box has, one mount each, for reading: rw, ro or what covers it.
func shown(t *testing.T, base string, c Confinement) []string {
	t.Helper()
	ms, err := c.boxMounts("CLOSED", "EMPTY")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range ms {
		rel, _ := filepath.Rel(base, m.at)
		how := map[bool]string{true: "rw", false: "ro"}[m.write && !m.linked]
		if m.from != "" {
			how = m.from
		}
		out = append(out, how+" "+filepath.ToSlash(rel))
	}
	return out
}

// ENV-012: a box has the project to write, with what other programs go by read-only in it,
// closed what no session may see, and no more.
func TestBoxMounts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a right there that few accounts have")
	}
	base := boxTree(t, "p/.git/config", "p/.git/hooks/", "p/.git/objects/", "p/src/main.go", "p/CLAUDE.md -> AGENTS.md", "p/AGENTS.md",
		"p/.claude/settings.json", "p/.claude/skills/CLAUDE.md", "p/.vscode -> ../elsewhere", "p/.idea -> .", "p/sub/.git/config", "p/sub/AGENTS.md", "p/node_modules/x/AGENTS.md",
		"p/.env", "p/secrets/key", "p/a -> /etc", "elsewhere/settings.json", "elsewhere/skills/a/SKILL.md", "lib/a.h", "lib/.env",
		"p/fix.git/HEAD", "p/fix.git/config", "p/fix.git/objects/", "p/docs/HEAD")
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	project := at("p")
	quoted := regexp.QuoteMeta(filepath.ToSlash(project))
	c := Confinement{
		Write: []string{project}, Read: []string{at("lib"), at("missing"), at("p/src")},
		NoMove:            []string{at("p/.git")},
		Protected:         []string{at("p/.git/config"), at("p/.git/hooks"), at("p/.git/modules"), at("p/CLAUDE.md"), at("p/.claude"), at("p/.vscode"), at("p/.idea")},
		ProtectedPatterns: []string{"^" + quoted + `/.+/\.git(/.*)?$`, "^" + quoted + `/[^.].*/HEAD$`},
		ProtectedNames:    []string{"AGENTS.md", "CLAUDE.md"}, Installed: InstalledDirs,
		NoAccess:         []string{at("p/secrets"), at("nowhere"), at("elsewhere")},
		NoAccessPatterns: []string{`/\.env$`},
		ReadAlways:       []string{at("elsewhere/skills")},
	}
	want := []string{
		"ro elsewhere/skills", "ro lib", "EMPTY lib/.env", "rw p", "ro p/.claude", "EMPTY p/.env", "rw p/.git", "ro p/.git/config", "ro p/.git/hooks",
		"ro p/AGENTS.md", "rw p/docs", "ro p/docs/HEAD", "rw p/fix.git", "ro p/fix.git/HEAD", "ro p/fix.git/config", "CLOSED p/secrets", "rw p/sub", "ro p/sub/.git", "ro p/sub/AGENTS.md",
	}
	if got := shown(t, base, c); !slices.Equal(got, want) {
		t.Errorf("a box has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// What listens at a socket or a pipe does as it is told, read-only or not.
	listens := c
	listens.Read = []string{at("lib/a.h")}
	if err := pipeAt(at("lib/a.h")); err != nil {
		t.Fatal(err)
	}
	if _, err := listens.boxMounts("", ""); err == nil || !strings.Contains(err.Error(), "a.h is no folder or file") {
		t.Errorf("to read a pipe: %v", err)
	}
	c.NoAccess = []string{base}
	if _, err := c.boxMounts("", ""); err == nil {
		t.Error("a project in a closed folder was mounted")
	}
}

// A worktree has its own part of the repository to write, and the others' to read. That a folder
// is to keep its place, as the others' are and those that a deny rule names something in, lets
// nobody write in one that is read-only.
func TestBoxMountsOfAWorktree(t *testing.T) {
	base := boxTree(t, "tree/.git", "tree/a.go", "main/.git/config", "main/.git/hooks/", "main/.git/worktrees/tree/HEAD", "main/.git/worktrees/tree/commondir",
		"main/.git/worktrees/other/commondir", "main/.git/worktrees/other/HEAD", "tree/lib/fixed/keys/a.pem", "tree/lib/keys/b.pem")
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	trees, project := "^"+regexp.QuoteMeta(filepath.ToSlash(at("main/.git/worktrees"))), "^"+regexp.QuoteMeta(filepath.ToSlash(at("tree")))
	c := Confinement{
		Write:             []string{at("tree"), at("main/.git"), at("main/.git/worktrees/tree")},
		NoMove:            []string{at("main/.git"), at("main/.git/worktrees/tree"), at("main/.git/worktrees")},
		Protected:         []string{at("tree/.git"), at("main/.git/config"), at("main/.git/hooks"), at("main/.git/worktrees"), at("main/.git/worktrees/tree/commondir")},
		ProtectedPatterns: []string{trees + "/[^/]+/(config|commondir|gitdir)(/.*)?$", project + "/lib/fixed(/.*)?$", project + `/lib/(.*/)?keys/[^/]*\.pem$`},
		NoMovePatterns:    []string{trees + "/[^/]+$", project + "/lib$", project + "/lib/(.*/)?keys$"},
		Repositories:      []string{at("main/.git"), at("main/.git/worktrees/tree")},
	}
	want := []string{"rw main/.git", "ro main/.git/config", "ro main/.git/hooks", "ro main/.git/worktrees", "rw main/.git/worktrees/tree",
		"ro main/.git/worktrees/tree/commondir", "rw tree", "ro tree/.git", "rw tree/lib", "ro tree/lib/fixed", "rw tree/lib/keys", "ro tree/lib/keys/b.pem"}
	if got := shown(t, base, c); !slices.Equal(got, want) {
		t.Errorf("a box has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// What is done in the worktrees' folder is not taken for this box's: it and others write there.
	mounts, err := c.boxMounts("", "")
	if err != nil {
		t.Fatal(err)
	}
	d := gitKeeper(t, at("tree")).d
	watch := d.boxWatch(&BoxOptions{Confinement: c}, mounts)
	if want := []string{d.Inside(at("main/.git/hooks")), d.Inside(at("tree/lib/fixed"))}; !slices.Equal(watch.Held, want) {
		t.Errorf("it is told of what is done in %q, want %q", watch.Held, want)
	}
	if !slices.Contains(watch.Kept, d.Inside(at("main/.git/worktrees/tree/commondir"))) {
		t.Errorf("nobody looks after the worktree's commondir: %q", watch.Kept)
	}
}

// Installed packages that other projects have too are read-only in a box, tools go on with their
// caches among them, and the folders above them keep their place. The watch and the keeper do
// not look after all that: it can be 100,000 files.
func TestBoxMountsOfLinkedPackages(t *testing.T) {
	base := boxTree(t, "p/.git/config", "p/node_modules/.pnpm/", "p/web/node_modules/a/", "p/web/node_modules/.vite/", "p/lib/node_modules/b/", "p/lib/.env")
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	c := Confinement{
		Write: []string{at("p")}, NoMove: []string{at("p/.git")}, Protected: []string{at("p/.git/config")}, NoAccess: []string{at("p/lib/.env")},
		Linked: []LinkedPackages{
			{In: at("p/node_modules"), ReadOnly: []string{at("p/node_modules/.pnpm")}},
			{In: at("p/web/node_modules"), Whole: true, ReadOnly: []string{at("p/web/node_modules")}, Caches: []string{at("p/web/node_modules/.vite")}},
			{In: at("p/lib/node_modules"), ReadOnly: []string{at("p/lib/node_modules/b"), at("p/lib/node_modules/gone")}},
		},
	}
	want := []string{
		"rw p", "rw p/.git", "ro p/.git/config", "rw p/lib", "EMPTY p/lib/.env", "rw p/lib/node_modules", "ro p/lib/node_modules/b", "rw p/node_modules", "ro p/node_modules/.pnpm",
		"rw p/web", "ro p/web/node_modules", "rw p/web/node_modules/.vite",
	}
	if got := shown(t, base, c); !slices.Equal(got, want) {
		t.Errorf("a box has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	mounts, err := c.boxMounts("", "")
	if err != nil {
		t.Fatal(err)
	}
	g := gitKeeper(t, at("p"))
	g.o.Confinement = c
	if watch := g.d.boxWatch(g.o, mounts); len(watch.Held) != 0 {
		t.Errorf("the watch goes into %q", watch.Held)
	}
	g.b.given, g.b.unguarded = make(chan []byte, 8), make(chan struct{})
	var kept []string
	for _, m := range newKeeper(g.d, g.b, g.o, "", mounts, swept{}).kept {
		rel, _ := filepath.Rel(base, m.at)
		kept = append(kept, filepath.ToSlash(rel))
	}
	if want := []string{"p/.git", "p/.git/config", "p/lib", "p/lib/.env"}; !slices.Equal(kept, want) {
		t.Errorf("the keeper looks after %q, want %q", kept, want)
	}
}

func TestBoxMountArg(t *testing.T) {
	inside := func(p string) string { return "/in" + p }
	for _, c := range []struct {
		m    boxMount
		want string
	}{
		{boxMount{at: "/a b", write: true}, `type=bind,src=/a b,dst=/in/a b`},
		{boxMount{at: `/a,"b"`}, `type=bind,"src=/a,""b""","dst=/in/a,""b""",readonly`},
		{boxMount{at: "/a", from: "/empty"}, `type=bind,src=/empty,dst=/in/a,readonly`},
		{boxMount{at: "/a", write: true, linked: true}, `type=bind,src=/a,dst=/in/a,readonly`},
	} {
		if got := c.m.arg(inside); got != c.want {
			t.Errorf("%+v: %s, want %s", c.m, got, c.want)
		}
	}
}

// One read-only file for each folder of a big project is more than Docker is asked for.
func TestBoxMountsAreBounded(t *testing.T) {
	names := make([]string, maxBoxMounts+1)
	for i := range names {
		names[i] = fmt.Sprintf("d%d/AGENTS.md", i)
	}
	root := boxTree(t, names...)
	if _, err := (Confinement{Write: []string{root}, ProtectedNames: []string{"AGENTS.md"}}).boxMounts("", ""); err == nil {
		t.Error("too many mounts were taken")
	}
}
