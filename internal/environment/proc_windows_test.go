package environment

import (
	"os/exec"
	"testing"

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
