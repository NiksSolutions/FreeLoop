package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// WFL-005: a run does the issues the user chose and no other, though more are ready; the
// plan lists what can be chosen, and a choice of which nothing could start is refused.
func TestRunDoesTheIssuesChosen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nblockedBy: [002-search]")
	writeIssue(t, root, "004-name", "title: Name it\nstatus: open\ntype: human")
	independent(t, root, "", "")
	plan, err := e.PrepareAFK(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range plan.Issues {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, " ") != "001-store 002-search 003-sort" || !plan.Issues[0].Ready || plan.Issues[2].Ready || !slices.Equal(plan.Issues[2].WaitsOn, []string{"002-search"}) {
		t.Fatalf("to choose from: %+v", plan.Issues)
	}
	for _, bad := range [][]string{{"004-name"}, {"009-gone"}, {"003-sort"}} {
		if _, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, Issues: bad}); err == nil {
			t.Errorf("a run of %v started", bad)
		}
	}
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, Issues: []string{"003-sort", "002-search", "002-search"}})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || run.Reason != "Every issue you chose is done." || stepStates(run) != "002-search qa, 003-sort qa" {
		t.Errorf("run %s: %s, %s", run.State, stepStates(run), run.Reason)
	}
}

// WFL-005: an issue chosen whose blocker was not is left, and the run says so.
func TestRunSaysWhichChosenIssuesWait(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := afkEngine(t)
	writeIssue(t, root, "003-sort", "title: Sort drafts\nstatus: open\ntype: afk\nblockedBy: [002-search]")
	independent(t, root, "", "")
	run, err := e.StartAFK(ctx, AFKStart{ProjectRoot: root, Allow: afkAllow, Issues: []string{"001-store", "003-sort"}})
	if err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, e, run.ID)
	if run.State != config.RunFinished || run.Reason != "None of the issues you chose is ready: 1 waits on another." || stepStates(run) != "001-store qa" {
		t.Errorf("run %s: %s, %s", run.State, stepStates(run), run.Reason)
	}
}
