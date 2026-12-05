package config

import (
	"fmt"
	"math"
)

// Subscription is a plan paid by the month for one agent, such as Claude Max for
// Claude Code (PRV-016). Nothing tells a subscription from an API key without reading
// the sign-in, which the app never does (HRN-008), so the user declares it, and all of
// that agent's work counts as the subscription's.
type Subscription struct {
	// Agent is the ID of the agent's harness preset, such as claude-code.
	Agent string `yaml:"agent" json:"agent"`
	// Name is the plan's name, such as Max; empty, the agent's name stands for it.
	Name string `yaml:"name,omitempty" json:"name"`
	// Price is what it costs a month, in US dollars.
	Price float64 `yaml:"price" json:"price"`
}

func validateSubscriptions(subs []Subscription) ([]Subscription, []Issue) {
	var issues []Issue
	out := subs[:0:0]
	seen := map[string]bool{}
	for i, s := range subs {
		bad := ""
		switch {
		case s.Agent == "":
			bad = "a subscription names the agent it is for"
		case !(s.Price > 0) || math.IsInf(s.Price, 0):
			bad = "a subscription needs a monthly price above zero"
		case seen[s.Agent]:
			bad = fmt.Sprintf("%s has a subscription already, and its work counts once", s.Agent)
		}
		if bad != "" {
			issues = append(issues, Issue{Field: fmt.Sprintf("subscriptions[%d]", i), Message: bad})
			continue
		}
		seen[s.Agent] = true
		out = append(out, s)
	}
	return out, issues
}
