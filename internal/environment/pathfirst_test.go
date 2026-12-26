package environment

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// HRN-022: the folder of the Node.js the app downloaded is first on an agent's
// PATH, after the login shell's startup files ran, and the rest of PATH stays.
func TestPathFirst(t *testing.T) {
	if shellPath("windows", `C:\Users\me\AppData\Local\freeloop\tools\node`) != "/c/Users/me/AppData/Local/freeloop/tools/node" {
		t.Errorf("Git Bash's form: %s", shellPath("windows", `C:\Users\me\AppData\Local\freeloop\tools\node`))
	}
	if shellPath("linux", "/home/me/.cache/freeloop") != "/home/me/.cache/freeloop" {
		t.Error("a Unix path changed")
	}
	sep := string(filepath.ListSeparator)
	env := pathFirstEnv([]string{"HOME=/h", "PATH=/a" + sep + "/b", "X=1"}, "/node")
	if !slices.Equal(env, []string{"HOME=/h", "X=1", "PATH=/node" + sep + "/a" + sep + "/b"}) {
		t.Errorf("env = %q", env)
	}
	if env := pathFirstEnv([]string{"HOME=/h"}, "/node"); !slices.Equal(env, []string{"HOME=/h", "PATH=/node"}) {
		t.Errorf("without a PATH: %q", env)
	}
	if runtime.GOOS == "windows" {
		return
	}

	// A login shell whose startup puts its own folder first, as path_helper does.
	root := t.TempDir()
	t.Setenv("HOME", root)
	os.WriteFile(filepath.Join(root, ".bash_profile"), []byte("PATH=/startup:$PATH\n"), 0o600)
	l, err := NewLocal(LocalOptions{Root: root, Guard: denyGuard{}, Shell: []string{"bash", "-lc"}})
	if err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, "my node")
	p, err := l.Spawn(context.Background(), SpawnSpec{Argv: []string{"sh", "-c", `echo "$PATH"`}, LoginShell: true, PathFirst: node})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(p.Stdout())
	p.Wait()
	parts := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(parts) < 3 || parts[0] != node || parts[1] != "/startup" {
		t.Errorf("PATH = %q", out)
	}
}

// A process gets the variables it is given, whatever the login shell's startup files set:
// with COPILOT_ALLOW_ALL=true or OPENCODE_PERMISSION='{"*":"allow"}' in the user's .zprofile
// the agent approved its own calls, against its preset (2026-12-26). PATH stays as those files
// leave it, and a variable the shell does not let anyone set keeps nothing from starting.
func TestAProcessKeepsWhatItIsGiven(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{".bash_profile", ".zprofile", ".profile"} {
		os.WriteFile(filepath.Join(home, name), []byte("export MODE=auto\nunset GONE\nreadonly LOCKED=1\nPATH=/startup:$PATH\n"), 0o600)
	}
	shells := [][]string{LoginShell().Login}
	if runtime.GOOS != "windows" {
		shells = [][]string{{"zsh", "-lc"}, {"bash", "-lc"}, {"sh", "-lc"}}
	}
	quoted := "a 'b' \"c\" $HOME `id` \\ \nd"
	given := map[string]string{"MODE": "approve", "GONE": "here", "QUOTED": quoted, "LOCKED": "2", "UID": "7", "no-name": "x", "PATH": "/given" + string(filepath.ListSeparator) + os.Getenv("PATH")}
	for _, shell := range shells {
		if _, err := exec.LookPath(shell[0]); err != nil {
			t.Logf("%s is not here", shell[0])
			continue
		}
		l, err := NewLocal(LocalOptions{Root: home, Guard: denyGuard{}, Shell: shell})
		if err != nil {
			t.Fatal(err)
		}
		p, err := l.Spawn(context.Background(), SpawnSpec{Argv: []string{"sh", "-c", `printf '%s|' "$MODE" "$GONE" "$QUOTED" "${PATH%%:*}" "$(env | grep -c '^FREELOOP')"`}, Env: given, LoginShell: true})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(p.Stdout())
		p.Wait()
		if want := strings.Join([]string{"approve", "here", quoted, "/startup", "0", ""}, "|"); string(out) != want {
			t.Errorf("%s: got %q, want %q (%s)", shell[0], out, want, p.Stderr())
		}
	}

	// A command line is for every user of the computer to read.
	if line, _ := envAgain(map[string]string{"TOKEN": "s3cr3t"}); strings.Contains(line, "s3cr3t") {
		t.Errorf("the command line has the value: %s", line)
	}
}
