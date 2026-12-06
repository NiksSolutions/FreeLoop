package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// swapHook runs swap while the broker judges a request, after its path was resolved and
// before the read: the moment a process racing the agent's request would take.
type swapHook struct{ swap func() }

func (h swapHook) PreToolUse(context.Context, permission.Context, permission.Request) permission.HookResult {
	h.swap()
	return permission.HookResult{}
}

func (swapHook) PermissionRequest(context.Context, permission.Context, permission.Request) permission.HookResult {
	return permission.HookResult{}
}

// An agent's fs/read_text_file of a file in the project, swapped for a link out of it
// between the broker's check and the read, returns nothing without a new decision; the
// same file named where it leads is a read outside the project, which the user is asked
// about and their yes reads (issue 113, SEC-013).
func TestAnAgentsReadIsJudgedOnThePathOpened(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	root, outside := filepath.Join(home, "repo"), filepath.Join(home, "elsewhere")
	os.MkdirAll(root, 0o755)
	os.MkdirAll(outside, 0o755)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o755)
	os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("PRIVATE notes"), 0o600)
	os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), []byte("PRIVATE key"), 0o600)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	notes := filepath.Join(env.Root(), "notes.txt")
	var target string
	broker.SetHooks(swapHook{func() {
		if target != "" {
			os.Remove(notes)
			os.Symlink(target, notes)
		}
	}})

	for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeBypass} {
		for _, to := range []string{filepath.Join(outside, "notes.txt"), filepath.Join(home, ".ssh", "id_ed25519")} {
			os.Remove(notes)
			os.WriteFile(notes, []byte("public notes"), 0o644)
			target = to
			s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: rec.emit}, env: env, mode: mode, terms: map[string]*terminal{}}
			res, err := s.ReadTextFile(context.Background(), sdk.ReadTextFileRequest{Path: notes})
			if err == nil || strings.Contains(res.Content, "PRIVATE") {
				t.Errorf("%s: notes.txt swapped for a link to %s after the check: %q, %v", mode, to, res.Content, err)
			}
		}
	}
	if strings.Contains(rec.text(event.PermissionRequested), "notes.txt") {
		t.Error("the swapped read asked; it was refused before")
	}

	// Named where it leads, the read is outside the project: asked about, and read once allowed.
	target = ""
	os.Remove(notes)
	os.Symlink(filepath.Join(outside, "notes.txt"), notes)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
			for _, r := range broker.Pending() {
				broker.Decide(r.ID, "allow_once", "", "")
			}
		}
	}()
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: rec.emit}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
	res, err := s.ReadTextFile(context.Background(), sdk.ReadTextFileRequest{Path: notes})
	if err != nil || res.Content != "PRIVATE notes" {
		t.Errorf("a read allowed outside the project: %q, %v", res.Content, err)
	}
	if !strings.Contains(rec.text(event.PermissionRequested), "elsewhere") {
		t.Error("the read outside the project was not asked about")
	}
}
