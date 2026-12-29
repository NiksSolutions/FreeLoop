package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
)

// refuseAll answers no to whatever is asked, until the function it returns is called: the
// reference agent asks to edit a file on every turn.
func refuseAll(e *Engine) (stop func()) {
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
			for _, r := range e.PendingPermissions() {
				e.Decide(DecideRequest{RequestID: r.ID, OptionID: "no"})
			}
		}
	}()
	return func() { close(done) }
}

// A title the user chose stays when the agent names the session; a title Freeloop
// chose gives way to the agent's (SES-004; found by the user on 2026-12-07).
func TestAChosenTitleStays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	// The reference agent names the session on every prompt.
	importAgent(t, e, dir, "ref", acptest.ImportVar)
	const agents = "The agent's name for its copy (fork)"
	defer refuseAll(e)()
	root := t.TempDir()
	title := func(sid string) string {
		t.Helper()
		got, err := e.store.GetSession(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		return got.Title
	}
	prompt := func(sid, text string) {
		t.Helper()
		if _, err := e.Prompt(ctx, sid, text); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, e, ch, sid)
	}

	named, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Fix the login page", ProjectRoot: root, ProfileID: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	prompt(named.ID, "the form loses what was typed")
	if got := title(named.ID); got != "Fix the login page" {
		t.Errorf("a title given at the start became %q", got)
	}

	plain, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	prompt(plain.ID, "the form loses what was typed")
	if got := title(plain.ID); got != agents {
		t.Errorf("an unnamed session's title is %q, not the agent's", got)
	}
	// Renamed while its agent runs, it keeps the name on the next turn, and after a
	// restart of the app.
	if err := e.RenameSession(ctx, plain.ID, "Login form"); err != nil {
		t.Fatal(err)
	}
	prompt(plain.ID, "and the error message")
	if got := title(plain.ID); got != "Login form" {
		t.Errorf("a renamed session's title became %q", got)
	}
	e.stopRuntime(plain.ID)
	prompt(plain.ID, "once more")
	if got := title(plain.ID); got != "Login form" {
		t.Errorf("after its agent started again, the title became %q", got)
	}

	// A fork of a session with a chosen title keeps its own; one of a session the
	// agent named takes the agent's name for its copy, as before.
	free, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	prompt(free.ID, "the form loses what was typed")
	prompt(free.ID, "and the error message")
	for _, c := range []struct{ src, want string }{{named.ID, "Fix the login page (fork)"}, {plain.ID, "Login form (fork)"}, {free.ID, agents}} {
		var at int64
		for _, ev := range eventsOf(t, e, c.src) {
			if ev.Type == event.UserMessageChunk {
				at = ev.Seq
			}
		}
		res, err := e.ForkSession(ctx, c.src, at)
		if err != nil {
			t.Fatal(err)
		}
		prompt(res.Session.ID, "go on")
		if got := title(res.Session.ID); got != c.want {
			t.Errorf("the fork of %q is titled %q, not %q", title(c.src), got, c.want)
		}
	}
}

// SES-004: a name given while the session's agent starts stays too. The start had read the
// session's events before, so the agent's own name for the session replaced the user's
// (found 2026-12-29).
func TestATitleChosenWhileASessionStartsStays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	importAgent(t, e, dir, "ref", acptest.ImportVar)
	defer refuseAll(e)()
	// The start waits in its hook until the session has its name.
	gate := filepath.ToSlash(t.TempDir())
	cfg := e.Config()
	cfg.Hooks = []config.Hook{{Event: config.HookSessionStart, Command: "touch '" + gate + "/started'; until [ -e '" + gate + "/go' ]; do sleep 0.02; done"}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() {
		_, err := e.Prompt(ctx, ses.ID, "the form loses what was typed")
		sent <- err
	}()
	until(t, "the start to be in its hook", func() bool { return exists(gate + "/started") })
	if err := e.RenameSession(ctx, ses.ID, "Login form"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate+"/go", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	if got, _ := e.store.GetSession(ctx, ses.ID); got.Title != "Login form" {
		t.Errorf("a name given while its agent started became %q", got.Title)
	}
}
