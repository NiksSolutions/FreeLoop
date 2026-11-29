package environment

import (
	"context"
	"io"
	"os"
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
