//go:build !windows

package environment

import (
	"context"
	"strings"
	"testing"
)

// wrapperConfiner stands in for a sandbox's own program: it says what it sees of
// CHECK_VAR, then runs the command, as bwrap or sandbox-exec would.
type wrapperConfiner struct{}

func (wrapperConfiner) Confine(_ Confinement, argv []string) ([]string, error) {
	return append([]string{"/bin/sh", "-c", `echo "wrapper:${CHECK_VAR-unset}"; exec "$@"`, "wrap"}, argv...), nil
}

// Security audit, 2026-12-14: a request's variables, an agent's terminal/create, reach
// the command inside the sandbox and never the program that sets the sandbox up, whose
// loader would otherwise take LD_PRELOAD before any confinement.
func TestRequestVariablesStayInsideTheSandbox(t *testing.T) {
	l, err := NewLocal(LocalOptions{Root: t.TempDir(), Guard: denyGuard{}, Shell: []string{"/bin/sh", "-c"}, Sandbox: &SandboxOptions{Confiner: wrapperConfiner{}}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.Exec(context.Background(), ExecSpec{Command: `echo "inside:$CHECK_VAR"`, RequestEnv: map[string]string{"CHECK_VAR": "x y"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec: %v, %+v", err, res)
	}
	if !strings.Contains(res.Output, "wrapper:unset") || !strings.Contains(res.Output, "inside:x y") {
		t.Errorf("output = %q", res.Output)
	}
}
