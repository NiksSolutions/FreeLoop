package acptest

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/coder/acp-go-sdk"
)

// ReplayVar is a list of steps, as JSON, that the agent takes while it loads a session.
const ReplayVar = "FREELOOP_ACP_TEST_REPLAY"

// Step is one thing the agent does on a prompt Script makes. What an agent does with
// subagents of its own (HRN-025) is told best by the messages it sends, in their order.
type Step struct {
	// On is the session it is done in, the prompt's when empty.
	On string `json:"on,omitempty"`
	// Send is an update, as it goes over the wire.
	Send map[string]any `json:"send,omitempty"`
	// State is Claude Code's word on whether it works, running or idle, for a client that
	// asked for it, and Tasks what it has in the background (Background).
	State string `json:"state,omitempty"`
	Tasks *[]any `json:"tasks,omitempty"`
	// Raw is another of its own messages, for such a client.
	Raw map[string]any `json:"raw,omitempty"`
	// Do is a prompt's text, which is done as if it had come to that session. CANCELS says
	// which sessions were told to stop, in order.
	Do string `json:"do,omitempty"`
	// Stopped waits until that session was told to stop, once more than the step before it
	// that waited for that.
	Stopped bool `json:"stopped,omitempty"`
	// Answer answers the prompt with this reason. The steps after it are done all the same.
	Answer string `json:"answer,omitempty"`
	// After waits so many milliseconds, and Until for a test (Gate).
	After int    `json:"after,omitempty"`
	Until string `json:"until,omitempty"`
	// Exit ends the agent.
	Exit bool `json:"exit,omitempty"`
	// Beside are steps done beside those after this one.
	Beside []Step `json:"beside,omitempty"`
}

// Gate returns a step that waits until open is called: it connects to a port of this
// computer, and open has what answers there hang up. The port closes only a while later: one
// that closes as a step connects to it leaves that waiting for good now and then, on Linux.
func Gate() (wait Step, open func()) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	opened := make(chan struct{})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				<-opened
				c.Close()
			}()
		}
	}()
	return Step{Until: l.Addr().String()}, sync.OnceFunc(func() {
		close(opened)
		time.AfterFunc(5*time.Second, func() { l.Close() })
	})
}

// Script is the prompt the agent takes these steps on.
func Script(steps ...Step) string { return "SCRIPT " + StepsJSON(steps...) }

// StepsJSON is a list of steps for ReplayVar.
func StepsJSON(steps ...Step) string {
	b, _ := json.Marshal(steps)
	return string(b)
}

// Subagent is an update in session on about its subagent id.
func Subagent(on, id string, fields map[string]any) Step {
	send := map[string]any{"sessionUpdate": "subagent_update", "sessionId": id}
	for k, v := range fields {
		send[k] = v
	}
	return Step{On: on, Send: send}
}

// Starts introduces a subagent at work that can be stopped, as Claude Code does: the update,
// and the message with its task in both conversations.
func Starts(on, id, title, task string) []Step {
	return []Step{
		Subagent(on, id, map[string]any{"title": title, "description": "general-purpose", "capabilities": map[string]any{"cancel": map[string]any{}}, "state": map[string]any{"state": "running"}}),
		Tells(on, on, id, "to-"+id, task), Tells(id, on, id, "to-"+id, task),
	}
}

// Ends says that a subagent rests, and why.
func Ends(on, id, reason string) Step {
	return Subagent(on, id, map[string]any{"state": map[string]any{"state": "idle", "stopReason": reason}})
}

// Tells is the message with this ID from one session to another, in the conversation of on.
// An empty session is the agent's own.
func Tells(on, from, to, id, text string) Step {
	return Step{On: on, Send: map[string]any{"sessionUpdate": "session_message", "messageId": id, "senderSessionId": own(from), "recipientSessionId": own(to),
		"content": []any{map[string]any{"type": "text", "text": text}}}}
}

// Says is text a session says.
func Says(on, text string) Step {
	return Step{On: on, Send: map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}
}

// Message is a piece of the message with this ID that a session says.
func Message(on, id, text string) Step {
	s := Says(on, text)
	s.Send["messageId"] = id
	return s
}

// Background is Claude Code's list of what it has in the background: a command each, with
// true one that is no work of its own.
func Background(ambient ...bool) Step {
	tasks := []any{}
	for i, a := range ambient {
		tasks = append(tasks, map[string]any{"task_id": strconv.Itoa(i), "task_type": "local_bash", "description": "make test", "ambient": a})
	}
	return Step{Tasks: &tasks}
}

// Finishes is the message Claude Code ends a piece of its work with, one that went well but
// for what fields say.
func Finishes(fields map[string]any) Step {
	m := map[string]any{"type": "result", "subtype": "success", "num_turns": 1, "is_error": false, "result": "", "terminal_reason": "completed", "stop_reason": "end_turn"}
	maps.Copy(m, fields)
	return Step{Raw: m}
}

// Uses is a call of Claude Code's own tool that sets something: what it is given, and what
// it answers.
func Uses(id, tool string, input map[string]any, answer string) []Step {
	update := func(fields map[string]any) Step {
		fields["toolCallId"], fields["_meta"] = id, map[string]any{"claudeCode": map[string]any{"toolName": tool}}
		return Step{Send: fields}
	}
	return []Step{
		update(map[string]any{"sessionUpdate": "tool_call", "title": tool, "status": "pending", "rawInput": map[string]any{}}),
		update(map[string]any{"sessionUpdate": "tool_call_update", "rawInput": input}),
		update(map[string]any{"sessionUpdate": "tool_call_update", "status": "completed", "rawOutput": answer}),
	}
}

// own is a session's ID, the agent's own for none.
func own(id string) string {
	if id == "" {
		return "s1"
	}
	return id
}

// cancels keeps which sessions were told to stop.
type cancels struct {
	mu    sync.Mutex
	order []sdk.SessionId
	// seen is how many of a session's were waited for.
	seen map[sdk.SessionId]int
}

func (a *agent) Cancel(_ context.Context, n sdk.CancelNotification) error {
	a.cancels.mu.Lock()
	defer a.cancels.mu.Unlock()
	a.cancels.order = append(a.cancels.order, n.SessionId)
	return nil
}

// next waits until a session was told to stop since it was last asked.
func (c *cancels) next(ctx context.Context, id sdk.SessionId) {
	for ctx.Err() == nil {
		c.mu.Lock()
		n := 0
		for _, o := range c.order {
			if o == id {
				n++
			}
		}
		if n > c.seen[id] {
			if c.seen == nil {
				c.seen = map[sdk.SessionId]int{}
			}
			c.seen[id] = n
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
}

// told is the sessions told to stop, each once, in order.
func (c *cancels) told() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, id := range c.order {
		if !slices.Contains(out, string(id)) {
			out = append(out, string(id))
		}
	}
	return strings.Join(out, ",")
}

// script takes the steps in text and answers the prompt, by the step that does or after the
// last.
func (a *agent) script(sid sdk.SessionId, text string) (sdk.PromptResponse, error) {
	var steps []Step
	if err := json.Unmarshal([]byte(text), &steps); err != nil {
		return sdk.PromptResponse{}, err
	}
	a.scripted.Store(true)
	answer := make(chan string, 1)
	go func() {
		// Longer than the prompt: an agent goes on with what it put in the background.
		a.take(context.Background(), sid, steps, answer)
		select {
		case answer <- string(sdk.StopReasonEndTurn):
		default:
		}
	}()
	return sdk.PromptResponse{StopReason: sdk.StopReason(<-answer)}, nil
}

// raw sends one of the SDK's own messages.
func (a *agent) raw(ctx context.Context, sid sdk.SessionId, message map[string]any) {
	a.conn.NotifyExtension(ctx, "_claude/sdkMessage", map[string]any{"sessionId": sid, "message": message})
}

// says sends one of the SDK's system messages to a client that asked for it.
func (a *agent) says(ctx context.Context, sid sdk.SessionId, subtype, key string, value any) {
	if slices.Contains(a.system, subtype) {
		a.raw(ctx, sid, map[string]any{"type": "system", "subtype": subtype, key: value})
	}
}

func (a *agent) take(ctx context.Context, sid sdk.SessionId, steps []Step, answer chan string) {
	var beside sync.WaitGroup
	defer beside.Wait()
	for _, s := range steps {
		on := sid
		if s.On != "" {
			on = sdk.SessionId(s.On)
		}
		if on != sid && !a.subagents {
			on = sid // as agents do for a client that knows no subagents
		}
		switch {
		case !a.subagents && s.Send["sessionUpdate"] == "subagent_update":
			title, _ := s.Send["title"].(string)
			a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: sid, Update: sdk.StartToolCall("agent", title, sdk.WithStartKind(sdk.ToolKindThink))})
		case !a.subagents && s.Send["sessionUpdate"] == "session_message":
		case s.Send != nil:
			b, _ := json.Marshal(s.Send)
			var u sdk.SessionUpdate
			if err := json.Unmarshal(b, &u); err != nil {
				panic(err)
			}
			a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: on, Update: u})
		case s.State != "":
			a.says(ctx, sid, "session_state_changed", "state", s.State)
		case s.Tasks != nil:
			a.says(ctx, sid, "background_tasks_changed", "tasks", *s.Tasks)
		case s.Raw != nil:
			if a.callTokens {
				a.raw(ctx, sid, s.Raw)
			}
		case s.Do == "CANCELS":
			a.conn.SessionUpdate(ctx, sdk.SessionNotification{SessionId: on, Update: sdk.UpdateAgentMessageText("told to stop: " + a.cancels.told())})
		case s.Do != "":
			a.Prompt(ctx, sdk.PromptRequest{SessionId: on, Prompt: []sdk.ContentBlock{sdk.TextBlock(s.Do)}})
		case s.Stopped:
			a.cancels.next(ctx, on)
		case s.Answer != "":
			answer <- s.Answer
		case s.After != 0:
			time.Sleep(time.Duration(s.After) * time.Millisecond)
		case s.Until != "":
			if c, err := net.Dial("tcp", s.Until); err == nil {
				io.Copy(io.Discard, c)
				c.Close()
			}
		case s.Exit:
			os.Exit(3)
		case s.Beside != nil:
			beside.Go(func() { a.take(ctx, sid, s.Beside, answer) })
		}
	}
}
