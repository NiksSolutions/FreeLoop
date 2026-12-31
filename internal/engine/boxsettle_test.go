package engine

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// openSandboxed is openStill on a system with a sandbox of its own.
func openSandboxed(t *testing.T, dir, home string, mem secrets.Store) *Engine {
	t.Helper()
	e, err := Open(Options{DataDir: dir, Secrets: mem, Home: home, Confiner: anyConfiner{}, WatchInterval: -1, ScheduleInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// asBeforeTheSandbox closes e and leaves its sessions as a build wrote them that knew no
// container for a sandboxed agent. A run's record that says nothing of it is one with no
// Outside.
func asBeforeTheSandbox(t *testing.T, e *Engine) {
	t.Helper()
	e.Close()
	db, err := sql.Open("sqlite", filepath.Join(e.dataDir, "freeloop.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`ALTER TABLE sessions DROP COLUMN outside`); err != nil {
		t.Fatal(err)
	}
}

// ENV-012, WFL-005: what an earlier build began goes on as it was: a session whose agent has
// begun its conversation, and an AFK run with all of its sessions. A run that had made none is
// as one started now. It is settled once: what works in the sandbox later changes nothing.
func TestWhatBeganBeforeTheSandboxStaysOutside(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
	e := openSandboxed(t, dir, home, mem)
	claude := config.ClaudeCodePresetID
	project := func(env string) session.Project {
		t.Helper()
		p, err := e.AddProject(ctx, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p.DefaultEnvironmentID = env
		if err := e.store.UpdateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	plain, chosen := project(DefaultEnvironmentID), project(SandboxedEnvironmentID)
	made := func(p session.Project, external string) string {
		t.Helper()
		ses, err := e.store.CreateSession(ctx, session.Session{ProjectID: p.ID, ProjectRoot: p.Root, HarnessID: claude, ExternalID: external, EnvironmentID: SandboxedEnvironmentID})
		if err != nil {
			t.Fatal(err)
		}
		return ses.ID
	}
	begun, waiting, anchor, alone := made(plain, "x"), made(plain, ""), made(plain, ""), made(plain, "")
	step := func(s config.AFKStep) []config.AFKStep { return []config.AFKStep{s} }
	runs := []config.AFKRun{
		{ID: "begun", ProjectID: plain.ID, Steps: step(config.AFKStep{SessionID: begun, ReviewID: waiting})},
		{ID: "of several", ProjectID: plain.ID, Anchor: anchor},
		{ID: "waiting for the queue", ProjectID: plain.ID},
		{ID: "begun where the user chose the sandbox", ProjectID: chosen.ID, Steps: step(config.AFKStep{SessionID: made(chosen, "y")})},
		{ID: "waiting there", ProjectID: chosen.ID},
		{ID: "not in the sandbox", ProjectID: plain.ID, EnvironmentID: DefaultEnvironmentID},
		{ID: "one that says none", ProjectID: plain.ID, Outside: []string{}},
	}
	for i := range runs {
		if runs[i].EnvironmentID == "" {
			runs[i].EnvironmentID = SandboxedEnvironmentID
		}
	}
	if err := config.SaveAFKRuns(dir, config.AFKRuns{Runs: runs}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, config.AFKRunsFile)); strings.Count(string(b), `"outside"`) != 1 {
		t.Fatalf("only the run that says so should have the field:\n%s", b)
	}
	asBeforeTheSandbox(t, e)

	var all []string
	settled := func(when string, want map[string][]string) {
		t.Helper()
		for _, r := range runs {
			if got := runNow(t, e, r.ID).Outside; !slices.Equal(got, want[r.ID]) || (got == nil) != (want[r.ID] == nil) {
				t.Errorf("%s, the run %s has outside the sandbox %#v, want %#v", when, r.ID, got, want[r.ID])
			}
		}
	}
	e = openSandboxed(t, dir, home, mem)
	for _, p := range e.presets {
		all = append(all, p.ID)
	}
	slices.Sort(all)
	want := map[string][]string{
		"begun": all, "of several": all, "waiting for the queue": all, "begun where the user chose the sandbox": all,
		"waiting there": {}, "one that says none": {},
	}
	settled("after the update", want)
	for sid, outside := range map[string]bool{begun: true, waiting: true, anchor: true, alone: false} {
		if ses, err := e.store.GetSession(ctx, sid); err != nil || ses.Outside != outside {
			t.Errorf("session %s, outside %v, %v", sid, ses.Outside, err)
		}
	}

	// A build that had the container and saved a run with none outside it as one that says
	// nothing: its agent had worked in there.
	e.emit(made(plain, "z"), event.TurnEnded, event.TurnEndedData{StopReason: "end_turn"})
	runs = append(runs, config.AFKRun{ID: "in the sandbox", ProjectID: plain.ID, EnvironmentID: SandboxedEnvironmentID})
	e.afkMu.Lock()
	kept, err := config.LoadAFKRuns(dir)
	if err == nil {
		kept.Runs = append(kept.Runs, runs[len(runs)-1])
		err = e.saveRuns(kept)
	}
	e.afkMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	e.Close()
	e = openSandboxed(t, dir, home, mem)
	want["in the sandbox"] = slices.DeleteFunc(slices.Clone(all), func(id string) bool { return id == claude })
	settled("a start later", want)

	// Runs that cannot be read keep the app from nothing.
	e.Close()
	if err := os.WriteFile(filepath.Join(dir, config.AFKRunsFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	e = openSandboxed(t, dir, home, mem)
	e.Close()
}

// ENV-012, WFL-016: an issue sent back to a run from before the update is done where the run
// did it, by an agent that is signed in there.
func TestAnIssueSentBackToARunFromBeforeTheSandbox(t *testing.T) {
	dockerHere(t)
	ctx := context.Background()
	dir, home, mem := t.TempDir(), t.TempDir(), secrets.NewMemory()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"), []byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n"), 0o600)
	e := openStill(t, dir, home, mem)
	approvePending(t, e)
	_, root := afkProject(t, e)
	independent(t, root, "", "")
	if _, err := e.SaveProfile(config.Profile{ID: "ext", Name: "Ext", Harness: "ref"}); err != nil {
		t.Fatal(err)
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow})
	if err != nil {
		t.Fatal(err)
	}
	run = moveRunAt(t, e, run.ID, time.Now(), "the run to finish", ended)
	if stepStates(run) != "001-store qa, 002-search qa" || run.EnvironmentID != SandboxedEnvironmentID {
		t.Fatalf("steps %s in %s: %s", stepStates(run), run.EnvironmentID, run.Reason)
	}
	if err := e.changeRunErr(run.ID, func(r *config.AFKRun) error {
		r.ProfileID, r.Outside = "ext", nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	asBeforeTheSandbox(t, e)

	e = openSandboxed(t, dir, home, mem)
	defer e.Close()
	withScript(e, "s")
	if to, err := e.SendBack(ctx, run.ID, "001-store", "The draft is stored twice."); err != nil || to != SentToRun {
		t.Fatalf("sent to %q, %v", to, err)
	}
	moveRunAt(t, e, run.ID, time.Now(), "the issue to be taken up", func(r config.AFKRun) bool {
		return !r.Active() || slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.Again > 0 && s.SessionID != "" && !s.Starting })
	})
	again := slices.DeleteFunc(issueSessions(t, e), func(s session.Session) bool { return s.HarnessID != "ref" })
	if len(again) != 1 {
		t.Fatalf("%d sessions took it up; the run: %+v", len(again), runNow(t, e, run.ID))
	}
	if ses, err := e.GetSession(ctx, again[0].ID); err != nil || !ses.Outside || ses.HeldBy != HeldOutside {
		t.Errorf("its session is outside %v and held by %q, %v", ses.Outside, ses.HeldBy, err)
	}
}
