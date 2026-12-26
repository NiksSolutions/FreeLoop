package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// OQ-072, issue 179: an agent whose own settings have it ask nobody gets no message, from the
// user, an AFK run, a schedule or a session that would have it help, and each says the same.
// Once its settings name something else, the session's next message is sent.
func TestAnAgentThatAsksNobodyGetsNoMessage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	exe, _ := os.Executable()
	preset := filepath.Join(e.dataDir, config.PresetsDir, "ref.yaml")
	os.MkdirAll(filepath.Dir(preset), 0o700)
	on := func(provider string) {
		t.Helper()
		os.WriteFile(preset, []byte("name: Reference agent\ncommand: "+exe+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.ProviderVar+": "+provider+
			"\nasksNobody:\n  - setting: provider\n    values: [silent]\n    instead: Choose another provider.\n"), 0o600)
		if e.loadPresets(); len(e.issues[issuePresets]) > 0 {
			t.Fatalf("%+v", e.issues[issuePresets])
		}
		approvePending(t, e)
	}
	on("silent")
	if err := e.SaveProfileYAML("agent", "name: Agent\nharness: ref\n"); err != nil {
		t.Fatal(err)
	}
	const words = "Reference agent asks nobody about what it does while its provider is silent, so neither your rules nor the session's mode would hold. Choose another provider."

	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "agent", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Prompt(ctx, ses.ID, "where"); err == nil || err.Error() != words {
		t.Errorf("a message: %v", err)
	}
	if got, _ := e.store.GetSession(ctx, ses.ID); got.Status != session.StatusError || e.lastError(ctx, ses.ID) != words {
		t.Errorf("the session is %s, its error %q", got.Status, e.lastError(ctx, ses.ID))
	}

	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, ProfileID: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	if run = waitRun(t, e, run.ID); len(run.Steps) == 0 || !strings.Contains(run.Steps[0].Note, words) {
		t.Errorf("a run: %+v", run)
	}

	s, err := e.SaveSchedule(config.Schedule{Name: "Nightly", Prompt: "where", ProjectRoot: root, ProfileID: "agent", Repeat: config.RepeatDaily, At: "09:00", Mode: "ask", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RunSchedule(ctx, s.ID); err == nil || !strings.Contains(err.Error(), words) {
		t.Errorf("a schedule: %v", err)
	}
	if list, _ := e.Schedules(); !strings.Contains(list[0].LastError, words) {
		t.Errorf("a schedule recorded %q", list[0].LastError)
	}

	parent := leadSession(t, e, &lead{})
	allowHelpers(t, e, parent.ID)
	if h, err := (sessionSubagents{e: e, sid: parent.ID}).Start(ctx, harness.HelperRequest{Description: "A", Prompt: "where", Profile: "agent"}); err == nil || !strings.Contains(err.Error(), words) {
		t.Errorf("a helper: %+v, %v", h, err)
	}

	// The same session goes on once the agent's settings name another.
	on("another")
	if _, err := e.Prompt(ctx, ses.ID, "where"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(testWait); ; time.Sleep(20 * time.Millisecond) {
		evs, _ := e.Events(ctx, ses.ID, 0, 0)
		said := ""
		for _, ev := range evs {
			if ev.Type == event.AgentMessageChunk {
				said += string(ev.Data)
			}
		}
		if strings.Contains(said, "started in") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("on another provider: %+v", evs)
		}
	}
}
