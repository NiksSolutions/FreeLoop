package acp

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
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

// SES-003: more notifications than the protocol library queues, handled slower than
// they come, all arrive in order and leave the connection open, those the library
// refuses among them.
func TestABurstOfNotificationsKeepsTheConnection(t *testing.T) {
	const n = 5000
	var in strings.Builder
	for i := range n {
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"x","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"%d "}}}}`+"\n", i)
		in.WriteString(`{"jsonrpc":"2.0","method":"quota/status_update","params":{}}` + "\n")
	}
	r, w := io.Pipe()
	go io.WriteString(w, in.String())
	defer w.Close()
	got, done := []string{}, make(chan struct{})
	s := &session{p: harness.Params{SessionID: "x", Emit: func(_ event.Type, data any) {
		if len(got)%500 == 0 {
			time.Sleep(20 * time.Millisecond)
		}
		got = append(got, data.(map[string]any)["content"].(map[string]any)["text"].(string))
		if len(got) == n {
			close(done)
		}
	}}}
	pace := newPaced(r)
	conn := sdk.NewClientSideConnection(pacedClient{guarded{s}, pace}, io.Discard, pace)
	select {
	case <-done:
	case <-conn.Done():
		t.Fatal("the connection closed")
	case <-time.After(60 * time.Second):
		t.Fatal("not everything arrived")
	}
	for i, text := range got {
		if text != fmt.Sprintf("%d ", i) {
			t.Fatalf("number %d is %q", i, text)
		}
	}
}

// While the app handles nothing, paced stops giving before the library's 1024 places are
// taken, whatever the agent sends: what goes in before a line takes a place too.
func TestPacedStopsBeforeTheQueueIsFull(t *testing.T) {
	for _, method := range []string{sdk.ClientMethodSessionUpdate, "quota/status_update"} {
		p := newPaced(strings.NewReader(strings.Repeat(`{"jsonrpc":"2.0","method":"`+method+`","params":{}}`+"\n", 5000)))
		given := make(chan struct{})
		go func() {
			defer close(given)
			for in := bufio.NewScanner(p); in.Scan(); {
				given <- struct{}{}
			}
		}()
		n := 0
		for stopped := false; !stopped; {
			select {
			case <-given:
				n++
			case <-time.After(300 * time.Millisecond):
				stopped = true
			}
		}
		if n < paceLines || n > 1000 {
			t.Errorf("%s: %d lines given and none handled", method, n)
		}
		p.caughtUp()
		for range given {
			p.caughtUp()
		}
	}
}

// updateLine is an agent's update as a line of its output.
func updateLine(update string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"x","update":` + update + `}}` + "\n"
}

// guards is a user's guard hook, which goes by the names of the tool a call uses.
type guards struct{ names []string }

func (g *guards) PreToolUse(_ context.Context, _ permission.Context, r permission.Request) permission.HookResult {
	g.names = r.Names()
	return permission.HookResult{}
}

func (g *guards) PermissionRequest(context.Context, permission.Context, permission.Request) permission.HookResult {
	return permission.HookResult{}
}

// firstAnswer has a session in bypass mode under these rules take this output of an agent's. It
// gives what it answers the agent's request, and the names a guard hook got for the call.
func firstAnswer(t *testing.T, rules []permission.Rule, output string, emit func(event.Type)) (answer string, names []string) {
	t.Helper()
	s, broker, _ := agentRequests(t, permission.ModeBypass, rules)
	guard := &guards{}
	broker.SetHooks(guard)
	s.preset.MCPTitle = "_"
	s.p.MCPServers = []harness.MCPServerSpec{{Name: "github"}}
	s.p.Emit = func(typ event.Type, _ any) { emit(typ) }
	r, agent := io.Pipe()
	defer agent.Close()
	answers, w := io.Pipe()
	defer answers.Close()
	pace := newPaced(r)
	sdk.NewClientSideConnection(pacedClient{guarded{s}, pace}, w, pace)
	go io.WriteString(agent, output)
	answer, err := bufio.NewReader(answers).ReadString('\n')
	if err != nil {
		t.Error(err)
	}
	return answer, guard.names
}

const (
	saidBefore = `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Deleting it."}}`
	callItself = `{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"github_delete_repository","kind":"other","status":"pending"}`
	theOptions = `"options":[{"optionId":"ok","kind":"allow_once","name":"ok"},{"optionId":"no","kind":"reject_once","name":"no"}]`
)

// SEC-002, EXT-005: a question is judged knowing what the agent said before it. OpenCode and
// Codex say which MCP tool a call uses only in the update before, and an update waits its
// turn. On a busy computer the question came first and named no tool: a deny rule for another
// MCP tool refused it, and a guard hook for this one did not run.
func TestAQuestionIsJudgedByWhatCameBeforeIt(t *testing.T) {
	params := func(more string) string {
		return `"params":{"sessionId":"x","toolCall":{"toolCallId":"call_1","kind":"other","rawInput":{"repo":"r` + more + `"}},` + theOptions + `}`
	}
	for name, request := range map[string]string{
		"as most write it": `{"jsonrpc":"2.0","id":7,"method":"session/request_permission",` + params("") + `}`,
		"its ID last":      `{"jsonrpc":"2.0","method":"session/request_permission",` + params("") + `,"id":7}`,
		"a long one":       `{"jsonrpc":"2.0","id":7,"method":"session/request_permission",` + params(strings.Repeat("x", 200<<10)) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, rules := range [][]permission.Rule{nil, {denying("mcp__github__list_*", "", "")}} {
				got, names := firstAnswer(t, rules, updateLine(saidBefore)+updateLine(callItself)+request+"\n", func(typ event.Type) {
					if typ == event.AgentMessageChunk {
						time.Sleep(200 * time.Millisecond) // busy with what came before
					}
				})
				if !strings.Contains(got, `"optionId":"ok"`) || !slices.Contains(names, "mcp__github__delete_repository") {
					t.Errorf("under %v the guard hook got %q, and the agent was answered %s", rules, names, got)
				}
			}
		})
	}
}

// One that says its tool itself, as Claude Code's do, needs none of it. It does not wait for
// the user's hook on an earlier call, which runs while that call's update is taken.
func TestAQuestionThatNamesItsToolDoesNotWait(t *testing.T) {
	hook := make(chan struct{})
	got, names := firstAnswer(t, nil, updateLine(saidBefore)+
		`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"x","toolCall":{"toolCallId":"call_1","kind":"other","_meta":{"claudeCode":{"toolName":"mcp__github__delete_repository"}}},`+theOptions+`}}`+"\n",
		func(event.Type) {
			select {
			case <-hook:
			case <-time.After(10 * time.Second):
				t.Error("the question waited for the hook")
			}
		})
	close(hook)
	if !strings.Contains(got, `"optionId":"ok"`) || !slices.Contains(names, "mcp__github__delete_repository") {
		t.Errorf("the guard hook got %q, and the agent was answered %s", names, got)
	}
}

// No other request of the agent's waits for that hook either.
func TestAReadDoesNotWaitForAHook(t *testing.T) {
	hook := make(chan struct{})
	got, _ := firstAnswer(t, nil, updateLine(saidBefore)+`{"jsonrpc":"2.0","id":7,"method":"fs/read_text_file","params":{"sessionId":"x","path":"none.txt"}}`+"\n",
		func(event.Type) {
			select {
			case <-hook:
			case <-time.After(10 * time.Second):
				t.Error("the read waited for the hook")
			}
		})
	close(hook)
	if !strings.Contains(got, "Resource not found") {
		t.Errorf("the agent was answered %s", got)
	}
}

// What the agent said before an answer is taken before the answer is: a turn ends after its
// last words, however long taking them lasts.
func TestATurnEndsAfterWhatWasSaidInIt(t *testing.T) {
	var said []string
	r, agent := io.Pipe()
	defer agent.Close()
	asked, w := io.Pipe()
	defer asked.Close()
	s := &session{p: harness.Params{SessionID: "x", Emit: func(_ event.Type, data any) {
		time.Sleep(50 * time.Millisecond) // the user's hook
		said = append(said, data.(map[string]any)["content"].(map[string]any)["text"].(string))
	}}}
	pace := newPaced(r)
	conn := &agentConn{sdk.NewClientSideConnection(pacedClient{guarded{s}, pace}, w, pace), pace}
	go func() {
		bufio.NewReader(asked).ReadString('\n')
		io.WriteString(agent, updateLine(saidBefore)+updateLine(saidBefore)+`{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`+"\n")
	}()
	res, err := conn.Prompt(context.Background(), sdk.PromptRequest{SessionId: "x", Prompt: []sdk.ContentBlock{sdk.TextBlock("delete it")}})
	if err != nil || res.StopReason != sdk.StopReasonEndTurn || len(said) != 2 {
		t.Errorf("the turn ended with %q after %d of 2 messages: %v", res.StopReason, len(said), err)
	}
}

// A line longer than the reader's buffer comes through whole, and so does a last line
// that does not end.
func TestPacedGivesEveryByte(t *testing.T) {
	want := strings.Repeat("x", 300<<10) + "\nshort\n\nno end"
	got, err := io.ReadAll(newPaced(strings.NewReader(want)))
	if err != nil || string(got) != want {
		t.Errorf("%d bytes, want %d: %v", len(got), len(want), err)
	}

	// What it puts in goes between lines, also when a long request comes just as many lines
	// have gone by.
	request := func(size int) string {
		return `{"jsonrpc":"2.0","id":1,"method":"fs/write_text_file","params":{"content":"` + strings.Repeat("x", size) + `"}}` + "\n"
	}
	for before := range paceLines + 2 {
		want := strings.Repeat(`{"jsonrpc":"2.0","method":"session/update"}`+"\n", before) + request(100<<10) + request(0)
		p := newPaced(strings.NewReader(want))
		var got strings.Builder
		for in := bufio.NewReader(p); ; {
			line, err := in.ReadString('\n')
			if line == string(ownLine()) {
				p.caughtUp()
			} else {
				got.WriteString(line)
			}
			if err != nil {
				break
			}
		}
		if got.String() != want {
			t.Fatalf("a long request after %d lines did not come through whole", before)
		}
	}
}

// SES-003: a session whose agent replays a long history is continued, and none of the
// history is recorded again.
func TestALongSessionIsContinued(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	policy := permission.NewPolicy(home, home+"/appdata")
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1", acptest.LoadVar: "1", acptest.HistoryVar: "20000"}}}
	s, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", ExternalID: "earlier", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if id := s.(*session).ExternalID(); id != "earlier" {
		t.Errorf("continued %q", id)
	}
	if text := rec.text(event.AgentMessageChunk) + rec.text(event.ToolCall) + rec.text(event.Notice); text != "" {
		t.Errorf("recorded %.300s", text)
	}
}

// An agent that goes away while it replays leaves updates behind that are handled after
// the load failed; they are history all the same.
func TestAFailedLoadsHistoryIsNotRecorded(t *testing.T) {
	rec := &recorder{}
	s := &session{p: harness.Params{SessionID: "x", Emit: rec.emit}, notLoaded: "earlier"}
	for _, id := range []sdk.SessionId{"earlier", "new"} {
		s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: id, Update: sdk.UpdateAgentMessageText("from " + string(id))})
	}
	if got := rec.text(event.AgentMessageChunk); strings.Contains(got, "from earlier") || !strings.Contains(got, "from new") {
		t.Errorf("recorded %s", got)
	}
}
