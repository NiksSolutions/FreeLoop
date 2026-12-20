//go:build darwin

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/platform/darwin"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// WFL-007, on the real sandbox: a run's sessions are sandboxed where that can be, and
// a merge session, confined to the run's worktree, still merges an issue's branch
// into the run's branch there, as an issue's session commits in its own.
func TestParallelRunMergesInTheSandbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip(err)
	}
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), Confiner: darwin.Seatbelt{}, WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	_, root := afkProject(t, e)
	independent(t, root, "", "")
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllowMerge, AtOnce: 2})
	if err != nil {
		t.Fatal(err)
	}
	if run.EnvironmentID != SandboxedEnvironmentID {
		t.Fatalf("the run's sessions run in %q", run.EnvironmentID)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 2 {
		t.Fatalf("run = %+v", run)
	}
	merged := 0
	for _, s := range run.Steps {
		if s.State != config.StepQA {
			t.Errorf("step %+v", s)
		}
		if s.Merge == config.MergeSession {
			merged++
			ms, err := e.store.GetSession(ctx, s.MergeID)
			if err != nil || ms.EnvironmentID != SandboxedEnvironmentID || ms.Worktree != run.Worktree {
				t.Errorf("the merge session: %+v %v", ms, err)
			}
		}
		if !exists(filepath.Join(run.Worktree, "work", s.Issue+".txt")) {
			t.Errorf("%s's work is not in the run's worktree", s.Issue)
		}
	}
	if merged != 1 {
		t.Errorf("%d issues were merged by a session: %+v", merged, run.Steps)
	}
}
