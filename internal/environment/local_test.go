package environment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

type denyGuard struct{ read, write string }

func (g denyGuard) CheckRead(p string) error {
	if g.read != "" && strings.HasPrefix(p, g.read) {
		return ErrProtected
	}
	return nil
}

func (g denyGuard) CheckWrite(p string) error {
	if g.write != "" && strings.HasPrefix(p, g.write) {
		return ErrProtected
	}
	return nil
}

// bashSpelling is how the shell's pwd prints a folder of this computer: as it is,
// except on Windows, where Git Bash spells C:\Users\a as /c/Users/a.
func bashSpelling(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	if vol := filepath.VolumeName(p); len(vol) == 2 && vol[1] == ':' {
		return "/" + strings.ToLower(vol[:1]) + filepath.ToSlash(p[2:])
	}
	return filepath.ToSlash(p)
}

func newTest(t *testing.T, g Guard) *Local {
	t.Helper()
	dir := t.TempDir()
	if g == nil {
		g = denyGuard{}
	}
	l, err := NewLocal(LocalOptions{Root: dir, Guard: g, Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestReadWriteRelativeToRoot(t *testing.T) {
	l := newTest(t, nil)
	if err := l.FS().WriteFile("a/b/c.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	b, err := l.FS().ReadFile("a/b/c.txt")
	if err != nil || string(b) != "hi" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(l.Root(), "a", "b", "c.txt")); err != nil {
		t.Errorf("file not under root: %v", err)
	}
	entries, err := l.FS().ReadDir("a")
	if err != nil || len(entries) != 1 || entries[0].Path != "a/b" || !entries[0].IsDir {
		t.Errorf("ReadDir = %+v, %v", entries, err)
	}
}

func TestGuardIsAppliedToEveryCall(t *testing.T) {
	l := newTest(t, nil)
	l.fs.guard = denyGuard{read: filepath.Join(l.Root(), "secret"), write: filepath.Join(l.Root(), "ro")}
	os.MkdirAll(filepath.Join(l.Root(), "secret"), 0o755)
	os.WriteFile(filepath.Join(l.Root(), "secret", "k"), []byte("needle"), 0o644)
	os.WriteFile(filepath.Join(l.Root(), "open.txt"), []byte("needle"), 0o644)

	if _, err := l.FS().ReadFile("secret/k"); !errors.Is(err, ErrProtected) {
		t.Errorf("ReadFile: err = %v", err)
	}
	if err := l.FS().WriteFile("ro/x", nil); !errors.Is(err, ErrProtected) {
		t.Errorf("WriteFile: err = %v", err)
	}
	if _, err := l.FS().ReadFile("secret/../secret/k"); !errors.Is(err, ErrProtected) {
		t.Errorf("dot-dot path escaped the guard: %v", err)
	}
	matches, _ := l.FS().Grep(context.Background(), ".", "needle", "", false, 0)
	if len(matches) != 1 || matches[0].Path != "open.txt" {
		t.Errorf("Grep returned guarded files: %+v", matches)
	}
	paths, _ := l.FS().Glob(context.Background(), ".", "**/*", 0)
	for _, p := range paths {
		if strings.HasPrefix(p, "secret") {
			t.Errorf("Glob returned guarded path %s", p)
		}
	}
}

func TestGlobAndGrep(t *testing.T) {
	l := newTest(t, nil)
	for p, c := range map[string]string{
		"main.go":             "package main\nfunc Main() {}\n",
		"pkg/x/x.go":          "package x\n// TODO: fix\n",
		"pkg/x/x_test.go":     "package x\n",
		"README.md":           "todo list\n",
		".git/config":         "TODO",
		"node_modules/m/i.js": "TODO",
		"bin.dat":             "\x00\x01TODO",
	} {
		l.FS().WriteFile(p, []byte(c))
	}
	ctx := context.Background()
	got, err := l.FS().Glob(ctx, ".", "**/*.go", 0)
	if err != nil || strings.Join(got, ",") != "main.go,pkg/x/x.go,pkg/x/x_test.go" {
		t.Errorf("Glob = %v, %v", got, err)
	}
	m, err := l.FS().Grep(ctx, ".", "todo", "", true, 0)
	if err != nil || len(m) != 2 {
		t.Fatalf("Grep = %+v, %v", m, err)
	}
	m, _ = l.FS().Grep(ctx, ".", "TODO", "*.go", false, 0)
	if len(m) != 1 || m[0].Path != "pkg/x/x.go" || m[0].Line != 2 {
		t.Errorf("Grep with include = %+v", m)
	}
}

// A line of several megabytes, as in a minified file, is searched too, and so is what
// comes after it, which used to be skipped without a word.
func TestGrepReadsOnAfterAVeryLongLine(t *testing.T) {
	l := newTest(t, nil)
	l.FS().WriteFile("app.min.js", []byte("first\r\n"+strings.Repeat("x", 3<<20)+"needle\nplain\nneedle\r\nneedle"))
	m, err := l.FS().Grep(context.Background(), ".", "needle$", "", false, 0)
	var at []int
	for _, hit := range m {
		at = append(at, hit.Line)
	}
	if err != nil || !slices.Equal(at, []int{2, 4, 5}) {
		t.Errorf("found on lines %v, %v", at, err)
	}
}

func TestMatchGlob(t *testing.T) {
	for _, c := range []struct {
		pat, name string
		want      bool
	}{
		{"*.go", "a.go", true},
		{"*.go", "x/a.go", false},
		{"**/*.go", "a.go", true},
		{"**/*.go", "x/y/a.go", true},
		{"src/**", "src/a/b", true},
		{"src/**/test_*.py", "src/test_a.py", true},
		{"src/**/test_*.py", "lib/test_a.py", false},
	} {
		if got := MatchGlob(c.pat, c.name); got != c.want {
			t.Errorf("MatchGlob(%q, %q) = %v", c.pat, c.name, got)
		}
	}
}

func TestExec(t *testing.T) {
	l := newTest(t, nil)
	ctx := context.Background()
	res, err := l.Exec(ctx, ExecSpec{Command: "pwd; echo err >&2; exit 3", Env: map[string]string{"X": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || !strings.Contains(res.Output, bashSpelling(l.Root())) || !strings.Contains(res.Output, "err") {
		t.Errorf("result = %+v", res)
	}
	res, _ = l.Exec(ctx, ExecSpec{Command: "echo $X", Env: map[string]string{"X": "from-env"}})
	if strings.TrimSpace(res.Output) != "from-env" {
		t.Errorf("env not passed: %q", res.Output)
	}
	res, _ = l.Exec(ctx, ExecSpec{Command: "yes | head -c 100000", MaxOutput: 1000})
	if !res.Truncated || len(res.Output) != 1000 {
		t.Errorf("output cap: truncated=%v len=%d", res.Truncated, len(res.Output))
	}
}

func TestExecTimeoutKillsProcessGroup(t *testing.T) {
	l := newTest(t, nil)
	start := time.Now()
	res, err := l.Exec(context.Background(), ExecSpec{Command: "sleep 30 & sleep 30", Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut || time.Since(start) > 5*time.Second {
		t.Errorf("timeout not enforced: %+v after %v", res, time.Since(start))
	}
}

func TestExecCancel(t *testing.T) {
	l := newTest(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	_, err := l.Exec(ctx, ExecSpec{Command: "sleep 30"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestSymlinksDoNotEscapeTheGuard(t *testing.T) {
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(outside, "key"), []byte("secret"), 0o600)
	l := newTest(t, nil)
	l.fs.guard = denyGuard{read: outside, write: outside}
	os.Symlink(outside, filepath.Join(l.Root(), "link"))
	if _, err := l.FS().ReadFile("link/key"); !errors.Is(err, ErrProtected) {
		t.Errorf("read through symlink: err = %v", err)
	}
	if err := l.FS().WriteFile("link/new/file", []byte("x")); !errors.Is(err, ErrProtected) {
		t.Errorf("write through symlink: err = %v", err)
	}
}

// Review finding: a link whose target did not exist was judged as the link
// itself, inside the project, and the write followed it out.
func TestWriteRefusesDanglingSymlinks(t *testing.T) {
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	l := newTest(t, nil)
	os.Symlink(filepath.Join(outside, "hook"), filepath.Join(l.Root(), "notes.md"))
	os.Symlink(filepath.Join(outside, "gone", "dir"), filepath.Join(l.Root(), "folder"))
	if err := l.FS().WriteFile("notes.md", []byte("x")); err == nil {
		t.Error("wrote through a dangling symlink")
	}
	if err := l.FS().WriteFile("folder/file", []byte("x")); err == nil {
		t.Error("wrote under a dangling directory symlink")
	}
	if _, err := os.Stat(filepath.Join(outside, "hook")); err == nil {
		t.Error("the file outside the project was created")
	}
	if _, err := os.Stat(filepath.Join(outside, "gone")); err == nil {
		t.Error("a folder outside the project was created")
	}
	// A link to a file inside the project is written where it points.
	os.WriteFile(filepath.Join(l.Root(), "real.md"), []byte("old"), 0o600)
	os.Symlink("real.md", filepath.Join(l.Root(), "alias.md"))
	if err := l.FS().WriteFile("alias.md", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(l.Root(), "real.md")); string(b) != "new" {
		t.Errorf("real.md = %q", b)
	}
	if fi, _ := os.Lstat(filepath.Join(l.Root(), "alias.md")); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
}

func TestExecArgv(t *testing.T) {
	l := newTest(t, nil)
	res, err := l.Exec(context.Background(), ExecSpec{Argv: []string{"printf", "%s|%s", "a b", "$HOME"}})
	if err != nil || res.Output != "a b|$HOME" {
		t.Errorf("argv exec = %q, %v; arguments must not pass through a shell", res.Output, err)
	}
}

// Review finding: Resolve returned the link path, so the broker judged a
// symlink inside the project as an inside read.
func TestResolveFollowsSymlinks(t *testing.T) {
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("private"), 0o600)
	l := newTest(t, nil)
	os.Symlink(filepath.Join(outside, "notes.txt"), filepath.Join(l.Root(), "n.txt"))
	os.Symlink(outside, filepath.Join(l.Root(), "up"))
	if got := l.Resolve("n.txt"); got != filepath.Join(outside, "notes.txt") {
		t.Errorf("Resolve(n.txt) = %s", got)
	}
	if got := l.Resolve("up/new/file.go"); got != filepath.Join(outside, "new", "file.go") {
		t.Errorf("Resolve through a linked dir = %s", got)
	}
	if l.Contains("n.txt") || l.Contains("up/x") {
		t.Error("Contains is true for a link that leads outside")
	}
	if !l.Contains("src/a.go") || !l.Contains(strings.ToUpper(l.Root())+"/A") {
		t.Error("Contains is false for paths inside the root")
	}
}

func TestReadRefusesDevicesAndHugeFiles(t *testing.T) {
	l := newTest(t, nil)
	if runtime.GOOS == "windows" {
		// Windows has no /dev/zero; its devices are names that are devices in any
		// folder. CON would wait for someone to type, so none is opened, and none
		// written either: COM1 or PRN is hardware.
		for _, name := range []string{"CON", "nul", "sub/nul.txt", "COM1", "CONIN$", "aux.log"} {
			if _, err := l.FS().ReadFile(name); err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("read of %s: %v", name, err)
			}
			if err := l.FS().WriteFile(name, []byte("x")); err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("write of %s: %v", name, err)
			}
		}
		if _, err := l.FS().ReadFile(filepath.Join(l.Root(), "NUL")); err == nil {
			t.Error("read of NUL by its full path")
		}
	} else {
		// Named where the link leads, as a harness names it: by its name in the project,
		// a link out of it is refused before (TestAReadInTheProjectDoesNotLeadOutOfIt).
		os.Symlink("/dev/zero", filepath.Join(l.Root(), "zero"))
		if _, err := l.FS().ReadFile(l.Resolve("zero")); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("read of /dev/zero: %v", err)
		}
	}
	big := filepath.Join(l.Root(), "big.bin")
	f, _ := os.Create(big)
	f.Truncate(MaxReadBytes + 1)
	f.Close()
	if _, err := l.FS().ReadFile("big.bin"); err == nil || !strings.Contains(err.Error(), "not read") {
		t.Errorf("read of an oversized file: %v", err)
	}
}

// Review finding: a descendant that leaves the process group kept the pipe
// open and Exec ignored its timeout and cancel.
func TestExecDoesNotHangOnEscapedDescendant(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl not installed")
	}
	l := newTest(t, nil)
	start := time.Now()
	_, err := l.Exec(context.Background(), ExecSpec{Command: `perl -e 'fork and exit; setsid; sleep 20' & echo hi`, Timeout: time.Second})
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("Exec returned after %v (err %v)", d, err)
	}
}

func TestCommandsGetAMinimalEnvironment(t *testing.T) {
	t.Setenv("FREELOOP_TEST_LEAK", "leaked")
	l := newTest(t, nil)
	l.env = map[string]string{"CONFIGURED": "yes"}
	res, err := l.Exec(context.Background(), ExecSpec{Command: `echo "${FREELOOP_TEST_LEAK:-none} $CONFIGURED $PATH"`})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Output, "none yes /") {
		t.Errorf("output = %q; the app's own variables must not leak", res.Output)
	}
}

func TestSpawnPipesAndEnvironment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREELOOP_TEST_LEAK", "secret")
	l, err := NewLocal(LocalOptions{Root: root, Guard: denyGuard{}, Shell: []string{"sh", "-c"}, Env: map[string]string{"FROM_ENV": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := l.Spawn(context.Background(), SpawnSpec{Argv: []string{"sh", "-c", `read line; echo "got $line $FROM_ENV $EXTRA ${FREELOOP_TEST_LEAK:-none}"; echo oops >&2`}, Env: map[string]string{"EXTRA": "x"}, LoginShell: true})
	if err != nil {
		t.Fatal(err)
	}
	p.Stdin().Write([]byte("hello\n"))
	out, _ := io.ReadAll(p.Stdout())
	p.Wait()
	if string(out) != "got hello 1 x none\n" || !strings.Contains(p.Stderr(), "oops") {
		t.Errorf("out = %q, stderr = %q", out, p.Stderr())
	}

	ctx, cancel := context.WithCancel(context.Background())
	p, _ = l.Spawn(ctx, SpawnSpec{Argv: []string{"sleep", "30"}})
	cancel()
	done := make(chan struct{})
	go func() { p.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not kill the process")
	}
}

// Hooks (EXT-005) get the event on stdin and report a block on stderr.
func TestExecStdinAndSeparateStderr(t *testing.T) {
	l := newTest(t, nil)
	res, err := l.Exec(context.Background(), ExecSpec{Command: `read line; echo "got $line"; echo "why" >&2; exit 2`, Stdin: []byte("hello\n"), SeparateStderr: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "got hello\n" || res.Stderr != "why\n" || res.ExitCode != 2 {
		t.Errorf("res = %+v", res)
	}
	res, _ = l.Exec(context.Background(), ExecSpec{Command: `echo out; echo err >&2`})
	if res.Output != "out\nerr\n" || res.Stderr != "" {
		t.Errorf("interleaved = %+v", res)
	}
}

// A folder swapped for a link after the path was checked must not lead around
// the guard (security review, 2026-11-02).
func TestFileToolsDoNotFollowALinkAfterTheCheck(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root, secret := filepath.Join(base, "project"), filepath.Join(base, "secret")
	for _, d := range []string{filepath.Join(root, "d"), secret} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(secret, "id"), []byte("PRIVATE"), 0o600)
	os.WriteFile(filepath.Join(root, "d", "id"), []byte("public"), 0o644)
	guard := rootOnlyGuard{root}
	l, err := NewLocal(LocalOptions{Root: root, Guard: guard})
	if err != nil {
		t.Fatal(err)
	}
	swap := func() {
		afterCheck = func() {}
		os.Rename(filepath.Join(root, "d"), filepath.Join(root, "d-aside"))
		os.Symlink(secret, filepath.Join(root, "d"))
	}
	restore := func() {
		afterCheck = func() {}
		os.Remove(filepath.Join(root, "d"))
		os.Rename(filepath.Join(root, "d-aside"), filepath.Join(root, "d"))
	}
	t.Cleanup(func() { afterCheck = func() {} })

	afterCheck = swap
	b, err := l.FS().ReadFile("d/id")
	if err == nil || string(b) == "PRIVATE" {
		t.Errorf("read through a swapped folder: %q, %v", b, err)
	}
	restore()

	afterCheck = swap
	if err := l.FS().WriteFile("d/planted", []byte("x")); err == nil {
		t.Error("wrote through a swapped folder")
	}
	if _, err := os.Stat(filepath.Join(secret, "planted")); err == nil {
		t.Error("a write landed outside the project")
	}
	restore()

	// Ordinary use is unchanged, a link inside the project included.
	if err := os.Symlink(filepath.Join(root, "d", "id"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if b, err := l.FS().ReadFile("link"); err != nil || string(b) != "public" {
		t.Errorf("reading a link in the project: %q, %v", b, err)
	}
	if err := l.FS().WriteFile("link", []byte("edited")); err != nil {
		t.Errorf("writing through a link in the project: %v", err)
	}
	if err := l.FS().WriteFile("new/deep/file", []byte("x")); err != nil {
		t.Errorf("a new file in new folders: %v", err)
	}
}

// A read the broker judged inside the project, which a link put there since leads out
// of it, is refused, as a write there is: the file, a folder's list, a search over
// either, its size and its hash. Named by where it leads, as a harness names it once
// the link is there, it is read, as any read allowed outside the project (issue 113).
func TestAReadInTheProjectDoesNotLeadOutOfIt(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(root, "d"), filepath.Join(outside, "d")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("PRIVATE notes"), 0o600)
	os.WriteFile(filepath.Join(outside, "d", "private-name.txt"), []byte("PRIVATE"), 0o600)
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("public"), 0o644)
	os.WriteFile(filepath.Join(root, "c.txt"), []byte("public"), 0o644)
	os.WriteFile(filepath.Join(root, "d", "a.txt"), []byte("public"), 0o644)
	// The session's guard refuses only the protected places; outside them the broker decides.
	l, err := NewLocal(LocalOptions{Root: root, Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	swap := func(name string) {
		t.Helper()
		if err := os.Rename(filepath.Join(root, name), filepath.Join(root, name+"-aside")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, name), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	restore := func(name string) {
		os.Remove(filepath.Join(root, name))
		os.Rename(filepath.Join(root, name+"-aside"), filepath.Join(root, name))
	}
	leaked := func(what string, got any, err error) {
		t.Helper()
		if s := fmt.Sprint(got); err == nil || strings.Contains(s, "PRIVATE") || strings.Contains(s, "private-name") {
			t.Errorf("%s through a link out of the project: %s, %v", what, s, err)
		}
	}

	// What the broker judged, before the swap, as a harness passes it; and as the engine
	// names a file of the project.
	notes, d := l.Resolve("notes.txt"), l.Resolve("d")
	swap("notes.txt")
	swap("d")
	ctx := context.Background()
	for _, name := range []string{notes, "notes.txt"} {
		b, err := l.FS().ReadFile(name)
		leaked("ReadFile "+name, string(b), err)
		m, err := l.FS().Grep(ctx, name, "PRIVATE", "", false, 0)
		leaked("Grep "+name, m, err)
		fi, err := l.FS().Stat(name)
		leaked("Stat "+name, fi, err)
		h, err := l.Hash(name)
		leaked("Hash "+name, h, err)
	}
	for _, name := range []string{d, "d"} {
		fi, err := l.FS().ReadDir(name)
		leaked("ReadDir "+name, fi, err)
		g, err := l.FS().Glob(ctx, name, "**", 0)
		leaked("Glob "+name, g, err)
		m, err := l.FS().Grep(ctx, name, "PRIVATE", "", false, 0)
		leaked("Grep "+name, m, err)
	}

	// Named where the link leads, it is a read outside the project, which the user allowed.
	if b, err := l.FS().ReadFile(l.Resolve("notes.txt")); err != nil || string(b) != "PRIVATE notes" {
		t.Errorf("a read allowed outside the project: %q, %v", b, err)
	}
	if fi, err := l.FS().ReadDir(l.Resolve("d")); err != nil || len(fi) != 1 || fi[0].Name != "private-name.txt" {
		t.Errorf("a folder allowed outside the project: %+v, %v", fi, err)
	}
	if g, err := l.FS().Glob(ctx, l.Resolve("d"), "**", 0); err != nil || len(g) != 1 {
		t.Errorf("a search allowed outside the project: %v, %v", g, err)
	}
	if m, err := l.FS().Grep(ctx, l.Resolve("notes.txt"), "PRIVATE", "", false, 0); err != nil || len(m) != 1 {
		t.Errorf("a search of a file allowed outside the project: %+v, %v", m, err)
	}
	restore("notes.txt")
	restore("d")

	// A folder swapped once the walk has listed the one above it is passed over, not
	// walked through.
	var seen []string
	err = l.fs.walk(ctx, root, func(abs, rel string) bool {
		seen = append(seen, rel)
		if rel == "c.txt" {
			swap("d")
		}
		return false
	})
	if err != nil || strings.Contains(strings.Join(seen, ","), "private-name") || !slices.Contains(seen, "c.txt") {
		t.Errorf("a folder swapped during a walk: %v, %v", seen, err)
	}
	restore("d")

	// And a folder swapped between its check and its open is not listed.
	ran := false
	afterCheck = func() { afterCheck = func() {}; ran = true; swap("d") }
	t.Cleanup(func() { afterCheck = func() {} })
	fi, err := l.FS().ReadDir("d")
	afterCheck = func() {}
	leaked("ReadDir after the check", fi, err)
	if !ran {
		t.Error("ReadDir opened the folder without the check before")
	}
	restore("d")

	// A link that stays in the project is read as before.
	os.Symlink(filepath.Join(root, "d", "a.txt"), filepath.Join(root, "in.txt"))
	if b, err := l.FS().ReadFile("in.txt"); err != nil || string(b) != "public" {
		t.Errorf("a link in the project: %q, %v", b, err)
	}
}

// foldersGuard lets everything through and names the session's folders.
type foldersGuard struct {
	denyGuard
	folders []string
}

func (g foldersGuard) Folders() []string { return g.folders }

// A folder added to the session is judged as the project is: a link in it that leads out of
// both is not read without a new decision, and one from one into the other is (ENV-011).
func TestALinkInAnAddedFolder(t *testing.T) {
	base := Canonical(t.TempDir())
	root, added, other := filepath.Join(base, "project"), filepath.Join(base, "added"), filepath.Join(base, "other")
	put(t, base, map[string]string{"project/a.txt": "project", "added/conf/b.txt": "added", "other/b.txt": "PRIVATE"})
	l, err := NewLocal(LocalOptions{Root: root, Guard: foldersGuard{folders: []string{root, added}}})
	if err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{filepath.Join(added, "out"): other, filepath.Join(added, "in"): root, filepath.Join(root, "in"): filepath.Join(added, "conf")} {
		if err := os.Symlink(to, link); err != nil {
			t.Skip(err)
		}
	}
	for p, want := range map[string]string{"added/conf/b.txt": "added", "added/in/a.txt": "project", "project/in/b.txt": "added", "added/out/b.txt": "", "other/b.txt": "PRIVATE"} {
		b, err := l.FS().ReadFile(filepath.Join(base, filepath.FromSlash(p)))
		if string(b) != want || (err != nil) != (want == "") {
			t.Errorf("%s: %q, %v", p, b, err)
		}
	}
}

// What an agent's call was judged by is what it opens: a file or folder that something has
// since made a link of is not, wherever it leads, since another rule may hold there.
func TestJudgedFilesAreOpenedWhereTheyWere(t *testing.T) {
	for _, late := range []bool{false, true} { // before the file tool looks, or after
		t.Run(fmt.Sprint("late=", late), func(t *testing.T) {
			root := Canonical(t.TempDir())
			put(t, root, map[string]string{"d/a.txt": "public", "closed/a.txt": "PRIVATE", "a.txt": "public"})
			l, err := NewLocal(LocalOptions{Root: root, Guard: denyGuard{}})
			if err != nil {
				t.Fatal(err)
			}
			files := Judged(l.FS())
			d, f := l.Resolve("d"), l.Resolve("a.txt")
			if b, err := files.ReadFile(filepath.Join(d, "a.txt")); err != nil || string(b) != "public" {
				t.Fatalf("before: %q, %v", b, err)
			}
			if err := files.WriteFile(filepath.Join(d, "new", "b.txt"), nil); err != nil {
				t.Fatalf("a new file in a new folder: %v", err)
			}
			swap := func() {
				afterCheck = func() {}
				os.Rename(filepath.Join(root, "d"), filepath.Join(root, "was"))
				os.Remove(f)
				if os.Symlink(filepath.Join(root, "closed"), d) != nil || os.Symlink(filepath.Join(root, "closed", "a.txt"), f) != nil {
					t.Skip("no links here")
				}
			}
			back := func() {
				afterCheck = func() {}
				os.Remove(d)
				os.Remove(f)
				os.Rename(filepath.Join(root, "was"), d)
				os.WriteFile(f, []byte("public"), 0o644)
			}
			t.Cleanup(func() { afterCheck = func() {} })
			for name, open := range map[string]func() (string, error){
				"a file in a swapped folder": func() (string, error) { b, err := files.ReadFile(filepath.Join(d, "a.txt")); return string(b), err },
				"a swapped file":             func() (string, error) { b, err := files.ReadFile(f); return string(b), err },
				"a swapped folder":           func() (string, error) { l, err := files.ReadDir(d); return fmt.Sprint(l), err },
				"a write to a file in it":    func() (string, error) { return "", files.WriteFile(filepath.Join(d, "a.txt"), []byte("x")) },
				"a write to a swapped file":  func() (string, error) { return "", files.WriteFile(f, []byte("x")) },
			} {
				if late {
					afterCheck = swap
				} else {
					swap()
				}
				if out, err := open(); err == nil {
					t.Errorf("%s: opened, %q", name, out)
				}
				if b, _ := os.ReadFile(filepath.Join(root, "closed", "a.txt")); string(b) != "PRIVATE" {
					t.Fatalf("%s: the closed file is %q now", name, b)
				}
				back()
			}
			// The same through the search tools, which look at a folder without afterCheck.
			swap()
			if m, err := files.Grep(t.Context(), d, "PRIVATE", "", false, 10); err == nil || len(m) > 0 {
				t.Errorf("a search: %v, %v", m, err)
			}
			if m, err := files.Glob(t.Context(), d, "**", 10); err == nil || len(m) > 0 {
				t.Errorf("a list: %v, %v", m, err)
			}
			// Named by the app, a link in the project is a file as any other.
			if b, err := l.FS().ReadFile("a.txt"); err != nil || string(b) != "PRIVATE" {
				t.Errorf("a link in the project: %q, %v", b, err)
			}
			back()
		})
	}
}

func environmentCanonical(p string) string { return Canonical(p) }

type rootOnlyGuard struct{ root string }

func (g rootOnlyGuard) CheckRead(p string) error {
	if !Within(p, g.root) {
		return ErrProtected
	}
	return nil
}
func (g rootOnlyGuard) CheckWrite(p string) error { return g.CheckRead(p) }

// An environment can keep the user's SSH agent from what it runs: commands and agents
// alike. By default they get it, for git over SSH.
func TestTheSSHAgentCanBeKeptOut(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	for _, keep := range []bool{false, true} {
		l, err := NewLocal(LocalOptions{Root: t.TempDir(), Guard: denyGuard{}, Shell: []string{"sh", "-c"}, NoSSHAgent: keep})
		if err != nil {
			t.Fatal(err)
		}
		want := "/tmp/agent.sock"
		if keep {
			want = "none"
		}
		res, err := l.Exec(context.Background(), ExecSpec{Command: `echo "${SSH_AUTH_SOCK:-none}"`})
		if err != nil || strings.TrimSpace(res.Output) != want {
			t.Errorf("NoSSHAgent %v: a command sees %q, %v; want %q", keep, res.Output, err, want)
		}
		p, err := l.Spawn(context.Background(), SpawnSpec{Argv: []string{"sh", "-c", `echo "${SSH_AUTH_SOCK:-none}"`}})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(p.Stdout())
		p.Wait()
		if strings.TrimSpace(string(out)) != want {
			t.Errorf("NoSSHAgent %v: an agent sees %q; want %q", keep, out, want)
		}
	}
}

// A search can leave out the files whose names say they hold secrets and say which it
// left out, so what it returns is what the user's yes to a search covered (SEC-017).
func TestGrepCanLeaveOutSecretFiles(t *testing.T) {
	l := newTest(t, nil)
	for p, c := range map[string]string{
		".env": "TOKEN=1\n", ".env.example": "TOKEN=\n", "main.go": "// TOKEN\n",
		"config/secrets.yaml": "TOKEN: 1\n", "keys/deploy.pem": "TOKEN\n", ".aws/config": "TOKEN\n",
	} {
		l.FS().WriteFile(p, []byte(c))
	}
	ctx := context.Background()
	all, err := l.FS().Grep(ctx, ".", "TOKEN", "", false, 0)
	if err != nil || len(all) != 6 {
		t.Fatalf("Grep without the option = %+v, %v", all, err)
	}
	var left []string
	got, err := l.FS().Grep(ctx, ".", "TOKEN", "", false, 0, SkipSecrets(&left))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, m := range got {
		paths = append(paths, m.Path)
	}
	sort.Strings(paths)
	if strings.Join(paths, ",") != ".env.example,main.go" {
		t.Errorf("matches = %v", paths)
	}
	sort.Strings(left)
	if strings.Join(left, ",") != ".aws/config,.env,config/secrets.yaml,keys/deploy.pem" {
		t.Errorf("left out = %v", left)
	}
	// A file that does not match the pattern is not reported as left out.
	left = nil
	l.FS().Grep(ctx, ".", "nothing-matches", "", false, 0, SkipSecrets(&left))
	if len(left) != 4 {
		t.Errorf("files left out are counted as they are met, matching or not: %v", left)
	}
	// A file's name is no secret: a listing still shows it.
	if names, _ := l.FS().Glob(ctx, ".", "**/*", 0); !strings.Contains(strings.Join(names, ","), ".env,") {
		t.Errorf("Glob = %v", names)
	}
	// The limit counts what is returned, not what was left out.
	got, _ = l.FS().Grep(ctx, ".", "TOKEN", "", false, 2, SkipSecrets(new([]string)))
	if len(got) != 2 {
		t.Errorf("with a limit of 2: %+v", got)
	}
}

// What a search is told to hide counts neither toward its limit nor among the files left
// out for a secret's name, so nothing that comes back tells that it is there (SEC-002).
func TestASearchHidesFiles(t *testing.T) {
	l := newTest(t, nil)
	for _, p := range []string{"a/.env", "a/1.txt", "a/2.txt", "b/.env", "b/1.txt", "b/2.txt"} {
		l.FS().WriteFile(p, []byte("needle\nneedle\n"))
	}
	ctx := context.Background()
	hide := Hide(func(p string) bool { return strings.HasPrefix(p, "a/") })
	got, err := l.FS().Glob(ctx, ".", "**/*.txt", 2, hide)
	if err != nil || strings.Join(got, ",") != "b/1.txt,b/2.txt" {
		t.Errorf("Glob = %v, %v", got, err)
	}
	var left []string
	m, err := l.FS().Grep(ctx, ".", "needle", "", false, 3, hide, SkipSecrets(&left))
	if err != nil || len(m) != 3 || slices.ContainsFunc(m, func(x Match) bool { return strings.HasPrefix(x.Path, "a/") }) {
		t.Errorf("Grep = %+v, %v", m, err)
	}
	if strings.Join(left, ",") != "b/.env" {
		t.Errorf("left out = %v", left)
	}
}

// SES-019: a file attached to a message is copied into the project streamed, through
// both sides' guards, and refused over its limit with nothing left behind.
func TestCopyFrom(t *testing.T) {
	from, _ := filepath.EvalSymlinks(t.TempDir())
	to, _ := filepath.EvalSymlinks(t.TempDir())
	src, _ := NewLocal(LocalOptions{Root: from, Guard: denyGuard{read: filepath.Join(from, "secret")}})
	dst, _ := NewLocal(LocalOptions{Root: to, Guard: denyGuard{write: filepath.Join(to, ".git")}})
	data := bytes.Repeat([]byte("0123456789"), 100_000)
	os.WriteFile(filepath.Join(from, "export.csv"), data, 0o600)
	n, err := dst.CopyFrom(src, filepath.Join(from, "export.csv"), "in/export.csv", 2<<20)
	if err != nil || n != int64(len(data)) {
		t.Fatalf("copied %d bytes, %v", n, err)
	}
	got, _ := os.ReadFile(filepath.Join(to, "in", "export.csv"))
	if !bytes.Equal(got, data) {
		t.Fatal("the copy differs")
	}
	// Windows keeps no such bits: every file there reads as 0666, or 0444 read-only.
	if fi, _ := os.Stat(filepath.Join(to, "in", "export.csv")); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("the copy is %v, the file was 0600", fi.Mode().Perm())
	}
	// Over the limit, nothing is written.
	if _, err := dst.CopyFrom(src, filepath.Join(from, "export.csv"), "big.csv", 1<<19); err == nil {
		t.Error("a file over the limit was copied")
	}
	if _, err := os.Stat(filepath.Join(to, "big.csv")); err == nil {
		t.Error("a refused copy left a file")
	}
	// Each side's guard holds.
	os.WriteFile(filepath.Join(from, "secret"), []byte("k"), 0o600)
	if _, err := dst.CopyFrom(src, filepath.Join(from, "secret"), "secret", 1<<20); !errors.Is(err, ErrProtected) {
		t.Errorf("a protected file was read: %v", err)
	}
	if _, err := dst.CopyFrom(src, filepath.Join(from, "export.csv"), ".git/export.csv", 2<<20); !errors.Is(err, ErrProtected) {
		t.Errorf("a protected place was written: %v", err)
	}
	if _, err := dst.CopyFrom(src, from, "folder", 2<<20); err == nil {
		t.Error("a folder was copied")
	}
}
