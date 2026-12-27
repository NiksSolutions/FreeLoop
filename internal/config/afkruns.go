package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// AFKRunsFile holds the workflows' AFK runs (WFL-005). The app writes each run's
// state into it, so, like the queue, it is apart from the files the app watches.
const AFKRunsFile = "afkruns.json"

// AFK run states.
const (
	RunRunning  = "running"
	RunPaused   = "paused"
	RunFinished = "finished"
	RunStopped  = "stopped"
)

// AFK step states: an issue being worked on, being reviewed, reviewed and waiting to
// be brought into the run's branch, being merged into it by a merge session (both
// in a run of several issues at once, WFL-007), waiting for the user's QA, QA'd, or
// one the run stopped at; and one the user sent back after their QA, which the run does
// again, and one it took up again in a later step, or that is open in the project's
// backlog again (WFL-016).
const (
	StepWorking   = "working"
	StepReviewing = "reviewing"
	StepToMerge   = "to_merge"
	StepMerging   = "merging"
	StepQA        = "qa"
	StepQADone    = "qa_done"
	StepFailed    = "failed"
	StepSentBack  = "sent_back"
	StepReopened  = "reopened"
)

// MergeFastForward says an issue's branch reached the run's branch by a fast-forward,
// which the engine does by itself (WFL-007).
const MergeFastForward = "fast-forward"

// MergeSession says a merge session merged an issue's branch into the run's branch.
const MergeSession = "session"

// AFKRun is one run of a workflow's unattended issues in a project: one fresh
// session per issue, one at a time, in one worktree of its own (OQ-040), or, with
// AtOnce above 1, several at a time, each in a worktree of its own branched from the
// run's branch and brought into it when reviewed (WFL-007).
type AFKRun struct {
	ID          string `json:"id"`
	WorkflowID  string `json:"workflowId"`
	ProjectID   string `json:"projectId"`
	ProjectRoot string `json:"projectRoot"`
	Backlog     string `json:"backlog"`
	// The sessions' profile, the review's, their environment and mode.
	ProfileID       string `json:"profileId"`
	ReviewProfileID string `json:"reviewProfileId"`
	// The models the issues' and the reviews' sessions switch to, as their model
	// option's ID and value; empty keeps each profile's own.
	ModelOption       string `json:"modelOption,omitempty"`
	Model             string `json:"model,omitempty"`
	ReviewModelOption string `json:"reviewModelOption,omitempty"`
	ReviewModel       string `json:"reviewModel,omitempty"`
	// ModelLabel and ReviewModelLabel name those models for a person (WFL-014).
	ModelLabel       string `json:"modelLabel,omitempty"`
	ReviewModelLabel string `json:"reviewModelLabel,omitempty"`
	// The efforts they switch to, likewise, when their model takes one (WFL-012).
	EffortOption       string `json:"effortOption,omitempty"`
	Effort             string `json:"effort,omitempty"`
	ReviewEffortOption string `json:"reviewEffortOption,omitempty"`
	ReviewEffort       string `json:"reviewEffort,omitempty"`
	EnvironmentID      string `json:"environmentId"`
	Mode               string `json:"mode"`
	// Allow are the shell rule patterns the user allowed for the run's sessions
	// when starting it; they become each session's own rules.
	Allow     []string `json:"allow"`
	MaxIssues int      `json:"maxIssues"`
	// Issues are those the user chose for the run; empty for every AFK issue, also one
	// that is ready only later.
	Issues []string `json:"issues,omitempty"`
	// AtOnce is how many issues the run works on at once; 0 and 1 are one at a time.
	AtOnce int    `json:"atOnce,omitempty"`
	State  string `json:"state"`
	// Reason says why it finished or stopped.
	Reason string `json:"reason,omitempty"`
	// Winding says why a run of several issues at once is winding down: after a
	// failure it starts nothing new, lets the issues in flight finish, be reviewed
	// and merged, and then stops with this reason (WFL-007).
	Winding string `json:"winding,omitempty"`
	// SentBackOnly says the run had ended and goes on for the issues the user sent back
	// alone (WFL-016).
	SentBackOnly bool `json:"sentBackOnly,omitempty"`
	// Anchor is the run's first session, whose worktree and branch the others share;
	// for a run of several issues at once, a session of the run's own, made before
	// any issue, whose worktree and branch the issues' branches are brought into.
	Anchor   string    `json:"anchor,omitempty"`
	Worktree string    `json:"worktree,omitempty"`
	Branch   string    `json:"branch,omitempty"`
	Steps    []AFKStep `json:"steps"`
	// Started says how: from the Board, the palette, /afk or a schedule.
	StartedBy string `json:"startedBy,omitempty"`
	// PlanningSession is the session the run was started from, whose cost up to the
	// start is the run's planning (WFL-015).
	PlanningSession string `json:"planningSession,omitempty"`
	// PlanningUsage is what the planning session had spent when the run began, from the
	// usage per day; empty when nothing. Nil for a run recorded before it was kept
	// (1.0.2), or whose planning could not be read then: an older build ignores it.
	PlanningUsage []DayUsage `json:"planningUsage,omitzero"`
	StartedAt     time.Time  `json:"startedAt"`
	EndedAt       time.Time  `json:"endedAt,omitzero"`
	// Approved is the app's mark over what the run's sessions may do without asking
	// (Allow and an accept_edits Mode), made when the app started it.
	Approved string `json:"approved,omitempty"`
}

// DayUsage is what one model used in a session on one day (YYYY-MM-DD, local time), as
// the usage per day counts it (PRV-008).
type DayUsage struct {
	Day        string `json:"day"`
	ProviderID string `json:"providerId,omitempty"`
	Model      string `json:"model"`
	Input      int64  `json:"input,omitempty"`
	Output     int64  `json:"output,omitempty"`
	CacheRead  int64  `json:"cacheRead,omitempty"`
	CacheWrite int64  `json:"cacheWrite,omitempty"`
	// CacheWrite1h is the part of CacheWrite that lasts an hour.
	CacheWrite1h int64 `json:"cacheWrite1h,omitempty"`
	Calls        int64 `json:"calls,omitempty"`
	// Unreported counts turns an external agent reported no tokens for.
	Unreported int64 `json:"unreported,omitempty"`
}

// AFKStep is one issue of a run.
type AFKStep struct {
	Issue     string `json:"issue"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	TaskID    string `json:"taskId"`
	SessionID string `json:"sessionId,omitempty"`
	ReviewID  string `json:"reviewId,omitempty"`
	State     string `json:"state"`
	// Starting says the step is recorded and the session it names (the issue's for a
	// working step, the review's for a reviewing one, the merge's task for a merging
	// one) may not exist yet: it is saved
	// before the session is made, so a tick that finds it looks for that session
	// first, and a crash cannot make a second one (WFL-005).
	Starting bool   `json:"starting,omitempty"`
	Note     string `json:"note,omitempty"`
	// Waiting says why its session, or its review's or merge's, has not started yet or
	// does not go on: the queue's reason, such as an agent's limit, while the task waits.
	Waiting string `json:"waiting,omitempty"`
	Commit  string `json:"commit,omitempty"`
	// Branch and Worktree are the issue's own, in a run of several issues at once,
	// and Merge says how the branch reached the run's branch.
	Branch   string `json:"branch,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	Merge    string `json:"merge,omitempty"`
	// MergeTask and MergeID are the queue's task for the issue's merge session and
	// that session, when the branch could not be fast-forwarded.
	MergeTask string `json:"mergeTask,omitempty"`
	MergeID   string `json:"mergeId,omitempty"`
	// MergeRetried says a second merge session was started for the issue, since the
	// first was cut off before the merge counted: the app stopped under it, say. There
	// is no third. MergeBefore is that first one, whose spend is the issue's too.
	MergeRetried bool   `json:"mergeRetried,omitempty"`
	MergeBefore  string `json:"mergeBefore,omitempty"`
	// Archived says the issue's session was archived once its branch was in the
	// run's branch, which removes its worktree and keeps its branch.
	Archived bool `json:"archived,omitempty"`
	// SentBack is what the user wrote when they sent the issue back (WFL-016), and Again
	// how often it had been sent back before this step: 0 the first time.
	SentBack  string    `json:"sentBack,omitempty"`
	Again     int       `json:"again,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
}

// Active reports a run that may still start or follow a session.
func (r AFKRun) Active() bool { return r.State == RunRunning || r.State == RunPaused }

// Parallel reports a run that works on several issues at once.
func (r AFKRun) Parallel() bool { return r.AtOnce > 1 }

// Reviewed is the state of a step whose review is over: waiting for the user's QA,
// or, in a run of several issues at once, to be brought into the run's branch first.
func (r AFKRun) Reviewed() string {
	if r.Parallel() {
		return StepToMerge
	}
	return StepQA
}

// Merges are the issue's merge sessions: the one cut off, if one was, then the one
// that merged it or is merging it.
func (s AFKStep) Merges() []string {
	var out []string
	for _, sid := range []string{s.MergeBefore, s.MergeID} {
		if sid != "" {
			out = append(out, sid)
		}
	}
	return out
}

// Label names the step's issue in the titles of its sessions, told apart from an earlier
// step for the same issue.
func (s AFKStep) Label() string {
	if s.Again == 0 {
		return s.Issue
	}
	return fmt.Sprintf("%s (%d)", s.Issue, s.Again+1)
}

// InProgress reports a step the run is not finished with.
func (s AFKStep) InProgress() bool {
	return s.State == StepWorking || s.State == StepReviewing || s.State == StepToMerge || s.State == StepMerging
}

// WaitsToGoOn names the session of a step that had begun and waits to go on, as at a limit
// of its agent's account: "session", "review" or "merge"; "" when none does.
func (s AFKStep) WaitsToGoOn() string {
	switch {
	case s.Waiting == "":
	case s.State == StepWorking && s.SessionID != "":
		return "session"
	case s.State == StepReviewing:
		return "review"
	case s.State == StepMerging && s.MergeID != "":
		return "merge"
	}
	return ""
}

// InProgress counts the steps the run is not finished with.
func (r AFKRun) InProgress() int {
	n := 0
	for _, s := range r.Steps {
		if s.InProgress() {
			n++
		}
	}
	return n
}

// Taken counts the issues the run has started on: one done again counts once.
func (r AFKRun) Taken() int {
	n := 0
	for _, s := range r.Steps {
		if s.Again == 0 {
			n++
		}
	}
	return n
}

// Chose reports whether the run may do an issue: one the user chose, or any.
func (r AFKRun) Chose(issue string) bool {
	return len(r.Issues) == 0 || slices.Contains(r.Issues, issue)
}

// Latest is the run's last step for an issue, in progress or not; nil when it has none.
func (r *AFKRun) Latest(issue string) *AFKStep {
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if r.Steps[i].Issue == issue {
			return &r.Steps[i]
		}
	}
	return nil
}

// SentBack is the first step the user sent back and the run has not taken up again; nil
// when there is none.
func (r *AFKRun) SentBack() *AFKStep {
	for i := range r.Steps {
		if r.Steps[i].State == StepSentBack {
			return &r.Steps[i]
		}
	}
	return nil
}

// Drop takes a step whose session was never made out of the run. One for an issue sent
// back leaves that issue sent back, as it was.
func (r *AFKRun) Drop(step AFKStep) {
	r.Steps = slices.DeleteFunc(r.Steps, func(s AFKStep) bool {
		return s.Issue == step.Issue && s.Again == step.Again && s.State == StepWorking && s.SessionID == ""
	})
	for i := range r.Steps {
		if s := &r.Steps[i]; step.Again > 0 && s.Issue == step.Issue && s.Again == step.Again-1 && s.State == StepReopened {
			s.State = StepSentBack
		}
	}
}

// Step is the step in progress for an issue; nil when there is none.
func (r *AFKRun) Step(issue string) *AFKStep {
	for i := range r.Steps {
		if r.Steps[i].Issue == issue && r.Steps[i].InProgress() {
			return &r.Steps[i]
		}
	}
	return nil
}

// Current is the step in progress, working or being reviewed; nil when none is.
func (r *AFKRun) Current() *AFKStep {
	if n := len(r.Steps); n > 0 && (r.Steps[n-1].State == StepWorking || r.Steps[n-1].State == StepReviewing) {
		return &r.Steps[n-1]
	}
	return nil
}

// AFKRuns are every run, oldest first.
type AFKRuns struct {
	Runs []AFKRun `json:"runs"`
}

// Active reports whether the run with id is there and going on.
func (r AFKRuns) Active(id string) bool {
	return slices.ContainsFunc(r.Runs, func(run AFKRun) bool { return run.ID == id && run.Active() })
}

// Paused reports whether the run with id is paused.
func (r AFKRuns) Paused(id string) bool {
	return slices.ContainsFunc(r.Runs, func(run AFKRun) bool { return run.ID == id && run.State == RunPaused })
}

// LoadAFKRuns returns the runs; none when the file is missing.
func LoadAFKRuns(dir string) (AFKRuns, error) {
	b, err := os.ReadFile(filepath.Join(dir, AFKRunsFile))
	if errors.Is(err, os.ErrNotExist) {
		return AFKRuns{Runs: []AFKRun{}}, nil
	}
	if err != nil {
		return AFKRuns{}, err
	}
	var r AFKRuns
	if err := json.Unmarshal(b, &r); err != nil {
		return AFKRuns{}, fmt.Errorf("%s: %w", AFKRunsFile, err)
	}
	if r.Runs == nil {
		r.Runs = []AFKRun{}
	}
	return r, nil
}

// SaveAFKRuns replaces the runs file.
func SaveAFKRuns(dir string, r AFKRuns) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, AFKRunsFile), b)
}
