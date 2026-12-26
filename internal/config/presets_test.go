package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// HRN-015: a preset not from the registry is fingerprinted as before, so the user's
// approvals of every other preset still hold; one from it has its source inside
// what is approved.
func TestRegistrySourceLeavesOtherFingerprints(t *testing.T) {
	p := HarnessPreset{ID: "mine", Name: "Mine", Command: "mine"}
	b, _ := json.Marshal(p)
	for _, field := range []string{"registry", "repoRuns", "asksNobody"} {
		if strings.Contains(string(b), field) {
			t.Errorf("a preset without %s carries it: %s", field, b)
		}
	}
	from := p
	from.Registry = &RegistrySource{ID: "mine", Version: "1.0.0", Archive: "https://x/a.tar.gz", SHA256: "ab"}
	other := from
	other.Registry = &RegistrySource{ID: "mine", Version: "1.0.0", Archive: "https://x/a.tar.gz", SHA256: "cd"}
	if p.Fingerprint() == from.Fingerprint() || from.Fingerprint() == other.Fingerprint() {
		t.Error("the registry source is not inside what is approved")
	}
}

// SEC-003, issue 179: a setting on which an agent asks nobody names the values that is so for,
// or the app would look for nothing and start it. A file that leaves them out is not used.
func TestASettingOnWhichAnAgentAsksNobodyNamesItsValues(t *testing.T) {
	const good = "name: Mine\ncommand: mine\nasksNobody:\n  - setting: provider\n    values: [silent]\n    instead: Choose another.\n"
	for name, c := range map[string]struct {
		file, want string
		line       int
	}{
		"complete":       {good, "", 0},
		"no setting":     {strings.Replace(good, "setting: provider", "setting: ''", 1), "asksNobody", 4},
		"no values":      {strings.Replace(good, "[silent]", "[]", 1), "asksNobody", 4},
		"an empty value": {strings.Replace(good, "[silent]", "[silent, '']", 1), "asksNobody", 4},
		"a second":       {good + "  - setting: model\n", "asksNobody", 7},
	} {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, PresetsDir), 0o755)
		os.WriteFile(filepath.Join(dir, PresetsDir, "mine.yaml"), []byte(c.file), 0o600)
		presets, issues := LoadPresets(dir)
		if used := slices.ContainsFunc(presets, func(p HarnessPreset) bool { return p.ID == "mine" }); used != (c.want == "") {
			t.Errorf("%s: used %v, issues %+v", name, used, issues)
		}
		if c.want != "" && (len(issues) != 1 || !strings.HasPrefix(issues[0].Field, c.want) || issues[0].Line != c.line || !strings.Contains(issues[0].Message, "the setting and the values")) {
			t.Errorf("%s: %+v", name, issues)
		}
	}
}

// goose runs these with their questions turned off, or they have none (issue 179).
func TestGoosesProvidersThatAskNobody(t *testing.T) {
	presets := BuiltinPresets()
	goose := presets[slices.IndexFunc(presets, func(p HarnessPreset) bool { return p.ID == "goose" })]
	if len(goose.AsksNobody) != 1 || goose.AsksNobody[0].Setting != "provider" || !slices.Equal(goose.AsksNobody[0].Values, []string{"gemini-cli", "cursor-agent", "pi-acp", "codex"}) {
		t.Errorf("goose asks nobody on %+v", goose.AsksNobody)
	}
	for _, p := range presets {
		if err := p.Validate(); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
	}
}

// SEC-018: what an agent does without asking never reaches the rules, and each one that comes
// with the app does something so. The policy page says what (issue 182).
func TestEveryAgentSaysWhatItDecidesItself(t *testing.T) {
	for _, p := range BuiltinPresets() {
		if len(p.DecidesItself) == 0 {
			t.Errorf("%s says nothing of it", p.Name)
		}
	}
}
