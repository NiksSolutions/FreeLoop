package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// GUI-034: each built-in agent has letters of its own, so agents whose names start
// alike (Claude Code, Codex CLI, Copilot CLI) do not all show CC; and a preset file's
// letters are checked as the user's own are.
func TestPresetLetters(t *testing.T) {
	seen := map[string]string{}
	for _, p := range BuiltinPresets() {
		if err := p.Validate(); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
		if p.Letters == "" {
			t.Errorf("%s has no letters of its own", p.ID)
		}
		if other, ok := seen[p.Letters]; ok {
			t.Errorf("%s and %s both show %s", other, p.ID, p.Letters)
		}
		seen[p.Letters] = p.ID
	}
	ok := HarnessPreset{ID: "mine", Name: "Mine", Command: "my-agent", Letters: "M1"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ABC", "<b>", "a b"} {
		p := ok
		p.Letters = bad
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "letters") {
			t.Errorf("letters %q were taken: %v", bad, err)
		}
	}
	// A preset that names none keeps the fingerprint it was approved with.
	without := ok
	without.Letters = ""
	if b, _ := json.Marshal(without); strings.Contains(string(b), "letters") {
		t.Error("an empty letters field changes what a preset's fingerprint covers")
	}
}
