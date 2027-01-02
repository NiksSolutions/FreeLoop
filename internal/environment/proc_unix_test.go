//go:build unix

package environment

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// ENV-009: the terminal the app was started from, if there is one, is not a command's. It could
// write to the screen there, and type what the user's shell runs later.
func TestACommandHasNotTheAppsTerminal(t *testing.T) {
	l := newTest(t, nil)
	if res, err := l.Exec(t.Context(), ExecSpec{Command: "true < /dev/tty", Timeout: 10 * time.Second}); err != nil || res.ExitCode == 0 {
		t.Errorf("a command opened a terminal: %+v, %v", res, err)
	}
}

// tidies holds a lock as git does, and takes it away when it is asked to end.
const tidies = `trap 'rm lock; exit 1' TERM; : > lock; while :; do sleep 0.05; done`

// cutOff gives command up once it has made its lock, and returns how it ended, whether the
// lock is still there then, and how long it took to end.
func cutOff(t *testing.T, command string, grace time.Duration) (res ExecResult, locked bool, took time.Duration) {
	t.Helper()
	l := newTest(t, nil)
	lock := filepath.Join(l.Root(), "lock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cut time.Time
	go func() {
		for ctx.Err() == nil && !Exists(lock) {
			time.Sleep(10 * time.Millisecond)
		}
		cut = time.Now()
		cancel()
	}()
	res, err := l.Exec(ctx, ExecSpec{Command: command, Timeout: 30 * time.Second, Grace: grace})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%s: %+v, %v", command, res, err)
	}
	return res, Exists(lock), time.Since(cut)
}

// SES-010: a command with a grace is asked to end before it is killed, when its caller gives
// up as when its time is up, and has tidied up when Exec returns. One without is killed at
// once, as an agent's command is.
func TestAGraceLetsACommandTidyUp(t *testing.T) {
	if res, locked, _ := cutOff(t, tidies, 10*time.Second); locked || res.ExitCode != 1 {
		t.Errorf("given up, with a grace: the lock is there: %v, %+v", locked, res)
	}
	if res, locked, _ := cutOff(t, tidies, 0); !locked || res.Signal != "SIGKILL" {
		t.Errorf("given up, without one: the lock is there: %v, %+v", locked, res)
	}
	l := newTest(t, nil)
	res, err := l.Exec(t.Context(), ExecSpec{Command: tidies, Timeout: time.Second, Grace: 10 * time.Second})
	if err != nil || !res.TimedOut || res.Signal == "SIGKILL" || Exists(filepath.Join(l.Root(), "lock")) {
		t.Errorf("out of time, with a grace: %+v, %v", res, err)
	}
}

// One that does not end when it is asked is killed once the grace is over.
func TestAGraceIsOverAtItsEnd(t *testing.T) {
	const grace = 300 * time.Millisecond
	res, _, took := cutOff(t, `trap '' TERM; : > lock; while :; do sleep 0.05; done`, grace)
	if res.Signal != "SIGKILL" || took < grace || took > 10*time.Second {
		t.Errorf("ended after %s: %+v", took, res)
	}
}

// Git has a second git write the files of a new worktree, and that one may still be tidying
// up when the first has ended.
func TestAGraceIsForAllACommandStarted(t *testing.T) {
	behind := `(trap 'sleep 0.5; rm lock; exit' TERM; : > lock; while :; do sleep 0.05; done) > /dev/null 2>&1 & wait`
	if res, locked, _ := cutOff(t, behind, 10*time.Second); locked {
		t.Errorf("the one behind was not waited for: %+v", res)
	}
}
