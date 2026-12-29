package engine

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/session"
)

// slowStart is a session whose agent takes a minute to download into its container, with a
// message on its way to it. It returns what sending that came to.
func slowStart(t *testing.T, docker standIn) (*Engine, string, <-chan error) {
	t.Helper()
	npx := npxIn(t, docker)
	e, sid := boxSession(t, "command: npx\n"+refPreset, "")
	os.WriteFile(docker.path("home", "slow"), nil, 0o644)
	sent := make(chan error, 1)
	go func() {
		_, err := e.Prompt(context.Background(), sid, "hello")
		sent <- err
	}()
	until(t, "the download", func() bool { return strings.Contains(npx()[0], "--package=") })
	return e, sid, sent
}

// Archiving or deleting a session, or quitting, ends a start that is going on, which waited
// for the whole of an agent's download before (2026-12-29), and stops its container. The
// session is as if the message had not been sent.
func TestAStartEndsWithItsSession(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		end  func(*Engine, string) error
		want error
	}{
		"archive": {func(e *Engine, sid string) error { return e.ArchiveSession(ctx, sid, true) }, errStopped},
		"delete":  {func(e *Engine, sid string) error { return e.DeleteSession(ctx, sid) }, errStopped},
		"quit":    {func(e *Engine, _ string) error { return e.Close() }, errClosing},
	} {
		t.Run(name, func(t *testing.T) {
			docker := dockerHere(t)
			e, sid, sent := slowStart(t, docker)
			began := time.Now()
			if err := c.end(e, sid); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("it took %s", took)
			}
			if err := <-sent; !errors.Is(err, c.want) {
				t.Errorf("the message came to %v", err)
			}
			if state, err := os.ReadFile(docker.path("state")); err == nil && strings.TrimSpace(string(state)) != "exited" {
				t.Errorf("the container is %s:\n%s", state, docker.calls())
			}
			if name != "archive" {
				return
			}
			if d := lastError(t, e, sid); d.Message != "" {
				t.Errorf("the session says %q", d.Message)
			}
			if ses, err := e.store.GetSession(ctx, sid); err != nil || ses.Status != session.StatusArchived {
				t.Errorf("the session is %s, %v", ses.Status, err)
			}
		})
	}
}

// A container whose setup was cut off is not one to go on with: it would count as set up.
func TestACutOffSetupStartsAnew(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	e, sid := boxSession(t, "", "")
	marker := docker.path("setup")
	if _, err := e.SaveEnvironment(SaveEnvironmentRequest{
		ID: "box", Name: "Box", Kind: "docker", Image: "alpine:3.20",
		Setup: "echo begun >> '" + marker + "'; [ -f '" + marker + ".quick' ] || sleep 60",
	}); err != nil {
		t.Fatal(err)
	}
	opened := make(chan error, 1)
	go func() {
		_, err := e.OpenTerminal(ctx, sid, 80, 24)
		opened <- err
	}()
	until(t, "the setup", func() bool { b, _ := os.ReadFile(marker); return len(b) > 0 })
	if err := e.ArchiveSession(ctx, sid, true); err != nil {
		t.Fatal(err)
	}
	if err := <-opened; !errors.Is(err, errStopped) {
		t.Errorf("the terminal came to %v", err)
	}
	os.WriteFile(marker+".quick", nil, 0o644)
	if err := e.ArchiveSession(ctx, sid, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.OpenTerminal(ctx, sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(marker); strings.Count(string(b), "begun") != 2 {
		t.Errorf("the setup ran %d times:\n%s", strings.Count(string(b), "begun"), docker.calls())
	}
}
