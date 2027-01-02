package environment

import (
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A group keeps its process's number until it is let go of, after the command has
// ended and os/exec has closed its own handle: Windows would give the number to the
// next process at once, and the group found by it would be that one's.
func TestAGroupHoldsItsNumber(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "exit 0")
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := joinGroup(cmd); err != nil {
		killProcessGroup(cmd)
		cmd.Wait()
		t.Fatal(err)
	}
	cmd.Wait()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("the ended command's process is gone while its group is kept: %v", err)
	}
	windows.CloseHandle(h)
	releaseGroup(pid)
}

// SES-010: nothing on Windows asks a command to end, so one with a grace is not waited for:
// it ends when its time is up, as any other.
func TestAGraceIsNotWaitedFor(t *testing.T) {
	l := newTest(t, nil)
	start := time.Now()
	res, err := l.Exec(t.Context(), ExecSpec{Argv: []string{"ping", "-n", "300", "127.0.0.1"}, Timeout: time.Second, Grace: 5 * time.Minute})
	if err != nil || !res.TimedOut || time.Since(start) > time.Minute {
		t.Errorf("ended after %s: %+v, %v", time.Since(start), res, err)
	}
}
