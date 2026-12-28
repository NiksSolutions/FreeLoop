package engine

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

// writeIssue writes an issue file into a project's backlog.
func writeIssue(t *testing.T, root, id, front string) {
	t.Helper()
	p := filepath.Join(root, "backlog", "issues", id+".md")
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte("---\n"+front+"\n---\n\n## What\n"+id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// backlogRepo is a committed repository with a PRD and two AFK issues, the second
// blocked by the first.
func backlogRepo(t *testing.T) string {
	t.Helper()
	root := gitRepo(t)
	os.MkdirAll(filepath.Join(root, "backlog", "prds"), 0o755)
	os.WriteFile(filepath.Join(root, "backlog", "prds", "drafts.md"), []byte("---\ntitle: Drafts\n---\n"), 0o644)
	writeIssue(t, root, "001-store", "title: Store a draft\nstatus: open\ntype: afk\nprd: drafts")
	writeIssue(t, root, "002-search", "title: Search drafts\nstatus: open\ntype: afk\nblockedBy: [001-store]\nprd: drafts")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "backlog")
	return root
}

// WFL-004: a trusted project's backlog is read, with what blocks what; an untrusted
// one's is not.
func TestBacklogNeedsTrust(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	if _, err := e.AddProject(ctx, root); err != nil {
		t.Fatal(err)
	}
	// An untrusted project with a backlog folder gets a row to trust it by, and nothing in the
	// folder is read for it: the folder is only looked for (SEC-006).
	list, _ := e.Backlogs(ctx)
	if len(list) != 1 || list[0].Trusted || len(list[0].Issues) != 0 || len(list[0].PRDs) != 0 || list[0].Finished != 0 || list[0].ProjectRoot == "" || list[0].ProjectName == "" {
		t.Errorf("an untrusted project's row: %+v", list)
	}
	// A project without a backlog folder has no row, trusted or not.
	other := gitRepo(t)
	e.AddProject(ctx, other)
	if list, _ := e.Backlogs(ctx); len(list) != 1 {
		t.Errorf("a project with no backlog got a row: %+v", list)
	}
	e.SetProjectTrust(ctx, other, true)
	if list, _ := e.Backlogs(ctx); len(list) != 1 {
		t.Errorf("a trusted project with no backlog got a row: %+v", list)
	}
	if _, err := e.IssueDetail(ctx, root, "", "001-store"); err == nil {
		t.Error("an untrusted project's backlog was read")
	}
	if _, err := e.SetProjectTrust(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	list, err := e.Backlogs(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("backlogs = %+v, %v", list, err)
	}
	b := list[0]
	if !b.Trusted {
		t.Error("a trusted project's row says it is not trusted")
	}
	if b.WorkflowID != config.BuiltinWorkflowID || len(b.Issues) != 2 || len(b.PRDs) != 1 || b.Uncommitted {
		t.Fatalf("backlog = %+v", b)
	}
	if b.Issues[0].State != backlog.Ready || b.Issues[1].State != backlog.Blocked || strings.Join(b.Issues[0].Blocks, ",") != "002-search" {
		t.Errorf("issues = %+v", b.Issues)
	}
	writeIssue(t, root, "003-new", "title: New\ntype: human")
	if b := boardRow(t, e, root); !b.Uncommitted || len(b.Issues) != 3 {
		t.Errorf("an uncommitted issue: %+v", b)
	}
}

// boardRow is the backlog of the project at root as the Board shows it.
func boardRow(t *testing.T, e *Engine, root string) BacklogInfo {
	t.Helper()
	list, err := e.Backlogs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	root = environment.Canonical(root)
	i := slices.IndexFunc(list, func(b BacklogInfo) bool { return b.ProjectRoot == root })
	if i < 0 {
		t.Fatalf("no row for %s: %+v", root, list)
	}
	return list[i]
}

// WFL-004, OQ-041: "Archive finished" removes done issues and finished PRDs from the
// project in a commit of its own, which git history keeps, and leaves the rest.
func TestArchiveBacklog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	e.AddProject(ctx, root)
	e.SetProjectTrust(ctx, root, true)
	if _, err := e.ArchiveBacklog(ctx, root, ""); err == nil {
		t.Error("archived with nothing finished")
	}
	writeIssue(t, root, "003-docs", "title: Document drafts\nstatus: done\ntype: afk")
	if _, err := e.ArchiveBacklog(ctx, root, ""); err == nil || !strings.Contains(err.Error(), "commit") {
		t.Errorf("an uncommitted done issue: %v", err)
	}
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "done")
	res, err := e.ArchiveBacklog(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Moved, ",") != "backlog/issues/003-docs.md" {
		t.Errorf("moved %v", res.Moved)
	}
	if _, err := os.Stat(filepath.Join(root, "backlog", "issues", "003-docs.md")); !os.IsNotExist(err) {
		t.Error("the done issue is still in the project")
	}
	if got := gitIn(t, root, "show", res.Commit+"^:backlog/issues/003-docs.md"); !strings.Contains(got, "status: done") {
		t.Errorf("git history does not keep it: %q", got)
	}
	if _, err := os.Stat(filepath.Join(e.dataDir, "archive")); !os.IsNotExist(err) {
		t.Error("a copy was kept in the data folder")
	}
	if st := gitIn(t, root, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Errorf("the removal was not committed: %s", st)
	}
	if !strings.Contains(gitIn(t, root, "log", "-1", "--format=%s"), "Archive 1 finished") {
		t.Error("no archive commit")
	}
	if _, err := os.Stat(filepath.Join(root, "backlog", "issues", "002-search.md")); err != nil {
		t.Error("an open issue was moved")
	}
}

// WFL-004: archive leaves a done issue an open issue still names in blockedBy, which would
// otherwise wait on it for ever (a missing blocker blocks), and says which it kept and why.
func TestArchiveKeepsWhatOpenIssuesWaitOn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	e.AddProject(ctx, root)
	e.SetProjectTrust(ctx, root, true)
	writeIssue(t, root, "001-store", "title: Store a draft\nstatus: done\ntype: afk\nprd: drafts")
	writeIssue(t, root, "003-docs", "title: Document drafts\nstatus: done\ntype: afk")
	writeIssue(t, root, "004-typo", "title: Waits on a typo\ntype: afk\nblockedBy: [009-stroe]")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "001 done")
	if b := boardRow(t, e, root); b.Finished != 1 {
		t.Errorf("finished = %d, want 1: the issue 002 waits on is not one to archive", b.Finished)
	}
	res, err := e.ArchiveBacklog(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Moved, ",") != "backlog/issues/003-docs.md" {
		t.Errorf("moved %v", res.Moved)
	}
	if len(res.Left) != 1 || !strings.Contains(res.Left[0], "backlog/issues/001-store.md") || !strings.Contains(res.Left[0], "002-search") {
		t.Errorf("left %v", res.Left)
	}
	if _, err := os.Stat(filepath.Join(root, "backlog", "issues", "001-store.md")); err != nil {
		t.Errorf("the issue 002 waits on was archived: %v", err)
	}
	b := boardRow(t, e, root)
	state := map[string]string{}
	for _, it := range b.Issues {
		state[it.ID] = it.State
	}
	if state["002-search"] != backlog.Ready || state["004-typo"] != backlog.Blocked || b.Finished != 0 {
		t.Errorf("after the archive: %v, finished %d", state, b.Finished)
	}
	// With only kept issues finished, there is nothing to archive, and the error says why.
	if _, err := e.ArchiveBacklog(ctx, root, ""); err == nil || !strings.Contains(err.Error(), "002-search") {
		t.Errorf("archive with only a kept issue: %v", err)
	}
	// Once 002 is done too, both go, with the PRD whose issues are all done.
	writeIssue(t, root, "002-search", "title: Search drafts\nstatus: done\ntype: afk\nblockedBy: [001-store]\nprd: drafts")
	gitIn(t, root, "commit", "-qam", "002 done")
	res, err = e.ArchiveBacklog(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 3 || len(res.Left) != 0 {
		t.Errorf("moved %v, left %v", res.Moved, res.Left)
	}
}

// Archive takes a done issue's name literally: one named 0*.md is no pattern that takes
// the open issues with it.
func TestArchiveTakesNamesLiterally(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("Windows file names cannot hold *")
	}
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	e.AddProject(ctx, root)
	e.SetProjectTrust(ctx, root, true)
	writeIssue(t, root, "0*", "title: A star\nstatus: done\ntype: afk")
	gitIn(t, root, "add", "--", ":(literal)backlog/issues/0*.md")
	gitIn(t, root, "commit", "-q", "-m", "a done issue")
	res, err := e.ArchiveBacklog(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Moved, ",") != "backlog/issues/0*.md" {
		t.Errorf("moved %v", res.Moved)
	}
	for _, id := range []string{"001-store", "002-search"} {
		if _, err := os.Stat(filepath.Join(root, "backlog", "issues", id+".md")); err != nil {
			t.Errorf("the open issue %s was removed: %v", id, err)
		}
	}
	if got := gitIn(t, root, "ls-files", "backlog/issues"); got != "backlog/issues/001-store.md\nbacklog/issues/002-search.md" {
		t.Errorf("tracked after the archive: %q", got)
	}
	if st := gitIn(t, root, "status", "--porcelain"); st != "" {
		t.Errorf("the archive left changes: %s", st)
	}
}

// GUI-016, decision 7: clicking a card opens a read-only panel with the issue's text, what it
// waits on and holds up, and the sessions that worked on it. The text is the file's body,
// found by the issue's id in the project's backlog, and only in a trusted project.
func TestIssueDetail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	e.AddProject(ctx, root)
	if _, err := e.IssueDetail(ctx, root, "", "001-store"); err == nil {
		t.Error("an untrusted project's issue was read")
	}
	e.SetProjectTrust(ctx, root, true)
	d, err := e.IssueDetail(ctx, root, "", "001-store")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Store a draft" || d.Path != "backlog/issues/001-store.md" || d.Type != "afk" || strings.Join(d.Blocks, ",") != "002-search" || len(d.WaitsOn) != 0 || len(d.Sessions) != 0 {
		t.Errorf("detail = %+v", d)
	}
	if !strings.Contains(d.Text, "## What") || strings.Contains(d.Text, "status:") || strings.Contains(d.Text, "---") {
		t.Errorf("the text is the file's body, without its frontmatter: %q", d.Text)
	}
	if blocked, err := e.IssueDetail(ctx, root, "", "002-search"); err != nil || strings.Join(blocked.WaitsOn, ",") != "001-store" {
		t.Errorf("002: %+v, %v", blocked, err)
	}
	// Only an issue the backlog lists, found by its id: a path is not an id.
	for _, id := range []string{"nope", "../../../etc/passwd", "backlog/issues/001-store.md", ""} {
		if _, err := e.IssueDetail(ctx, root, "", id); err == nil {
			t.Errorf("%q was read", id)
		}
	}

	// The sessions from the project's runs, the newest run's first, each issue session with its review.
	project, _ := e.store.ProjectByRoot(ctx, environment.Canonical(root))
	newSession := func(title string) string {
		s, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "main", Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	old, work, review := newSession("Old attempt"), newSession("AFK 001"), newSession("Review: 001")
	t0 := time.Now().Add(-2 * time.Hour).UTC()
	err = config.SaveAFKRuns(e.dataDir, config.AFKRuns{Runs: []config.AFKRun{
		{ID: "afk_old", ProjectID: project.ID, State: config.RunStopped, Steps: []config.AFKStep{{Issue: "001-store", SessionID: old, State: config.StepFailed, StartedAt: t0}}},
		{ID: "afk_new", ProjectID: project.ID, State: config.RunFinished, Steps: []config.AFKStep{
			{Issue: "001-store", SessionID: work, ReviewID: review, State: config.StepQA, StartedAt: t0.Add(time.Hour)},
			{Issue: "002-search", SessionID: "ses_other", State: config.StepWorking, StartedAt: t0.Add(90 * time.Minute)},
		}},
		{ID: "afk_elsewhere", ProjectID: "prj_other", State: config.RunFinished, Steps: []config.AFKStep{{Issue: "001-store", SessionID: "ses_x", State: config.StepQA, StartedAt: t0.Add(100 * time.Minute)}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	d, err = e.IssueDetail(ctx, root, "", "001-store")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range d.Sessions {
		got = append(got, s.Kind+":"+s.Title)
	}
	if strings.Join(got, "|") != "issue:AFK 001|review:Review: 001|issue:Old attempt" {
		t.Errorf("sessions = %v", got)
	}
	if d.Sessions[0].SessionID != work || d.Sessions[1].SessionID != review || d.Sessions[2].SessionID != old {
		t.Errorf("sessions = %+v", d.Sessions)
	}
}

// GUI-016: issues are added and removed on the Board. An added one takes the next
// number, in a commit of its own, so a run can take it up at once; a removed one leaves
// in a commit of its own that history keeps, unless another issue waits on it.
func TestAddAndRemoveIssues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	e.AddProject(ctx, root)
	e.SetProjectTrust(ctx, root, true)
	if _, err := e.AddIssue(ctx, root, "", NewIssue{Title: "Export", Type: "afk", BlockedBy: []string{"009-gone"}}); err == nil {
		t.Error("an issue waiting on one that does not exist was added")
	}
	is, err := e.AddIssue(ctx, root, "", NewIssue{Title: "Export drafts as PDF", Type: "afk", BlockedBy: []string{"002-search"}, Body: "## What\nA PDF.\n"})
	if err != nil || is.ID != "003-export-drafts-as-pdf" || is.Path != "backlog/issues/003-export-drafts-as-pdf.md" {
		t.Fatalf("added %+v, %v", is, err)
	}
	if st := gitIn(t, root, "status", "--porcelain"); strings.TrimSpace(st) != "" || !strings.Contains(gitIn(t, root, "log", "-1", "--format=%s"), "Add backlog issue 003-export-drafts-as-pdf") {
		t.Errorf("the new issue was not committed alone: %q", st)
	}
	info := boardRow(t, e, root)
	if info.Uncommitted || len(info.Issues) != 3 {
		t.Errorf("backlog after adding: %+v", info)
	}
	if err := e.RemoveIssue(ctx, root, "", "002-search"); err == nil || !strings.Contains(err.Error(), "003-export-drafts-as-pdf") {
		t.Errorf("an issue another waits on was removed: %v", err)
	}
	if err := e.RemoveIssue(ctx, root, "", "003-export-drafts-as-pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "backlog", "issues", "003-export-drafts-as-pdf.md")); !os.IsNotExist(err) {
		t.Error("the removed issue is still there")
	}
	if got := gitIn(t, root, "show", "HEAD^:backlog/issues/003-export-drafts-as-pdf.md"); !strings.Contains(got, "A PDF.") {
		t.Errorf("git history does not keep it: %q", got)
	}
	if st := gitIn(t, root, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Errorf("the removal was not committed: %s", st)
	}
}

// GUI-016: an issue a run works on, or has queued, is not removed, and the refusal says
// which run; one the run stopped at can be.
func TestAnIssueOfARunIsNotRemoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	p, err := e.AddProject(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	e.SetProjectTrust(ctx, root, true)
	at := time.Date(2026, 12, 23, 14, 5, 0, 0, time.Local)
	run := config.AFKRun{ID: "afk_1", ProjectID: p.ID, ProjectRoot: p.Root, State: config.RunRunning, StartedAt: at, Steps: []config.AFKStep{{Issue: "002-search", TaskID: "task_1", State: config.StepWorking}}}
	if err := config.SaveAFKRuns(e.dataDir, config.AFKRuns{Runs: []config.AFKRun{run}}); err != nil {
		t.Fatal(err)
	}
	if err := e.RemoveIssue(ctx, root, "", "002-search"); err == nil || !strings.Contains(err.Error(), "23 December at 14:05") {
		t.Errorf("an issue the run has was removed: %v", err)
	}
	run.Steps[0].State = config.StepFailed
	if err := config.SaveAFKRuns(e.dataDir, config.AFKRuns{Runs: []config.AFKRun{run}}); err != nil {
		t.Fatal(err)
	}
	if err := e.RemoveIssue(ctx, root, "", "002-search"); err != nil {
		t.Errorf("an issue the run stopped at: %v", err)
	}
}

// WFL-004, GUI-016: a change to the backlog that cannot be committed leaves the folder as
// it was: no file of an issue not added, and the files not removed.
func TestAFailedBacklogCommitLeavesTheFolderAsItWas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	writeIssue(t, root, "001-store", "title: Store a draft\nstatus: done\ntype: afk")
	gitIn(t, root, "commit", "-q", "-am", "done")
	e.AddProject(ctx, root)
	e.SetProjectTrust(ctx, root, true)
	head := gitIn(t, root, "rev-parse", "HEAD")
	// A branch git cannot move: its lock is there, as another git process leaves it.
	branch := gitIn(t, root, "symbolic-ref", "HEAD")
	lock := filepath.Join(root, ".git", filepath.FromSlash(branch)+".lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	add := NewIssue{Title: "Export", Type: "afk"}
	_, addErr := e.AddIssue(ctx, root, "", add)
	removeErr := e.RemoveIssue(ctx, root, "", "002-search")
	_, archiveErr := e.ArchiveBacklog(ctx, root, "")
	if addErr == nil || removeErr == nil || archiveErr == nil {
		t.Fatalf("committed on a locked branch: add %v, remove %v, archive %v", addErr, removeErr, archiveErr)
	}
	if st := gitIn(t, root, "status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("left behind:\n%s", st)
	}
	info := boardRow(t, e, root)
	if info.Uncommitted || len(info.Issues) != 2 {
		t.Errorf("backlog = %+v", info)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, root, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved from %s to %s", head, got)
	}
	if is, err := e.AddIssue(ctx, root, "", add); err != nil || is.ID != "003-export" {
		t.Errorf("tried again: %+v, %v", is, err)
	}
	// An ignored folder takes no new file, and keeps none.
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("backlog/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddIssue(ctx, root, "", NewIssue{Title: "Ignored", Type: "afk"}); err == nil {
		t.Error("an issue was added to a folder git ignores")
	}
	if _, err := os.Stat(filepath.Join(root, "backlog", "issues", "004-ignored.md")); !os.IsNotExist(err) {
		t.Error("the ignored issue's file was left")
	}
}

// GUI-016: an issue is edited, marked done and opened again from the Board, each in a
// commit of its own that touches nothing else; a file that changed since it was read, or
// that a run has or may take up, is left alone.
func TestEditAndMarkIssues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _ := queueEngine(t)
	root := backlogRepo(t)
	p, err := e.AddProject(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	e.SetProjectTrust(ctx, root, true)
	read := func(id string) IssueDetail {
		t.Helper()
		d, err := e.IssueDetail(ctx, root, "", id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := read("001-store")
	edited := NewIssue{Title: " Store a  draft: twice ", Type: "human", Body: "## What\nTwice."}
	if err := e.EditIssue(ctx, root, "", d.ID, d.Version, edited); err != nil {
		t.Fatal(err)
	}
	if err := e.EditIssue(ctx, root, "", d.ID, d.Version, NewIssue{Title: "Other", Type: "afk"}); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("an old version was written over a new one: %v", err)
	}
	d = read("001-store")
	if d.Title != "Store a draft: twice" || d.Type != "human" || d.PRD != "drafts" || d.Text != "## What\nTwice." || d.Status != "open" {
		t.Errorf("edited: %+v", d)
	}
	if out := gitIn(t, root, "show", "--name-only", "--format=%s"); out != "Edit backlog issue 001-store\n\nbacklog/issues/001-store.md" {
		t.Errorf("the commit: %q", out)
	}
	for _, bad := range []NewIssue{{Title: "x", Type: "afk", BlockedBy: []string{"002-search"}}, {Title: "x", Type: "afk", BlockedBy: []string{"001-store"}}, {Title: "x", Type: "afk", BlockedBy: []string{"009-gone"}}, {Title: "x", Type: "robot"}, {Title: " ", Type: "afk"}} {
		if err := e.EditIssue(ctx, root, "", d.ID, d.Version, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := e.SetIssueDone(ctx, root, "", d.ID, d.Version, true); err != nil {
		t.Fatal(err)
	}
	info := boardRow(t, e, root)
	if info.Uncommitted || info.Issues[0].State != "done" || info.Issues[1].State != "ready" {
		t.Errorf("after it was marked done: %+v", info.Issues)
	}
	d = read("001-store")
	if err := e.SetIssueDone(ctx, root, "", d.ID, d.Version, false); err != nil || read("001-store").Status != "open" {
		t.Errorf("not opened again: %v", err)
	}

	// A run going on may still take 002 up as it was; an issue added since is not its.
	added, err := e.AddIssue(ctx, root, "", NewIssue{Title: "Added", Type: "afk"})
	if err != nil {
		t.Fatal(err)
	}
	worktree := t.TempDir()
	writeIssue(t, worktree, "002-search", "title: Search drafts\nstatus: open\ntype: afk")
	run := config.AFKRun{ID: "afk_1", ProjectID: p.ID, ProjectRoot: p.Root, State: config.RunRunning, Worktree: worktree, StartedAt: time.Now(), Steps: []config.AFKStep{}}
	saveRun := func() {
		t.Helper()
		if err := config.SaveAFKRuns(e.dataDir, config.AFKRuns{Runs: []config.AFKRun{run}}); err != nil {
			t.Fatal(err)
		}
	}
	saveRun()
	if d := read("002-search"); !strings.Contains(d.Locked, "may still take it up") {
		t.Errorf("locked = %q", d.Locked)
	} else if err := e.SetIssueDone(ctx, root, "", d.ID, d.Version, true); err == nil || err.Error() != d.Locked {
		t.Errorf("changed under a run: %v", err)
	}
	if err := e.RemoveIssue(ctx, root, "", "002-search"); err == nil {
		t.Error("removed under a run")
	}
	if d := read(added.ID); d.Locked != "" {
		t.Errorf("an issue added since the run started is locked: %s", d.Locked)
	}
	if d := read("001-store"); d.Locked != "" {
		t.Errorf("an issue for a person is locked: %s", d.Locked)
	}
	// One the user did not choose for the run is theirs too.
	run.Issues = []string{"004-other"}
	saveRun()
	if d := read("002-search"); d.Locked != "" {
		t.Errorf("an issue not chosen for the run is locked: %s", d.Locked)
	}
	// Done on the run's branch, which is not merged.
	gitIn(t, root, "branch", "run")
	gitIn(t, root, "switch", "-q", "run")
	gitIn(t, root, "commit", "-q", "--allow-empty", "-m", "the work")
	gitIn(t, root, "switch", "-q", "-")
	run.State, run.Branch, run.Steps = config.RunFinished, "run", []config.AFKStep{{Issue: "002-search", Path: "backlog/issues/002-search.md", State: config.StepQADone}}
	saveRun()
	if d := read("002-search"); !strings.Contains(d.Locked, "not merged") {
		t.Errorf("locked = %q", d.Locked)
	}
	gitIn(t, root, "merge", "-q", "run")
	if d := read("002-search"); d.Locked != "" {
		t.Errorf("still locked once merged: %s", d.Locked)
	}
}
