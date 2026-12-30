//go:build darwin

package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/platform/darwin"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// GUI-058, on the real sandbox: what the list and the mark say of a running session is
// what it started with, and an external agent's transcript does not claim the sandbox.
func TestWhatHoldsARunningSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip(err)
	}
	home := environment.Canonical(t.TempDir())
	data, repo := filepath.Join(home, "data"), filepath.Join(home, "code", "repo")
	os.MkdirAll(repo, 0o755)
	notes := filepath.Join(repo, "notes.txt")
	os.WriteFile(notes, []byte("hello"), 0o600)
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(data, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(data, config.PresetsDir, "ref.yaml"), []byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), 0o600)
	e, err := Open(Options{DataDir: data, Secrets: secrets.NewMemory(), Home: home, Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	approvePending(t, e)
	ch, cancel := e.Subscribe()
	defer cancel()
	withScript(e, "s", scripted.Step{Text: "done"}, scripted.Step{Text: "done"})

	listed := func(sid string) string {
		t.Helper()
		list, err := e.ListSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return list[slices.IndexFunc(list, func(s session.Session) bool { return s.ID == sid })].HeldBy
	}
	said := func(sid string) string {
		t.Helper()
		events, err := e.store.Events(ctx, sid, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Type == event.EnvHealth {
				return string(ev.Data)
			}
		}
		return ""
	}

	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "s", Model: "m", EnvironmentID: SandboxedEnvironmentID, Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Prompt(ctx, ses.ID, "go"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	hold, err := e.SessionHold(ctx, ses.ID)
	if err != nil || hold.By != HeldSandbox || hold.Network != "localhost" || hold.Changed || listed(ses.ID) != HeldSandbox {
		t.Fatalf("a sandboxed session: %+v, %v, listed as %q", hold, err, listed(ses.ID))
	}
	if s := said(ses.ID); !strings.Contains(s, "commands run in a sandbox") {
		t.Errorf("its transcript says %s", s)
	}

	// The sandbox switched off: the running session keeps the one it started with.
	if _, err := e.SaveEnvironment(SaveEnvironmentRequest{ID: SandboxedEnvironmentID, Name: "Local, sandboxed", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if hold, err := e.SessionHold(ctx, ses.ID); err != nil || hold.By != HeldSandbox || !hold.Changed || listed(ses.ID) != HeldSandbox {
		t.Errorf("after the edit: %+v, %v, listed as %q", hold, err, listed(ses.ID))
	}
	e.stopRuntime(ses.ID)
	if hold, err := e.SessionHold(ctx, ses.ID); err != nil || hold.By != "" || hold.Changed || listed(ses.ID) != "" {
		t.Errorf("stopped: %+v, %v, listed as %q", hold, err, listed(ses.ID))
	}
	if err := e.DeleteEnvironment(SandboxedEnvironmentID); err != nil {
		t.Fatal(err)
	}

	// An external agent's session is in a container (ENV-012), but for one from before the app
	// had that.
	ext, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProfileID: "ref", EnvironmentID: SandboxedEnvironmentID})
	if err != nil {
		t.Fatal(err)
	}
	if listed(ext.ID) != HeldSandbox || ext.HeldBy != HeldSandbox {
		t.Errorf("an external agent's session is made as %q and listed as %q", ext.HeldBy, listed(ext.ID))
	}
	ext.ID, ext.Outside = "", true
	if ext, err = e.store.CreateSession(ctx, ext); err != nil {
		t.Fatal(err)
	}
	if one, err := e.GetSession(ctx, ext.ID); listed(ext.ID) != HeldOutside || err != nil || one.HeldBy != HeldOutside {
		t.Errorf("one from before is listed as %q and read as %q, %v", listed(ext.ID), one.HeldBy, err)
	}
	if _, err := e.Prompt(ctx, ext.ID, "READ "+notes); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ext.ID)
	if s := said(ext.ID); !strings.Contains(s, "the agent runs its own outside it") {
		t.Errorf("its transcript says %s", s)
	}
	o, err := e.PolicyOverview(ctx, PolicyQuery{SessionID: ext.ID})
	if err != nil || o.Sandboxed {
		t.Errorf("the Policy page says its commands are in the sandbox: %v, %v", o.Sandboxed, err)
	}
}
