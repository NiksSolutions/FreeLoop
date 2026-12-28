package environment

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The sandbox's probe tells a refused write from an allowed one in each shell that
// may be sh: dash (Debian and Ubuntu, and /bin/dash on a Mac), bash and zsh, each
// started as sh. With ":" in place of "true", dash and bash ended at the refused
// write with their own status, so the sandbox never started on Linux.
func TestTheProbeScriptRunsInEveryShell(t *testing.T) {
	dir := t.TempDir()
	ran := 0
	for _, sh := range []string{"/bin/sh", "/bin/dash", "/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(sh); err != nil {
			continue
		}
		ran++
		for _, c := range []struct {
			path string
			want int
		}{
			{filepath.Join(dir, "missing", "probe"), 0},
			{filepath.Join(dir, filepath.Base(sh)+"-probe"), 9},
		} {
			cmd := exec.Command(sh, "-c", probeScript, "probe", c.path)
			cmd.Args[0] = "sh"
			out, err := cmd.CombinedOutput()
			code := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != c.want {
				t.Errorf("%s: creating %s gave exit %d, want %d (%s)", sh, c.path, code, c.want, out)
			}
		}
	}
	if ran == 0 {
		t.Skip("no shell to run the probe in")
	}
}

// The hint about user namespaces goes only with a failure that is about them.
func TestTheSandboxHintNeedsANamespaceError(t *testing.T) {
	if got := sandboxStartHint("probe: line 1: /x: Read-only file system"); got != "" {
		t.Errorf("a refused write got the hint %q", got)
	}
	for _, out := range []string{"Couldn't create user namespace: Permission denied", "bwrap: setting up uid map: Permission denied"} {
		if got := sandboxStartHint(out); got != "" && !strings.Contains(got, "user namespaces") {
			t.Errorf("%q got %q", out, got)
		}
	}
}

func TestLiteralStart(t *testing.T) {
	for re, want := range map[string]string{
		`^/home/u/proj/.+/\.git(/.*)?$`:   "/home/u/proj",
		`^/home/u/proj/[Hh][Ee][Aa][Dd]$`: "/home/u/proj",
		`^/home/u/proj/src/[^/]*\.key$`:   "/home/u/proj/src",
		`^/home/u/my\ proj/a\.b(/.*)?$`:   "/home/u/my proj",
		`^/home/u/proj/x$`:                "/home/u/proj",
		`\.env$`:                          "",
		`^.*\.env$`:                       "",
		`^/[^/]+/x$`:                      "",
		`(?i)^/home/u/proj/x$`:            "",
		`^/home/u/proj/((a|b)/c|d)$`:      "/home/u/proj",
	} {
		if got := literalStart(re); got != want {
			t.Errorf("%s: %q, want %q", re, got, want)
		}
	}
}
