package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"

	sdk "github.com/coder/acp-go-sdk"
)

// Claude Code's answers to a prompt its API refused, through adapter 0.119.2, recorded on
// 2026-12-27 against a stand-in for that API.
const (
	fiveHoursFull = `{"code":-32003,"message":"You've hit your 5-hour limit · resets 9:07pm (Europe/Berlin)","data":{"errorKind":"rate_limit","meterId":"five_hour","poolId":"plan","rateLimit":{"isUsingOverage":false,"overageDisabledReason":"org_level_disabled","overageResetsAt":1799474853,"overageStatus":"rejected","rateLimitType":"five_hour","resetsAt":1798402053,"status":"rejected","unifiedWindows":{"five_hour":{"resetsAt":1798402053,"status":"rejected","utilization":1},"seven_day":{"resetsAt":1798574853,"status":"allowed","utilization":0.4}}},"resetsAt":"2026-12-27T20:07:33.000Z"}}`
	// The weekly limit is full too: the adapter names the one that resets last.
	bothFull = `{"code":-32003,"message":"You've hit your 5-hour limit · resets 9:07pm (Europe/Berlin)","data":{"errorKind":"rate_limit","meterId":"seven_day","poolId":"plan","rateLimit":{"isUsingOverage":false,"overageDisabledReason":"org_level_disabled","overageStatus":"rejected","rateLimitType":"five_hour","resetsAt":1798402053,"status":"rejected","unifiedWindows":{"five_hour":{"resetsAt":1798402053,"status":"rejected","utilization":1},"seven_day":{"resetsAt":1798574853,"status":"rejected","utilization":1}}},"resetsAt":"2026-12-29T20:07:33.000Z"}}`
	// Too many requests at once is answered with the same code and names no limit.
	burst = `{"code":-32003,"message":"API Error: Server is temporarily limiting requests (not your usage limit) · Rate limited","data":{"errorKind":"rate_limit","rateLimit":{"isUsingOverage":false,"status":"rejected"}}}`
)

// WFL-005, GUI-028: a prompt an agent refused because a limit of its account is used up,
// which ACP's quota error (-32003) says, is recorded with the limit it waits for and when
// that resets, last before the error, so that a run can go on by itself afterwards. The
// error is what the agent said, not its JSON.
func TestARefusalNamesItsLimit(t *testing.T) {
	exe, _ := os.Executable()
	schema, err := os.ReadFile("../../../schemas/events.json")
	if err != nil {
		t.Fatal(err)
	}
	valid, err := event.NewValidator(schema)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, answer string
		// said is the error the session shows.
		said string
		// refused is the limit recorded, and windows every one of the report.
		refused string
		windows []event.LimitWindow
	}{
		{"the five hours", fiveHoursFull, "You've hit your 5-hour limit · resets 9:07pm (Europe/Berlin)", "five_hour", []event.LimitWindow{
			{ID: "five_hour", Label: "5-hour limit", UsedPercent: 100, ResetsAt: 1798402053, Status: "rejected"},
			{ID: "seven_day", Label: "Weekly limit", UsedPercent: 40, ResetsAt: 1798574853, Status: "allowed"},
		}},
		{"the five hours and the week", bothFull, "You've hit your 5-hour limit · resets 9:07pm (Europe/Berlin)", "seven_day", []event.LimitWindow{
			{ID: "five_hour", Label: "5-hour limit", UsedPercent: 100, ResetsAt: 1798402053, Status: "rejected"},
			{ID: "seven_day", Label: "Weekly limit", UsedPercent: 100, ResetsAt: 1798574853, Status: "rejected"},
		}},
		{"a burst of requests", burst, "API Error: Server is temporarily limiting requests (not your usage limit) · Rate limited", "", nil},
		// A model's own weekly limit is the meter seven_day of a pool named after the model:
		// not the account's week, which has room.
		{"a model's week", `{"code":-32003,"message":"You've hit your Opus limit","data":{"errorKind":"rate_limit","poolId":"seven_day_opus","meterId":"seven_day","resetsAt":"2026-12-29T20:07:33.000Z","rateLimit":{"rateLimitType":"seven_day_opus","resetsAt":1798574853,"status":"rejected","unifiedWindows":{"seven_day":{"resetsAt":1798574853,"status":"allowed","utilization":0.4}}}}}`, "You've hit your Opus limit", "seven_day_opus", []event.LimitWindow{
			{ID: "seven_day", Label: "Weekly limit", UsedPercent: 40, ResetsAt: 1798574853, Status: "allowed"},
			{ID: "seven_day_opus", Label: "Seven day opus limit", UsedPercent: 100, ResetsAt: 1798574853, Status: "rejected"},
		}},
		{"what extra usage may cost", `{"code":-32003,"message":"You've hit your monthly spend limit","data":{"errorKind":"rate_limit","poolId":"extra_usage","meterId":"monthly_cap","resetsAt":"2027-01-01T00:00:00.000Z","rateLimit":{"rateLimitType":"overage","resetsAt":1798761600,"status":"rejected"}}}`, "You've hit your monthly spend limit", "monthly_cap", []event.LimitWindow{
			{ID: "monthly_cap", Label: "Monthly spend limit", UsedPercent: 100, ResetsAt: 1798761600, Status: "rejected"},
		}},
		// What the protocol asks of any agent, and no more: every field may be missing.
		{"another agent's meter", `{"code":-32003,"message":"Quota exceeded","data":{"poolId":"codex","meterId":"monthly","resetsAt":"2027-01-01T00:00:00Z"}}`, "Quota exceeded", "monthly", []event.LimitWindow{
			{ID: "monthly", Label: "Monthly limit", UsedPercent: 100, ResetsAt: 1798761600, Status: "rejected"},
		}},
		{"a meter with no reset", `{"code":-32003,"message":"Out of credits","data":{"meterId":"balance"}}`, "Out of credits", "balance", []event.LimitWindow{
			{ID: "balance", Label: "Balance limit", UsedPercent: 100, Status: "rejected"},
		}},
		{"a reset with no meter", `{"code":-32003,"message":"Quota exceeded","data":{"resetsAt":"2027-01-01T00:00:00Z"}}`, "Quota exceeded", "usage", []event.LimitWindow{
			{ID: "usage", Label: "Usage limit", UsedPercent: 100, ResetsAt: 1798761600, Status: "rejected"},
		}},
		{"nothing said", `{"code":-32003,"message":"Quota exceeded"}`, "Quota exceeded", "", nil},
		{"data of another kind", `{"code":-32003,"message":"Quota exceeded","data":["five_hour"]}`, "Quota exceeded", "", nil},
		{"a reset that is no time", `{"code":-32003,"message":"Quota exceeded","data":{"meterId":"monthly","resetsAt":"soon"}}`, "Quota exceeded", "monthly", []event.LimitWindow{
			{ID: "monthly", Label: "Monthly limit", UsedPercent: 100, Status: "rejected"},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel() // a prompt that fails waits two seconds for the agent to be gone
			root := t.TempDir()
			policy := permission.NewPolicy(root, "")
			env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
			if err != nil {
				t.Fatal(err)
			}
			rec := &recorder{}
			h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1"}}}
			s, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: permission.NewBroker(policy, func(string, event.Type, any) {}), Mode: permission.ModeAsk, Emit: rec.emit})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			reason, err := s.Prompt(context.Background(), harness.Prompt{Text: "Do the work.\nFAIL " + c.answer})
			if reason != harness.StopError || err == nil || err.Error() != c.said {
				t.Errorf("the turn ended with %q and %v, want an error saying %q", reason, err, c.said)
			}
			if errors.Is(err, harness.ErrSignIn) || errors.Is(err, harness.ErrAgentExited) {
				t.Errorf("a refusal is neither a sign-in nor an agent that is gone: %v", err)
			}
			var types []string
			var limits []event.LimitData
			rec.mu.Lock()
			defer rec.mu.Unlock()
			for i, e := range rec.events {
				e.V, e.Seq, e.SID, e.TS = event.Version, int64(i+1), "ses_1", time.Now().UTC()
				if err := valid.Validate(e); err != nil {
					t.Error(err)
				}
				switch e.Type {
				case event.LimitUpdate:
					var d event.LimitData
					json.Unmarshal(e.Data, &d)
					limits = append(limits, d)
				case event.Error:
					var d event.ErrorData
					json.Unmarshal(e.Data, &d)
					if d.Message != c.said || d.SignIn {
						t.Errorf("the session shows %+v, want %q", d, c.said)
					}
				}
				types = append(types, string(e.Type))
			}
			got := strings.Join(types, " ")
			if c.refused == "" {
				if len(limits) != 0 {
					t.Errorf("a limit was recorded where the answer names none: %+v", limits)
				}
				return
			}
			if len(limits) != 1 || limits[0].Refused != c.refused || limits[0].Source != "Reference" || !slices.Equal(limits[0].Windows, c.windows) {
				t.Errorf("recorded %+v, want %s of %+v", limits, c.refused, c.windows)
			}
			if !strings.HasSuffix(got, "limit_update error usage_update turn_ended session_status") {
				t.Errorf("the refusal is not the last thing before the error: %s", got)
			}
		})
	}
}

// GUI-028: a refusal is recorded even when the agent's own report said the same before it,
// as Claude Code's does: which limit refused the prompt is in no such report.
func TestARefusalIsRecordedAfterTheSameReport(t *testing.T) {
	rec := &recorder{}
	s := &session{p: harness.Params{SessionID: "x", Emit: rec.emit}, preset: config.HarnessPreset{Name: "Claude Code", Skills: config.SkillsClaudePlugin}, mode: permission.ModeAsk}
	report := json.RawMessage(`{"message":{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1798402053,"rateLimitType":"five_hour","unifiedWindows":{"five_hour":{"utilization":1,"resetsAt":1798402053,"status":"rejected"}}}}}`)
	send := func() {
		t.Helper()
		if _, err := s.HandleExtensionMethod(context.Background(), sdkMessageMethod, report); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		send()
		s.reportRefusal(&sdk.RequestError{Code: quotaExceeded, Message: "You've hit your 5-hour limit", Data: map[string]any{"meterId": "five_hour", "resetsAt": "2026-12-27T20:07:33.000Z"}})
	}
	var refused []string
	for _, e := range rec.events {
		var d event.LimitData
		json.Unmarshal(e.Data, &d)
		refused = append(refused, d.Refused)
	}
	if want := []string{"", "five_hour", "five_hour"}; !slices.Equal(refused, want) {
		t.Errorf("recorded %q, want %q: the report once, each refusal by itself", refused, want)
	}
}
