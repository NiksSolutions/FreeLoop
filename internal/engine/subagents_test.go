package engine

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// delegator, as the parent, hands a task to a subagent and then repeats
// what came back; as the subagent (offered no task tool), it answers.
type delegator struct {
	mu        sync.Mutex
	childSeen []provider.ChatRequest
}

func (d *delegator) ID() string                                               { return "d" }
func (d *delegator) Type() provider.Type                                      { return provider.TypeScripted }
func (d *delegator) ListModels(context.Context) ([]provider.ModelInfo, error) { return nil, nil }
func (d *delegator) Capabilities(string) provider.ModelCaps {
	return provider.ModelCaps{Source: provider.CapsStatic, Tools: true}
}

func (d *delegator) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	parent := slices.ContainsFunc(req.Tools, func(t provider.ToolSpec) bool { return t.Name == "task" })
	last := req.Messages[len(req.Messages)-1].Parts[0]
	msg := provider.Message{Role: provider.RoleAssistant}
	stop := provider.StopEndTurn
	switch {
	case !parent:
		d.mu.Lock()
		d.childSeen = append(d.childSeen, req)
		d.mu.Unlock()
		msg.Parts = []provider.Part{{Type: provider.PartText, Text: "The project has 3 Go files."}}
	case last.Type == provider.PartToolResult:
		msg.Parts = []provider.Part{{Type: provider.PartText, Text: "The subagent says: " + last.Text}}
	default:
		in, _ := json.Marshal(map[string]string{"description": "Count Go files", "prompt": "Count the Go files in the project."})
		msg.Parts = []provider.Part{{Type: provider.PartToolUse, ToolCallID: "t1", ToolName: "task", Input: in}}
		stop = provider.StopToolUse
	}
	ch := make(chan provider.Event, 1)
	ch <- provider.Event{Type: provider.EventDone, Message: &msg, StopReason: stop}
	close(ch)
	return ch, nil
}

// HRN-014: the task tool runs a subagent in a session of its own, linked
// to the parent, whose final reply comes back as the tool's result; the
// subagent has no task tool; the transcript links to the subagent's.
func TestSubagents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	d := &delegator{}
	e.mu.Lock()
	e.providers.built["d"] = &configuredProvider{cfg: config.Provider{ID: "d", Name: "d", Type: "scripted"}, p: d}
	e.mu.Unlock()
	parent, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Lead", ProjectRoot: t.TempDir(), ProviderID: "d", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	allowHelpers(t, e, parent.ID)
	e.Prompt(ctx, parent.ID, "How many Go files are there?")
	waitIdle(t, e, ch, parent.ID)

	list, _ := e.ListSessions(ctx)
	i := slices.IndexFunc(list, func(s session.Session) bool { return s.ParentID == parent.ID })
	if i < 0 {
		t.Fatalf("no subagent session among %+v", list)
	}
	child := list[i]
	if child.Title != "Helper: Count Go files" || child.ProjectRoot != parent.ProjectRoot {
		t.Errorf("child = %+v", child)
	}
	if len(d.childSeen) != 1 || slices.ContainsFunc(d.childSeen[0].Tools, func(t provider.ToolSpec) bool { return t.Name == "task" }) {
		t.Errorf("the subagent was offered the task tool, or ran %d times", len(d.childSeen))
	}
	evs, _ := e.Events(ctx, parent.ID, 0, 0)
	all, _ := json.Marshal(evs)
	if !strings.Contains(string(all), "freeloop://session/"+child.ID) || !strings.Contains(string(all), "The subagent says: The project has 3 Go files.") {
		t.Errorf("the parent's transcript:\n%s", all)
	}
	if !slices.ContainsFunc(evs, func(ev event.Event) bool {
		return ev.Type == event.PermissionDecided && strings.Contains(string(ev.Data), `"allowed"`)
	}) {
		t.Error("the task call was not decided by the broker")
	}
}

// HRN-014 with SES-010: a worktree session's subagents share its worktree,
// stop when their task returns, and go with it: archiving the session
// archives them and still removes the worktree, deleting it deletes them.
func TestSubagentsGoWithTheirSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	d := &delegator{}
	e.mu.Lock()
	e.providers.built["d"] = &configuredProvider{cfg: config.Provider{ID: "d", Name: "d", Type: "scripted"}, p: d}
	e.mu.Unlock()
	repo := gitRepo(t)
	if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
		t.Fatal(err)
	}
	parent, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Lead", ProjectRoot: repo, ProviderID: "d", Model: "m", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	allowHelpers(t, e, parent.ID)
	e.Prompt(ctx, parent.ID, "How many Go files are there?")
	waitIdle(t, e, ch, parent.ID)
	children := e.subagentsOf(ctx, parent.ID)
	if len(children) != 1 || children[0].Worktree != parent.Worktree {
		t.Fatalf("children = %+v", children)
	}
	child := children[0]
	e.mu.Lock()
	_, live := e.runtimes[child.ID]
	e.mu.Unlock()
	if live {
		t.Error("the subagent's runtime outlived its task")
	}

	if err := e.ArchiveSession(ctx, parent.ID, true); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.store.GetSession(ctx, child.ID); c.Status != session.StatusArchived {
		t.Errorf("the subagent is %s after its session was archived", c.Status)
	}
	if _, err := os.Stat(parent.Worktree); !os.IsNotExist(err) {
		t.Errorf("the worktree stayed: %v", err)
	}
	if err := e.ArchiveSession(ctx, parent.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := e.DeleteSession(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.GetSession(ctx, child.ID); err == nil {
		t.Error("the subagent outlived its deleted session")
	}
}

// picker, as the parent, asks the user what its subagents run on, proposing
// propose, then hands them a task and repeats what came back; as a subagent,
// it answers and notes the model it was asked on.
type picker struct {
	propose map[string]string
	mu      sync.Mutex
	asked   []string // the models the subagents were called on
}

func (p *picker) ID() string          { return "d" }
func (p *picker) Type() provider.Type { return provider.TypeScripted }
func (p *picker) ListModels(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "m"}, {ID: "claude-small-2"}}, nil
}
func (p *picker) Capabilities(string) provider.ModelCaps {
	return provider.ModelCaps{Source: provider.CapsStatic, Tools: true}
}

func (p *picker) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	parent := slices.ContainsFunc(req.Tools, func(t provider.ToolSpec) bool { return t.Name == "task" })
	last := req.Messages[len(req.Messages)-1].Parts[0]
	msg := provider.Message{Role: provider.RoleAssistant}
	stop := provider.StopToolUse
	call := func(id, name string, input any) {
		in, _ := json.Marshal(input)
		msg.Parts = []provider.Part{{Type: provider.PartToolUse, ToolCallID: id, ToolName: name, Input: in}}
	}
	switch {
	case !parent:
		p.mu.Lock()
		p.asked = append(p.asked, req.Model)
		p.mu.Unlock()
		msg.Parts, stop = []provider.Part{{Type: provider.PartText, Text: "Done."}}, provider.StopEndTurn
	case last.Type != provider.PartToolResult:
		call("c1", "configure_subagents", p.propose)
	case last.ToolCallID == "c1":
		call("t1", "task", map[string]string{"description": "Tidy up", "prompt": "Tidy up the project."})
	default:
		msg.Parts, stop = []provider.Part{{Type: provider.PartText, Text: "The subagent says: " + last.Text}}, provider.StopEndTurn
	}
	ch := make(chan provider.Event, 1)
	ch <- provider.Event{Type: provider.EventDone, Message: &msg, StopReason: stop}
	close(ch)
	return ch, nil
}

// subagentForm is the configure_subagents form's schema, as the window reads it.
type subagentFormSchema struct {
	Properties map[string]struct {
		Default string `json:"default"`
		OneOf   []struct {
			Const string `json:"const"`
			Title string `json:"title"`
		} `json:"oneOf"`
	} `json:"properties"`
}

// runPicker prompts a session of p in mode, in a project bypass is allowed
// in when bypass is set, and answers the subagents' form with answer, which
// gets the form and returns the option and answers to send. It returns the
// parent and its one subagent.
func runPicker(t *testing.T, p *picker, mode string, bypass bool, answer func(subagentFormSchema) (string, map[string]any)) (*Engine, session.Session, session.Session) {
	t.Helper()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	t.Cleanup(func() { e.Close() })
	ch, cancel := e.Subscribe()
	defer cancel()
	e.mu.Lock()
	cfg := config.Provider{ID: "d", Name: "Dee", Type: "scripted"}
	e.providers.built["d"] = &configuredProvider{cfg: cfg, p: p}
	e.providers.configs = append(e.providers.configs, cfg)
	e.mu.Unlock()
	root := t.TempDir()
	if bypass {
		c := e.Config()
		c.Permissions.AllowBypass = true
		if _, err := e.SaveSettings(c); err != nil {
			t.Fatal(err)
		}
		if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Lead", ProjectRoot: root, ProviderID: "d", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	allowHelpers(t, e, parent.ID)
	if err := e.SetMode(ctx, parent.ID, mode); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		answered := map[string]bool{}
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
			for _, r := range e.PendingPermissions() {
				if r.Form == nil || answered[r.ID] {
					continue
				}
				answered[r.ID] = true
				var f subagentFormSchema
				if err := json.Unmarshal(r.Form.Schema, &f); err != nil {
					t.Error(err)
				}
				option, answers := answer(f)
				if err := e.Decide(DecideRequest{RequestID: r.ID, OptionID: option, Answers: answers}); err != nil {
					t.Error(err)
				}
			}
		}
	}()
	e.Prompt(ctx, parent.ID, "Have a subagent tidy up.")
	waitIdle(t, e, ch, parent.ID)
	children := e.subagentsOf(ctx, parent.ID)
	if len(children) != 1 {
		t.Fatalf("subagents: %+v", children)
	}
	return e, parent, children[0]
}

// sendDefaults sends the form as it starts.
func sendDefaults(f subagentFormSchema) (string, map[string]any) {
	return "accept", map[string]any{"model": f.Properties["model"].Default, "permissions": f.Properties["permissions"].Default}
}

// parentSaw is the text of the parent's transcript.
func parentSaw(t *testing.T, e *Engine, sid string) string {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := json.Marshal(evs)
	return string(all)
}

// HRN-014: the agent proposes a model and a mode for its subagents, the form starts
// on them, and the subagent runs on what the user sent; the parent hears which.
func TestSubagentsRunOnTheUsersChoice(t *testing.T) {
	t.Parallel()
	p := &picker{propose: map[string]string{"model": "Claude Small 2", "mode": "accept_edits", "reason": "Tidy up."}}
	var offered []string
	e, parent, child := runPicker(t, p, "ask", false, func(f subagentFormSchema) (string, map[string]any) {
		for _, o := range f.Properties["model"].OneOf {
			offered = append(offered, o.Title)
		}
		return sendDefaults(f)
	})
	// The session's own provider first; the test engine has the demo's too.
	if len(offered) < 2 || !slices.Equal(offered[:2], []string{"m (Dee)", "claude-small-2 (Dee)"}) {
		t.Errorf("the form offered %q", offered)
	}
	if child.Model != "claude-small-2" || child.Mode != "accept_edits" || child.ProviderID != "d" {
		t.Errorf("the subagent is on %s/%s in %s mode", child.ProviderID, child.Model, child.Mode)
	}
	if !slices.Equal(p.asked, []string{"claude-small-2"}) {
		t.Errorf("the subagent's model was called as %q", p.asked)
	}
	if saw := parentSaw(t, e, parent.ID); !strings.Contains(saw, "(The subagent ran on claude-small-2 in accept_edits mode.)") {
		t.Errorf("the parent's transcript:\n%s", saw)
	}
}

// HRN-014, SEC-001: bypass is offered for subagents only where it holds, and a
// subagent the user put in it starts in it; without the choice a subagent of a
// session in bypass asks, as before.
func TestSubagentsBypassOnlyByChoice(t *testing.T) {
	t.Parallel()
	var modes []string
	_, _, child := runPicker(t, &picker{propose: map[string]string{"mode": "bypass"}}, "ask", false, func(f subagentFormSchema) (string, map[string]any) {
		for _, o := range f.Properties["permissions"].OneOf {
			modes = append(modes, o.Const)
		}
		return sendDefaults(f)
	})
	if !slices.Equal(modes, []string{"ask", "accept_edits", "plan"}) || child.Mode != "ask" {
		t.Errorf("with bypass off the form offered %q and the subagent is in %s mode", modes, child.Mode)
	}

	_, _, child = runPicker(t, &picker{propose: map[string]string{"mode": "bypass"}}, "ask", true, sendDefaults)
	if child.Mode != "bypass" {
		t.Errorf("the subagent the user put in bypass is in %s mode", child.Mode)
	}

	e, parent, child := runPicker(t, &picker{}, "bypass", true, func(subagentFormSchema) (string, map[string]any) { return "decline", nil })
	if child.Mode != "ask" || child.Model != "m" {
		t.Errorf("a subagent no one chose for is on %s in %s mode", child.Model, child.Mode)
	}
	if saw := parentSaw(t, e, parent.ID); !strings.Contains(saw, "The user chose not to change the subagents") {
		t.Errorf("the decline did not reach the agent:\n%s", saw)
	}
	if err := (sessionSubagents{e: e, sid: parent.ID}).Choose(context.Background(), harness.SubagentChoice{Provider: "d", Model: "m", Mode: permission.ModeAuto}); err == nil {
		t.Error("a subagent was put in auto mode")
	}
}

// HRN-014: while a session plans, its subagents only read, whatever the user chose
// for them later.
func TestSubagentsOfAPlanOnlyRead(t *testing.T) {
	t.Parallel()
	_, _, child := runPicker(t, &picker{propose: map[string]string{"mode": "accept_edits"}}, "plan", false, sendDefaults)
	if child.Mode != "plan" {
		t.Errorf("a subagent of a planning session is in %s mode", child.Mode)
	}
}

// HRN-023: the task tool's start asks as start_helper's does, on its tool card.
func TestTaskAsks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	d := &delegator{}
	e.mu.Lock()
	e.providers.built["d"] = &configuredProvider{cfg: config.Provider{ID: "d", Name: "d", Type: "scripted"}, p: d}
	e.mu.Unlock()
	parent, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Lead", ProjectRoot: t.TempDir(), ProviderID: "d", Model: "m", Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, parent.ID, "How many Go files are there?")
	asked := helperAsked(t, e, parent.ID)
	if asked.ToolCallID != "t1" {
		t.Errorf("asked %+v", asked)
	}
	if err := e.Decide(DecideRequest{RequestID: asked.ID, OptionID: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, parent.ID)
	if len(d.childSeen) != 1 {
		t.Errorf("the subagent ran %d times", len(d.childSeen))
	}
}
