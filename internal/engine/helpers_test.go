package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// lead, as the parent, plays the steps it was given, one per call of the model, the
// last repeating what the tool before it returned, "$helper" in a step standing for
// the first helper started; as a helper (offered no helper
// tools) it answers with its own prompt, once gate lets it, and counts those at work;
// told to write a file, it writes one first, which asks, and told to run echo, it runs
// it in the shell, and told to ask, it asks the user a question in a form.
type lead struct {
	steps [][]provider.Part
	gate  chan struct{}

	mu      sync.Mutex
	at      int
	working int
	most    int
	helpers []provider.ChatRequest
	// seen are the requests made as the parent.
	seen []provider.ChatRequest
	// hold makes the parent's call of that number, from 0, wait for its channel.
	hold map[int]chan struct{}
}

func (l *lead) ID() string                                               { return "lead" }
func (l *lead) ListModels(context.Context) ([]provider.ModelInfo, error) { return nil, nil }
func (l *lead) Capabilities(string) provider.ModelCaps {
	return provider.ModelCaps{Source: provider.CapsStatic, Tools: true}
}

func (l *lead) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	parent := slices.ContainsFunc(req.Tools, func(t provider.ToolSpec) bool { return t.Name == "start_helper" })
	msg := provider.Message{Role: provider.RoleAssistant}
	stop := provider.StopEndTurn
	if !parent {
		l.mu.Lock()
		l.helpers = append(l.helpers, req)
		l.working++
		l.most = max(l.most, l.working)
		l.mu.Unlock()
		if l.gate != nil {
			select {
			case <-l.gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		l.mu.Lock()
		l.working--
		l.mu.Unlock()
		last := req.Messages[len(req.Messages)-1].Parts[0]
		switch {
		case last.Type == provider.PartToolResult:
			msg.Parts = []provider.Part{{Type: provider.PartText, Text: "Written."}}
		case last.Text == "Write a file.":
			msg.Parts = []provider.Part{call("f1", "write_file", map[string]any{"path": "a.txt", "content": "a\n"})}
			stop = provider.StopToolUse
		case last.Text == "Run echo.":
			msg.Parts = []provider.Part{call("e1", "shell", map[string]any{"command": "echo hi"})}
			stop = provider.StopToolUse
		case last.Text == "Ask me.":
			msg.Parts = []provider.Part{call("q1", "ask_user", map[string]any{"questions": []map[string]any{{"question": "Which?", "header": "Pick", "options": []map[string]any{{"label": "A"}, {"label": "B"}}}}})}
			stop = provider.StopToolUse
		default:
			msg.Parts = []provider.Part{{Type: provider.PartText, Text: "Answer to: " + last.Text}}
		}
	} else {
		l.mu.Lock()
		at := l.at
		l.at++
		l.seen = append(l.seen, req)
		wait := l.hold[at]
		l.mu.Unlock()
		if wait != nil {
			select {
			case <-wait:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if at < len(l.steps) {
			msg.Parts = slices.Clone(l.steps[at])
			if m := startedRE.FindStringSubmatch(fmt.Sprint(req.Messages)); m != nil {
				for i, p := range msg.Parts {
					msg.Parts[i].Input = json.RawMessage(strings.ReplaceAll(string(p.Input), "$helper", m[1]))
				}
			}
			stop = provider.StopToolUse
		} else {
			var got []string
			for _, p := range req.Messages[len(req.Messages)-1].Parts {
				got = append(got, p.Text)
			}
			msg.Parts = []provider.Part{{Type: provider.PartText, Text: "The helpers say: " + strings.Join(got, "\n")}}
		}
	}
	ch := make(chan provider.Event, 1)
	ch <- provider.Event{Type: provider.EventDone, Message: &msg, StopReason: stop}
	close(ch)
	return ch, nil
}

// startedRE finds the first helper a start_helper result named, for a step's "$helper".
var startedRE = regexp.MustCompile(`Helper (ses_[0-9a-z]+) started`)

// call is one tool call of a step.
func call(id, name string, input map[string]any) provider.Part {
	in, _ := json.Marshal(input)
	return provider.Part{Type: provider.PartToolUse, ToolCallID: id, ToolName: name, Input: in}
}

// leadSession is a session on l in a fresh project, allowed to start helpers.
func leadSession(t *testing.T, e *Engine, l *lead) session.Session {
	t.Helper()
	parent := askingLeadSession(t, e, l, "")
	allowHelpers(t, e, parent.ID)
	return parent
}

// askingLeadSession is a session on l in a fresh project, in mode, whose helpers ask.
// Its agent is started, as it is when it asks for a helper: the broker runs a
// session's hooks before it allows anything, and without the agent it cannot.
func askingLeadSession(t *testing.T, e *Engine, l *lead, mode string) session.Session {
	t.Helper()
	e.mu.Lock()
	e.providers.built["lead"] = &configuredProvider{cfg: config.Provider{ID: "lead", Name: "lead", Type: "scripted"}, p: l}
	e.mu.Unlock()
	parent, err := e.CreateSession(context.Background(), CreateSessionRequest{Title: "Lead", ProjectRoot: t.TempDir(), ProviderID: "lead", Model: "m", Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.runtimeFor(context.Background(), parent.ID); err != nil {
		t.Fatal(err)
	}
	return parent
}

// allowHelpers lets a session start helpers without asking.
func allowHelpers(t *testing.T, e *Engine, sid string) {
	t.Helper()
	if err := e.AddSessionRule(sid, permission.Rule{Effect: permission.Allow, Tool: permission.HelperTool + ":*", Scope: permission.ScopeSession}); err != nil {
		t.Fatal(err)
	}
}

// helperAsked waits for a request to start a helper in session sid.
func helperAsked(t *testing.T, e *Engine, sid string) permission.Request {
	t.Helper()
	var asked permission.Request
	until(t, "a helper's start to ask", func() bool {
		for _, p := range e.PendingPermissions() {
			if p.SessionID == sid && strings.HasPrefix(p.Tool, permission.HelperTool+":") {
				asked = p
				return true
			}
		}
		return false
	})
	return asked
}

// helperEvents are the helper events of a session's transcript.
func helperEvents(t *testing.T, e *Engine, sid string) []event.HelperData {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []event.HelperData
	for _, ev := range evs {
		if ev.Type == event.Helper {
			var d event.HelperData
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d)
		}
	}
	return out
}

// recorded waits until the parent's transcript has recorded helper sid's states as
// want, its told entries left out, and returns whether it has told the last one; the
// events are written by a goroutine of their own, a moment after the state changed.
// For sid empty, every helper's states, in order.
func recorded(t *testing.T, e *Engine, parent, sid string, want []string) bool {
	t.Helper()
	var states []string
	told := false
	deadline := time.Now().Add(testWait)
	for {
		states, told = nil, false
		for _, d := range helperEvents(t, e, parent) {
			if sid != "" && d.SessionID != sid {
				continue
			}
			if d.Told {
				told = len(states) > 0 && d.State == states[len(states)-1]
				continue
			}
			states, told = append(states, d.State), false
		}
		if slices.Equal(states, want) || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !slices.Equal(states, want) {
		t.Errorf("recorded as %q, not %q", states, want)
	}
	return told
}

// until waits for ok.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	untilWithin(t, testWait, what, ok)
}

func untilWithin(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// HRN-023: a session starts two helpers, each start returning before its helper has
// answered, so both work at the same time; a wait returns both answers; the helpers
// have no helper tools, their agents are not stopped, and the parent's transcript
// records each one's start and its settling.
func TestHelpersWorkAtTheSameTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{gate: make(chan struct{}), steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "Count Go files", "prompt": "Count the Go files."}),
			call("s2", "start_helper", map[string]any{"description": "Count tests", "prompt": "Count the tests."})},
		{call("w1", "wait_helpers", map[string]any{})},
	}}
	parent := leadSession(t, e, l)
	e.Prompt(ctx, parent.ID, "How big is the project?")
	// Both helpers are at work before either may answer: the starts did not wait.
	until(t, "two helpers at work", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.working == 2 })
	close(l.gate)
	waitIdle(t, e, ch, parent.ID)

	helpers := e.subagentsOf(ctx, parent.ID)
	if len(helpers) != 2 {
		t.Fatalf("%d helpers", len(helpers))
	}
	titles := []string{helpers[0].Title, helpers[1].Title}
	slices.Sort(titles)
	if !slices.Equal(titles, []string{"Helper: Count Go files", "Helper: Count tests"}) {
		t.Errorf("titles = %q", titles)
	}
	for _, req := range l.helpers {
		if slices.ContainsFunc(req.Tools, func(t provider.ToolSpec) bool {
			return slices.Contains([]string{"start_helper", "wait_helpers", "task"}, t.Name)
		}) {
			t.Error("a helper was offered helper tools")
		}
	}
	evs, _ := e.Events(ctx, parent.ID, 0, 0)
	all, _ := json.Marshal(evs)
	for _, want := range []string{"Answer to: Count the Go files.", "Answer to: Count the tests.", "freeloop://session/" + helpers[0].ID, "freeloop://session/" + helpers[1].ID} {
		if !strings.Contains(string(all), want) {
			t.Errorf("the parent's transcript lacks %q", want)
		}
	}
	for _, h := range helpers {
		e.mu.Lock()
		_, running := e.runtimes[h.ID]
		e.mu.Unlock()
		if !running {
			t.Errorf("%s: its agent was stopped when it answered", h.Title)
		}
		// The wait gave the parent its answer (issue 139).
		if told := recorded(t, e, parent.ID, h.ID, []string{harness.HelperWorking, harness.HelperDone}); !told {
			t.Errorf("%s: the answer is not recorded as told", h.Title)
		}
		for _, d := range helperEvents(t, e, parent.ID) {
			if d.SessionID == h.ID && d.Name != strings.TrimPrefix(h.Title, "Helper: ") {
				t.Errorf("name = %q", d.Name)
			}
		}
	}
}

// HRN-023: a wait for named helpers returns when all have settled, a wait for any
// when one has, and at its timeout it says who still works.
func TestHelpersWait(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	l := &lead{gate: make(chan struct{})}
	parent := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	a, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "First."})
	if err != nil {
		t.Fatal(err)
	}
	b, err := sub.Start(ctx, harness.HelperRequest{Description: "B", Prompt: "Second."})
	if err != nil {
		t.Fatal(err)
	}
	if a.State != harness.HelperWorking || a.SessionID == "" || a.SessionID == b.SessionID {
		t.Fatalf("started %+v and %+v", a, b)
	}
	got, err := sub.Wait(ctx, nil, false, 50*time.Millisecond)
	if err != nil || len(got) != 2 || got[0].State != harness.HelperWorking || got[1].State != harness.HelperWorking || got[0].Text != "" {
		t.Fatalf("at the timeout: %+v, %v", got, err)
	}
	// One may answer: a wait for any returns, a wait for both does not yet.
	l.gate <- struct{}{}
	got, err = sub.Wait(ctx, nil, true, 10*time.Second)
	if err != nil || len(got) != 2 {
		t.Fatalf("any: %+v, %v", got, err)
	}
	settled := slices.IndexFunc(got, func(h harness.Helper) bool { return h.State == harness.HelperDone })
	if settled < 0 || !strings.HasPrefix(got[settled].Text, "Answer to: ") || got[1-settled].State != harness.HelperWorking {
		t.Fatalf("any: %+v", got)
	}
	if got, _ := sub.Wait(ctx, []string{a.SessionID, b.SessionID}, false, 50*time.Millisecond); !slices.ContainsFunc(got, func(h harness.Helper) bool { return h.State == harness.HelperWorking }) {
		t.Fatalf("both, with one at work: %+v", got)
	}
	// A wait for the one that settled alone returns at once.
	if got, _ := sub.Wait(ctx, []string{got[settled].SessionID}, false, 10*time.Second); len(got) != 1 || got[0].State != harness.HelperDone {
		t.Fatalf("the settled one: %+v", got)
	}
	close(l.gate)
	got, err = sub.Wait(ctx, []string{a.SessionID, b.SessionID}, false, 10*time.Second)
	if err != nil || len(got) != 2 || got[0].State != harness.HelperDone || got[1].State != harness.HelperDone {
		t.Fatalf("both: %+v, %v", got, err)
	}
	if got[0].SessionID != a.SessionID || got[0].Text != "Answer to: First." || got[0].Name != "A" {
		t.Errorf("the first = %+v", got[0])
	}
	if list := e.helpersOf(ctx, parent.ID); len(list) != 2 || list[1].Name != "B" || list[1].State != harness.HelperDone {
		t.Errorf("list = %+v", list)
	}
	// A session that is not this one's helper is not waited for.
	other := leadSession(t, e, l)
	if _, err := sub.Wait(ctx, []string{other.ID}, false, time.Second); err == nil {
		t.Error("waited for a session that is not its helper")
	}
}

// HRN-023: a helper that asks the user has settled as waiting, and works again once
// answered.
func TestHelperWaitingForTheUserHasSettled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := leadSession(t, e, &lead{})
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "Write", Prompt: "Write a file."})
	if err != nil {
		t.Fatal(err)
	}
	got, err := sub.Wait(ctx, nil, false, 10*time.Second)
	if err != nil || len(got) != 1 || got[0].State != harness.HelperWaiting {
		t.Fatalf("got %+v, %v", got, err)
	}
	asked := e.PendingPermissions()
	if len(asked) != 1 || asked[0].SessionID != h.SessionID {
		t.Fatalf("asked: %+v", asked)
	}
	if err := e.Decide(DecideRequest{RequestID: asked[0].ID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	until(t, "the helper to end", func() bool {
		got, _ := sub.Wait(ctx, nil, false, time.Second)
		return len(got) == 1 && got[0].State == harness.HelperDone && got[0].Text == "Written."
	})
	recorded(t, e, parent.ID, "", []string{harness.HelperWorking, harness.HelperWaiting, harness.HelperWorking, harness.HelperDone})
}

// HRN-023: stopping the parent's turn while it waits ends the wait and leaves the
// helpers working.
func TestStoppingAWaitLeavesTheHelpersWorking(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{gate: make(chan struct{}), steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "Slow", "prompt": "Take your time."})},
		{call("w1", "wait_helpers", map[string]any{})},
	}}
	parent := leadSession(t, e, l)
	e.Prompt(ctx, parent.ID, "Go.")
	until(t, "the wait", func() bool {
		evs, _ := e.Events(ctx, parent.ID, 0, 0)
		return slices.ContainsFunc(evs, func(ev event.Event) bool {
			return ev.Type == event.ToolCall && strings.Contains(string(ev.Data), `"w1"`)
		})
	})
	e.Cancel(parent.ID)
	waitIdle(t, e, ch, parent.ID)
	sub := sessionSubagents{e: e, sid: parent.ID}
	if list := e.helpersOf(ctx, parent.ID); len(list) != 1 || list[0].State != harness.HelperWorking {
		t.Fatalf("after the stop: %+v", list)
	}
	close(l.gate)
	if got, err := sub.Wait(ctx, nil, false, 10*time.Second); err != nil || got[0].State != harness.HelperDone {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// HRN-023: a follow-up reaches the same helper, and the wait after it returns the
// second answer; the parent's transcript records the helper working again.
func TestHelperFollowUp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := leadSession(t, e, &lead{})
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "First."})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := sub.Wait(ctx, nil, false, 10*time.Second); err != nil || got[0].Text != "Answer to: First." {
		t.Fatalf("first: %+v, %v", got, err)
	}
	sent, err := sub.Send(ctx, h.SessionID, "Second.")
	if err != nil || sent.SessionID != h.SessionID || sent.State != harness.HelperWorking {
		t.Fatalf("sent: %+v, %v", sent, err)
	}
	got, err := sub.Wait(ctx, []string{h.SessionID}, false, 10*time.Second)
	if err != nil || len(got) != 1 || got[0].State != harness.HelperDone || got[0].Text != "Answer to: Second." {
		t.Fatalf("second: %+v, %v", got, err)
	}
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 1 {
		t.Errorf("%d helper sessions", n)
	}
	recorded(t, e, parent.ID, "", []string{harness.HelperWorking, harness.HelperDone, harness.HelperWorking, harness.HelperDone})
}

// HRN-023: a follow-up to a helper whose turn runs waits for that turn's end, and a
// wait meanwhile does not take the first turn's answer for the follow-up's.
func TestHelperFollowUpWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	l := &lead{gate: make(chan struct{})}
	parent := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "First."})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the helper at work", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.working == 1 })
	if _, err := sub.Send(ctx, h.SessionID, "Second."); err != nil {
		t.Fatal(err)
	}
	// A wait already under way when the first turn ends.
	type waited struct {
		got []harness.Helper
		err error
	}
	done := make(chan waited, 1)
	go func() {
		got, err := sub.Wait(ctx, nil, false, 10*time.Second)
		done <- waited{got, err}
	}()
	time.Sleep(50 * time.Millisecond)
	l.gate <- struct{}{}
	// The first turn ends, the follow-up's begins and waits at the gate.
	until(t, "the follow-up's turn", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.helpers) == 2 && l.working == 1 })
	time.Sleep(100 * time.Millisecond)
	select {
	case w := <-done:
		t.Fatalf("the wait returned between the turns: %+v, %v", w.got, w.err)
	default:
	}
	close(l.gate)
	w := <-done
	if w.err != nil || w.got[0].State != harness.HelperDone || w.got[0].Text != "Answer to: Second." {
		t.Fatalf("got %+v, %v", w.got, w.err)
	}
	if last := l.helpers[1].Messages; last[len(last)-1].Parts[0].Text != "Second." {
		t.Errorf("the follow-up's turn was given %+v", last[len(last)-1])
	}
}

// HRN-023: stopping a helper cancels its turn, and the wait returns it as stopped.
func TestHelperStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	l := &lead{gate: make(chan struct{})}
	defer close(l.gate)
	parent := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Take your time."})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the helper at work", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.working == 1 })
	if _, err := sub.Stop(ctx, h.SessionID); err != nil {
		t.Fatal(err)
	}
	got, err := sub.Wait(ctx, nil, false, 10*time.Second)
	if err != nil || got[0].State != harness.HelperStopped {
		t.Fatalf("got %+v, %v", got, err)
	}
	until(t, "the helper's turn to end", func() bool { return !e.turnRunning(h.SessionID) })
}

// HRN-023: a session sends to, waits for and stops only its own helpers: not another
// session's, not a review, not one archived, not a session that is no helper.
func TestHelpersAreTheirSessionsOwn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	l := &lead{}
	parent := leadSession(t, e, l)
	other := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	theirs, err := sessionSubagents{e: e, sid: other.ID}.Start(ctx, harness.HelperRequest{Description: "Theirs", Prompt: "Hello."})
	if err != nil {
		t.Fatal(err)
	}
	review, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Review: x", ProjectRoot: parent.ProjectRoot, ProviderID: "lead", Model: "m", parent: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.SetTags(ctx, review.ID, []string{ReviewTag})
	archived, err := sub.Start(ctx, harness.HelperRequest{Description: "Old", Prompt: "Hello."})
	if err != nil {
		t.Fatal(err)
	}
	sub.Wait(ctx, []string{archived.SessionID}, false, 10*time.Second)
	if err := e.ArchiveSession(ctx, archived.SessionID, true); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"another's": theirs.SessionID, "a review": review.ID, "archived": archived.SessionID, "the parent": parent.ID, "unknown": "ses_none"} {
		if _, err := sub.Send(ctx, id, "More."); err == nil {
			t.Errorf("%s: sent to", name)
		}
		if _, err := sub.Stop(ctx, id); err == nil {
			t.Errorf("%s: stopped", name)
		}
		if _, err := sub.Wait(ctx, []string{id}, false, time.Second); err == nil {
			t.Errorf("%s: waited for", name)
		}
	}
}

// HRN-023: the built-in agent sends a follow-up and stops a helper through its tools.
func TestHelperToolsFollowUpAndStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "A", "prompt": "First."})},
		{call("w1", "wait_helpers", map[string]any{})},
		{call("f1", "send_helper", map[string]any{"helper": "$helper", "message": "Second."})},
		{call("w2", "wait_helpers", map[string]any{"helpers": []string{"$helper"}})},
		{call("x1", "stop_helper", map[string]any{"helper": "$helper"})},
	}}
	parent := leadSession(t, e, l)
	e.Prompt(ctx, parent.ID, "Go.")
	waitIdle(t, e, ch, parent.ID)
	evs, _ := e.Events(ctx, parent.ID, 0, 0)
	all, _ := json.Marshal(evs)
	if !strings.Contains(string(all), "The helpers say: ") || !strings.Contains(string(all), "Answer to: Second.") {
		t.Errorf("the parent's transcript:\n%s", all)
	}
	if strings.Count(string(all), `\"status\":\"failed\"`) > 0 {
		t.Errorf("a helper tool failed:\n%s", all)
	}
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 1 {
		t.Errorf("%d helper sessions", n)
	}
}

// HRN-023: in ask mode starting a helper asks, on the parent's session and on the
// agent's own tool card, saying which model and mode the helper would get; the
// helper exists only once allowed. The request is in Needs attention like any.
func TestStartingAHelperAsks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{steps: [][]provider.Part{{call("s1", "start_helper", map[string]any{"description": "Count Go files", "prompt": "Count the Go files."})}}}
	parent := askingLeadSession(t, e, l, "ask")
	e.Prompt(ctx, parent.ID, "Go.")
	asked := helperAsked(t, e, parent.ID)
	if asked.ToolCallID != "s1" || asked.Kind != permission.KindOther || !strings.Contains(asked.Detail, "m") || !strings.Contains(asked.Detail, "ask mode") || !strings.Contains(asked.Detail, "Count the Go files.") {
		t.Errorf("asked %+v", asked)
	}
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 0 {
		t.Fatalf("%d helpers before it was allowed", n)
	}
	items, err := e.Attention(ctx)
	if err != nil || !slices.ContainsFunc(items, func(a AttentionItem) bool {
		return a.Session.ID == parent.ID && slices.ContainsFunc(a.Requests, func(r permission.Request) bool { return r.ID == asked.ID })
	}) {
		t.Errorf("Needs attention: %+v, %v", items, err)
	}
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, parent.ID)
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 1 {
		t.Errorf("%d helpers once allowed", n)
	}
}

// HRN-023: allowed for the session, a second start does not ask.
func TestAHelperAllowedForTheSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "A", "prompt": "First."})},
		{call("s2", "start_helper", map[string]any{"description": "B", "prompt": "Second."})},
	}}
	parent := askingLeadSession(t, e, l, "ask")
	e.Prompt(ctx, parent.ID, "Go.")
	asked := helperAsked(t, e, parent.ID)
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "allow_always", Scope: string(permission.ScopeSession)}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, parent.ID)
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 2 {
		t.Errorf("%d helpers", n)
	}
	evs, _ := e.Events(ctx, parent.ID, 0, 0)
	n := 0
	for _, ev := range evs {
		if ev.Type == event.PermissionRequested && strings.Contains(string(ev.Data), `"tool":"helper:`) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// HRN-023: denied, no helper exists and the agent is told so, with the user's reason.
func TestADeniedHelper(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{steps: [][]provider.Part{{call("s1", "start_helper", map[string]any{"description": "A", "prompt": "First."})}}}
	parent := askingLeadSession(t, e, l, "ask")
	e.Prompt(ctx, parent.ID, "Go.")
	asked := helperAsked(t, e, parent.ID)
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "reject_once", Reason: "not now"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, parent.ID)
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 0 {
		t.Errorf("%d helpers", n)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// The model's last call saw the tool's result.
	evs, _ := e.Events(ctx, parent.ID, 0, 0)
	all, _ := json.Marshal(evs)
	if !strings.Contains(string(all), "denied") || !strings.Contains(string(all), "not now") {
		t.Errorf("the agent was not told: %s", all)
	}
}

// HRN-023: a deny rule for helpers refuses a start without asking, in every mode.
func TestADenyRuleRefusesHelpers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if err := e.AddRule(permission.Rule{Effect: permission.Deny, Tool: permission.HelperTool + ":*"}); err != nil {
		t.Fatal(err)
	}
	cfg := e.Config()
	cfg.Permissions.AllowBypass = true
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"ask", "accept_edits", "plan", "bypass"} {
		parent := askingLeadSession(t, e, &lead{}, "ask")
		if _, err := e.SetProjectTrust(ctx, parent.ProjectRoot, true); err != nil {
			t.Fatal(err)
		}
		if err := e.SetMode(ctx, parent.ID, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := (sessionSubagents{e: e, sid: parent.ID}).Start(ctx, harness.HelperRequest{Description: "A", Prompt: "First."}); err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("%s: %v", mode, err)
		}
		if n := len(e.subagentsOf(ctx, parent.ID)); n != 0 {
			t.Errorf("%s: %d helpers", mode, n)
		}
		if p := e.PendingPermissions(); len(p) != 0 {
			t.Errorf("%s: asked %+v", mode, p)
		}
	}
}

// HRN-023: a planning parent's start asks, and its helper only reads.
func TestAPlanningParentsHelperAsksAndOnlyReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := askingLeadSession(t, e, &lead{}, "plan")
	sub := sessionSubagents{e: e, sid: parent.ID}
	type started struct {
		h   harness.Helper
		err error
	}
	done := make(chan started, 1)
	go func() {
		h, err := sub.Start(ctx, harness.HelperRequest{Description: "Survey", Prompt: "Look around."})
		done <- started{h, err}
	}()
	asked := helperAsked(t, e, parent.ID)
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	s := <-done
	if s.err != nil || s.h.Mode != permission.ModePlan {
		t.Fatalf("started %+v, %v", s.h, s.err)
	}
}

// cheapProfile adds a provider "small" on a lead of its own and a built-in profile
// "cheap" on it, in mode.
func cheapProfile(t *testing.T, e *Engine, mode string) *lead {
	t.Helper()
	small := &lead{}
	e.mu.Lock()
	e.providers.built["small"] = &configuredProvider{cfg: config.Provider{ID: "small", Name: "Small", Type: "scripted"}, p: small}
	e.mu.Unlock()
	if _, err := e.SaveProfile(config.Profile{ID: "cheap", Name: "Cheap", Description: "A small model for searches.", Provider: "small", Model: "tiny", Mode: mode}); err != nil {
		t.Fatal(err)
	}
	return small
}

// HRN-023: a helper started with a profile runs that profile's agent and model, and
// the start's card says so; with none it is the parent's. The start tool lists the
// profiles, and an unknown one is refused with the list.
func TestAHelperOnAnotherProfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	small := cheapProfile(t, e, "")
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "Search", "prompt": "Find it.", "profile": "cheap"})},
		{call("w1", "wait_helpers", map[string]any{})},
	}}
	parent := askingLeadSession(t, e, l, "ask")
	e.Prompt(ctx, parent.ID, "Go.")
	asked := helperAsked(t, e, parent.ID)
	if asked.Tool != "helper:cheap" || !strings.Contains(asked.Detail, "Cheap") || !strings.Contains(asked.Detail, "tiny") {
		t.Errorf("asked %+v", asked)
	}
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, parent.ID)
	helpers := e.subagentsOf(ctx, parent.ID)
	if len(helpers) != 1 || helpers[0].ProfileID != "cheap" || helpers[0].ProviderID != "small" || helpers[0].Model != "tiny" {
		t.Fatalf("helpers = %+v", helpers)
	}
	small.mu.Lock()
	if len(small.helpers) != 1 {
		t.Errorf("the cheap profile's model answered %d times", len(small.helpers))
	}
	small.mu.Unlock()
	if !strings.Contains(parentSaw(t, e, parent.ID), "Answer to: Find it.") {
		t.Error("the helper's answer did not reach the parent")
	}
	// The start tool, as the parent's model was offered it, names the profiles.
	l.mu.Lock()
	tools := l.seen[0].Tools
	l.mu.Unlock()
	i := slices.IndexFunc(tools, func(t provider.ToolSpec) bool { return t.Name == "start_helper" })
	if i < 0 || !strings.Contains(tools[i].Description, "cheap") || !strings.Contains(tools[i].Description, "A small model for searches.") || !strings.Contains(tools[i].Description, config.DefaultProfileID) {
		t.Errorf("start_helper says: %+v", tools[max(i, 0)])
	}

	allowHelpers(t, e, parent.ID)
	sub := sessionSubagents{e: e, sid: parent.ID}
	if _, err := sub.Start(ctx, harness.HelperRequest{Description: "X", Prompt: "Y", Profile: "nobody"}); err == nil || !strings.Contains(err.Error(), "cheap") || !strings.Contains(err.Error(), config.DefaultProfileID) {
		t.Errorf("an unknown profile: %v", err)
	}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "Same", Prompt: "Hello."})
	if err != nil {
		t.Fatal(err)
	}
	if ses, _ := e.store.GetSession(ctx, h.SessionID); ses.ProfileID != parent.ProfileID || ses.ProviderID != "lead" {
		t.Errorf("a helper with no profile named is on %s, %s", ses.ProfileID, ses.ProviderID)
	}
}

// HRN-023: a helper's mode is the parent's or its profile's, whichever is tighter.
// Unattended only where the user chose it is TestSubagentsBypassOnlyByChoice's.
func TestAHelpersModeIsNeverLooserThanItsParent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cheapProfile(t, e, "plan")
	if _, err := e.SaveProfile(config.Profile{ID: "loose", Name: "Loose", Provider: "small", Model: "tiny", Mode: "accept_edits"}); err != nil {
		t.Fatal(err)
	}
	modeOf := func(parentMode, profile string) string {
		t.Helper()
		parent := askingLeadSession(t, e, &lead{}, parentMode)
		allowHelpers(t, e, parent.ID)
		h, err := (sessionSubagents{e: e, sid: parent.ID}).Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Hello.", Profile: profile})
		if err != nil {
			t.Fatal(err)
		}
		return string(h.Mode)
	}
	if m := modeOf("ask", "cheap"); m != "plan" {
		t.Errorf("a planning profile under an asking parent: %s", m)
	}
	if m := modeOf("plan", "loose"); m != "plan" {
		t.Errorf("a loose profile under a planning parent: %s", m)
	}
	if m := modeOf("ask", "loose"); m != "ask" {
		t.Errorf("an accept-edits profile under an asking parent: %s", m)
	}
	if m := modeOf("accept_edits", ""); m != "accept_edits" {
		t.Errorf("the parent's own profile: %s", m)
	}
}

// HRN-023: a follow-up runs in the parent's mode when the parent was tightened after the
// helper started. A helper started under accept-edits wrote files for a parent since put
// in plan mode, unasked (review of 2026-12-23). The user's choice for the session's
// helpers stands, but not under a parent that plans.
func TestAFollowUpIsNeverLooserThanItsParent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	followUp := func(chosen permission.Mode, now string) string {
		t.Helper()
		parent := askingLeadSession(t, e, &lead{}, "accept_edits")
		allowHelpers(t, e, parent.ID)
		sub := sessionSubagents{e: e, sid: parent.ID}
		if chosen != "" {
			if err := sub.Choose(ctx, harness.SubagentChoice{Provider: parent.ProviderID, Model: parent.Model, Mode: chosen}); err != nil {
				t.Fatal(err)
			}
		}
		h, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Hello."})
		if err != nil {
			t.Fatal(err)
		}
		if h.Mode != permission.ModeAcceptEdits {
			t.Fatalf("started in %s mode", h.Mode)
		}
		if _, err := sub.Wait(ctx, nil, false, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := e.SetMode(ctx, parent.ID, now); err != nil {
			t.Fatal(err)
		}
		if _, err := sub.Send(ctx, h.SessionID, "More."); err != nil {
			t.Fatal(err)
		}
		e.mu.Lock()
		r := e.runtimes[h.SessionID]
		e.mu.Unlock()
		ses, _ := e.store.GetSession(ctx, h.SessionID)
		if r != nil && string(r.hs.Mode()) != ses.Mode {
			t.Errorf("the helper says %s and its agent runs in %s", ses.Mode, r.hs.Mode())
		}
		return ses.Mode
	}
	for _, c := range []struct {
		chosen    permission.Mode
		now, want string
	}{
		{"", "plan", "plan"},
		{"", "ask", "ask"},
		{"", "accept_edits", "accept_edits"},
		{permission.ModeAcceptEdits, "ask", "accept_edits"},
		{permission.ModeAcceptEdits, "plan", "plan"},
	} {
		if got := followUp(c.chosen, c.now); got != c.want {
			t.Errorf("the parent now in %s, the user's choice %q: the follow-up runs in %s, want %s", c.now, c.chosen, got, c.want)
		}
	}
}

// Audit #51: a helper of a planning session could run on an external agent with no
// read-only mode the app can set, whose own tools change files out of the broker's
// sight, while its card said plan mode. It is refused, as a review on one is.
func TestAPlanningHelperNeedsTheAgentsPlanMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	exe, _ := os.Executable()
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
		[]byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), 0o600)
	e := openTest(t, dir)
	defer e.Close()
	approvePending(t, e)
	if _, err := e.SaveProfile(config.Profile{ID: "ext", Name: "Ext", Harness: "ref"}); err != nil {
		t.Fatal(err)
	}
	parent := askingLeadSession(t, e, &lead{}, "plan")
	allowHelpers(t, e, parent.ID)
	sub := sessionSubagents{e: e, sid: parent.ID}
	_, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Hello.", Profile: "ext"})
	if err == nil || !strings.Contains(err.Error(), "plan entry") {
		t.Errorf("a planning helper on an agent with no plan mode: %v", err)
	}
	if helpers := e.subagentsOf(ctx, parent.ID); len(helpers) != 0 {
		t.Errorf("helpers = %+v", helpers)
	}
	// Nor does one started before the parent planned get a follow-up.
	if err := e.SetMode(ctx, parent.ID, "ask"); err != nil {
		t.Fatal(err)
	}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Hello.", Profile: "ext"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetMode(ctx, parent.ID, "plan"); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.Send(ctx, h.SessionID, "More."); err == nil || !strings.Contains(err.Error(), "plan entry") {
		t.Errorf("a follow-up to it under a planning parent: %v", err)
	}
}

// HRN-023: the parent's session rules are the helper's from its start, so a command
// allowed for the parent's session does not ask in the helper.
func TestAHelperHasItsParentsSessionRules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := leadSession(t, e, &lead{})
	if err := e.AddSessionRule(parent.ID, permission.Rule{Effect: permission.Allow, Tool: "shell", Command: "echo hi"}); err != nil {
		t.Fatal(err)
	}
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "Echo", Prompt: "Run echo."})
	if err != nil {
		t.Fatal(err)
	}
	got, err := sub.Wait(ctx, nil, false, 10*time.Second)
	if err != nil || got[0].State != harness.HelperDone {
		t.Fatalf("got %+v, %v; asked %+v", got, err, e.PendingPermissions())
	}
	evs, _ := e.Events(ctx, h.SessionID, 0, 0)
	if !slices.ContainsFunc(evs, func(ev event.Event) bool {
		return ev.Type == event.PermissionDecided && strings.Contains(string(ev.Data), `"actor":"rule"`)
	}) {
		all, _ := json.Marshal(evs)
		t.Errorf("the echo was not allowed by the parent's rule:\n%s", all)
	}
}

// HRN-023, HRN-014: the user's choice of model and mode for the session's helpers holds
// for helpers on the parent's profile, named or not, and not for another profile's.
func TestTheUsersChoiceForHelpersHoldsOnTheParentsProfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cheapProfile(t, e, "")
	parent := leadSession(t, e, &lead{})
	sub := sessionSubagents{e: e, sid: parent.ID}
	if err := sub.Choose(ctx, harness.SubagentChoice{Provider: "small", Model: "chosen", Mode: permission.ModeAcceptEdits}); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"", parent.ProfileID} {
		h, err := sub.Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Hello.", Profile: profile})
		if err != nil {
			t.Fatal(err)
		}
		if h.Model != "chosen" || h.Mode != permission.ModeAcceptEdits {
			t.Errorf("profile %q: on %s in %s mode", profile, h.Model, h.Mode)
		}
	}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "B", Prompt: "Hello.", Profile: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	if h.Model != "tiny" || h.Mode != permission.ModeAcceptEdits {
		t.Errorf("another profile: on %s in %s mode", h.Model, h.Mode)
	}
}

// HRN-023: no more of a session's helpers work at once than sessions.helpersAtOnce;
// a start over it is refused before anything is asked, saying the cap and who works,
// and accepted once one has settled. A value below 1 is not saved.
func TestACapOnHelpersAtOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	cfg := e.Config()
	two := 2
	cfg.Sessions.HelpersAtOnce = &two
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	l := &lead{gate: make(chan struct{})}
	defer close(l.gate)
	parent := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	for _, name := range []string{"Alpha", "Beta"} {
		if _, err := sub.Start(ctx, harness.HelperRequest{Description: name, Prompt: "Hello."}); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "two helpers at work", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.working == 2 })
	// No rule allows it now: a start that asked would wait for an answer.
	if err := e.DeleteSessionRule(parent.ID, permission.Rule{Effect: permission.Allow, Tool: permission.HelperTool + ":*", Scope: permission.ScopeSession}); err != nil {
		t.Fatal(err)
	}
	refused := make(chan error, 1)
	go func() {
		_, err := sub.Start(ctx, harness.HelperRequest{Description: "Gamma", Prompt: "Hello."})
		refused <- err
	}()
	select {
	case err := <-refused:
		if err == nil || !strings.Contains(err.Error(), "2") || !strings.Contains(err.Error(), "Alpha") || !strings.Contains(err.Error(), "Beta") {
			t.Errorf("over the cap: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("a start over the cap asked: %+v", e.PendingPermissions())
	}
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 2 {
		t.Errorf("%d helpers", n)
	}
	allowHelpers(t, e, parent.ID)
	l.gate <- struct{}{}
	until(t, "a helper to settle", func() bool {
		return slices.ContainsFunc(e.helpersOf(ctx, parent.ID), func(h harness.Helper) bool { return h.Settled() })
	})
	if _, err := sub.Start(ctx, harness.HelperRequest{Description: "Gamma", Prompt: "Hello."}); err != nil {
		t.Errorf("with one settled: %v", err)
	}

	zero := 0
	cfg = e.Config()
	cfg.Sessions.HelpersAtOnce = &zero
	if _, err := e.SaveSettings(cfg); err == nil {
		t.Error("a cap of 0 was saved")
	}
}

// HRN-023: a start whose profile a budget holds is refused with the budget's reason,
// before anything is asked.
func TestABudgetHoldsAHelper(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := askingLeadSession(t, e, &lead{}, "ask")
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "m", Input: 1_000_000}}
	cfg.Budgets = []config.Budget{{Period: config.BudgetDay, Amount: 1, ProfileID: parent.ProfileID}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	e.emit(parent.ID, event.UsageUpdate, event.UsageData{InputTokens: 2, Model: "m"})
	refused := make(chan error, 1)
	go func() {
		_, err := (sessionSubagents{e: e, sid: parent.ID}).Start(ctx, harness.HelperRequest{Description: "A", Prompt: "Hello."})
		refused <- err
	}()
	select {
	case err := <-refused:
		if err == nil || !strings.Contains(err.Error(), "is reached") {
			t.Errorf("under a reached budget: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("a start under a reached budget asked: %+v", e.PendingPermissions())
	}
	if n := len(e.subagentsOf(ctx, parent.ID)); n != 0 {
		t.Errorf("%d helpers", n)
	}
}

// reports are the messages the app sent a session to report its helpers.
func reports(t *testing.T, e *Engine, sid string) []string {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range evs {
		if ev.Type != event.UserMessageChunk {
			continue
		}
		var c event.MessageChunk
		if json.Unmarshal(ev.Data, &c) == nil && c.Via == HelpersVia {
			out = append(out, c.Content.Text)
		}
	}
	return out
}

// HRN-023: a parent whose turn ends with a helper working says so; when the helper
// settles with the parent idle, the parent gets one turn with its name, state and
// answer, and the panel's list marks the answer as given.
func TestAHelperReportsToAnIdleParent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{gate: make(chan struct{}), steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "Count Go files", "prompt": "Count the Go files."})},
	}}
	parent := leadSession(t, e, l)
	e.Prompt(ctx, parent.ID, "Go.")
	waitIdle(t, e, ch, parent.ID)
	// Said once the turn is over, just after its end is recorded.
	until(t, "a notice naming the helper still working", func() bool {
		return slices.ContainsFunc(noticesOf(t, e, parent.ID), func(m string) bool { return strings.Contains(m, "Count Go files") })
	})
	close(l.gate)
	until(t, "the report's turn", func() bool { return len(reports(t, e, parent.ID)) == 1 && !e.turnRunning(parent.ID) })
	time.Sleep(300 * time.Millisecond)
	got := reports(t, e, parent.ID)
	if len(got) != 1 || !strings.Contains(got[0], "Count Go files") || !strings.Contains(got[0], "done") || !strings.Contains(got[0], "Answer to: Count the Go files.") {
		t.Errorf("reports = %q", got)
	}
	if !recorded(t, e, parent.ID, "", []string{harness.HelperWorking, harness.HelperDone}) {
		t.Error("the report is not recorded as told")
	}
}

// HRN-023: a helper that settles while its parent's turn runs is not reported then;
// the parent's wait takes it, and nothing follows. Without a wait, the report follows
// the turn as a turn of its own.
func TestAHelperSettlingInAParentsTurn(t *testing.T) {
	t.Parallel()
	for _, waits := range []bool{true, false} {
		ctx := context.Background()
		e := openTest(t, t.TempDir())
		ch, cancel := e.Subscribe()
		hold := make(chan struct{})
		steps := [][]provider.Part{{call("s1", "start_helper", map[string]any{"description": "A", "prompt": "First."})}}
		if waits {
			steps = append(steps, []provider.Part{call("w1", "wait_helpers", map[string]any{})})
		}
		l := &lead{steps: steps, hold: map[int]chan struct{}{1: hold}}
		parent := leadSession(t, e, l)
		e.Prompt(ctx, parent.ID, "Go.")
		// The parent's second call waits while the helper answers.
		until(t, "the helper's answer", func() bool {
			list := e.helpersOf(ctx, parent.ID)
			return len(list) == 1 && list[0].State == harness.HelperDone
		})
		time.Sleep(200 * time.Millisecond)
		if got := reports(t, e, parent.ID); len(got) != 0 {
			t.Errorf("waits %v: reported during the turn: %q", waits, got)
		}
		close(hold)
		waitIdle(t, e, ch, parent.ID)
		want := 1
		if waits {
			want = 0
		}
		until(t, "the parent idle", func() bool { return !e.turnRunning(parent.ID) })
		time.Sleep(500 * time.Millisecond)
		until(t, "the parent idle", func() bool { return !e.turnRunning(parent.ID) })
		if got := reports(t, e, parent.ID); len(got) != want {
			t.Errorf("waits %v: %d reports: %q", waits, len(got), got)
		}
		cancel()
		e.Close()
	}
}

// HRN-023: a helper waiting for the user is reported as waiting, once; answered, its
// end is reported as well.
func TestAHelperWaitingForTheUserIsReportedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := leadSession(t, e, &lead{})
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "Write", Prompt: "Write a file."})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the report that it waits", func() bool { return len(reports(t, e, parent.ID)) == 1 && !e.turnRunning(parent.ID) })
	time.Sleep(300 * time.Millisecond)
	if got := reports(t, e, parent.ID); len(got) != 1 || !strings.Contains(got[0], "waiting") {
		t.Fatalf("reports = %q", got)
	}
	for _, p := range e.PendingPermissions() {
		if p.SessionID == h.SessionID {
			if err := e.Decide(DecideRequest{RequestID: p.ID, OptionID: "allow_once"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	until(t, "the report that it is done", func() bool { return len(reports(t, e, parent.ID)) == 2 && !e.turnRunning(parent.ID) })
	time.Sleep(300 * time.Millisecond)
	if got := reports(t, e, parent.ID); len(got) != 2 || !strings.Contains(got[1], "Written.") {
		t.Errorf("reports = %q", got)
	}
}

// HRN-023: the app stopped under a working helper: started again, the parent is told
// once that the helper stopped.
func TestAHelperCutOffIsReportedOnceAfterARestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
	e, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1, ScheduleInterval: -1, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	l := &lead{gate: make(chan struct{})}
	parent := leadSession(t, e, l)
	if _, err := (sessionSubagents{e: e, sid: parent.ID}).Start(ctx, harness.HelperRequest{Description: "Slow", Prompt: "Take your time."}); err != nil {
		t.Fatal(err)
	}
	until(t, "the helper at work", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.working == 1 })
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	e2, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, WatchInterval: -1, ScheduleInterval: -1, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	l2 := &lead{}
	e2.mu.Lock()
	e2.providers.built["lead"] = &configuredProvider{cfg: config.Provider{ID: "lead", Name: "lead", Type: "scripted"}, p: l2}
	e2.mu.Unlock()
	e2.restoreHelpers(ctx)
	e2.restoreHelpers(ctx)
	until(t, "the report", func() bool { return len(reports(t, e2, parent.ID)) == 1 && !e2.turnRunning(parent.ID) })
	time.Sleep(300 * time.Millisecond)
	if got := reports(t, e2, parent.ID); len(got) != 1 || !strings.Contains(got[0], "stopped") {
		t.Errorf("reports = %q", got)
	}
}

// HRN-023: an external agent's session gets the app's own server for its helper
// tools, this program run as helper-mcp with the socket and the session; not a
// helper's session, not one in a container, not one whose profile turns helpers off,
// and none while the socket is not served.
func TestTheAppsHelperServerForAnAgentsSession(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.hookProgram = "/apps/freeloop"
	ses := session.Session{ID: "ses_1"}
	local, docker := config.Environment{Kind: "local"}, config.Environment{Kind: "docker"}
	on, off := config.Profile{ID: "p"}, config.Profile{ID: "q", Helpers: new(bool)}
	if _, ok := e.helperServer(ses, on, local); ok {
		t.Error("a server while the socket is not served")
	}
	e.SetHeadlessSocket("/tmp/fl/s.sock")
	got, ok := e.helperServer(ses, on, local)
	if !ok || !got.Own || got.Name != harness.HelperServer || got.Command != "/apps/freeloop" || !slices.Equal(got.Args, []string{HelperMCPArg, "/tmp/fl/s.sock", "ses_1"}) {
		t.Errorf("server = %+v, %v", got, ok)
	}
	if _, ok := e.helperServer(session.Session{ID: "ses_2", ParentID: "ses_1"}, on, local); ok {
		t.Error("a helper was given the server")
	}
	if _, ok := e.helperServer(ses, on, docker); ok {
		t.Error("a container's session was given the server")
	}
	if _, ok := e.helperServer(ses, off, local); ok {
		t.Error("a profile with helpers off was given the server")
	}
	servers := e.agentServers(ses, on, local)
	if n := len(servers); n != 1 || !servers[0].Own {
		t.Errorf("the agent's servers: %+v", servers)
	}
}

// HRN-023: a profile with helpers off gives the built-in agent no helper tools, and
// the socket's calls for its sessions are refused.
func TestAProfileTurnsHelpersOff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	l := &lead{}
	e.mu.Lock()
	e.providers.built["lead"] = &configuredProvider{cfg: config.Provider{ID: "lead", Name: "lead", Type: "scripted"}, p: l}
	e.mu.Unlock()
	if _, err := e.SaveProfile(config.Profile{ID: "solo", Name: "Solo", Provider: "lead", Model: "m", Helpers: new(bool)}); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Solo", ProjectRoot: t.TempDir(), ProfileID: "solo"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "Hello.")
	waitIdle(t, e, ch, ses.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	// Offered no helper tools, the lead answers as a helper does.
	if len(l.seen) != 0 || len(l.helpers) != 1 || slices.ContainsFunc(l.helpers[0].Tools, func(t provider.ToolSpec) bool {
		return t.Name == "start_helper" || t.Name == "task"
	}) {
		t.Errorf("a profile with helpers off was offered helper tools")
	}
	if _, err := e.StartHelper(ctx, ses.ID, harness.HelperRequest{Description: "A", Prompt: "B"}); err == nil || !strings.Contains(err.Error(), "turns helpers off") {
		t.Errorf("a start through the socket: %v", err)
	}
}

// HRN-023: a queued task whose session's turn ends with a helper working is still
// running; it is done once the helper has settled and the turn that reports it has
// ended.
func TestAQueuedTaskWaitsForItsHelpers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	l := &lead{gate: make(chan struct{}), steps: [][]provider.Part{
		{call("s1", "start_helper", map[string]any{"description": "Look", "prompt": "Look around."})},
	}}
	e.mu.Lock()
	e.providers.built["lead"] = &configuredProvider{cfg: config.Provider{ID: "lead", Name: "lead", Type: "scripted"}, p: l}
	e.mu.Unlock()
	if _, err := e.SaveProfile(config.Profile{ID: "lead", Name: "Lead", Provider: "lead", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: permission.HelperTool + ":*"}); err != nil {
		t.Fatal(err)
	}
	q, err := e.AddTask(config.Task{Prompt: "Go.", ProjectRoot: root, ProfileID: "lead"})
	if err != nil {
		t.Fatal(err)
	}
	task := q.Tasks[len(q.Tasks)-1]
	state := func() (string, string) {
		e.runQueue(ctx, time.Now())
		q, _ := e.Queue()
		for _, x := range q.Tasks {
			if x.ID == task.ID {
				return x.State, x.SessionID
			}
		}
		return "", ""
	}
	var sid string
	until(t, "the task's turn to end with its helper working", func() bool {
		_, sid = state()
		if sid == "" {
			return false
		}
		list := e.helpersOf(ctx, sid)
		return len(list) == 1 && list[0].State == harness.HelperWorking && !e.turnRunning(sid)
	})
	time.Sleep(200 * time.Millisecond)
	if s, _ := state(); s != config.TaskRunning {
		t.Fatalf("with its helper working the task is %s", s)
	}
	close(l.gate)
	until(t, "the task to be done", func() bool { s, _ := state(); return s == config.TaskDone })
	if got := reports(t, e, sid); len(got) != 1 {
		evs, _ := e.Events(ctx, sid, 0, 0)
		var seen []string
		for _, ev := range evs {
			seen = append(seen, fmt.Sprintf("%s %.90s", ev.Type, ev.Data))
		}
		t.Errorf("the task was done with %d reports:\n%s", len(got), strings.Join(seen, "\n"))
	}
}

// HRN-023: an AFK run does not review an issue while the helper its session started
// is not done, here waiting for the user; once it is, the run goes on, and the run's
// cost counts the helper with the issue.
func TestAnAFKRunWaitsForAnIssuesHelper(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkProject(t, openTest(t, t.TempDir()))
	defer e.Close()
	independent(t, root, scripted.HelperMarker, "")
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: permission.HelperTool + ":*"}); err != nil {
		t.Fatal(err)
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	// The helper asks the user; the issue's session ends its turn meanwhile.
	var asked permission.Request
	until(t, "the helper's question", func() bool {
		e.KickRuns()
		for _, p := range e.PendingPermissions() {
			if ses, err := e.store.GetSession(ctx, p.SessionID); err == nil && ses.ParentID != "" {
				asked = p
				return true
			}
		}
		return false
	})
	issue := runNow(t, e, run.ID).Steps[0]
	until(t, "the issue's turn to end", func() bool { e.KickRuns(); return issue.SessionID != "" && !e.turnRunning(issue.SessionID) })
	time.Sleep(300 * time.Millisecond)
	for i := 0; i < 5; i++ {
		e.KickRuns()
		time.Sleep(50 * time.Millisecond)
	}
	if s := runNow(t, e, run.ID).Steps[0]; s.State != config.StepWorking || s.ReviewID != "" {
		t.Fatalf("with its helper waiting the issue is %s, reviewed by %q", s.State, s.ReviewID)
	}
	// The app tells the session that its helper waits, a turn of its own; after it nobody works.
	until(t, "the run to wait for the user", func() bool { return !e.runGoesOn(ctx, time.Now()) })
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "decline"}); err != nil {
		t.Fatal(err)
	}
	// The answer is taken a moment later; waitRun fails on a request still listed.
	until(t, "the answer to be taken", func() bool { return len(e.PendingPermissions()) == 0 })
	done := waitRun(t, e, run.ID)
	if done.State != config.RunFinished || done.Steps[0].State != config.StepQA || done.Steps[0].ReviewID == "" {
		t.Fatalf("the run: %+v", done)
	}
	helpers := e.subagentsOf(ctx, done.Steps[0].SessionID)
	var helper string
	for _, h := range helpers {
		if isHelper(h) {
			helper = h.ID
		}
	}
	if helper == "" {
		t.Fatal("no helper")
	}
	e.emit(helper, event.UsageUpdate, event.UsageData{InputTokens: 1_000_000, Model: "pricey"})
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "pricey", Input: 7}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	cost, err := e.RunCost(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(cost.PerIssue, func(c IssueCost) bool { return c.Issue == done.Steps[0].Issue })
	if cost.Issues.Cost < 7 || i < 0 || cost.PerIssue[i].Cost < 7 {
		t.Errorf("the helper's 7 dollars are not in the issue's cost: %+v", cost)
	}
	if w, ok := e.runSessions(ctx)[helper]; !ok || w.issue != done.Steps[0].Issue {
		t.Errorf("the helper is not the run's: %+v, %v", w, ok)
	}
}

// HRN-023: stopping a run stops its sessions' helpers.
func TestStoppingARunStopsItsHelpers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkProject(t, openTest(t, t.TempDir()))
	defer e.Close()
	independent(t, root, scripted.HelperMarker, "")
	if err := e.AddRule(permission.Rule{Effect: permission.Allow, Tool: permission.HelperTool + ":*"}); err != nil {
		t.Fatal(err)
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	var helper string
	until(t, "the helper's question", func() bool {
		e.KickRuns()
		for _, p := range e.PendingPermissions() {
			if ses, err := e.store.GetSession(ctx, p.SessionID); err == nil && ses.ParentID != "" {
				helper = ses.ID
				return true
			}
		}
		return false
	})
	if _, err := e.StopAFK(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the helper to stop", func() bool {
		for _, p := range e.PendingPermissions() {
			if p.SessionID == helper {
				return false
			}
		}
		return !e.turnRunning(helper)
	})
}

// HRN-023: a helper's request in Needs attention, a question in a form included,
// names the session it works for; the session's helpers' cost is priced apart, for
// its cost line.
func TestAHelpersRequestNamesItsParent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := leadSession(t, e, &lead{})
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, harness.HelperRequest{Description: "Write", Prompt: "Write a file."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sub.Wait(ctx, nil, false, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	items, err := e.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(items, func(a AttentionItem) bool { return a.Session.ID == h.SessionID })
	if i < 0 || items[i].Parent == nil || items[i].Parent.ID != parent.ID || items[i].Parent.Title != "Lead" {
		t.Fatalf("Needs attention: %+v", items)
	}
	if j := slices.IndexFunc(items, func(a AttentionItem) bool { return a.Session.ID == parent.ID }); j >= 0 && items[j].Parent != nil {
		t.Errorf("the parent is named a helper: %+v", items[j])
	}

	// A question in a form, as ask_user puts one.
	asker := leadSession(t, e, &lead{})
	q, err := (sessionSubagents{e: e, sid: asker.ID}).Start(ctx, harness.HelperRequest{Description: "Ask", Prompt: "Ask me."})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the form", func() bool {
		items, _ := e.Attention(ctx)
		return slices.ContainsFunc(items, func(a AttentionItem) bool {
			return a.Session.ID == q.SessionID && len(a.Requests) == 1 && a.Requests[0].Form != nil && a.Parent != nil && a.Parent.ID == asker.ID
		})
	})

	// The helpers' cost, priced apart from the session's own.
	e.emit(h.SessionID, event.UsageUpdate, event.UsageData{InputTokens: 1_000_000, Model: "pricey"})
	cfg := e.Config()
	cfg.Prices = []config.Price{{Model: "pricey", Input: 3}}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	cost, err := e.HelpersCost(ctx, parent.ID)
	if err != nil || cost.Helpers != 1 || cost.Cost < 3 {
		t.Errorf("helpers' cost = %+v, %v", cost, err)
	}
	if none, err := e.HelpersCost(ctx, asker.ID); err != nil || none.Helpers != 1 || none.Cost != 0 {
		t.Errorf("a helper with no use: %+v, %v", none, err)
	}
}

// HRN-023: the demo agent's [helpers] prompt starts two helpers on the demo, waits for
// them and says what they found, as the app check drives it.
func TestTheDemoStartsTwoHelpers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	ses, _ := demoSession(t, e, "Check helpers", "ask")
	allowHelpers(t, e, ses.ID)
	e.Prompt(ctx, ses.ID, scripted.HelpersPrompt+" look around")
	waitIdle(t, e, ch, ses.ID)
	saw := parentSaw(t, e, ses.ID)
	if !strings.Contains(saw, "Both helpers are done") || strings.Count(saw, "Looked around: nothing needs changing.") < 2 {
		t.Errorf("the demo's transcript:\n%s", saw)
	}
	if n := len(e.subagentsOf(ctx, ses.ID)); n != 2 {
		t.Errorf("%d helpers", n)
	}
}
