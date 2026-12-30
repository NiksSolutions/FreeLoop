//go:build !windows

package environment

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ENV-012: the user signs an agent in once for all of its boxes. That holds for one that
// writes its login through the link it finds, for one that writes the file anew, and for one
// that deletes it to sign out. A box that ran meanwhile does not undo any of it.
func TestBoxLogin(t *testing.T) {
	login := filepath.Join(t.TempDir(), "login")
	script := strings.ReplaceAll(boxHomeScript, `"`+boxLogin+"/", `"`+login+"/")
	const file = ".agent/auth.json"
	clock := time.Now().Add(-time.Hour)
	// box is one with a home folder of its own.
	type box string
	run := func(b box, mine string) {
		t.Helper()
		cmd := exec.Command("/bin/sh", "-euc", script, "sh", "", mine, file)
		cmd.Env = []string{"HOME=" + string(b), "PATH=" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	start := func() box {
		t.Helper()
		b := box(t.TempDir())
		run(b, "")
		return b
	}
	at := func(b box) string { return filepath.Join(string(b), file) }
	// write has the agent write its login, through the link or anew, each time a minute later.
	write := func(b box, text string, anew bool) {
		t.Helper()
		if anew {
			os.Remove(at(b))
		}
		if err := os.WriteFile(at(b), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		os.Chtimes(at(b), clock, clock)
	}
	sees := func(what string, b box, want string) {
		t.Helper()
		if got, _ := os.ReadFile(at(b)); string(got) != want {
			t.Errorf("%s it has %q, not %q", what, got, want)
		}
	}

	for _, anew := range []bool{false, true} {
		os.RemoveAll(login)
		a, before := start(), start()
		write(a, "first", anew)
		run(a, "")
		sees("a box that ran before the login", before, "first")
		b := start()
		sees("a new box", b, "first")

		// One that wrote its file without the login, before it knew of one, does not end it.
		write(before, "none", true)
		write(b, "second", anew)
		run(b, "")
		write(before, "none yet", true)
		run(before, "")
		sees("a box that wrote its own meanwhile", before, "second")
		sees("the one it was made in", b, "second")

		// Signed out: an agent deletes the file, which here is the link, or writes it empty.
		run(a, "")
		if anew {
			write(a, "", true)
		} else {
			os.Remove(at(a))
		}
		run(a, "")
		sees("signed out,", b, "")
		sees("a new box after that", start(), "")

		// Signed out in one box and in again in another, the login stays.
		write(b, "third", anew)
		run(b, "")
		run(a, "")
		os.Remove(at(a))
		write(b, "fourth", anew)
		run(b, "")
		run(a, "")
		sees("signed in again elsewhere,", a, "fourth")
		sees("the box of that login", b, "fourth")

		// Where the user has just signed in, that is the login, whatever came meanwhile.
		write(a, "fifth", true)
		write(b, "another", anew)
		run(b, "")
		run(a, "mine")
		run(b, "")
		sees("after signing in,", a, "fifth")
		sees("another box after that", b, "fifth")
	}
	if left, _ := filepath.Glob(filepath.Join(login, ".agent", "*")); len(left) != 1 {
		t.Errorf("left in the login's folder: %q", left)
	}
	if info, err := os.Stat(filepath.Join(login, file)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("others may read the login: %v, %v", info, err)
	}
}
