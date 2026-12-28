//go:build unix

package environment

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// setProcessGroup starts the command in its own process group so that
// killProcessGroup ends everything it spawned.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// signalOf names the signal that ended a process, or is empty when it ended by itself.
func signalOf(state *os.ProcessState) string {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return unix.SignalName(status.Signal())
	}
	return ""
}

// joinGroup finishes putting a command started with setProcessGroup in its group.
// On Unix the group exists from the start; Windows puts the process in a job here.
func joinGroup(*exec.Cmd) error { return nil }

// releaseGroup lets go of what holds an ended group; on Unix nothing does.
func releaseGroup(int) {}

// noWindow keeps a console program from opening a window of its own; only Windows
// opens one.
func noWindow(*exec.Cmd) {}
