package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/mcp"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// panicking is a harness session with a bug in it.
type panicking struct{}

func (panicking) Prompt(context.Context, harness.Prompt) (harness.StopReason, error) {
	panic("a bug")
}
func (panicking) Mode() permission.Mode   { return permission.ModeAsk }
func (panicking) SetMode(permission.Mode) {}
func (panicking) Close() error            { return nil }

// A bug in one turn must not take down the app and every other session.
func TestAPanicEndsOnlyItsTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "s", "ask")
	err := e.promptSafely(&runtime{sid: ses.ID, hs: panicking{}}, ctx, harness.Prompt{Text: "go"})
	if err == nil {
		t.Fatal("no error from a panic")
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	types := []event.Type{}
	for _, ev := range evs {
		types = append(types, ev.Type)
	}
	for _, want := range []event.Type{event.Error, event.TurnEnded, event.SessionStatus} {
		if !slices.Contains(types, want) {
			t.Errorf("no %s: %v", want, types)
		}
	}
	if got, _ := e.GetSession(ctx, ses.ID); got.Status != "error" {
		t.Errorf("status %s", got.Status)
	}
}

// NFR-REL-002: a crashed agent does not leave its session unusable.
func TestAnExternalAgentIsStartedAgainAfterItExits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e, ses := referenceAgentSession(t, dir)
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	e.Prompt(ctx, ses.ID, "one")
	stopEarlyIn(t, e, ch, ses.ID)
	e.mu.Lock()
	first := e.runtimes[ses.ID]
	e.mu.Unlock()
	if first == nil {
		t.Fatal("no runtime")
	}
	// The agent's process is gone.
	first.hs.Close()
	if _, err := e.Prompt(ctx, ses.ID, "two"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		evs, _ := e.Events(ctx, ses.ID, 0, 0)
		if slices.ContainsFunc(evs, func(ev event.Event) bool {
			return ev.Type == event.Notice && strings.Contains(string(ev.Data), "starts it again")
		}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no word that the agent stopped")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for time.Now().Before(deadline) {
		e.mu.Lock()
		_, still := e.runtimes[ses.ID]
		e.mu.Unlock()
		if !still {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := e.Prompt(ctx, ses.ID, "three"); err != nil {
		t.Fatalf("the next message: %v", err)
	}
	stopEarlyIn(t, e, ch, ses.ID)
	e.mu.Lock()
	again := e.runtimes[ses.ID]
	e.mu.Unlock()
	if again == nil || again == first {
		t.Error("the agent was not started again")
	}
}

// stopEarlyIn answers what a turn asks until it ends.
func stopEarlyIn(t *testing.T, e *Engine, ch <-chan event.Event, sid string) {
	t.Helper()
	stop := make(chan struct{})
	defer close(stop)
	approveAll(e, stop)
	waitIdle(t, e, ch, sid)
}

// A session keeps what a rebuilt index needs beside its transcript.
func TestASessionRecordsItsSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e := openTest(t, dir)
	defer e.Close()
	ses, _ := demoSession(t, e, "Named", "ask")
	b, err := os.ReadFile(filepath.Join(dir, "sessions", ses.ID, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ HarnessID, ProjectRoot string }
	if json.Unmarshal(b, &got); got.ProjectRoot != ses.ProjectRoot || got.HarnessID == "" {
		t.Errorf("record: %s", b)
	}
}

// referenceAgentSession is a session on the reference ACP agent.
func referenceAgentSession(t *testing.T, dir string, preset ...string) (*Engine, session.Session) {
	t.Helper()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
		[]byte(strings.Join(append(preset, "name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), "\n")), 0o600)
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello"), 0o644)
	e := openTest(t, dir)
	approvePending(t, e)
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: root, ProfileID: "ref", Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}
	return e, ses
}

// NFR-REL-002: an MCP server that crashes mid-call fails that call with the reason in
// the transcript, and nothing more: the turn ends as usual, the session takes its next
// message, another session runs untouched, and the server shows as failed with its
// last words.
func TestAnMCPServerCrashEndsOnlyItsCall(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	exe, _ := os.Executable()
	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{
		ID: "flaky", Name: "Flaky", Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "crash"}, Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApproveMCPServer(ctx, "flaky", info.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: "mcp__flaky__*"}); err != nil {
		t.Fatal(err)
	}
	withScript(e, "crashing", scripted.Step{Calls: []scripted.Call{{Name: "mcp__flaky__crash", Input: map[string]any{}}}}, scripted.Step{Text: "done"})
	withScript(e, "calm", scripted.Step{Text: "fine"})
	a, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "crashing", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "calm", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, a.ID, "go")
	waitIdle(t, e, ch, a.ID)

	ended := func(sid string) string {
		t.Helper()
		evs, _ := e.Events(ctx, sid, 0, 0)
		reason := ""
		for _, ev := range evs {
			if ev.Type == event.TurnEnded {
				var d event.TurnEndedData
				json.Unmarshal(ev.Data, &d)
				reason = d.StopReason
			}
		}
		return reason
	}
	evs, _ := e.Events(ctx, a.ID, 0, 0)
	if !slices.ContainsFunc(evs, func(ev event.Event) bool {
		return ev.Type == event.ToolCallUpdate && strings.Contains(string(ev.Data), `"failed"`)
	}) {
		t.Error("the crashed call is not shown as failed")
	}
	if r := ended(a.ID); r != "end_turn" {
		t.Errorf("the turn ended with %q", r)
	}
	if got, _ := e.GetSession(ctx, a.ID); got.Status != session.StatusIdle {
		t.Errorf("the session is %s", got.Status)
	}
	if st := e.mcp.Status("flaky"); st.State != mcp.Failed || !strings.Contains(st.Error, "fell over") {
		t.Errorf("the server's status = %+v", st)
	}

	e.Prompt(ctx, b.ID, "hi")
	waitIdle(t, e, ch, b.ID)
	if r := ended(b.ID); r != "end_turn" {
		t.Errorf("the other session's turn ended with %q", r)
	}
	n := len(evs)
	e.Prompt(ctx, a.ID, "again")
	waitIdle(t, e, ch, a.ID)
	if evs, _ = e.Events(ctx, a.ID, 0, 0); len(evs) <= n || ended(a.ID) != "end_turn" {
		t.Errorf("the next message: %d events, ended %q", len(evs)-n, ended(a.ID))
	}
}

// NFR-REL-002: a session's next message starts its crashed MCP server again while its
// agent runs on, so the server's tools are back for that turn, without the MCP page
// or another session's start.
func TestTheNextMessageStartsACrashedMCPServerAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	exe, _ := os.Executable()
	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{
		ID: "flaky", Name: "Flaky", Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "crash"}, Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApproveMCPServer(ctx, "flaky", info.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: "mcp__flaky__*"}); err != nil {
		t.Fatal(err)
	}
	// Each message runs the script from its start: the call, then the answer.
	p := scripted.New("crashing", scripted.Step{Calls: []scripted.Call{{Name: "mcp__flaky__crash", Input: map[string]any{}}}}, scripted.Step{Text: "done"})
	e.mu.Lock()
	e.providers.built["crashing"] = &configuredProvider{cfg: config.Provider{ID: "crashing", Name: "crashing", Type: "scripted"}, p: p}
	e.mu.Unlock()
	a, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "crashing", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, a.ID, "go")
	waitIdle(t, e, ch, a.ID)
	if st := e.mcp.Status("flaky"); st.State != mcp.Failed {
		t.Fatalf("after the crash the server is %s", st.State)
	}

	n := len(p.Requests())
	e.Prompt(ctx, a.ID, "again")
	waitIdle(t, e, ch, a.ID)
	reqs := p.Requests()
	if len(reqs) <= n || !slices.ContainsFunc(reqs[n].Tools, func(s provider.ToolSpec) bool { return s.Name == "mcp__flaky__crash" }) {
		t.Error("the next message was not offered the server's tool")
	}
	// Its call reached the server, which fell over again, rather than finding no tool.
	evs, _ := e.Events(ctx, a.ID, 0, 0)
	if strings.Contains(eventsText(evs), "is not available") {
		t.Error("the next message's call found no tool")
	}

	// A server the user stopped stays stopped.
	e.StopMCPServer("flaky")
	e.Prompt(ctx, a.ID, "once more")
	waitIdle(t, e, ch, a.ID)
	if st := e.mcp.Status("flaky"); st.State != mcp.Stopped {
		t.Errorf("a stopped server is %s after a message", st.State)
	}
}
