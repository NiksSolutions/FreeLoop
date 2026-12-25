package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// CheckFileName is a project's own check in .freeloop/ (HRN-024).
const CheckFileName = "check.yaml"

// Check is a project's check (HRN-024): the command that shows whether an agent's work
// holds, such as `make test`. The app runs it when a turn that changed files ends, and
// sends a failure back to the agent. A trusted project's .freeloop/check.yaml sets it,
// and the app's own settings for the project override it field by field.
type Check struct {
	Command string `yaml:"command,omitempty" json:"command"`
	// Rounds is how many times a failure goes back to the agent, for one message of the
	// user's: DefaultCheckRounds when not set, and 0 only shows the result.
	Rounds *int `yaml:"rounds,omitempty" json:"rounds"`
	// Minutes is how long the command may take; 0 is DefaultCheckMinutes.
	Minutes int `yaml:"minutes,omitempty" json:"minutes"`
}

const (
	// DefaultCheckRounds and MaxCheckRounds bound the rounds: each is a turn that costs.
	DefaultCheckRounds = 3
	MaxCheckRounds     = 10
	// DefaultCheckMinutes and MaxCheckMinutes bound the time a check may take.
	DefaultCheckMinutes = 10
	MaxCheckMinutes     = 120
	// maxCheckCommand bounds a check's command: a longer one belongs in a script.
	maxCheckCommand = 4000
)

// Empty reports a project without a check.
func (c Check) Empty() bool { return strings.TrimSpace(c.Command) == "" }

// Unset reports a check that sets nothing, not even rounds for another's command.
func (c Check) Unset() bool { return c.Empty() && c.Rounds == nil && c.Minutes == 0 }

// Over returns c with every field over sets replacing c's.
func (c Check) Over(over Check) Check {
	if !over.Empty() {
		c.Command = over.Command
	}
	if over.Rounds != nil {
		c.Rounds = over.Rounds
	}
	if over.Minutes != 0 {
		c.Minutes = over.Minutes
	}
	return c
}

// ProjectCheckFingerprint identifies a project's .freeloop/check.yaml: trusting the
// project approves exactly this, its rounds and its time included, since each round
// costs, and a file that differs waits for approval as its hooks do
// (ProjectHooksFingerprint). "" for a file that sets nothing, which needs nothing.
func ProjectCheckFingerprint(projectID, root string, c Check) string {
	if c.Unset() {
		return ""
	}
	return commandFingerprint("project-check", struct {
		Project string `json:"project"`
		Root    string `json:"root"`
		Check   Check  `json:"check"`
	}{projectID, root, c})
}

// ParseCheck reads a .freeloop/check.yaml.
func ParseCheck(b []byte) (Check, error) {
	var c Check
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return Check{}, err
	}
	c.Command = strings.TrimSpace(c.Command)
	if err := c.Validate(); err != nil {
		return Check{}, err
	}
	return c, nil
}

// RoundLimit is how many times a failure goes back to the agent.
func (c Check) RoundLimit() int {
	if c.Rounds == nil {
		return DefaultCheckRounds
	}
	return *c.Rounds
}

// TimeLimit is how long the command may take.
func (c Check) TimeLimit() time.Duration {
	if c.Minutes == 0 {
		return DefaultCheckMinutes * time.Minute
	}
	return time.Duration(c.Minutes) * time.Minute
}

// Validate reports what cannot work.
func (c Check) Validate() error {
	switch {
	case len(c.Command) > maxCheckCommand:
		return errors.New("the check's command is too long; put it in a script and name that")
	case c.Rounds != nil && (*c.Rounds < 0 || *c.Rounds > MaxCheckRounds):
		return fmt.Errorf("the check's rounds must be from 0 to %d", MaxCheckRounds)
	case c.Minutes < 0 || c.Minutes > MaxCheckMinutes:
		return fmt.Errorf("the check's minutes must be from 1 to %d", MaxCheckMinutes)
	}
	return nil
}
