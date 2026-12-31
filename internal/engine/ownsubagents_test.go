package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// family is a session on the reference agent, which starts subagents by itself as a script
// says.
type family struct {
	e    *Engine
	sid  string
	root string
}

// familyOf starts one, with preset what its preset says besides.
func familyOf(t *testing.T, mode string, preset ...string) family {
	t.Helper()
	e, ses := referenceAgentSession(t, t.TempDir(), preset...)
	t.Cleanup(func() { e.Close() })
	if err := e.SetMode(context.Background(), ses.ID, mode); err != nil {
		t.Fatal(err)
	}
	return family{e, ses.ID, ses.ProjectRoot}
}

// hooks sets the user's hooks.
func (f family) hooks(t *testing.T, hooks ...config.Hook) {
	t.Helper()
	c := f.e.Config()
	c.Hooks = hooks
	if _, err := f.e.SaveSettings(c); err != nil {
		t.Fatal(err)
	}
}

// sends has the agent take these steps in a turn.
func (f family) sends(t *testing.T, steps ...acptest.Step) {
	t.Helper()
	if _, err := f.e.Prompt(context.Background(), f.sid, acptest.Script(steps...)); err != nil {
		t.Fatal(err)
	}
}

func (f family) rests(t *testing.T) {
	t.Helper()
	until(t, "the session's turn", func() bool { return !f.e.turnRunning(f.sid) })
}

// sub waits for the session of the subagent the agent knows as id.
func (f family) sub(t *testing.T, id string) (ses session.Session) {
	t.Helper()
	until(t, "the session of "+id, func() bool {
		var err error
		ses, err = f.e.store.Subagent(context.Background(), f.sid, id)
		return err == nil
	})
	return ses
}

// lines is a transcript in short, a line for each event a test here is about.
func (f family) lines(t *testing.T, sid string) (out []string) {
	t.Helper()
	evs, err := f.e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		var d struct {
			Status, StopReason, Message, Title, Via, Outcome, Event string
			Content                                                 json.RawMessage
			Subagent                                                *permission.Subagent
		}
		json.Unmarshal(ev.Data, &d)
		var text struct{ Text string }
		json.Unmarshal(d.Content, &text)
		by := ""
		if d.Subagent != nil {
			by = " by " + d.Subagent.Name
		}
		switch ev.Type {
		case event.TurnStarted:
			out = append(out, "turn")
		case event.TurnEnded:
			out = append(out, "ended "+d.StopReason)
		case event.SessionStatus:
			out = append(out, "is "+d.Status)
		case event.UserMessageChunk:
			if d.Via == "" {
				text.Text = "the user's"
			}
			out = append(out, strings.TrimSpace(d.Via+" message: "+text.Text))
		case event.AgentMessageChunk:
			if !strings.HasPrefix(text.Text, "mcp: ") {
				out = append(out, "says "+text.Text)
			}
		case event.ToolCall, event.ToolCallUpdate:
			line := []string{"call"}
			for _, w := range []string{d.Title, d.Status, cardLink(d.Content)} {
				if w != "" {
					line = append(line, w)
				}
			}
			out = append(out, strings.Join(line, " "))
		case event.PermissionRequested:
			out = append(out, "asks "+d.Title+by)
		case event.PermissionDecided:
			out = append(out, d.Outcome+by)
		case event.HookRan:
			out = append(out, "hook "+d.Event)
		case event.Notice, event.Error:
			out = append(out, string(ev.Type)+": "+d.Message)
		}
	}
	return out
}

// cardLink is the session a call's content leads to.
func cardLink(content json.RawMessage) string {
	var parts []struct{ Content struct{ URI string } }
	json.Unmarshal(content, &parts)
	for _, p := range parts {
		if to, ok := strings.CutPrefix(p.Content.URI, "freeloop://session/"); ok {
			return "to " + to
		}
	}
	return ""
}

// is waits until a transcript has these lines and no others: a session counts as done, and
// says that it is idle a moment later. It says first where the lines part, since GitHub shows
// the start of what a test says (scripts/gotest-annotate.sh).
func (f family) is(t *testing.T, sid string, want ...string) {
	t.Helper()
	got := f.lines(t, sid)
	for deadline := time.Now().Add(testWait); !slices.Equal(got, want); got = f.lines(t, sid) {
		if time.Now().After(deadline) {
			n := 0
			for n < min(len(got), len(want)) && got[n] == want[n] {
				n++
			}
			t.Errorf("the transcript goes on after line %d with %q, want %q; it is\n  %s", n, got[n:], want[n:], strings.Join(got, "\n  "))
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// has waits until a transcript has this line.
func (f family) has(t *testing.T, sid, line string) {
	t.Helper()
	until(t, "the line "+line, func() bool { return slices.Contains(f.lines(t, sid), line) })
}

// said are the states the session's transcript gives its subagents, which are recorded
// beside its other events.
func (f family) said(t *testing.T) (out []string) {
	t.Helper()
	for _, d := range helperEvents(t, f.e, f.sid) {
		if !d.Own || d.Told {
			t.Errorf("a subagent's state: %+v", d)
		}
		out = append(out, d.Name+" "+d.State)
	}
	return out
}

// says waits until these are the states the session's transcript gives its subagents.
func (f family) says(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(testWait); !slices.Equal(got, want); time.Sleep(10 * time.Millisecond) {
		if got = f.said(t); time.Now().After(deadline) {
			t.Fatalf("the subagents are %q, want %q", got, want)
		}
	}
}

// asked waits for the request of the session.
func (f family) asked(t *testing.T) (r permission.Request) {
	t.Helper()
	until(t, "a request", func() bool {
		if p := f.e.PendingPermissions(); len(p) > 0 {
			r = p[0]
		}
		return r.ID != ""
	})
	return r
}

// HRN-025: a subagent the agent starts by itself has a session under the one it works for,
// which shows what it is told, does and says. The conversation that started it has a call
// that leads there. Told more later it goes on in the same session, whose title the user may
// change. No agent runs in it, so it takes nothing of what another session does.
func TestAnAgentsOwnSubagentHasASession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := familyOf(t, "ask")
	f.sends(t, slices.Concat(
		acptest.Starts("", "c1", "Look", "Sum up notes.txt."),
		[]acptest.Step{acptest.Subagent("", "c1", map[string]any{"title": "Look at the notes"}),
			acptest.Says("c1", "They say hello."), acptest.Ends("", "c1", "end_turn"), acptest.Says("", "It is a greeting.")})...)
	f.rests(t)
	sub, parent := f.sub(t, "c1"), must(f.e.GetSession(ctx, f.sid))(t)
	if sub.ParentID != f.sid || !sub.Subagent || sub.Title != "Subagent: Look at the notes" || sub.HarnessID != "ref" || sub.ProfileID != "ref" ||
		sub.Mode != "ask" || sub.ProjectID != parent.ProjectID || sub.WorkRoot() != parent.WorkRoot() || sub.Status != session.StatusIdle {
		t.Errorf("its session: %+v", sub)
	}
	f.is(t, sub.ID, "turn", "is running", "agent message: Sum up notes.txt.", "says They say hello.", "ended end_turn", "is idle")
	f.is(t, f.sid, "is idle", "is running", "turn", "is running", "message: the user's",
		"call Look in_progress to "+sub.ID, "call to "+sub.ID, "call Look at the notes", "call completed to "+sub.ID,
		"says It is a greeting.", "ended end_turn", "is idle")
	f.says(t, "Look working", "Look at the notes working", "Look at the notes done")

	if md := renderMarkdown(sub, must(f.e.Events(ctx, sub.ID, 0, 0))(t)); !strings.Contains(md, "## The agent, to its subagent\n\nSum up notes.txt.") {
		t.Errorf("exported: %s", md)
	}

	if err := f.e.RenameSession(ctx, sub.ID, "The greeting"); err != nil {
		t.Fatal(err)
	}
	before := len(f.lines(t, sub.ID))
	f.sends(t, acptest.Subagent("", "c1", map[string]any{"title": "Look again", "state": map[string]any{"state": "running"}}),
		acptest.Tells("c1", "", "c1", "again", "And who wrote them?"), acptest.Says("c1", "Nobody signed."), acptest.Ends("", "c1", "end_turn"))
	f.rests(t)
	if got := f.sub(t, "c1"); got.ID != sub.ID || got.Title != "The greeting" {
		t.Errorf("told more, its session is %s, %q", got.ID, got.Title)
	}
	if got := f.lines(t, sub.ID)[before:]; !slices.Equal(got, []string{"turn", "is running", "agent message: And who wrote them?", "says Nobody signed.", "ended end_turn", "is idle"}) {
		t.Errorf("told more, its transcript goes on with %q", got)
	}
	if n := len(f.e.subagentsOf(ctx, f.sid)); n != 1 {
		t.Errorf("one subagent has %d sessions", n)
	}
	f.says(t, "Look working", "Look at the notes working", "Look at the notes done", "Look again done", "Look again working", "Look again done")

	seq := lastSeq(t, f.e, sub.ID)
	_, prompt := f.e.Prompt(ctx, sub.ID, "hello")
	_, fork := f.e.ForkSession(ctx, sub.ID, 0)
	_, handoff := f.e.SwitchProfile(ctx, sub.ID, "ref")
	_, folder := f.e.AddFolder(ctx, sub.ID, t.TempDir())
	for what, err := range map[string]error{"a message": prompt, "a fork": fork, "another agent": handoff,
		"a mode": f.e.SetMode(ctx, sub.ID, "plan"), "an option": f.e.SetSessionOption(ctx, sub.ID, "effort", "high")} {
		if !errors.Is(err, errSubagent) {
			t.Errorf("%s in a subagent's session: %v", what, err)
		}
	}
	if folder == nil || !strings.Contains(folder.Error(), "the session it works for") {
		t.Errorf("a folder in a subagent's session: %v", folder)
	}
	for what, err := range map[string]error{"archived": f.e.ArchiveSession(ctx, sub.ID, true), "deleted": f.e.DeleteSession(ctx, sub.ID)} {
		if !errors.Is(err, errSubagentGoes) {
			t.Errorf("%s alone: %v", what, err)
		}
	}
	if got := lastSeq(t, f.e, sub.ID); got != seq {
		t.Errorf("what was refused is in its transcript: %q", f.lines(t, sub.ID))
	}
}

// HRN-025: what a subagent asks is asked as the session's, which waits with it, and once: in
// the list of requests, in the attention view and as a notice, each naming the subagent.
// Both transcripts have it, the activity report counts it once, and the user's hooks run for
// the call, where it is shown. The list of sessions has the subagent's while it is at work.
func TestASubagentAsksAsItsSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := familyOf(t, "ask")
	f.hooks(t, config.Hook{Event: config.HookPreToolUse, Command: "exit 0"}, config.Hook{Event: config.HookPostToolUse, Command: "exit 0"})
	f.sends(t, slices.Concat(acptest.Starts("", "c1", "Fix the notes", "Fix notes.txt."),
		[]acptest.Step{{On: "c1", Do: "edit the notes"}, acptest.Ends("", "c1", "end_turn")})...)
	r, sub := f.asked(t), f.sub(t, "c1")
	f.has(t, f.sid, "is waiting_permission")
	f.has(t, sub.ID, "is waiting_permission")
	if r.SessionID != f.sid || r.Subagent == nil || *r.Subagent != (permission.Subagent{SessionID: sub.ID, Name: "Fix the notes"}) {
		t.Errorf("the request: %+v by %+v", r, r.Subagent)
	}
	if items, err := f.e.Attention(ctx); err != nil || len(items) != 1 || items[0].Session.ID != f.sid || len(items[0].Requests) != 1 {
		t.Errorf("the attention view: %+v, %v", items, err)
	}
	if got := f.e.CheckQuit(ctx).Working; got != 1 {
		t.Errorf("a quit would stop %d sessions", got)
	}
	listed := func() (ids []string) {
		for _, s := range must(f.e.ListSessions(ctx))(t) {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got := listed(); !slices.Equal(got, []string{sub.ID, f.sid}) {
		t.Errorf("at work, the list is %q", got)
	}
	if err := f.e.Decide(DecideRequest{RequestID: r.ID, OptionID: "yes"}); err != nil {
		t.Fatal(err)
	}
	f.rests(t)
	if got := listed(); !slices.Equal(got, []string{f.sid}) {
		t.Errorf("at rest, the list is %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "notes.txt")); string(b) != "hello edited" {
		t.Errorf("the notes: %q", b)
	}
	f.is(t, sub.ID, "turn", "is running", "agent message: Fix notes.txt.", "call Edit notes.txt", "hook pre_tool_use",
		"asks Edit notes.txt by Fix the notes", "is waiting_permission", "is running", "allowed by Fix the notes",
		"call completed", "hook post_tool_use", "ended end_turn", "is idle")
	f.is(t, f.sid, "is idle", "is running", "turn", "is running", "message: the user's",
		"call Fix the notes in_progress to "+sub.ID, "call to "+sub.ID,
		"asks Edit notes.txt by Fix the notes", "is waiting_permission", "is running", "allowed by Fix the notes",
		"call completed to "+sub.ID, "hook post_tool_use", "ended end_turn", "is idle")
	f.says(t, "Fix the notes working", "Fix the notes waiting", "Fix the notes working", "Fix the notes done")

	asked, notices := 0, []string{}
	for _, sid := range []string{f.sid, sub.ID} {
		evs := must(f.e.Events(ctx, sid, 0, 0))(t)
		for _, c := range foldActivity(evs, 0, 0) {
			if c.Kind == activityAsked || c.Kind == activityDecision {
				asked += int(c.Count)
			}
		}
		for _, ev := range evs {
			if n, ok := f.e.noticeFor(ctx, ev); ok {
				notices = append(notices, n.SessionID+" "+n.Kind+" "+n.Body)
			}
		}
	}
	if asked != 2 {
		t.Errorf("one question and its answer count as %d", asked)
	}
	if want := []string{f.sid + " approval Fix the notes: Edit notes.txt", f.sid + " finished Finished"}; !slices.Equal(notices, want) {
		t.Errorf("notices %q, want %q", notices, want)
	}
}

// EXT-005 with HRN-025: the user's hooks run for each call of a subagent's, and say so where it
// is shown, also for one that has the ID of a call of its agent's, and for one after the turn.
func TestHooksOfASubagentsCalls(t *testing.T) {
	t.Parallel()
	f := familyOf(t, "accept_edits")
	f.hooks(t, config.Hook{Event: config.HookPostToolUse, Match: "edit_file", Command: "echo no >&2; exit 2"})
	call := func(on, title string) acptest.Step {
		return acptest.Step{On: on, Send: map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": title, "kind": "edit", "status": "in_progress"}}
	}
	done := func(on string) acptest.Step {
		return acptest.Step{On: on, Send: map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed"}}
	}
	later, open := acptest.Gate()
	f.sends(t, slices.Concat(acptest.Starts("", "c1", "Look", "Look."),
		[]acptest.Step{call("", "The agent's"), call("c1", "The subagent's"), done(""), done("c1"), acptest.Ends("", "c1", "end_turn"), {Answer: "end_turn"}, later,
			acptest.Subagent("", "c1", map[string]any{"state": map[string]any{"state": "running"}}), call("c1", "A later one"), done("c1"), acptest.Ends("", "c1", "end_turn")})...)
	f.rests(t)
	sub, theirs := f.sub(t, "c1"), f.lines(t, f.sid)
	if i := slices.Index(theirs, "hook post_tool_use"); i < 0 || theirs[i+1] != "notice: A post_tool_use hook objected to The agent's: no" || slices.Contains(theirs[i+1:], "hook post_tool_use") {
		t.Errorf("the session's transcript is\n  %s", strings.Join(theirs, "\n  "))
	}
	open()
	f.is(t, sub.ID, "turn", "is running", "agent message: Look.", "call The subagent's in_progress", "call completed",
		"hook post_tool_use", "notice: A post_tool_use hook objected to The subagent's: no", "ended end_turn", "is idle",
		"turn", "is running", "call A later one in_progress", "call completed",
		"hook post_tool_use", "notice: A post_tool_use hook objected to A later one: no", "ended end_turn", "is idle")
}

// must returns a value a call gave without an error.
func must[T any](v T, err error) func(t *testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// HRN-025: the session's turn lasts until its subagents are done. A message does not wait
// for them: it ends the turn, and the next lasts as long. One is stopped from its own
// session, alone.
func TestATurnLastsAsLongAsItsSubagents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := familyOf(t, "accept_edits")
	working := map[string]any{"title": "Wait", "state": map[string]any{"state": "running"}}
	ends, open := acptest.Gate()
	f.sends(t, slices.Concat(acptest.Starts("", "c1", "Watch", "Watch the build."), []acptest.Step{acptest.Subagent("", "c2", working), acptest.Says("", "It is watched."), {Answer: "end_turn"},
		{On: "c1", Stopped: true}, acptest.Ends("", "c1", "cancelled"), ends, acptest.Ends("", "c2", "end_turn")})...)
	sub, other := f.sub(t, "c1"), f.sub(t, "c2")
	f.has(t, f.sid, "says It is watched.")
	if got := f.e.taskState(ctx, f.sid); got != config.TaskRunning {
		t.Errorf("a queue task of the session is %q while a subagent works", got)
	}
	f.sends(t, acptest.Says("", "All quiet."))
	f.has(t, f.sid, "says All quiet.")
	time.Sleep(300 * time.Millisecond)
	if !f.e.turnRunning(f.sid) || !f.e.helpers.atWork(sub.ID) {
		t.Errorf("a turn runs: %v; the subagent works: %v", f.e.turnRunning(f.sid), f.e.helpers.atWork(sub.ID))
	}
	if err := f.e.Cancel(sub.ID); err != nil {
		t.Fatal(err)
	}
	f.is(t, sub.ID, "turn", "is running", "agent message: Watch the build.", "notice: You stopped this subagent.", "ended cancelled", "is idle")
	if err := f.e.Cancel(other.ID); err == nil || !strings.Contains(err.Error(), "does not let the app stop this subagent alone") || !f.e.turnRunning(f.sid) {
		t.Errorf("stopping one that takes no stop: %v; the turn runs: %v", err, f.e.turnRunning(f.sid))
	}
	open()
	f.rests(t)
	f.is(t, other.ID, "turn", "is running", "ended end_turn", "is idle")
	f.is(t, f.sid, "is idle", "is running", "turn", "is running", "message: the user's",
		"call Watch in_progress to "+sub.ID, "call to "+sub.ID, "call Wait in_progress to "+other.ID, "says It is watched.", "ended end_turn", "is idle",
		"is running", "turn", "is running", "message: the user's", "says All quiet.",
		"call failed to "+sub.ID, "call completed to "+other.ID, "ended end_turn", "is idle")
	f.says(t, "Watch working", "Wait working", "Watch stopped", "Wait done")
	seq := lastSeq(t, f.e, sub.ID)
	if err := f.e.Cancel(sub.ID); err != nil || lastSeq(t, f.e, sub.ID) != seq || hasNotice(t, f.e, f.sid, "You stopped") {
		t.Errorf("a subagent at rest was stopped: %v", err)
	}
}

// HRN-025: an agent may start a subagent after its turn. The session then is at work without
// one, while the subagent works and while it waits for the user: its agent is kept, nothing is
// rewound under it, and Stop stops the subagent.
func TestASubagentStartedAfterTheTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := familyOf(t, "accept_edits")
	begins, begin := acptest.Gate()
	asks, ask := acptest.Gate()
	f.sends(t, slices.Concat([]acptest.Step{{Do: "edit the notes"}, {Answer: "end_turn"}, begins},
		acptest.Starts("", "c1", "Tidy up", "Tidy up the notes."), []acptest.Step{asks, {On: "c1", Do: "RUN 10000 true"}, {On: "c1", Stopped: true}, acptest.Ends("", "c1", "cancelled")})...)
	f.rests(t)
	if f.e.holdsWork(f.sid) || f.e.helpersPending(ctx, f.sid) || f.e.CheckQuit(ctx).Working != 0 {
		t.Error("the session is at work before")
	}
	begin()
	sub := f.sub(t, "c1")
	f.has(t, sub.ID, "agent message: Tidy up the notes.")
	for _, status := range []string{"running", "waiting_permission"} {
		f.has(t, sub.ID, "is "+status)
		if f.e.turnRunning(f.sid) {
			t.Fatal("a turn runs")
		}
		if !f.e.holdsWork(f.sid) || !f.e.helpersPending(ctx, f.sid) || f.e.CheckQuit(ctx).Working != 1 {
			t.Errorf("%s: held %v, pending %v, quit %+v", status, f.e.holdsWork(f.sid), f.e.helpersPending(ctx, f.sid), f.e.CheckQuit(ctx))
		}
		f.e.stopIdle(time.Now().Add(time.Hour))
		if !hasRuntime(f.e, f.sid) {
			t.Fatal("its agent was stopped as idle")
		}
		ask()
	}
	first := slices.IndexFunc(must(f.e.Events(ctx, f.sid, 0, 0))(t), func(ev event.Event) bool { return ev.Type == event.Checkpoint })
	cp := must(f.e.Events(ctx, f.sid, 0, 0))(t)[first].Seq
	if err := f.e.Rewind(ctx, f.sid, cp); err == nil || !strings.Contains(err.Error(), "a subagent of this session is at work") {
		t.Errorf("a rewind under it: %v", err)
	}
	before := time.Now()
	if err := f.e.Cancel(f.sid); err != nil {
		t.Fatal(err)
	}
	until(t, "the subagent to end", func() bool { return !f.e.helpers.atWork(sub.ID) })
	for _, line := range []string{"notice: You stopped the subagents of this session.", "cancelled by Tidy up", "ended cancelled", "is idle"} {
		f.has(t, sub.ID, line)
	}
	if !hasNotice(t, f.e, f.sid, "You stopped the subagents of this session.") {
		t.Error("the session does not say who stopped it")
	}
	r := f.e.live(f.sid)
	r.mu.Lock()
	idle := r.idleSince
	r.mu.Unlock()
	if idle.Before(before) {
		t.Error("the session counts as idle since its turn")
	}
	if err := f.e.Rewind(ctx, f.sid, cp); err != nil {
		t.Errorf("a rewind after it: %v", err)
	}
}

// HRN-024 with HRN-025: the project's check waits for the subagents. A turn that ended under
// one, for a message, is not checked; the one after it is, with what both changed.
func TestTheCheckWaitsForSubagents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := familyOf(t, "accept_edits")
	if _, err := f.e.SetProjectTrust(ctx, f.root, true); err != nil {
		t.Fatal(err)
	}
	s := checkedSession{e: f.e, sid: f.sid, root: f.root}
	s.set(t, "true")
	ends, open := acptest.Gate()
	f.sends(t, slices.Concat(acptest.Starts("", "c1", "Fix the notes", "Fix notes.txt."),
		[]acptest.Step{{On: "c1", Do: "edit the notes"}, {Answer: "end_turn"}, ends, acptest.Ends("", "c1", "end_turn")})...)
	sub := f.sub(t, "c1")
	f.has(t, sub.ID, "call completed")
	f.sends(t, acptest.Says("", "All quiet."))
	f.has(t, f.sid, "says All quiet.")
	if got := s.checks(t); len(got) != 0 {
		t.Errorf("checks under a subagent: %q", statuses(got))
	}
	open()
	f.rests(t)
	if got := statuses(s.checks(t)); got != "running passed" {
		t.Errorf("checks after it: %q", got)
	}
	// What was checked is not checked again.
	f.sends(t, acptest.Says("", "Still quiet."))
	f.rests(t)
	if got := statuses(s.checks(t)); got != "running passed unchanged" {
		t.Errorf("checks after a turn that changed nothing: %q", got)
	}
	// In a session with a helper of the app's too, only that one's work waits for a check.
	for _, own := range []bool{false, true} {
		f.e.emit(f.sid, event.TurnCheck, event.TurnCheckData{Status: event.CheckPassed})
		f.e.emit(f.sid, event.Helper, event.HelperData{SessionID: sub.ID, State: harness.HelperDone, Own: own})
		f.e.helpers.mu.Lock()
		f.e.helpers.of["another"] = &helperTrack{parent: f.sid, state: harness.HelperDone, told: true}
		f.e.helpers.mu.Unlock()
		if got := f.e.helpedSinceCheck(ctx, f.sid); got == own {
			t.Errorf("a helper's work, of the agent's own %v, waits for a check: %v", own, got)
		}
	}
	// Without checkpoints, what the subagent's tools did tells.
	began := must(f.e.GetSession(ctx, sub.ID))(t).CreatedAt
	if f.e.changedFilesSince(ctx, f.sid, began) || !f.e.changedFilesAny(ctx, f.sid, began) || f.e.changedFilesAny(ctx, f.sid, time.Now()) {
		t.Error("the subagent's edit does not count as the session's")
	}
}

// HRN-024 with HRN-025: a turn is compared with the files as a check last saw them, rather than
// as it found them, when the turn before it ended under a subagent, or one works as it begins.
func TestATurnTakesOverWhatSubagentsDid(t *testing.T) {
	t.Parallel()
	e, ses := stuckSession(t, "")
	r := putIdleRuntime(e, ses.ID)
	own := must(ownSubagents{e, r}.Open("c1", "Look"))(t)
	takesOver := func(ends string) bool {
		e.beginRound(context.Background(), r, queued{text: "Go on."})
		e.holdForCheck(r, event.TurnEnded, event.TurnEndedData{StopReason: ends})
		return r.turnBegan.IsZero() // there was no check yet
	}
	got := []bool{takesOver("end_turn")}
	own.Emit(event.TurnStarted, event.TurnStartedData{})
	got = append(got, takesOver("end_turn"))
	own.Emit(event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"})
	// No check follows a turn the user stops, so the next one still has to be looked at.
	got = append(got, takesOver("cancelled"), takesOver("end_turn"), takesOver("end_turn"))
	if want := []bool{false, true, true, true, false}; !slices.Equal(got, want) {
		t.Errorf("the turn before it, the one it works in, one stopped after it, the next and a later one take over what was done: %v, want %v", got, want)
	}
}

// HRN-025, NFR-REL-001: a subagent the app was stopped in the middle of is at rest after the
// next start, in its own session, in the one it works for, and on its card, also when that is
// in an earlier turn, when the database lost that it was at work, or when the transcript of
// the session it works for lost it. A second start finds nothing left to do.
func TestASubagentTheAppWasStoppedUnder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, when := range []string{"in the turn", "after the turn", "with the database behind", "with its session's end lost"} {
		endLost := when == "with its session's end lost"
		turnOver := when == "after the turn" || endLost
		dir := t.TempDir()
		e, ses := referenceAgentSession(t, dir)
		f := family{e, ses.ID, ses.ProjectRoot}
		sub, err := e.createSubagent(ctx, f.sid, "c1", "Look")
		if err != nil {
			t.Fatal(err)
		}
		status := func(sid string, s session.Status) {
			e.write(sid, event.SessionStatus, event.SessionStatusData{Status: string(s)})
		}
		by := &permission.Subagent{SessionID: sub.ID, Name: "Look"}
		card := event.CallRef{SessionID: f.sid, ToolCallID: event.SubagentCard + "1"}
		e.write(f.sid, event.TurnStarted, event.TurnStartedData{})
		status(f.sid, session.StatusRunning)
		e.write(sub.ID, event.TurnStarted, event.TurnStartedData{Card: &card})
		status(sub.ID, session.StatusRunning)
		e.write(f.sid, event.Helper, event.HelperData{SessionID: sub.ID, Name: "Look", State: "working", Own: true})
		e.write(f.sid, event.ToolCall, map[string]any{"toolCallId": card.ToolCallID, "title": "Look", "status": "in_progress"})
		if turnOver {
			e.write(f.sid, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"})
			status(f.sid, session.StatusIdle)
		}
		e.write(sub.ID, event.ToolCall, map[string]any{"toolCallId": "t1", "title": "Edit notes.txt", "status": "pending"})
		for _, sid := range []string{f.sid, sub.ID} {
			if endLost && sid == f.sid {
				continue
			}
			e.write(sid, event.PermissionRequested, permission.Request{ID: "r1", SessionID: f.sid, ToolCallID: "t1", Title: "Edit notes.txt", Subagent: by})
			status(sid, session.StatusWaitingPermission)
		}
		before := len(f.lines(t, f.sid))
		crash(e)
		if when == "with the database behind" {
			db, err := sql.Open("sqlite", filepath.Join(dir, "freeloop.db")+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE sessions SET status = 'idle'`); err != nil {
				t.Fatal(err)
			}
			db.Close()
		}

		f.e = openTest(t, dir)
		if got, want := f.lines(t, sub.ID), []string{"turn", "is running", "call Edit notes.txt pending", "asks Edit notes.txt by Look", "is waiting_permission",
			"cancelled", "call failed", "ended cancelled", "is idle"}; !slices.Equal(got, want) {
			t.Errorf("%s: its transcript is %q, want %q", when, got, want)
		}
		want := []string{"call failed to " + sub.ID, "cancelled", "ended cancelled", "is idle"}
		if endLost {
			want = want[:1]
		} else if turnOver {
			want = slices.Delete(want, 2, 3)
		}
		if got := f.said(t); !slices.Equal(got, []string{"Look working", "Look stopped"}) {
			t.Errorf("%s: the subagent is %q", when, got)
		}
		if got := f.lines(t, f.sid)[before:]; !slices.Equal(got, want) {
			t.Errorf("%s: the session's goes on with %q, want %q", when, got, want)
		}
		seqs := [2]int64{lastSeq(t, f.e, f.sid), lastSeq(t, f.e, sub.ID)}
		f.e.Close()
		f.e = openTest(t, dir)
		if got := [2]int64{lastSeq(t, f.e, f.sid), lastSeq(t, f.e, sub.ID)}; got != seqs {
			t.Errorf("%s: a second start wrote again: %v, was %v", when, got, seqs)
		}
		f.e.Close()
	}
}

// HRN-025: a subagent's session goes with the one it works for, also when that has a worktree
// of its own, which it does not keep.
func TestASubagentGoesWithItsSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	repo := gitRepo(t)
	if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{Title: "Lead", ProjectRoot: repo, ProviderID: DemoProviderID, Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	r := putIdleRuntime(e, ses.ID)
	own, err := ownSubagents{e, r}.Open("c1", "Look")
	if err != nil {
		t.Fatal(err)
	}
	own.Emit(event.TurnStarted, event.TurnStartedData{})
	own.Emit(event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"})
	sub := must(e.GetSession(ctx, own.SessionID()))(t)
	if sub.Worktree != ses.Worktree || len(e.sharingFolder(ctx, ses)) != 0 {
		t.Errorf("it works in %s, and shares the session's folder with %v", sub.WorkRoot(), e.sharingFolder(ctx, ses))
	}
	seq := lastSeq(t, e, sub.ID)
	if err := e.ArchiveSession(ctx, ses.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ses.Worktree); !os.IsNotExist(err) {
		t.Errorf("the worktree stayed: %v", err)
	}
	if got := lastSeq(t, e, sub.ID); got != seq {
		t.Error("the archiving is in its transcript")
	}
	if err := e.DeleteSession(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.GetSession(ctx, sub.ID); err == nil {
		t.Error("it outlived its session")
	}
	if _, err := os.Stat(filepath.Join(e.dataDir, "sessions", sub.ID)); !os.IsNotExist(err) {
		t.Errorf("its transcript stayed: %v", err)
	}
	if e.helpers.own(sub.ID) != nil {
		t.Error("it is still followed")
	}
}

// HRN-025: what goes wrong in a subagent is for its agent. A tool that keeps failing there
// does not make a session stuck, nor do subagents that end so, and events of one that cannot
// be saved stop the session it works for.
func TestASubagentsTroubleIsItsAgents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "")
	own, err := ownSubagents{e, putIdleRuntime(e, ses.ID)}.Open("c1", "Look")
	if err != nil {
		t.Fatal(err)
	}
	e.emit(ses.ID, event.TurnStarted, event.TurnStartedData{})
	own.Emit(event.TurnStarted, event.TurnStartedData{})
	if !e.subagentsWork(ses.ID) || e.subagentsWork("another") {
		t.Errorf("its session is at work: %v, another: %v", e.subagentsWork(ses.ID), e.subagentsWork("another"))
	}
	if e.helpers.hasHelpers(ses.ID) {
		t.Error("it counts as a helper of the app's")
	}
	for _, id := range []string{"1", "2", "3", "4"} {
		failCall(e, own.SessionID(), id, "shell")
		failCall(e, ses.ID, event.SubagentCard+id, "acp:think")
	}
	e.stuck.mu.Lock()
	for sid, s := range e.stuck.sessions {
		if len(s.said) > 0 {
			t.Errorf("%s is stuck: %v", sid, s.said)
		}
	}
	e.stuck.mu.Unlock()
	if got := e.worksFor(own.SessionID()); got != ses.ID || e.worksFor(ses.ID) != ses.ID {
		t.Errorf("it works for %s, and its session for %s", got, e.worksFor(ses.ID))
	}
	e.storageFailed(own.SessionID(), errors.New("disk full"))
	if n := waitEvent(t, e, ses.ID, event.Notice); n == nil || !strings.Contains(string(n.Data), "You stopped the subagents of this session.") {
		t.Errorf("its session goes on though its events are not saved: %+v", n)
	}
	// Saving that showed that events save again. One of the subagent's shows it too.
	e.mu.Lock()
	e.storageStopped = map[string]bool{ses.ID: true}
	e.mu.Unlock()
	e.storageFailing.Store(true)
	e.storageRecovered(own.SessionID())
	if e.storageFailing.Load() {
		t.Error("the storage still counts as failing")
	}
	if items, _ := e.Attention(ctx); len(items) != 0 {
		t.Errorf("needs attention: %+v", items)
	}
}

// HRN-025: a subagent that waits for the user is at work, so its session is not idle, but as
// with a helper that waits nothing goes on until they answer, unless another works.
func TestASubagentThatWaitsDoesNotWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, ses := stuckSession(t, "")
	r := putIdleRuntime(e, ses.ID)
	one, two := must(ownSubagents{e, r}.Open("c1", "Fix"))(t), must(ownSubagents{e, r}.Open("c2", "Look"))(t)
	is := func(status session.Status) event.SessionStatusData {
		return event.SessionStatusData{Status: string(status)}
	}
	for _, c := range []struct {
		does   string
		in     harness.OwnSubagent
		typ    event.Type
		data   any
		works  bool
		atWork bool
	}{
		{"one starts", one, event.TurnStarted, event.TurnStartedData{}, true, true},
		{"one asks", one, event.SessionStatus, is(session.StatusWaitingPermission), false, true},
		{"two starts", two, event.TurnStarted, event.TurnStartedData{}, true, true},
		{"two ends", two, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"}, false, true},
		{"one is answered", one, event.SessionStatus, is(session.StatusRunning), true, true},
		{"one ends", one, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"}, false, false},
	} {
		c.in.Emit(c.typ, c.data)
		if works, atWork := e.helpersWorking(ctx, ses.ID), e.subagentsWork(ses.ID); works != c.works || atWork != c.atWork {
			t.Errorf("%s: something works: %v, want %v; at work: %v, want %v", c.does, works, c.works, atWork, c.atWork)
		}
	}
	if e.helpersWorking(ctx, "another") {
		t.Error("another session's subagents count")
	}
}

// HRN-012 with HRN-025: the user's note on a subagent's plan goes to the session's agent,
// which is told whose plan it is about.
func TestFeedbackOnASubagentsPlan(t *testing.T) {
	t.Parallel()
	f := familyOf(t, "plan")
	f.sends(t, slices.Concat(acptest.Starts("", "c1", "Fix the notes", "Plan it."), []acptest.Step{{On: "c1", Do: "PLAN"}, acptest.Ends("", "c1", "end_turn")})...)
	if err := f.e.Decide(DecideRequest{RequestID: f.asked(t).ID, OptionID: "plan", Reason: "Add tests first."}); err != nil {
		t.Fatal(err)
	}
	until(t, "the user's note", func() bool {
		return slices.ContainsFunc(must(f.e.Events(context.Background(), f.sid, 0, 0))(t), func(ev event.Event) bool {
			return ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), `My feedback on the plan of the subagent \"Fix the notes\":\n\nAdd tests first.`)
		})
	})
	f.rests(t)
}

// HRN-025: what the app changes in each session of a project, or looks up in an agent's
// latest ones, passes a subagent's by: its folder and mode are those of the session it works
// for, and the settings it reports are not the user's choice.
func TestASubagentsSessionIsPassedBy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openBinding(t, t.TempDir(), secrets.NewMemory())
	ses, root := bypassSession(t, e, false)
	sub, err := e.createSubagent(ctx, ses.ID, "c1", "Look")
	if err != nil {
		t.Fatal(err)
	}
	e.emit(sub.ID, event.ConfigOptionUpdate, json.RawMessage(`{"configOptions":[{"type":"select","id":"model","name":"Model","category":"model","currentValue":"small","options":[{"value":"small","name":"Small"}]}]}`))
	if o, ok := e.reportedOption(ctx, ses.HarnessID, harness.OptionModel); ok {
		t.Errorf("its models are offered: %+v", o)
	}
	seq := lastSeq(t, e, sub.ID)
	if _, err := e.SetProjectTrust(ctx, root, false); err != nil {
		t.Fatal(err)
	}
	wantAsking(t, e, ses.ID)
	if waitEvent(t, e, ses.ID, event.GitState) == nil {
		t.Fatal("the session's git state is not looked at")
	}
	time.Sleep(100 * time.Millisecond)
	if got := lastSeq(t, e, sub.ID); got != seq {
		t.Errorf("%d events in its transcript, was %d", got, seq)
	}
}
