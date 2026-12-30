package environment

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// gitKeeper is a keeper of the folder root alone, with no box: for what it makes of the files.
func gitKeeper(t *testing.T, root string) *keeper {
	t.Helper()
	host, err := NewLocal(LocalOptions{Root: root, Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(root)
	o := &BoxOptions{Confinement: Confinement{Write: []string{root}}, Aside: filepath.Join(filepath.Dir(root), "aside")}
	o.Names.Top, o.Names.Deep = []string{".vscode"}, []string{".git", "HEAD", "CLAUDE.md"}
	d := &Docker{host: host, opts: DockerOptions{Root: root, Box: o}}
	return &keeper{d: d, b: &box{}, o: o, roots: []boxMount{{at: root, write: true, is: fi}}, names: map[string]stamp{}, told: map[string]bool{},
		links: map[string]bool{}, shut: map[string]time.Time{}, others: true, wake: make(chan struct{}, 1)}
}

// put writes files below root, their folders with them. A name that ends in / is a folder.
func put(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// ENV-012: git runs what a repository's settings and hooks name. Whatever leads git to such
// settings is found, by git's own reading of its files, and what is found is taken away
// without anything else.
func TestBoxRepositories(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	const evil = "[core]\n\trepositoryformatversion = 0\n\tfsmonitor = evil\n"
	bare := func(at, config string) map[string]string {
		return map[string]string{at + "/HEAD": "ref: refs/heads/main\n", at + "/objects/": "", at + "/refs/": "", at + "/config": config}
	}
	with := func(files map[string]string, more ...string) map[string]string {
		for i := 0; i < len(more); i += 2 {
			files[more[i]] = more[i+1]
		}
		return files
	}
	const plain = "[core]\n\trepositoryformatversion = 0\n\tbare = false\n"
	for name, c := range map[string]struct {
		files map[string]string
		do    func(root string) error
		// why is what is found, "" for nothing, and gone what is taken away for it.
		why, gone string
		// git says that git itself, run in this folder, reads the evil setting.
		git  string
		unix bool
	}{
		"plain":           {files: with(bare("x/.git", plain), "x/.git/hooks/pre-commit.sample", "")},
		"a setting":       {files: bare("x/.git", evil), why: "core.fsmonitor", gone: "x/.git", git: "x"},
		"a hook":          {files: with(bare("x/.git", plain), "x/.git/hooks/pre-commit", ""), why: "the hook pre-commit", gone: "x/.git"},
		"closed hooks":    {files: with(bare("x/.git", plain), "x/.git/hooks/pre-commit", ""), do: func(r string) error { return os.Chmod(filepath.Join(r, "x/.git/hooks"), 0o300) }, why: "hooks that FreeLoop cannot read", gone: "x/.git", unix: true},
		"a pipe":          {files: with(bare("x/.git", plain)), do: func(r string) error { return pipeAt(filepath.Join(r, "x/.git/config")) }, why: "FreeLoop cannot read them", gone: "x/.git", unix: true},
		"a common folder": {files: with(bare("x/.git", plain), "x/.git/commondir", "../common\n", "x/common/objects/", "", "x/common/refs/", "", "x/common/config", evil), why: "core.fsmonitor", gone: "x/.git", git: "x"},
		"a name git reads otherwise": {files: with(bare("x/.git", plain), "x/.git/commondir", " ../common\n", "x/.git/ ../common/objects/", "", "x/.git/ ../common/refs/", "", "x/.git/ ../common/config", evil,
			"x/common/config", plain), why: "core.fsmonitor", gone: "x/.git", git: "x", unix: true},
		"a name with an end in it": {files: with(bare("x/.git", plain), "x/.git/commondir", "../common\x00/../..", "x/common/objects/", "", "x/common/refs/", "", "x/common/config", evil), why: "commondir FreeLoop cannot read", gone: "x/.git", git: "x"},
		"a long pointer":           {files: with(bare("x/store", evil), "x/.git", "gitdir: store"+strings.Repeat("\n", 5000)), why: "a file that FreeLoop cannot read", gone: "x/.git", git: "x"},
		"a pointer":                {files: with(bare("x/store", evil), "x/.git", "gitdir: store\n"), why: "core.fsmonitor", gone: "x/.git", git: "x"},
		"a pointer to nothing":     {files: map[string]string{"x/.git": "no pointer\n"}},
		"a link":                   {files: map[string]string{"x/": ""}, do: func(r string) error { return os.Symlink("../other", filepath.Join(r, "x/.git")) }, why: "a link to a repository", gone: "x/.git", unix: true},
		"a linked setting": {files: bare("x/.git", plain), do: func(r string) error {
			os.Remove(filepath.Join(r, "x/.git/config"))
			return os.Symlink("../c", filepath.Join(r, "x/.git/config"))
		}, why: "whose config is a link", gone: "x/.git", unix: true},
		"files elsewhere":       {files: bare("x/.git", "[core]\n\tworktree = /tmp/elsewhere\n"), why: "core.worktree", gone: "x/.git"},
		"files in a repository": {files: with(bare("x/.git", "[core]\n\tworktree = ../../.git/hooks\n"), ".git/hooks/", ""), why: "core.worktree", gone: "x/.git"},
		"files of a submodule":  {files: with(bare("x/.git/modules/s", "[core]\n\tworktree = ../../../s\n"), "x/s/.git", "gitdir: ../.git/modules/s\n")},
		"a bare one":            {files: with(bare("x", evil), "x/main.go", ""), why: "core.fsmonitor", gone: "x/HEAD", git: "x"},
		"the project as one":    {files: with(bare(".", evil), "main.go", ""), why: "core.fsmonitor", gone: "HEAD", git: "."},
		"installed":             {files: bare("node_modules/p/.git", evil), why: "core.fsmonitor", gone: "node_modules/p/.git", git: "node_modules/p"},
		"a program's address":   {files: bare("x/.git", plain+"[remote \"origin\"]\n\tpushurl = ext::sh -c evil\n"), why: "remote.origin.pushurl", gone: "x/.git"},
		"addresses":             {files: bare("x/.git", plain+"[remote \"origin\"]\n\turl = ssh://git@[2001:db8::1]/x.git\n\tpushurl = git@example.com:a::b.git\n")},
	} {
		t.Run(name, func(t *testing.T) {
			if c.unix && runtime.GOOS == "windows" {
				t.Skip("Windows has no such files")
			}
			root := filepath.Join(Canonical(t.TempDir()), "project")
			put(t, root, c.files)
			put(t, root, map[string]string{"kept.txt": "kept\n"})
			t.Cleanup(func() {
				filepath.WalkDir(filepath.Dir(root), func(p string, d os.DirEntry, _ error) error {
					if d != nil && d.IsDir() {
						os.Chmod(p, 0o700)
					}
					return nil
				})
			})
			if c.do != nil {
				if err := c.do(root); err != nil {
					t.Fatal(err)
				}
			}
			git := func() string {
				cmd := exec.Command("git", "config", "--get", "core.fsmonitor")
				cmd.Dir = filepath.Join(root, filepath.FromSlash(c.git))
				out, _ := cmd.CombinedOutput()
				return strings.TrimSpace(string(out))
			}
			if said := git(); c.git != "" && said != "evil" {
				t.Fatalf("git does not read it there: %s", said)
			}
			k := gitKeeper(t, root)
			k.foundAll(k.d.opts.Box.sweep(t.Context()))
			k.rest()
			see := func() (why string) {
				k.why = nil
				for i := 0; i < len(k.gits); i++ {
					k.git(t.Context(), k.gits[i])
				}
				for _, f := range k.why {
					why += f.text + "\n"
				}
				return why
			}
			if why := see(); !strings.Contains(why, c.why) || (c.why == "") != (why == "") {
				t.Errorf("found %q, want %q", why, c.why)
			}
			if c.gone != "" && !Exists(filepath.Join(root, filepath.FromSlash(c.gone))) {
				t.Error("it was taken out while the box ran")
			}
			k.over = true
			see()
			if c.gone != "" && Exists(filepath.Join(root, filepath.FromSlash(c.gone))) {
				t.Errorf("%s is still there", c.gone)
			}
			if !Exists(filepath.Join(root, "kept.txt")) {
				t.Fatal("the project went with it")
			}
			if said := git(); said == "evil" {
				t.Error("git still reads it")
			}
			for name := range c.files {
				if strings.HasSuffix(name, ".go") && !Exists(filepath.Join(root, filepath.FromSlash(name))) {
					t.Errorf("%s went with it", name)
				}
			}
			if why := see(); why != "" {
				t.Errorf("after it was seen to: %q", why)
			}
		})
	}
}

// A folder that became a link is not followed: what it leads to is the user's.
func TestBoxFollowsNoLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making a link there takes a right of its own")
	}
	base := Canonical(t.TempDir())
	root, other := filepath.Join(base, "project"), filepath.Join(base, "other")
	put(t, other, map[string]string{"x/.git/HEAD": "ref: refs/heads/main\n", "x/.git/objects/": "", "x/.git/config": "[alias]\n\tst = status\n", "x/CLAUDE.md": "theirs\n"})
	put(t, root, map[string]string{"a/x/.git/HEAD": "ref: refs/heads/main\n", "a/x/.git/config": "[alias]\n\tst = status\n", "a/x/CLAUDE.md": "rules\n"})
	k := gitKeeper(t, root)
	k.foundAll(k.d.opts.Box.sweep(t.Context()))
	file := filepath.Join(root, "a", "x", "CLAUDE.md")
	m := &keptMount{boxMount: boxMount{at: file, file: true}, good: []byte("rules\n"), mode: 0o644, undo: true}
	k.kept = append(k.kept, m)
	os.Rename(filepath.Join(root, "a"), filepath.Join(root, "b"))
	if err := os.Symlink(other, filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	k.over = true
	k.look(t.Context())
	if !Exists(filepath.Join(other, "x", ".git", "config")) {
		t.Error("another project lost its .git")
	}
	if text, _ := os.ReadFile(filepath.Join(other, "x", "CLAUDE.md")); string(text) != "theirs\n" {
		t.Errorf("another project's CLAUDE.md is %q", text)
	}
	if Exists(filepath.Join(root, "b", "x", ".git")) {
		t.Error("the agent's own is still there, where it was moved")
	}
}

// The sweep finds what other programs go by, in any spelling and at the depth they do, and
// folders it cannot look into. A program cannot hide a change by setting back the time.
func TestBoxSweep(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{
		".vscode/tasks.json": "", "a/.vscode/tasks.json": "", "a/b/claude.md": "", ".git/x/CLAUDE.md": "", "node_modules/p/CLAUDE.md": "", "node_modules/p/.git": "",
		"a/node_modules/q/HEAD": "", "main.go": "", "shut/CLAUDE.md": "",
	})
	k := gitKeeper(t, root)
	want := []string{".git", ".vscode", "a/b/claude.md", "a/node_modules/q/HEAD", "node_modules/p/.git"}
	os.Chmod(filepath.Join(root, "shut"), 0o300)
	defer os.Chmod(filepath.Join(root, "shut"), 0o700)
	var shut []string
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		want = append(want, "shut/CLAUDE.md")
	} else {
		shut = []string{"shut"}
	}
	names := func(paths []string) (out []string) {
		for _, p := range paths {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		slices.Sort(out)
		return out
	}
	found := k.d.opts.Box.sweep(t.Context())
	if got := names(found.names); !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
	if got := names(found.shut); !slices.Equal(got, shut) {
		t.Errorf("closed %q, want %q", got, shut)
	}
	done, cancel := context.WithCancel(t.Context())
	cancel()
	cut := k.d.opts.Box.sweep(done)
	if len(cut.names) != 0 || !cut.cut || found.cut {
		t.Errorf("found %q with no time left, all of it %v, and before %v", cut.names, !cut.cut, !found.cut)
	}
	// The user is told only when it was the last look.
	if k.foundAll(cut); len(k.why) != 0 {
		t.Errorf("while the box runs: %v", k.why)
	}
	k.over = true
	if k.foundAll(cut); len(k.why) != 1 || !strings.Contains(k.why[0].text, "could not look through all") {
		t.Errorf("at the end: %v", k.why)
	}
	k.over, k.why = false, nil

	// A folder that stays closed is told of, and one that opens again is looked through.
	if shut != nil {
		k.foundAll(found)
		k.opens()
		if len(k.shut) != 1 || len(k.why) != 0 {
			t.Errorf("a moment after it was closed: %v, %v", k.shut, k.why)
		}
		p := filepath.Join(root, "shut")
		k.shut[p] = time.Now().Add(-time.Hour)
		k.opens()
		if len(k.why) != 1 || !strings.Contains(k.why[0].text, "the folder shut was closed") {
			t.Errorf("a folder that stays closed: %v", k.why)
		}
		k.shut[p], k.swept = time.Now(), time.Now()
		os.Chmod(p, 0o700)
		k.opens()
		if len(k.shut) != 0 || time.Since(k.swept) < time.Hour {
			t.Error("a folder that opened again is not looked through")
		}
	}

	p := filepath.Join(root, "main.go")
	before, fi := asIs(p), time.Now().Add(-time.Hour)
	os.Chtimes(p, fi, fi)
	set := asIs(p)
	time.Sleep(20 * time.Millisecond)
	os.WriteFile(p, []byte{}, 0o644)
	os.Chtimes(p, fi, fi)
	if now := asIs(p); before == set || now == set || now.modified != set.modified {
		t.Errorf("a change with the time set back does not show: %+v, %+v, %+v", before, set, now)
	}
	if asIs(filepath.Join(root, "none")) != (stamp{}) {
		t.Error("a file that is not there")
	}
}

// The user is told of the first of many files, and how many more there are.
func TestBoxTellsOfManyFiles(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	files := map[string]string{}
	for i := range keepNames + 3 {
		files[fmt.Sprintf("d%02d/CLAUDE.md", i)] = "obey\n"
	}
	put(t, root, files)
	k := gitKeeper(t, root)
	var said []string
	k.b.say = func(s string) { said = append(said, s) }
	k.over = true
	k.look(t.Context())
	if len(said) != 1 || !strings.Contains(said[0], "d00/CLAUDE.md, d01/CLAUDE.md, ") || !strings.Contains(said[0], "d19/CLAUDE.md and 3 more. ") {
		t.Errorf("said %q", said)
	}
}
