package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// sessionEnds are the ways a session ends while something starts in it, and what a start in
// its container comes to.
var sessionEnds = map[string]struct {
	end  func(*Engine, string) error
	want error
}{
	"archive": {func(e *Engine, sid string) error { return e.ArchiveSession(context.Background(), sid, true) }, errEnded},
	"delete":  {func(e *Engine, sid string) error { return e.DeleteSession(context.Background(), sid) }, errEnded},
	"quit":    {func(e *Engine, _ string) error { return e.Close() }, errClosing},
}

// later calls start and returns what it comes to.
func later(start func() error) <-chan error {
	c := make(chan error, 1)
	go func() { c <- start() }()
	return c
}

// slowStart is a session whose agent takes a minute to download into its container, with a
// message on its way to it. It returns what sending that came to.
func slowStart(t *testing.T, docker standIn) (*Engine, string, <-chan error) {
	t.Helper()
	npx := npxIn(t, docker)
	e, sid := boxSession(t, "command: npx\n"+refPreset, "")
	os.WriteFile(docker.path("home", "slow"), nil, 0o644)
	sent := later(func() error { _, err := e.Prompt(context.Background(), sid, "hello"); return err })
	until(t, "the download", func() bool { return strings.Contains(npx()[0], "--package=") })
	return e, sid, sent
}

// Archiving or deleting a session, or quitting, ends a start that is going on in its
// container, which waited for the whole of an agent's download before (2026-12-29), and
// stops the container. The session is as if the message had not been sent.
func TestAStartEndsWithItsSession(t *testing.T) {
	for name, c := range sessionEnds {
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
			if docker.state() == "running" {
				t.Errorf("the container runs on:\n%s", docker.calls())
			}
			if name != "archive" {
				return
			}
			if d := lastError(t, e, sid); d.Message != "" {
				t.Errorf("the session says %q", d.Message)
			}
			if ses, err := e.store.GetSession(context.Background(), sid); err != nil || ses.Status != session.StatusArchived {
				t.Errorf("the session is %s, %v", ses.Status, err)
			}
		})
	}
}

// The app does not quit before a container it was starting has stopped: nothing would stop
// it after.
func TestQuittingWaitsForAContainerToStop(t *testing.T) {
	docker := dockerHere(t)
	e, _, sent := slowStart(t, docker)
	docker.hold("stop")
	closed := make(chan struct{})
	go func() { e.Close(); close(closed) }()
	docker.held(t)
	select {
	case <-closed:
		t.Error("the app quit")
	case <-time.After(300 * time.Millisecond):
	}
	docker.letGo()
	<-closed
	<-sent
}

// On this computer a start is left to itself. npx downloads the agent there into the place
// every session's comes from, and stopped in the middle it leaves half an agent that starts
// in none of them (found 2026-12-29).
func TestAStartOnThisComputerIsNotEnded(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the stand-in agent is a shell script")
	}
	exe, _ := os.Executable()
	for name, c := range sessionEnds {
		t.Run(name, func(t *testing.T) {
			dir, files := t.TempDir(), t.TempDir()
			e := openTest(t, dir)
			t.Cleanup(func() {
				if !e.isClosing() {
					e.Close()
				}
			})
			at := func(name string) string { return filepath.Join(files, name) }
			os.WriteFile(at("agent"), []byte("#!/bin/sh\ntouch '"+at("half")+"'\nsleep 1\ntouch '"+at("whole")+"'\nexec '"+exe+"'\n"), 0o755)
			os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
			os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
				[]byte("name: Reference agent\ncommand: "+at("agent")+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), 0o600)
			e.loadPresets()
			e.loadProfiles()
			approvePending(t, e)
			ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "ref"})
			if err != nil {
				t.Fatal(err)
			}
			sent := later(func() error { _, err := e.Prompt(context.Background(), ses.ID, "hello"); return err })
			until(t, "the agent's download", func() bool { return environment.IsFile(at("half")) })
			if err := c.end(e, ses.ID); err != nil {
				t.Fatal(err)
			}
			until(t, "the whole agent", func() bool { return environment.IsFile(at("whole")) })
			<-sent
		})
	}
}

// A container whose making or setup was cut off is not one to go on with: it would count as
// set up.
func TestACutOffSetupStartsAnew(t *testing.T) {
	ctx := context.Background()
	for name, cut := range map[string]struct {
		in   string
		runs int
	}{"made": {"run", 1}, "set up": {"", 2}} {
		t.Run(name, func(t *testing.T) {
			docker := dockerHere(t)
			e, sid := boxSession(t, "", "")
			begun, quick := docker.path("setup"), docker.path("quick")
			boxWith(t, e, SaveEnvironmentRequest{Setup: "echo begun >> '" + begun + "'; [ -f '" + quick + "' ] || sleep 60"})
			docker.hold(cut.in)
			opened := later(func() error { _, err := e.OpenTerminal(ctx, sid, 80, 24); return err })
			if cut.in != "" {
				docker.held(t)
			} else {
				until(t, "the setup", func() bool { return environment.IsFile(begun) })
			}
			if err := e.ArchiveSession(ctx, sid, true); err != nil {
				t.Fatal(err)
			}
			if err := <-opened; !errors.Is(err, errEnded) {
				t.Errorf("the terminal came to %v", err)
			}
			if docker.state() != "" {
				t.Errorf("a container is there, %s:\n%s", docker.state(), docker.calls())
			}
			docker.letGo()
			os.WriteFile(quick, nil, 0o644)
			if err := e.ArchiveSession(ctx, sid, false); err != nil {
				t.Fatal(err)
			}
			if _, err := e.OpenTerminal(ctx, sid, 80, 24); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(begun); strings.Count(string(b), "begun") != cut.runs {
				t.Errorf("the setup ran %d times:\n%s", strings.Count(string(b), "begun"), docker.calls())
			}
		})
	}
}

// slowHealth gives the environment of boxSession a health check that takes a minute once,
// which begun waits for.
func slowHealth(t *testing.T, docker standIn, e *Engine) (slow func(), begun func()) {
	t.Helper()
	slowly, checking := docker.path("slowly"), docker.path("checking")
	boxWith(t, e, SaveEnvironmentRequest{Health: "[ ! -f '" + slowly + "' ] || { mv '" + slowly + "' '" + checking + "'; sleep 60; }"})
	return func() { os.WriteFile(slowly, nil, 0o644) },
		func() { until(t, "the health check", func() bool { return environment.IsFile(checking) }) }
}

// starting waits until n starts are going on.
func starting(t *testing.T, e *Engine, n int) {
	t.Helper()
	until(t, "the starts", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return len(e.going) == n
	})
}

// A start that is ended leaves the session's container from before alone: the agent's login
// and its work are in it. One that was asking Docker for it took it for not there, and
// deleted what it had not made; so did one that was still waiting for another (found
// 2026-12-29).
func TestAnEndedStartKeepsTheContainer(t *testing.T) {
	ctx := context.Background()
	for name, c := range sessionEnds {
		if name == "delete" {
			continue
		}
		for _, waiting := range []bool{false, true} {
			t.Run(name+map[bool]string{false: " while it looks", true: " while it waits"}[waiting], func(t *testing.T) {
				docker := dockerHere(t)
				e, sid := boxSession(t, "", "")
				slow, begun := slowHealth(t, docker, e)
				terminal := func() error { _, err := e.OpenTerminal(ctx, sid, 80, 24); return err }
				if err := terminal(); err != nil {
					t.Fatal(err)
				}
				e.closeTerminals(sid)
				until(t, "the container to stop", func() bool { return docker.state() == "exited" })

				var starts []<-chan error
				if waiting {
					slow()
					starts = append(starts, later(terminal))
					begun()
					starts = append(starts, later(func() error { _, err := e.Prompt(ctx, sid, "hello"); return err }), later(terminal))
					// A terminal's start of the container is within that of the terminal.
					starting(t, e, 5)
				} else {
					docker.hold("inspect")
					starts = append(starts, later(terminal))
					docker.held(t)
				}
				if err := c.end(e, sid); err != nil {
					t.Fatal(err)
				}
				for _, s := range starts {
					if err := <-s; !errors.Is(err, c.want) {
						t.Errorf("a start came to %v", err)
					}
				}
				if docker.state() != "exited" || docker.called("rm") != 0 || docker.called("run") != 1 {
					t.Errorf("the container is %q:\n%s", docker.state(), docker.calls())
				}
				if name == "archive" {
					if got := healths(t, e, sid); slices.Contains(got, "unhealthy") {
						t.Errorf("the session says of its environment: %q", got)
					}
				}
			})
		}
	}
}

// Nothing gets into a container, and no terminal opens, for a start that has ended: a
// terminal that waited for the container opened in the archived session, or kept the app
// from quitting (found 2026-12-29).
func TestNothingOpensOnceItsStartHasEnded(t *testing.T) {
	docker := dockerHere(t)
	e, sid := boxSession(t, "", "")
	ctx, end := context.WithCancel(context.Background())
	env, done, err := e.shellEnv(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	end()
	if _, _, err := e.enterContainer(ctx, sid, true, func() (*environment.Docker, error) {
		t.Error("the container was started for it")
		return nil, errors.New("not here")
	}); !errors.Is(err, context.Canceled) {
		t.Errorf("getting into the container came to %v", err)
	}
	refused := func(ctx context.Context, sid string, env environment.Environment, done func(), want error) {
		t.Helper()
		if _, err := e.startTerminal(ctx, sid, env, done, environment.TerminalSpec{}); !errors.Is(err, want) {
			t.Errorf("the terminal came to %v", err)
		}
		if open := e.SessionTerminals(sid); len(open) != 0 {
			t.Errorf("open in the session: %+v", open)
		}
	}
	refused(ctx, sid, env, done, context.Canceled)
	if docker.state() != "exited" {
		t.Errorf("the container is %s", docker.state())
	}

	// On this computer too, once the app quits.
	here, _ := demoSession(t, e, "here", "ask")
	if env, done, err = e.shellEnv(context.Background(), here.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	refused(context.Background(), here.ID, env, done, errClosing)
}

// Archiving a session in the middle of its first start does not begin another to run the
// archive command in, which pulled the image once more (found 2026-12-29). What was begun
// in the container may have changed the worktree all the same, so its commands do not run on
// this computer.
func TestArchivingAFirstStartRunsNoArchiveCommand(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	e, _ := boxSession(t, "", "")
	repo, marker := gitRepo(t), docker.path("archived")
	os.MkdirAll(filepath.Join(repo, ProjectDir), 0o755)
	os.WriteFile(filepath.Join(repo, ProjectDir, config.WorktreeFileName), []byte("archive: touch "+shPath(marker)+"\n"), 0o644)
	if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProfileID: "ref", EnvironmentID: "box", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	docker.hold("run")
	sent := later(func() error { _, err := e.Prompt(ctx, ses.ID, "hello"); return err })
	docker.held(t)
	if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
		t.Fatal(err)
	}
	<-sent
	if docker.called("run") != 1 || environment.IsFile(marker) {
		t.Errorf("the archive command had a container made for it:\n%s", docker.calls())
	}
	if got := healths(t, e, ses.ID); !slices.Equal(got, []string{envEnded}) {
		t.Errorf("the session says of its environment: %q", got)
	}
	if said := noticesOf(t, e, ses.ID); len(said) != 0 {
		t.Errorf("the session says %q", said)
	}
	moved := ses
	moved.EnvironmentID = ""
	if _, _, err := e.scriptHost(ctx, moved); err == nil || !strings.Contains(err.Error(), "a container has had this worktree") {
		t.Errorf("the commands of a worktree a container had, on this computer: %v", err)
	}
}
