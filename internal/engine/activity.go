package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// Activity analytics (GUI-021): what the agents did and how it went, folded from
// the transcripts into counts per hour and session. It is worked out when asked
// for, a session at a time, and only for sessions that have moved on, so nothing
// is added to a running turn and past sessions count from the first look.

// The kinds of ActivityCount.
const (
	activityTool     = "tool"     // Name is the tool; Failures, Millis running.
	activityTurn     = "turn"     // Name is why it ended; Millis long; at its start.
	activityDecision = "decision" // Name is actor:outcome; Millis waiting for the user.
	activityAsked    = "asked"    // Name is askedName; Count allowed, Failures denied.
	activityEvent    = "event"    // Name is one of the activity* names below.
)

const (
	eventEdit       = "edit"
	eventPR         = "pull_request"
	eventRewind     = "rewind"
	eventCompaction = "compaction"
	eventHandoff    = "handoff"
	eventError      = "error"
	// eventModeRefused is an agent's own switch to a looser mode, which stayed as it
	// was, and eventFormDeclined a form the user declined: a denied decision of the
	// user's that held nothing back (SEC-014).
	eventModeRefused  = "mode_refused"
	eventFormDeclined = "form_declined"
)

// A question about a longer command is not one a rule would be made from.
const maxAskedCommand = 1000

// askedName packs what the user was asked about, for a rule made from it.
func askedName(tool, command, path string) string { return tool + "\t" + command + "\t" + path }

type activityKey struct {
	day        string
	hour       int
	kind, name string
}

// foldActivity counts one transcript. Events up to copiedSeq were counted in the
// session a fork came from (SES-009).
func foldActivity(events []event.Event, copiedSeq int64) []store.ActivityCount {
	return foldActivityFrom(events, copiedSeq, 0)
}

// foldActivityFrom is foldActivity for events that start before what is new: events up
// to countedSeq were counted already, and are read only for what they say about a turn
// or a tool call that goes on after them.
func foldActivityFrom(events []event.Event, copiedSeq, countedSeq int64) []store.ActivityCount {
	counts := map[activityKey]*store.ActivityCount{}
	var cur int64
	bump := func(at time.Time, kind, name string, count, failures, millis int64) {
		if cur <= countedSeq {
			return
		}
		at = at.In(time.Local)
		k := activityKey{at.Format(time.DateOnly), at.Hour(), kind, name}
		c := counts[k]
		if c == nil {
			c = &store.ActivityCount{Day: k.day, Hour: k.hour, Kind: kind, Name: name}
			counts[k] = c
		}
		c.Count += count
		c.Failures += failures
		c.Millis += millis
	}
	type toolRun struct {
		name, kind string
		started    time.Time
		notRun     bool
		finished   bool
	}
	type ask struct {
		at                  time.Time
		tool, command, path string
		form                bool
	}
	tools := map[string]*toolRun{}
	asks := map[string]ask{}
	var turnStart time.Time
	// What an import replayed happened earlier, on a day nothing records.
	for _, ev := range events {
		if ev.Type == event.SessionImported {
			copiedSeq = max(copiedSeq, ev.Seq)
		}
	}
	for _, ev := range events {
		if ev.Seq <= copiedSeq {
			continue
		}
		cur = ev.Seq
		switch ev.Type {
		case event.UserMessageChunk:
			if turnStart.IsZero() {
				turnStart = ev.TS
			}
		case event.TurnStarted:
			turnStart = ev.TS
		case event.TurnEnded:
			var d event.TurnEndedData
			json.Unmarshal(ev.Data, &d)
			start, millis := ev.TS, int64(0)
			if !turnStart.IsZero() {
				start, millis = turnStart, ev.TS.Sub(turnStart).Milliseconds()
			}
			bump(start, activityTurn, cmp.Or(d.StopReason, "unknown"), 1, 0, millis)
			turnStart = time.Time{}
		case event.ToolCall:
			var d struct {
				ToolCallID string `json:"toolCallId"`
				Tool       string `json:"tool"`
				Kind       string `json:"kind"`
				Status     string `json:"status"`
			}
			json.Unmarshal(ev.Data, &d)
			if d.ToolCallID == "" || tools[d.ToolCallID] != nil {
				continue
			}
			name := d.Tool
			if name == "" {
				name = d.Kind
			}
			tools[d.ToolCallID] = &toolRun{name: name, kind: d.Kind, started: ev.TS}
		case event.ToolCallUpdate:
			var d struct {
				ToolCallID string `json:"toolCallId"`
				Status     string `json:"status"`
			}
			json.Unmarshal(ev.Data, &d)
			t := tools[d.ToolCallID]
			if t == nil || t.finished {
				continue
			}
			switch d.Status {
			case "in_progress":
				t.started = ev.TS // the wait for an approval is not running
			case "completed", "failed":
				t.finished = true
				var failures, millis int64
				if !t.notRun { // a denied or cancelled call never ran, and did not fail
					millis = ev.TS.Sub(t.started).Milliseconds()
					if d.Status == "failed" {
						failures = 1
					}
				}
				bump(ev.TS, activityTool, t.name, 1, failures, millis)
				if d.Status == "completed" && t.kind == string(permission.KindEdit) {
					bump(ev.TS, activityEvent, eventEdit, 1, 0, 0)
				}
			}
		case event.PermissionRequested:
			var d struct {
				RequestID string   `json:"requestId"`
				Tool      string   `json:"tool"`
				Command   string   `json:"command"`
				Paths     []string `json:"paths"`
				Form      any      `json:"form"`
			}
			json.Unmarshal(ev.Data, &d)
			a := ask{at: ev.TS, tool: d.Tool, command: d.Command, form: d.Form != nil}
			if len(d.Paths) == 1 {
				a.path = d.Paths[0]
			}
			asks[d.RequestID] = a
		case event.PermissionDecided:
			var d permission.Decision
			json.Unmarshal(ev.Data, &d)
			if t := tools[d.ToolCallID]; t != nil && d.Outcome != permission.Allowed {
				t.notRun = true
			}
			var millis int64
			if a, ok := asks[d.RequestID]; ok {
				millis = ev.TS.Sub(a.at).Milliseconds()
				if a.form && d.Outcome == permission.Denied {
					bump(ev.TS, activityEvent, eventFormDeclined, 1, 0, 0)
				}
				if d.Actor == permission.ActorUser && d.Outcome != permission.Cancelled && (a.command != "" || a.path != "") && len(a.command) <= maxAskedCommand {
					name := askedName(a.tool, a.command, a.path)
					if d.Outcome == permission.Allowed {
						bump(ev.TS, activityAsked, name, 1, 0, millis)
					} else {
						bump(ev.TS, activityAsked, name, 0, 1, millis)
					}
				}
			}
			bump(ev.TS, activityDecision, string(d.Actor)+":"+string(d.Outcome), 1, 0, millis)
		case event.ModeRefused:
			bump(ev.TS, activityEvent, eventModeRefused, 1, 0, 0)
		case event.PullRequest:
			bump(ev.TS, activityEvent, eventPR, 1, 0, 0)
		case event.Rewind:
			bump(ev.TS, activityEvent, eventRewind, 1, 0, 0)
		case event.Handoff:
			bump(ev.TS, activityEvent, eventHandoff, 1, 0, 0)
		case event.Error:
			bump(ev.TS, activityEvent, eventError, 1, 0, 0)
		case event.CompactionUpdate:
			var d event.CompactionData
			json.Unmarshal(ev.Data, &d)
			if d.Status == "completed" {
				bump(ev.TS, activityEvent, eventCompaction, 1, 0, 0)
			}
		}
	}
	out := make([]store.ActivityCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	return out
}

// ActivityRow is a store row, and for something the user was asked about, whether
// a rule now covers it.
type ActivityRow struct {
	store.ActivityRow
	Covered bool `json:"covered"`
}

// ActivityReport is what the analytics view works from. Pending counts sessions
// not folded yet; asking again continues.
type ActivityReport struct {
	Since   string        `json:"since"`
	Until   string        `json:"until"`
	Rows    []ActivityRow `json:"rows"`
	Pending int           `json:"pending"`
}

// activityBudget bounds the folding one report does, so a long history shows
// itself filling in rather than holding the page.
const activityBudget = 1500 * time.Millisecond

var (
	activityMu sync.Mutex
	// activityUnread is, by session, the last reason it could not be folded, so the
	// log says it once and not on every report. activityMu guards it.
	activityUnread = map[string]string{}
)

// foldStale folds sessions that have moved on, until the budget is spent, and
// reports how many it left.
func (e *Engine) foldStale(ctx context.Context) int {
	return e.foldStaleUntil(ctx, time.Now().Add(activityBudget))
}

// foldStaleUntil is foldStale until deadline. It folds at least one session, so a
// report that starts with its budget spent, as one that waited for another does,
// still moves on. One that cannot be read is logged once and stepped over, and the
// next report tries it again; a report that gets to the end with only such sessions
// left says none is, so the page stops asking.
func (e *Engine) foldStaleUntil(ctx context.Context, deadline time.Time) int {
	activityMu.Lock()
	defer activityMu.Unlock()
	stale, err := e.store.ActivityStale(ctx)
	if err != nil {
		log.Printf("engine: activity: %v", err)
		return 0
	}
	// What could not be read is remembered only while it is behind: one deleted, or
	// folded since, is forgotten.
	for id := range activityUnread {
		if !slices.ContainsFunc(stale, func(st store.StaleSession) bool { return st.ID == id }) {
			delete(activityUnread, id)
		}
	}
	folded := false
	for i, st := range stale {
		if folded && !time.Now().Before(deadline) {
			return len(stale) - i
		}
		if err := e.foldActivityOf(ctx, st); err != nil {
			if activityUnread[st.ID] != err.Error() {
				activityUnread[st.ID] = err.Error()
				log.Printf("engine: activity of %s cannot be counted: %v", st.ID, err)
			}
			continue
		}
		delete(activityUnread, st.ID)
		folded = true
	}
	return 0
}

// foldActivityOf counts what a session did since it was last folded. One that was
// never folded is read whole; one that was is read from the start of the turn its
// last fold ended in, since a turn's tool calls and questions are counted when they
// end, and added to what is counted. That is what a long session costs on each report,
// in place of reading all of it.
func (e *Engine) foldActivityOf(ctx context.Context, st store.StaleSession) error {
	from := int64(0)
	if st.ActivitySeq > 0 {
		// The start of the turn in which the last fold ended.
		e.store.ScanBack(ctx, st.ID, func(ev event.Event) bool {
			if ev.Seq <= st.ActivitySeq && ev.Type == event.TurnStarted {
				from = ev.Seq - 1
				return true
			}
			return false
		})
	}
	if from == 0 {
		evs, err := e.store.Events(ctx, st.ID, 0)
		if err != nil {
			return err
		}
		evs = upTo(evs, st.LastSeq)
		return e.store.ReplaceActivity(ctx, st.ID, st.LastSeq, foldActivity(evs, st.CopiedSeq))
	}
	evs, err := e.store.Events(ctx, st.ID, from)
	if err != nil {
		return err
	}
	evs = upTo(evs, st.LastSeq)
	return e.store.AddActivity(ctx, st.ID, st.LastSeq, foldActivityFrom(evs, st.CopiedSeq, st.ActivitySeq))
}

// upTo is the events with seq up to last. What follows is chunks the row does not
// count yet, or events appended since the list of stale sessions was made; they are
// folded next time, so none is counted twice.
func upTo(evs []event.Event, last int64) []event.Event {
	return evs[:sort.Search(len(evs), func(i int) bool { return evs[i].Seq > last })]
}

// ActivityReport returns the last days days of activity, today included.
func (e *Engine) ActivityReport(ctx context.Context, days int) (ActivityReport, error) {
	if days <= 0 || days > MaxUsageDays {
		days = MaxUsageDays
	}
	pending := e.foldStale(ctx)
	now := time.Now()
	rep := ActivityReport{Since: now.AddDate(0, 0, 1-days).Format(time.DateOnly), Until: now.Format(time.DateOnly), Pending: pending}
	rows, err := e.store.ActivityRowsSince(ctx, rep.Since)
	if err != nil {
		return ActivityReport{}, err
	}
	rules := e.ListRules("")
	rep.Rows = make([]ActivityRow, 0, len(rows))
	for _, r := range rows {
		row := ActivityRow{ActivityRow: r}
		if r.Kind == activityAsked {
			row.Covered = coveredByRule(rules, r.Name)
		}
		rep.Rows = append(rep.Rows, row)
	}
	return rep, nil
}

func askedRequest(name string) (permission.Request, bool) {
	parts := strings.Split(name, "\t")
	if len(parts) != 3 {
		return permission.Request{}, false
	}
	req := permission.Request{Tool: parts[0], Command: parts[1]}
	if parts[2] != "" {
		req.Paths = []string{parts[2]}
	}
	return req, true
}

func coveredByRule(rules []permission.Rule, name string) bool {
	req, ok := askedRequest(name)
	if !ok {
		return false
	}
	for _, r := range rules {
		if r.Effect == permission.Allow && !r.Pending && r.Matches(req, "") {
			return true
		}
	}
	return false
}

// AllowRepeated makes the rule that stops the question the user keeps answering
// the same way: exactly that command or file, everywhere, as "Allow always" does.
func (e *Engine) AllowRepeated(tool, command, path string) error {
	req, ok := askedRequest(askedName(tool, command, path))
	if !ok || tool == "" || (command == "" && path == "") {
		return errors.New("nothing to make a rule from")
	}
	r, ok := permission.RuleFor(req, "", permission.ScopeGlobal)
	if !ok && permission.CarriesCredential(command) {
		return errors.New("the command carries what looks like a password or a token, which a rule would keep in rules.yaml, so none was made")
	}
	if !ok {
		return fmt.Errorf("a rule cannot be made for %s", tool)
	}
	return e.AddRule(r)
}
