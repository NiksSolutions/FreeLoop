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

// contained is an environment whose programs have only the project of this computer's files.
type contained struct{ *environment.Local }

func (c contained) Has(p string) bool { return environment.LexicallyWithin(c.Root(), p) }

// An agent in a container asks the app for a file that the container was not given: nobody is
// asked and nothing is opened, in any mode, since the request would be a way out of there
// (ENV-006, ENV-012).
func TestAContainersAgentGetsNoFileOfThisComputer(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root, other := filepath.Join(home, "repo"), filepath.Join(home, "other")
	writeFile(t, filepath.Join(root, "notes.txt"), "hello")
	writeFile(t, filepath.Join(other, ".env"), "PRIVATE")
	os.Symlink(other, filepath.Join(root, "out"))
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	local, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModePlan, permission.ModeAcceptEdits, permission.ModeBypass} {
		rec := &recorder{}
		broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
		s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: rec.emit}, env: contained{local}, mode: mode, terms: map[string]*terminal{}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		for _, path := range []string{filepath.Join(other, ".env"), filepath.Join(root, "..", "other", ".env"), filepath.Join(root, "out", ".env"), "/tmp/none.txt", "~/.zsh_history"} {
			if res, err := s.ReadTextFile(ctx, sdk.ReadTextFileRequest{Path: path}); err == nil || !strings.Contains(err.Error(), "container") || res.Content != "" {
				t.Errorf("%s: %s was read: %q, %v", mode, path, res.Content, err)
			}
			if _, err := s.WriteTextFile(ctx, sdk.WriteTextFileRequest{Path: path, Content: "x"}); err == nil || !strings.Contains(err.Error(), "container") {
				t.Errorf("%s: %s was written: %v", mode, path, err)
			}
		}
		if res, err := s.ReadTextFile(ctx, sdk.ReadTextFileRequest{Path: filepath.Join(root, "notes.txt")}); err != nil || res.Content != "hello" {
			t.Errorf("%s: a file of the project: %q, %v", mode, res.Content, err)
		}
		if ctx.Err() != nil || strings.Contains(rec.text(event.PermissionRequested), "other") {
			t.Errorf("%s: somebody was asked: %s", mode, rec.text(event.PermissionRequested))
		}
		cancel()
	}
	if b, _ := os.ReadFile(filepath.Join(other, ".env")); string(b) != "PRIVATE" {
		t.Errorf("the file is %q now", b)
	}
}

// A folder that becomes a link while the agent's request is judged leads past no deny rule,
// in the project or in a folder added to the session, and no other project's file is read or
// written through one (SEC-003, ENV-011).
func TestAnAgentsRequestIsForTheFileThatWasJudged(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root, added, other := filepath.Join(home, "repo"), filepath.Join(home, "added"), filepath.Join(home, "other")
	os.MkdirAll(root, 0o755)
	policy, rec := permission.NewPolicy(home, filepath.Join(home, "appdata")), &recorder{}
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.GuardFolders(root, func() []string { return []string{added} })})
	if err != nil {
		t.Fatal(err)
	}
	rules := &savedRules{rules: []permission.Rule{denies("read_file", "", "closed/**"), denies("edit_file", "", "closed/**")}}
	for _, folder := range []string{root, added} {
		for _, to := range []string{filepath.Join(root, "closed"), filepath.Join(added, "closed"), other} {
			swapped := filepath.Join(folder, "conf")
			os.RemoveAll(swapped)
			for _, dir := range []string{root, added} {
				writeFile(t, filepath.Join(dir, "closed", "a.txt"), "PRIVATE")
			}
			writeFile(t, filepath.Join(other, "a.txt"), "PRIVATE")
			broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
			broker.SetRules(rules, rules)
			broker.SetHooks(swapHook{func() {
				os.RemoveAll(swapped)
				os.Symlink(to, swapped)
			}})
			s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: rec.emit,
				Folders: func() []harness.Folder { return []harness.Folder{{Path: added}} }}, env: env, mode: permission.ModeBypass, terms: map[string]*terminal{}}
			fresh := func() {
				os.RemoveAll(swapped)
				writeFile(t, filepath.Join(swapped, "a.txt"), "public")
			}
			fresh()
			if res, err := s.ReadTextFile(context.Background(), sdk.ReadTextFileRequest{Path: filepath.Join(swapped, "a.txt")}); err == nil {
				t.Errorf("%s swapped for a link to %s: read %q", swapped, to, res.Content)
			}
			fresh()
			if _, err := s.WriteTextFile(context.Background(), sdk.WriteTextFileRequest{Path: filepath.Join(swapped, "a.txt"), Content: "x"}); err == nil {
				t.Errorf("%s swapped for a link to %s: written", swapped, to)
			}
			if b, _ := os.ReadFile(filepath.Join(to, "a.txt")); string(b) != "PRIVATE" {
				t.Errorf("%s holds %q now", to, b)
			}
		}
	}
}
