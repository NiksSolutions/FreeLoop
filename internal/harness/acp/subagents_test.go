package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// transcripts are those of a session, "ses", and of its agent's subagents, "for-" and the
// agent's ID, which it makes as the engine does. Each event is a line that a test can read.
type transcripts struct {
	mu    sync.Mutex
	lines map[string][]string
	names map[string][]string
	calls map[string]string
	// cards are the calls that stand for the subagents' runs, as their transcripts say.
	cards []event.CallRef
	// refuse is why no session can be made for a subagent.
	refuse error
}

func (tr *transcripts) Open(id, name string) (harness.OwnSubagent, error) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.refuse != nil {
		return nil, tr.refuse
	}
	if tr.names == nil {
		tr.names = map[string][]string{}
	}
	tr.names[id] = append(tr.names[id], name)
	return transcript{tr, "for-" + id}, nil
}

type transcript struct {
	tr *transcripts
	id string
}

func (t transcript) SessionID() string             { return t.id }
func (t transcript) Emit(typ event.Type, data any) { t.tr.emit(t.id, typ, data) }

func (tr *transcripts) emit(sid string, typ event.Type, data any) {
	b, _ := json.Marshal(data)
	var d struct {
		Status, StopReason, Message, Title, Via, Outcome, ToolCallID string
		Content                                                      json.RawMessage
		Subagent                                                     *permission.Subagent
		Silent                                                       bool
	}
	json.Unmarshal(b, &d)
	type part struct {
		Type, Text, URI string
		Content         *struct{ Type, Text, URI string }
	}
	var text part
	var parts []part
	if json.Unmarshal(d.Content, &text) != nil {
		json.Unmarshal(d.Content, &parts)
	}
	by := ""
	if d.Subagent != nil {
		by = fmt.Sprintf(" by %s in %s", d.Subagent.Name, d.Subagent.SessionID)
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.lines == nil {
		tr.lines, tr.calls = map[string][]string{}, map[string]string{}
	}
	call := sid + d.ToolCallID
	line := string(typ)
	switch typ {
	case event.TurnStarted:
		line = "turn started"
		if s, ok := data.(event.TurnStartedData); ok && s.Own {
			line = "turn started by the agent"
		} else if ok {
			tr.cards = append(tr.cards, *s.Card)
		}
	case event.TurnEnded:
		line = "turn ended " + d.StopReason
		if d.Silent {
			line += ", no news"
		}
	case event.SessionStatus:
		line = "is " + d.Status
	case event.UserMessageChunk:
		if line = "told by " + d.Via + ": " + text.Text; d.Via == "" {
			line = "the user's message"
		}
	case event.AgentMessageChunk:
		if strings.HasPrefix(text.Text, "mcp: ") {
			return
		}
		line = "says " + text.Text
	case event.Error, event.Notice:
		line += " " + d.Message
	case event.ToolCall, event.ToolCallUpdate:
		if d.Title != "" {
			tr.calls[call] = d.Title
		}
		line = "call " + tr.calls[call]
		if d.Status != "" {
			line += " " + d.Status
		}
		for _, p := range parts {
			if p.Content != nil && p.Content.Type == "resource_link" {
				line += " -> " + strings.TrimPrefix(p.Content.URI, "freeloop://session/")
			} else if p.Content != nil {
				line += " | " + p.Content.Text
			}
		}
	case event.PermissionRequested:
		line = "asks " + d.Title + by
	case event.PermissionDecided:
		line = "answer " + d.Outcome + by
	case event.UsageUpdate:
		var u event.UsageData
		if json.Unmarshal(b, &u); u.ContextTokens == 0 {
			return // the turn's, at its end
		}
	}
	tr.lines[sid] = append(tr.lines[sid], line)
}

func (tr *transcripts) of(sid string) []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Clone(tr.lines[sid])
}

// has waits until a transcript has a line that starts so.
func (tr *transcripts) has(t *testing.T, sid, line string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if slices.ContainsFunc(tr.of(sid), func(l string) bool { return strings.HasPrefix(l, line) }) {
			return
		}
	}
	t.Fatalf("%s has no %q:\n%s", sid, line, strings.Join(tr.of(sid), "\n"))
}

// is fails the test unless a transcript has these lines and no others.
func (tr *transcripts) is(t *testing.T, sid string, want ...string) {
	t.Helper()
	if got := tr.of(sid); !slices.Equal(got, want) {
		t.Errorf("%s has\n  %s\nwant\n  %s", sid, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// family is a session on the reference agent, and what comes of its subagents.
type family struct {
	*session
	*transcripts
	broker *permission.Broker
	root   string
	// starts is how the agent is started.
	starts config.HarnessPreset
}

// familyOf starts the reference agent in ask mode, with these variables and as change has it.
func familyOf(t *testing.T, env map[string]string, change func(*harness.Params, *family)) *family {
	t.Helper()
	home := t.TempDir()
	root := environment.Canonical(home) + "/repo"
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("notes"), 0o644)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	local, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	f := &family{transcripts: &transcripts{}, root: root}
	f.broker = permission.NewBroker(policy, f.emit)
	exe, _ := os.Executable()
	vars := map[string]string{acptest.EnvVar: "1"}
	for k, v := range env {
		vars[k] = v
	}
	f.starts = config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: vars,
		Skills: config.SkillsClaudePlugin, Modes: map[string]string{"ask": "default", "plan": "plan"}}
	p := harness.Params{SessionID: "ses", Env: local, Trusted: func() bool { return true }, Broker: f.broker, Mode: permission.ModeAsk, OwnSubagents: f.transcripts,
		Emit: func(typ event.Type, data any) { f.emit("ses", typ, data) }}
	if change != nil {
		change(&p, f)
	}
	s, err := Harness{Preset: f.starts}.NewSession(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f.session = s.(*session)
	return f
}

// asked waits for a request of the subagent that is called so, or with "" of the agent itself.
func (f *family) asked(t *testing.T, by string) permission.Request {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		for _, r := range f.broker.Pending() {
			if by == "" && r.Subagent == nil || r.Subagent != nil && r.Subagent.Name == by {
				return r
			}
		}
	}
	t.Fatalf("%q asks nothing", by)
	return permission.Request{}
}

// runs waits for a command the agent has the app run.
func (f *family) runs(t *testing.T, id sdk.TerminalId) *terminal {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if term, err := f.terminal(id); err == nil {
			return term
		}
	}
	t.Fatalf("%s was not started", id)
	return nil
}

// decides answers a request with one of its options.
func (f *family) decides(t *testing.T, r permission.Request, option string) {
	t.Helper()
	if err := f.broker.Decide(r.ID, option, "", ""); err != nil {
		t.Errorf("%s: %v", r.Title, err)
	}
}

// turn is a prompt that runs.
type turn struct {
	stop func()
	over chan struct{}
	why  harness.StopReason
	err  error
}

// sends has the agent take these steps.
func (f *family) sends(steps ...acptest.Step) *turn {
	ctx, cancel := context.WithCancel(context.Background())
	u := &turn{stop: cancel, over: make(chan struct{})}
	go func() {
		defer close(u.over)
		defer cancel() // as the engine does
		u.why, u.err = f.Prompt(ctx, harness.Prompt{Text: acptest.Script(steps...)})
	}()
	return u
}

// ends waits for the turn to end, and fails the test unless it ends so.
func (u *turn) ends(t *testing.T, why harness.StopReason) {
	t.Helper()
	select {
	case <-u.over:
	case <-time.After(15 * time.Second):
		t.Fatal("the turn did not end")
	}
	if u.why != why {
		t.Errorf("the turn ended %q (%v), want %q", u.why, u.err, why)
	}
}

// goesOn fails the test when the turn ends within a while.
func (u *turn) goesOn(t *testing.T, why string) {
	t.Helper()
	select {
	case <-u.over:
		t.Fatalf("the turn ended %q (%v) %s", u.why, u.err, why)
	case <-time.After(400 * time.Millisecond):
	}
}

// steps joins single steps and lists of them.
func steps(of ...any) []acptest.Step {
	var out []acptest.Step
	for _, s := range of {
		switch s := s.(type) {
		case acptest.Step:
			out = append(out, s)
		case []acptest.Step:
			out = append(out, s...)
		}
	}
	return out
}

var (
	works = acptest.Step{State: "running"}
	rests = acptest.Step{State: "idle"}
	// introduced is a subagent as Codex introduces it, which does not say yet that it works.
	introduced = acptest.Subagent("", "c1", map[string]any{"description": "Review it.", "capabilities": map[string]any{"cancel": map[string]any{}}})
)

const edits = "edit the notes" // what the reference agent does on any other prompt

// waitsToBegin sets how long a subagent that was introduced counts as about to begin.
func waitsToBegin(t *testing.T, d time.Duration) {
	old := beginWait
	beginWait = d
	t.Cleanup(func() { beginWait = old })
}

// HRN-025: a subagent the agent starts by itself is a session of its own, which shows what it
// was told, does and answers, in the order Claude Code sent it on 2026-12-28. The agent's own
// conversation has a card with the task, the answer and the way there. What the subagent asks
// is asked as the session's, in both, and names it.
func TestAnAgentsSubagentIsShown(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(works,
		acptest.Starts("", "c1", "Reviews the post", "Review post.md."),
		acptest.Step{On: "c1", Send: map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{map[string]any{"type": "select", "id": "model", "category": "model", "name": "Model",
			"currentValue": "small", "options": []any{map[string]any{"value": "small", "name": "Small"}}}}}},
		acptest.Tells("c1", "", "c1", "to-c1", "Review post.md."),
		acptest.Says("c1", "Let me look."),
		acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "requires_action"}}),
		acptest.Step{On: "c1", Do: edits},
		acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}}),
		acptest.Says("c1", "The post "), acptest.Says("c1", "is good."),
		acptest.Step{On: "c1", Send: map[string]any{"sessionUpdate": "usage_update", "used": 5, "size": 10}},
		acptest.Step{On: "c1", Send: map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": "not the user"}}},
		acptest.Step{On: "c1", Send: map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "plan"}},
		acptest.Step{On: "c1", Send: map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{}}},
		acptest.Ends("", "c1", "end_turn"),
		acptest.Tells("", "c1", "", "from-c1", "The post is good."),
		acptest.Says("", "It is good."), acptest.Step{Answer: "end_turn"}, rests)...)
	asked := f.asked(t, "Reviews the post")
	if asked.SessionID != "ses" || asked.Subagent.SessionID != "for-c1" {
		t.Errorf("asked as %q by %+v", asked.SessionID, asked.Subagent)
	}
	f.decides(t, asked, "yes")
	u.ends(t, harness.StopEndTurn)
	if b, _ := os.ReadFile(filepath.Join(f.root, "notes.txt")); string(b) != "notes edited" {
		t.Errorf("the file holds %q", b)
	}
	f.is(t, "ses", "turn started", "is running", "the user's message",
		"call Reviews the post in_progress -> for-c1", "call Reviews the post -> for-c1 | Review post.md.",
		"asks Edit notes.txt by Reviews the post in for-c1", "is waiting_permission", "is running", "answer allowed by Reviews the post in for-c1",
		"call Reviews the post completed -> for-c1 | The post is good.",
		"says It is good.", "turn ended end_turn", "is idle")
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review post.md.", "config_option_update", "says Let me look.",
		"call Edit notes.txt", "asks Edit notes.txt by Reviews the post in for-c1", "is waiting_permission", "is running", "answer allowed by Reviews the post in for-c1",
		"call Edit notes.txt completed", "says The post ", "says is good.", "turn ended end_turn", "is idle")
	if f.Mode() != permission.ModeAsk || len(f.Options()) > 0 {
		t.Errorf("a subagent's mode or settings became the session's: %s, %+v", f.Mode(), f.Options())
	}
}

// Two of the agent's conversations may give a call the same ID. A question that does not say
// its tool is judged by what the one that asks said of it (SEC-002).
func TestASubagentsCallsAreItsOwn(t *testing.T) {
	s, broker, _ := agentRequests(t, permission.ModeBypass, []permission.Rule{denying("mcp__github__delete_*", "", "")})
	s.preset.MCPTitle = "_"
	s.p.MCPServers = []harness.MCPServerSpec{{Name: "github"}}
	guard := &guards{}
	broker.SetHooks(guard)
	sub := &subagent{id: "c1", in: &s.conversation, own: transcript{&transcripts{}, "for-c1"}}
	sub.sub = sub
	s.id, s.children = "s1", map[sdk.SessionId]*subagent{"c1": sub}
	for on, title := range map[sdk.SessionId]string{"s1": "github_list_issues", "c1": "github_delete_issue"} {
		s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: on, Update: sdk.StartToolCall("call_1", title, sdk.WithStartKind(sdk.ToolKindOther))})
	}
	for on, want := range map[sdk.SessionId]string{"s1": "ok", "c1": "no"} {
		res, err := s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{SessionId: on, ToolCall: sdk.ToolCallUpdate{ToolCallId: "call_1"}, Options: allowOrNot})
		if err != nil || res.Outcome.Selected == nil || string(res.Outcome.Selected.OptionId) != want {
			t.Errorf("%s was answered %+v (%v), want %s", on, res.Outcome, err, want)
		}
	}
}

// A turn goes on while a subagent in the background does, though the agent answered the
// prompt, and until the agent has taken up what it answered, which Claude Code says.
func TestATurnLastsUntilItsSubagentsAreDone(t *testing.T) {
	t.Run("and the agent rests", func(t *testing.T) {
		f := familyOf(t, nil, nil)
		u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Says("", "It is at work."), acptest.Step{Answer: "end_turn"},
			acptest.Step{Stopped: true, On: "c1"}, // the test says when, by this
			acptest.Says("c1", "Good."), acptest.Ends("", "c1", "end_turn"),
			acptest.Step{After: 300}, acptest.Says("", "It says good."), rests)...)
		f.has(t, "ses", "says It is at work.")
		u.goesOn(t, "while a subagent worked")
		f.conn.Cancel(context.Background(), sdk.CancelNotification{SessionId: "c1"})
		u.ends(t, harness.StopEndTurn)
		if got := f.of("ses"); !slices.Equal(got[len(got)-3:], []string{"says It says good.", "turn ended end_turn", "is idle"}) {
			t.Errorf("the turn ended with %q", got[len(got)-3:])
		}
	})
	t.Run("of an agent that does not say it rests", func(t *testing.T) {
		f := familyOf(t, nil, nil)
		u := f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Answer: "end_turn"},
			acptest.Step{Stopped: true, On: "c1"}, acptest.Ends("", "c1", "end_turn"))...)
		f.has(t, "for-c1", "told by agent")
		u.goesOn(t, "while a subagent worked")
		f.conn.Cancel(context.Background(), sdk.CancelNotification{SessionId: "c1"})
		u.ends(t, harness.StopEndTurn)
	})
	t.Run("whose word does not come", func(t *testing.T) {
		old := quietWait
		quietWait = 500 * time.Millisecond
		defer func() { quietWait = old }()
		f := familyOf(t, nil, nil)
		u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Ends("", "c1", "end_turn"), acptest.Step{Answer: "end_turn"})...)
		f.has(t, "for-c1", "turn ended")
		u.goesOn(t, "before the agent rested")
		u.ends(t, harness.StopEndTurn)
	})
	// Codex says that there is one before it says that the one works, and may have answered by
	// then (found 2026-12-29).
	t.Run("one of which has yet to begin", func(t *testing.T) {
		waitsToBegin(t, time.Minute)
		f := familyOf(t, nil, nil)
		wait, open := acptest.Gate()
		defer open()
		u := f.sends(steps(introduced, acptest.Says("", "It is at work."), acptest.Step{Answer: "end_turn"}, wait,
			acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}}), acptest.Says("c1", "Good."), acptest.Ends("", "c1", "end_turn"))...)
		f.has(t, "ses", "says It is at work.")
		u.goesOn(t, "before a subagent began")
		open()
		u.ends(t, harness.StopEndTurn)
		if got := f.of("ses"); !slices.Equal(got[len(got)-3:], []string{"call Review it. completed -> for-c1 | Good.", "turn ended end_turn", "is idle"}) {
			t.Errorf("the turn ended with %q", got[len(got)-3:])
		}
	})
	t.Run("one of which never begins", func(t *testing.T) {
		f := familyOf(t, nil, nil)
		waitsToBegin(t, time.Hour) // the agent says so
		f.sends(introduced, acptest.Step{Answer: "end_turn"}, acptest.Step{After: 100}, acptest.Ends("", "c1", "cancelled")).ends(t, harness.StopEndTurn)
		f = familyOf(t, nil, nil)
		waitsToBegin(t, 200*time.Millisecond) // it does not
		f.sends(introduced, acptest.Step{Answer: "end_turn"}).ends(t, harness.StopEndTurn)
	})
	// The card is done before the turn is, however long saving that takes (found 2026-12-29).
	t.Run("and shown as done", func(t *testing.T) {
		f := familyOf(t, nil, func(p *harness.Params, _ *family) {
			emit := p.Emit
			p.Emit = func(typ event.Type, data any) {
				if typ == event.ToolCallUpdate {
					time.Sleep(3 * holdLook)
				}
				emit(typ, data)
			}
		})
		f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Answer: "end_turn"}, acptest.Ends("", "c1", "end_turn"))...).ends(t, harness.StopEndTurn)
		if got := f.of("ses"); !slices.Equal(got[len(got)-3:], []string{"call Reviews completed -> for-c1", "turn ended end_turn", "is idle"}) {
			t.Errorf("the turn ended with %q", got[len(got)-3:])
		}
	})
	t.Run("none of which there was", func(t *testing.T) {
		f := familyOf(t, nil, nil)
		start := time.Now()
		u := f.sends(works, acptest.Says("", "Hello."), acptest.Step{Answer: "end_turn"}, acptest.Step{After: 5000}, rests)
		u.ends(t, harness.StopEndTurn)
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("a turn without subagents took %s", took)
		}
	})
	t.Run("after an error", func(t *testing.T) {
		f := familyOf(t, nil, nil)
		f.sends(steps(acptest.Step{Answer: "end_turn"}, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Stopped: true, On: "c1"}, acptest.Ends("", "c1", "end_turn"))...)
		f.has(t, "for-c1", "told by agent")
		// The subagent of the first turn works on as the second fails.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		u := &turn{over: make(chan struct{})}
		go func() {
			defer close(u.over)
			u.why, u.err = f.Prompt(ctx, harness.Prompt{Text: `FAIL {"code":-32603,"message":"Out of luck"}`})
		}()
		f.has(t, "ses", "error ")
		u.goesOn(t, "while a subagent worked")
		f.conn.Cancel(context.Background(), sdk.CancelNotification{SessionId: "c1"})
		u.ends(t, harness.StopError)
		if n := len(slices.DeleteFunc(f.of("ses"), func(l string) bool { return !strings.HasPrefix(l, "error ") })); n != 1 {
			t.Errorf("the error is there %d times", n)
		}
	})
}

// A message is not kept waiting until subagents are done: the agent gets it while they work
// on, and the turn it makes lasts until they are.
func TestAMessageDoesNotWaitForSubagents(t *testing.T) {
	var waits sync.Map
	f := familyOf(t, nil, func(p *harness.Params, _ *family) {
		p.MessageWaits = func() bool { _, ok := waits.Load("message"); return ok }
	})
	first := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Answer: "end_turn"},
		acptest.Step{On: "c1", Do: edits}, acptest.Says("c1", "Good."), acptest.Ends("", "c1", "end_turn"), acptest.Step{After: 100}, acptest.Says("", "It says good."), rests)...)
	asked := f.asked(t, "Reviews")
	first.goesOn(t, "while a subagent worked and nothing waited")
	waits.Store("message", true)
	first.ends(t, harness.StopEndTurn)
	waits.Delete("message")
	if got := f.of("ses"); got[len(got)-1] != "is waiting_permission" {
		t.Errorf("with the subagent's question open the session %s", got[len(got)-1])
	}
	second := f.sends(acptest.Says("", "Your second question is answered."))
	f.has(t, "ses", "says Your second")
	second.goesOn(t, "while the first one's subagent worked")
	f.decides(t, asked, "yes")
	second.ends(t, harness.StopEndTurn)
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "call Edit notes.txt", "asks Edit notes.txt by Reviews in for-c1", "is waiting_permission",
		"is running", "answer allowed by Reviews in for-c1", "call Edit notes.txt completed", "says Good.", "turn ended end_turn", "is idle")
	if got := f.of("ses"); got[len(got)-3] != "says It says good." {
		t.Errorf("the second turn ended with %q", got[len(got)-3:])
	}
}

// Stop stops the subagents too, in the background or not, what they ask and the commands they
// started. Claude Code tells its model of each one that was stopped, so the agent itself is
// told again until it rests (tried on 2026-12-28).
func TestStopStopsSubagents(t *testing.T) {
	for _, answered := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered %t", answered), func(t *testing.T) {
			f := familyOf(t, nil, nil)
			answer := func(at bool) acptest.Step {
				if at == answered {
					return acptest.Step{Answer: map[bool]string{true: "end_turn", false: "cancelled"}[answered]}
				}
				return acptest.Step{After: 1}
			}
			u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Starts("", "c2", "Checks", "Check it."),
				acptest.Step{Beside: steps(acptest.Step{On: "c1", Do: edits}, acptest.Step{Stopped: true, On: "c1"}, acptest.Ends("", "c1", "cancelled"))},
				acptest.Step{Beside: steps(acptest.Step{On: "c2", Do: "BG sleep 60"})},
				answer(true),
				acptest.Step{Stopped: true}, answer(false),
				acptest.Step{Stopped: true, On: "c2"}, acptest.Ends("", "c2", "cancelled"),
				acptest.Says("", "Both were stopped."), acptest.Step{Stopped: true}, rests)...)
			f.asked(t, "Reviews")
			f.decides(t, f.asked(t, "Checks"), "allow_once")
			f.has(t, "for-c2", "says started")
			at := time.Now()
			u.stop()
			u.ends(t, harness.StopCancelled)
			if took := time.Since(at); took > 2500*time.Millisecond {
				t.Errorf("the turn took %s to end after Stop", took)
			}
			if left := f.broker.Pending(); len(left) > 0 {
				t.Errorf("%q is asked for after Stop", left[0].Title)
			}
			for _, id := range []string{"for-c1", "for-c2"} {
				if got := f.of(id); !slices.Equal(got[len(got)-2:], []string{"turn ended cancelled", "is idle"}) {
					t.Errorf("%s ends with %q", id, got)
				}
			}
			select {
			case <-f.runs(t, "term-1").done:
			case <-time.After(3 * time.Second):
				t.Error("the subagent's command runs on")
			}
			if got := f.of("ses"); !slices.Equal(got[len(got)-2:], []string{"turn ended cancelled", "is idle"}) {
				t.Errorf("the session ends with %q", got[len(got)-2:])
			}
		})
	}
}

// One that begins only after Stop is stopped too, and does not work on under a turn that is over.
func TestStopStopsASubagentThatHasYetToBegin(t *testing.T) {
	waitsToBegin(t, time.Minute)
	f := familyOf(t, nil, nil)
	u := f.sends(steps(introduced, acptest.Says("", "It is at work."), acptest.Step{Stopped: true}, acptest.Step{Answer: "cancelled"}, acptest.Step{After: 200},
		acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}}), acptest.Step{Stopped: true, On: "c1"}, acptest.Ends("", "c1", "cancelled"))...)
	f.has(t, "ses", "says It is at work.")
	u.stop()
	u.ends(t, harness.StopCancelled)
	f.is(t, "for-c1", "turn started", "is running", "turn ended cancelled", "is idle")
	if got := f.of("ses"); !slices.Equal(got[len(got)-3:], []string{"call Review it. failed -> for-c1", "turn ended cancelled", "is idle"}) {
		t.Errorf("the session ends with %q", got)
	}
}

// Codex ends the call a subagent is stopped in before it says that the subagent rests, as in the
// test above, and Claude Code after (tried on 2026-12-29). That closes the call all the same, and
// the subagent stays at rest.
func TestAStoppedSubagentsCallEndsAfterIt(t *testing.T) {
	f := familyOf(t, nil, nil)
	call := func(update, status string) acptest.Step {
		return acptest.Step{On: "c1", Send: map[string]any{"sessionUpdate": update, "toolCallId": "t1", "title": "sleep 60", "status": status}}
	}
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), call("tool_call", "in_progress"), acptest.Step{Stopped: true, On: "c1"},
		acptest.Ends("", "c1", "cancelled"), call("tool_call_update", "failed"), acptest.Step{Answer: "cancelled"}, rests)...)
	f.has(t, "for-c1", "call sleep 60 in_progress")
	u.stop()
	u.ends(t, harness.StopCancelled)
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "call sleep 60 in_progress", "turn ended cancelled", "is idle", "call sleep 60 failed")
	if got := f.of("ses"); !slices.Equal(got[len(got)-3:], []string{"call Reviews failed -> for-c1", "turn ended cancelled", "is idle"}) {
		t.Errorf("the session ends with %q", got)
	}
}

// One that cannot be stopped by itself is not told to, and the turn waits for it a while.
func TestStopWaitsForASubagentThatCannotBeStopped(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."),
		acptest.Subagent("", "c1", map[string]any{"title": "Reviews on", "capabilities": map[string]any{"cancel": nil}}),
		acptest.Step{Answer: "end_turn"}, acptest.Step{Stopped: true}, acptest.Step{After: 600}, acptest.Step{Do: "CANCELS"}, acptest.Ends("", "c1", "end_turn"))...)
	f.has(t, "ses", "call Reviews on")
	if err := f.StopSubagent("c1"); err == nil || !strings.Contains(err.Error(), "stop the session it works for") {
		t.Errorf("stopping it alone says %v", err)
	}
	u.stop()
	u.ends(t, harness.StopCancelled)
	if got := f.of("ses"); !slices.Contains(got, "says told to stop: s1") {
		t.Errorf("not only the agent was told to stop: %q", got)
	}

	// An agent whose subagent does not end is ended itself.
	old := cancelWait
	cancelWait = 500 * time.Millisecond
	defer func() { cancelWait = old }()
	f = familyOf(t, nil, nil)
	u = f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Answer: "end_turn"}, acptest.Step{After: 60000})...)
	f.has(t, "for-c1", "told by agent")
	u.stop()
	u.ends(t, harness.StopCancelled)
	if !errors.Is(u.err, harness.ErrAgentExited) {
		t.Errorf("the turn ended with %v", u.err)
	}
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "turn ended cancelled", "is idle")
}

// One subagent is stopped by itself, with what it asks and the commands it started, and the
// others and the agent go on. It may wait for its command before it stops.
func TestASubagentIsStoppedAlone(t *testing.T) {
	f := familyOf(t, nil, func(p *harness.Params, _ *family) { p.Mode = permission.ModeBypass })
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Starts("", "c2", "Checks", "Check it."),
		acptest.Step{Beside: steps(acptest.Step{On: "c1", Do: "ASK"})}, acptest.Step{Answer: "end_turn"},
		acptest.Step{On: "c1", Do: `EXEC ["sleep","60"]`}, acptest.Step{Stopped: true, On: "c1"}, acptest.Step{On: "c1", Do: "BG touch ran"}, acptest.Ends("", "c1", "cancelled"),
		acptest.Step{Stopped: true, On: "c2"}, acptest.Ends("", "c2", "end_turn"), rests)...)
	f.asked(t, "Reviews")
	f.runs(t, "term-1")
	if err := f.StopSubagent("c1"); err != nil {
		t.Fatal(err)
	}
	f.has(t, "for-c1", "turn ended cancelled")
	f.has(t, "for-c1", "answer cancelled")
	f.has(t, "for-c1", "says terminal failed: ")
	if _, err := os.Stat(filepath.Join(f.root, "ran")); err == nil {
		t.Error("a command it started after it was stopped ran")
	}
	f.has(t, "ses", "call Reviews failed")
	u.goesOn(t, "with a subagent at work")
	if err := errors.Join(f.StopSubagent("c1"), f.StopSubagent("unknown")); err != nil {
		t.Errorf("one that does nothing: %v", err)
	}
	f.StopSubagent("c2")
	u.ends(t, harness.StopEndTurn)
}

// A subagent's own subagent has its card where it was started. The session is asked, and it
// alone waits with the one that asks.
func TestASubagentsSubagent(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Starts("c1", "c2", "Checks", "Check it."),
		acptest.Step{On: "c2", Do: edits}, acptest.Says("c2", "Checked."), acptest.Ends("c1", "c2", "end_turn"),
		acptest.Says("c1", "Good."), acptest.Ends("", "c1", "end_turn"), rests)...)
	asked := f.asked(t, "Checks")
	if asked.SessionID != "ses" || asked.Subagent.SessionID != "for-c2" {
		t.Errorf("asked as %q by %+v", asked.SessionID, asked.Subagent)
	}
	f.decides(t, asked, "no")
	u.ends(t, harness.StopEndTurn)
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "call Checks in_progress -> for-c2", "call Checks -> for-c2 | Check it.",
		"call Checks completed -> for-c2 | Checked.", "says Good.", "turn ended end_turn", "is idle")
	for i, in := range []string{"ses", "for-c1"} {
		if card := f.cards[i]; card.SessionID != in || f.transcripts.calls[in+card.ToolCallID] != []string{"Reviews", "Checks"}[i] {
			t.Errorf("run %d is said to have its card in %+v", i, card)
		}
	}
	f.has(t, "for-c2", "asks Edit notes.txt by Checks in for-c2")
	f.has(t, "for-c2", "answer denied by Checks in for-c2")
	f.has(t, "ses", "asks Edit notes.txt by Checks in for-c2")
}

// What a subagent says in several messages after its last call is its answer, each apart.
func TestASubagentsAnswerInSeveralMessages(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."),
		acptest.Message("c1", "m1", "One file "), acptest.Message("c1", "m1", "is good."), acptest.Message("c1", "m2", "So is the other."),
		acptest.Ends("", "c1", "end_turn"), rests)...)
	u.ends(t, harness.StopEndTurn)
	f.has(t, "ses", "call Reviews completed -> for-c1 | One file is good.\n\nSo is the other.")
}

// PRV-008: an answer's total is of the agent's own calls, so each run of a subagent counts as a
// turn that was not reported. An agent whose calls are seen one by one has them all counted.
func TestWhatSubagentsTakeIsSaidToBeMissing(t *testing.T) {
	for _, c := range []struct {
		name, skills string
		// want is of the turn with subagents, whose answer says nothing of the agent's own.
		want int
	}{{"a turn's total", "", 1 + 3}, {"each call", config.SkillsClaudePlugin, 0}} {
		t.Run(c.name, func(t *testing.T) {
			var missing atomic.Int32
			f := familyOf(t, nil, func(p *harness.Params, f *family) {
				f.starts.Skills, p.Mode = c.skills, permission.ModeBypass
				emit := p.Emit
				p.Emit = func(typ event.Type, data any) {
					if d, ok := data.(event.UsageData); ok && d.Measured == event.MeasuredNone {
						missing.Add(1)
					}
					emit(typ, data)
				}
			})
			if _, err := f.Prompt(t.Context(), harness.Prompt{Text: "go"}); err != nil || missing.Load() != 0 {
				t.Fatalf("a turn without subagents: %v, %d not reported", err, missing.Load())
			}
			again := acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}})
			u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Starts("", "c2", "Tests", "Test it."),
				acptest.Ends("", "c1", "end_turn"), again, acptest.Ends("", "c1", "end_turn"), acptest.Ends("", "c2", "cancelled"), rests)...)
			u.ends(t, harness.StopEndTurn)
			if got := int(missing.Load()); got != c.want {
				t.Errorf("%d turns were not reported, want %d", got, c.want)
			}
			if _, err := f.Prompt(t.Context(), harness.Prompt{Text: "go"}); err != nil || int(missing.Load()) != c.want {
				t.Errorf("the turn after: %v, %d not reported", err, missing.Load())
			}
		})
	}
}

// When no session can be made for a subagent, what it does is shown where it was started, and
// what it asks still names it.
func TestASubagentWithNoSession(t *testing.T) {
	f := familyOf(t, nil, func(_ *harness.Params, f *family) { f.refuse = errors.New("the disk is full") })
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{On: "c1", Do: edits}, acptest.Says("c1", "Good."),
		acptest.Ends("", "c1", "end_turn"), rests)...)
	f.decides(t, f.asked(t, "Reviews"), "no")
	u.ends(t, harness.StopEndTurn)
	f.is(t, "ses", "turn started", "is running", "the user's message",
		`notice What the subagent "Reviews" does is shown here, since no session could be made for it: the disk is full`,
		"call Reviews in_progress", "call Reviews | Review it.", "call Edit notes.txt", "asks Edit notes.txt by Reviews in ", "is waiting_permission", "is running",
		"answer denied by Reviews in ", "call Edit notes.txt failed", "says Good.", "call Reviews completed | Good.", "turn ended end_turn", "is idle")
	if n := len(f.lines); n != 1 {
		t.Errorf("%d transcripts", n)
	}
}

// Subagents end with their agent: with an error when it exits, and as stopped when the app
// ends it.
func TestSubagentsEndWithTheirAgent(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Answer: "end_turn"}, acptest.Step{After: 100}, acptest.Step{Exit: true})...)
	u.ends(t, harness.StopError)
	if !errors.Is(u.err, harness.ErrAgentExited) {
		t.Errorf("the turn ended with %v", u.err)
	}
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "error Its agent exited.", "turn ended error", "is idle")
	f.has(t, "ses", "call Reviews failed -> for-c1 | Its agent exited.")

	f = familyOf(t, nil, nil)
	u = f.sends(steps(acptest.Step{Answer: "end_turn"}, acptest.Step{After: 200}, acptest.Starts("", "c1", "Reviews", "Review it."))...)
	u.ends(t, harness.StopEndTurn)
	f.has(t, "for-c1", "told by agent") // started between turns
	f.Close()
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "turn ended cancelled", "is idle")
	if got := f.of("ses"); slices.Contains(got[len(got)-3:], "is running") {
		t.Errorf("the session ends with %q", got)
	}
}

// What a loaded session replays of its subagents is in their transcripts already. One of them
// that is sent a message goes on in its session.
func TestAnEarlierSessionsSubagents(t *testing.T) {
	replay := acptest.StepsJSON(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Says("c1", "Good."), acptest.Ends("", "c1", "end_turn"))...)
	f := familyOf(t, map[string]string{acptest.LoadVar: "1", acptest.ReplayVar: replay}, func(p *harness.Params, _ *family) { p.ExternalID = "earlier" })
	if len(f.lines) > 0 || len(f.names) > 0 {
		t.Fatalf("the replay is recorded: %q", f.lines)
	}
	u := f.sends(steps(acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}}),
		acptest.Tells("", "", "c1", "again", "Look again."), acptest.Tells("c1", "", "c1", "again", "Look again."), acptest.Says("c1", "Still good."), acptest.Ends("", "c1", "end_turn"))...)
	u.ends(t, harness.StopEndTurn)
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Look again.", "says Still good.", "turn ended end_turn", "is idle")
	if got := f.names["c1"]; !slices.Equal(got, []string{"Reviews"}) {
		t.Errorf("its session was opened as %q", got)
	}
}

// Those of an earlier session that is not gone on with stay out of the new one.
func TestSubagentsOfASessionNotGoneOnWith(t *testing.T) {
	var tr transcripts
	s := &session{p: harness.Params{SessionID: "ses", Emit: func(typ event.Type, data any) { tr.emit("ses", typ, data) }, OwnSubagents: &tr}, id: "new", notLoaded: "earlier"}
	update := func(on sdk.SessionId, step acptest.Step) {
		b, _ := json.Marshal(step.Send)
		var u sdk.SessionUpdate
		if err := json.Unmarshal(b, &u); err != nil {
			t.Fatal(err)
		}
		s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: on, Update: u})
	}
	for _, step := range acptest.Starts("earlier", "c1", "Reviews", "Review it.") {
		update(sdk.SessionId(step.On), step)
	}
	for _, step := range acptest.Starts("c1", "c2", "Checks", "Check it.") {
		update(sdk.SessionId(step.On), step)
	}
	update("c1", acptest.Says("c1", "Good."))
	update("c2", acptest.Says("c2", "Checked."))
	update("new", acptest.Says("", "Hello."))
	if len(tr.names) > 0 || len(tr.lines) != 1 {
		t.Errorf("sessions %q, transcripts %q", tr.names, tr.lines)
	}
	tr.is(t, "ses", "says Hello.")
}

// While several ask, the session waits for the user until the last is answered, and each
// subagent for its own.
func TestSeveralSubagentsAsk(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Starts("", "c2", "Checks", "Check it."),
		acptest.Step{Beside: steps(acptest.Step{On: "c1", Do: edits}, acptest.Ends("", "c1", "end_turn"))},
		acptest.Step{On: "c2", Do: edits}, acptest.Ends("", "c2", "end_turn"), acptest.Step{After: 300}, rests)...)
	f.has(t, "for-c1", "is waiting")
	f.has(t, "for-c2", "is waiting")
	f.decides(t, f.asked(t, "Reviews"), "no")
	f.has(t, "for-c1", "is idle")
	status := func(sid string) string {
		got := slices.DeleteFunc(f.of(sid), func(l string) bool { return !strings.HasPrefix(l, "is ") })
		return got[len(got)-1]
	}
	if a, b := status("ses"), status("for-c2"); a != "is waiting_permission" || b != "is waiting_permission" {
		t.Errorf("with one of two answered the session %s and the other subagent %s", a, b)
	}
	f.decides(t, f.asked(t, "Checks"), "no")
	f.has(t, "for-c2", "is idle")
	if got := status("ses"); got != "is running" {
		t.Errorf("with both answered the session %s", got)
	}
	u.ends(t, harness.StopEndTurn)
}

// The session's rules and mode hold for a subagent, and what was approved for one speaker
// lets no other through.
func TestASubagentsRequestsAreItsOwn(t *testing.T) {
	f := familyOf(t, nil, nil)
	rules := &savedRules{rules: []permission.Rule{denying("shell", "rm *", "")}}
	f.broker.SetRules(rules, rules)
	u := f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Do: "edit in the agent's own"}, acptest.Step{On: "c1", Do: "WRITE " + filepath.Join(f.root, "other.txt")},
		acptest.Step{On: "c1", Do: `EXEC ["rm","other.txt"]`}, acptest.Ends("", "c1", "end_turn"))...)
	own := f.asked(t, "")
	f.session.mu.Lock()
	path := filepath.Join(f.root, "other.txt")
	f.approved = approval{kind: permission.KindEdit, paths: []string{path}, until: time.Now().Add(time.Minute)}
	f.session.mu.Unlock()
	f.decides(t, own, "no")
	asked := f.asked(t, "Reviews")
	if asked.Title != "Write other.txt" {
		t.Errorf("asked %q", asked.Title)
	}
	f.decides(t, asked, "allow_once")
	u.ends(t, harness.StopEndTurn)
	f.has(t, "for-c1", "says wrote ")
	f.has(t, "for-c1", "says terminal failed: ")
	if _, err := os.Stat(path); err != nil {
		t.Error("the denied command ran")
	}
}

// A subagent's form is answered on its own card.
func TestASubagentsForm(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{On: "c1", Do: "ASK"}, acptest.Ends("", "c1", "end_turn"))...)
	asked := f.asked(t, "Reviews")
	if asked.ToolCallID != "q1" || asked.Subagent.SessionID != "for-c1" {
		t.Errorf("asked on card %q by %+v", asked.ToolCallID, asked.Subagent)
	}
	f.decides(t, asked, "decline")
	u.ends(t, harness.StopEndTurn)
	f.has(t, "for-c1", "call Asking for your input")
	f.has(t, "for-c1", "says answer: declined")
}

// Codex says what it told a subagent as its description, gives its name later and whether it
// can be stopped only while it works, and lets go of one it no longer needs. Read in its
// adapter, version 2.5.0.
func TestCodexsSubagents(t *testing.T) {
	f := familyOf(t, nil, nil)
	can := func(state map[string]any, cancel any) map[string]any {
		return map[string]any{"state": state, "capabilities": map[string]any{"cancel": cancel}}
	}
	u := f.sends(steps(acptest.Subagent("", "s1:subagent:t1", map[string]any{"description": "Review post.md.\nSay what is wrong.", "capabilities": map[string]any{}}),
		acptest.Subagent("", "s1:subagent:t1", can(map[string]any{"state": "running"}, map[string]any{})),
		acptest.Subagent("", "s1:subagent:t1", map[string]any{"title": "reviewer"}),
		acptest.Step{On: "s1:subagent:t1", Send: map[string]any{"sessionUpdate": "session_info_update", "title": "reviewer"}},
		acptest.Says("s1:subagent:t1", "Good."),
		acptest.Subagent("", "s1:subagent:t1", can(map[string]any{"state": "idle", "stopReason": "end_turn"}, nil)),
		// A second message, and the agent lets go of it before it says how that went.
		acptest.Subagent("", "s1:subagent:t1", can(map[string]any{"state": "running"}, map[string]any{})),
		acptest.Says("s1:subagent:t1", "Once more."),
		acptest.Subagent("", "s1:subagent:t1", map[string]any{"state": map[string]any{"state": "unknown"}, "capabilities": nil}))...)
	u.ends(t, harness.StopEndTurn)
	f.is(t, "for-s1:subagent:t1", "turn started", "is running", "told by agent: Review post.md.\nSay what is wrong.", "says Good.", "turn ended end_turn", "is idle",
		"turn started", "is running", "says Once more.", "turn ended cancelled", "is idle")
	if got := f.names["s1:subagent:t1"]; !slices.Equal(got, []string{"Review post.md.", "reviewer"}) {
		t.Errorf("it is called %q", got)
	}
	f.is(t, "ses", "turn started", "is running", "the user's message", "call Review post.md. in_progress -> for-s1:subagent:t1", "call reviewer",
		"call reviewer -> for-s1:subagent:t1 | Review post.md.\nSay what is wrong.", "call reviewer completed -> for-s1:subagent:t1 | Good.",
		"call reviewer in_progress -> for-s1:subagent:t1", "call reviewer failed -> for-s1:subagent:t1 | Once more.", "turn ended end_turn", "is idle")
}

// A subagent that fails says why, and the session is not the one that failed.
func TestASubagentFails(t *testing.T) {
	f := familyOf(t, nil, nil)
	failed := func(id string, e any) acptest.Step {
		return acptest.Subagent("", id, map[string]any{"state": map[string]any{"state": "idle", "stopReason": "error", "error": e}})
	}
	u := f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), failed("c1", map[string]any{"code": -32603, "message": "Overloaded"}),
		acptest.Starts("", "c2", "Checks", "Check it."), failed("c2", nil))...)
	u.ends(t, harness.StopEndTurn)
	f.is(t, "for-c1", "turn started", "is running", "told by agent: Review it.", "error Overloaded", "turn ended error", "is idle")
	f.has(t, "ses", "call Reviews failed -> for-c1 | Overloaded")
	f.has(t, "for-c2", "error The subagent failed, and its agent did not say why.")
}

// An agent is told that the app takes its subagents only when something shows them: one that
// is only read from says nothing of them, and goes on as before.
func TestNobodyToShowSubagents(t *testing.T) {
	f := familyOf(t, nil, func(p *harness.Params, _ *family) { p.OwnSubagents = nil })
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Says("", "Good."))...)
	u.ends(t, harness.StopEndTurn)
	f.is(t, "ses", "turn started", "is running", "the user's message", "call Reviews", "says Good.", "turn ended end_turn", "is idle")
}

// One that starts as the turn is stopped is stopped too, and what it asks is over at once.
func TestASubagentThatStartsAfterStop(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(acptest.Says("", "Working."), acptest.Step{Stopped: true}, acptest.Starts("", "c1", "Reviews", "Review it."),
		acptest.Step{On: "c1", Do: edits}, acptest.Step{On: "c1", Do: "BG touch ran"},
		acptest.Step{Stopped: true, On: "c1"}, acptest.Ends("", "c1", "cancelled"), acptest.Step{Answer: "cancelled"})...)
	f.has(t, "ses", "says Working.")
	u.stop()
	u.ends(t, harness.StopCancelled)
	f.has(t, "for-c1", "answer cancelled")
	f.has(t, "for-c1", "says terminal failed: ")
	if _, err := os.Stat(filepath.Join(f.root, "ran")); err == nil {
		t.Error("its command ran")
	}
}

// What a subagent asked and nobody answered is over when it is. A command it left running in
// the background goes on, as the agent's own does, until its turn is stopped.
func TestWhatASubagentLeaves(t *testing.T) {
	f := familyOf(t, nil, func(p *harness.Params, _ *family) { p.Mode = permission.ModeBypass })
	u := f.sends(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{On: "c1", Do: "BG sleep 60"},
		acptest.Step{Beside: steps(acptest.Step{On: "c1", Do: "ASK"})}, acptest.Step{Stopped: true, On: "c1"}, acptest.Ends("", "c1", "end_turn"), acptest.Step{Stopped: true})...)
	f.asked(t, "Reviews")
	f.conn.Cancel(context.Background(), sdk.CancelNotification{SessionId: "c1"})
	f.has(t, "for-c1", "is idle")
	f.has(t, "for-c1", "answer cancelled")
	left := f.runs(t, "term-1")
	select {
	case <-left.done:
		t.Error("its command ended with it")
	case <-time.After(200 * time.Millisecond):
	}
	u.stop()
	u.ends(t, harness.StopCancelled)
	select {
	case <-left.done:
	case <-time.After(3 * time.Second):
		t.Error("its command outlived Stop")
	}
}

// The agent exits as it is stopped: the turn does not wait for a word of it.
func TestTheAgentExitsAsItIsStopped(t *testing.T) {
	f := familyOf(t, nil, nil)
	u := f.sends(steps(works, acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{Stopped: true}, acptest.Step{Exit: true})...)
	f.has(t, "for-c1", "told by agent")
	at := time.Now()
	u.stop()
	u.ends(t, harness.StopError)
	if took := time.Since(at); took > 2*time.Second || !errors.Is(u.err, harness.ErrAgentExited) {
		t.Errorf("the turn ended after %s with %v", took, u.err)
	}
	if got := f.of("for-c1"); got[len(got)-1] != "is idle" {
		t.Errorf("the subagent has %q", got)
	}
}

// Those a session replayed before it turned out that it cannot be loaded stay out of the new
// one, whatever still comes of them.
func TestSubagentsOfASessionThatDidNotLoad(t *testing.T) {
	replay := acptest.StepsJSON(steps(acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Ends("", "c1", "end_turn"))...)
	f := familyOf(t, map[string]string{acptest.LoadVar: "fails", acptest.ReplayVar: replay}, func(p *harness.Params, _ *family) { p.ExternalID = "earlier" })
	f.has(t, "ses", "notice Reference started a new session")
	u := f.sends(steps(acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}}), acptest.Says("c1", "Late."), acptest.Says("", "New."))...)
	u.ends(t, harness.StopEndTurn)
	if len(f.names) > 0 || len(f.lines) != 1 || slices.Contains(f.of("ses"), "says Late.") {
		t.Errorf("sessions %q, transcripts %q", f.names, f.lines)
	}
}

// What a subagent asks for waits until the app has taken what came before, which introduces
// it: on a busy computer its question came first, and was the agent's own.
func TestASubagentIsIntroducedBeforeItAsks(t *testing.T) {
	for _, do := range []string{edits, "WRITE new.txt", "BG true", "ASK"} {
		t.Run(do, func(t *testing.T) {
			t.Parallel()
			f := familyOf(t, nil, func(p *harness.Params, f *family) {
				emit := p.Emit
				p.Emit = func(typ event.Type, data any) {
					if typ == event.AgentMessageChunk {
						time.Sleep(300 * time.Millisecond) // the user's hook
					}
					emit(typ, data)
				}
			})
			u := f.sends(steps(acptest.Says("", "I start one."), acptest.Starts("", "c1", "Reviews", "Review it."), acptest.Step{On: "c1", Do: do}, acptest.Ends("", "c1", "end_turn"))...)
			asked := waitForRequest(t, f.broker)
			if asked.Subagent == nil {
				t.Errorf("%q is asked as the agent's own", asked.Title)
			}
			u.stop()
			u.ends(t, harness.StopCancelled)
		})
	}
}

// HRN-025, HRN-007: the agents that report their subagents, at their pinned versions and on a
// stand-in for their model, which has one run a command. What it does and asks is in a session
// of its own, the turn lasts until it is done, also when the agent does not wait for it, and
// Stop ends it. What it takes is among the session's tokens, or said to be missing there
// (PRV-008). scripts/verify-agents.sh downloads the agents; without FREELOOP_AGENTS_DIR it
// skips.
func TestAgentsReportTheirSubagents(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agents := presetAgents(dir)
	codex := agents[slices.IndexFunc(agents, func(a presetAgent) bool { return a.id == "codex" })]
	for _, a := range []struct {
		presetAgent
		model func(t *testing.T, command string, background bool) http.Handler
	}{{claudeAgent(dir), claudeWithASubagent}, {codex, codexWithASubagent}} {
		if _, err := os.Stat(a.argv[0]); err != nil {
			t.Error(err)
			continue
		}
		for _, c := range []struct {
			name             string
			background, stop bool
		}{{"waited for", false, false}, {"in the background", true, false}, {"stopped", true, true}} {
			t.Run(a.id+" "+c.name, func(t *testing.T) { realFamily(t, a.presetAgent, a.model, c.background, c.stop) })
		}
	}
}

// subtask is what a stand-in has its agent tell a subagent.
const subtask = "SUBTASK: make made.txt."

// claudeWithASubagent answers as Claude Code's model.
func claudeWithASubagent(t *testing.T, command string, background bool) http.Handler {
	agent := standInAnthropic(t, "agent", map[string]any{"name": "Agent", "input": map[string]any{
		"description": "Make the file", "prompt": subtask, "subagent_type": "general-purpose", "run_in_background": background}})
	sub := standInAnthropic(t, "subagent", map[string]any{"name": "Bash", "input": map[string]any{"command": command, "description": "Make it"}})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req struct{ Messages []json.RawMessage }
		if json.Unmarshal(body, &req); len(req.Messages) > 0 && strings.Contains(string(req.Messages[0]), subtask) {
			sub.ServeHTTP(w, r)
			return
		}
		agent.ServeHTTP(w, r)
	})
}

// codexWithASubagent answers as Codex's model.
func codexWithASubagent(t *testing.T, command string, background bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/responses") {
			fmt.Fprint(w, `{"data":[{"id":"stand-in","object":"model"}],"models":[]}`)
			return
		}
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "no websockets", http.StatusUpgradeRequired)
			return
		}
		var req struct {
			Input []struct {
				Type, Role string
				Content    json.RawMessage
				Output     json.RawMessage
			}
		}
		json.NewDecoder(r.Body).Decode(&req)
		isSub, answers, agentID := false, 0, ""
		for _, in := range req.Input {
			switch {
			case in.Role == "user" && strings.Contains(string(in.Content), subtask):
				isSub = true
			case in.Type == "function_call_output":
				if answers++; answers == 1 {
					var out string
					var started struct {
						AgentID string `json:"agent_id"`
					}
					json.Unmarshal(in.Output, &out)
					json.Unmarshal([]byte(out), &started)
					agentID = started.AgentID
				}
			}
		}
		call := func(namespace, name string, args map[string]any) map[string]any {
			id := fmt.Sprint(time.Now().UnixNano())
			c := map[string]any{"type": "function_call", "id": "fc_" + id, "call_id": "call_" + id, "status": "completed", "name": name, "arguments": marshal(args)}
			if namespace != "" {
				c["namespace"] = namespace
			}
			return c
		}
		msg := fmt.Sprint("msg_", time.Now().UnixNano())
		item := map[string]any{"type": "message", "id": msg, "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "done", "annotations": []any{}}}}
		switch {
		case isSub && answers == 0:
			item = call("", "exec_command", map[string]any{"cmd": command, "sandbox_permissions": "require_escalated", "justification": "To make the file.", "yield_time_ms": 30000})
		case !isSub && answers == 0:
			item = call("multi_agent_v1", "spawn_agent", map[string]any{"message": subtask})
		case !isSub && answers == 1 && !background:
			item = call("multi_agent_v1", "wait_agent", map[string]any{"targets": []string{agentID}})
		}
		ev := func(typ string, fields map[string]any) string {
			fields["type"] = typ
			return "event: " + typ + "\ndata: " + marshal(fields)
		}
		usage := map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2, "input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens_details": map[string]any{"reasoning_tokens": 0}}
		lines := []string{ev("response.created", map[string]any{"response": map[string]any{"id": "resp_1", "status": "in_progress", "output": []any{}}})}
		if item["type"] == "message" {
			lines = append(lines,
				ev("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"type": "message", "id": msg, "role": "assistant", "status": "in_progress", "content": []any{}}}),
				ev("response.output_text.delta", map[string]any{"item_id": msg, "output_index": 0, "content_index": 0, "delta": "done"}))
		}
		sse(w, append(lines,
			ev("response.output_item.done", map[string]any{"output_index": 0, "item": item}),
			ev("response.completed", map[string]any{"response": map[string]any{"id": "resp_1", "object": "response", "status": "completed", "model": "stand-in", "output": []any{item}, "usage": usage}}),
		)...)
	})
}

// realFamily has a real agent's subagent make a file, and stops it in the middle of that
// when stop says so.
func realFamily(t *testing.T, a presetAgent, stands func(t *testing.T, command string, background bool) http.Handler, background, stop bool) {
	home := environment.Canonical(t.TempDir())
	t.Setenv("HOME", home)
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	made := filepath.Join(root, "made.txt")
	command := "touch made.txt"
	if stop {
		command += "; sleep 60"
	}
	stand := stands(t, command, background)
	var calls, tokens, missing atomic.Int64
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/messages") {
			calls.Add(1)
		}
		stand.ServeHTTP(w, r)
	}))
	defer model.Close()
	if a.home != nil {
		a.home(t, home, model.URL)
	}
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Env: a.env(model.URL)})
	if err != nil {
		t.Fatal(err)
	}
	tr := &transcripts{}
	broker := permission.NewBroker(policy, tr.emit)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	h := a.harness(t)
	s, err := h.NewSession(ctx, harness.Params{SessionID: "ses", Env: env, Trusted: func() bool { return true }, Broker: broker, Mode: permission.ModeAsk,
		OwnSubagents: tr, Emit: func(typ event.Type, data any) {
			if d, ok := data.(event.UsageData); ok {
				tokens.Add(d.InputTokens)
				if d.Measured == event.MeasuredNone {
					missing.Add(1)
				}
			}
			tr.emit("ses", typ, data)
		}})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer s.Close()
	go func() {
		for ; ctx.Err() == nil; time.Sleep(20 * time.Millisecond) {
			for _, r := range broker.Pending() {
				broker.Decide(r.ID, r.Options[slices.IndexFunc(r.Options, func(o permission.Option) bool { return o.Kind == "allow_once" })].ID, "", "")
			}
		}
	}()
	turn, end := context.WithCancel(ctx)
	defer end()
	stopped := make(chan time.Time, 1)
	if stop {
		go func() {
			for ; ctx.Err() == nil; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(made); err == nil {
					time.Sleep(time.Second) // in the middle of the command
					stopped <- time.Now()
					end()
					return
				}
			}
		}()
	}
	why, err := s.Prompt(turn, harness.Prompt{Text: "Have a subagent make the file."})
	if err != nil {
		t.Fatalf("the turn: %v", err)
	}
	if _, err := os.Stat(made); err != nil {
		t.Errorf("the subagent did not make the file: %v", err)
	}
	tr.mu.Lock()
	ids := slices.Collect(maps.Keys(tr.names))
	tr.mu.Unlock()
	if len(ids) != 1 {
		t.Fatalf("subagents %q:\n%s", ids, strings.Join(tr.of("ses"), "\n"))
	}
	id := "for-" + ids[0]
	theirs, own := tr.of("ses"), tr.of(id)
	t.Logf("the agent's:\n%s\nthe subagent's:\n%s", strings.Join(theirs, "\n"), strings.Join(own, "\n"))
	ends, status := "end_turn", "completed"
	if stop {
		ends, status = "cancelled", "failed"
		if took := time.Since(<-stopped); took > cancelWait-time.Second {
			t.Errorf("the stop took %s", took)
		}
	}
	if string(why) != ends {
		t.Errorf("the turn ended with %q", why)
	}
	has := func(lines []string, starts, holds string) int {
		return slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, starts) && strings.Contains(l, holds) })
	}
	wants := [][2]string{{"told by agent: " + subtask, ""}, {"asks ", " in " + id}, {"answer allowed", " in " + id}, {"call ", status}, {"turn ended " + ends, ""}, {"is idle", ""}}
	closed := status + " -> " + id
	if !stop {
		wants = append(wants, [2]string{"says done", ""})
		closed += " | done"
	}
	for _, want := range wants {
		if has(own, want[0], want[1]) < 0 {
			t.Errorf("the subagent's session has no %q", want)
		}
	}
	if card, over := has(theirs, "call ", closed), has(theirs, "turn ended "+ends, ""); card < 0 || over < card {
		t.Errorf("its card ends at %d, and the turn at %d", card, over)
	}
	if has(theirs, "call "+command, "") >= 0 {
		t.Error("what the subagent did is in the agent's own session")
	}
	// The stand-in says that each of Claude Code's calls had 100.
	if all := 100 * calls.Load(); h.Preset.ReportsCalls() && (missing.Load() != 0 || !stop && tokens.Load() != all) {
		t.Errorf("%d tokens of %d are counted, and %d turns not reported", tokens.Load(), all, missing.Load())
	} else if !h.Preset.ReportsCalls() && missing.Load() != 1 {
		t.Errorf("%d turns were not reported, want the subagent's", missing.Load())
	}
}
