package builtin

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

var someModels = []harness.SubagentModel{
	{Provider: "a", ProviderName: "Anthropic", Model: "claude-opus-5-5"},
	{Provider: "a", ProviderName: "Anthropic", Model: "claude-sonnet-5-5"},
	{Provider: "o", ProviderName: "Ollama", Model: "qwen3:8b"},
}

// HRN-014: the model the user named is found however the agent spelled it.
func TestMatchModel(t *testing.T) {
	for named, want := range map[string]int{
		"claude-sonnet-5-5": 1, "Sonnet 5.5": 1, "opus": 0, "Qwen3 8B": 2, "": -1, "gpt-9": -1,
	} {
		if got := matchModel(someModels, named); got != want {
			t.Errorf("matchModel(%q) = %d, want %d", named, got, want)
		}
	}
}

// HRN-014: the form starts on what the agent proposed where the user has it, else on
// what subagents get now, and offers only the modes it was given; its answers are
// read back by their place in the list.
func TestSubagentForm(t *testing.T) {
	c := harness.SubagentChoices{
		Models:  someModels,
		Modes:   []permission.Mode{permission.ModeAsk, permission.ModeAcceptEdits, permission.ModePlan},
		Current: harness.SubagentChoice{Provider: "o", Model: "qwen3:8b", Mode: permission.ModeAsk},
	}
	read := func(f chooser) (model, mode string, modes []string) {
		var s struct {
			Properties map[string]struct {
				Default string `json:"default"`
				OneOf   []struct {
					Const string `json:"const"`
				} `json:"oneOf"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(f.schema, &s); err != nil {
			t.Fatal(err)
		}
		for _, o := range s.Properties["permissions"].OneOf {
			modes = append(modes, o.Const)
		}
		return s.Properties["model"].Default, s.Properties["permissions"].Default, modes
	}

	f := subagentForm(c, "sonnet", permission.ModeAcceptEdits, "Review the parser.", false)
	if model, mode, modes := read(f); model != "1" || mode != "accept_edits" || !slices.Equal(modes, []string{"ask", "accept_edits", "plan"}) {
		t.Errorf("proposed: model %s, mode %s of %q", model, mode, modes)
	}
	if !strings.Contains(f.message, ": Review the parser. Choose") {
		t.Errorf("message = %q", f.message)
	}

	// Bypass is not on offer, and gpt-9 is not the user's: the form says so and starts
	// on what subagents get now.
	f = subagentForm(c, "gpt-9", permission.ModeBypass, "", true)
	if model, mode, _ := read(f); model != "2" || mode != "ask" {
		t.Errorf("unknown proposal: model %s, mode %s", model, mode)
	}
	for _, want := range []string{`It asked for "gpt-9"`, "only read"} {
		if !strings.Contains(f.message, want) {
			t.Errorf("message %q lacks %q", f.message, want)
		}
	}

	got, _, err := f.pick(map[string]any{"model": "0", "permissions": "plan"})
	if err != nil || got != (harness.SubagentChoice{Provider: "a", Model: "claude-opus-5-5", Mode: permission.ModePlan}) {
		t.Errorf("pick = %+v, %v", got, err)
	}
	for _, bad := range []map[string]any{{"model": "3", "permissions": "ask"}, {"model": "0", "permissions": "bypass"}, {"permissions": "ask"}} {
		if _, _, err := f.pick(bad); err == nil {
			t.Errorf("pick(%v) took it", bad)
		}
	}
}

type noSubagents struct{}

func (noSubagents) Run(context.Context, string, string) (harness.SubagentResult, error) {
	return harness.SubagentResult{}, nil
}
func (noSubagents) Start(context.Context, harness.HelperRequest) (harness.Helper, error) {
	return harness.Helper{}, nil
}
func (noSubagents) Profiles(context.Context) []harness.HelperProfile { return nil }
func (noSubagents) Wait(context.Context, []string, bool, time.Duration) ([]harness.Helper, error) {
	return nil, nil
}
func (noSubagents) List(context.Context) ([]harness.Helper, error) { return nil, nil }
func (noSubagents) Send(context.Context, string, string) (harness.Helper, error) {
	return harness.Helper{}, nil
}
func (noSubagents) Stop(context.Context, string) (harness.Helper, error) {
	return harness.Helper{}, nil
}
func (noSubagents) Choices(context.Context) (harness.SubagentChoices, error) {
	return harness.SubagentChoices{}, nil
}
func (noSubagents) Choose(context.Context, harness.SubagentChoice) error { return nil }

// HRN-014: configure_subagents goes with task: neither without subagents, both with
// them, and a profile's tool set that names task offers both.
func TestConfigureSubagentsGoesWithTask(t *testing.T) {
	offered := func(p harness.Params) (names []string) {
		f := setup(t, permission.ModeAsk)
		p.SessionID, p.Env, p.Broker, p.Provider, p.Emit = "s", f.sess.(*session).env, f.broker, f.prov, f.log.emit
		s, err := Harness{}.NewSession(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range s.(*session).tools {
			names = append(names, tl.spec.Name)
		}
		return names
	}
	has := func(names []string, name string) bool { return slices.Contains(names, name) }
	if n := offered(harness.Params{}); has(n, "task") || has(n, "configure_subagents") {
		t.Errorf("without subagents: %q", n)
	}
	if n := offered(harness.Params{Subagents: noSubagents{}}); !has(n, "task") || !has(n, "configure_subagents") {
		t.Errorf("with subagents: %q", n)
	}
	// HRN-023: the helper tools go with task too.
	helperTools := []string{"start_helper", "wait_helpers", "send_helper", "stop_helper"}
	hasAll := func(names []string) bool {
		return !slices.ContainsFunc(helperTools, func(h string) bool { return !has(names, h) })
	}
	hasAny := func(names []string) bool {
		return slices.ContainsFunc(helperTools, func(h string) bool { return has(names, h) })
	}
	if n := offered(harness.Params{}); hasAny(n) {
		t.Errorf("without subagents: %q", n)
	}
	if n := offered(harness.Params{Subagents: noSubagents{}, Tools: []string{"read_file", "task"}}); !hasAll(n) {
		t.Errorf("a tool set with task: %q", n)
	}
	if n := offered(harness.Params{Subagents: noSubagents{}, Tools: []string{"read_file"}}); hasAny(n) {
		t.Errorf("a tool set without task: %q", n)
	}
	if n := offered(harness.Params{Subagents: noSubagents{}, Tools: []string{"read_file", "task"}}); !has(n, "configure_subagents") {
		t.Errorf("a tool set with task: %q", n)
	}
	if n := offered(harness.Params{Subagents: noSubagents{}, Tools: []string{"read_file"}}); has(n, "configure_subagents") {
		t.Errorf("a tool set without task: %q", n)
	}
}
