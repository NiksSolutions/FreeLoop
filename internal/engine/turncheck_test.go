package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// doer is a model that does what a prompt says: "write <path> <content>" writes a file,
// "run <command>" runs a command, anything else gets an answer and no call. A failed check
// it is sent has it do onFailure, when that is set.
type doer struct {
	byPrompt
	onFailure string
	// notes are what came before a message, for the model alone.
	notes []string
}

func (d *doer) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	last := req.Messages[len(req.Messages)-1]
	if strings.HasPrefix(last.Parts[0].Text, "Note from Freeloop") && len(last.Parts) > 1 {
		d.mu.Lock()
		d.notes = append(d.notes, last.Parts[0].Text)
		d.mu.Unlock()
		last.Parts = last.Parts[1:]
		req.Messages = append(slices.Clone(req.Messages[:len(req.Messages)-1]), last)
	}
	text := last.Parts[0].Text
	if d.onFailure != "" && strings.HasPrefix(text, "Note from Freeloop") {
		text = d.onFailure
	}
	if last.Parts[0].Type == provider.PartToolResult || strings.HasPrefix(text, "write ") {
		return d.byPrompt.Stream(ctx, req)
	}
	d.mu.Lock()
	d.requests = append(d.requests, req)
	d.mu.Unlock()
	msg := provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Type: provider.PartText, Text: "nothing to do"}}}
	stop := provider.StopEndTurn
	if cmd, ok := strings.CutPrefix(text, "run "); ok {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		msg.Parts = []provider.Part{{Type: provider.PartToolUse, ToolCallID: "run1", ToolName: "shell", Input: in}}
		stop = provider.StopToolUse
	}
	ch := make(chan provider.Event, 1)
	ch <- provider.Event{Type: provider.EventDone, Message: &msg, StopReason: stop}
	close(ch)
	return ch, nil
}

// checkedSession is a session of a trusted project, on one of the two kinds of agent,
// with the prompts that make its agent change a file, run a command and change nothing.
type checkedSession struct {
	e    *Engine
	sid  string
	root string
	prov *doer
	// edit changes a file through the agent's own tool; run is the prompt for a command.
	edit    string
	run     func(cmd string) string
	nothing string
}

// set gives the project a check that only shows its result.
func (s checkedSession) set(t *testing.T, command string) {
	t.Helper()
	none := 0
	s.setCheck(t, config.Check{Command: command, Rounds: &none})
}

func (s checkedSession) setCheck(t *testing.T, c config.Check) {
	t.Helper()
	ses, err := s.e.store.GetSession(context.Background(), s.sid)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.e.SetProjectCheck(context.Background(), ses.ProjectID, c); err != nil {
		t.Fatal(err)
	}
}

// ask sends a prompt and waits until the session is done, allowing what it asks for.
func (s checkedSession) ask(t *testing.T, prompt string) {
	t.Helper()
	if _, err := s.e.Prompt(context.Background(), s.sid, prompt); err != nil {
		t.Fatal(err)
	}
	s.settle(t)
}

func (s checkedSession) settle(t *testing.T) {
	t.Helper()
	until(t, "the session's turn and check", func() bool {
		s.allow()
		return !s.e.turnRunning(s.sid)
	})
}

// allow answers what the session waits for.
func (s checkedSession) allow() {
	for _, r := range s.e.PendingPermissions() {
		for _, o := range r.Options {
			if o.Kind == "allow_once" {
				s.e.Decide(DecideRequest{RequestID: r.ID, OptionID: o.ID})
			}
		}
	}
}

// checks are the session's turn_check events.
func (s checkedSession) checks(t *testing.T) []event.TurnCheckData {
	t.Helper()
	evs, err := s.e.Events(context.Background(), s.sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []event.TurnCheckData
	for _, ev := range evs {
		if ev.Type == event.TurnCheck {
			var d event.TurnCheckData
			json.Unmarshal(ev.Data, &d)
			out = append(out, d)
		}
	}
	return out
}

func statuses(checks []event.TurnCheckData) string {
	var out []string
	for _, c := range checks {
		out = append(out, c.Status)
	}
	return strings.Join(out, " ")
}

// eachAgent runs a test for the built-in agent and for the reference ACP agent: the check
// is the same for every agent (HRN-001).
func eachAgent(t *testing.T, test func(t *testing.T, s checkedSession)) {
	t.Run("built-in", func(t *testing.T) {
		t.Parallel()
		test(t, builtinChecked(t, ""))
	})
	t.Run("reference agent", func(t *testing.T) {
		t.Parallel()
		e, ses := referenceAgentSession(t, t.TempDir())
		t.Cleanup(func() { e.Close() })
		if _, err := e.SetProjectTrust(context.Background(), ses.ProjectRoot, true); err != nil {
			t.Fatal(err)
		}
		test(t, checkedSession{e: e, sid: ses.ID, root: ses.ProjectRoot, edit: "edit the notes",
			run: func(cmd string) string { return "RUN 10000 " + cmd }, nothing: "RUN 10000 true"})
	})
}

// builtinChecked is a session of the built-in agent, in an environment with a secret when
// one is given.
func builtinChecked(t *testing.T, secret string) checkedSession {
	t.Helper()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	t.Cleanup(func() {
		// A test that quits the app closed it already.
		if !e.isClosing() {
			e.Close()
		}
	})
	prov := &doer{}
	e.mu.Lock()
	e.providers.built["doer"] = &configuredProvider{cfg: config.Provider{ID: "doer", Name: "Doer", Type: "scripted"}, p: prov}
	e.mu.Unlock()
	env := ""
	if secret != "" {
		info, err := e.SaveEnvironment(SaveEnvironmentRequest{Name: "Work", Secrets: map[string]string{"GITHUB_TOKEN": secret}})
		if err != nil {
			t.Fatal(err)
		}
		env = info.ID
	}
	root := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "doer", Model: "m", Mode: "accept_edits", EnvironmentID: env})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	return checkedSession{e: e, sid: ses.ID, root: root, prov: prov, edit: "write notes.txt changed",
		run: func(cmd string) string { return "run " + cmd }, nothing: "just talk"}
}

// HRN-024: a turn that changed a file runs the project's check once, after the agent has
// ended, in the session's folder. Exit 0 is passed and any other code failed, with the
// end of the output; a turn that changed nothing runs none, and neither does a project
// without a check.
func TestACheckRunsWhenATurnChangedFiles(t *testing.T) {
	t.Parallel()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		marker := filepath.Join(t.TempDir(), "ran")
		ran := func() int {
			b, _ := os.ReadFile(marker)
			return strings.Count(string(b), "x")
		}
		s.ask(t, s.edit)
		if n := len(s.checks(t)); n != 0 {
			t.Fatalf("a project without a check recorded %d", n)
		}

		s.set(t, "echo x >> "+shPath(marker)+"; test -f notes.txt && echo all good")
		// Any change counts, so the file is another than before for both agents.
		os.WriteFile(filepath.Join(s.root, "notes.txt"), []byte("as it was"), 0o644)
		s.ask(t, s.edit)
		checks := s.checks(t)
		if statuses(checks) != "running passed" || ran() != 1 {
			t.Fatalf("checks = %q, ran %d times", statuses(checks), ran())
		}
		if c := checks[1]; c.ExitCode == nil || *c.ExitCode != 0 || !strings.Contains(c.Output, "all good") || !strings.Contains(c.Command, "test -f notes.txt") {
			t.Errorf("the passed check says %+v", c)
		}
		if ses, _ := s.e.store.GetSession(context.Background(), s.sid); ses.Status != session.StatusIdle {
			t.Errorf("the session is %s after its check", ses.Status)
		}

		s.ask(t, s.nothing)
		if got := s.checks(t)[2:]; statuses(got) != "unchanged" || ran() != 1 {
			t.Fatalf("a turn that changed nothing: %q, ran %d times", statuses(got), ran())
		}

		s.set(t, "echo first; echo the test failed >&2; exit 3")
		os.WriteFile(filepath.Join(s.root, "notes.txt"), []byte("as it was"), 0o644)
		s.ask(t, s.edit)
		got := s.checks(t)[3:]
		if statuses(got) != "running failed" || got[1].ExitCode == nil || *got[1].ExitCode != 3 || !strings.Contains(got[1].Output, "the test failed") {
			t.Fatalf("a failing check: %+v", got)
		}
	})
}

// HRN-024: a shell command that says nothing of an edit counts when it changed a file,
// and does not when it changed none.
func TestAShellCommandsChangeIsChecked(t *testing.T) {
	t.Parallel()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		s.set(t, "true")
		s.ask(t, s.run("echo hi"))
		s.ask(t, s.run("echo hi > made.txt"))
		if got := statuses(s.checks(t)); got != "unchanged running passed" {
			t.Fatalf("checks = %q", got)
		}
	})
}

// HRN-024: the turn's end says a check follows, and the session's idle status comes after
// the check, for every agent.
func TestTheSessionIsAtWorkUntilItsCheckEnds(t *testing.T) {
	t.Parallel()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		ctx := context.Background()
		gate := filepath.Join(t.TempDir(), "go")
		s.set(t, "until test -f "+shPath(gate)+"; do sleep 0.05; done")
		if _, err := s.e.Prompt(ctx, s.sid, s.edit); err != nil {
			t.Fatal(err)
		}
		until(t, "the check to run", func() bool { s.allow(); return statuses(s.checks(t)) == "running" })
		if ses, _ := s.e.store.GetSession(ctx, s.sid); ses.Status != session.StatusRunning || !s.e.turnRunning(s.sid) {
			t.Errorf("the session is %s while its check runs, in a turn: %v", ses.Status, s.e.turnRunning(s.sid))
		}
		if got := s.e.taskState(ctx, s.sid); got != config.TaskRunning {
			t.Errorf("a queue task of the session is %q while its check runs", got)
		}
		res, err := s.e.Prompt(ctx, s.sid, s.nothing)
		if err != nil || !res.Queued {
			t.Fatalf("a message during the check: %+v, %v", res, err)
		}
		os.WriteFile(gate, nil, 0o644)
		s.settle(t)
		if got := s.e.taskState(ctx, s.sid); got != config.TaskDone {
			t.Errorf("a queue task of the session is %q after its check", got)
		}
		evs, _ := s.e.Events(ctx, s.sid, 0, 0)
		var got []string
		for _, ev := range evs {
			var d struct {
				Status   string `json:"status"`
				Checking bool   `json:"checking"`
			}
			json.Unmarshal(ev.Data, &d)
			switch ev.Type {
			case event.TurnStarted:
				got = append(got, "turn")
			case event.TurnEnded:
				if !d.Checking {
					t.Errorf("a turn's end does not say that a check follows")
				}
				got = append(got, "ended")
			case event.TurnCheck:
				got = append(got, d.Status)
			case event.SessionStatus:
				// A session starts idle, before its first turn.
				if d.Status == "idle" && len(got) > 0 {
					got = append(got, "idle")
				}
			}
		}
		want := "turn ended running passed idle turn ended unchanged idle"
		if strings.Join(got, " ") != want {
			t.Errorf("events:\n got %s\nwant %s", strings.Join(got, " "), want)
		}
	})
}

// HRN-024: Stop during the check stops its command, and the session says so. A turn the
// user stopped runs no check.
func TestStopDuringACheck(t *testing.T) {
	t.Parallel()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		ctx := context.Background()
		after := filepath.Join(t.TempDir(), "after")
		s.setCheck(t, config.Check{Command: "sleep 30; echo x > " + shPath(after)})
		if _, err := s.e.Prompt(ctx, s.sid, s.edit); err != nil {
			t.Fatal(err)
		}
		until(t, "the check to run", func() bool { s.allow(); return statuses(s.checks(t)) == "running" })
		began := time.Now()
		s.e.Cancel(s.sid)
		s.settle(t)
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("the stop took %s", took)
		}
		if got := s.checks(t); statuses(got) != "running stopped" || got[1].ExitCode != nil {
			t.Fatalf("checks = %+v", got)
		}
		if !hasNotice(t, s.e, s.sid, "You stopped the check.") {
			t.Error("the conversation does not say that the user stopped the check")
		}
		if _, err := os.Stat(after); err == nil {
			t.Error("the check's command went on after Stop")
		}
		if ses, _ := s.e.store.GetSession(ctx, s.sid); ses.Status != session.StatusIdle {
			t.Errorf("the session is %s after the stop", ses.Status)
		}
	})
}

// HRN-024: a turn that failed, or that the user stopped, runs no check, whatever it
// changed.
func TestAFailedOrStoppedTurnRunsNoCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		s.set(t, "true")
		if _, err := s.e.Prompt(ctx, s.sid, s.run("echo hi > made.txt; sleep 30")); err != nil {
			t.Fatal(err)
		}
		until(t, "the command's file", func() bool {
			s.allow()
			_, err := os.Stat(filepath.Join(s.root, "made.txt"))
			return err == nil
		})
		s.e.Cancel(s.sid)
		s.settle(t)
		if got := s.checks(t); len(got) != 0 {
			t.Errorf("a stopped turn has checks %q", statuses(got))
		}
	})
	t.Run("failed", func(t *testing.T) {
		t.Parallel()
		e := openTest(t, t.TempDir())
		defer e.Close()
		ses, root := demoSession(t, e, "x", "accept_edits")
		p := mustProject(t, e, root)
		if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
			t.Fatal(err)
		}
		if err := e.SetProjectCheck(ctx, p.ID, config.Check{Command: "true"}); err != nil {
			t.Fatal(err)
		}
		r := &runtime{sid: ses.ID}
		got, held := e.holdForCheck(r, event.TurnEnded, event.TurnEndedData{StopReason: "error"})
		if d := got.(event.TurnEndedData); held || d.Checking || r.check != nil {
			t.Errorf("a failed turn waits for a check: %+v", d)
		}
	})
}

// HRN-024: a check that does not end is stopped with its processes, and one that cannot
// start is shown with its reason.
func TestACheckThatRunsOutOfTimeOrCannotStart(t *testing.T) {
	old := checkLimit
	checkLimit = func(config.Check) time.Duration { return 2 * time.Second }
	defer func() { checkLimit = old }()
	// Not parallel with the others, whose checks would get the short limit: a group of
	// its own, waited for here.
	t.Run("both agents", func(t *testing.T) {
		eachAgent(t, func(t *testing.T, s checkedSession) {
			after := filepath.Join(t.TempDir(), "after")
			// The part that would write the file is a child of the check's shell.
			// It would go back, and does not: only a failure does.
			s.setCheck(t, config.Check{Command: "echo waiting; (sleep 5; echo x > " + shPath(after) + ") ; true"})
			s.ask(t, s.edit)
			got := s.checks(t)
			if statuses(got) != "running timeout" || got[1].ExitCode != nil || !strings.Contains(got[1].Output, "waiting") {
				t.Fatalf("checks = %+v", got)
			}
			time.Sleep(4 * time.Second)
			if _, err := os.Stat(after); err == nil {
				t.Error("a process of the check went on after its time")
			}
		})
	})
	t.Run("cannot start", func(t *testing.T) {
		s := builtinChecked(t, "")
		s.setCheck(t, config.Check{Command: "true"})
		s.ask(t, s.nothing)
		s.e.mu.Lock()
		r := s.e.runtimes[s.sid]
		s.e.mu.Unlock()
		r.env = noShell{r.env}
		s.ask(t, s.edit)
		got := s.checks(t)[1:]
		if statuses(got) != "running error" || got[1].Error != "no shell here" || got[1].ExitCode != nil {
			t.Errorf("a check that cannot start says %+v", got)
		}
	})
}

// noShell is an environment that starts no command.
type noShell struct{ environment.Environment }

func (noShell) Exec(context.Context, environment.ExecSpec) (environment.ExecResult, error) {
	return environment.ExecResult{}, errors.New("no shell here")
}

// HRN-024: the event keeps the end of a long output, and no secret Freeloop knows: also
// not the half of one the cut would leave.
func TestACheckKeepsTheEndOfItsOutputWithoutSecrets(t *testing.T) {
	t.Parallel()
	const secret = "ghp_s3cr3t-value-0123456789"
	s := builtinChecked(t, secret)
	s.set(t, "seq 1 40000; printf 'token=%s' \"$GITHUB_TOKEN\"")
	s.ask(t, s.edit)
	got := s.checks(t)
	if statuses(got) != "running passed" {
		t.Fatalf("checks = %+v", got)
	}
	if out := got[1].Output; !strings.HasSuffix(out, "39999\n40000\ntoken=[REDACTED]") || len(out) > checkOutput+len("…") {
		t.Errorf("%d bytes are kept, ending in %q", len(out), out[max(0, len(out)-80):])
	}
	// The last checkOutput bytes begin in the middle of the secret.
	s.set(t, fmt.Sprintf("printf '%%s' \"$GITHUB_TOKEN\"; head -c %d /dev/zero | tr '\\0' a", checkOutput-10))
	s.ask(t, "write notes.txt again")
	got = s.checks(t)[2:]
	if statuses(got) != "running passed" || !strings.Contains(got[1].Output, "aaaa") || strings.Contains(got[1].Output, "456789") {
		t.Errorf("a piece of the secret is in %q", got[1].Output[:min(60, len(got[1].Output))])
	}
}

// HRN-024: with checkpoints off, whether files changed is read from the turn's calls.
func TestACheckWithoutCheckpoints(t *testing.T) {
	t.Parallel()
	eachAgent(t, func(t *testing.T, s checkedSession) {
		s.set(t, "true")
		s.ask(t, s.edit)
		s.e.mu.Lock()
		s.e.runtimes[s.sid].noCheckpoints = true
		s.e.mu.Unlock()
		os.WriteFile(filepath.Join(s.root, "notes.txt"), []byte("as it was"), 0o644)
		s.ask(t, s.edit)
		if got := statuses(s.checks(t)[2:]); got != "running passed" {
			t.Errorf("an edit: %q", got)
		}
		s.ask(t, "just talk")
		if s.prov != nil {
			if got := statuses(s.checks(t)[4:]); got != "unchanged" {
				t.Errorf("an answer: %q", got)
			}
		}
	})
}

// HRN-024: a project the user has not trusted runs no check, and neither does a helper's
// or a review's turn.
func TestAnUntrustedProjectRunsNoCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	s.set(t, "true")
	if _, err := s.e.SetProjectTrust(ctx, s.root, false); err != nil {
		t.Fatal(err)
	}
	s.ask(t, s.edit)
	if got := s.checks(t); len(got) != 0 {
		t.Errorf("an untrusted project's checks: %q", statuses(got))
	}
	if _, err := s.e.SetProjectTrust(ctx, s.root, true); err != nil {
		t.Fatal(err)
	}
	if c := s.e.checkOf(ctx, s.sid); c.Command != "true" {
		t.Errorf("trusted again, the check is %+v", c)
	}
}

// HRN-024: the app quitting cuts a check off, and one it was killed in the middle of is
// closed at the next start: neither is the user's stop, and neither is left running.
func TestACheckTheAppQuitIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	dir := s.e.dataDir
	s.set(t, "sleep 30")
	if _, err := s.e.Prompt(ctx, s.sid, s.edit); err != nil {
		t.Fatal(err)
	}
	until(t, "the check to run", func() bool { return statuses(s.checks(t)) == "running" })
	if err := s.e.Close(); err != nil {
		t.Fatal(err)
	}
	s.e = openTest(t, dir)
	if got := s.checks(t); statuses(got) != "running interrupted" {
		t.Fatalf("after quitting: %q", statuses(got))
	}
	// Killed: the turn had ended, its check was running, and nothing after was saved.
	s.e.emit(s.sid, event.TurnStarted, struct{}{})
	s.e.emit(s.sid, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn", Checking: true})
	s.e.emit(s.sid, event.SessionStatus, event.SessionStatusData{Status: "running"})
	s.e.emit(s.sid, event.TurnCheck, event.TurnCheckData{Status: event.CheckRunning, Command: "make test"})
	s.e.Close()
	s.e = openTest(t, dir)
	got := s.checks(t)
	if statuses(got) != "running interrupted running interrupted" || got[3].Command != "make test" {
		t.Fatalf("after a kill: %+v", got)
	}
	if ses, _ := s.e.store.GetSession(ctx, s.sid); ses.Status != session.StatusIdle {
		t.Errorf("the session is %s", ses.Status)
	}
	// Killed after a failure went back and before the round began.
	s.e.emit(s.sid, event.TurnStarted, struct{}{})
	s.e.emit(s.sid, event.TurnEnded, event.TurnEndedData{StopReason: "end_turn", Checking: true})
	s.e.emit(s.sid, event.SessionStatus, event.SessionStatusData{Status: "running"})
	s.e.emit(s.sid, event.TurnCheck, event.TurnCheckData{Status: event.CheckRunning, Command: "make test"})
	s.e.emit(s.sid, event.TurnCheck, event.TurnCheckData{Status: event.CheckFailed, Command: "make test", Sent: event.SentRound, Rounds: 3})
	s.e.Close()
	s.e = openTest(t, dir)
	defer s.e.Close()
	if got := statuses(s.checks(t)[4:]); got != "running failed interrupted" {
		t.Errorf("after a kill before a round: %q", got)
	}
}

// GUI-008, HRN-024: a session is reported finished once, when its check is over, saying
// how it ended.
func TestTheFinishedNoticeWaitsForTheCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	cfg := s.e.Config()
	cfg.Notifications = config.Notifications{Enabled: true, Finished: true}
	if _, err := s.e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	notices := func() []string {
		evs, _ := s.e.Events(ctx, s.sid, 0, 0)
		var out []string
		for _, ev := range evs {
			if n, ok := s.e.noticeFor(ctx, ev); ok {
				if n.Kind != "finished" || n.StopReason != "end_turn" {
					t.Errorf("notice %+v", n)
				}
				out = append(out, strings.TrimSpace(n.Body+" "+n.Check))
			}
		}
		return out
	}
	s.set(t, "true")
	s.ask(t, s.edit)
	s.ask(t, s.nothing)
	s.set(t, "false")
	s.ask(t, "write notes.txt again")
	// A failure the agent goes on with is no news, and the end of its rounds is.
	one := 1
	s.setCheck(t, config.Check{Command: "false", Rounds: &one})
	s.ask(t, "write notes.txt once more")
	want := []string{"Finished. The check passed. passed", "Finished", "Finished. The check failed. failed", "Finished. The check failed. failed"}
	if got := notices(); !slices.Equal(got, want) {
		t.Errorf("notices = %q, want %q", got, want)
	}
}

// SES-007, HRN-024: the Markdown export says how a check ended, with the output of one
// that failed.
func TestTheExportShowsChecks(t *testing.T) {
	t.Parallel()
	code := 2
	for want, d := range map[string]event.TurnCheckData{
		"": {Status: event.CheckUnchanged, Command: "make test"},
		"> Check passed.\n\n```\n$ make test\n```":                        {Status: event.CheckPassed, Command: "make test", Output: "ok"},
		"> Check failed, exit code 2.\n\n```\n$ make test\n--- FAIL\n```": {Status: event.CheckFailed, Command: "make test", ExitCode: &code, Output: "--- FAIL\n"},
	} {
		if got := exportCheck(d); got != want {
			t.Errorf("%s: %q, want %q", d.Status, got, want)
		}
	}
}
