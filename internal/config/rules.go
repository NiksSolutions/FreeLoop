package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/FinanceNik/Freeloop/internal/permission"
)

// RulesFileName holds global permission rules (SEC-002).
const RulesFileName = "rules.yaml"

type rulesFile struct {
	Version int               `yaml:"version"`
	Rules   []permission.Rule `yaml:"rules"`
}

// RuleFingerprint identifies an allow rule in the file where says, so approving
// it in one profile does not put it in force for every session. An allow rule
// from the app's files applies only after the user approved exactly this.
func RuleFingerprint(where string, r permission.Rule) string {
	return commandFingerprint("rule", struct {
		Where, Tool, Command, Path string
		Literal                    bool
	}{where, r.Tool, r.Command, r.Path, r.Literal})
}

// ErrRulesInvalid is returned with the valid rules when rules.yaml has
// errors, so callers can fail closed and refuse to overwrite the file.
var ErrRulesInvalid = errors.New("rules.yaml has errors")

// LoadRules reads rules.yaml from dir. A missing file has no rules; a link whose
// target is missing, as when a folder of dotfiles was moved, is an error, or the
// deny rules in it would lapse with nobody told (SEC-002). When the file cannot be
// parsed or holds invalid rules, the valid rules come back together with the issues
// and ErrRulesInvalid.
func LoadRules(dir string) ([]permission.Rule, []Issue, error) {
	path := filepath.Join(dir, RulesFileName)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr == nil {
			return nil, nil, fmt.Errorf("config: %s is a link to something that is not there", path)
		}
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}
	return ParseRules(b, permission.ScopeGlobal, path)
}

// ParseRules decodes a rules file's contents, giving each rule scope and
// source. Like LoadRules it returns the valid rules with the issues and
// ErrRulesInvalid when any rule is bad.
func ParseRules(b []byte, scope permission.Scope, source string) ([]permission.Rule, []Issue, error) {
	var f rulesFile
	if err := strictDecode(b, &f); err != nil {
		return nil, []Issue{{File: source, Line: yamlErrorLine(err), Message: err.Error()}}, ErrRulesInvalid
	}
	var out []permission.Rule
	var issues []Issue
	for i, r := range f.Rules {
		if err := r.Validate(); err != nil {
			issues = append(issues, Issue{File: source, Field: fmt.Sprintf("rules[%d]", i), Line: fieldLine(b, fmt.Sprintf("rules[%d]", i)), Message: err.Error()})
			continue
		}
		r.Scope, r.Source = scope, source
		out = append(out, r)
	}
	if len(issues) > 0 {
		return out, issues, ErrRulesInvalid
	}
	return out, nil, nil
}

// SaveRules replaces rules.yaml.
func SaveRules(dir string, rules []permission.Rule) error {
	b, err := yaml.Marshal(rulesFile{Version: 1, Rules: rules})
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, RulesFileName), b)
}

// RulesModTime is rules.yaml's modification time, zero when it is missing,
// so callers can reload after a hand edit.
func RulesModTime(dir string) time.Time {
	fi, err := os.Stat(filepath.Join(dir, RulesFileName))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
