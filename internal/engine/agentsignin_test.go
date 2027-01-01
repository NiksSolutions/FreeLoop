package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// signedInTo is what the last events of session sid say the user signed in to, once that took
// it out of its error.
func signedInTo(t *testing.T, e *Engine, sid string) string {
	t.Helper()
	evs := must(e.Events(context.Background(), sid, 0, 0))(t)
	var d event.NoticeData
	if last := evs[len(evs)-1]; last.Type == event.Notice {
		json.Unmarshal(last.Data, &d)
	}
	if status := must(e.GetSession(context.Background(), sid))(t).Status; (d.SignedIn != "") != (status == session.StatusIdle) {
		t.Errorf("signed in to %q, and the session is %s", d.SignedIn, status)
	}
	return d.SignedIn
}

// HRN-022: an agent that is not signed in leaves its session in error. Once the command it
// signs in with has ended well, the session is not any more, says so, and goes on with the
// next message. A command that failed, one whose tab was closed, and the agent itself, which
// also ends well without a login, change nothing.
func TestSigningInEndsTheError(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("the sign-in commands here are a POSIX shell's")
	}
	ctx := context.Background()
	dir := t.TempDir()
	login := filepath.Join(dir, "login")
	e := openTest(t, dir)
	defer e.Close()
	ch, unsubscribe := e.Subscribe()
	defer unsubscribe()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	for id, signIn := range map[string]string{"signs-in": "[touch, " + login + "]", "fails": "[sh, -c, exit 1]", "waits": "[sh, -c, echo waiting; sleep 60]", "itself": "['true']"} {
		os.WriteFile(filepath.Join(dir, config.PresetsDir, id+".yaml"),
			[]byte("name: Agent\ncommand: "+exe+"\nsignIn: "+signIn+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.AuthVar+": "+login+"\n"), 0o600)
	}
	e.loadPresets()
	e.loadProfiles()
	approvePending(t, e)
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	for _, id := range []string{"fails", "waits", "itself", "signs-in"} {
		ses := must(e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: id, Mode: "accept_edits"}))(t)
		if id == "signs-in" {
			must(e.Prompt(ctx, ses.ID, "hello"))(t)
			until(t, "the agent to refuse", func() bool { return must(e.GetSession(ctx, ses.ID))(t).Status == session.StatusError })
		} else {
			e.startFailed(ses.ID, harness.ErrSignIn)
		}
		info := must(e.SignInAgent(ctx, ses.ID))(t)
		if id == "waits" {
			screenFor(t, out, info.ID, "waiting")
			e.CloseTerminal(info.ID)
		}
		screenFor(t, out, info.ID, "")
		e.terms.pumps.Wait() // what follows the command's end too
		want := ""
		if id == "signs-in" {
			want = "Agent"
		}
		if got := signedInTo(t, e, ses.ID); got != want {
			t.Errorf("%s: signed in to %q, want %q", id, got, want)
		}
		if want != "" {
			must(e.Prompt(ctx, ses.ID, "hello again"))(t)
			waitIdle(t, e, ch, ses.ID)
		}
	}
}

// HRN-022: of the built-in agents' commands to sign in, only Claude Code's on this computer,
// which is Claude Code, does not say by its end whether the user did.
func TestWhichSignInsSayHowTheyEnded(t *testing.T) {
	t.Parallel()
	for _, p := range config.BuiltinPresets() {
		for _, argv := range [][]string{p.SignIn, p.SignInContainer} {
			if itself := p.ID == config.ClaudeCodePresetID; len(argv) > 0 && onlySignsIn(argv) == itself {
				t.Errorf("%s: the end of %q says it: %v", p.Name, argv, itself)
			}
		}
	}
}

// HRN-022: a sign-in is one for each session whose agent has the same login: in the sandbox
// for all of them (ENV-012), in a container of the user's for the one in it, and on this
// computer for those in the same environment. Another error stands, as does another agent's.
func TestASignInIsForAllWithTheSameLogin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	sandbox := &config.Sandbox{Enabled: true}
	e.mu.Lock()
	e.presets = append(e.presets, config.HarnessPreset{ID: "agent", Name: "Agent", Command: "agent"}, config.HarnessPreset{ID: "other", Name: "Other", Command: "other"})
	e.envs = append(e.envs, config.Environment{ID: "here", Kind: "local"}, config.Environment{ID: "docker", Kind: "docker", Image: "alpine"},
		config.Environment{ID: "box", Kind: "local", Sandbox: sandbox}, config.Environment{ID: "box2", Kind: "local", Sandbox: sandbox})
	e.mu.Unlock()
	names := map[string]string{}
	fails := func(name, harness, env string, signIn bool) session.Session {
		t.Helper()
		ses := must(e.store.CreateSession(ctx, session.Session{HarnessID: harness, EnvironmentID: env, ProjectRoot: t.TempDir(), Mode: "ask"}))(t)
		e.emit(ses.ID, event.Error, event.ErrorData{Message: "it failed", SignIn: signIn})
		e.emit(ses.ID, event.SessionStatus, event.SessionStatusData{Status: string(session.StatusError)})
		names[ses.ID] = name
		return ses
	}
	box, docker, here := fails("box", "agent", "box", true), fails("docker", "agent", "docker", true), fails("here", "agent", "here", true)
	fails("another box", "agent", "box2", true)
	fails("another container", "agent", "docker", true)
	fails("the same environment", "agent", "here", true)
	fails("another environment", "agent", "", true)
	fails("another agent", "other", "box", true)
	fails("another agent here", "other", "here", true)
	fails("another error", "agent", "box", false)
	went := fails("one that went on", "agent", "box", true)
	e.emit(went.ID, event.SessionStatus, event.SessionStatusData{Status: string(session.StatusRunning)})
	for _, c := range []struct {
		from session.Session
		want []string
	}{
		{box, []string{"another box", "box"}},
		{docker, []string{"docker"}},
		{here, []string{"here", "the same environment"}},
	} {
		e.signedIn(c.from, "Agent")
		var got []string
		for sid, name := range names {
			if signedInTo(t, e, sid) != "" {
				got = append(got, name)
				delete(names, sid)
			}
		}
		if slices.Sort(got); !slices.Equal(got, c.want) {
			t.Errorf("signing in from %s was for %q, want %q", c.want, got, c.want)
		}
	}
}
