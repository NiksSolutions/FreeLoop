package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// lead, as the parent, plays the steps it was given, one per call of the model, the
// last repeating what the tool before it returned; as a helper (offered no helper
// tools) it answers with its own prompt, once gate lets it, and counts those at work;
// told to write a file, it writes one first, which asks.
type lead struct {
	steps [][]provider.Part
	gate  chan struct{}

	mu      sync.Mutex
	at      int
	working int
	most    int
	helpers []provider.ChatRequest
}

func (l *lead) ID() string                                               { return "lead" }
func (l *lead) Type() provider.Type                                      { return provider.TypeScripted }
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
		default:
			msg.Parts = []provider.Part{{Type: provider.PartText, Text: "Answer to: " + last.Text}}
		}
	} else {
		l.mu.Lock()
		at := l.at
		l.at++
		l.mu.Unlock()
		if at < len(l.steps) {
			msg.Parts = l.steps[at]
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

// call is one tool call of a step.
func call(id, name string, input map[string]any) provider.Part {
	in, _ := json.Marshal(input)
	return provider.Part{Type: provider.PartToolUse, ToolCallID: id, ToolName: name, Input: in}
}

// leadSession is a session on l in a fresh project.
func leadSession(t *testing.T, e *Engine, l *lead) session.Session {
	t.Helper()
	e.mu.Lock()
	e.providers.built["lead"] = &configuredProvider{cfg: config.Provider{ID: "lead", Name: "lead", Type: "scripted"}, p: l}
	e.mu.Unlock()
	parent, err := e.CreateSession(context.Background(), CreateSessionRequest{Title: "Lead", ProjectRoot: t.TempDir(), ProviderID: "lead", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	return parent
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

// until waits for ok.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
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
	waitIdle(t, ch, parent.ID)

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
		var states []string
		for _, d := range helperEvents(t, e, parent.ID) {
			if d.SessionID == h.ID {
				states = append(states, d.State)
				if d.Name != strings.TrimPrefix(h.Title, "Helper: ") {
					t.Errorf("name = %q", d.Name)
				}
			}
		}
		if !slices.Equal(states, []string{harness.HelperWorking, harness.HelperDone}) {
			t.Errorf("%s: recorded as %q", h.Title, states)
		}
	}
}

// HRN-023: a wait for named helpers returns when all have settled, a wait for any
// when one has, and at its timeout it says who still works.
func TestHelpersWait(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	l := &lead{gate: make(chan struct{})}
	parent := leadSession(t, e, l)
	sub := sessionSubagents{e: e, sid: parent.ID}
	a, err := sub.Start(ctx, "A", "First.")
	if err != nil {
		t.Fatal(err)
	}
	b, err := sub.Start(ctx, "B", "Second.")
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
	list, err := sub.List(ctx)
	if err != nil || len(list) != 2 || list[1].Name != "B" || list[1].State != harness.HelperDone {
		t.Errorf("list = %+v, %v", list, err)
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
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	parent := leadSession(t, e, &lead{})
	sub := sessionSubagents{e: e, sid: parent.ID}
	h, err := sub.Start(ctx, "Write", "Write a file.")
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
	var states []string
	for _, d := range helperEvents(t, e, parent.ID) {
		states = append(states, d.State)
	}
	if !slices.Equal(states, []string{harness.HelperWorking, harness.HelperWaiting, harness.HelperWorking, harness.HelperDone}) {
		t.Errorf("recorded as %q", states)
	}
}

// HRN-023: stopping the parent's turn while it waits ends the wait and leaves the
// helpers working.
func TestStoppingAWaitLeavesTheHelpersWorking(t *testing.T) {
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
	waitIdle(t, ch, parent.ID)
	sub := sessionSubagents{e: e, sid: parent.ID}
	if list, err := sub.List(ctx); err != nil || len(list) != 1 || list[0].State != harness.HelperWorking {
		t.Fatalf("after the stop: %+v, %v", list, err)
	}
	close(l.gate)
	if got, err := sub.Wait(ctx, nil, false, 10*time.Second); err != nil || got[0].State != harness.HelperDone {
		t.Fatalf("got %+v, %v", got, err)
	}
}
