package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

// writeCheck puts a check.yaml into the session's project.
func (s checkedSession) writeCheck(t *testing.T, yaml string) {
	t.Helper()
	dir := filepath.Join(s.root, ProjectDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.CheckFileName), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func checksWaiting(e *Engine) []PendingCommand {
	return slices.DeleteFunc(e.PendingCommands(), func(c PendingCommand) bool { return c.Kind != pendingProjectCheck })
}

func countNotices(t *testing.T, s checkedSession, part string) int {
	t.Helper()
	evs, err := s.e.Events(context.Background(), s.sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Type == "notice" && strings.Contains(string(ev.Data), part) {
			n++
		}
	}
	return n
}

// SEC-006, HRN-024: trusting a project approves its check as it is, and the trust prompt
// shows it. One that changed since, by a pull or a branch switch, does not run; it waits in
// Settings and the session says so once, until it is approved as it is now. Distrusting
// ends the approval.
func TestAProjectsChangedCheckWaitsForApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	trust := func(on bool) {
		t.Helper()
		if _, err := s.e.SetProjectTrust(ctx, s.root, on); err != nil {
			t.Fatal(err)
		}
	}
	trust(false)
	s.writeCheck(t, "command: echo A\nrounds: 0\n")
	settings, err := s.e.ProjectSettings(ctx, s.root)
	if err != nil || settings.Check.Command != "echo A" {
		t.Fatalf("the trust prompt shows %+v, %v", settings.Check, err)
	}
	s.ask(t, "write notes.txt one")
	if got := s.checks(t); len(got) != 0 {
		t.Fatalf("an untrusted project ran its check: %+v", got)
	}
	// What was shown is what is trusted.
	s.writeCheck(t, "command: echo A2\nrounds: 0\n")
	if _, err := s.e.TrustProject(ctx, s.root, settings.TrustDigest); err == nil {
		t.Error("a check that changed since it was shown was trusted")
	}
	s.writeCheck(t, "command: echo A\nrounds: 0\n")
	if _, err := s.e.TrustProject(ctx, s.root, settings.TrustDigest); err != nil {
		t.Fatal(err)
	}
	s.ask(t, "write notes.txt two")
	if got := s.checks(t); statuses(got) != "running passed" || got[1].Command != "echo A" || len(checksWaiting(s.e)) != 0 {
		t.Fatalf("the trusted check: %+v, waiting %+v", got, checksWaiting(s.e))
	}

	s.writeCheck(t, "command: echo B\nrounds: 2\n")
	list := checksWaiting(s.e)
	if len(list) != 1 || !strings.HasPrefix(list[0].Runs, "echo B; ") || !strings.Contains(list[0].Runs, "up to 2 times") ||
		list[0].Source != filepath.Join(environment.Canonical(s.root), ProjectDir, config.CheckFileName) {
		t.Fatalf("waiting = %+v", list)
	}
	s.ask(t, "write notes.txt three")
	s.ask(t, "write notes.txt four")
	if got := s.checks(t); len(got) != 2 {
		t.Errorf("a changed check ran unapproved: %+v", got[2:])
	}
	if n := countNotices(t, s, "is not the one approved"); n != 1 {
		t.Errorf("the session says %d times that the check waits", n)
	}
	if !slices.ContainsFunc(s.e.ConfigIssues(), func(i config.Issue) bool { return i.Approval && strings.Contains(i.Message, "echo B") }) {
		t.Error("the problems list does not name the waiting check")
	}
	if _, err := s.e.ApproveCommand(list[0].Fingerprint); err != nil {
		t.Fatal(err)
	}
	s.ask(t, "write notes.txt five")
	if got := s.checks(t); statuses(got) != "running passed running passed" || got[3].Command != "echo B" {
		t.Errorf("once approved: %+v", got)
	}

	trust(false)
	s.writeCheck(t, "command: echo C\n")
	trust(true)
	s.writeCheck(t, "command: echo B\nrounds: 2\n")
	if len(checksWaiting(s.e)) != 1 {
		t.Error("distrusting left the earlier check approved")
	}
}

// HRN-024: what is set in the app wins over the project's check field by field, also while
// that one waits, and a file with a mistake in it applies in nothing, with the reason.
func TestTheAppsCheckOverridesTheProjects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	ses, err := s.e.store.GetSession(ctx, s.sid)
	if err != nil {
		t.Fatal(err)
	}
	info := func() ProjectCheckInfo {
		t.Helper()
		i, err := s.e.ProjectCheck(ctx, ses.ProjectID)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	s.writeCheck(t, "command: make test\nrounds: 5\nminutes: 30\n")
	if _, err := s.e.SetProjectTrust(ctx, s.root, true); err != nil {
		t.Fatal(err)
	}
	one := 1
	s.setCheck(t, config.Check{Rounds: &one})
	if got := info().Effective; got.Command != "make test" || got.RoundLimit() != 1 || got.Minutes != 30 {
		t.Errorf("the app's rounds and the project's command: %+v", got)
	}
	s.setCheck(t, config.Check{Command: "echo app"})
	if got := info().Effective; got.Command != "echo app" || got.RoundLimit() != 5 {
		t.Errorf("the app's command and the project's rounds: %+v", got)
	}
	// None of a changed file applies, its rounds included.
	s.writeCheck(t, "command: make test\nrounds: 10\n")
	if got := info(); !got.RepoWaiting || got.Effective.Command != "echo app" || got.Effective.RoundLimit() != config.DefaultCheckRounds {
		t.Errorf("while the project's waits: %+v", got)
	}

	s.setCheck(t, config.Check{})
	s.writeCheck(t, "command: make test\nround: 1\n")
	if got := info(); !strings.Contains(got.RepoError, "round") || !got.Effective.Unset() || got.RepoWaiting {
		t.Errorf("a file with a mistake: %+v", got)
	}
	s.ask(t, "write notes.txt one")
	s.ask(t, "write notes.txt two")
	if got := s.checks(t); len(got) != 0 || countNotices(t, s, "has a mistake in it") != 1 {
		t.Errorf("a file with a mistake: %d checks, said %d times", len(got), countNotices(t, s, "has a mistake in it"))
	}
}

// HRN-024, WFL-005: a check.yaml that is there and cannot be read is not a project without
// a check. Its reason is shown, the session says once that none of it applies, and an issue
// of an unattended run does not count without it. Without the file there is nothing to say.
func TestACheckThatCannotBeReadIsNotNone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	ses, err := s.e.store.GetSession(ctx, s.sid)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.root, ProjectDir, config.CheckFileName)
	if err := os.MkdirAll(file, 0o755); err != nil {
		t.Fatal(err)
	}
	const why = "cannot be read: it is a folder, not a file"
	info, err := s.e.ProjectCheck(ctx, ses.ProjectID)
	if err != nil || info.RepoError != ProjectDir+"/"+config.CheckFileName+" "+why || !info.Effective.Unset() || info.RepoWaiting {
		t.Errorf("the project's check: %+v, %v", info, err)
	}
	if _, fails, wait := s.e.checkHolds(ctx, config.AFKRun{}, s.sid); !strings.Contains(fails, why) || wait {
		t.Errorf("for a run: fails %q, wait %v", fails, wait)
	}
	s.ask(t, "write notes.txt one")
	s.ask(t, "write notes.txt two")
	if got := s.checks(t); len(got) != 0 || countNotices(t, s, "cannot be read, so none of it applies: it is a folder, not a file") != 1 || countNotices(t, s, "mistake") != 0 {
		t.Errorf("%d checks, and the session says %d times that it cannot be read, %d times that it has a mistake",
			len(got), countNotices(t, s, "cannot be read"), countNotices(t, s, "mistake"))
	}

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if info, err := s.e.ProjectCheck(ctx, ses.ProjectID); err != nil || info.RepoError != "" || info.held(s.root) != "" {
		t.Errorf("without the file: %+v, %v", info, err)
	}
}
