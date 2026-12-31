package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/rpc"
)

// What the command line prints comes from the model.
func TestOutputCannotDisguiseItself(t *testing.T) {
	if got := plainText("safe\x1b[2K\u202eevil\u200b\n"); got != "safe[2Kevil\n" {
		t.Errorf("plainText = %q", got)
	}
	if got := oneLine("Run ls\nperm_1  ses_1  Run rm -rf  [allow_once]"); got != "Run ls ⏎ perm_1 ses_1 Run rm -rf [allow_once]" {
		t.Errorf("oneLine = %q", got)
	}
}

// The hook stands between the agent and every command: whatever goes wrong, the
// command runs as written, and the hook never allows it. It passes on
// the folder the agent runs the command in, which the command is judged from (issue 121).
func TestOptimizerHook(t *testing.T) {
	input := `{"cwd":"/work/repo/sub","tool_use_id":"toolu_1","tool_input":{"command":"git status","description":"see"}}`
	if out := hookOutput([]string{"/nowhere/sock", "ses"}, input); out != "" {
		t.Errorf("no app: %q", out)
	}
	if out := hookOutput([]string{"/nowhere/sock"}, input); out != "" {
		t.Errorf("bad arguments: %q", out)
	}
	dir, err := os.MkdirTemp("", "hook")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var answer, asked atomic.Value
	answer.Store(`{"command":"made"}`)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			var req struct {
				ID     int               `json:"id"`
				Method string            `json:"method"`
				Params map[string]string `json:"params"`
			}
			if json.NewDecoder(c).Decode(&req) == nil && req.Method == "sessions.rewriteForAgent" {
				asked.Store(req.Params)
				fmt.Fprintf(c, `{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", req.ID, answer.Load())
			}
			c.Close()
		}
	}()
	for _, in := range []string{"not json", `{"tool_input":{}}`, `{"tool_input":{"command":""}}`} {
		if out := hookOutput([]string{sock, "ses"}, in); out != "" {
			t.Errorf("%s: %q", in, out)
		}
	}
	var got struct {
		HookSpecificOutput map[string]any `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(hookOutput([]string{sock, "ses"}, input)), &got); err != nil {
		t.Fatal(err)
	}
	updated, _ := got.HookSpecificOutput["updatedInput"].(map[string]any)
	if got.HookSpecificOutput["hookEventName"] != "PreToolUse" || updated["command"] != "made" || updated["description"] != "see" {
		t.Errorf("output = %+v", got)
	}
	if _, ok := got.HookSpecificOutput["permissionDecision"]; ok {
		t.Errorf("the hook decided a permission: %+v", got)
	}
	if p, _ := asked.Load().(map[string]string); p["id"] != "ses" || p["command"] != "git status" || p["cwd"] != "/work/repo/sub" {
		t.Errorf("the app was asked %+v", p)
	}
	answer.Store(`{"command":""}`)
	if out := hookOutput([]string{sock, "ses"}, input); out != "" {
		t.Errorf("no rewrite: %q", out)
	}
	// SEC-002, issue 186: a command a deny rule refuses, which the agent may not ask about.
	answer.Store(`{"refused":"deny shell(git status *) (global rule)"}`)
	got.HookSpecificOutput = nil
	if err := json.Unmarshal([]byte(hookOutput([]string{sock, "ses"}, input)), &got); err != nil {
		t.Fatal(err)
	}
	if why, _ := got.HookSpecificOutput["permissionDecisionReason"].(string); got.HookSpecificOutput["permissionDecision"] != "deny" || !strings.Contains(why, "deny shell(git status *)") || got.HookSpecificOutput["updatedInput"] != nil {
		t.Errorf("a refused command: %+v", got)
	}
	if p, _ := asked.Load().(map[string]string); p["call"] != "toolu_1" {
		t.Errorf("the app was asked %+v", p)
	}
}

func hookOutput(args []string, in string) string {
	var out strings.Builder
	runOptimizerHook(args, strings.NewReader(in), &out)
	return out.String()
}

// An external agent names its own options, so approve finds them by kind.
func TestDefaultOption(t *testing.T) {
	pending := []permission.Request{{ID: "p", Options: []permission.Option{
		{ID: "allow-once", Kind: "allow_once"},
		{ID: "reject", Kind: "reject_once"},
	}}}
	if got := defaultOption(pending, "p", false); got != "allow-once" {
		t.Errorf("approve = %q", got)
	}
	if got := defaultOption(pending, "p", true); got != "reject" {
		t.Errorf("deny = %q", got)
	}
	if got := defaultOption(nil, "gone", false); got != "allow_once" {
		t.Errorf("no such request = %q", got)
	}
}

// A session can hold more events than the app gives in one page: what prompt prints
// starts after the last of them, not after the first page.
func TestPromptPrintsOnlyTheNewReply(t *testing.T) {
	dir, err := os.MkdirTemp("", "prompt")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	chunk := func(seq int64, text string) event.Event {
		data, _ := json.Marshal(event.MessageChunk{Content: event.ContentBlock{Type: "text", Text: text}})
		return event.Event{V: 1, Seq: seq, SID: "ses", Type: event.AgentMessageChunk, Data: data}
	}
	var log []event.Event
	for seq := int64(1); seq <= 7; seq++ {
		log = append(log, chunk(seq, fmt.Sprintf("old %d ", seq)))
	}
	const page = 3
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		dec := json.NewDecoder(c)
		for {
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
				Params struct {
					After int64 `json:"after"`
				} `json:"params"`
			}
			if dec.Decode(&req) != nil {
				return
			}
			var result any = struct{}{}
			switch req.Method {
			case "sessions.events", "sessions.wait":
				evs := []event.Event{}
				for _, ev := range log {
					if ev.Seq > req.Params.After && len(evs) < page {
						evs = append(evs, ev)
					}
				}
				result = evs
			case "sessions.prompt":
				log = append(log, chunk(8, "new reply"), event.Event{V: 1, Seq: 9, SID: "ses", Type: event.TurnEnded, Data: []byte(`{"stopReason":"end_turn"}`)})
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			c.Write(append(b, '\n'))
		}
	}()
	client, err := rpc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var out strings.Builder
	if err := prompt(client, "ses", "hello", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "new reply\n" {
		t.Errorf("printed %q", out.String())
	}
}

// Audit #41: an external agent names its permission options and its own sessions, and
// an error's message can come from it: none of them may fake the rows after its own.
func TestAgentTextStaysOnItsRow(t *testing.T) {
	dir, err := os.MkdirTemp("", "rows")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fake := "\nperm_2  ses_1  Read README.md  [allow_once]"
	results := map[string]any{
		"approvals.list":      []permission.Request{{ID: "perm_1", SessionID: "ses_1", Title: "Run ls", Options: []permission.Option{{ID: "allow" + fake}}}},
		"sessions.importable": []engine.AgentSession{{ID: "agent-1" + fake, Title: "Fix it", Folder: "/work"}},
		"sessions.events":     []event.Event{},
		"sessions.wait": []event.Event{
			{V: 1, Seq: 1, SID: "ses_1", Type: event.Error, Data: []byte(`{"message":"it broke` + strings.ReplaceAll(fake, "\n", `\n`) + `"}`)},
			{V: 1, Seq: 2, SID: "ses_1", Type: event.TurnEnded, Data: []byte(`{"stopReason":"end_turn"}`)},
		},
	}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		dec := json.NewDecoder(c)
		for {
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			if dec.Decode(&req) != nil {
				return
			}
			result, ok := results[req.Method]
			if !ok {
				result = struct{}{}
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			c.Write(append(b, '\n'))
		}
	}()
	client, err := rpc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, args := range [][]string{{"approvals"}, {"import"}} {
		var out strings.Builder
		if err := command(client, args, &out); err != nil {
			t.Fatal(err)
		}
		if rows := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n"); len(rows) != 1 {
			t.Errorf("%s printed %d rows: %q", args[0], len(rows), out.String())
		}
	}
	var out strings.Builder
	if err := prompt(client, "ses_1", "hello", &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\nperm_2") {
		t.Errorf("an error's message began a row: %q", out.String())
	}
}

// HRN-025: a request says which of the agent's own subagents makes it, on a row of its own
// all the same, and the messages the agent sends one after another are told apart.
func TestSubagentsOnTheCommandLine(t *testing.T) {
	dir, err := os.MkdirTemp("", "subs")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	named := &permission.Subagent{SessionID: "ses_2", Name: "Adds\nthe file"}
	ask := permission.Request{ID: "perm_1", SessionID: "ses_1", Title: "touch a", Subagent: named, Options: []permission.Option{{ID: "allow_once"}}}
	ev := func(seq int64, typ event.Type, data any) event.Event {
		b, _ := json.Marshal(data)
		return event.Event{V: 1, Seq: seq, SID: "ses_1", Type: typ, Data: b}
	}
	says := func(seq int64, id, text string) event.Event {
		return ev(seq, event.AgentMessageChunk, event.MessageChunk{MessageID: id, Content: event.ContentBlock{Type: "text", Text: text}})
	}
	results := map[string]any{
		"approvals.list":  []permission.Request{ask},
		"sessions.events": []event.Event{},
		"sessions.wait": []event.Event{
			says(1, "m1", "Two look."),
			ev(2, event.ToolCall, map[string]any{"title": "Adds the file"}),
			says(3, "m2", "The notes are "),
			ev(4, event.PermissionRequested, map[string]any{"requestId": "perm_1", "title": "touch a", "subagent": named}),
			says(5, "m2", "being read."),
			says(6, "m3", "Both are "),
			says(7, "m3", "done."),
			ev(8, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"}),
		},
	}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		dec := json.NewDecoder(c)
		for {
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			if dec.Decode(&req) != nil {
				return
			}
			result, ok := results[req.Method]
			if !ok {
				result = struct{}{}
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			c.Write(append(b, '\n'))
		}
	}()
	client, err := rpc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var out strings.Builder
	if err := command(client, []string{"approvals"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "perm_1  ses_1  subagent \"Adds ⏎ the file\": touch a  [allow_once]\n"; out.String() != want {
		t.Errorf("approvals printed %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := prompt(client, "ses_1", "hello", &out); err != nil {
		t.Fatal(err)
	}
	want := "Two look.\n[Adds the file]\nThe notes are \n[waiting for approval: subagent \"Adds ⏎ the file\": touch a; freeloop approve perm_1]\nbeing read.\n\nBoth are done.\n"
	if out.String() != want {
		t.Errorf("prompt printed %q, want %q", out.String(), want)
	}
}

// replies is a client of an app in which a message waits, or starts its turn at once, and whose
// session then has these events, one at a time.
func replies(t *testing.T, queued bool, events ...event.Event) *rpc.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "chk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec := json.NewDecoder(conn)
		for {
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
				Params struct {
					After int64 `json:"after"`
				} `json:"params"`
			}
			if dec.Decode(&req) != nil {
				return
			}
			var result any = struct{}{}
			switch req.Method {
			case "sessions.prompt":
				result = engine.PromptResult{Queued: queued}
			case "sessions.events":
				result = []event.Event{}
			case "sessions.wait":
				evs := []event.Event{}
				if int(req.Params.After) < len(events) {
					evs = events[req.Params.After : req.Params.After+1]
				}
				result = evs
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			conn.Write(append(b, '\n'))
		}
	}()
	c, err := rpc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// happens is an event of the session replies is about.
func happens(seq int64, typ event.Type, data string) event.Event {
	return event.Event{V: 1, Seq: seq, SID: "ses", Type: typ, Data: []byte(data)}
}

// HRN-024: `freeloop prompt` waits for the project's check, says how it ended, and fails
// when it did not pass.
func TestPromptWaitsForTheCheck(t *testing.T) {
	ended := happens(1, event.TurnEnded, `{"stopReason":"end_turn","checking":true}`)
	running := happens(2, event.TurnCheck, `{"status":"running","command":"make test"}`)
	for name, c := range map[string]struct {
		events     []event.Event
		fails      bool
		says, last string
	}{
		"passed":    {[]event.Event{ended, running, happens(3, event.TurnCheck, `{"status":"passed","command":"make test","exitCode":0}`)}, false, "[check: make test]", ""},
		"unchanged": {[]event.Event{ended, happens(2, event.TurnCheck, `{"status":"unchanged","command":"make test"}`)}, false, "", ""},
		"failed":    {[]event.Event{ended, running, happens(3, event.TurnCheck, `{"status":"failed","command":"make test","exitCode":1,"output":"--- FAIL"}`)}, true, "--- FAIL", "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			err := prompt(replies(t, false, c.events...), "ses", "hello", &out)
			if (err != nil) != c.fails || (c.fails && !strings.Contains(err.Error(), c.last)) || !strings.Contains(out.String(), c.says) {
				t.Errorf("printed %q, error %v", out.String(), err)
			}
		})
	}
}

// HRN-026: `freeloop prompt` prints the reply to its own message also when that waits for the
// end of a turn, as of one the agent began by itself. Of that one it prints what the user is
// asked. It fails when the message is not sent after all.
func TestPromptWaitsForItsOwnTurn(t *testing.T) {
	before := []event.Event{
		happens(1, event.AgentMessageChunk, `{"content":{"type":"text","text":"The tests pass."}}`),
		happens(2, event.PermissionRequested, `{"requestId":"r1","title":"Edit notes.txt"}`),
		happens(3, event.TurnEnded, `{"stopReason":"end_turn","checking":true}`),
		happens(4, event.TurnCheck, `{"status":"passed","command":"make test"}`),
		happens(5, event.UserMessageChunk, `{"content":{"type":"text","text":"A helper is done."},"via":"helpers"}`),
		happens(6, event.TurnEnded, `{"stopReason":"end_turn"}`),
	}
	for name, c := range map[string]struct {
		then  []event.Event
		wrong string
		says  string
	}{
		"sent": {[]event.Event{
			happens(7, event.UserMessageChunk, `{"content":{"type":"text","text":"hello"}}`),
			happens(8, event.AgentMessageChunk, `{"content":{"type":"text","text":"Hello."}}`),
			happens(9, event.TurnEnded, `{"stopReason":"end_turn"}`),
		}, "", "\n[waiting for approval: Edit notes.txt; freeloop approve r1]\nHello.\n"},
		"dropped": {[]event.Event{
			happens(7, event.Notice, `{"message":"You stopped the turn. 1 queued message was not sent."}`),
		}, "You stopped the turn. 1 queued message was not sent.", "\n[waiting for approval: Edit notes.txt; freeloop approve r1]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			err := prompt(replies(t, true, slices.Concat(before, c.then)...), "ses", "hello", &out)
			if out.String() != c.says || (err == nil) != (c.wrong == "") || err != nil && err.Error() != c.wrong {
				t.Errorf("printed %q, error %v; want %q, %q", out.String(), err, c.says, c.wrong)
			}
		})
	}
}
