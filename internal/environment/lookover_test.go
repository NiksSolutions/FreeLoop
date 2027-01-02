package environment

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// openConfiner holds nothing back, so what a look finds is not what the system's sandbox kept
// from happening, and notes which folders were to keep their place.
type openConfiner struct{ noMove []string }

func (o *openConfiner) Confine(c Confinement, argv []string) ([]string, error) {
	o.noMove = c.NoMove
	return argv, nil
}

// looked is a sandboxed environment on a project of its own, and what the user was told.
type looked struct {
	*Local
	root, aside string
	confiner    openConfiner

	mu   sync.Mutex
	said []string
}

func lookedAfter(t *testing.T, files map[string]string) *looked {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no sandbox of its own that is used")
	}
	base := Canonical(t.TempDir())
	l := &looked{root: filepath.Join(base, "project"), aside: filepath.Join(base, "aside")}
	if out, err := exec.Command("git", "init", "-q", l.root).CombinedOutput(); err != nil {
		t.Skipf("no git: %s", out)
	}
	put(t, l.root, files)
	git := filepath.Join(l.root, ".git")
	o := &SandboxOptions{
		Confiner: &l.confiner, Aside: l.aside, Probe: filepath.Join(base, "probe"),
		Base: Confinement{Home: base, Write: []string{l.root}, Repositories: []string{git}, ProtectedNames: []string{"CLAUDE.md"},
			Protected: []string{filepath.Join(git, "config"), filepath.Join(git, "hooks"), filepath.Join(git, "commondir")}},
		Say: func(s string) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.said = append(l.said, s)
		},
	}
	o.Names.Top, o.Names.Deep = []string{".vscode"}, []string{".git", "HEAD", "CLAUDE.md"}
	env, err := NewLocal(LocalOptions{Root: l.root, Guard: denyGuard{}, Shell: []string{"/bin/sh", "-c"}, Sandbox: o})
	if err != nil {
		t.Fatal(err)
	}
	l.Local = env
	return l
}

// does runs a command in the sandbox and waits for the look after it, and tells what was said.
func (l *looked) does(t *testing.T, command string) string {
	t.Helper()
	if res, err := l.Exec(t.Context(), ExecSpec{Command: command}); err != nil || res.ExitCode != 0 {
		t.Fatalf("%s: exit %d %s %v", command, res.ExitCode, res.Output, err)
	}
	l.look.look()
	return l.told()
}

func (l *looked) told() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	said := strings.Join(l.said, "\n")
	l.said = nil
	return said
}

// ENV-009: the system's sandbox goes by names, so what its commands leave in the project is
// looked through: a new repository that would have git run a program goes, of other new files
// that programs go by the user is told, and what is the user's own stays as it is.
func TestSandboxLooksOverWhatCommandsLeave(t *testing.T) {
	const (
		evil  = `printf '[core]\n\tfsmonitor = evil\n'`
		plain = `printf '[core]\n\trepositoryformatversion = 0\n'`
		bare  = `mkdir -p "$D/objects" "$D/refs" && echo 'ref: refs/heads/main' > "$D/HEAD" && `
	)
	repository := func(at, config string) string {
		return "D=" + at + "; " + bare + config + ` > "$D/config"`
	}
	mine := map[string]string{
		"dep/.git/HEAD": "ref: refs/heads/main\n", "dep/.git/objects/": "", "dep/.git/refs/": "", "dep/.git/config": "[core]\n\thooksPath = .husky/_\n",
		"pkg/CLAUDE.md": "rules\n",
	}
	for name, c := range map[string]struct {
		first string // in the sandbox
		then  func(t *testing.T, l *looked)
		next  string // in the sandbox, after the look at first
		// told is what the user is told after the last of them, "" for nothing.
		told string
		gone []string
		has  []string
	}{
		"a repository with a program for git": {first: repository("x/y/.git", evil), told: "A command in the sandbox made x/y/.git, a Git repository with settings that can have git run a program (core.fsmonitor). It is now ", gone: []string{"x/y/.git"}, has: []string{"x/y"}},
		"one with a hook":                     {first: repository("x/.git", plain) + " && mkdir x/.git/hooks && touch x/.git/hooks/post-checkout", told: "with the hook post-checkout", gone: []string{"x/.git"}},
		"a bare one":                          {first: repository("x", evil) + " && touch x/main.go", told: "core.fsmonitor", gone: []string{"x/HEAD"}, has: []string{"x/main.go"}},
		"one in installed code":               {first: repository("node_modules/p/.git", evil), told: "core.fsmonitor", gone: []string{"node_modules/p/.git"}},
		"one that was put together elsewhere": {first: repository(`"$PWD/../temp/.git"`, evil) + " && mv ../temp x", told: "A command in the sandbox made x/.git", gone: []string{"x/.git"}},
		"the user's, swapped":                 {first: repository(`"$PWD/../temp/.git"`, evil) + " && mv dep ../was && mv ../temp dep", told: "A command in the sandbox made dep/.git", gone: []string{"dep/.git"}},
		"one that another session put together": {first: "true", next: "mv ../temp x", then: func(t *testing.T, l *looked) {
			put(t, filepath.Dir(l.root), map[string]string{"temp/.git/HEAD": "ref: refs/heads/main\n", "temp/.git/objects/": "", "temp/.git/refs/": "", "temp/.git/config": "[core]\n\tfsmonitor = evil\n"})
		}, told: "A command in the sandbox made x/.git", gone: []string{"x/.git"}},
		"a harmless one":                  {first: repository("x/.git", plain), has: []string{"x/.git/config"}},
		"one that gets its program later": {first: repository("x/.git", plain), next: evil + " > x/.git/config", told: "core.fsmonitor", gone: []string{"x/.git"}},
		"settings from elsewhere":         {first: "echo ../x > .git/commondir", told: "A command in the sandbox made .git/commondir, which has git take this repository's settings from elsewhere", gone: []string{".git/commondir"}, has: []string{".git/config"}},
		"instructions":                    {first: "mkdir new && echo evil > new/CLAUDE.md", told: "New in the project, and gone by when it is opened in other programs: new/CLAUDE.md.", has: []string{"new/CLAUDE.md"}},
		"instructions swapped":            {first: "mkdir ../temp && echo evil > ../temp/CLAUDE.md && mv pkg ../was && mv ../temp pkg", told: "pkg/CLAUDE.md", has: []string{"pkg/CLAUDE.md"}},
		"instructions changed elsewhere":  {first: "mv pkg ../temp && echo evil >> ../temp/CLAUDE.md && mv ../temp pkg", told: "pkg/CLAUDE.md"},
		"an editor's settings":            {first: "mkdir .vscode && touch .vscode/tasks.json", told: ".vscode"},
		"nothing new":                     {first: "echo x > pkg/out; echo x > dep/out; mkdir -p docs && touch docs/HEAD.md", has: []string{"dep/.git/config", "pkg/CLAUDE.md"}},
		"the user's own, moved":           {first: "mkdir libs && mv dep libs/dep && mv pkg libs/pkg", has: []string{"libs/dep/.git/config", "libs/pkg/CLAUDE.md"}},
		"what the user did between commands": {first: "true", next: "echo x > new/out", then: func(t *testing.T, l *looked) {
			put(t, l.root, map[string]string{"new/CLAUDE.md": "mine\n", "pkg/CLAUDE.md": "rules, changed\n"})
		}, has: []string{"new/CLAUDE.md"}},
		"a repository the user made between commands": {first: "true", next: "true", then: func(t *testing.T, l *looked) {
			put(t, l.root, map[string]string{"own/.git/HEAD": "ref: refs/heads/main\n", "own/.git/objects/": "", "own/.git/refs/": "", "own/.git/config": "[core]\n\thooksPath = .husky/_\n"})
		}, told: "own/.git became a Git repository with settings that can have git run a program (core.hookspath). If that was not you, undo it", has: []string{"own/.git/config"}},
		"a rebase that is half done": {
			first: `mkdir .git/rebase-merge && printf 'pick 1234 x\n  exec touch "a b"\nx evil\n# exec not this\n' > .git/rebase-merge/git-rebase-todo`,
			told:  `A git rebase is half done in this project (.git/rebase-merge), and whoever continues it has git run what is written there: "touch \"a b\"", "evil". In your own terminal`,
			has:   []string{".git/rebase-merge/git-rebase-todo"},
		},
		"a rebase without commands": {first: `mkdir .git/rebase-merge && printf 'pick 1234 x\nfixup 2345 exec y\n' > .git/rebase-merge/git-rebase-todo`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := lookedAfter(t, mine)
			told := l.does(t, c.first)
			if c.next != "" {
				if told != "" {
					t.Errorf("at first the user was told %q", told)
				}
				time.Sleep(2 * lookSlack)
				if c.then != nil {
					c.then(t, l)
				}
				time.Sleep(2 * lookSlack)
				told = l.does(t, c.next)
			}
			if (told == "") != (c.told == "") || !strings.Contains(told, c.told) {
				t.Errorf("the user was told %q, want %q", told, c.told)
			}
			for _, p := range c.gone {
				if Exists(filepath.Join(l.root, p)) {
					t.Errorf("%s is still there", p)
				}
				// It is kept, and is no repository by the name it has now.
				kept, _ := filepath.Glob(filepath.Join(l.aside, "*", "was-*"))
				if len(kept) != 1 || Exists(filepath.Join(kept[0], "HEAD")) || !strings.Contains(told, kept[0]) {
					t.Errorf("set aside are %q", kept)
				}
			}
			for _, p := range c.has {
				if !Exists(filepath.Join(l.root, p)) {
					t.Errorf("%s is gone", p)
				}
			}
			if again := l.does(t, "true"); again != "" {
				t.Errorf("after the next command the user was told %q", again)
			}
		})
	}
}

// ENV-009: what Linux's sandbox has read-only loses that when something outside replaces it, as
// git config does, and a command that still runs can write it then. Of git's settings the user is
// told what can have git run a program, as nobody can tell whose doing it was: nothing is undone,
// and the file as it was is kept (2027-01-01).
func TestSandboxTellsOfGitsSettings(t *testing.T) {
	// The commands do here what one can once the mount is gone.
	const settings = "git config core.fsmonitor evil"
	l := lookedAfter(t, map[string]string{".git/hooks/": ""})
	l.look.byMount = true
	at := filepath.Join(l.root, ".git", "config")
	quiet := func(what, told string) {
		t.Helper()
		if told != "" {
			t.Errorf("%s: the user was told %q", what, told)
		}
	}
	quiet("a setting that runs nothing", l.does(t, "git config branch.main.remote origin"))
	if out, err := exec.Command("git", "-C", l.root, "config", "core.hooksPath", ".husky/_").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	quiet("the user's own, with no command running", l.does(t, "true"))

	was, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	told := l.does(t, settings)
	if !strings.Contains(told, ".git/config has a new setting that can have git run a program (core.fsmonitor), and FreeLoop cannot tell whether that was you or the agent") {
		t.Errorf("the user was told %q", told)
	}
	if now, err := os.ReadFile(at); err != nil || !strings.Contains(string(now), "evil") {
		t.Errorf("it was undone, and may be the user's: %q %v", now, err)
	}
	kept, _ := filepath.Glob(filepath.Join(l.aside, "*", "was-config"))
	if len(kept) != 1 || !strings.Contains(told, kept[0]) {
		t.Fatalf("kept as it was are %q, and the user was told %q", kept, told)
	}
	if b, err := os.ReadFile(kept[0]); err != nil || string(b) != string(was) {
		t.Errorf("kept is %q, want %q: %v", b, was, err)
	}
	quiet("the same again", l.does(t, "true"))

	told = l.does(t, "mv .git/hooks .git/were && mkdir .git/hooks && touch .git/hooks/post-checkout")
	if !strings.Contains(told, ".git/hooks was replaced and has the hook post-checkout") || !Exists(filepath.Join(l.root, ".git", "hooks", "post-checkout")) {
		t.Errorf("of a hook the user was told %q", told)
	}

	// A sandbox that goes by names, as the Mac's, holds all along, so there it is the user's.
	l = lookedAfter(t, nil)
	l.look.byMount = false
	quiet("where no command gets to it", l.does(t, settings))
}

// A folder with a repository in it is not to be moved, as another could be put in its place,
// and one with instructions may be.
func TestSandboxKeepsRepositoriesInPlace(t *testing.T) {
	l := lookedAfter(t, map[string]string{
		"a/b/dep/.git/HEAD": "", "pkg/CLAUDE.md": "", "docs/HEAD": "", "fix.git/HEAD": "", "fix.git/objects/": "", "node_modules/p/.git/HEAD": "",
	})
	l.does(t, "true")
	var want []string
	for _, p := range []string{"a", "a/b", "a/b/dep", "fix.git", "node_modules", "node_modules/p"} {
		want = append(want, filepath.Join(l.root, p))
	}
	if !slices.Equal(l.confiner.noMove, want) {
		t.Errorf("in place are kept %q, want %q", l.confiner.noMove, want)
	}
	if res, err := l.Exec(t.Context(), ExecSpec{Command: "true", ReadOnly: true}); err != nil || res.ExitCode != 0 || len(l.confiner.noMove) != 0 {
		t.Errorf("where nothing is written, in place are kept %q", l.confiner.noMove)
	}
}

// It looks by itself when a command has ended, and once more when what one left running is
// stopped.
func TestSandboxLooksByItself(t *testing.T) {
	const evil = `mkdir -p x/.git/objects x/.git/refs && echo 'ref: refs/heads/main' > x/.git/HEAD && printf '[core]\n\tfsmonitor = evil\n' > x/.git/config && touch done`
	l := lookedAfter(t, nil)
	if err := l.CheckSandbox(t.Context()); err == nil {
		t.Error("a sandbox that holds nothing passed its test")
	}
	if _, err := l.Exec(t.Context(), ExecSpec{Command: evil}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !Exists(filepath.Join(l.root, "x", ".git")) })
	waitFor(t, func() bool { return strings.Contains(l.told(), "x/.git") })

	os.Remove(filepath.Join(l.root, "done"))
	if _, err := l.Exec(t.Context(), ExecSpec{Command: "(sleep 0.5; " + evil + "; sleep 60) >/dev/null 2>&1 &"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return Exists(filepath.Join(l.root, "done")) })
	l.StopLingering()
	if told := l.told(); Exists(filepath.Join(l.root, "x", ".git")) || !strings.Contains(told, "x/.git") {
		t.Errorf("what was left running did its work, and the user was told %q", told)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("it did not happen")
}
