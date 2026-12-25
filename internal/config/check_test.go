package config

import (
	"strings"
	"testing"
	"time"
)

// HRN-024: a check has three rounds and ten minutes unless its project says otherwise,
// and 0 rounds is a choice of its own.
func TestACheckDefaultsAndLimits(t *testing.T) {
	n := func(v int) *int { return &v }
	if c := (Check{}); !c.Empty() || c.RoundLimit() != 3 || c.TimeLimit() != 10*time.Minute {
		t.Errorf("without settings: %d rounds, %s", c.RoundLimit(), c.TimeLimit())
	}
	if c := (Check{Command: "make test", Rounds: n(0), Minutes: 45}); c.Empty() || c.RoundLimit() != 0 || c.TimeLimit() != 45*time.Minute || c.Validate() != nil {
		t.Errorf("set: %d rounds, %s, %v", c.RoundLimit(), c.TimeLimit(), c.Validate())
	}
	for _, c := range []Check{{Command: strings.Repeat("x", 4001)}, {Rounds: n(-1)}, {Rounds: n(11)}, {Minutes: -1}, {Minutes: 121}} {
		if c.Validate() == nil {
			t.Errorf("rounds %v and %d minutes are taken", c.Rounds, c.Minutes)
		}
	}
}
