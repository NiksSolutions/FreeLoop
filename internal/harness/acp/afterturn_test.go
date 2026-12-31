package acp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// goesOnWith waits until the session says this of what its agent goes on with.
func (f *family) goesOnWith(t *testing.T, works, waits bool, when string) {
	t.Helper()
	var w, b bool
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if w, b = f.AfterTurn(); w == works && b == waits {
			return
		}
	}
	t.Fatalf("%s: works %v, waits %v; want %v, %v", when, w, b, works, waits)
}

// call is an update of a command's call, by an agent that says no more of its tool.
func call(kind, status string) acptest.Step {
	send := map[string]any{"sessionUpdate": kind, "toolCallId": "c1", "status": status}
	if kind == "tool_call" {
		send["title"], send["kind"] = "make test", "execute"
	}
	return acptest.Step{Send: send}
}

// NFR-PERF-004: a session says what its agent goes on with once a turn is over, and when that
// is over too.
func TestWhatAnAgentGoesOnWithAfterItsTurn(t *testing.T) {
	const hour = 3600.0
	for _, c := range []struct {
		name         string
		before, then []acptest.Step
		works, waits bool
	}{
		{"nothing", steps(acptest.Says("", "done")), steps(rests), false, false},
		{"its own work", steps(works), steps(rests), true, false},
		{"a command in the background", steps(acptest.Background(true, false)), steps(acptest.Background(true)), false, true},
		{"what is no work of its own", steps(acptest.Background(true)), steps(acptest.Background()), false, false},
		{"a call that is not over", steps(call("tool_call", "in_progress")), steps(call("tool_call_update", "completed")), false, true},
		{"a call that fails later", steps(call("tool_call", "pending")), steps(call("tool_call_update", "failed")), false, true},
		{"a time it set itself", acptest.Uses("w1", "ScheduleWakeup", map[string]any{"delaySeconds": hour}, "Next wakeup scheduled for 13:22:00 (in 3600s)."),
			acptest.Uses("w2", "ScheduleWakeup", map[string]any{"stop": true, "delaySeconds": hour}, "Cancelled the pending wakeup."), false, true},
		{"a time that has come", acptest.Uses("w1", "ScheduleWakeup", map[string]any{"delaySeconds": hour}, "Next wakeup scheduled."),
			acptest.Uses("w2", "ScheduleWakeup", map[string]any{"delaySeconds": 0.01}, "Next wakeup scheduled."), false, true},
		{"a job", acptest.Uses("j1", "CronCreate", map[string]any{"cron": "*/5 * * * *"}, "Scheduled recurring job c9751195 (Every 5 minutes)."),
			acptest.Uses("j2", "CronDelete", map[string]any{"id": "c9751195"}, "Cancelled job c9751195."), false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := familyOf(t, nil, nil)
			gate, open := acptest.Gate()
			u := f.sends(steps(c.before, acptest.Step{Answer: "end_turn"}, gate, c.then)...)
			u.ends(t, harness.StopEndTurn)
			f.goesOnWith(t, c.works, c.waits, "after the turn")
			open()
			f.goesOnWith(t, false, false, "once that is over")
		})
	}
}

// NFR-PERF-004: a job is there until it is cancelled itself, and one that failed was never
// set.
func TestJobsAreCountedByTheirID(t *testing.T) {
	var a afterTurn
	a.sets("CronCreate", "j1", nil, "Scheduled recurring job aa11 (Every minute). Next run: Dec 31 1:21pm (local).")
	a.sets("CronCreate", "j2", nil, "Scheduled one-shot task bb22 (7 3 28 2 *). Next run: Feb 28 3:07am.")
	a.sets("CronCreate", "j3", nil, "It said something else.")
	a.sets("CronDelete", "j4", map[string]any{"id": "cc33"}, "")
	a.sets("CronDelete", "j5", map[string]any{"id": "bb22"}, "")
	if len(a.jobs) != 2 || !a.jobs["aa11"] || !a.jobs["j3"] {
		t.Errorf("jobs %v", a.jobs)
	}
	f := familyOf(t, nil, nil)
	failed := acptest.Uses("j1", "CronCreate", map[string]any{"cron": "x"}, "")
	failed[2].Send["status"] = "failed"
	f.sends(failed...).ends(t, harness.StopEndTurn)
	f.goesOnWith(t, false, false, "after a job that was not set")
}

// NFR-PERF-004: a command the app runs for the agent goes on after the turn that started it.
func TestACommandRunsOnAfterTheTurn(t *testing.T) {
	f := familyOf(t, nil, func(p *harness.Params, _ *family) { p.Mode = permission.ModeBypass })
	f.sends(acptest.Step{Do: "BG sleep 60"}).ends(t, harness.StopEndTurn)
	term := f.runs(t, "term-1")
	f.goesOnWith(t, false, true, "after the turn")
	term.cancel()
	f.goesOnWith(t, false, false, "once the command is over")
}

// NFR-PERF-004: a call that was open when its turn was stopped may never be said to be over,
// so it counts no more. One that an earlier turn left still does.
func TestAStoppedTurnsCallsAreNotWaitedFor(t *testing.T) {
	f := familyOf(t, nil, nil)
	f.sends(call("tool_call", "in_progress")).ends(t, harness.StopEndTurn)
	second := call("tool_call", "in_progress")
	second.Send["toolCallId"] = "c2"
	u := f.sends(second, acptest.Says("", "at work"), acptest.Step{Stopped: true})
	f.has(t, "ses", "says at work")
	u.stop()
	u.ends(t, harness.StopCancelled)
	f.goesOnWith(t, false, true, "after the second turn was stopped")
	f.sends(call("tool_call_update", "completed")).ends(t, harness.StopEndTurn)
	f.goesOnWith(t, false, false, "once the first turn's call is over")
}

// NFR-PERF-004: with the agent goes all it had in the background.
func TestAnAgentThatIsGoneGoesOnWithNothing(t *testing.T) {
	f := familyOf(t, nil, nil)
	gate, open := acptest.Gate()
	f.sends(works, acptest.Background(false), acptest.Step{Answer: "end_turn"}, gate, acptest.Step{Exit: true}).ends(t, harness.StopEndTurn)
	f.goesOnWith(t, true, true, "after the turn")
	open()
	f.goesOnWith(t, false, false, "once the agent is gone")
}

// NFR-PERF-004, HRN-007: what Claude Code and Codex go on with after a turn, at their pinned
// versions and on a stand-in for their models, is told from rest. scripts/verify-agents.sh
// downloads the agents; without FREELOOP_AGENTS_DIR it skips.
func TestAgentsSayWhatTheyGoOnWith(t *testing.T) {
	dir := os.Getenv("FREELOOP_AGENTS_DIR")
	if dir == "" {
		t.Skip("set FREELOOP_AGENTS_DIR; see scripts/verify-agents.sh")
	}
	agents := presetAgents(dir)
	claude, codex := claudeAgent(dir), agents[slices.IndexFunc(agents, func(a presetAgent) bool { return a.id == "codex" })]
	uses := func(tool string, input map[string]any) map[string]any {
		return map[string]any{"name": tool, "input": input}
	}
	left := uses("Bash", map[string]any{"command": "sleep 3", "description": "Run the tests", "run_in_background": true})
	wakes := uses("ScheduleWakeup", map[string]any{"delaySeconds": 3600, "prompt": "Look again.", "reason": "The build runs", "noop": false})
	stays := uses("ScheduleWakeup", map[string]any{"stop": true})
	repeats := uses("CronCreate", map[string]any{"cron": "7 3 * * *", "prompt": "Look again.", "recurring": true})
	once := uses("CronCreate", map[string]any{"cron": "7 3 28 2 *", "prompt": "Look again.", "recurring": false})
	long := uses("Bash", map[string]any{"command": "sleep 30", "description": "Run the tests"})
	for _, c := range []struct {
		name  string
		agent presetAgent
		// does are the calls Claude Code's model makes. Codex's runs a command that outlives
		// the turn. With ends a turn is stopped in the middle of one, or fails.
		does []map[string]any
		ends harness.StopReason
		// waits is what the session says after the turn, and over that it says so no more
		// after a while.
		waits, over bool
	}{
		{"a command in the background", claude, []map[string]any{left}, harness.StopEndTurn, true, true},
		{"a time it set itself", claude, []map[string]any{wakes}, harness.StopEndTurn, true, false},
		{"a time it gave up", claude, []map[string]any{wakes, stays}, harness.StopEndTurn, false, false},
		{"a job", claude, []map[string]any{repeats}, harness.StopEndTurn, true, false},
		{"a job it cancelled", claude, []map[string]any{repeats, uses("CronDelete", map[string]any{})}, harness.StopEndTurn, false, false},
		{"a job done once, cancelled", claude, []map[string]any{once, uses("CronDelete", map[string]any{})}, harness.StopEndTurn, false, false},
		{"a turn that was stopped", claude, []map[string]any{long}, harness.StopCancelled, false, false},
		{"a turn that failed", claude, nil, harness.StopError, false, false},
		{"a command that runs on", codex, []map[string]any{left}, harness.StopEndTurn, true, true},
		{"a turn that was stopped", codex, []map[string]any{long}, harness.StopCancelled, false, false},
	} {
		t.Run(c.agent.id+" "+c.name, func(t *testing.T) {
			if _, err := os.Stat(c.agent.argv[0]); err != nil {
				t.Fatal(err)
			}
			stand := standInAnthropic(t, "after", c.does...)
			if c.agent.id == "codex" {
				// It waits this long for a command before that is one in the background.
				do := standIn{command: "sleep 3", input: map[string]any{"yield_time_ms": 250}}
				if c.ends == harness.StopCancelled {
					do = standIn{command: "sleep 30", input: map[string]any{"yield_time_ms": 20000}}
				}
				stand = standInModel(t, "after", do)
			}
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// A job is cancelled by the ID the agent answered with.
				body, _ := io.ReadAll(r.Body)
				if id := scheduled.FindSubmatch(body); id != nil && len(c.does) > 1 {
					c.does[1]["input"] = map[string]any{"id": string(id[1])}
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				if c.ends == harness.StopError && r.Method == http.MethodPost {
					http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`, http.StatusBadRequest)
					return
				}
				stand.ServeHTTP(w, r)
			}))
			defer model.Close()
			f := realAgent(t, c.agent, model.URL)
			turn, stop := context.WithCancel(context.Background())
			defer stop()
			if c.ends == harness.StopCancelled {
				go func() {
					f.has(t, "ses", "call sleep 30")
					time.Sleep(time.Second) // in the middle of the command
					stop()
				}()
			}
			if why, err := f.Prompt(turn, harness.Prompt{Text: "Go."}); why != c.ends {
				t.Fatalf("the turn ended %q: %v", why, err)
			}
			said := func() (done, words int) {
				for _, l := range f.of("ses") {
					if strings.HasPrefix(l, "call ") && strings.Contains(l, " completed") {
						done++
					} else if l == "says done" {
						words++
					}
				}
				return done, words
			}
			if done, _ := said(); c.agent.id != "codex" && c.ends == harness.StopEndTurn && done != len(c.does) {
				t.Fatalf("%d calls were made, want %d:\n%s", done, len(c.does), strings.Join(f.of("ses"), "\n"))
			}
			_, before := said()
			f.goesOnWith(t, false, c.waits, "after the turn")
			if !c.over {
				return
			}
			// Claude Code takes up what the command left by itself, a moment after it is over,
			// in which it rests; Codex does not.
			if c.agent.id == claude.id {
				for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
					if _, now := said(); now > before {
						break
					} else if time.Now().After(deadline) {
						t.Fatal("the agent did not take up what the command left")
					}
				}
			}
			f.goesOnWith(t, false, false, "once that is over")
		})
	}
}

// scheduled finds the ID of a job in what Claude Code tells its model.
var scheduled = regexp.MustCompile(`Scheduled [\w -]*?([0-9a-f]{8})\b`)

// realAgent starts a real agent on the model at url. What it asks is allowed.
func realAgent(t *testing.T, a presetAgent, url string, with ...func(*harness.Params)) *family {
	t.Helper()
	home := environment.Canonical(t.TempDir())
	t.Setenv("HOME", home)
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	if a.home != nil {
		a.home(t, home, url)
	}
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Env: a.env(url)})
	if err != nil {
		t.Fatal(err)
	}
	f := &family{transcripts: &transcripts{}, root: root}
	f.broker = permission.NewBroker(policy, f.emit)
	p := harness.Params{SessionID: "ses", Env: env, Trusted: func() bool { return true }, Broker: f.broker, Mode: permission.ModeAsk,
		OwnSubagents: f.transcripts, Emit: func(typ event.Type, data any) { f.emit("ses", typ, data) }}
	for _, w := range with {
		w(&p)
	}
	s, err := a.harness(t).NewSession(context.Background(), p)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	f.session = s.(*session)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(func() { stop(); s.Close() })
	go func() {
		for ; ctx.Err() == nil; time.Sleep(20 * time.Millisecond) {
			for _, r := range f.broker.Pending() {
				f.broker.Decide(r.ID, r.Options[slices.IndexFunc(r.Options, func(o permission.Option) bool { return o.Kind == "allow_once" })].ID, "", "")
			}
		}
	}()
	return f
}
