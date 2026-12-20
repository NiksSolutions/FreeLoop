package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// screenFor collects one terminal's output from a subscription until it
// shows want, and reports whether the shell ended.
func screenFor(t *testing.T, ch <-chan TerminalOutput, id, want string) (string, bool) {
	t.Helper()
	var sb strings.Builder
	deadline := time.After(20 * time.Second)
	for {
		select {
		case out := <-ch:
			if out.ID != id {
				continue
			}
			sb.Write(out.Data)
			if out.Exited {
				return sb.String(), true
			}
			if want != "" && strings.Contains(sb.String(), want) {
				return sb.String(), false
			}
		case <-deadline:
			t.Fatalf("no %q from %s:\n%s", want, id, sb.String())
		}
	}
}

// GUI-012: a session's terminal runs in its folder with its environment's
// variables, streams to subscribers, keeps a scrollback for a view that
// attaches later, leaves the transcript alone, and ends with the session.
func TestSessionTerminal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "local.yaml"), []byte("name: Local\nkind: local\nenv:\n  GREETING: hi-from-env\n"), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	withScript(e, "s", scripted.Step{Text: "done"})
	project := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: project, ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := e.Events(ctx, ses.ID, 0, 0)

	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.OpenTerminal(ctx, ses.ID, 90, 20)
	if err != nil {
		t.Fatal(err)
	}
	if real, _ := filepath.EvalSymlinks(project); info.SessionID != ses.ID || info.Where != real {
		t.Errorf("info = %+v", info)
	}
	if list := e.SessionTerminals(ses.ID); len(list) != 1 || list[0].ID != info.ID {
		t.Errorf("terminals = %+v", list)
	}
	e.WriteTerminal(info.ID, []byte("echo \"[$(pwd)] $GREETING $(stty size) $TERM_PROGRAM/$TERM_PROGRAM_VERSION\"\n"))
	got, _ := screenFor(t, out, info.ID, "hi-from-env 20 90 Freeloop/"+AppVersion)
	// Git Bash prints the folder as /c/Users/..., in its long names.
	if real, _ := filepath.EvalSymlinks(project); !strings.Contains(got, "["+bashPath(goruntime.GOOS, real)+"]") {
		t.Errorf("not in the project:\n%s", got)
	}
	if err := e.ResizeTerminal(info.ID, 0, 0); err == nil {
		t.Error("a 0×0 terminal was accepted")
	}
	if err := e.ResizeTerminal(info.ID, 132, 43); err != nil {
		t.Fatal(err)
	}
	e.WriteTerminal(info.ID, []byte("stty size\n"))
	screenFor(t, out, info.ID, "43 132")
	scr, err := e.TerminalScreen(info.ID)
	if err != nil || !strings.Contains(string(scr.Data), "hi-from-env") || scr.Exited {
		t.Errorf("screen = %q, %v", scr.Data, err)
	}

	// A shell that exits says so; closing forgets it.
	second, err := e.OpenTerminal(ctx, ses.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	e.WriteTerminal(second.ID, []byte("exit 4\n"))
	if _, exited := screenFor(t, out, second.ID, ""); !exited {
		t.Error("the exit was not reported")
	}
	if scr, _ := e.TerminalScreen(second.ID); !scr.Exited || scr.ExitCode != 4 {
		t.Errorf("exited = %+v", scr)
	}
	e.CloseTerminal(second.ID)
	if _, err := e.TerminalScreen(second.ID); err == nil {
		t.Error("a closed terminal is still there")
	}

	// Nothing of it is in the transcript.
	after, _ := e.Events(ctx, ses.ID, 0, 0)
	for _, ev := range after[len(before):] {
		if ev.Type != event.SessionStatus && ev.Type != event.GitState && ev.Type != event.EnvHealth {
			t.Errorf("the terminal recorded %s: %s", ev.Type, ev.Data)
		}
	}

	// Deleting another session does not wait for this one's shell.
	other, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- e.DeleteSession(ctx, other.ID) }()
	select {
	case err := <-deleted:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deleting a session waited for another session's shell")
	}

	// Archiving the session ends its terminal.
	if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, exited := screenFor(t, out, info.ID, ""); !exited {
		t.Error("the terminal outlived its session")
	}
	if _, err := e.OpenTerminal(ctx, ses.ID, 80, 24); err == nil {
		t.Error("a terminal opened in an archived session")
	}
}

// GUI-012, HRN-022: a shell opens in a session whose agent is not running without
// starting it, so an agent that will not start before it is signed in, as Copilot
// CLI does, does not keep shut the terminal it signs in from (found on Windows,
// 2026-12-15). Its refusal then says to click Sign in, and offers it, rather than
// naming a command for the user's own terminal.
func TestTerminalOpensBeforeTheAgentSignsIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
		[]byte("name: Reference agent\ncommand: "+exe+"\nsignIn: [ref, login]\nnotes: Run ref login in a terminal.\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.AuthVar+": session\n"), 0o600)
	e.loadPresets()
	e.loadProfiles()
	approvePending(t, e)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "ref", Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}

	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.OpenTerminal(ctx, ses.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	e.WriteTerminal(info.ID, []byte("echo shell-$((6*7))\n"))
	screenFor(t, out, info.ID, "shell-42")
	e.mu.Lock()
	_, started := e.runtimes[ses.ID]
	e.mu.Unlock()
	if started {
		t.Error("the terminal started the agent")
	}

	if _, err := e.Prompt(ctx, ses.ID, "hello"); err == nil {
		t.Fatal("an agent that is not signed in started")
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	var last event.ErrorData
	for _, ev := range evs {
		if ev.Type == event.Error {
			json.Unmarshal(ev.Data, &last)
		}
	}
	if !last.SignIn || !strings.Contains(last.Message, "Click Sign in") || strings.Contains(last.Message, "ref login") {
		t.Errorf("error = %+v", last)
	}
	if list := e.ListHarnesses(); !slices.ContainsFunc(list, func(h HarnessInfo) bool { return h.ID == "ref" && h.SignIn }) {
		t.Errorf("the window is not told it signs in: %+v", list)
	}
}

// GUI-012's acceptance: in a Docker session the terminal is in the
// container, at the session's folder.
func TestDockerTerminal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	linuxDocker(t)
	cache, _ := os.UserCacheDir()
	root, err := os.MkdirTemp(cache, "freeloop-docker-terminal-")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(root)
	os.WriteFile(filepath.Join(root, "marker.txt"), []byte("x"), 0o644)

	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "box.yaml"), []byte("name: Box\nkind: docker\nimage: alpine:3.20\n"), 0o600)
	e.loadEnvironments()
	approveFiles(t, e)
	withScript(e, "s", scripted.Step{Text: "done"})
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", EnvironmentID: "box"})
	if err != nil {
		t.Fatal(err)
	}
	defer e.DeleteSession(ctx, ses.ID)
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.OpenTerminal(ctx, ses.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.Where, "container") {
		t.Errorf("where = %s", info.Where)
	}
	e.WriteTerminal(info.ID, []byte("echo \"[$(pwd)] $(uname -s)\"; ls\n"))
	got, _ := screenFor(t, out, info.ID, "marker.txt")
	if !strings.Contains(got, "] Linux") {
		t.Errorf("not in the container:\n%s", got)
	}
}
