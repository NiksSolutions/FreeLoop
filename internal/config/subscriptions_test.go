package config

import (
	"math"
	"testing"
)

// PRV-016: a subscription names its agent and a monthly price above zero, and an
// agent has one at most, since its work would otherwise count twice.
func TestSubscriptions(t *testing.T) {
	ok, issues := validateSubscriptions([]Subscription{
		{Agent: "claude-code", Name: "Max", Price: 200},
		{Agent: "codex", Price: 20},
		{Agent: "", Price: 20},
		{Agent: "gemini", Price: 0},
		{Agent: "gemini", Price: math.Inf(1)},
		{Agent: "claude-code", Name: "Pro", Price: 20},
	})
	if len(ok) != 2 || ok[0].Name != "Max" || ok[1].Agent != "codex" || len(issues) != 4 {
		t.Errorf("kept %+v, issues %+v", ok, issues)
	}
	if issues[3].Field != "subscriptions[5]" {
		t.Errorf("the second for one agent: %+v", issues[3])
	}
	c := Default()
	c.Subscriptions = []Subscription{{Agent: "claude-code", Price: -1}}
	if got := c.Validate(); len(got) != 1 || len(c.Subscriptions) != 0 {
		t.Errorf("the config's own check: %+v, kept %+v", got, c.Subscriptions)
	}
}
