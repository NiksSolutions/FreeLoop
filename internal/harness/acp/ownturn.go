package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// What an agent goes on to do by itself, once its turn is over, is a turn of its own (HRN-026):
// the session is at work, Stop stops it, and what follows a turn's end follows this one's.
// Claude Code does so when a command it left running is over or a time it set itself has come,
// and says when it begins and when it is done. Nobody could tell the end of what another agent
// does between turns, so that shows and is no turn.

// ownLook is how long an agent is at work by itself before that is a turn, unless it says or
// does something sooner. What is over by then was none.
var ownLook = time.Second

// ownTurn is a turn the agent began by itself.
type ownTurn struct {
	// begun is closed once its start is recorded, and over has how it ended.
	begun chan struct{}
	over  chan answer
}

// takesState takes in the agent's word on whether it rests. That it works, after it rested, is
// the beginning of something new.
func (s *session) takesState(rests bool) {
	s.mu.Lock()
	anew := !rests && s.atRest
	s.states, s.atRest = true, rests
	s.after.works = !rests
	s.mu.Unlock()
	if rests {
		s.isDone(answer{res: sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}})
	} else if anew {
		s.goesAlone()
	}
	s.moved()
}

// compacts is the tool Claude Code's adapter shows as called while Claude Code makes its
// context shorter, which it also does by itself, some time after its last turn.
const compacts = "compact"

// showsWork notes that the agent itself says or does something, before that is recorded; news
// is false for what tells the user nothing. With no turn going on it is the first of a new one,
// also when its word that it works did not come: between two things that it takes up in a row it
// does not rest.
func (s *session) showsWork(news bool) {
	s.mu.Lock()
	s.news = s.news || news
	alone := s.turn == nil && s.ownTurn == nil && s.states && !s.atRest
	s.mu.Unlock()
	if alone {
		s.goesAlone()
		s.beginsAlone()
	}
}

// goesAlone notes that the agent went to work by itself, and has that be a turn if it goes on.
func (s *session) goesAlone() {
	s.mu.Lock()
	first := !s.alone && s.p.OwnTurn != nil
	s.alone = s.alone || first
	s.mu.Unlock()
	if first {
		s.lookAlone()
	}
}

// lookAlone looks in a moment whether the agent still works by itself with no turn for it, and
// again while that is so: the turn before it may not be quite over.
func (s *session) lookAlone() {
	time.AfterFunc(ownLook, func() {
		// In line with what the agent sends, so that a turn begins before what is said in it.
		s.conn.pace.inTurn(func() {
			select {
			case <-s.conn.Done():
				return
			default:
			}
			s.mu.Lock()
			alone := s.alone && s.ownTurn == nil
			s.mu.Unlock()
			if alone && !s.beginsAlone() {
				s.lookAlone()
			}
		})
	})
}

// beginsAlone makes what the agent does by itself a turn, unless one goes on.
func (s *session) beginsAlone() bool {
	s.mu.Lock()
	if s.p.OwnTurn == nil || s.turn != nil || s.ownTurn != nil {
		s.mu.Unlock()
		return false
	}
	own := &ownTurn{begun: make(chan struct{}), over: make(chan answer, 1)}
	s.ownTurn = own
	s.mu.Unlock()
	ctx := s.p.OwnTurn()
	s.mu.Lock()
	if ctx == nil {
		s.ownTurn = nil
		s.mu.Unlock()
		return false
	}
	s.begins(ctx)
	s.mu.Unlock()
	s.p.Emit(event.TurnStarted, event.TurnStartedData{Own: true})
	s.works(true, "")
	close(own.begun)
	return true
}

// OwnTurn implements harness.OwnTurns.
func (s *session) OwnTurn(ctx context.Context) (harness.StopReason, error) {
	s.mu.Lock()
	own := s.ownTurn
	s.mu.Unlock()
	<-own.begun
	s.mu.Lock()
	turn := s.turns
	s.mu.Unlock()
	done := make(chan answer, 1)
	go func() { done <- s.ownAnswer(ctx, own, turn) }()
	return s.follow(ctx, turn, done)
}

// ownAnswer waits for the end of the turn own, as the agent says it. Should its word not come,
// it counts as done after a while without a sign, as in goesOn.
func (s *session) ownAnswer(ctx context.Context, own *ownTurn, turn int) answer {
	look := time.NewTicker(ownLook)
	defer look.Stop()
	for {
		select {
		case a := <-own.over:
			if ctx.Err() != nil {
				a.err = nil // what a stop cut off did not fail
			}
			return a
		case <-s.conn.Done():
			return answer{err: harness.ErrAgentExited}
		case <-look.C:
			s.mu.Lock()
			quiet := s.waiting == 0 && time.Since(s.heard) > quietWait
			for _, c := range s.calling {
				quiet = quiet && c.turn != turn
			}
			s.mu.Unlock()
			if quiet {
				return answer{res: sdk.PromptResponse{StopReason: sdk.StopReasonEndTurn}}
			}
		}
	}
}

// isDone notes that the agent is done with what it did by itself, and how that went.
func (s *session) isDone(a answer) {
	s.mu.Lock()
	own := s.ownTurn
	a.silent = !s.news
	s.alone, s.news = false, false
	s.mu.Unlock()
	if own == nil {
		return
	}
	select {
	case own.over <- a:
	default: // it said so before
	}
}

// sdkResult is the message Claude Code ends its work with: how many model calls that took,
// and how it went.
type sdkResult struct {
	Subtype string   `json:"subtype"`
	Turns   int      `json:"num_turns"`
	Failed  bool     `json:"is_error"`
	Result  string   `json:"result"`
	Errors  []string `json:"errors"`
	Ended   string   `json:"terminal_reason"`
	Stop    string   `json:"stop_reason"`
	// Denials are the calls refused in it.
	Denials []map[string]any `json:"permission_denials"`
}

// takesWork takes in a message of Claude Code's that says how its work goes; params is what it
// came in. A result that no model call was made for stands for something it answers together
// with the next.
func (s *session) takesWork(m sdkMessage, params json.RawMessage) {
	switch {
	case m.Type == "assistant" && m.Parent == nil:
		s.wrong = strings.Trim(string(m.Wrong), `"`)
	case m.RateLimit != nil:
		s.limit = m.RateLimit
	case m.Type == "result":
		var p struct {
			Message sdkResult `json:"message"`
		}
		// What cannot be read of it leaves the rest.
		json.Unmarshal(params, &p)
		if p.Message.Turns > 0 || p.Message.Failed {
			s.isDone(s.endOfWork(p.Message))
			s.wrong, s.limit = "", nil
		}
	}
}

// signedOut finds what Claude Code says when its account is.
var signedOut = regexp.MustCompile(`(?i)\brun /login\b`)

// endOfWork is how the work that a result ends went, as the agent's adapter tells it of a
// prompt's. Of what the agent does by itself the adapter tells nothing.
func (s *session) endOfWork(r sdkResult) answer {
	ended := func(why sdk.StopReason) answer { return answer{res: sdk.PromptResponse{StopReason: why}} }
	text := cmp.Or(r.Result, strings.Join(r.Errors, ", "), r.Subtype)
	// In auto mode one that went well counts as failed too, when it could not check a call.
	unchecked := func(d map[string]any) bool { return d["auto_mode_unchecked"] != nil }
	switch {
	case strings.HasPrefix(r.Ended, "aborted"):
		return ended(sdk.StopReasonCancelled)
	case r.Stop == "refusal":
		return ended(sdk.StopReasonRefusal)
	case r.Failed && signedOut.MatchString(text):
		return answer{err: &sdk.RequestError{Code: -32000, Message: text}}
	case r.Stop == "max_tokens":
		return ended(sdk.StopReasonMaxTokens)
	case !r.Failed, r.Subtype == "success" && r.Ended == "completed" && slices.ContainsFunc(r.Denials, unchecked):
		return ended(sdk.StopReasonEndTurn)
	case s.wrong == "rate_limit" && s.limit != nil && s.limit.Status == "rejected":
		// The account's limit, which an unattended run waits for (reportRefusal).
		q := quotaError{RateLimit: s.limit}
		if s.limit.ResetsAt > 0 {
			q.ResetsAt = time.Unix(s.limit.ResetsAt, 0).UTC().Format(time.RFC3339)
		}
		data, _ := json.Marshal(q)
		return answer{err: &sdk.RequestError{Code: quotaExceeded, Message: text, Data: data}}
	}
	return answer{err: errors.New(text)}
}
