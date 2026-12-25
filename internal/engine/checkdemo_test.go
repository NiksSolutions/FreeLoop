package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
)

// The demo agent's part in the app check's steps about a project's check (HRN-024): its
// work fails the check once, and what the check printed makes it right.

const answerCheck = `grep -q 42 answer.txt || { echo "answer.txt does not say 42"; exit 1; }`

func TestTheDemoAgentRepairsWhatACheckFinds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	withScript(e, "s")
	root := t.TempDir()
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProviderID: "s", Model: "m", Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	s := checkedSession{e: e, sid: ses.ID, root: root}
	checkRuns(t, e, root, answerCheck, 3)
	s.ask(t, scripted.CheckPrompt+" what is the answer?")
	if got, want := s.story(t), "user end_turn failed>round app:check end_turn passed idle"; got != want {
		t.Errorf("the session went %q, want %q", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "answer.txt")); !strings.Contains(string(b), "42") {
		t.Errorf("answer.txt says %q", b)
	}
}

func TestTheDemoAgentRepairsAnIssueInARun(t *testing.T) {
	t.Parallel()
	e, root := afkEngine(t)
	independent(t, root, scripted.CheckMarker, "")
	checkRuns(t, e, root, answerCheck, 3)
	run, err := e.StartAFK(context.Background(), AFKStart{ProjectRoot: root, Allow: afkAllow, Issues: []string{"001-store"}})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || len(run.Steps) != 1 || run.Steps[0].State != config.StepQA {
		t.Fatalf("run = %+v", run)
	}
	if got, want := checksOf(t, e, run.Steps[0].SessionID), "user end_turn failed>round app:check end_turn passed idle"; got != want {
		t.Errorf("the issue's session went %q, want %q", got, want)
	}
	if got := gitIn(t, run.Worktree, "show", "HEAD:answer.txt"); !strings.Contains(got, "42") {
		t.Errorf("the branch's answer.txt says %q", got)
	}
}
