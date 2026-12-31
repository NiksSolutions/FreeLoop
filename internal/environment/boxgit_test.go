package environment

import (
	"cmp"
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
	return &keeper{d: d, b: &box{what: "sandbox"}, o: o, roots: []boxMount{{at: root, write: true, is: fi}}, names: map[string]stamp{}, told: map[string]bool{},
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

// Git goes into a submodule from the project's own folder, so its .git is kept wherever it is,
// in installed code too, and that of one in it.
func TestBoxFindsSubmodules(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{"vendor/a/deep/b/": "", "vendor/away/": "", "other/": ""})
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = filepath.Join(root, filepath.FromSlash(dir))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v, %s", args, dir, err, out)
		}
	}
	for dir, has := range map[string][]string{".": {"vendor/a", "vendor/away"}, "vendor/a": {"deep/b"}, "vendor/a/deep/b": nil, "other": nil} {
		git(dir, "init", "-q")
		for _, sub := range has {
			git(dir, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+","+sub)
		}
	}
	var got []string
	for _, p := range gitKeeper(t, root).d.host.submoduleGits(t.Context(), root) {
		rel, _ := filepath.Rel(root, p)
		got = append(got, filepath.ToSlash(rel))
	}
	if want := []string{"vendor/a/.git", "vendor/a/deep/b/.git"}; !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

// gitDoes has git do this in dir for the test, and returns what it said.
func gitDoes(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=a", "-c", "user.email=a@b.invalid", "-c", "commit.gpgsign=false", "-c", "core.editor=true"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// ENV-012, ENV-009: what git has begun and not ended can say what it is to run for whoever
// continues it. Git shows here that it does run that, and the user is told of it and of nothing
// that is as git leaves it by itself.
func TestBoxTellsOfWhatIsHalfDone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	const program = "x/../run.sh" // git-merge-x is a folder of the project
	for name, c := range map[string]struct {
		begin []string // stops at a conflict
		put   map[string]string
		// told is what is half done, where, and what it has git run, RAN being a file it makes.
		told [3]string
	}{
		"a rebase":                     {begin: []string{"rebase", "main"}},
		"a rebase with options":        {begin: []string{"rebase", "-X", "patience", "main"}},
		"a rebase with a list":         {begin: []string{"rebase", "main"}, put: map[string]string{"rebase-merge/git-rebase-todo": "exec touch RAN\n"}, told: [3]string{"rebase", "rebase-merge", `"touch RAN"`}},
		"a rebase with a strategy":     {begin: []string{"rebase", "main"}, put: map[string]string{"rebase-merge/strategy": program + "\n"}, told: [3]string{"rebase", "rebase-merge", `"git-merge-` + program + `"`}},
		"a rebase of patches":          {begin: []string{"rebase", "--apply", "--whitespace=fix", "-C1", "main"}},
		"one with a file to write":     {begin: []string{"rebase", "--apply", "main"}, put: map[string]string{"rebase-apply/apply-opt": " '-p1' '--build-fake-ancestor=RAN'\n"}, told: [3]string{"rebase", "rebase-apply", `"git apply '-p1' '--build-fake-ancestor=RAN'"`}},
		"patches":                      {begin: []string{"am", "--ignore-whitespace", "--exclude=it's!", "../patches/1", "../patches/2"}},
		"patches with a file to write": {begin: []string{"am", "../patches/1", "../patches/2"}, put: map[string]string{"rebase-apply/apply-opt": " '--bu=RAN'\n"}, told: [3]string{"am", "rebase-apply", `"git apply '--bu=RAN'"`}},
		"commits":                      {begin: []string{"cherry-pick", "--strategy=resolve", "main..topic"}},
		"commits with a strategy":      {begin: []string{"cherry-pick", "main..topic"}, put: map[string]string{"sequencer/opts": "[Options]\n\tStrategy = " + program + "\n"}, told: [3]string{"cherry-pick", "sequencer", `"git-merge-` + program + `"`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			base := Canonical(t.TempDir())
			root, ran := filepath.Join(base, "project"), filepath.ToSlash(filepath.Join(base, "ran"))
			put(t, root, map[string]string{"f": "one\n", "git-merge-" + "x/": ""})
			put(t, base, map[string]string{"patches/": ""})
			if err := os.WriteFile(filepath.Join(root, "run.sh"), []byte("#!/bin/sh\ntouch '"+ran+"'\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			do := func(args ...string) {
				t.Helper()
				if out, err := gitDoes(t, root, args...); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			do("init", "-q", "-b", "main")
			do("add", "f")
			do("commit", "-qm", "one")
			do("checkout", "-qb", "topic")
			for _, file := range []string{"f", "g"} {
				put(t, root, map[string]string{file: "topic\n"})
				do("add", file)
				do("commit", "-qm", file)
			}
			for i, commit := range []string{"topic~1", "topic"} {
				do("format-patch", "-q", "-1", "--output=../patches/"+fmt.Sprint(i+1), commit)
			}
			do("checkout", "-q", "main")
			put(t, root, map[string]string{"f": "main\n"})
			do("commit", "-qam", "main")
			if c.begin[0] == "rebase" {
				do("checkout", "-q", "topic")
			}
			k, g := gitKeeper(t, root), &gitFolder{dir: filepath.Join(root, ".git"), work: root}
			var said []string
			looks := func() string {
				said = nil
				k.unfinished(t.Context(), g, 0, func(s string) { said = append(said, s) })
				return strings.Join(said, "\n")
			}
			if out, err := gitDoes(t, root, c.begin...); err == nil {
				t.Fatalf("git %v went through: %s", c.begin, out)
			}
			if told := looks(); told != "" {
				t.Errorf("of git's own the user is told %q", told)
			}
			withRan := func(s string) string { return strings.ReplaceAll(s, "RAN", ran) }
			for at, text := range c.put {
				put(t, root, map[string]string{".git/" + at: withRan(text)})
			}
			want := ""
			if what := c.told[0]; what != "" {
				want = "A git " + what + " is half done in this project (" + k.short(filepath.Join(root, ".git", c.told[1])) + "), and whoever continues it has git run what is written there: " + withRan(c.told[2]) +
					". In your own terminal that is outside the sandbox, so look at it before you type git " + what + " --continue there. git " + what + " --abort runs none of it."
			}
			if told := looks(); told != want {
				t.Errorf("the user is told %q, want %q", told, want)
			}
			if again := looks(); again != "" {
				t.Errorf("once more: %q", again)
			}
			if runtime.GOOS == "windows" {
				return // what is run here is a script
			}
			put(t, root, map[string]string{"f": "both\n"})
			do("add", "f")
			what := cmp.Or(c.told[0], c.begin[0])
			out, _ := gitDoes(t, root, what, "--continue")
			if did := Exists(ran); did != (want != "") {
				t.Errorf("git %s --continue ran it: %v; it said %s", what, did, out)
			}
		})
	}
}

// Of what is half done the user is told once it has been so for a moment, whatever date its files
// have, of each command once, and again when it is done and another one comes.
func TestBoxTellsOfEachHalfDoneOnce(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	const list = ".git/rebase-merge/git-rebase-todo"
	put(t, root, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".git/objects/": "", list: "exec mine\n"})
	k, g := gitKeeper(t, root), &gitFolder{dir: filepath.Join(root, ".git"), work: root}
	k.unfinished(t.Context(), g, 0, nil)
	var said []string
	tells := func(s string) { said = append(said, s) }
	looks := func(want string) {
		t.Helper()
		said = nil
		k.unfinished(t.Context(), g, time.Hour, tells)
		if len(said) > 0 {
			t.Errorf("at once the user is told %q", said)
		}
		for _, b := range k.half {
			if !b.since.IsZero() {
				b.since = b.since.Add(-time.Hour)
			}
		}
		k.unfinished(t.Context(), g, time.Hour, tells)
		if told := strings.Join(said, "\n"); (told == "") != (want == "") || !strings.Contains(told, want) {
			t.Errorf("the user is told %q, want %q", told, want)
		}
	}
	is := func(text string) {
		t.Helper()
		if err := os.RemoveAll(filepath.Join(root, ".git", "rebase-merge")); err != nil {
			t.Fatal(err)
		}
		put(t, root, map[string]string{list: text})
	}
	looks("") // what was there before
	is("pick 1 x\nexec mine\nexec a\nx b\nexec a\n")
	later := time.Now().Add(1000 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(list)), later, later); err != nil {
		t.Fatal(err)
	}
	looks(`: "mine", "a", "b". In`)
	is("exec b\n")
	looks("")
	is("exec b\nexec " + strings.Repeat("c ", 200) + "evil\n")
	looks(`"b", "` + strings.Repeat("c ", 100) + `" and so on. In`)
	os.RemoveAll(filepath.Join(root, ".git", "rebase-merge"))
	looks("")
	is("exec b\n")
	looks(`: "b". In`)
	is(strings.Repeat("# nothing\n", keepMost/10+1) + "exec evil\n")
	looks(": something that FreeLoop cannot read. In")
	if runtime.GOOS == "windows" {
		return // making a link there takes a right of its own
	}
	is("")
	put(t, root, map[string]string{"list": "exec evil\n"})
	os.Remove(filepath.Join(root, filepath.FromSlash(list)))
	if err := os.Symlink("../../list", filepath.Join(root, filepath.FromSlash(list))); err != nil {
		t.Fatal(err)
	}
	looks("")
	k.half = nil
	looks(": something that FreeLoop cannot read. In")
}

// A session in a worktree has its own part of the repository to write, in a folder that is
// read-only, and what it makes of that is looked at. So is what is half done in the main folder
// and, where it can write there, in another worktree.
func TestBoxLooksAtAWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for name, others := range map[string]bool{"to read": false, "to write": true} {
		t.Run(name, func(t *testing.T) {
			base := Canonical(t.TempDir())
			main, tree := filepath.Join(base, "main"), filepath.Join(base, "tree")
			put(t, main, map[string]string{"f": "one\n"})
			for _, args := range [][]string{{"init", "-q"}, {"add", "f"}, {"commit", "-qm", "one"}, {"worktree", "add", "-q", tree}, {"worktree", "add", "-q", filepath.Join(base, "other")}} {
				if out, err := gitDoes(t, main, args...); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			common := filepath.Join(main, ".git")
			trees := filepath.Join(common, "worktrees")
			own := filepath.Join(trees, "tree")
			k := gitKeeper(t, tree)
			o := k.o
			o.Confinement = Confinement{Write: []string{tree, common, own}, Repositories: []string{common, own}, NoMove: []string{common, own, trees},
				Protected: []string{filepath.Join(tree, ".git"), filepath.Join(common, "config"), filepath.Join(own, "commondir"), filepath.Join(own, "gitdir")}}
			if !others {
				o.Confinement.Protected = append(o.Confinement.Protected, trees)
			}
			mounts, err := o.Confinement.boxMounts("", "")
			if err != nil {
				t.Fatal(err)
			}
			k = newKeeper(k.d, k.b, o, "", mounts, swept{})
			var said []string
			k.b.say = func(s string) { said = append(said, s) }
			see := func() (found []string) {
				k.why = nil
				for i := 0; i < len(k.gits); i++ {
					k.git(t.Context(), k.gits[i])
				}
				for _, f := range k.why {
					found = append(found, f.text)
				}
				return found
			}
			k.over = true
			if found := see(); len(found)+len(said) > 0 {
				t.Fatalf("of what is as git made it: found %q, said %q", found, said)
			}
			put(t, own, map[string]string{"config.worktree": "[core]\n\tfsmonitor = evil\n"})
			for _, place := range []string{common, own, filepath.Join(trees, "other")} {
				put(t, place, map[string]string{"rebase-merge/git-rebase-todo": "exec evil\n"})
			}
			if found := see(); len(found) != 1 || !strings.Contains(found[0], "config.worktree, with settings that can have git run a program (core.fsmonitor)") || Exists(filepath.Join(own, "config.worktree")) {
				t.Errorf("found %q", found)
			}
			told := strings.Join(said, "\n")
			for place, want := range map[string]bool{common: true, own: true, filepath.Join(trees, "other"): others} {
				if n := strings.Count(told, "("+k.short(filepath.Join(place, "rebase-merge"))+")"); n != map[bool]int{true: 1}[want] {
					t.Errorf("of %s the user was told %d times: %q", place, n, told)
				}
			}
			if out, err := gitDoes(t, tree, "status", "--porcelain"); err != nil {
				t.Errorf("git status in the worktree: %v %s", err, out)
			}
			// The mount on a file that is replaced is lost for a moment, and it is git's all the same.
			for _, m := range k.kept {
				if filepath.Dir(m.at) == own {
					m.is = nil
				}
			}
			if found := see(); len(found) > 0 || !Exists(filepath.Join(own, "commondir")) {
				t.Errorf("after it was seen to: %q", found)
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
