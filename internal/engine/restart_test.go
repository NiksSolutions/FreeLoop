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
	ctx := context.Background()
	e, ses, exe := loadingAgentSession(t, "accept_edits")
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, ses.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, ch, ses.ID)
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
	waitIdle(t, ch, ses.ID)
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
	waitIdle(t, ch, ses.ID)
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

// SES-026: the built-in agent looks its servers and skills up on every call, so there
// is nothing to restart.
func TestTheBuiltInAgentNeedsNoRestart(t *testing.T) {
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "Built-in", "ask")
	if err := e.RestartAgent(context.Background(), ses.ID); err == nil {
		t.Error("the built-in agent was restarted")
	}
}
