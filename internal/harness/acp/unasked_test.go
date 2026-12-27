package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// onProvider starts the reference agent on a provider (acptest.ProviderVar), where its preset
// says that on "silent" and "mute" it asks nobody. With earlier it goes on with a session.
func onProvider(t *testing.T, provider string, mode permission.Mode, earlier bool) (harness.Session, *recorder, error) {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	p := harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: mode, Emit: rec.emit}
	if earlier {
		p.ExternalID, p.Recap = "old", func() string { return "the story so far" }
	}
	s, err := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe,
		Env:        map[string]string{acptest.EnvVar: "1", acptest.LoadVar: "1", acptest.ProviderVar: provider},
		AsksNobody: []config.UnaskedSetting{{Setting: "provider", Values: []string{"silent", "mute"}, Instead: "Choose another."}},
	}}.NewSession(context.Background(), p)
	if err == nil {
		t.Cleanup(func() { s.Close() })
	}
	return s, rec, err
}

// asksNobodyOn is what the user reads of the reference agent on a provider.
func asksNobodyOn(provider string) string {
	return "Reference asks nobody about what it does while its provider is " + provider + ", so neither your rules nor the session's mode would hold. Choose another."
}

// nowOn has the agent say that one of its sessions is on a provider now.
func nowOn(t *testing.T, s harness.Session, id sdk.SessionId, provider string) {
	t.Helper()
	var changed sdk.SessionUpdate
	if err := json.Unmarshal([]byte(`{"sessionUpdate":"config_option_update","configOptions":[{"type":"select","id":"provider","name":"Provider","currentValue":"`+provider+`","options":[{"value":"`+provider+`","name":"One"}]}]}`), &changed); err != nil {
		t.Fatal(err)
	}
	if err := s.(*session).SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: id, Update: changed}); err != nil {
		t.Fatal(err)
	}
}

// OQ-072, issue 179: an agent whose own settings have it ask nobody does not start, in no
// mode, and says why and what to do instead. On another setting it works as ever.
func TestAnAgentThatAsksNobodyDoesNotStart(t *testing.T) {
	for _, mode := range []permission.Mode{permission.ModePlan, permission.ModeAsk, permission.ModeAcceptEdits, permission.ModeBypass} {
		if _, _, err := onProvider(t, "silent", mode, false); err == nil || err.Error() != asksNobodyOn("silent") {
			t.Errorf("%s mode: %v", mode, err)
		}
	}
	s, rec, err := onProvider(t, "another", permission.ModeAsk, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prompt(context.Background(), harness.Prompt{Text: "where"}); err != nil || !strings.Contains(rec.text(event.AgentMessageChunk), "started in") {
		t.Errorf("on another provider: %v, %s", err, rec.text(event.AgentMessageChunk))
	}
}

// A session the agent keeps stays on its provider. One from before it was refused goes on in
// a new session of the agent's once its settings name another, with a recap; until then the
// app does not say that it does.
func TestASessionFromAProviderThatAsksNobodyGoesOn(t *testing.T) {
	s, rec, err := onProvider(t, "another,silent", permission.ModeAsk, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.text(event.Notice); !strings.Contains(got, "Reference started a new session: the earlier one is on silent, where it asks nobody about what it does.") {
		t.Errorf("notice: %s", got)
	}
	if got := s.(*session).takeRecap(); got != "the story so far" {
		t.Errorf("recap = %q", got)
	}
	if s.(*session).ExternalID() != "s1" {
		t.Errorf("the agent's session = %q", s.(*session).ExternalID())
	}
	// What the one left behind still says is not the new one's, which takes messages.
	nowOn(t, s, "old", "silent")
	if _, err := s.Prompt(context.Background(), harness.Prompt{Text: "where"}); err != nil {
		t.Errorf("after a late word of the earlier session: %v", err)
	}

	if _, rec, err := onProvider(t, "mute,silent", permission.ModeAsk, true); err == nil || err.Error() != asksNobodyOn("mute") {
		t.Errorf("both on one: %v", err)
	} else if got := rec.text(event.Notice); got != "" {
		t.Errorf("both on one, notice: %s", got)
	}

	// Its settings now name one, and its session is still on the other.
	if s, rec, err = onProvider(t, "silent,another", permission.ModeAsk, true); err != nil {
		t.Fatal(err)
	} else if s.(*session).ExternalID() != "old" || rec.text(event.Notice) != "" {
		t.Errorf("the session = %q, notice %s", s.(*session).ExternalID(), rec.text(event.Notice))
	}
}

// One that changes to such a setting while it runs takes no message until it changes again,
// and the message is in the conversation with the reason.
func TestAnAgentThatStopsAskingTakesNoMessage(t *testing.T) {
	s, rec, err := onProvider(t, "another", permission.ModeBypass, false)
	if err != nil {
		t.Fatal(err)
	}
	send := func(text string) (harness.StopReason, error) {
		return s.Prompt(context.Background(), harness.Prompt{Text: text})
	}
	if _, err := send("USE silent"); err != nil {
		t.Fatal(err)
	}
	stop, err := send("where")
	if err == nil || err.Error() != asksNobodyOn("silent")+" The message was not sent." || stop != harness.StopError {
		t.Errorf("stop %s, err %v", stop, err)
	}
	if got := rec.text(event.AgentMessageChunk); strings.Contains(got, "started in") {
		t.Errorf("the agent had the message: %s", got)
	}
	if got := rec.text(event.Error); !strings.Contains(got, asksNobodyOn("silent")) {
		t.Errorf("error: %s", got)
	}
	if got := rec.text(event.UserMessageChunk); !strings.Contains(got, "where") {
		t.Errorf("the user's messages: %s", got)
	}
	if got := rec.text(event.TurnEnded); strings.Count(got, "\n") != 2 || !strings.Contains(got, `"error"`) {
		t.Errorf("turns: %s", got)
	}

	nowOn(t, s, "s1", "another")
	if _, err := send("where"); err != nil || !strings.Contains(rec.text(event.AgentMessageChunk), "started in") {
		t.Errorf("on another provider again: %v, %s", err, rec.text(event.AgentMessageChunk))
	}
}
