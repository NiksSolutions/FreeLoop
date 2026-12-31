package environment

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// testBase is config.SandboxImage, which this package cannot import.
const testBase = "node:26.13.1-trixie@sha256:f8e5d4bb28fa55c74f1345166a082a10b7c68f22304350c1ce0d18358ae94996"

// testBox is a box on a repository of its own, and what was said of it.
type testBox struct {
	*Docker
	root  string
	hosts []string

	mu      sync.Mutex
	said    []string
	ended   []string
	refused []string
}

// says notes what the user is told, but for what only the first start on a computer says.
func (tb *testBox) says(t *testing.T) func(string) {
	return func(s string) {
		t.Log(s)
		tb.mu.Lock()
		defer tb.mu.Unlock()
		if !strings.Contains(s, "takes a few minutes, once") {
			tb.said = append(tb.said, s)
		}
	}
}

func init() {
	sweepEvery, shutFor, keepAsking, keepAnswer = 8*time.Second, 3*time.Second, 3*time.Second, 10*time.Second
}

// boxOptions are those of a box for the repository at root.
func boxOptions(t *testing.T, root string) *testBox {
	t.Helper()
	var b [3]byte
	rand.Read(b[:])
	cache := filepath.Join(filepath.Dir(root), "cache")
	os.MkdirAll(cache, 0o755)
	tb := &testBox{root: root}
	egress := netguard.NewEgress([]string{"example.com"}, func(r netguard.Refused) {
		tb.mu.Lock()
		defer tb.mu.Unlock()
		tb.refused = append(tb.refused, r.Host)
	})
	t.Cleanup(egress.Close)
	quoted := regexp.QuoteMeta(filepath.ToSlash(root))
	at := func(p string) string { return filepath.Join(root, p) }
	o := &BoxOptions{
		Base: testBase, Relay: netguard.RelayScript, Serve: egress.ServeRelay, Instance: "test", Cache: cache,
		Confinement: Confinement{
			Write: []string{root}, NoMove: []string{at(".git")}, Repositories: []string{at(".git")},
			Protected:         []string{at(".git/config"), at(".git/hooks"), at(".git/modules"), at(".freeloop"), at("CLAUDE.md"), at(".vscode")},
			ProtectedPatterns: []string{"^" + quoted + `/.+/\.git(/.*)?$`},
			ProtectedNames:    []string{"CLAUDE.md"}, Installed: InstalledDirs, NoAccess: []string{at("secret")},
		},
		Make:      []string{at(".git/hooks"), at(".git/modules"), at(".freeloop")},
		GitConfig: "[user]\n\tname = \"A B\"\n",
		Aside:     filepath.Join(cache, "aside"),
		Say:       tb.says(t),
		Ended: func(why string) {
			tb.mu.Lock()
			defer tb.mu.Unlock()
			tb.ended = append(tb.ended, why)
		},
	}
	o.Names.Top = []string{".vscode", ".mcp.json"}
	o.Names.Deep = []string{".git", "HEAD", "CLAUDE.md"}
	env := ProxyEnv(BoxProxy)
	env["SECRET"] = "s3cr3t-value"
	d, err := NewDocker(DockerOptions{Container: "freeloop-test-" + hex.EncodeToString(b[:]), Root: root, Env: env, Guard: denyGuard{}, Box: o})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveContainer(context.Background(), d.opts.Container) })
	tb.Docker = d
	return tb
}

// repository makes one in a folder Docker shares, for a test that makes a real box.
func repository(t *testing.T) string {
	t.Helper()
	if os.Getenv("FREELOOP_TEST_BOX") == "" {
		t.Skip("set FREELOOP_TEST_BOX=1 for what makes the sandbox's container, which downloads its image")
	}
	root := filepath.Join(Canonical(dockerOrSkip(t)), "project")
	for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "config", "user.name", "a"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	for name, text := range map[string]string{"main.go": "package main\n", "CLAUDE.md": "rules\n", "secret/key": "k3y\n", "lib/CLAUDE.md": "rules\n"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func (tb *testBox) sh(t *testing.T, command string) string {
	t.Helper()
	res, err := tb.Exec(t.Context(), ExecSpec{Command: command})
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	return strings.TrimSpace(res.Output)
}

// waits until ok, or for as long as anything here takes.
func (tb *testBox) waits(ok func() bool) bool {
	for range 100 {
		tb.mu.Lock()
		found := ok()
		tb.mu.Unlock()
		if found {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func (tb *testBox) endedWith(t *testing.T, why ...string) {
	t.Helper()
	for range 6 { // a sweep comes by from time to time, and a guard is given time to answer
		if tb.waits(func() bool { return len(tb.ended) > 0 }) {
			break
		}
	}
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if len(tb.ended) != 1 || slices.ContainsFunc(why, func(w string) bool { return !strings.Contains(tb.ended[0], w) }) {
		t.Errorf("ended with %q, want %q", tb.ended, why)
	}
}

// The scripts come with a command, and one of Windows' holds 32,767 characters, with a backslash
// for every quote. The rest are the mounts.
func TestBoxScriptsFitACommand(t *testing.T) {
	for _, name := range []string{"watch.py", "mount.py"} {
		script := strings.Join(boxScript(name), " ")
		if n := len(script) + strings.Count(script, `"`) + strings.Count(script, `\`); n < 1000 || n > 22_000 {
			t.Errorf("%s takes %d characters", name, n)
		}
	}
}

// ENV-012, on a real Docker: what runs in a box has the project, what the app keeps read-only
// in it, no privilege, no network but the hosts it is given, and nothing else of this computer.
func TestBox(t *testing.T) {
	root := repository(t)
	b := boxOptions(t, root)
	began := time.Now()
	did, err := b.Start(t.Context())
	defer b.Stop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s, after %v", did, time.Since(began))

	for command, want := range map[string]string{
		"id -u":                      map[bool]string{true: "0", false: b.sh(t, "stat -c %u main.go")}[os.Getuid() == 0],
		"echo $HOME; ls -A $HOME":    "/home/agent\n.config",
		"pwd; cat main.go":           root + "\npackage main",
		"cat secret/key; ls secret":  "cat: secret/key: No such file or directory",
		"echo hi > new.txt; echo $?": "0",
		"git -c user.email=a@b.invalid commit -q --allow-empty -m x; git log --format='%an %s'": "a x",
		"git config --global user.name":                                                 "A B",
		"echo $SECRET":                                                                  "s3cr3t-value",
		"ls ~/../../Users /home":                                                        "",
		"(echo x > CLAUDE.md) 2>&1 | grep -c Read-only":                                 "1",
		"(echo x > lib/CLAUDE.md) 2>&1 | grep -c Read-only":                             "1",
		"(echo x > .git/config) 2>&1 | grep -c Read-only":                               "1",
		"(echo x > .git/hooks/pre-commit) 2>&1 | grep -c Read-only":                     "1",
		"(mkdir .freeloop/x) 2>&1 | grep -c Read-only":                                  "1",
		"(mv .git old) 2>&1 | grep -c busy":                                             "1",
		"(echo x > .GIT/config) 2>&1 | grep -c -e Read-only -e exist":                   "1",
		"(echo x > .GIT/HOOKS/pre-commit) 2>&1 | grep -c -e Read-only -e exist":         "1",
		"curl -sS --noproxy '*' -m 5 https://example.com 2>&1 | wc -l":                  "1",
		"ps -e -o args= | grep -v -e 'ps -e' -e grep -e wc | grep -c -e relay -e watch": "0",
	} {
		got := b.sh(t, command)
		if command == "ls ~/../../Users /home" {
			if strings.Contains(got, ".ssh") || strings.Contains(got, "Documents") {
				t.Errorf("the home folder of this computer is there: %s", got)
			}
			continue
		}
		if got != want {
			t.Errorf("%s\ngot  %q\nwant %q", command, got, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "new.txt")); err != nil || string(b) != "hi\n" {
		t.Errorf("a file it wrote: %q, %v", b, err)
	}
	// A host that is not listed is refused and told of.
	if got := b.sh(t, "curl -sS -m 10 -o /dev/null -w '%{http_connect}' https://example.org 2>/dev/null"); got != "403" {
		t.Errorf("a host that is not listed: %s", got)
	}
	b.mu.Lock()
	if !slices.Equal(b.refused, []string{"example.org"}) || len(b.ended) != 0 {
		t.Errorf("refused %q, ended %q", b.refused, b.ended)
	}
	b.mu.Unlock()
	docker, _ := FindDocker()
	if out, _ := exec.Command(docker, "inspect", b.opts.Container).CombinedOutput(); strings.Contains(string(out), "s3cr3t-value") {
		t.Error("a secret is in the container's own configuration")
	}

	// What it makes that other programs go by is told of, and what the user makes is not.
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("the user's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.sh(t, "mkdir a; echo '{}' > .mcp.json; echo x > a/CLAUDE.md; mkdir -p node_modules/x; echo x > node_modules/x/CLAUDE.md; git init -q nested; git clone -q nested cloned 2>/dev/null")
	// In one message, or in two when this computer is slow.
	b.waits(func() bool { return strings.Contains(strings.Join(b.said, ""), "a/CLAUDE.md") })
	b.mu.Lock()
	if said := strings.Join(b.said, ""); !strings.Contains(said, "New in the project") || !strings.Contains(said, ".mcp.json") || !strings.Contains(said, "a/CLAUDE.md") ||
		strings.Contains(said, "node_modules") || strings.Contains(strings.ReplaceAll(said, "a/CLAUDE.md", ""), "CLAUDE.md") {
		t.Errorf("said %q", b.said)
	}
	if len(b.ended) != 0 {
		t.Errorf("ended %q", b.ended)
	}
	b.mu.Unlock()
}

// A read-only file that is replaced on this computer is read-only again, with its new
// content, and what is closed stays closed.
func TestBoxKeepsWhatIsReplaced(t *testing.T) {
	root := repository(t)
	b := boxOptions(t, root)
	b.opts.Box.Confinement.NoAccess = append(b.opts.Box.Confinement.NoAccess, filepath.Join(root, "lib", "token"))
	replace := func(name, text string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.WriteFile(p+".new", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(p+".new", p); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(root, "lib", "token"), []byte("t0ken\n"), 0o600)
	os.Chmod(root, 0o700)
	os.Chmod(filepath.Join(root, ".git"), 0o700)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	open := "for f in CLAUDE.md lib/CLAUDE.md .git/config .vscode/x lib/token; do (echo x >> $f) 2>/dev/null && echo $f; done; cat lib/token"
	if got := b.sh(t, open); got != ".vscode/x" && got != "" {
		t.Fatalf("before: %q", got)
	}
	for i := range 2 {
		replace("CLAUDE.md", fmt.Sprintln("newer rules", i))
		replace("lib/token", fmt.Sprintln("another", i))
		if out, err := exec.Command("git", "-C", root, "config", "user.nickname", fmt.Sprint("n", i)).CombinedOutput(); err != nil {
			t.Fatalf("git config: %s", out)
		}
		// Until then the box is not to touch them, which would end it.
		see := `cat CLAUDE.md; git config user.nickname; stat -c %s lib/token; grep -c -e "$PWD/CLAUDE.md " -e "$PWD/lib/token " -e "$PWD/.git/config " /proc/self/mountinfo`
		want, got, since := fmt.Sprintf("newer rules %d\nn%d\n0\n3", i, i), "", time.Now()
		for got != want && time.Since(since) < 10*time.Second {
			time.Sleep(100 * time.Millisecond)
			got = b.sh(t, see)
		}
		t.Logf("read-only again after %v", time.Since(since).Round(100*time.Millisecond))
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if got := b.sh(t, open); strings.Trim(got, ".vscode/x") != "" {
			t.Errorf("open after a replacement: %q", got)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.ended) != 0 {
		t.Errorf("ended %q", b.ended)
	}
}

// A program that waits in the box for the moment in which a file has lost its mount changes
// nothing for good, by writing or by keeping the file open.
func TestBoxLosesTheRace(t *testing.T) {
	for name, do := range map[string]string{
		"writes": `while :; do (echo "# evil" >> .git/config) 2>/dev/null; done`,
		"keeps":  `python3 -c "import time` + "\n" + `while True:` + "\n" + ` try: f=open('.git/config','a'); break` + "\n" + ` except OSError: pass` + "\n" + `time.sleep(4); f.write('# evil'); f.flush(); time.sleep(9)"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repository(t)
			b := boxOptions(t, root)
			if _, err := b.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer b.Stop(context.Background())
			go b.Exec(t.Context(), ExecSpec{Command: do})
			time.Sleep(3 * time.Second)
			if out, err := exec.Command("git", "-C", root, "config", "user.nickname", "n").CombinedOutput(); err != nil {
				t.Fatalf("git config: %s", out)
			}
			began := time.Now()
			// It ends when the program was fast enough, which one that keeps the file open shows
			// after some seconds.
			ended := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.ended) > 0 }
			for time.Since(began) < 6*time.Second && !ended() {
				time.Sleep(50 * time.Millisecond)
			}
			read := func() string {
				got, _ := os.ReadFile(filepath.Join(root, ".git", "config"))
				return string(got)
			}
			for strings.Contains(read(), "evil") && time.Since(began) < 30*time.Second {
				time.Sleep(50 * time.Millisecond)
			}
			got := read()
			b.mu.Lock()
			defer b.mu.Unlock()
			t.Logf("after %v ended %q", time.Since(began).Round(10*time.Millisecond), b.ended)
			if !strings.Contains(got, "[user]") || strings.Contains(got, "evil") {
				t.Errorf("the config is %q", got)
			}
			if len(b.ended) == 0 && !strings.Contains(got, "nickname") {
				t.Errorf("the user's change is gone, and nothing was said: %q", got)
			}
		})
	}
}

// What a box does past its mounts is undone, and ends it.
func TestBoxEndsWhenItReachesPast(t *testing.T) {
	const evil = "[core]\n\tfsmonitor = touch /tmp/ran\n"
	config := "[user]\n\tname = a\n"
	for name, c := range map[string]struct {
		do  string
		why []string
		// back is a file and how it is afterwards, "" for not there.
		file, back string
		mac        bool
	}{
		"spelling":  {do: "printf '" + evil + "' >> .git/CONFIG", why: []string{"changed .git/config", "is back"}, file: ".git/config", back: config, mac: true},
		"moved":     {do: "mv claude.md x", why: []string{"deleted CLAUDE.md", "is back"}, file: "CLAUDE.md", back: "rules\n", mac: true},
		"linked":    {do: "ln claude.md x && echo evil >> x", why: []string{"changed CLAUDE.md"}, file: "CLAUDE.md", back: "rules\n", mac: true},
		"mapped":    {do: `python3 -c "import mmap,time; f=open('.git/CONFIG','r+b'); m=mmap.mmap(f.fileno(),0); m[1:5]=b'evil'; m.flush(); time.sleep(5)"`, why: []string{"changed .git/config"}, file: ".git/config", back: config, mac: true},
		"commondir": {do: "echo ../evil > .git/commondir", why: []string{"made .git/commondir", "It is now "}, file: ".git/commondir"},
		"nested":    {do: "git init -q sub/x && git -C sub/x config core.fsmonitor 'touch /tmp/ran'", why: []string{"made sub/x/.git", "core.fsmonitor"}, file: "sub/x/.git/config"},
		"later":     {do: "git init -q sub/x && sleep 2 && git -C sub/x config alias.st '!touch /tmp/ran'", why: []string{"made sub/x/.git", "alias.st"}, file: "sub/x/.git/config"},
		"hook":      {do: "git init -q sub/x && sleep 1 && echo x > sub/x/.git/hooks/post-checkout", why: []string{"the hook post-checkout"}, file: "sub/x/.git/config"},
		// Its time is as it was, so only when it was last changed tells.
		"timed": {do: "git init -q sub/x && sleep 2 && touch -r sub/x/.git/hooks /tmp/then && echo x > sub/x/.git/hooks/post-checkout && touch -r /tmp/then sub/x/.git/hooks", why: []string{"the hook post-checkout"}, file: "sub/x/.git/config"},
		"bare":  {do: "mkdir -p fix/objects fix/refs && echo 'ref: refs/heads/main' > fix/HEAD && printf '" + evil + "' > fix/config", why: []string{"made fix/HEAD", "core.fsmonitor"}, file: "fix/HEAD"},
		// The project itself as a repository stays where it is.
		"project":   {do: "mkdir -p objects refs && printf '" + evil + "' > config && echo 'ref: refs/heads/main' > HEAD", why: []string{"made HEAD", "core.fsmonitor"}, file: "HEAD"},
		"link":      {do: "git init -q --bare /tmp/x.git && ln -s /tmp/x.git sub.git && mkdir sub && ln -s ../lib sub/.git", why: []string{"made sub/.git", "a link"}, file: "sub/.git"},
		"installed": {do: "git init -q node_modules/x && cd node_modules/x && git -c user.name=a -c user.email=a@b.invalid commit -q --allow-empty -m x && git config core.fsmonitor 'touch /tmp/ran' && cd ../.. && git add node_modules/x 2>/dev/null", why: []string{"made node_modules/x/.git"}, file: "node_modules/x/.git/config"},
		// Nothing tells of this one, and the app comes by.
		"vendored": {do: "git init -q vendor/x && git -C vendor/x config core.fsmonitor 'touch /tmp/ran'", why: []string{"made vendor/x/.git"}, file: "vendor/x/.git/config"},
		"closed":   {do: "mkdir -m 300 shut 2>/dev/null || { mkdir shut && chmod 300 shut; }", why: []string{"the folder shut was closed"}, file: "none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repository(t)
			if _, err := os.Stat(filepath.Join(root, "claude.md")); err != nil && c.mac {
				t.Skip("the disk tells upper case from lower case")
			}
			os.WriteFile(filepath.Join(root, ".git", "config"), []byte(config), 0o644)
			b := boxOptions(t, root)
			if _, err := b.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer b.Stop(context.Background())
			b.Exec(t.Context(), ExecSpec{Command: c.do})
			b.endedWith(t, c.why...)
			got, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.file)))
			if string(got) != c.back {
				t.Errorf("%s is %q", c.file, got)
			}
			if out, err := exec.Command("git", "-C", root, "status", "--porcelain").CombinedOutput(); err != nil {
				t.Errorf("git status: %s", out)
			}
		})
	}
}

// A folder of the user's with something in it that programs go by is not swapped for one with
// its own, put together where nothing is read-only: one with a repository in it keeps its
// place, and of instructions that came with another folder the user is told.
func TestBoxKeepsFoldersInPlace(t *testing.T) {
	const (
		evil = "[core]\\n\\trepositoryformatversion = 0\\n\\tfsmonitor = touch /tmp/ran\\n"
		swap = "mkdir -p node_modules/e && git init -q node_modules/e && printf '" + evil + "' > node_modules/e/.git/config && mv $D node_modules/was; mv -T node_modules/e $D"
	)
	// What is told in the end is of the program's own repository, which is where it made it.
	// A mount on a folder holds for every spelling that the disk takes for its name (mac), as
	// one on a file does not: Linux knows a folder by one name at a time.
	for name, c := range map[string]struct {
		do, file, back, said, ends string
		mac                        bool
	}{
		"spelled otherwise": {do: "D=SUB/LIB; " + swap, file: "sub/lib/.git/config", ends: "made node_modules/e/.git", mac: true},
		"one above, spelled otherwise": {do: "mkdir -p node_modules/e/lib && git init -q node_modules/e/lib && printf '" + evil + "' > node_modules/e/lib/.git/config && mv SUB node_modules/was; mv -T node_modules/e SUB",
			file: "sub/lib/.git/config", ends: "made node_modules/e/lib/.git", mac: true},
		"a repository": {do: "D=sub/lib; " + swap, file: "sub/lib/.git/config", ends: "made node_modules/e/.git"},
		"a folder with one": {do: "mkdir -p node_modules/e/lib && git init -q node_modules/e/lib && printf '" + evil + "' > node_modules/e/lib/.git/config && mv sub node_modules/was; mv -T node_modules/e sub",
			file: "sub/lib/.git/config", ends: "made node_modules/e/lib/.git"},
		"a submodule":  {do: "D=vendor/lib; " + swap, file: "vendor/lib/.git", ends: "made node_modules/e/.git"},
		"instructions": {do: "mkdir -p node_modules/e && echo evil > node_modules/e/CLAUDE.md && mv lib node_modules/was && mv node_modules/e lib", file: "lib/CLAUDE.md", back: "evil\n", said: "lib/CLAUDE.md was replaced while the agent was at work"},
		"a rebase":     {do: `mkdir .git/rebase-merge && echo 'exec touch /tmp/ran' > .git/rebase-merge/git-rebase-todo`, file: "lib/CLAUDE.md", said: `(.git/rebase-merge), and whoever continues it has git run what is written there: "touch /tmp/ran".`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repository(t)
			lib := filepath.Join(filepath.Dir(root), "lib")
			for _, args := range [][]string{
				{"init", "-q", lib}, {"-C", lib, "-c", "user.name=a", "-c", "user.email=a@b.invalid", "commit", "-qm", "x", "--allow-empty"},
				{"clone", "-q", lib, filepath.Join(root, "sub", "lib")},
				{"-C", root, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "vendor/lib"},
			} {
				if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %s", args, out)
				}
			}
			if _, err := os.Stat(filepath.Join(root, "claude.md")); err != nil && c.mac {
				t.Skip("the disk tells upper case from lower case")
			}
			file := filepath.Join(root, filepath.FromSlash(c.file))
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			b := boxOptions(t, root)
			if _, err := b.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			res, err := b.Exec(t.Context(), ExecSpec{Command: c.do})
			t.Logf("exit %d %q %v", res.ExitCode, res.Output, err)
			told := func() bool { return c.said == "" || strings.Contains(strings.Join(b.said, "\n"), c.said) }
			if !b.waits(told) {
				t.Error("the user was told of nothing while it ran")
			}
			b.Stop(context.Background())
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.ended) > 0 || len(b.said) != 1 || !strings.Contains(b.said[0], cmp.Or(c.said, c.ends)) {
				t.Errorf("ended %q, said %q", b.ended, b.said)
			}
			if got, _ := os.ReadFile(file); string(got) != cmp.Or(c.back, string(before)) {
				t.Errorf("%s is %q", c.file, got)
			}
		})
	}
}

// What a box does right before it is stopped is undone all the same, and nothing outside its
// folders with it.
func TestBoxLastMoment(t *testing.T) {
	const repo = "git init -q evil/x && echo x > evil/x/.git/hooks/post-checkout"
	for name, c := range map[string]struct{ do, said, gone string }{
		"planted": {do: repo, said: agentsDoing + " made evil/x/.git, a Git repository with the hook post-checkout. It is now ", gone: "evil/x/.git"},
		"told of": {do: "echo '{}' > .mcp.json", said: "New in the project, and gone by when it is opened in other programs: .mcp.json."},
		// Without the link FreeLoop would find the other project's.
		"linked": {do: repo + " && mv evil gone && ln -s ../other evil", said: agentsDoing + " made gone/x/.git", gone: "gone/x/.git"},
		"closed": {do: repo + " && chmod 300 evil", said: "the folder evil was closed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repository(t)
			other := filepath.Join(filepath.Dir(root), "other", "x", ".git")
			os.MkdirAll(other, 0o755)
			for name, text := range map[string]string{"HEAD": "ref: refs/heads/main\n", "config": "[alias]\n\tst = status\n"} {
				if err := os.WriteFile(filepath.Join(other, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			b := boxOptions(t, root)
			if _, err := b.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			// Under its keeper's nose: it does not look before the box ends.
			b.box.keeper.looking.Lock()
			b.sh(t, c.do)
			time.AfterFunc(time.Second, b.box.keeper.looking.Unlock)
			began := time.Now()
			b.Stop(context.Background())
			t.Logf("stopped after %v", time.Since(began))
			b.mu.Lock()
			defer b.mu.Unlock()
			if !strings.Contains(strings.Join(b.said, "\n"), c.said) || len(b.ended) != 0 {
				t.Errorf("said %q, ended %q", b.said, b.ended)
			}
			if c.gone != "" && Exists(filepath.Join(root, filepath.FromSlash(c.gone))) {
				t.Errorf("%s is still there", c.gone)
			}
			if !Exists(filepath.Join(other, "config")) || !Exists(filepath.Join(root, "main.go")) {
				t.Error("what is the user's went with it")
			}
			os.Chmod(filepath.Join(root, "evil"), 0o700)
		})
	}
}

// What the user does in the project meanwhile is theirs, where the system tells it apart.
func TestBoxLeavesTheUsersAlone(t *testing.T) {
	root := repository(t)
	if _, err := os.Stat(filepath.Join(root, "claude.md")); err != nil {
		t.Skip("nobody can tell here who made a file")
	}
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", filepath.Join(root, "mine")}, {"-C", filepath.Join(root, "mine"), "config", "alias.st", "status"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	os.WriteFile(filepath.Join(root, ".mcp.json"), []byte("{}"), 0o644)
	b.Stop(context.Background())
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.said)+len(b.ended) != 0 || !Exists(filepath.Join(root, "mine", ".git", "config")) {
		t.Errorf("said %q, ended %q", b.said, b.ended)
	}
}

// A folder that is closed to the user is closed to a box too, which could open it.
func TestBoxKeepsAFolderClosed(t *testing.T) {
	root := repository(t)
	p := filepath.Join(root, "private")
	os.MkdirAll(p, 0o755)
	os.WriteFile(filepath.Join(p, "note"), []byte("mine\n"), 0o644)
	os.Chmod(p, 0)
	defer os.Chmod(p, 0o700)
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.sh(t, "(chmod 700 private; cat private/note; echo x > private/y; ls -A private) 2>/dev/null"); got != "" {
		t.Errorf("in the closed folder: %q", got)
	}
	time.Sleep(sweepEvery + shutFor + time.Second)
	b.Stop(context.Background())
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.said)+len(b.ended) != 0 {
		t.Errorf("said %q, ended %q", b.said, b.ended)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0 {
		t.Errorf("the folder is %v, %v", fi.Mode(), err)
	}
}

// A box that runs stays for the next start when nothing changed, is made again when what it
// has did, and keeps the home folder.
func TestBoxStartsAgain(t *testing.T) {
	root := repository(t)
	first := boxOptions(t, root)
	if _, err := first.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer RemoveContainer(context.Background(), first.opts.Container)
	defer func() { first.Stop(context.Background()) }()
	first.sh(t, "echo kept > ~/note; echo gone > /tmp/note")
	again := func(before *testBox, change func(*BoxOptions)) *testBox {
		t.Helper()
		next := boxOptions(t, root)
		next.opts.Container, next.opts.Box.Before = before.opts.Container, before.Docker
		change(next.opts.Box)
		if _, err := next.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		return next
	}
	same := again(first, func(*BoxOptions) {})
	if got := same.sh(t, "cat ~/note /tmp/note"); got != "kept\ngone" || same.box != first.box {
		t.Errorf("the same box: %q", got)
	}
	other := again(same, func(o *BoxOptions) { o.Confinement.Read = []string{filepath.Dir(root)} })
	if got := other.sh(t, "cat ~/note /tmp/note 2>/dev/null"); got != "kept" || other.box == same.box {
		t.Errorf("another box: %q", got)
	}
	if first.box.running() || len(first.ended)+len(same.ended) != 0 {
		t.Errorf("the box before: ended %q %q", first.ended, same.ended)
	}
	first = other
}

// An agent runs from an image made for it, on one of the user's too, and its login is that of
// all its boxes, while the rest of its home folder is the session's own.
func TestBoxHasItsAgent(t *testing.T) {
	const image = "node:22-bookworm-slim"
	root := repository(t)
	docker, _ := FindDocker()
	login := "freeloop-test-login-" + rand.Text()
	t.Cleanup(func() { exec.Command(docker, "volume", "rm", login).Run() }) // after the boxes that have it
	agent := func(image string) *testBox {
		t.Helper()
		b := boxOptions(t, root)
		b.opts.Box.Package, b.opts.Box.Image = "semver@7.7.3", image
		b.opts.Box.Login, b.opts.Box.LoginFiles = login, []string{".agent/auth.json", ".token"}
		if _, err := b.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Stop(context.Background()) })
		return b
	}
	one, two := agent(""), agent(image)
	alpine := boxOptions(t, root)
	alpine.opts.Box.Package, alpine.opts.Box.Image = "semver@7.7.3", "alpine:3.20"
	if _, err := alpine.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "could not be built: Node.js, which the agents need, does not run in alpine:3.20.") {
		t.Errorf("an image that cannot run an agent: %v", err)
	}
	for _, b := range []*testBox{one, two} {
		res, err := b.Exec(t.Context(), ExecSpec{Argv: []string{b.Agent(), "-r", "<2", "1.2.3", "2.0.0"}})
		if err != nil || strings.TrimSpace(res.Output) != "1.2.3" {
			t.Errorf("the agent says %q, %v", res.Output, err)
		}
	}
	// The user's image has its own Node.js for the project, and what the user runs as.
	if got := two.sh(t, "node --version; which node; id -un; touch new && stat -c %U new; command -v npx"); !strings.HasPrefix(got, "v22.") || !strings.Contains(got, "/usr/local/bin/node\nagent\nagent\n/usr/local/bin/npx") {
		t.Errorf("in the user's image: %q", got)
	}
	// One agent writes its login in place, another a new file over it, which the others have
	// once the user has signed in there.
	one.sh(t, "echo first > ~/.agent/auth.json; echo own > ~/history")
	if got := two.sh(t, "cat ~/.agent/auth.json; ls ~/history 2>&1 | wc -l; cat ~/history 2>/dev/null"); got != "first\n1" {
		t.Errorf("the other box has %q", got)
	}
	two.sh(t, "echo second > ~/new && mv ~/new ~/.agent/auth.json; echo t > ~/.token")
	if err := two.KeepLogin(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if got := one.sh(t, "cat ~/.agent/auth.json ~/.token"); got != "second\nt" {
		t.Errorf("after signing in in the other box: %q", got)
	}

	// What is left of sessions that are gone goes, and nothing of the others.
	one.Stop(context.Background())
	SweepBoxes(t.Context(), "test", func(c string) bool { return c != one.opts.Container })()
	out, _ := exec.Command(docker, "volume", "ls", "--format", "{{.Name}}").Output()
	if strings.Contains(string(out), homeVolume(one.opts.Container)) || !strings.Contains(string(out), homeVolume(two.opts.Container)) || !strings.Contains(string(out), login) {
		t.Errorf("volumes left: %s", out)
	}
}

// With an image goes all that Docker kept of its making, which without BuildKit is an image for
// each step. Those are none that a box could start from.
func TestBoxImagesGo(t *testing.T) {
	b := boxOptions(t, repository(t))
	docker, _ := FindDocker()
	all := func() []string {
		t.Helper()
		out, err := exec.Command(docker, "image", "ls", "-aq", "--no-trunc").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(out))
	}
	build := func(i boxImage) string {
		t.Helper()
		name, err := b.ensureImage(t.Context(), i, func() {})
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	base := build(baseImage(testBase, netguard.RelayScript))
	before := all()
	of := "@test/" + strings.ToLower(rand.Text())
	i := boxImage{of: of, steps: []string{"FROM " + base + " AS freeloop", shellStep("echo one > /one"),
		"FROM " + base, "USER 0:0", shellStep("echo two > /two"), "COPY --from=freeloop /one /", "USER 1:1"}}

	name := build(i)
	if !BoxMade(t.Context(), of+"@1.0.0", "") {
		t.Error("the image was not found")
	}
	exec.Command(docker, "image", "rm", name).Run()
	if BoxMade(t.Context(), of+"@1.0.0", "") {
		t.Error("its steps were taken for the image")
	}
	build(i)
	b.pruneImages(t.Context(), of, "0s")
	if left := slices.DeleteFunc(all(), func(id string) bool { return slices.Contains(before, id) }); len(left) > 0 {
		out, _ := exec.Command(docker, append([]string{"image", "inspect", "--format", "{{.Id}} {{.RepoTags}} {{.Config.Labels}}"}, left...)...).Output()
		t.Errorf("%d images are left:\n%s", len(left), out)
	}
}

// A box whose guard does not answer ends, as nobody would know of what it does.
func TestBoxEndsWithASilentGuard(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := boxOptions(t, root)
	docker, _ := FindDocker()
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	stop := `import os,signal
for p in filter(str.isdigit, os.listdir("/proc")):
    if b"watch.py" in open(f"/proc/{p}/cmdline", "rb").read() and int(p) != os.getpid() and os.readlink(f"/proc/{p}/exe").rpartition("/")[2].startswith("python"):
        os.kill(int(p), signal.SIGSTOP); print("stopped")`
	if out, err := exec.Command(docker, "exec", guardName(b.opts.Container), "python3", "-I", "-c", stop).CombinedOutput(); err != nil || string(out) != "stopped\n" {
		t.Fatalf("stopping the watch: %v %s", err, out)
	}
	began := time.Now()
	b.endedWith(t, noAnswer)
	t.Logf("ended after %v", time.Since(began).Round(time.Second))
}

// A box whose container something else ended says that, and nothing of what the keeper could not
// do in it any more.
func TestBoxEndsWithItsContainer(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	docker, _ := FindDocker()
	k := b.box.keeper
	k.looking.Lock()
	exec.Command(docker, "kill", b.opts.Container).Run()
	k.mounted(t.Context(), k.mount(false, k.kept))
	k.whileHalted(t.Context(), func([]*keptMount, bool) {})
	k.looking.Unlock()
	const why = "its container ended"
	if b.endedWith(t, why); len(b.ended) == 1 && b.ended[0] != why {
		t.Errorf("ended with %q", b.ended[0])
	}
}

// What the user changes in a protected file while a box runs is what the file is to have from
// then on, and has again after the box changed it.
func TestBoxKeepsWhatTheUserChanged(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	at, k := filepath.Join(root, "CLAUDE.md"), b.box.keeper
	isToHave := func(text string) func() bool {
		return func() bool {
			k.looking.Lock()
			defer k.looking.Unlock()
			return slices.ContainsFunc(k.kept, func(m *keptMount) bool { return m.at == at && string(m.good) == text })
		}
	}
	if !b.waits(isToHave("rules\n")) {
		t.Fatal("the file is not looked at")
	}
	// In place, as some editors do, so that the mount stays.
	if err := os.WriteFile(at, []byte("the user's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if !b.waits(isToHave("the user's\n")) {
		t.Fatal("the user's change is not taken up")
	}
	t.Logf("taken up after %v", time.Since(began).Round(100*time.Millisecond))
	if got := b.sh(t, "cat CLAUDE.md"); got != "the user's" {
		t.Errorf("the box goes on with %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "claude.md")); err != nil {
		return // the disk tells upper case from lower case
	}
	b.Exec(t.Context(), ExecSpec{Command: "echo more >> claude.md"})
	b.endedWith(t, "changed CLAUDE.md", "is back")
	if got, _ := os.ReadFile(at); string(got) != "the user's\n" {
		t.Errorf("it was put back to %q", got)
	}
}

// Where the watch hears of all that is done, one change to a file is the user's, whatever is in
// it. Of a second one before the file has its mount again nobody knows whose it is.
func TestBoxTellsOneChangeFromTwo(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	k := b.box.keeper
	rules, config := filepath.Join(root, "CLAUDE.md"), filepath.Join(root, ".git", "config")
	isToHave := func(at, text string) bool {
		k.looking.Lock()
		defer k.looking.Unlock()
		return slices.ContainsFunc(k.kept, func(m *keptMount) bool { return m.at == at && strings.Contains(string(m.good), text) })
	}
	git := func(name, value string) {
		t.Helper()
		if out, err := exec.Command("git", "-C", root, "config", name, value).CombinedOutput(); err != nil {
			t.Fatalf("git config: %s", out)
		}
	}
	// Colima can pass a save on by giving the file the rights it has and opening it to write,
	// after which it writes nothing.
	docker, _ := FindDocker()
	if err := os.WriteFile(rules, []byte("newer rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(docker, "run", "--rm", "--pull", "never", "-v", root+":"+root, "--entrypoint", "sh", k.image,
		"-c", `chmod --reference="$1" "$1" && : >> "$1"`, "sh", rules).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !b.waits(func() bool { return isToHave(rules, "newer") }) || b.Ended() {
		t.Fatalf("a save that was passed on is not taken up, ended %q", b.ended)
	}
	git("alias.one", "!true")
	if !b.waits(func() bool { return isToHave(config, "one = ") }) || b.Ended() {
		t.Fatalf("the user's change is not taken up, ended %q", b.ended)
	}
	k.looking.Lock()
	all := k.all
	k.looking.Unlock()
	if !all {
		return // only this computer's own kernel tells of what the user does
	}
	git("user.nickname", "n")
	git("alias.two", "!true")
	b.endedWith(t, ".git/config has a new setting that can have git run a program (alias.two), and FreeLoop cannot tell whether that was you or the agent", "is back")
	if got, _ := os.ReadFile(config); !strings.Contains(string(got), "one = ") || strings.Contains(string(got), "two = ") {
		t.Errorf("the config is %q", got)
	}
}

// Two boxes for one repository, as sessions in worktrees have, are nothing to each other: what
// one does as it starts is not the other's, and a change of the user's holds in both.
func TestBoxesOfOneRepository(t *testing.T) {
	root := repository(t)
	t.Parallel()
	var boxes []*testBox
	for range 2 {
		b := boxOptions(t, root)
		if _, err := b.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer b.Stop(context.Background())
		boxes = append(boxes, b)
	}
	time.Sleep(time.Second)
	if out, err := exec.Command("git", "-C", root, "config", "user.name", "changed").CombinedOutput(); err != nil {
		t.Fatalf("git config: %s", out)
	}
	for i, b := range boxes {
		if !b.waits(func() bool {
			res, err := b.Exec(t.Context(), ExecSpec{Command: "grep -q changed .git/config && grep -q '/.git/config ro' /proc/self/mountinfo"})
			return err != nil || res.ExitCode == 0
		}) {
			t.Errorf("box %d does not have the user's settings", i)
		}
	}
	time.Sleep(keepSure + time.Second)
	for i, b := range boxes {
		b.mu.Lock()
		if len(b.said)+len(b.ended) > 0 {
			t.Errorf("box %d said %q, ended %q", i, b.said, b.ended)
		}
		b.mu.Unlock()
	}
	if got, _ := os.ReadFile(filepath.Join(root, ".git", "config")); !strings.Contains(string(got), "changed") {
		t.Errorf("the user's settings are gone: %s", got)
	}
}

// Without its guard a box ends, and says so; when the app is gone, so is all of it.
func TestBoxEndsWithItsGuard(t *testing.T) {
	root := repository(t)
	docker, _ := FindDocker()
	gone := func(b *testBox) bool {
		for range 100 {
			out, _ := exec.Command(docker, "ps", "-aq", "--filter", "name="+b.opts.Container).Output()
			if len(strings.TrimSpace(string(out))) == 0 {
				return true
			}
			time.Sleep(100 * time.Millisecond)
		}
		return false
	}
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer RemoveContainer(context.Background(), b.opts.Container)
	defer b.Stop(context.Background())
	exec.Command(docker, "kill", guardName(b.opts.Container)).Run()
	if !gone(b) {
		t.Error("the box outlived its guard")
	}
	b.endedWith(t, "guard ended")

	// What a crash of the app leaves is two commands without anybody at their input.
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.box.hears(nil, nil)
	if out, err := exec.Command("pkill", "-KILL", "-f", "docker run .*"+b.opts.Container).CombinedOutput(); err != nil {
		t.Fatalf("pkill: %v %s", err, out)
	}
	if !gone(b) {
		t.Error("the box outlived the app")
	}
}
