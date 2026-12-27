package config

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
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
	for _, field := range []string{"registry", "repoRuns", "asksNobody", "files"} {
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

// SEC-015, issue 182: a preset's files are what its agent is started with, so they are part of
// what the user approves, and one that could not reach the agent is a mistake to be told of:
// an agent may go on without a file that is not there, as Gemini CLI does without its rules.
func TestAPresetsFiles(t *testing.T) {
	good := HarnessPreset{ID: "mine", Name: "Mine", Command: "mine", Args: []string{"--rules={files}/rules.toml"}, Files: map[string]string{"rules.toml": "a"}}
	changed := good
	changed.Files = map[string]string{"rules.toml": "b"}
	if good.Fingerprint() == changed.Fingerprint() {
		t.Error("a file's text is not part of what is approved")
	}
	for name, c := range map[string]struct {
		change func(*HarnessPreset)
		field  string
	}{
		"complete":            {func(*HarnessPreset) {}, ""},
		"none":                {func(p *HarnessPreset) { p.Args, p.Files = []string{"acp"}, nil }, ""},
		"in a folder":         {func(p *HarnessPreset) { p.Files = map[string]string{"a/rules.toml": ""} }, "files"},
		"in a Windows folder": {func(p *HarnessPreset) { p.Files = map[string]string{`a\rules.toml`: ""} }, "files"},
		"above":               {func(p *HarnessPreset) { p.Files = map[string]string{"..": ""} }, "files"},
		"no argument":         {func(p *HarnessPreset) { p.Args = []string{"acp"} }, "files"},
		"no file":             {func(p *HarnessPreset) { p.Files = nil }, "args"},
	} {
		p := good
		c.change(&p)
		err := p.Validate()
		var fe fieldError
		if errors.As(err, &fe); fe.field != c.field || (err == nil) != (c.field == "") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The files are where the agent reads them, and nothing else is there: not what an earlier
// version of the preset had. They can be read by whoever a container runs as.
func TestAPresetsFilesAreWrittenForItsAgent(t *testing.T) {
	dir := t.TempDir()
	p := HarnessPreset{ID: "mine", Files: map[string]string{"a.toml": "one", "b.toml": "two"}}
	folder, err := WriteAgentFiles(dir, p)
	if err != nil || folder != AgentFilesFolder(dir, p) || !strings.HasPrefix(folder, dir) {
		t.Fatalf("written to %q, %v", folder, err)
	}
	before, _ := os.Stat(filepath.Join(folder, "a.toml"))
	p.Files = map[string]string{"a.toml": "one", "c.toml": "three"}
	if again, err := WriteAgentFiles(dir, p); err != nil || again != folder {
		t.Fatalf("written to %q, %v", again, err)
	}
	got := map[string]string{}
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(folder, e.Name()))
		got[e.Name()] = string(b)
		if fi, err := e.Info(); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v, %v", e.Name(), fi.Mode(), err)
		}
	}
	if !maps.Equal(got, p.Files) {
		t.Errorf("the folder holds %v", got)
	}
	// One that is right is left alone: another session's agent may be reading it.
	if after, _ := os.Stat(filepath.Join(folder, "a.toml")); !os.SameFile(before, after) {
		t.Error("a file that was right was replaced")
	}
	if none, err := WriteAgentFiles(dir, HarnessPreset{ID: "other"}); none != "" || err != nil {
		t.Errorf("a preset without files: %q, %v", none, err)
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
// with the app does something so, whatever is said to it (issue 182). The policy page says what.
func TestEveryAgentSaysWhatItDecidesItself(t *testing.T) {
	for _, p := range BuiltinPresets() {
		if len(p.DecidesItself) == 0 {
			t.Errorf("%s says nothing of it", p.Name)
		}
	}
}
