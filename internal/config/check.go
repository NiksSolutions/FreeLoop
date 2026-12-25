package config

import (
	"errors"
	"strings"
)

// Check is a project's check (HRN-024): the command that shows whether an agent's work
// holds, such as `make test`. The app runs it when a turn that changed files ends.
type Check struct {
	Command string `yaml:"command,omitempty" json:"command"`
}

// Empty reports a project without a check.
func (c Check) Empty() bool { return strings.TrimSpace(c.Command) == "" }

// maxCheckCommand bounds a check's command: a longer one belongs in a script.
const maxCheckCommand = 4000

// Validate reports what cannot work.
func (c Check) Validate() error {
	if len(c.Command) > maxCheckCommand {
		return errors.New("the check's command is too long; put it in a script and name that")
	}
	return nil
}
