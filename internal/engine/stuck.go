package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// A session that is not getting on (HRN-020): its account limit reached, its turn
// limit reached, the same tool failing again and again, rewinds piling up, or turns
// ending in errors. Each says so once a turn, with a profile it could continue on: the
// session's own profile's onLimit for a limit, else the user's fallback for the agent.
// Continuing is HandOff, which also ends what the old session was waiting on and
// carries its last request over. DismissStuck puts the notice away until the next one.

const (
	stuckLimit        = "limit"
	stuckMaxTurns     = "max_turns"
	stuckToolFailures = "tool_failures"
	stuckRewinds      = "rewinds"
	stuckErrors       = "errors"

	// How many of each make a session stuck.
	failuresInARow = 3
	rewindsInATurn = 2
	errorTurns     = 2
)

type stuckState struct {
	tools    map[string]string // tool call ID to its tool
	denied   map[string]bool   // calls the user or a rule refused: no failure of the tool's
	failures map[string]int    // failures in a row, per tool
	rewinds  int
	errored  int
	said     map[string]bool // reasons already said this turn
	// onLimit is the profile to continue on when this turn ends.
	onLimit string
	// turn counts the turns started, and over says the last one has ended: the profile
	// for a reached limit is looked up after its event, and its turn may be over by then.
	turn int
	over bool
	// now is what the session is stuck on, for the attention view.
	now *event.StuckData
}

type stuckWatch struct {
	mu       sync.Mutex
	sessions map[string]*stuckState
	// dismissing keeps two dismissals of one notice from both recording it.
	dismissing sync.Mutex
}

func (w *stuckWatch) state(sid string) *stuckState {
	if w.sessions == nil {
		w.sessions = map[string]*stuckState{}
	}
	s := w.sessions[sid]
	if s == nil {
		s = &stuckState{tools: map[string]string{}, denied: map[string]bool{}, failures: map[string]int{}, said: map[string]bool{}}
		w.sessions[sid] = s
	}
	return s
}

// observe follows every event saved. It runs inside the store's append, so anything it
// emits goes out on its own goroutine.
func (e *Engine) observe(ev event.Event) {
	// A session settling may be an AFK run's issue or review ending (WFL-005).
	if ev.Type == event.SessionStatus {
		e.KickRuns()
	}
	e.observeHelper(ev)
	var d struct{ ToolCallID, Tool, Kind, Title, Outcome, Status, StopReason string }
	switch ev.Type {
	case event.ToolCall, event.PermissionDecided, event.ToolCallUpdate, event.TurnEnded:
		json.Unmarshal(ev.Data, &d)
	case event.TurnStarted, event.Rewind, event.LimitUpdate, event.HandedOff:
	default:
		return // most events: a turn's chunks
	}
	// A subagent is its agent's to get going again, and its run no tool (HRN-025).
	if e.helpers.own(ev.SID) != nil || strings.HasPrefix(d.ToolCallID, event.SubagentCard) {
		return
	}
	w := &e.stuck
	w.mu.Lock()
	s := w.state(ev.SID)
	var reason, detail, auto string
	say := func(r, d string) {
		if !s.said[r] {
			s.said[r] = true
			reason, detail = r, d
		}
	}
	switch ev.Type {
	case event.TurnStarted:
		s.rewinds, s.said, s.now = 0, map[string]bool{}, nil
		s.turn, s.over = s.turn+1, false
	case event.ToolCall:
		s.tools[d.ToolCallID] = cmp.Or(d.Tool, d.Kind, d.Title)
	case event.PermissionDecided:
		if d.Outcome == "denied" || d.Outcome == "cancelled" {
			s.denied[d.ToolCallID] = true
		}
	case event.ToolCallUpdate:
		id := d.ToolCallID
		tool := s.tools[id]
		switch d.Status {
		case "failed":
			if tool != "" && !s.denied[id] {
				s.failures[tool]++
				if s.failures[tool] == failuresInARow {
					say(stuckToolFailures, fmt.Sprintf("%s failed %d times in a row", tool, failuresInARow))
				}
			}
		case "completed":
			s.failures[tool] = 0
		}
	case event.Rewind:
		s.rewinds++
		if s.rewinds == rewindsInATurn {
			say(stuckRewinds, fmt.Sprintf("%d rewinds in one turn", rewindsInATurn))
		}
	case event.LimitUpdate:
		var d event.LimitData
		json.Unmarshal(ev.Data, &d)
		if win, ok := reachedWindow(d); ok {
			resets := "the agent did not say when it resets"
			if win.ResetsAt > 0 {
				resets = "it resets " + resetText(time.Unix(win.ResetsAt, 0))
			}
			say(stuckLimit, fmt.Sprintf("%s reached; %s", win.Label, resets))
		}
	case event.TurnEnded:
		if d.StopReason == "max_turns" {
			say(stuckMaxTurns, "the turn limit was reached")
		}
		if d.StopReason == "error" {
			s.errored++
			if s.errored == errorTurns {
				say(stuckErrors, fmt.Sprintf("%d turns in a row ended in an error", errorTurns))
			}
		} else {
			s.errored = 0
		}
		auto, s.onLimit, s.over = s.onLimit, "", true
	case event.HandedOff:
		s.now, s.onLimit = nil, ""
	}
	turn := s.turn
	w.mu.Unlock()
	if reason != "" {
		e.goSafely("the stuck watch", func() { e.sayStuck(ev.SID, reason, detail, turn) })
	}
	if auto != "" {
		e.goSafely("continuing on another profile", func() { e.continueOnLimit(ev.SID, auto) })
	}
}

// reachedWindow is the limit a report says is reached: the one that refused the turn, or
// else the first one rejected.
func reachedWindow(d event.LimitData) (event.LimitWindow, bool) {
	i := slices.IndexFunc(d.Windows, func(w event.LimitWindow) bool { return d.Refused != "" && w.ID == d.Refused })
	if i < 0 {
		i = slices.IndexFunc(d.Windows, func(w event.LimitWindow) bool { return w.Status == "rejected" })
	}
	if i < 0 {
		return event.LimitWindow{}, false
	}
	return d.Windows[i], true
}

// continueOnLimit hands a session that reached a limit off to the profile its own
// profile names for that (HRN-020), and says so when it cannot.
func (e *Engine) continueOnLimit(sid, profile string) {
	if _, err := e.HandOff(context.Background(), sid, profile, stuckLimit, true); err != nil {
		log.Printf("engine: continue %s on %s: %v", sid, profile, err)
		e.emit(sid, event.Notice, event.NoticeData{Message: "Could not continue on the profile set for a reached limit: " + err.Error()})
	}
}

// limitProfile is the profile that session ses continues on by itself at a limit, as its
// own profile's onLimit says.
func (e *Engine) limitProfile(ctx context.Context, ses session.Session) (config.Profile, bool) {
	project := e.sessionProject(ctx, ses)
	own, err := e.profileFor(project, cmp.Or(ses.ProfileID, config.DefaultProfileID))
	if err != nil || own.OnLimit == "" {
		return config.Profile{}, false
	}
	p, err := e.profileFor(project, own.OnLimit)
	return p, err == nil
}

// sayStuck records why a session is stuck and the profile it could continue on. For a
// limit reached in turn, with a profile to continue on by itself, that happens when the
// turn ends: now, if it ended while the profile was looked up, as it does when an agent
// reports the limit and ends its turn at once; never, if another turn has started.
func (e *Engine) sayStuck(sid, reason, detail string, turn int) {
	ctx := context.Background()
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return
	}
	d := event.StuckData{Reason: reason, Detail: detail}
	project := e.sessionProject(ctx, ses)
	if reason == stuckLimit {
		if p, ok := e.limitProfile(ctx, ses); ok {
			d.ProfileID, d.ProfileName, d.Auto = p.ID, p.Name, true
		}
	}
	if d.ProfileID == "" {
		if id := e.Config().Fallbacks[cmp.Or(ses.HarnessID, "builtin")]; id != "" && id != ses.ProfileID {
			if p, err := e.profileFor(project, id); err == nil {
				d.ProfileID, d.ProfileName = p.ID, p.Name
			}
		}
	}
	e.stuck.mu.Lock()
	s := e.stuck.state(sid)
	s.now = &d
	now := ""
	if d.Auto && s.turn == turn {
		if s.over {
			now = d.ProfileID
		} else {
			s.onLimit = d.ProfileID
		}
	}
	e.stuck.mu.Unlock()
	e.emit(sid, event.Stuck, d)
	if now != "" {
		e.continueOnLimit(sid, now)
	}
}

// stuckOn is what a session is stuck on now, or nil.
func (e *Engine) stuckOn(sid string) *event.StuckData {
	e.stuck.mu.Lock()
	defer e.stuck.mu.Unlock()
	if s := e.stuck.sessions[sid]; s != nil {
		return s.now
	}
	return nil
}

// DismissStuck puts away what a session is stuck on (HRN-020): the banner goes, and so
// does the session's entry in Needs attention, until it is stuck again. It records
// stuck_dismissed with the stuck event it answers; a session not stuck records nothing.
// A continuation a profile's onLimit set up still happens: this hides the notice and
// changes nothing else.
func (e *Engine) DismissStuck(ctx context.Context, sid string) error {
	e.stuck.dismissing.Lock()
	defer e.stuck.dismissing.Unlock()
	seq, err := e.stuckSeq(ctx, sid)
	if err != nil || seq == 0 {
		return err
	}
	// Gone before the event says so, as sayStuck sets it before its own: what the event
	// wakes, such as the phone's lists, reads the attention view at once.
	e.stuck.mu.Lock()
	if s := e.stuck.sessions[sid]; s != nil {
		s.now = nil
	}
	e.stuck.mu.Unlock()
	e.emit(sid, event.StuckDismissed, event.StuckDismissedData{StuckSeq: seq})
	return nil
}

// stuckSeq is the seq of the stuck event a session's banner shows, or 0: its last one,
// unless a turn started, the session continued elsewhere or the notice was dismissed
// after it. It reads the transcript and not the watch, which starts empty with the app.
func (e *Engine) stuckSeq(ctx context.Context, sid string) (int64, error) {
	var seq int64
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		switch ev.Type {
		case event.Stuck:
			seq = ev.Seq
			return true
		case event.TurnStarted, event.HandedOff, event.StuckDismissed:
			return true
		}
		return false
	})
	return seq, err
}

// HandOffResult is the session a handoff continued in, and the message that carries
// the old one's last request over.
type HandOffResult struct {
	Session  session.Session `json:"session"`
	Continue string          `json:"continue"`
}

// HandOff continues a session on another profile in one step (HRN-020): it stops the
// old session's turn and ends what it was waiting on, which nobody will answer there
// now, continues with HRN-012's handoff, links the two, and gives the message that
// carries the last request over. auto sends that message too.
func (e *Engine) HandOff(ctx context.Context, sid, profileID, reason string, auto bool) (HandOffResult, error) {
	e.stopTurn(sid, "Stopped, to continue in another session.")
	e.broker.CancelSession(sid, "the session continued in another")
	ses, err := e.SwitchProfile(ctx, sid, profileID)
	if err != nil {
		return HandOffResult{}, err
	}
	name := profileID
	if src, err := e.store.GetSession(ctx, sid); err == nil {
		if p, err := e.profileFor(e.sessionProject(ctx, src), profileID); err == nil {
			name = p.Name
		}
	}
	e.emit(sid, event.HandedOff, event.HandedOffData{ToSessionID: ses.ID, ToTitle: ses.Title, ProfileName: name, Reason: reason})
	res := HandOffResult{Session: ses}
	if events, err := e.store.Events(ctx, sid, 0); err == nil {
		if last := lastRequest(events); last != "" {
			res.Continue = "Continue the work handed over above. The last request in the previous session was:\n\n" + last
		}
	}
	if auto && res.Continue != "" {
		if _, err := e.Prompt(ctx, ses.ID, res.Continue); err != nil {
			return res, err
		}
	}
	return res, nil
}

// lastRequest is the text of the last message the user sent: not one the app wrote, as to
// report helpers or a failed check.
func lastRequest(events []event.Event) string {
	var cur, last strings.Builder
	keep := func() {
		if strings.TrimSpace(cur.String()) != "" {
			last.Reset()
			last.WriteString(cur.String())
		}
		cur.Reset()
	}
	for _, ev := range events {
		switch ev.Type {
		case event.TurnStarted:
			keep()
		case event.UserMessageChunk:
			var d event.MessageChunk
			if json.Unmarshal(ev.Data, &d) == nil && d.Content.Type == "text" && !(queued{via: d.Via}).fromApp() {
				cur.WriteString(d.Content.Text)
			}
		}
	}
	keep()
	return strings.TrimSpace(last.String())
}
