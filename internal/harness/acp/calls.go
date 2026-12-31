package acp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/event"
)

// Token use per model call, for an agent built on the Claude Agent SDK (PRV-008,
// GUI-023). What a prompt's answer says about usage is not enough there: it comes
// only when the turn ends, which can be half an hour on, and it leaves out what the
// agent does after a background task finishes, 97% of the output of one 37-minute
// turn. So the adapter is asked for the SDK's own messages, and only their token
// counts are read.
//
// A stream event holds a call's real count: its message_delta matches what the SDK
// totals. A subagent's calls come only as assistant messages, whose input and cache
// counts are right and whose output stopped early, and not every one comes at all.
// A result's running total per model holds the rest, which is added as an adjustment:
// those subagent calls, and calls of the agent's own that no message shows. With it
// the tokens and the prices give the cost the agent reports, to the digit. Since the
// Claude Agent SDK 0.3.355 (adapter 0.119.2) a process that continues a saved session,
// after session/load, starts from the total the session saved, so its first result
// holds the turns before it, which were recorded when they ran (adapter 0.99.1 started
// each process from nothing). That result is taken as the turns before, and only what
// later ones add is counted: the calls no message showed in that first turn go
// uncounted, rather than the whole history twice.

const (
	sdkMessageMethod = "_claude/sdkMessage"
	// syntheticModel marks a banner the agent's program wrote itself.
	syntheticModel = "<synthetic>"
	// maxSeenCalls bounds what a long session remembers; an assistant message
	// follows its call's stream events closely.
	maxSeenCalls = 4096
)

// sdkMessageFilter is the messages asked for. A filter goes by type and subtype only, so text
// deltas come along, and are dropped unread: a handler that took long would overflow
// the connection's queue.
func sdkMessageFilter() []map[string]any {
	return []map[string]any{{"type": "stream_event"}, {"type": "assistant"}, {"type": "result"}, {"type": "rate_limit_event"},
		{"type": "system", "subtype": stateChanged}, {"type": "system", "subtype": tasksChanged}}
}

// stateChanged is Claude Code's word on whether it works or rests, which it does only once it
// has taken up what its subagents answered (subagents.go).
const stateChanged = "session_state_changed"

type sdkUsage struct {
	Input      *int64 `json:"input_tokens"`
	Output     *int64 `json:"output_tokens"`
	CacheRead  *int64 `json:"cache_read_input_tokens"`
	CacheWrite *int64 `json:"cache_creation_input_tokens"`
	// CacheCreation splits CacheWrite by how long the writes last.
	CacheCreation *struct {
		Hour *int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// applyTo takes the counts this reading has: they are running totals of the call.
func (u sdkUsage) applyTo(d *event.UsageData) {
	set := func(to *int64, from *int64) {
		if from != nil {
			*to = *from
		}
	}
	set(&d.InputTokens, u.Input)
	set(&d.OutputTokens, u.Output)
	set(&d.CacheReadTokens, u.CacheRead)
	set(&d.CacheWriteTokens, u.CacheWrite)
	if u.CacheCreation != nil {
		set(&d.CacheWrite1hTokens, u.CacheCreation.Hour)
	}
}

type sdkModelMessage struct {
	ID    string   `json:"id"`
	Model string   `json:"model"`
	Usage sdkUsage `json:"usage"`
}

type sdkMessage struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	State   string `json:"state"`
	// Tasks are what it has in the background; an ambient one is no work of its own.
	Tasks []struct {
		Ambient bool `json:"ambient"`
	} `json:"tasks"`
	Parent  *string         `json:"parent_tool_use_id"`
	Message sdkModelMessage `json:"message"`
	// Wrong is what kind of failure an assistant message tells of, a string.
	Wrong json.RawMessage `json:"error"`
	Event struct {
		Type    string          `json:"type"`
		Message sdkModelMessage `json:"message"`
		Usage   sdkUsage        `json:"usage"`
	} `json:"event"`
	// RateLimit is a rate_limit_event's report (limits.go).
	RateLimit *sdkRateLimit `json:"rate_limit_info"`
	// ModelUsage is a result's running total per model: of the agent's process, or of
	// the session it continues.
	ModelUsage map[string]struct {
		Input      int64 `json:"inputTokens"`
		Output     int64 `json:"outputTokens"`
		CacheRead  int64 `json:"cacheReadInputTokens"`
		CacheWrite int64 `json:"cacheCreationInputTokens"`
		Write1h    int64 `json:"cacheCreationEphemeral1hInputTokens"`
	} `json:"modelUsage"`
}

// callTokens is a sum of a model's tokens.
type callTokens struct{ input, output, read, write, write1h int64 }

func (a callTokens) plus(b callTokens) callTokens {
	return callTokens{a.input + b.input, a.output + b.output, a.read + b.read, a.write + b.write, a.write1h + b.write1h}
}

// above is what a has more of than b, kind by kind.
func (a callTokens) above(b callTokens) callTokens {
	return callTokens{max(0, a.input-b.input), max(0, a.output-b.output), max(0, a.read-b.read), max(0, a.write-b.write), max(0, a.write1h-b.write1h)}
}

// callLedger is what a session has learned from the agent's messages.
type callLedger struct {
	// open is the call being streamed, seen those already counted.
	open *event.UsageData
	seen map[string]bool
	// reported says the session's usage comes from its calls.
	reported bool
	// recorded is what was recorded per model.
	recorded map[string]callTokens
	// carried says the process continues a saved session whose first result has not
	// come yet; before is what that result held beyond this process's calls.
	carried bool
	before  map[string]callTokens
	// window is the context's size as the agent last gave it, and used how full it
	// said it was (GUI-036).
	window int
	used   int64
}

// HandleExtensionMethod implements sdk.ExtensionMethodHandler.
func (s *session) HandleExtensionMethod(_ context.Context, method string, params json.RawMessage) (any, error) {
	if method != sdkMessageMethod {
		return nil, sdk.NewMethodNotFound(method)
	}
	s.mu.Lock()
	s.heard = time.Now()
	loading := s.loading
	s.mu.Unlock()
	if loading || s.browsing {
		return nil, nil
	}
	var p struct {
		Message sdkMessage `json:"message"`
	}
	// One that cannot be read is skipped: usage is not worth ending a session for.
	if json.Unmarshal(params, &p) == nil {
		switch p.Message.Subtype {
		case stateChanged:
			s.takesState(p.Message.State == "idle")
		case tasksChanged:
			s.mu.Lock()
			s.after.tasks = 0
			for _, t := range p.Message.Tasks {
				if !t.Ambient {
					s.after.tasks++
				}
			}
			s.mu.Unlock()
		}
		s.countCall(p.Message)
		s.reportLimits(p.Message.RateLimit)
		s.takesWork(p.Message, params)
	}
	return nil, nil
}

// countCall follows the model calls in the agent's messages and records each once.
func (s *session) countCall(m sdkMessage) {
	if m.Type == "result" {
		s.reconcile(m)
		return
	}
	var done *event.UsageData
	// A subagent's call has a context of its own, which says nothing of this session's.
	main := true
	s.mu.Lock()
	c := &s.calls
	switch {
	case m.Type == "stream_event" && m.Parent == nil:
		switch m.Event.Type {
		case "message_start":
			c.remember(m.Event.Message.ID)
			done, c.open = c.open, startCall(m.Event.Message)
		case "message_delta":
			if c.open != nil {
				m.Event.Usage.applyTo(c.open)
			}
		case "message_stop":
			done, c.open = c.open, nil
		}
	case m.Type == "assistant" && m.Message.Model != syntheticModel && c.remember(m.Message.ID):
		done = startCall(m.Message)
		main = m.Parent == nil
	}
	s.mu.Unlock()
	s.reportCall(done, main)
}

// noteContext takes the agent's report of its context (ACP's usage_update), which has
// no tokens of a call in it. A report that changes nothing is not worth an event: an
// agent may send one after every message.
func (s *session) noteContext(m map[string]any) {
	used, _ := m["used"].(float64)
	size, _ := m["size"].(float64)
	s.mu.Lock()
	c := &s.calls
	same := c.used == int64(used) && c.window == int(size)
	c.used, c.window = int64(used), int(size)
	s.mu.Unlock()
	if used > 0 && !same {
		s.p.Emit(event.UsageUpdate, event.UsageData{ContextTokens: int64(used), ContextWindow: int(size)})
	}
}

// reconcile adds what a result counts and the calls did not show.
func (s *session) reconcile(m sdkMessage) {
	var adjust []event.UsageData
	totals := resultTotals(m)
	s.mu.Lock()
	c := &s.calls
	if c.carried {
		// A result with nothing in it, as a crash's may be, says nothing of the turns before.
		if len(totals) > 0 {
			c.carried = false
			c.before = map[string]callTokens{}
			for model, t := range totals {
				c.before[model] = t.above(c.recorded[model])
			}
		}
		s.mu.Unlock()
		return
	}
	for model, total := range totals {
		missing := total.above(c.recorded[model].plus(c.before[model]))
		if missing != (callTokens{}) {
			c.add(model, missing)
			adjust = append(adjust, event.UsageData{InputTokens: missing.input, OutputTokens: missing.output, CacheReadTokens: missing.read,
				CacheWriteTokens: missing.write, CacheWrite1hTokens: missing.write1h, Model: model, Adjustment: true})
		}
	}
	s.mu.Unlock()
	for _, d := range adjust {
		s.p.Emit(event.UsageUpdate, d)
	}
}

// resultTotals is a result's running total per model, its 1M-context row, such as
// claude-sonnet-5[1m], counted with the model's own, as the calls are; a model with
// nothing is left out.
func resultTotals(m sdkMessage) map[string]callTokens {
	out := map[string]callTokens{}
	for key, u := range m.ModelUsage {
		t := callTokens{u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Write1h}
		if t == (callTokens{}) {
			continue
		}
		model, _, _ := strings.Cut(key, "[")
		out[model] = out[model].plus(t)
	}
	return out
}

func (c *callLedger) add(model string, t callTokens) {
	if c.recorded == nil {
		c.recorded = map[string]callTokens{}
	}
	c.recorded[model] = c.recorded[model].plus(t)
}

// remember reports whether a call is new.
func (c *callLedger) remember(id string) bool {
	if c.seen[id] {
		return false
	}
	if c.seen == nil || len(c.seen) >= maxSeenCalls {
		c.seen = map[string]bool{}
	}
	c.seen[id] = true
	return true
}

func startCall(m sdkModelMessage) *event.UsageData {
	d := &event.UsageData{Model: m.Model}
	m.Usage.applyTo(d)
	return d
}

// reportCall records a finished call. A call with no tokens never reached the model.
func (s *session) reportCall(d *event.UsageData, main bool) {
	if d == nil || d.InputTokens+d.OutputTokens+d.CacheReadTokens+d.CacheWriteTokens == 0 {
		return
	}
	s.mu.Lock()
	s.calls.reported = true
	s.calls.add(d.Model, callTokens{d.InputTokens, d.OutputTokens, d.CacheReadTokens, d.CacheWriteTokens, d.CacheWrite1hTokens})
	if main {
		// What a call reads is the whole context it sent: new, cached or written to the cache.
		d.ContextTokens = d.InputTokens + d.CacheReadTokens + d.CacheWriteTokens
		d.ContextWindow = s.calls.window
	}
	s.mu.Unlock()
	s.p.Emit(event.UsageUpdate, *d)
}

// endCalls records a call a stopped turn cut off, whose input was spent, and reports
// whether the session's usage comes from its calls: then the turn's own would count
// it all twice.
func (s *session) endCalls() bool {
	s.mu.Lock()
	open := s.calls.open
	s.calls.open = nil
	s.mu.Unlock()
	s.reportCall(open, true)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls.reported
}
