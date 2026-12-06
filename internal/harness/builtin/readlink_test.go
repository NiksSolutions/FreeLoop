package builtin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// swapHook runs swap while the broker judges a call, after its paths were resolved and
// before it runs: the moment a process racing the tool call would take.
type swapHook struct{ swap func() }

func (h swapHook) PreToolUse(context.Context, permission.Context, permission.Request) permission.HookResult {
	h.swap()
	return permission.HookResult{}
}

func (swapHook) PermissionRequest(context.Context, permission.Context, permission.Request) permission.HookResult {
	return permission.HookResult{}
}

// A file or folder in the project swapped for a link out of it between the broker's
// check and the read is not read without a new decision, by any of the reading tools; a
// read the user allowed outside the project still works, and a protected place stays
// refused (issue 113, SEC-013).
func TestAReadIsJudgedOnThePathOpened(t *testing.T) {
	// run makes a project with notes.txt and d/, and a folder beside it holding files
	// of the same names, calls the tool once and returns its result and how many
	// times the user was asked. target, when set, swaps name for a link to it, a path
	// in the home folder, while the broker judges the call.
	run := func(t *testing.T, mode permission.Mode, tool string, input map[string]any, name, target string) (string, int) {
		t.Helper()
		f := setup(t, mode,
			scripted.Step{Calls: []scripted.Call{{Name: tool, Input: input}}},
			scripted.Step{Text: "done"},
		)
		home := filepath.Dir(f.root)
		outside := filepath.Join(home, "elsewhere")
		for _, d := range []string{filepath.Join(f.root, "d"), filepath.Join(outside, "d"), filepath.Join(home, ".ssh")} {
			os.MkdirAll(d, 0o755)
		}
		os.WriteFile(filepath.Join(f.root, "notes.txt"), []byte("public notes\n"), 0o644)
		os.WriteFile(filepath.Join(f.root, "d", "a.txt"), []byte("public\n"), 0o644)
		os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("PRIVATE notes\n"), 0o600)
		os.WriteFile(filepath.Join(outside, "d", "private-name.txt"), []byte("PRIVATE\n"), 0o600)
		os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), []byte("PRIVATE key\n"), 0o600)
		if target != "" {
			f.broker.SetHooks(swapHook{func() {
				at := filepath.Join(f.root, name)
				if err := os.RemoveAll(at); err != nil {
					t.Error(err)
				}
				if err := os.Symlink(filepath.Join(home, filepath.FromSlash(target)), at); err != nil {
					t.Error(err)
				}
			}})
		}
		stop := make(chan struct{})
		defer close(stop)
		f.answer("allow_once", stop)
		if _, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: "go"}); err != nil {
			t.Fatal(err)
		}
		return f.prov.Requests()[1].Messages[2].Parts[0].Text, f.log.count(event.PermissionRequested)
	}

	for _, c := range []struct {
		tool   string
		input  map[string]any
		name   string
		target string
	}{
		{"read_file", map[string]any{"path": "notes.txt"}, "notes.txt", "elsewhere/notes.txt"},
		{"list_dir", map[string]any{"path": "d"}, "d", "elsewhere/d"},
		{"glob", map[string]any{"pattern": "**", "path": "d"}, "d", "elsewhere/d"},
		{"grep", map[string]any{"pattern": "PRIVATE", "path": "notes.txt"}, "notes.txt", "elsewhere/notes.txt"},
		{"grep", map[string]any{"pattern": "PRIVATE", "path": "d"}, "d", "elsewhere/d"},
		{"grep", map[string]any{"pattern": "PRIVATE"}, "d", "elsewhere/d"},
		// A protected place is refused as before, whichever check meets it first.
		{"read_file", map[string]any{"path": "notes.txt"}, "notes.txt", ".ssh/id_ed25519"},
		{"grep", map[string]any{"pattern": "PRIVATE", "path": "d"}, "d", ".ssh"},
	} {
		for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeBypass} {
			out, asked := run(t, mode, c.tool, c.input, c.name, c.target)
			if strings.Contains(out, "PRIVATE") || strings.Contains(out, "private-name") {
				t.Errorf("%s %v in %s, %s swapped for a link to %s after the check: read without a new decision:\n%s", c.tool, c.input, mode, c.name, c.target, out)
			}
			if asked != 0 {
				t.Errorf("%s %v in %s: asked %d times", c.tool, c.input, mode, asked)
			}
		}
	}

	// A link that already led out when the call was made is judged where it leads: the
	// user is asked, and their yes reads it.
	for _, c := range []struct {
		tool  string
		input map[string]any
		want  string
	}{
		{"read_file", map[string]any{"path": "$HOME/elsewhere/notes.txt"}, "PRIVATE notes"},
		{"read_file", map[string]any{"path": "out/notes.txt"}, "PRIVATE notes"},
		{"list_dir", map[string]any{"path": "out/d"}, "private-name.txt"},
		{"glob", map[string]any{"pattern": "**", "path": "out/d"}, "private-name.txt"},
		{"grep", map[string]any{"pattern": "PRIVATE", "path": "out/d"}, "private-name.txt:1: PRIVATE"},
	} {
		f := setup(t, permission.ModeAsk,
			scripted.Step{Calls: []scripted.Call{{Name: c.tool, Input: c.input}}},
			scripted.Step{Text: "done"},
		)
		home := filepath.Dir(f.root)
		outside := filepath.Join(home, "elsewhere")
		os.MkdirAll(filepath.Join(outside, "d"), 0o755)
		os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("PRIVATE notes\n"), 0o600)
		os.WriteFile(filepath.Join(outside, "d", "private-name.txt"), []byte("PRIVATE\n"), 0o600)
		os.Symlink(outside, filepath.Join(f.root, "out"))
		if p, ok := strings.CutPrefix(c.input["path"].(string), "$HOME/"); ok {
			c.input["path"] = filepath.Join(home, filepath.FromSlash(p))
		}
		stop := make(chan struct{})
		f.answer("allow_once", stop)
		_, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: "go"})
		close(stop)
		if err != nil {
			t.Fatal(err)
		}
		if out := f.prov.Requests()[1].Messages[2].Parts[0].Text; !strings.Contains(out, c.want) {
			t.Errorf("%s %v, allowed outside the project: %s", c.tool, c.input, out)
		}
		if n := f.log.count(event.PermissionRequested); n != 1 {
			t.Errorf("%s %v: asked %d times, want 1", c.tool, c.input, n)
		}
	}
}
