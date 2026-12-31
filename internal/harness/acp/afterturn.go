package acp

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

// What an agent goes on with once its turn is over (NFR-PERF-004). The engine ends an idle
// one, and with its process whatever it left running and meant to come back to, so a session
// says what there is:
//
//   - Claude Code tells whether it works, which it does by itself once something it put in
//     the background is over, and what it has there: commands, monitors, subagents. A time
//     it set itself shows only in the call that set it.
//   - Codex leaves the call of a command that runs on open until the command is over.
//   - Any agent may leave a command running that the app runs for it.
//
// The other agents say nothing of the kind. For them what they report between turns counts,
// as it does for all (the engine's Emit).

// tasksChanged is Claude Code's list of what it has in the background, sent whole at each
// change. It starts with none.
const tasksChanged = "background_tasks_changed"

// afterTurn is what a session knows of that; its mu guards it.
type afterTurn struct {
	// works is whether the agent said last that it works, and tasks how much it has in the
	// background.
	works bool
	tasks int
	// wake is when it goes on by itself, and jobs are those it set for certain times, by ID.
	// One that is done once stays here until the agent ends, since it does not say when it was.
	wake time.Time
	jobs map[string]bool
}

// AfterTurn implements harness.AfterTurn.
func (s *session) AfterTurn() (works, waits bool) {
	select {
	case <-s.conn.Done():
		return false, false // with the agent went all it had
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	waits = s.after.tasks > 0 || len(s.after.jobs) > 0 || time.Now().Before(s.after.wake)
	for _, c := range s.calling {
		waits = waits || c.turn > 0
	}
	for _, t := range s.terms {
		select {
		case <-t.done:
		default:
			waits = true
		}
	}
	return s.after.works, waits
}

// dropCalls has the calls that turn left open count no more, once it was stopped or failed:
// an agent may never say of those that they are over.
func (s *session) dropCalls(turn int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, c := range s.calling {
		if c.turn == turn {
			c.turn = 0
			s.calling[id] = c
		}
	}
}

// jobNamed finds the ID of a job in the answer to the call that set it: "Scheduled recurring
// job c9751195 (Every minute)." or "Scheduled one-shot task 26c8e3d9 (7 3 28 2 *)."
var jobNamed = regexp.MustCompile(`^Scheduled .*?(\S+) \(`)

// sets takes in a call of Claude Code's that is over, by the tool, what it was given and
// what it answered, if it set or cancelled a time.
func (a *afterTurn) sets(tool, call string, input map[string]any, answer any) {
	switch tool {
	case "ScheduleWakeup":
		// One at a time: another takes the place of the one before, or ends it.
		a.wake = time.Time{}
		if stop, _ := input["stop"].(bool); !stop {
			secs, _ := strconv.ParseFloat(fmt.Sprint(input["delaySeconds"]), 64)
			a.wake = time.Now().Add(time.Duration(secs * float64(time.Second)))
		}
	case "CronCreate":
		if a.jobs == nil {
			a.jobs = map[string]bool{}
		}
		id := call
		if m := jobNamed.FindStringSubmatch(fmt.Sprint(answer)); m != nil {
			id = m[1]
		}
		a.jobs[id] = true
	case "CronDelete":
		delete(a.jobs, fmt.Sprint(input["id"]))
	}
}
