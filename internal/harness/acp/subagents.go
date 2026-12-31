package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// Subagents an agent starts by itself (HRN-025). To a client that declares it takes them, a
// part of the protocol that is not settled yet, Claude Code and Codex report each as a
// session of its own beside the app's: subagent_update, sent to the conversation that
// started it, says what it is called and whether it works, and what it says and asks comes
// under its own ID. The engine gives each a session, which shows that. The conversation it
// works for has a card with its task, its answer and the way there.
//
// It is the session's agent at work all the same: what a subagent asks is judged by the
// session's rules and in its mode, and the request names the subagent.
//
// A turn lasts until the subagents in it are done. Claude Code answers a prompt while one it
// put in the background works on, and takes up its answer later by itself: a session that
// showed as done meanwhile would be checked, handed on or closed in the middle of its work.
// A message is not kept waiting for them (hold), and Stop stops them all (halt). Codex says
// that there is one before it says that the one works, and can have answered by then, so one
// that was introduced counts as at work for a moment (due).

var (
	// stopAgain is how often what still works is told again to stop, within cancelWait.
	stopAgain = 250 * time.Millisecond
	// quietWait is how long a turn whose subagents are done waits for the agent's word that it
	// rests while nothing is heard of it: a command it runs may take that long.
	quietWait = 15 * time.Minute
	// stoppedWait is how long a stopped turn waits for that word.
	stoppedWait = 3 * time.Second
	// beginWait is how long a subagent that was introduced counts as about to begin.
	beginWait = 5 * time.Second
	// holdLook is how often a turn that goes on for subagents looks for a message.
	holdLook = 100 * time.Millisecond
)

// cardText is how much of a subagent's task or answer its card shows; its session has all.
const cardText = 4000

// conversation is what is kept of one speaker's side of an agent: the agent's own, or a
// subagent's.
type conversation struct {
	// sub is the subagent whose it is, nil for the agent's own.
	sub *subagent
	// questionCall is the last call carrying questions, which a form answers (HRN-021).
	questionCall string
	// calling is what each running tool call said about itself, by its ID (titles.go).
	calling map[string]callSaid
	// approved holds what the user or a rule just allowed for a permission
	// request, so the agent's own fs/terminal request for the same thing
	// does not ask twice.
	approved approval
	// waiting counts the requests that wait for the user, in the agent's own conversation
	// those of its subagents too.
	waiting int
}

// subagent is one the agent started by itself. The session's mu guards the first fields; the
// others only what takes the agent's updates, one at a time, reads and writes.
type subagent struct {
	conversation
	id sdk.SessionId
	// in is the conversation that started it, which may be another subagent's.
	in *conversation
	// dropped says it is of an earlier session that is not gone on with.
	dropped bool
	// cancelable says the agent takes a cancel for this one.
	cancelable bool
	// own is the session that shows it, nil until it does something and when none could be
	// made: what it does is then shown in the conversation that started it.
	own harness.OwnSubagent
	// run is what it does now, nil while that is nothing; what it asks ends with it. stop
	// ends it.
	run  context.Context
	stop context.CancelFunc
	// due is until when it counts as about to begin, zero once the agent has said what it does.
	due time.Time

	title, description string
	// unshown says no session could be made for it, and told that its transcript says what
	// it was told.
	unshown, told bool
	// card is the call that stands for its last run where it was started.
	card string
	// answer is what it said since its last call.
	answer event.Said
}

// name is what the subagent is called: what the agent calls it, else the start of its task.
func (sub *subagent) name() string {
	line := func(s string) string {
		s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
		if r := []rune(s); len(r) > 80 {
			s = strings.TrimSpace(string(r[:79])) + "…"
		}
		return s
	}
	return cmp.Or(line(sub.title), line(sub.description), "Subagent")
}

// talk is the conversation an ID of the agent's stands for: a subagent's, or the agent's own
// for the session's ID and for one it has not introduced.
func (s *session) talk(id sdk.SessionId) *conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub := s.children[id]; sub != nil {
		return &sub.conversation
	}
	return &s.conversation
}

// shows is the subagent's session whose transcript shows c, nil for the app's own.
func (s *session) shows(c *conversation) harness.OwnSubagent {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ; c.sub != nil; c = c.sub.in {
		if c.sub.own != nil {
			return c.sub.own
		}
	}
	return nil
}

// emitTo records an event in the transcript that shows c.
func (s *session) emitTo(c *conversation, typ event.Type, data any) {
	if own := s.shows(c); own != nil {
		own.Emit(typ, data)
		return
	}
	s.p.Emit(typ, data)
}

// shownIn is the ID of the session whose transcript shows c.
func (s *session) shownIn(c *conversation) string {
	if own := s.shows(c); own != nil {
		return own.SessionID()
	}
	return s.p.SessionID
}

// moved wakes the turn that waits for the agent or its subagents (hold, halt).
func (s *session) moved() {
	select {
	case s.change <- struct{}{}:
	default:
	}
}

// subagentUpdate takes what the agent says about a subagent: that there is one, its name,
// whether it can be stopped by itself, and what it does. from is the conversation that
// started it. What a loaded session replays introduces its subagents, none of which works.
func (s *session) subagentUpdate(from sdk.SessionId, u sdk.SessionSubagentUpdate, replayed bool) {
	s.mu.Lock()
	if s.p.OwnSubagents == nil || u.SessionId == "" || u.SessionId == s.id || u.SessionId == from {
		s.mu.Unlock()
		return
	}
	sub := s.children[u.SessionId]
	introduced := sub == nil
	if introduced {
		sub = &subagent{id: u.SessionId, in: &s.conversation, dropped: from == s.notLoaded && from != "", told: replayed}
		if parent := s.children[from]; parent != nil {
			sub.in, sub.dropped = &parent.conversation, parent.dropped
		}
		sub.sub = sub
		if s.children == nil {
			s.children = map[sdk.SessionId]*subagent{}
		}
		s.children[u.SessionId] = sub
	}
	if !u.Capabilities.IsUnset() {
		can, _ := u.Capabilities.Value()
		sub.cancelable = can.Cancel != nil
	}
	was := sub.name()
	if !u.Title.IsUnset() {
		sub.title, _ = u.Title.Value()
	}
	if !u.Description.IsUnset() {
		sub.description, _ = u.Description.Value()
	}
	idle := replayed || sub.dropped || s.gone
	if introduced && !idle {
		sub.due = time.Now().Add(beginWait)
	}
	s.mu.Unlock()
	if idle {
		return
	}
	if name := sub.name(); name != was && sub.own != nil {
		if _, err := s.p.OwnSubagents.Open(string(sub.id), name); err != nil {
			log.Printf("acp: rename subagent %s: %v", sub.id, err)
		}
		s.updateCard(sub, map[string]any{"title": name})
	}
	state, said := u.State.Value()
	switch {
	case said && (state.Running != nil || state.RequiresAction != nil):
		s.begin(sub)
	case said && state.Idle != nil:
		why, wrong := endOf(state.Idle)
		s.end(sub, why, wrong)
	case said && state.Unknown != nil, u.State.IsNull():
		// The agent no longer knows, as when Codex let go of it: nobody will say more.
		s.end(sub, harness.StopCancelled, "")
	}
}

// endOf is why a subagent's run ended, and what went wrong when that is why.
func endOf(idle *sdk.StateUpdateIdle) (why harness.StopReason, wrong string) {
	if idle.Error != nil {
		if e := idle.Error.Error; e != nil {
			wrong = strings.TrimSpace(e.Message)
		}
		return harness.StopError, cmp.Or(wrong, "The subagent failed, and its agent did not say why.")
	}
	var d struct {
		StopReason harness.StopReason `json:"stopReason"`
	}
	b, _ := json.Marshal(idle)
	json.Unmarshal(b, &d)
	return cmp.Or(d.StopReason, harness.StopEndTurn), ""
}

// open returns the session that shows a subagent, made when it first does something; nil
// when there is none.
func (s *session) open(sub *subagent) harness.OwnSubagent {
	if sub.own != nil || sub.unshown {
		return sub.own
	}
	own, err := s.p.OwnSubagents.Open(string(sub.id), sub.name())
	if err != nil {
		sub.unshown = true
		log.Printf("acp: a session for subagent %s: %v", sub.id, err)
		s.emitTo(sub.in, event.Notice, event.NoticeData{Message: fmt.Sprintf("What the subagent %q does is shown here, since no session could be made for it: %v", sub.name(), err)})
		return nil
	}
	s.mu.Lock()
	sub.own = own
	s.mu.Unlock()
	return own
}

// begin records that a subagent works.
func (s *session) begin(sub *subagent) {
	if sub.run != nil {
		return
	}
	if sub.in.sub == nil {
		s.showsWork(true)
	}
	own := s.open(sub)
	run, stop := context.WithCancel(context.Background())
	sub.card = event.SubagentCard + strconv.FormatInt(time.Now().UnixNano(), 10)
	if own != nil {
		own.Emit(event.TurnStarted, event.TurnStartedData{Card: &event.CallRef{SessionID: s.shownIn(sub.in), ToolCallID: sub.card}})
	}
	s.saying.Lock()
	s.mu.Lock()
	sub.run, sub.stop, sub.due = run, stop, time.Time{}
	s.ran, s.atRest = true, false
	s.mu.Unlock()
	s.sayStatus(&sub.conversation, "")
	s.saying.Unlock()
	sub.answer.Reset()
	s.emitTo(sub.in, event.ToolCall, map[string]any{
		"toolCallId": sub.card, "title": sub.name(), "kind": string(permission.KindThink), "tool": toolName(string(permission.KindThink)),
		"status": "in_progress", "content": sub.cardContent(""),
	})
	s.moved()
}

// end records that a subagent's run is over, and why; wrong is what went wrong, if anything.
func (s *session) end(sub *subagent, why harness.StopReason, wrong string) {
	if sub.run == nil {
		// It never began, and nothing waits for it to any more.
		s.mu.Lock()
		sub.due = time.Time{}
		s.mu.Unlock()
		s.moved()
		return
	}
	// What it asked and nobody answered is over with it, and what it started, if it was stopped.
	s.mu.Lock()
	if why == harness.StopCancelled {
		s.halts(sub)
	}
	sub.stop()
	s.mu.Unlock()
	if sub.own != nil {
		if wrong != "" {
			sub.own.Emit(event.Error, event.ErrorData{Message: wrong})
		}
		sub.own.Emit(event.TurnEnded, event.TurnEndedData{StopReason: string(why)})
	}
	status := "completed"
	if why == harness.StopCancelled || why == harness.StopError {
		status = "failed"
	}
	// Before it counts as done, or the turn could be over with the card still at work.
	s.updateCard(sub, map[string]any{"status": status, "content": sub.cardContent(cmp.Or(strings.TrimSpace(sub.answer.String()), wrong))})
	s.saying.Lock()
	s.mu.Lock()
	sub.run, sub.stop = nil, nil
	s.runs++
	s.mu.Unlock()
	s.sayStatus(&sub.conversation, "idle")
	s.saying.Unlock()
	s.moved()
}

// runsUncounted records that what the subagents took in a turn is not known, a run of each as
// a turn the agent did not report (PRV-008): the usage in Codex's answer is of its own model
// calls alone. An agent whose calls are seen one by one, as Claude Code's are, has those of
// its subagents among them.
func (s *session) runsUncounted() {
	s.mu.Lock()
	runs := s.runs
	s.runs = 0
	s.mu.Unlock()
	for range runs {
		s.p.Emit(event.UsageUpdate, event.UsageData{Measured: event.MeasuredNone})
	}
}

// cardContent is what a subagent's card holds: the way to its session, and text.
func (sub *subagent) cardContent(text string) []any {
	content := []any{}
	if sub.own != nil {
		content = append(content, map[string]any{"type": "content", "content": map[string]any{"type": "resource_link", "uri": "freeloop://session/" + sub.own.SessionID()}})
	}
	if text != "" {
		if r := []rune(text); len(r) > cardText {
			text = string(r[:cardText]) + "…"
		}
		content = append(content, map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text}})
	}
	return content
}

// updateCard changes the card of a subagent's last run.
func (s *session) updateCard(sub *subagent, fields map[string]any) {
	if sub.card == "" {
		return
	}
	fields["toolCallId"] = sub.card
	s.emitTo(sub.in, event.ToolCallUpdate, fields)
}

// tell records what a subagent was told, as the message its transcript goes on from.
func (s *session) tell(sub *subagent, text string) {
	sub.told = true
	sub.answer.Reset()
	if own := s.open(sub); own != nil {
		own.Emit(event.UserMessageChunk, event.MessageChunk{Content: event.ContentBlock{Type: "text", Text: text}, Via: event.ViaAgent})
	}
}

// passesOver readies a subagent's session for an update of its own, and reports one that is
// left out there: what the app shows of the session alone, such as how full its context is
// or which commands it has, and what is written as the user's.
func (s *session) passesOver(sub *subagent, t event.Type, m map[string]any) bool {
	switch t {
	case event.UsageUpdate, event.CurrentModeUpdate, event.AvailableCommandsUpdate, event.SessionInfoUpdate, event.UserMessageChunk:
		return true
	case event.ConfigOptionUpdate:
		s.open(sub)
		return false
	}
	s.speaks(sub)
	switch t {
	case event.AgentMessageChunk:
		content, _ := m["content"].(map[string]any)
		text, _ := content["text"].(string)
		id, _ := m["messageId"].(string)
		sub.answer.Add(event.MessageChunk{MessageID: id, Content: event.ContentBlock{Text: text}})
	case event.ToolCall:
		sub.answer.Reset()
	}
	return false
}

// speaks readies a subagent's transcript for something it does. Codex does not say what it
// told one but in its description.
func (s *session) speaks(sub *subagent) {
	if task := strings.TrimSpace(sub.description); !sub.told && task != "" {
		s.tell(sub, task)
		s.updateCard(sub, map[string]any{"content": sub.cardContent(task)})
	}
	sub.told = true
	s.open(sub)
}

// sessionMessage takes a message between the agent and a subagent, or two of them, which
// each has in its conversation; at is whose this one is. What a subagent is told is in its
// transcript and on its card, and its answer is on the card, where it is already when the
// subagent said it. Neither agent sends such a message in pieces, for which the protocol has
// an update too.
func (s *session) sessionMessage(at sdk.SessionId, u sdk.SessionUpdateSessionMessage) {
	var parts []string
	content, _ := u.Content.Value()
	for _, c := range content {
		if c.Text != nil {
			parts = append(parts, c.Text.Text)
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	from, _ := u.SenderSessionId.Value()
	to, _ := u.RecipientSessionId.Value()
	key := string(at) + "\x00" + string(u.MessageId)
	s.mu.Lock()
	here, sender, recipient := s.children[at], s.children[from], s.children[to]
	again := s.messages[key]
	if s.messages == nil {
		s.messages = map[string]bool{}
	}
	s.messages[key] = true
	s.mu.Unlock()
	switch {
	case text == "" || again:
	case from == at && recipient != nil:
		s.updateCard(recipient, map[string]any{"content": recipient.cardContent(text)})
	case from != at && here != nil:
		s.tell(here, text)
	case from != at && sender != nil && strings.TrimSpace(sender.answer.String()) == "":
		sender.answer.Add(event.MessageChunk{MessageID: string(u.MessageId), Content: event.ContentBlock{Text: text}})
		s.updateCard(sender, map[string]any{"content": sender.cardContent(text)})
	}
}

// request puts a request to the broker, which judges it as the session's, by its rules and
// in its mode, whoever of the agent asks.
func (s *session) request(ctx context.Context, c *conversation, req permission.Request) permission.Decision {
	req.SessionID = s.p.SessionID
	s.mu.Lock()
	s.heard = time.Now()
	if c.sub != nil {
		req.Subagent = &permission.Subagent{Name: c.sub.name()}
		if c.sub.own != nil {
			req.Subagent.SessionID = c.sub.own.SessionID()
		}
	}
	s.mu.Unlock()
	waits := func(waits bool) {
		by := 1
		if !waits {
			by = -1
		}
		s.saying.Lock()
		defer s.saying.Unlock()
		s.mu.Lock()
		s.waiting += by
		if c.sub != nil {
			c.waiting += by
		}
		s.mu.Unlock()
		s.sayStatus(&s.conversation, "idle")
		if c.sub != nil {
			s.sayStatus(c, "idle")
		}
	}
	return s.p.Broker.Request(ctx, permission.Context{Mode: s.Mode(), Root: s.env.Root(), Waits: waits}, req)
}

// sayStatus records what the session does now, or a subagent of its agent's: it waits for
// the user, works, or rests, which rest says. The caller holds s.saying from the change on:
// a request that ends as its turn does would else be recorded last, and leave the session
// showing as at work for good.
func (s *session) sayStatus(c *conversation, rest string) {
	s.mu.Lock()
	works, emit := s.busy, s.p.Emit
	if c.sub != nil {
		works, emit = c.sub.run != nil, nil
		if c.sub.own != nil {
			emit = c.sub.own.Emit
		}
	}
	status := rest
	switch {
	case c.waiting > 0:
		status = "waiting_permission"
	case works:
		status = "running"
	}
	s.mu.Unlock()
	if emit != nil {
		emit(event.SessionStatus, event.SessionStatusData{Status: status})
	}
}

// works records that the session's turn runs, or that it is over and how that leaves it.
func (s *session) works(busy bool, rest string) {
	s.saying.Lock()
	defer s.saying.Unlock()
	s.mu.Lock()
	s.busy = busy
	s.mu.Unlock()
	s.sayStatus(&s.conversation, rest)
}

// StopSubagent implements harness.SubagentStopper.
func (s *session) StopSubagent(id string) error {
	s.mu.Lock()
	sub := s.children[sdk.SessionId(id)]
	if sub == nil || sub.run == nil {
		s.mu.Unlock()
		return nil
	}
	if !sub.cancelable {
		s.mu.Unlock()
		return fmt.Errorf("%s does not let the app stop this subagent alone; stop the session it works for", s.preset.Name)
	}
	s.halts(sub)
	s.mu.Unlock()
	// Beside this: an agent that no longer reads what it is sent holds the write up.
	go s.conn.Cancel(context.Background(), sdk.CancelNotification{SessionId: sub.id})
	return nil
}

// halts ends what a subagent asks and the commands it started, which it may wait for before
// it stops. Called with s.mu held.
func (s *session) halts(sub *subagent) {
	sub.stop()
	for _, t := range s.terms {
		if t.sub == sub {
			t.cancel()
		}
	}
}

// subagentWorks reports a subagent at work, or about to be. Called with s.mu held.
func (s *session) subagentWorks() bool {
	for _, sub := range s.children {
		if sub.run != nil || time.Now().Before(sub.due) {
			return true
		}
	}
	return false
}

// goesOn reports that something of a turn whose prompt was answered goes on: a subagent, or
// the agent itself taking up what they answered. Only Claude Code says when it is done with
// that, and not before the last of them is. Should its word not come, it counts as done after
// a while without a sign. failed is a prompt that ended in an error, after which only the
// subagents are waited for.
func (s *session) goesOn(failed bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.subagentWorks():
		return true
	case failed, !s.ran, !s.states, s.atRest:
		return false
	}
	return s.waiting > 0 || time.Since(s.heard) < quietWait
}

// hold keeps a turn whose prompt was answered open while something of it goes on. It ends
// early for a message that waits, which the agent gets while its subagents work on, when the
// turn is stopped, and when the agent exits.
func (s *session) hold(ctx context.Context, failed bool) {
	look := time.NewTicker(holdLook)
	defer look.Stop()
	for s.goesOn(failed) {
		select {
		case <-ctx.Done():
			return
		case <-s.conn.Done():
			return
		case <-s.change:
		case <-look.C:
			if s.p.MessageWaits != nil && s.p.MessageWaits() {
				return
			}
		}
	}
}

// answer is the agent's answer to a prompt, or how what it did by itself ended, silent when
// nothing in that was news.
type answer struct {
	res    sdk.PromptResponse
	err    error
	silent bool
}

// halt stops a turn: the agent, and each subagent, since those go on when only the agent is
// told to stop. For each one that stops Claude Code asks its model once more, so it is told
// again until it rests. The turn is over once every cancel went out as well, or one could
// come late and stop the next. done gives the prompt's answer, nil when a is it already.
// It reports false for an agent that did not stop in time and was ended.
func (s *session) halt(turn int, done <-chan answer, a answer) (answer, bool) {
	s.stopTerminals(turn)
	s.mu.Lock()
	own := s.ownTurn != nil
	if s.between != nil {
		s.endBetween()
		s.between = nil
	}
	s.mu.Unlock()
	var answered atomic.Bool
	answered.Store(done == nil)
	over, told := make(chan struct{}), make(chan struct{})
	// Beside the wait: an agent that no longer reads what it is sent holds a write up.
	go func() {
		defer close(told)
		for first := true; ; first = false {
			var ids []sdk.SessionId
			s.mu.Lock()
			// What it does by itself has no prompt that the cancel goes with: one that comes
			// between two things it takes up finds nothing to stop.
			if first || own && !answered.Load() || answered.Load() && s.ran && s.states && !s.atRest {
				ids = append(ids, s.id)
			}
			for id, sub := range s.children {
				if sub.run == nil {
					continue
				}
				if s.halts(sub); sub.cancelable {
					ids = append(ids, id)
				}
			}
			s.mu.Unlock()
			for _, id := range ids {
				s.conn.Cancel(context.Background(), sdk.CancelNotification{SessionId: id})
			}
			select {
			case <-over:
				return
			case <-time.After(stopAgain):
			}
		}
	}()
	// The agent goes on working under a turn the user believes is over, spending and
	// asking. End it; the next message starts it again with the session's history (the
	// engine drops a session whose agent exited).
	end := func() (answer, bool) {
		s.mu.Lock()
		s.closing = true
		s.mu.Unlock()
		s.proc.Kill()
		a.res.StopReason = sdk.StopReasonCancelled
		return a, false
	}
	var resting time.Time
	stops := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.subagentWorks() {
			return false
		}
		if !s.ran || !s.states || s.atRest {
			return true
		}
		if resting.IsZero() {
			resting = time.Now()
		}
		return time.Since(resting) > stoppedWait
	}
	limit, gone, exited := time.After(cancelWait), s.conn.Done(), false
	look := time.NewTicker(holdLook)
	defer look.Stop()
	for done != nil || !exited && !stops() {
		select {
		case a = <-done:
			done = nil
			answered.Store(true)
		case <-gone:
			// A prompt that is not answered yet fails with that.
			gone, exited = nil, true
		case <-s.change:
		case <-look.C:
		case <-limit:
			close(over)
			return end()
		}
	}
	close(over)
	if exited {
		a.err = s.exited()
		return a, true
	}
	select {
	case <-told:
	case <-limit:
		return end()
	}
	return a, true
}

// agentGone ends the runs of the agent's subagents once the agent is there no more, after
// all it had said of them.
func (s *session) agentGone() {
	s.mu.Lock()
	none := len(s.children) == 0
	s.mu.Unlock()
	ended := make(chan struct{})
	s.conn.pace.inTurn(func() {
		defer close(ended)
		s.mu.Lock()
		s.gone = true
		why, wrong := harness.StopError, "Its agent exited."
		if s.closing {
			why, wrong = harness.StopCancelled, ""
		}
		var at []*subagent
		for _, sub := range s.children {
			if sub.run != nil {
				at = append(at, sub)
			}
		}
		s.mu.Unlock()
		for _, sub := range at {
			s.end(sub, why, wrong)
		}
	})
	if none {
		return
	}
	select {
	case <-ended:
	case <-time.After(exitWait):
	}
}
