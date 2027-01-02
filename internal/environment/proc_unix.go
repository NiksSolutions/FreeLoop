//go:build unix

package environment

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// setProcessGroup starts the command in its own process group so that
// killProcessGroup ends everything it spawned. The group leads a session of its own, or
// a terminal the app was started from would be the command's /dev/tty: it could write to
// the screen there, and type what the user's shell runs once the app has ended.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// endProcessGroup kills the command and everything it started, after asking them to end and
// waiting up to grace for it where there is one (ExecSpec.Grace). It waits for the whole
// group, not the command alone: git has a second git write a new worktree's files, and that
// one may still be taking its lock away when the first has ended.
func endProcessGroup(cmd *exec.Cmd, grace time.Duration) {
	if grace > 0 && cmd.Process != nil {
		pgid := cmd.Process.Pid
		syscall.Kill(-pgid, syscall.SIGTERM)
		for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if !groupAlive(pgid) {
				return
			}
		}
	}
	killProcessGroup(cmd)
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
