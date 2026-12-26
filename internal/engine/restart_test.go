package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// loadingAgentSession is a session on the reference agent with session/load, in mode.
func loadingAgentSession(t *testing.T, mode string) (*Engine, session.Session, string) {
	t.Helper()
	dir := t.TempDir()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
		[]byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.LoadVar+": \"1\"\n"), 0o600)
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello"), 0o644)
	e := openTest(t, dir)
	approvePending(t, e)
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: root, ProfileID: "ref", Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	return e, ses, exe
}

func addTestServer(t *testing.T, e *Engine, id, exe string) {
	t.Helper()
	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{ID: id, Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "1"}, Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApproveMCPServer(context.Background(), id, info.Fingerprint); err != nil {
		t.Fatal(err)
	}
}

// said is what the agent said in a session, a line per chunk.
func said(t *testing.T, e *Engine, sid string) string {
	t.Helper()
	evs, _ := e.Events(context.Background(), sid, 0, 0)
	var b strings.Builder
	for _, ev := range evs {
		var mc event.MessageChunk
		if ev.Type == event.AgentMessageChunk && json.Unmarshal(ev.Data, &mc) == nil {
			b.WriteString(mc.Content.Text + "\n")
		}
	}
	return b.String()
}

func noticed(t *testing.T, e *Engine, sid, part string) bool {
	t.Helper()
	evs, _ := e.Events(context.Background(), sid, 0, 0)
	for _, ev := range evs {
		var n event.NoticeData
		if ev.Type == event.Notice && json.Unmarshal(ev.Data, &n) == nil && strings.Contains(n.Message, part) {
			return true
		}
	}
	return false
}

func running(e *Engine, sid string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.runtimes[sid]
	return ok
}

// SES-026 (issue 098): an MCP server enabled while an external agent runs reaches it
// once the agent is restarted. The session's settings say the agent's servers changed
// since it started; restarting an idle agent stops it at once and says so in the
// transcript; its next start loads the session with the server.
func TestRestartTheAgentWhenIdle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses, exe := loadingAgentSession(t, "accept_edits")
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, ses.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	if tools, _ := e.SessionTools(ctx, ses.ID); !tools.Started || tools.Changed {
		t.Fatalf("before a change: %+v", tools)
	}
	addTestServer(t, e, "late", exe)
	if tools, _ := e.SessionTools(ctx, ses.ID); !tools.Changed {
		t.Errorf("the change is not seen: %+v", tools)
	}
	if err := e.RestartAgent(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if running(e, ses.ID) {
		t.Error("the idle agent still runs")
	}
	if !noticed(t, e, ses.ID, "restart") {
		t.Error("the transcript does not say the agent was restarted")
	}
	if _, err := e.Prompt(ctx, ses.ID, "again"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	if got := said(t, e, ses.ID); !strings.Contains(got, "loaded: s1") || !strings.Contains(got, "late="+exe) {
		t.Errorf("the restarted agent did not load the session with the server: %s", got)
	}
	if tools, _ := e.SessionTools(ctx, ses.ID); tools.Changed {
		t.Errorf("still changed after the restart: %+v", tools)
	}
}

// SES-026: a restart asked for during a turn stops nothing in it: the agent's waiting
// request stays, the turn goes on once answered, and the agent stops when it ends.
func TestRestartWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses, _ := loadingAgentSession(t, "ask")
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, ses.ID, "edit the notes"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested && ev.SID == ses.ID })
	if err := e.RestartAgent(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	items, _ := e.Attention(ctx)
	if !running(e, ses.ID) || len(items) != 1 || len(items[0].Requests) != 1 {
		t.Fatalf("the restart stopped the turn: running %v, attention %+v", running(e, ses.ID), items)
	}
	if tools, _ := e.SessionTools(ctx, ses.ID); !tools.RestartPending {
		t.Errorf("the settings do not say it restarts after the turn: %+v", tools)
	}
	e.Decide(DecideRequest{RequestID: items[0].Requests[0].ID, OptionID: "yes"})
	waitIdle(t, e, ch, ses.ID)
	if b, _ := os.ReadFile(filepath.Join(ses.ProjectRoot, "notes.txt")); string(b) != "hello edited" {
		t.Errorf("the turn did not finish its edit: %q", b)
	}
	waitFor(t, ch, func(ev event.Event) bool {
		var n event.NoticeData
		return ev.Type == event.Notice && ev.SID == ses.ID && json.Unmarshal(ev.Data, &n) == nil && strings.Contains(n.Message, "restart")
	})
	if running(e, ses.ID) {
		t.Error("the agent still runs after its turn")
	}
}

// SEC-006, issue 181: an external agent goes by the trust its project had when it started,
// so one that runs starts again once the user gives trust or takes it back, and the
// transcript says why. Trusting what is trusted already stops nothing.
func TestAChangeOfTrustRestartsTheAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses, _ := loadingAgentSession(t, "accept_edits")
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	trust := func(trusted bool) {
		t.Helper()
		if _, err := e.SetProjectTrust(ctx, ses.ProjectRoot, trusted); err != nil {
			t.Fatal(err)
		}
	}
	trust(false)
	for _, c := range []struct {
		trusted, stops bool
		says           string
	}{
		{true, true, "you trust"},
		{true, false, ""},
		{false, true, "no longer trust"},
	} {
		if _, err := e.Prompt(ctx, ses.ID, "hello"); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, e, ch, ses.ID)
		trust(c.trusted)
		if stopped := !running(e, ses.ID); stopped != c.stops {
			t.Errorf("trusted %v: the agent stopped %v, want %v", c.trusted, stopped, c.stops)
		}
		if c.says != "" && !noticed(t, e, ses.ID, c.says) {
			t.Errorf("trusted %v: the transcript does not say %q", c.trusted, c.says)
		}
	}
	if _, err := e.Prompt(ctx, ses.ID, "again"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)
	if got := said(t, e, ses.ID); !strings.Contains(got, "loaded: s1") {
		t.Errorf("the restarted agent did not load the session: %s", got)
	}
}

// SES-026: the built-in agent looks its servers and skills up on every call, so there
// is nothing to restart.
func TestTheBuiltInAgentNeedsNoRestart(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "Built-in", "ask")
	if err := e.RestartAgent(context.Background(), ses.ID); err == nil {
		t.Error("the built-in agent was restarted")
	}
}

// ENV-011 (issue 099): a session on an external agent takes added folders. An agent that
// declares additionalDirectories is given them on session/new and, after a restart, on
// session/load; one that does not is given none and reaches them through the app's file
// requests alone, which the session's settings say. Its write there is judged as one in
// the session's folder, and one into its .git is refused. A folder added while it runs
// marks the agent changed, and its restart carries the new list.
func TestAnExternalAgentTakesTheFolders(t *testing.T) {
	t.Parallel()
	for _, declares := range []bool{true, false} {
		ctx := context.Background()
		dir := t.TempDir()
		exe, _ := os.Executable()
		os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
		flag := "0"
		if declares {
			flag = "1"
		}
		os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
			[]byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.LoadVar+": \"1\"\n  "+acptest.FoldersVar+": \""+flag+"\"\n"), 0o600)
		e := openTest(t, dir)
		ch, cancel := e.Subscribe()
		ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProfileID: "ref", Mode: "accept_edits"})
		if err != nil {
			t.Fatal(err)
		}
		lib, more := t.TempDir(), t.TempDir()
		os.MkdirAll(filepath.Join(lib, ".git"), 0o755)
		os.WriteFile(filepath.Join(lib, ".git", "config"), []byte("[core]\n"), 0o644)
		folders, err := e.AddFolder(ctx, ses.ID, lib)
		if err != nil {
			t.Fatalf("declares %v: %v", declares, err)
		}
		ask := func(prompt string) string {
			t.Helper()
			before := said(t, e, ses.ID)
			if _, err := e.Prompt(ctx, ses.ID, prompt); err != nil {
				t.Fatal(err)
			}
			waitIdle(t, e, ch, ses.ID)
			return strings.TrimPrefix(said(t, e, ses.ID), before)
		}
		got := ask("folders")
		if want := "folders: " + folders[0]; declares != strings.Contains(got, want) {
			t.Errorf("declares %v: session/new gave %q", declares, got)
		}
		tools, _ := e.SessionTools(ctx, ses.ID)
		if tools.FoldersDirect != declares || len(tools.Folders) != 1 || tools.Changed {
			t.Errorf("declares %v: the session's tools %+v", declares, tools)
		}
		if got := ask("WRITE " + filepath.Join(lib, "made.txt")); !strings.Contains(got, "wrote") {
			t.Errorf("declares %v: the agent's write in the added folder: %q", declares, got)
		}
		if b, _ := os.ReadFile(filepath.Join(lib, "made.txt")); string(b) != "from the agent\n" {
			t.Errorf("declares %v: the file it wrote holds %q", declares, b)
		}
		if got := ask("WRITE " + filepath.Join(lib, ".git", "config")); !strings.Contains(got, "write failed") {
			t.Errorf("declares %v: the agent's write into the folder's .git: %q", declares, got)
		}
		if b, _ := os.ReadFile(filepath.Join(lib, ".git", "config")); string(b) != "[core]\n" {
			t.Errorf("declares %v: the folder's .git/config holds %q", declares, b)
		}

		if _, err := e.AddFolder(ctx, ses.ID, more); err != nil {
			t.Fatal(err)
		}
		if tools, _ := e.SessionTools(ctx, ses.ID); !tools.Changed {
			t.Errorf("declares %v: a folder added while it ran does not mark it changed: %+v", declares, tools)
		}
		if err := e.RestartAgent(ctx, ses.ID); err != nil {
			t.Fatal(err)
		}
		got = ask("folders")
		if !strings.Contains(got, "loaded: s1") {
			t.Errorf("declares %v: the restarted agent did not load the session: %q", declares, got)
		}
		if declares && !strings.Contains(got, filepath.Base(more)) {
			t.Errorf("the restart did not carry the new folder: %q", got)
		}
		if !declares && strings.Contains(got, filepath.Base(lib)) {
			t.Errorf("an agent that does not declare them was given folders: %q", got)
		}
		cancel()
		e.Close()
	}
}
