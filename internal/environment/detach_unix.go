//go:build unix

package environment

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

// StartDetached starts a program that outlives the app: in a session of its
// own, with no terminal, not in the ledger of what the app stops when it
// ends. It is for two things, starting the new copy of the app after an update
// in place (SET-008) and the user's Docker (ENV-012), and no command of an
// agent's goes through it.
func StartDetached(argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("environment: no command to start")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("environment: start %s: %w", argv[0], err)
	}
	return cmd.Process.Release()
}
