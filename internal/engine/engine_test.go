package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

func openTest(t *testing.T, dir string) *Engine {
	t.Helper()
	e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: t.TempDir(), Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// demoSession creates a session on the scripted demo provider in a fresh
// project folder.
func demoSession(t *testing.T, e *Engine, title, mode string) (session.Session, string) {
	t.Helper()
	root := t.TempDir()
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{Title: title, ProjectRoot: root, ProviderID: DemoProviderID, Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	return ses, root
}

func next(t *testing.T, ch <-chan event.Event) event.Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(testWait):
		t.Fatal("no event published")
		return event.Event{}
	}
}

// M0 definition of done: an event appended through the engine lands in the
// session's JSONL file and reaches subscribers.
func TestAppendedEventIsPersistedThenPublished(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	ch, cancel := e.Subscribe()
	defer cancel()

	ses, _ := demoSession(t, e, "  demo  ", "")
	// A new built-in session records its status and advertises /compact.
	if ses.Title != "demo" || ses.LastSeq != 2 || ses.Model != "scripted" || ses.Mode != "ask" {
		t.Errorf("session = %+v", ses)
	}
	if ev := next(t, ch); ev.Type != event.SessionStatus || ev.Seq != 1 {
		t.Errorf("first event = %+v, want session_status seq 1", ev)
	}
	if ev := next(t, ch); ev.Type != event.AvailableCommandsUpdate || ev.Seq != 2 {
		t.Errorf("second event = %+v, want available_commands_update seq 2", ev)
	}

	ev, err := e.AppendEvent(ctx, AppendEventRequest{
		SessionID: ses.ID,
		Type:      event.UserMessageChunk,
		Data:      json.RawMessage(`{"content":{"type":"text","text":"hello"}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := next(t, ch); got.Seq != ev.Seq || got.Type != event.UserMessageChunk {
		t.Errorf("published %+v, want %+v", got, ev)
	}

	b, err := os.ReadFile(filepath.Join(dir, "sessions", ses.ID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[2], `"text":"hello"`) {
		t.Errorf("transcript = %q", b)
	}
	e.Close()

	// Replay after a restart returns the same events.
	e = openTest(t, dir)
	defer e.Close()
	evs, err := e.Events(ctx, ses.ID, 0, 0)
	if err != nil || len(evs) != 3 {
		t.Fatalf("Events after reopen = %v, %v", evs, err)
	}
	list, _ := e.ListSessions(ctx)
	if len(list) != 1 || list[0].ID != ses.ID || list[0].LastSeq != 3 {
		t.Errorf("ListSessions after reopen = %+v", list)
	}
}

func TestDefaultTitle(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "", "bypass")
	if ses.Title != "New session" {
		t.Errorf("title = %q", ses.Title)
	}
	if ses.Mode != "ask" {
		t.Errorf("a new session started in %s mode; bypass must never be the initial mode", ses.Mode)
	}
	if _, err := e.CreateSession(context.Background(), CreateSessionRequest{ProviderID: DemoProviderID}); err == nil {
		t.Error("session without a project folder accepted")
	}
}

func TestAppendErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if _, err := e.AppendEvent(ctx, AppendEventRequest{Type: event.Notice}); err == nil {
		t.Error("missing session ID accepted")
	}
	if _, err := e.AppendEvent(ctx, AppendEventRequest{SessionID: "ses_nope", Type: event.Notice}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: err = %v", err)
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	_, cancel := e.bus.subscribe(1) // never read
	defer cancel()
	ses, _ := demoSession(t, e, "", "")
	done := make(chan struct{})
	go func() {
		for range 100 {
			e.AppendEvent(ctx, AppendEventRequest{SessionID: ses.ID, Type: event.Notice})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("append blocked on a slow subscriber")
	}
}

func TestConfigIssuesDoNotFailOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("ui: [broken\n"), 0o600)
	e := openTest(t, dir)
	defer e.Close()
	if len(e.ConfigIssues()) != 1 {
		t.Errorf("ConfigIssues = %v", e.ConfigIssues())
	}
}

func TestCloseEndsSubscriptions(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	ch, cancel := e.Subscribe()
	e.Close()
	if _, ok := <-ch; ok {
		t.Error("channel still open after Close")
	}
	cancel() // must not panic
}

// testWait is how long a helper waits for what a test expects to happen. It is no
// budget: what happens ends the wait at once, and the tests run in parallel, on CI's
// Windows runner too, where 10 s was once not enough for a turn.
const testWait = time.Minute

// waitFor reads events until one matches or the deadline passes.
func waitFor(t *testing.T, ch <-chan event.Event, match func(event.Event) bool) event.Event {
	t.Helper()
	deadline := time.After(testWait)
	for {
		select {
		case ev := <-ch:
			if match(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("timed out waiting for an event")
		}
	}
}

func TestPromptRunsTheAgentLoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	ses, root := demoSession(t, e, "demo", "ask")

	if _, err := e.Prompt(ctx, ses.ID, "go"); err != nil {
		t.Fatal(err)
	}
	// Ask mode: the write asks first.
	req := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	var pr struct{ RequestID, Tool string }
	json.Unmarshal(req.Data, &pr)
	if pr.Tool != "write_file" || len(e.PendingPermissions()) != 1 {
		t.Fatalf("first request = %+v, pending = %v", pr, e.PendingPermissions())
	}
	if err := e.Decide(DecideRequest{RequestID: pr.RequestID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	req = waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	json.Unmarshal(req.Data, &pr)
	e.Decide(DecideRequest{RequestID: pr.RequestID, OptionID: "allow_once"})
	end := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded })
	if !strings.Contains(string(end.Data), "end_turn") {
		t.Errorf("turn ended with %s", end.Data)
	}
	if _, err := os.Stat(filepath.Join(root, "freeloop-demo.txt")); err != nil {
		t.Errorf("demo file missing: %v", err)
	}
	waitFor(t, ch, func(ev event.Event) bool {
		return ev.Type == event.SessionStatus && strings.Contains(string(ev.Data), "idle")
	})
	got, _ := e.store.GetSession(ctx, ses.ID)
	if got.Status != session.StatusIdle {
		t.Errorf("status = %s", got.Status)
	}
}

func TestCancelAndRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	ch, unsub := e.Subscribe()
	ses, _ := demoSession(t, e, "demo", "ask")
	e.Prompt(ctx, ses.ID, "go")
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	unsub()

	// Simulate a crash: the store closes with the turn still waiting.
	e.mu.Lock()
	e.runtimes = map[string]*runtime{}
	e.mu.Unlock()
	e.bus.close()
	e.store.Close()

	e = openTest(t, dir)
	defer e.Close()
	got, _ := e.store.GetSession(ctx, ses.ID)
	if got.Status != session.StatusIdle {
		t.Errorf("status after recovery = %s", got.Status)
	}
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	var types []string
	for _, ev := range evs[len(evs)-4:] {
		types = append(types, string(ev.Type))
	}
	// The request is cancelled, and its call, which never ran, ends failed.
	if strings.Join(types, ",") != "permission_decided,tool_call_update,turn_ended,session_status" {
		t.Errorf("recovery events = %v", types)
	}
}

// Serial: it times itself.
func TestPromptQueueAndCancel(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	ses, _ := demoSession(t, e, "demo", "ask")
	e.Prompt(ctx, ses.ID, "first")
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	res, err := e.Prompt(ctx, ses.ID, "second")
	if err != nil || !res.Queued {
		t.Fatalf("second prompt = %+v, %v", res, err)
	}
	start := time.Now()
	e.Cancel(ses.ID)
	end := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded })
	if !strings.Contains(string(end.Data), "cancelled") || time.Since(start) > time.Second {
		t.Errorf("cancel: %s after %v", end.Data, time.Since(start))
	}
	if !hasNotice(t, e, ses.ID, "You stopped the turn.") {
		t.Error("no notice says who stopped the turn")
	}
}

// GUI-004: cancel stops a turn within 1 s while a provider's HTTP stream is still
// sending, and the request to the provider ends with it.
// Serial: it times itself.
func TestCancelStopsAStreamingProvider(t *testing.T) {
	var once sync.Once
	gone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for {
			io.WriteString(w, `data: {"choices":[{"delta":{"content":"word "}}]}`+"\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				once.Do(func() { close(gone) })
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	p, err := e.SaveProvider(SaveProviderRequest{Name: "Streaming", Type: "openai_compat", Preset: "openai", BaseURL: srv.URL + "/v1", APIKey: "sk-test-0123456789"})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "stream", ProjectRoot: t.TempDir(), ProviderID: p.ID, Model: "gpt-5.5"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "write forever")
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.AgentMessageChunk && ev.SID == ses.ID })
	start := time.Now()
	e.Cancel(ses.ID)
	end := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded && ev.SID == ses.ID })
	if took := time.Since(start); !strings.Contains(string(end.Data), "cancelled") || took > time.Second {
		t.Errorf("cancel: %s after %s", end.Data, took)
	}
	select {
	case <-gone:
	case <-time.After(time.Second):
		t.Error("the request to the provider still runs")
	}
}

// Quitting stops a running turn and says so, since the agent reports it as
// any other cancel.
func TestQuitSaysWhyTheTurnStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e := openTest(t, dir)
	ch, unsub := e.Subscribe()
	ses, _ := demoSession(t, e, "demo", "ask")
	e.Prompt(ctx, ses.ID, "go")
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	unsub()
	e.Close()
	e = openTest(t, dir)
	defer e.Close()
	if !hasNotice(t, e, ses.ID, "Stopped because Freeloop quit.") {
		t.Error("no notice says the quit stopped the turn")
	}
}

func hasNotice(t *testing.T, e *Engine, sid, msg string) bool {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type == event.Notice && strings.Contains(string(ev.Data), msg) {
			return true
		}
	}
	return false
}

func TestProvidersKeepKeysInTheKeychain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mem := secrets.NewMemory()
	e, err := Open(Options{DataDir: dir, Secrets: mem, Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	info, err := e.SaveProvider(SaveProviderRequest{Name: "Anthropic", Type: "anthropic", APIKey: "sk-ant-test-0123456789", DefaultModel: "claude-opus-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "anthropic" || !info.HasKey {
		t.Errorf("info = %+v", info)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "providers.yaml"))
	if strings.Contains(string(b), "sk-ant-test") || !strings.Contains(string(b), "keychain://freeloop/providers/anthropic") {
		t.Errorf("providers.yaml = %s", b)
	}
	if v, _ := mem.Get(secrets.Ref{Service: "freeloop", Account: "providers/anthropic"}); !strings.Contains(v, "sk-ant-test-0123456789") {
		t.Errorf("keychain value = %q", v)
	}

	// A known key pasted into a session is redacted in the transcript.
	root := t.TempDir()
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: root, ProviderID: "anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	e.AppendEvent(context.Background(), AppendEventRequest{SessionID: ses.ID, Type: event.UserMessageChunk,
		Data: json.RawMessage(`{"content":{"type":"text","text":"key sk-ant-test-0123456789"}}`)})
	tb, _ := os.ReadFile(filepath.Join(dir, "sessions", ses.ID, "events.jsonl"))
	if strings.Contains(string(tb), "sk-ant-test") {
		t.Errorf("transcript holds the key: %s", tb)
	}

	if err := e.DeleteProvider("anthropic"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Get(secrets.Ref{Service: "freeloop", Account: "providers/anthropic"}); err == nil {
		t.Error("key left in the keychain after delete")
	}
}

func TestBypassNeedsOptIn(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "", "")
	if err := e.SetMode(context.Background(), ses.ID, "bypass"); err == nil {
		t.Error("bypass allowed without opt-in")
	}
	if err := e.SetMode(context.Background(), ses.ID, "plan"); err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.GetSession(context.Background(), ses.ID)
	if got.Mode != "plan" {
		t.Errorf("mode = %s", got.Mode)
	}
}

// GUI-007: a mode changed during a turn holds from the next tool call: the
// first edit asks in ask mode, the user switches to accept-edits while it
// waits, and the next edit goes ahead without asking.
func TestAModeChangeHoldsFromTheNextToolCall(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	withScript(e, "s",
		scripted.Step{Calls: []scripted.Call{{Name: "write_file", Input: map[string]any{"path": "a.txt", "content": "a\n"}}}},
		scripted.Step{Calls: []scripted.Call{{Name: "write_file", Input: map[string]any{"path": "b.txt", "content": "b\n"}}}},
		scripted.Step{Text: "done"},
	)
	root := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "go")
	req := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	var pr struct{ RequestID string }
	json.Unmarshal(req.Data, &pr)
	if err := e.SetMode(ctx, ses.ID, "accept_edits"); err != nil {
		t.Fatal(err)
	}
	if err := e.Decide(DecideRequest{RequestID: pr.RequestID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, ses.ID)

	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	var asked int
	var actors []permission.Actor
	for _, ev := range evs {
		switch ev.Type {
		case event.PermissionRequested:
			asked++
		case event.PermissionDecided:
			var d permission.Decision
			json.Unmarshal(ev.Data, &d)
			actors = append(actors, d.Actor)
		}
	}
	if asked != 1 || !slices.Equal(actors, []permission.Actor{permission.ActorUser, permission.ActorMode}) {
		t.Errorf("asked %d times, decided by %v", asked, actors)
	}
	if b, err := os.ReadFile(filepath.Join(root, "b.txt")); err != nil || string(b) != "b\n" {
		t.Errorf("the second edit: %q, %v", b, err)
	}
	if got, _ := e.store.GetSession(ctx, ses.ID); got.Mode != "accept_edits" {
		t.Errorf("the session's mode = %s", got.Mode)
	}
}

// SEC-007: every file change in the transcript leads back to the call that made it
// and to how that call was approved, each with its time: by the user, by a rule
// (named), by the mode, and a shell command's by the user.
func TestEachFileChangeShowsItsCallAndApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	write := func(name string) scripted.Step {
		return scripted.Step{Calls: []scripted.Call{{Name: "write_file", Input: map[string]any{"path": name, "content": name + "\n"}}}}
	}
	withScript(e, "s", write("asked.txt"), write("ruled.txt"), write("moded.txt"),
		scripted.Step{Calls: []scripted.Call{{Name: "shell", Input: map[string]any{"command": "echo x > shelled.txt"}}}},
		scripted.Step{Text: "done"},
	)
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: "write_file", Path: "./ruled.txt"}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "go")
	// The first edit asks; the user allows it and switches to accept-edits, where the
	// shell call still asks.
	for i := range 2 {
		req := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
		var pr struct{ RequestID string }
		json.Unmarshal(req.Data, &pr)
		if i == 0 {
			e.SetMode(ctx, ses.ID, "accept_edits")
		}
		if err := e.Decide(DecideRequest{RequestID: pr.RequestID, OptionID: "allow_once"}); err != nil {
			t.Fatal(err)
		}
	}
	waitIdle(t, e, ch, ses.ID)

	evs, err := e.Events(ctx, ses.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	type call struct {
		tool, input string
		at          time.Time
	}
	calls := map[string]call{}
	decisions := map[string]permission.Decision{}
	decidedAt := map[string]time.Time{}
	changed := map[string]string{} // file name -> the call that changed it
	modeChanged := false
	for _, ev := range evs {
		if ev.TS.IsZero() {
			t.Errorf("event %d (%s) has no time", ev.Seq, ev.Type)
		}
		var d struct {
			ToolCallID string `json:"toolCallId"`
			Tool       string `json:"tool"`
			Status     string `json:"status"`
			RawInput   json.RawMessage
			Content    []struct{ Type, Path string }
		}
		json.Unmarshal(ev.Data, &d)
		switch ev.Type {
		case event.ToolCall:
			calls[d.ToolCallID] = call{d.Tool, string(d.RawInput), ev.TS}
		case event.PermissionDecided:
			var dec permission.Decision
			json.Unmarshal(ev.Data, &dec)
			decisions[dec.ToolCallID], decidedAt[dec.ToolCallID] = dec, ev.TS
		case event.ToolCallUpdate:
			for _, c := range d.Content {
				if c.Type == "diff" && d.Status == "completed" {
					changed[filepath.Base(c.Path)] = d.ToolCallID
				}
			}
		case event.CurrentModeUpdate:
			modeChanged = strings.Contains(string(ev.Data), "accept_edits")
		}
	}
	if !modeChanged {
		t.Error("the mode change is not in the transcript")
	}
	for name, want := range map[string]permission.Actor{"asked.txt": permission.ActorUser, "ruled.txt": permission.ActorRule, "moded.txt": permission.ActorMode} {
		id, ok := changed[name]
		c, d := calls[id], decisions[id]
		switch {
		case !ok:
			t.Errorf("%s: no change in the transcript", name)
		case c.tool != "write_file" || !strings.Contains(c.input, name) || c.at.IsZero():
			t.Errorf("%s: made by %+v", name, c)
		case d.Outcome != permission.Allowed || d.Actor != want || decidedAt[id].IsZero():
			t.Errorf("%s: approved %+v, want by %s", name, d, want)
		case want == permission.ActorRule && (d.Rule == nil || d.Rule.Path != "./ruled.txt"):
			t.Errorf("%s: the rule is not named: %+v", name, d.Rule)
		}
	}
	var shellID string
	for id, c := range calls {
		if c.tool == "shell" && strings.Contains(c.input, "shelled.txt") {
			shellID = id
		}
	}
	if d := decisions[shellID]; shellID == "" || d.Outcome != permission.Allowed || d.Actor != permission.ActorUser {
		t.Errorf("the shell command's call %q was approved %+v", shellID, d)
	}
	if _, err := os.Stat(filepath.Join(root, "shelled.txt")); err != nil {
		t.Error(err)
	}
}

// Review finding: a prompt that fetched its runtime just before
// stopRuntime removed it started a turn on the stopped runtime, which
// nothing could cancel. It now fails and asks the user to send it again.
func TestPromptRacingAStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, _ := demoSession(t, e, "", "ask") // the default title makes enqueue emit
	r, err := e.runtimeFor(ctx, ses.ID)
	if err != nil {
		t.Fatal(err)
	}
	b := e.streamFor(ses.ID)
	b.mu.Lock() // enqueue blocks in emit after runtimeFor, before r.mu
	errc := make(chan error, 1)
	go func() {
		_, err := e.Prompt(ctx, ses.ID, "hello")
		errc <- err
	}()
	time.Sleep(100 * time.Millisecond)
	e.stopRuntime(ses.ID)
	b.mu.Unlock()
	// Either the prompt reached the stopped runtime and was refused, or,
	// on a slow machine, it fetched a new one after the stop; never does a
	// turn run on the stopped runtime.
	err = <-errc
	r.mu.Lock()
	busy := r.busy
	r.mu.Unlock()
	if busy {
		t.Error("a turn started on the stopped runtime")
	}
	if err != nil && !errors.Is(err, errStopped) {
		t.Errorf("prompt during a stop = %v", err)
	}
	if err == nil {
		e.mu.Lock()
		now := e.runtimes[ses.ID]
		e.mu.Unlock()
		if now == nil || now == r {
			t.Error("the prompt ran without a live runtime")
		}
	}
}

// GUI-004: a message sent while a turn runs waits, and goes out as the next turn once
// that one ends, without the user sending it again.
func TestAQueuedMessageGoesOutWhenTheTurnEnds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	withScript(e, "s",
		scripted.Step{Calls: []scripted.Call{{Name: "write_file", Input: map[string]any{"path": "a.txt", "content": "a\n"}}}},
		scripted.Step{Text: "first done"},
		scripted.Step{Text: "second done"},
	)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "s", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "first")
	req := waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.PermissionRequested })
	if res, err := e.Prompt(ctx, ses.ID, "second"); err != nil || !res.Queued {
		t.Fatalf("second prompt = %+v, %v", res, err)
	}
	_ = req
	// Every write is allowed; the script starts over each turn, so the second asks too.
	stop := make(chan struct{})
	defer close(stop)
	approveAll(e, stop)
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded })
	waitFor(t, ch, func(ev event.Event) bool { return ev.Type == event.TurnEnded })
	evs, _ := e.Events(ctx, ses.ID, 0, 0)
	var order []string
	for _, ev := range evs {
		switch ev.Type {
		case event.TurnEnded:
			order = append(order, "end")
		case event.UserMessageChunk:
			var d event.MessageChunk
			json.Unmarshal(ev.Data, &d)
			order = append(order, d.Content.Text)
		}
	}
	if got := strings.Join(order, " | "); got != "first | end | second | end" {
		t.Errorf("the turns went %s", got)
	}
}
