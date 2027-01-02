package environment

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows a command's group is a job object (NFR-REL-005): the command starts
// suspended, joins a job of its own and then runs, so everything it starts is in the
// job too. Each job ends its processes when its last handle closes, and only the app
// holds one, so a crash or a forced quit of the app ends them all: what the ledger of
// process groups does on Unix, the system does here, and nothing is written down.

var jobs struct {
	mu sync.Mutex
	// byPid holds each group by the process that leads it.
	byPid map[int]group
}

// group is a job and a handle of its own to the process that leads it: while that is
// open, Windows gives the process's number to no other, and it reuses numbers at
// once. Without it, a group looked up after its command ended could be a new
// command's, which a stop would end with exit code 1 and no output.
type group struct {
	job, proc windows.Handle
	// cmd is the command that leads it, nil for a terminal's shell.
	cmd *exec.Cmd
}

// setProcessGroup starts the command suspended, with no console window of its own:
// the app has none, and a console program would otherwise open a window for each
// command.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
}

// joinGroup puts the suspended command in a new job and lets it run.
func joinGroup(cmd *exec.Cmd) error {
	pid := cmd.Process.Pid
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	if err := addToNewJob(pid, h, cmd); err != nil {
		return err
	}
	if r, _, _ := procNtResumeProcess.Call(uintptr(h)); r != 0 {
		return fmt.Errorf("resume process %d: NTSTATUS 0x%x", pid, r)
	}
	return nil
}

// addToNewJob makes a job that ends its processes when its last handle closes, puts
// process h in it and records it as the group pid leads, which cmd started.
func addToNewJob(pid int, h windows.Handle, cmd *exec.Cmd) error {
	self := windows.CurrentProcess()
	var proc windows.Handle
	if err := windows.DuplicateHandle(self, h, self, &proc, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return fmt.Errorf("hold process %d: %w", pid, err)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		windows.CloseHandle(proc)
		return fmt.Errorf("create a job: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		windows.CloseHandle(proc)
		return fmt.Errorf("set up a job: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		windows.CloseHandle(job)
		windows.CloseHandle(proc)
		return fmt.Errorf("put process %d in a job: %w", pid, err)
	}
	jobs.mu.Lock()
	if jobs.byPid == nil {
		jobs.byPid = map[int]group{}
	}
	jobs.byPid[pid] = group{job: job, proc: proc, cmd: cmd}
	jobs.mu.Unlock()
	return nil
}

// NtResumeProcess resumes every thread of a process; os/exec keeps the handle of the
// main thread of a process it started suspended to itself.
var procNtResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

func groupOf(pid int) (group, bool) {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	g, ok := jobs.byPid[pid]
	return g, ok
}

// killProcessGroup ends the command and everything it started. A group under its
// number that another command leads is left alone: this one's has ended.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if g, ok := groupOf(cmd.Process.Pid); ok {
		if g.cmd == cmd {
			windows.TerminateJobObject(g.job, 1)
		}
		return
	}
	cmd.Process.Kill()
}

// endProcessGroup ends the command and everything it started at once, whatever grace it was
// to have: Windows has no SIGTERM, and the Ctrl+Break a console program could tidy up on
// reaches only those that share the sender's console, while the app has none and starts its
// commands without a window of their own. So all a command that changes a repository gets
// here is its longer limit; then its job ends, as it does when the app quits, and the lock
// or the half-made worktree git leaves stays for the engine to find (restoreWorktree).
func endProcessGroup(cmd *exec.Cmd, _ time.Duration) { killProcessGroup(cmd) }

// signalOf is always empty: Windows has no signals.
func signalOf(*os.ProcessState) string { return "" }

// groupAlive reports whether any process of the group led by pid still runs.
func groupAlive(pid int) bool {
	g, ok := groupOf(pid)
	if !ok {
		return false
	}
	var info jobAccounting
	if err := windows.QueryInformationJobObject(g.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return false
	}
	return info.ActiveProcesses > 0
}

// jobAccounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, which x/sys/windows does
// not define.
type jobAccounting struct {
	TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
	TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
}

// stopGroup ends the group led by pid. A console program run without a console
// cannot be asked politely, so it is ended at once.
func stopGroup(pid int) {
	jobs.mu.Lock()
	g, ok := jobs.byPid[pid]
	delete(jobs.byPid, pid)
	jobs.mu.Unlock()
	if ok {
		windows.TerminateJobObject(g.job, 1)
		windows.CloseHandle(g.job)
		windows.CloseHandle(g.proc)
	}
}

// releaseGroup closes the job of a group that has ended. One still running keeps its
// job, so the app's end still ends it.
func releaseGroup(pid int) {
	if groupAlive(pid) {
		return
	}
	jobs.mu.Lock()
	g, ok := jobs.byPid[pid]
	delete(jobs.byPid, pid)
	jobs.mu.Unlock()
	if ok {
		windows.CloseHandle(g.job)
		windows.CloseHandle(g.proc)
	}
}

// ReapLeftovers has nothing to stop on Windows: the jobs ended with the app that held
// them.
func ReapLeftovers(string) ([]string, error) { return nil, nil }

// ErrLocked is a data folder another copy of the app has open.
var ErrLocked = errors.New("another copy of FreeLoop is using this data folder")

// LockFolder holds a lock on a folder until the process ends, however it ends:
// the system lets go of it. Two copies of the app on one data folder would write
// over each other's transcripts.
func LockFolder(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("environment: %w", err)
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol); err != nil {
		f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("environment: %w", err)
	}
	return f, nil
}

// RedirectStderr sends the process's standard error to f, so a crash's stack trace
// lands in the log: a program built for the Windows GUI subsystem has none.
func RedirectStderr(f *os.File) error {
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd())); err != nil {
		return err
	}
	os.Stderr = f
	return nil
}

// noWindow keeps a console program from opening a window of its own, for a command
// that runs outside a job.
func noWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}
