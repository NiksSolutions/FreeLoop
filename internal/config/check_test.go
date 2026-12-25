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

// HRN-024: a project's check.yaml is read whole or not at all, the app's settings win
// field by field, and what is approved covers every field for that project and folder.
func TestAProjectsOwnCheck(t *testing.T) {
	n := func(v int) *int { return &v }
	c, err := ParseCheck([]byte("command: make test\nrounds: 0\nminutes: 20\n"))
	if err != nil || c.Command != "make test" || c.Rounds == nil || *c.Rounds != 0 || c.Minutes != 20 {
		t.Fatalf("parsed %+v, %v", c, err)
	}
	for _, bad := range []string{"comand: make test\n", "command: make test\ntimeout: 5\n", "command: make test\nrounds: 99\n", "command: [a, b]\n"} {
		if c, err := ParseCheck([]byte(bad)); err == nil || !c.Unset() {
			t.Errorf("%q is taken as %+v", bad, c)
		}
	}
	if c, err := ParseCheck(nil); err != nil || !c.Unset() {
		t.Errorf("an empty file is %+v, %v", c, err)
	}
	if got := c.Over(Check{Rounds: n(5)}); got.Command != "make test" || *got.Rounds != 5 || got.Minutes != 20 {
		t.Errorf("the app's rounds over the file: %+v", got)
	}
	if got := c.Over(Check{Command: "make check", Minutes: 3}); got.Command != "make check" || *got.Rounds != 0 || got.Minutes != 3 {
		t.Errorf("the app's command over the file: %+v", got)
	}
	fp := ProjectCheckFingerprint("p", "/r", c)
	if fp == "" || ProjectCheckFingerprint("p", "/r", Check{Command: " "}) != "" {
		t.Error("a file that sets something needs a mark, and one that sets nothing none")
	}
	for _, other := range []string{ProjectCheckFingerprint("q", "/r", c), ProjectCheckFingerprint("p", "/s", c),
		ProjectCheckFingerprint("p", "/r", c.Over(Check{Command: "make"})), ProjectCheckFingerprint("p", "/r", c.Over(Check{Rounds: n(1)})),
		ProjectCheckFingerprint("p", "/r", c.Over(Check{Minutes: 1})), ProjectCheckFingerprint("p", "/r", Check{Rounds: n(0), Minutes: 20})} {
		if other == fp || other == "" {
			t.Error("another project, folder or check has the same mark")
		}
	}
}
