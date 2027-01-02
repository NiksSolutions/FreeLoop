package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// bypassSession opens a session in bypass, in a trusted project, with the setting
// on. started says it has a running harness, not just a stored mode.
func bypassSession(t *testing.T, e *Engine, started bool) (session.Session, string) {
	t.Helper()
	ctx := context.Background()
	cfg := e.Config()
	cfg.Permissions.AllowBypass = true
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	withScript(e, "s", scripted.Step{Text: "hi"})
	root := t.TempDir()
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetMode(ctx, ses.ID, "bypass"); err != nil {
		t.Fatal(err)
	}
	if started {
		ch, cancel := e.Subscribe()
		defer cancel()
		e.Prompt(ctx, ses.ID, "go")
		waitIdle(t, e, ch, ses.ID)
	}
	return ses, root
}

// openFor opens an engine the test closes itself, to open the same data again.
func openFor(t *testing.T, dir string, mem secrets.Store) *Engine {
	t.Helper()
	e, err := Open(Options{DataDir: dir, Secrets: mem, Home: dir, WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func wantAsking(t *testing.T, e *Engine, sid string) {
	t.Helper()
	ctx := context.Background()
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if ses.Mode != "ask" {
		t.Errorf("the session is still in %s", ses.Mode)
	}
	e.mu.Lock()
	r := e.runtimes[sid]
	e.mu.Unlock()
	if r != nil {
		if m := r.hs.Mode(); m != "ask" {
			t.Errorf("its harness is still in %s", m)
		}
	}
	evs, _ := e.Events(ctx, sid, 0, 0)
	for _, ev := range evs {
		if ev.Type == event.Notice && strings.Contains(string(ev.Data), "this session now asks") {
			return
		}
	}
	t.Error("the transcript does not say why the mode changed")
}

// SEC-001: turning bypass off ends it, in a session that is running and in one
// that only has the mode stored, rather than only refusing it from then on.
func TestTurningBypassOffEndsIt(t *testing.T) {
	t.Parallel()
	for _, started := range []bool{true, false} {
		e := openBinding(t, t.TempDir(), secrets.NewMemory())
		ses, _ := bypassSession(t, e, started)
		cfg := e.Config()
		cfg.Permissions.AllowBypass = false
		if _, err := e.SaveSettings(cfg); err != nil {
			t.Fatal(err)
		}
		wantAsking(t, e, ses.ID)
	}
}

// SEC-001: bypass is not available in an untrusted project,
// so taking the trust back takes bypass with it.
func TestRevokingTrustEndsBypass(t *testing.T) {
	t.Parallel()
	for _, started := range []bool{true, false} {
		e := openBinding(t, t.TempDir(), secrets.NewMemory())
		ses, root := bypassSession(t, e, started)
		if _, err := e.SetProjectTrust(context.Background(), root, false); err != nil {
			t.Fatal(err)
		}
		wantAsking(t, e, ses.ID)
	}
}

// The setting can go while the app is closed, and a rebuilt index forgets trust.
func TestBypassDoesNotSurviveARestartWithoutTheSetting(t *testing.T) {
	t.Parallel()
	dir, mem := t.TempDir(), secrets.NewMemory()
	e := openFor(t, dir, mem)
	ses, _ := bypassSession(t, e, false)
	cfg := e.Config()
	e.Close()
	cfg.Permissions.AllowBypass = false
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	again := openFor(t, dir, mem)
	defer again.Close()
	wantAsking(t, again, ses.ID)
}

// Whatever a sweep missed, a session does not start in a bypass that does not hold.
func TestASessionDoesNotStartInABypassThatDoesNotHold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	ses, _ := bypassSession(t, e, false)
	e.mu.Lock()
	e.cfg.Permissions.AllowBypass = false
	e.mu.Unlock()
	if _, err := e.runtimeFor(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	wantAsking(t, e, ses.ID)
}

// Allowed and trusted, a session keeps the bypass it was put in across a restart.
func TestBypassThatHoldsIsLeftAlone(t *testing.T) {
	t.Parallel()
	dir, mem := t.TempDir(), secrets.NewMemory()
	e := openFor(t, dir, mem)
	ses, _ := bypassSession(t, e, false)
	e.Close()
	again := openFor(t, dir, mem)
	defer again.Close()
	got, err := again.store.GetSession(context.Background(), ses.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "bypass" {
		t.Errorf("the session is in %s", got.Mode)
	}
}

// SEC-001: auto mode needs an agent that has one and a project the user trusts.
func TestAutoNeedsAnAgentWithItAndATrustedProject(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	withScript(e, "s", scripted.Step{Text: "hi"})
	root := t.TempDir()
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	// The built-in harness has no auto mode, trusted or not.
	if err := e.SetMode(ctx, ses.ID, "auto"); err == nil || !strings.Contains(err.Error(), "no auto mode") {
		t.Fatalf("built-in harness: %v", err)
	}
	e.mu.Lock()
	e.presets = append(e.presets, config.HarnessPreset{ID: "agent", Name: "Agent", Modes: map[string]string{"auto": "auto"}}, config.HarnessPreset{ID: "plain", Name: "Plain", Modes: map[string]string{"ask": "default"}})
	e.mu.Unlock()
	withAgent := session.Session{HarnessID: "agent", ProjectID: ses.ProjectID, Mode: "auto"}
	if err := e.unattendedRefusal(withAgent); err != nil {
		t.Fatalf("an agent with auto in a trusted project: %v", err)
	}
	without := withAgent
	without.HarnessID = "plain"
	if err := e.unattendedRefusal(without); err == nil {
		t.Fatal("an agent without auto was allowed it")
	}
	// SEC-002: nor in a project whose rules cannot be read, since nobody is asked there about
	// what one of them may refuse.
	auto, err := e.store.CreateSession(ctx, session.Session{Title: "Auto", HarnessID: "agent", ProjectID: ses.ProjectID, ProjectRoot: ses.ProjectRoot, Mode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if why, err := e.RefuseForAgent(ctx, auto.ID, "toolu_1", "make"); err != nil || why != "" {
		t.Errorf("a command in auto mode: %q, %v", why, err)
	}
	if err := os.MkdirAll(filepath.Join(root, ProjectDir, config.RulesFileName), 0o755); err != nil {
		t.Fatal(err)
	}
	forgetProjects(e)
	if err := e.unattendedRefusal(auto); err == nil || !strings.Contains(err.Error(), "rules that can be read") {
		t.Errorf("a project whose rules cannot be read: %v", err)
	}
	if why, err := e.RefuseForAgent(ctx, auto.ID, "toolu_2", "make"); err != nil || !strings.Contains(why, "it is a folder, not a file") {
		t.Errorf("a command in auto mode there: %q, %v", why, err)
	}
	if _, err := e.SetProjectTrust(ctx, root, false); err != nil {
		t.Fatal(err)
	}
	if err := e.unattendedRefusal(withAgent); err == nil || !strings.Contains(err.Error(), "trusted") {
		t.Fatalf("an untrusted project: %v", err)
	}
}

// Taking the trust back ends auto mode the way it ends bypass, and a new session
// never starts in it.
func TestRevokingTrustEndsAutoAndNothingStartsInIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	ses, root := bypassSession(t, e, false)
	e.mu.Lock()
	e.presets = append(e.presets, config.HarnessPreset{ID: "agent", Name: "Agent", Modes: map[string]string{"auto": "auto"}})
	e.mu.Unlock()
	e.emit(ses.ID, event.CurrentModeUpdate, event.CurrentModeData{CurrentModeID: "auto"})
	if _, err := e.SetProjectTrust(ctx, root, false); err != nil {
		t.Fatal(err)
	}
	wantAsking(t, e, ses.ID)

	if _, err := e.SaveSchedule(config.Schedule{Name: "n", Prompt: "p", At: "09:00", Mode: "auto"}); err == nil {
		t.Fatal("a schedule started in auto mode")
	}
}

// SEC-001: a mode tightened while a session starts, and a bypass turned off then, hold
// for the first tool call. A start reads the mode early and takes seconds after it, for a
// container, a sandbox, a hook or an external agent, and the change found no harness to
// tell: the session said plan mode while its agent wrote files (review of 2026-12-23).
func TestAModeChangedWhileASessionStartsHolds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		call   scripted.Call
		start  string
		change func(e *Engine, sid string) error
		mode   permission.Mode
	}{
		"plan instead of accept_edits": {
			call:  scripted.Call{Name: "write_file", Input: map[string]any{"path": "made", "content": "x"}},
			start: "accept_edits",
			change: func(e *Engine, sid string) error {
				return e.SetMode(context.Background(), sid, "plan")
			},
			mode: permission.ModePlan,
		},
		"bypass turned off": {
			call:  scripted.Call{Name: "shell", Input: map[string]any{"command": "touch made"}},
			start: "bypass",
			change: func(e *Engine, sid string) error {
				cfg := e.Config()
				cfg.Permissions.AllowBypass = false
				_, err := e.SaveSettings(cfg)
				return err
			},
			mode: permission.ModeAsk,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e := openTest(t, t.TempDir())
			defer e.Close()
			ses, root := bypassSession(t, e, false)
			// The start waits in its hook until the mode was changed.
			gate := filepath.ToSlash(t.TempDir())
			cfg := e.Config()
			cfg.Hooks = []config.Hook{{Event: config.HookSessionStart, Command: "touch '" + gate + "/started'; until [ -e '" + gate + "/go' ]; do sleep 0.02; done"}}
			if _, err := e.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			withScript(e, "s", scripted.Step{Calls: []scripted.Call{c.call}}, scripted.Step{Text: "ok"})
			if err := e.SetMode(ctx, ses.ID, c.start); err != nil {
				t.Fatal(err)
			}
			ch, cancel := e.Subscribe()
			defer cancel()
			sent := make(chan error, 1)
			go func() {
				_, err := e.Prompt(ctx, ses.ID, "go")
				sent <- err
			}()
			until(t, "the start to be in its hook", func() bool { return exists(gate + "/started") })
			if err := c.change(e, ses.ID); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(gate+"/go", nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
			waitFor(t, ch, func(ev event.Event) bool {
				return ev.Type == event.PermissionRequested || ev.Type == event.TurnEnded
			})
			if exists(root + "/made") {
				t.Error("the agent acted in the mode it was started in")
			}
			e.mu.Lock()
			r := e.runtimes[ses.ID]
			e.mu.Unlock()
			if got, _ := e.store.GetSession(ctx, ses.ID); got.Mode != string(c.mode) || r.hs.Mode() != c.mode {
				t.Errorf("the session says %s and its agent runs in %s, want %s", got.Mode, r.hs.Mode(), c.mode)
			}
		})
	}
}
