package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/backlog"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// The AFK run (WFL-005, WFL-006): a workflow's unattended issues done one at a time,
// each by a fresh session queued through SES-025, so the queue's limit, provider
// slots, account limits and budgets hold. The sessions share one worktree of the run
// (OQ-040). Nothing is approved for them but the commands the user allowed when
// starting it, as each session's own rules (SEC-003); every other request waits in
// the attention view. An issue is done when its file says so in the worktree, for
// every agent alike (HRN-001). Then the run commits what is left, has the review
// profile review it, and lists it as ready for the user's QA. A run of several issues
// at once (WFL-007) is in afkparallel.go.

// AFKTag marks the sessions an AFK run starts.
const AFKTag = "afk"

// runs loads the runs.
func (e *Engine) runs() (config.AFKRuns, error) {
	e.afkMu.Lock()
	defer e.afkMu.Unlock()
	return config.LoadAFKRuns(e.dataDir)
}

// saveRuns writes the runs; the caller holds afkMu.
func (e *Engine) saveRuns(all config.AFKRuns) error {
	if e.afkSave != nil {
		return e.afkSave(e.dataDir, all)
	}
	return config.SaveAFKRuns(e.dataDir, all)
}

// changeRun loads the runs, lets fn change the one with id and saves them.
func (e *Engine) changeRun(id string, fn func(r *config.AFKRun) error) (config.AFKRun, error) {
	e.afkMu.Lock()
	defer e.afkMu.Unlock()
	all, err := config.LoadAFKRuns(e.dataDir)
	if err != nil {
		return config.AFKRun{}, err
	}
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == id })
	if i < 0 {
		return config.AFKRun{}, errors.New("no such run")
	}
	if err := fn(&all.Runs[i]); err != nil {
		return all.Runs[i], err
	}
	// A step that is over waits for nothing.
	for j := range all.Runs[i].Steps {
		if s := &all.Runs[i].Steps[j]; !s.InProgress() {
			s.Waiting = ""
		}
	}
	if err := e.saveRuns(all); err != nil {
		return all.Runs[i], err
	}
	return all.Runs[i], nil
}

// ProjectRun is the AFK run going on in the project at root, else its latest; nil for
// none, and in a project that is not trusted.
func (e *Engine) ProjectRun(ctx context.Context, root string) (*config.AFKRun, error) {
	project, err := e.store.ProjectByRoot(ctx, environment.Canonical(root))
	if err != nil || !project.Trusted {
		return nil, err
	}
	return e.lastRun(project.ID), nil
}

// lastRun is a project's run going on, else its latest.
func (e *Engine) lastRun(projectID string) *config.AFKRun {
	all, err := e.runs()
	if err != nil {
		return nil
	}
	var last *config.AFKRun
	for i := range all.Runs {
		r := &all.Runs[i]
		if r.ProjectID != projectID {
			continue
		}
		if r.Active() {
			return r
		}
		last = r
	}
	return last
}

// AFKCommand is a command an AFK run will want, and what the policy says of it now.
type AFKCommand struct {
	// Command is a shell rule pattern, as "git commit *".
	Command string `json:"command"`
	// From is "workflow", "merge", "project" or "project-more": the workflow names it,
	// a merge session of a run of several issues at once wants it (WFL-007), the
	// project's files suggest it as its tests or checks, or as another check
	// target, which is offered but not ticked.
	From string `json:"from"`
	// Outcome is allowed, ask or denied, for a session of the run as it would start.
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// AFKPlan is what starting a run would do, for the user to look at first.
type AFKPlan struct {
	ProjectRoot string `json:"projectRoot"`
	ProjectName string `json:"projectName"`
	WorkflowID  string `json:"workflowId"`
	// Next is the issue it would do first; Ready counts the AFK issues ready now,
	// Waiting those blocked, and Human the open issues for a person.
	Next    *backlog.Item `json:"next"`
	Ready   int           `json:"ready"`
	Waiting int           `json:"waiting"`
	Human   int           `json:"human"`
	// Issues are the open AFK issues, ready or not, for the user to choose from.
	Issues []PlanIssue `json:"issues"`
	// Problem says why it cannot start; empty when it can.
	Problem         string `json:"problem"`
	ProfileID       string `json:"profileId"`
	ReviewProfileID string `json:"reviewProfileId"`
	ReviewOff       bool   `json:"reviewOff"`
	EnvironmentID   string `json:"environmentId"`
	EnvironmentNote string `json:"environmentNote"`
	// Outside says, by harness, why its agent would run outside the sandbox of the run's
	// environment (ENV-012).
	Outside   map[string]string `json:"outside"`
	Mode      string            `json:"mode"`
	MaxIssues int               `json:"maxIssues"`
	// AtOnce is how many issues a run works on at once unless told otherwise: the
	// workflow's number (AtOnceWorkflow, 1 unless its file says more), brought down
	// to AtOnceMax, the most a run can be told: the queue's limit (WFL-007).
	AtOnce         int          `json:"atOnce"`
	AtOnceMax      int          `json:"atOnceMax"`
	AtOnceWorkflow int          `json:"atOnceWorkflow"`
	Commands       []AFKCommand `json:"commands"`
	// QueuePaused says the queue is paused, so the run's issues wait until it is
	// resumed (SES-025).
	QueuePaused bool `json:"queuePaused"`
	// LetSleep says the computer may go to sleep while the run works (OQ-071).
	LetSleep bool `json:"letSleep"`
	// Held says why the run's first issue would wait now, such as its agent's
	// limit (SES-025); empty when it would start.
	Held string `json:"held"`
	// Unmerged is the branch of the project's last run when it is not merged into the
	// branch the project's checkout is on; Problem then says to merge it first (OQ-040).
	Unmerged string `json:"unmerged"`
	// ModelSet is the workflow's model set, which the dialog starts from, with why
	// a row's model cannot be had, by row (WFL-014).
	ModelSet            *config.ModelSet  `json:"modelSet"`
	ModelSetUnavailable map[string]string `json:"modelSetUnavailable"`
	// Check is the project's check, which decides with an issue's file whether it is done
	// (HRN-024); CheckOffers are the project's commands to choose one from while it has
	// none, and CheckWaits says that Problem is its own check waiting for approval.
	Check       ProjectCheckInfo `json:"check"`
	CheckOffers []string         `json:"checkOffers"`
	CheckWaits  bool             `json:"checkWaits"`
}

// PlanIssue is an open AFK issue a run could do.
type PlanIssue struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Ready bool   `json:"ready"`
	// WaitsOn are the issues to be done first.
	WaitsOn []string `json:"waitsOn"`
}

// projectChecks are the commands a project's files suggest for its tests and type
// checks, as rule patterns. Only files at its top are read.
func projectChecks(env environment.Environment) []string {
	read := func(p string) string {
		b, err := env.FS().ReadFile(p)
		if err != nil || len(b) > 1<<20 {
			return ""
		}
		return string(b)
	}
	has := func(p string) bool { _, err := env.FS().Stat(p); return err == nil }
	var out []string
	if mk := read("Makefile"); mk != "" {
		for _, target := range []string{"test", "check", "lint", "typecheck"} {
			if strings.HasPrefix(mk, target+":") || strings.Contains(mk, "\n"+target+":") {
				out = append(out, "make "+target)
			}
		}
	}
	if pkg := read("package.json"); pkg != "" {
		var p struct {
			Scripts map[string]string `json:"scripts"`
		}
		json.Unmarshal([]byte(pkg), &p)
		pm := "npm"
		switch {
		case has("pnpm-lock.yaml"):
			pm = "pnpm"
		case has("yarn.lock"):
			pm = "yarn"
		}
		for _, s := range []string{"test", "typecheck", "lint", "check"} {
			if p.Scripts[s] == "" {
				continue
			}
			if s == "test" && pm != "yarn" {
				out = append(out, pm+" test")
			} else if pm == "yarn" {
				out = append(out, "yarn "+s)
			} else {
				out = append(out, pm+" run "+s)
			}
		}
	}
	if has("go.mod") {
		out = append(out, "go test *", "go vet *", "go build *")
	}
	if has("Cargo.toml") {
		out = append(out, "cargo test *", "cargo check *")
	}
	if has("pyproject.toml") || has("pytest.ini") || has("setup.cfg") {
		out = append(out, "pytest *")
	}
	return out
}

// extraCommand checks a command the user typed in for a run to allow: one line, and
// never everything at once.
func extraCommand(c string) (string, error) {
	c = strings.Join(strings.Fields(c), " ")
	switch {
	case c == "":
		return "", errors.New("an empty command cannot be allowed")
	case strings.HasPrefix(c, "*"):
		return "", fmt.Errorf("%q would allow any command; name the program it starts with", c)
	case strings.ContainsAny(c, "\n\r"):
		return "", errors.New("a command to allow is one line")
	}
	return c, nil
}

// moreTargets are Makefile targets named after a check, such as check-app or
// test-keychain: offered for a run to allow, not ticked, since what they touch is
// not known.
var moreTargets = regexp.MustCompile(`(?m)^((?:test|check|lint|typecheck)-[A-Za-z0-9_-]+):`)

// projectMoreChecks are the project's other check targets, as rule patterns.
func projectMoreChecks(env environment.Environment) []string {
	b, err := env.FS().ReadFile("Makefile")
	if err != nil || len(b) > 1<<20 {
		return nil
	}
	var out []string
	for _, m := range moreTargets.FindAllStringSubmatch(string(b), -1) {
		if c := "make " + m[1]; !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// checkOffers are the commands of a project's files a run's dialog offers as the project's
// check: those it offers to allow, as commands that run rather than as patterns.
func checkOffers(env environment.Environment) []string {
	out := []string{}
	for _, pattern := range projectChecks(env) {
		c := example(pattern)
		if strings.HasPrefix(c, "go ") {
			c += " ./..."
		}
		out = append(out, c)
	}
	return out
}

// example is a command a rule pattern matches: "git commit *" matches "git commit".
func example(pattern string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(pattern), "*"))
}

// afkEnvironment is where a run's sessions go: the sandboxed environment when the
// workflow asks for it and the project's sessions run locally, else the project's. outside
// says, by harness, why an agent stays outside the sandbox there. Nobody is there to sign one
// in, or to see that a project's tools are missing in the sandbox's container, so where only
// the workflow asks for a sandbox an agent gets that container once it has worked in one in
// this project (ENV-012). In a project whose sessions are sandboxed no agent leaves it.
func (e *Engine) afkEnvironment(ctx context.Context, project session.Project, w config.Workflow) (envID, note string, outside map[string]string) {
	outside = map[string]string{}
	envID = e.projectEnvironment(project)
	const sandboxed = "Sandboxed: commands write only in the run's worktree, and reach only the hosts the sandbox lets them."
	if env, err := e.environment(envID); err == nil && env.SandboxOn() {
		return envID, sandboxed, outside
	}
	if !w.AFK.Sandbox {
		return envID, "Not sandboxed: the workflow does not ask for it.", outside
	}
	if envID != DefaultEnvironmentID {
		return envID, "Not sandboxed: the project's sessions run in " + envID + ".", outside
	}
	env, err := e.usableEnvironment(SandboxedEnvironmentID)
	if err == nil && !env.SandboxOn() {
		err = errors.New("it is switched off in the settings of the environment " + env.Name + ".")
	}
	if err != nil {
		return envID, "Not sandboxed: " + err.Error(), outside
	}
	worked := e.workedInBox(ctx, project.ID)
	for _, h := range e.ListHarnesses() {
		if !e.boxed(env, h.ID, false).Boxed {
			continue
		}
		why := "it has not worked in the sandbox in this project yet, and nobody is there to sign it in. Start a session with it in the " + env.Name + " environment once, and the next run has it in there"
		if worked[h.ID] {
			s, err := e.SandboxFor(ctx, env.ID, h.ID, project.Root)
			if err == nil && s.Missing == "" {
				continue
			}
			why = cmp.Or(s.Missing, "the sandbox could not be looked up")
		}
		name := h.Name
		if h.ID == builtin.ID {
			name = "The built-in agent"
		}
		outside[h.ID] = name + " runs its commands outside the sandbox, with your full access: " + why + "."
	}
	return SandboxedEnvironmentID, sandboxed, outside
}

// workedInBox are the harnesses whose agents have ended a turn by themselves in the sandbox's
// container in the project: they are signed in there, and the container starts.
func (e *Engine) workedInBox(ctx context.Context, projectID string) map[string]bool {
	worked, looked := map[string]bool{}, map[string]int{}
	list, _ := e.store.ListSessions(ctx)
	for _, ses := range list {
		h := ses.HarnessID
		if ses.ProjectID != projectID || worked[h] || looked[h] == 10 {
			continue
		}
		if cfg, err := e.environmentOf(ses); err != nil || !cfg.Boxed {
			continue
		}
		looked[h]++
		e.store.ScanBack(ctx, ses.ID, func(ev event.Event) bool {
			var d event.TurnEndedData
			worked[h] = ev.Type == event.TurnEnded && json.Unmarshal(ev.Data, &d) == nil && d.StopReason == string(harness.StopEndTurn)
			return worked[h]
		})
	}
	return worked
}

// PrepareAFK says what a run of the project's backlog would do, without starting it.
func (e *Engine) PrepareAFK(ctx context.Context, root, workflowID string) (AFKPlan, error) {
	project, err := e.projectAt(ctx, root)
	if err != nil {
		return AFKPlan{}, err
	}
	w, err := e.backlogWorkflow(project, workflowID)
	if err != nil {
		return AFKPlan{}, err
	}
	plan := AFKPlan{ProjectRoot: project.Root, ProjectName: project.Name, WorkflowID: w.ID, Mode: w.AFKMode(), MaxIssues: w.IssueCap(), Commands: []AFKCommand{}, Issues: []PlanIssue{}, ReviewOff: w.Review.Off,
		AtOnce: 1, AtOnceMax: config.DefaultQueueLimit, AtOnceWorkflow: w.IssuesAtOnce(), CheckOffers: []string{}}
	if !slices.ContainsFunc(w.Stages, func(s config.WorkflowStage) bool { return s.StageKind() == config.StageAFK }) {
		plan.Problem = w.Name + " has no AFK stage."
		return plan, nil
	}
	if set, ok := e.workflowModelSet(w.ID); ok {
		plan.ModelSet, plan.ModelSetUnavailable = &set, map[string]string{}
		for name, row := range set.Rows() {
			if why := e.modelUnavailable(row); why != "" {
				plan.ModelSetUnavailable[name] = why
			}
		}
	}
	plan.ProfileID = e.afkProfile(project, w.AFK.Profile)
	plan.ReviewProfileID = e.afkProfile(project, cmp.Or(w.Review.Profile, plan.ProfileID))
	plan.EnvironmentID, plan.EnvironmentNote, plan.Outside = e.afkEnvironment(ctx, project, w)
	if q, err := e.Queue(); err == nil {
		plan.QueuePaused, plan.AtOnceMax = q.Paused, q.RunLimit()
	}
	plan.AtOnce = min(plan.AtOnceWorkflow, plan.AtOnceMax)
	plan.LetSleep = e.Config().AFK.LetSleep
	plan.Held = e.limitNote(ctx, project.Root, plan.ProfileID)
	if r := e.lastRun(project.ID); r != nil && r.Active() {
		plan.Problem = "A run is going on in this project; pause or stop it first."
	}
	info, err := e.projectBacklog(ctx, project, project.Root, w)
	if err != nil {
		plan.Problem = cmp.Or(plan.Problem, err.Error())
		return plan, nil
	}
	for _, it := range info.Issues {
		switch {
		case it.State == backlog.Done:
		case it.Type != backlog.TypeAFK || it.Problem != "":
			plan.Human++
		default:
			plan.Issues = append(plan.Issues, PlanIssue{ID: it.ID, Title: it.Title, Ready: it.State == backlog.Ready, WaitsOn: it.WaitsOn})
			if it.State == backlog.Ready {
				plan.Ready++
			} else {
				plan.Waiting++
			}
		}
	}
	if next, ok := backlog.NextAFK(info.Issues, nil); ok {
		plan.Next = &next
	}
	unmerged := ""
	if plan.Problem == "" && !info.Uncommitted {
		unmerged = e.unmergedRun(ctx, project)
	}
	switch {
	case plan.Problem != "":
	case info.Uncommitted:
		plan.Problem = fmt.Sprintf("Commit %s first: the run works on a branch from the last commit, and would not see what is not committed.", w.BacklogDir())
	case unmerged != "":
		plan.Unmerged = unmerged
		plan.Problem = fmt.Sprintf("Merge %s first, after your QA, or delete it: a new run starts from your checkout, where the last run's issues are still open, and would do them again.", unmerged)
	case plan.Next == nil:
		plan.Problem = "No AFK issue is ready: each is done, blocked, or for a person."
	}
	if plan.Check, err = e.ProjectCheck(ctx, project.ID); err != nil {
		return plan, err
	}
	if why := plan.Check.held(project.Root); why != "" && plan.Problem == "" {
		// Every issue would fail for it once its session has done the work (checkHolds).
		plan.Problem, plan.CheckWaits = strings.ToUpper(why[:1])+why[1:]+".", plan.Check.RepoWaiting
	}
	env, err := e.localEnv(project.Root, nil)
	if err != nil {
		return plan, nil
	}
	if plan.Check.Effective.Empty() && plan.Problem == "" {
		plan.CheckOffers = checkOffers(env)
	}
	seen := map[string]bool{}
	add := func(c, from string) {
		if seen[c] {
			return
		}
		seen[c] = true
		cmd := AFKCommand{Command: c, From: from}
		check, err := e.CheckPolicy(ctx, PolicyQuery{ProjectRoot: project.Root, ProfileID: plan.ProfileID, EnvironmentID: plan.EnvironmentID, outside: slices.Collect(maps.Keys(plan.Outside)), Mode: plan.Mode, Tool: "shell", Command: example(c)})
		if err == nil {
			cmd.Outcome, cmd.Reason = check.Outcome, check.Reason
		}
		plan.Commands = append(plan.Commands, cmd)
	}
	for _, c := range w.AFK.Commands {
		add(c, "workflow")
	}
	// What a merge session wants, for a run of several issues at once (WFL-007).
	add(config.MergeCommand, "merge")
	for _, c := range projectChecks(env) {
		add(c, "project")
	}
	for _, c := range projectMoreChecks(env) {
		add(c, "project-more")
	}
	return plan, nil
}

// unmergedRun is the branch of the project's last run that has one, when the branch
// is still there and not merged into the branch the project's checkout is on: a new
// run's worktree starts from that checkout, where the last run's issues are still
// open, so it would do them again (OQ-040: the user merges after QA). Empty when
// git cannot say.
func (e *Engine) unmergedRun(ctx context.Context, project session.Project) string {
	all, err := e.runs()
	if err != nil {
		return ""
	}
	branch := ""
	for _, r := range all.Runs {
		if r.ProjectID == project.ID && r.Branch != "" {
			branch = r.Branch
		}
	}
	if branch == "" {
		return ""
	}
	env, err := e.projectGit(ctx, project)
	if err != nil {
		return ""
	}
	if branchUnmerged(ctx, env, branch) {
		return branch
	}
	return ""
}

// branchUnmerged reports a branch that is there and not in what env has checked out.
func branchUnmerged(ctx context.Context, env environment.Environment, branch string) bool {
	if branch == "" {
		return false
	}
	// By its full name, so a branch named like an option or a tag is still this one.
	ref := "refs/heads/" + branch
	// 1 is "not in it"; a branch that is gone is another code.
	_, code, ok := gitCode(ctx, env, "merge-base", "--is-ancestor", ref, "HEAD")
	return ok && code == 1
}

// afkProfile is the profile a run's sessions use: id when it exists, else the
// project's default, else the app's.
func (e *Engine) afkProfile(project session.Project, id string) string {
	if id != "" {
		if _, err := e.profileFor(project, id); err == nil {
			return id
		}
	}
	return cmp.Or(project.DefaultProfileID, e.Config().Defaults.ProfileID, config.DefaultProfileID)
}

// AFKStart starts a run.
type AFKStart struct {
	ProjectRoot     string `json:"projectRoot"`
	WorkflowID      string `json:"workflowId"`
	ProfileID       string `json:"profileId"`
	ReviewProfileID string `json:"reviewProfileId"`
	// Allow are commands of the plan the user allows for the run's sessions.
	Allow []string `json:"allow"`
	// Extra are commands the user typed in to allow as well, such as a check the
	// plan did not find (WFL-009).
	Extra []string `json:"extra"`
	// Model and ReviewModel are values of ProfileModels' choices for the two
	// profiles; empty keeps each profile's own model (WFL-010).
	Model       string `json:"model"`
	ReviewModel string `json:"reviewModel"`
	// Effort and ReviewEffort are levels ModelEfforts offers for those models; empty
	// keeps each profile's (WFL-012).
	Effort       string `json:"effort"`
	ReviewEffort string `json:"reviewEffort"`
	// AtOnce is how many issues to work on at once, from 1 to the queue's limit; 0
	// takes the plan's (WFL-007).
	AtOnce int `json:"atOnce"`
	// Issues are the issues of the plan the run is to do; empty for all of them.
	Issues []string `json:"issues"`
	// FromSession is the session it was started from, where it was planned (WFL-015).
	FromSession string `json:"fromSession"`
	// Check is the one of the plan's CheckOffers the user chose, which becomes the
	// project's check in the app (HRN-024); empty leaves the project as it is.
	Check string `json:"check"`
}

// StartAFK starts a run of a project's backlog: its first issue is queued at once.
func (e *Engine) StartAFK(ctx context.Context, req AFKStart) (config.AFKRun, error) {
	plan, err := e.PrepareAFK(ctx, req.ProjectRoot, req.WorkflowID)
	if err != nil {
		return config.AFKRun{}, err
	}
	if plan.Problem != "" {
		return config.AFKRun{}, errors.New(plan.Problem)
	}
	project, err := e.store.ProjectByRoot(ctx, environment.Canonical(plan.ProjectRoot))
	if err != nil {
		return config.AFKRun{}, err
	}
	chosen, err := chooseIssues(plan, req.Issues)
	if err != nil {
		return config.AFKRun{}, err
	}
	// Only what the plan offered can be allowed up front: it is what the user saw.
	for _, c := range req.Allow {
		if !slices.ContainsFunc(plan.Commands, func(x AFKCommand) bool { return x.Command == c }) {
			return config.AFKRun{}, fmt.Errorf("%q is not among the commands the run offered to allow", c)
		}
	}
	allow := slices.Clone(req.Allow)
	for _, c := range req.Extra {
		c, err := extraCommand(c)
		if err != nil {
			return config.AFKRun{}, err
		}
		if !slices.Contains(allow, c) {
			allow = append(allow, c)
		}
	}
	if req.Check != "" && !slices.Contains(plan.CheckOffers, req.Check) {
		return config.AFKRun{}, fmt.Errorf("%q is not among the commands the run offered as the project's check", req.Check)
	}
	w0, _ := e.findWorkflow(plan.WorkflowID)
	atOnce := plan.AtOnce
	if req.AtOnce != 0 {
		atOnce = req.AtOnce
	}
	if atOnce < 1 || atOnce > plan.AtOnceMax {
		return config.AFKRun{}, fmt.Errorf("a run works on 1 to %d issues at once, the queue's limit, not %d", plan.AtOnceMax, atOnce)
	}
	// A run of one issue at a time merges nothing, so nothing is allowed for it.
	if atOnce == 1 && !slices.Contains(w0.AFK.Commands, config.MergeCommand) {
		allow = slices.DeleteFunc(allow, func(c string) bool { return c == config.MergeCommand })
	}
	prof := plan.ProfileID
	if req.ProfileID != "" {
		if _, err := e.profileFor(project, req.ProfileID); err != nil {
			return config.AFKRun{}, err
		}
		prof = req.ProfileID
	}
	review := plan.ReviewProfileID
	if req.ReviewProfileID != "" {
		if _, err := e.profileFor(project, req.ReviewProfileID); err != nil {
			return config.AFKRun{}, err
		}
		review = req.ReviewProfileID
	}
	// A model is one the profile's sessions can be switched to, as offered; its label
	// names it, and its provider, for the Board.
	pick := func(profileID, value string) (string, string, error) {
		if value == "" {
			return "", "", nil
		}
		m, err := e.ProfileModels(ctx, project.Root, profileID)
		if err != nil {
			return "", "", err
		}
		if !m.offers(value) {
			return "", "", fmt.Errorf("%s is not among the models offered for that profile", modelName(value))
		}
		return m.OptionID, m.label(value), nil
	}
	modelOption, modelLabel, err := pick(prof, req.Model)
	if err != nil {
		return config.AFKRun{}, err
	}
	reviewOption, _, err := pick(review, req.ReviewModel)
	if err != nil {
		return config.AFKRun{}, err
	}
	effortOption, effort, err := e.runEffort(ctx, project.Root, prof, req.Model, req.Effort)
	if err != nil {
		return config.AFKRun{}, err
	}
	reviewEffortOption, reviewEffort, err := e.runEffort(ctx, project.Root, review, req.ReviewModel, req.ReviewEffort)
	if err != nil {
		return config.AFKRun{}, err
	}
	// What the planning session spent before the run began, kept for its cost (WFL-015):
	// the run begins at the moment those rows hold for.
	planning := e.planningSession(ctx, req.FromSession, project.ID)
	planned, started := e.planningSoFar(ctx, planning)
	run := config.AFKRun{
		ModelOption: modelOption, Model: req.Model, ReviewModelOption: reviewOption, ReviewModel: req.ReviewModel,
		EffortOption: effortOption, Effort: effort, ReviewEffortOption: reviewEffortOption, ReviewEffort: reviewEffort,
		ModelLabel:      modelLabel,
		PlanningSession: planning,
		ID:              fmt.Sprintf("afk_%d", time.Now().UnixNano()), WorkflowID: plan.WorkflowID, ProjectID: project.ID, ProjectRoot: project.Root,
		ProfileID: prof, ReviewProfileID: review, EnvironmentID: plan.EnvironmentID, Outside: append([]string{}, slices.Sorted(maps.Keys(plan.Outside))...), Mode: plan.Mode, Allow: allow,
		MaxIssues: plan.MaxIssues, Issues: chosen, AtOnce: atOnce, State: config.RunRunning, Steps: []config.AFKStep{}, PlanningUsage: planned, StartedAt: started,
	}
	if run.Approved, err = e.grantMark(run.ProjectRoot, run.Mode, run.Allow); err != nil {
		return config.AFKRun{}, err
	}
	if req.Check != "" {
		c := plan.Check.App
		c.Command = req.Check
		if err := e.SetProjectCheck(ctx, project.ID, c); err != nil {
			return config.AFKRun{}, err
		}
	}
	e.afkMu.Lock()
	all, err := config.LoadAFKRuns(e.dataDir)
	if err == nil {
		if slices.ContainsFunc(all.Runs, func(r config.AFKRun) bool { return r.ProjectID == project.ID && r.Active() }) {
			err = errors.New("a run is going on in this project")
		} else {
			all.Runs = append(all.Runs, run)
			err = e.saveRuns(all)
		}
	}
	e.afkMu.Unlock()
	if err != nil {
		return config.AFKRun{}, err
	}
	e.KickRuns()
	return run, nil
}

// chooseIssues checks the issues chosen for a run against its plan: each one the plan
// lists, and one of them ready, or the run would end at once.
func chooseIssues(plan AFKPlan, ids []string) ([]string, error) {
	var out []string
	ready := false
	for _, id := range ids {
		i := slices.IndexFunc(plan.Issues, func(p PlanIssue) bool { return p.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("%s is not an open AFK issue of this backlog", id)
		}
		ready = ready || plan.Issues[i].Ready
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) > 0 && !ready {
		return nil, errors.New("none of the issues chosen is ready: each waits on another")
	}
	return out, nil
}

// PauseAFK pauses a run, which then starts no further issue, one it has queued already
// included, or resumes it. The issue being worked on goes on.
func (e *Engine) PauseAFK(ctx context.Context, id string, paused bool) (config.AFKRun, error) {
	r, err := e.changeRun(id, func(r *config.AFKRun) error {
		if !r.Active() {
			return errors.New("the run has ended")
		}
		r.State = config.RunRunning
		if paused {
			r.State = config.RunPaused
		}
		return nil
	})
	if err == nil && !paused {
		e.KickRuns()
	}
	return r, err
}

// StopAFK ends a run: a queued issue that has not started is taken off the queue,
// and a session already working goes on until its turn ends, unfollowed. Either way
// the issue is open again, with why, since nothing follows it any more. A run of
// several issues at once stops the turns of its sessions as well: the issues', their
// reviews' and a merge's (WFL-007). A session still being set up, or that began so
// recently that its step does not name it yet, sends no prompt or is stopped, in every
// run: once the run is saved as stopped its tasks' prompts are held (runGate), and one
// that passed before that is a turn, which is stopped here.
func (e *Engine) StopAFK(ctx context.Context, id string) (config.AFKRun, error) {
	// Not between a tick's two saves of a step: a task made after this would stay.
	e.afkStep.Lock()
	defer e.afkStep.Unlock()
	var tasks, starting, working, helped []string
	r, err := e.changeRun(id, func(r *config.AFKRun) error {
		if !r.Active() {
			return errors.New("the run has ended")
		}
		// The helpers of its sessions stop with it, in a run of one issue at a time
		// too (HRN-023): what they cost is the run's.
		for _, s := range r.Steps {
			if s.InProgress() {
				helped = append(helped, s.SessionID, s.MergeID)
			}
		}
		if r.Parallel() {
			// Its sessions' turns are stopped too: with several going on, none is left
			// to work unfollowed.
			for _, s := range r.Steps {
				if s.InProgress() {
					working = append(working, s.SessionID, s.ReviewID, s.MergeID)
				}
			}
		}
		// One step for a run of one issue at a time; each in progress otherwise.
		for i := range r.Steps {
			s := &r.Steps[i]
			if !s.InProgress() {
				continue
			}
			note := "the run was stopped before it started"
			switch {
			case s.State == config.StepToMerge:
				note = "the run was stopped before it was brought into the run's branch"
			case s.State == config.StepMerging:
				note = "the run was stopped during its merge"
				switch {
				case s.MergeID != "":
				case s.MergeTask != "":
					tasks = append(tasks, s.MergeTask)
				case s.Starting:
					starting = append(starting, mergeTitle(s.Label(), s.MergeRetried))
				}
			case s.State == config.StepReviewing:
				note = "the run was stopped during its review"
			case s.SessionID != "":
				note = "the run was stopped while a session worked on it"
			case s.TaskID != "":
				tasks = append(tasks, s.TaskID)
			case s.Starting:
				starting = append(starting, issueTitle(*s))
			}
			if what := s.WaitsToGoOn(); what != "" {
				note = "the run was stopped while its " + what + " waited to go on: " + s.Waiting
			}
			s.State, s.Note, s.EndedAt = config.StepFailed, note, time.Now().UTC()
		}
		endRun(r, config.RunStopped, "You stopped it.")
		return nil
	})
	if err == nil && len(starting) > 0 {
		// Saved as starting: its task may have been made before the save of it.
		if q, qerr := e.Queue(); qerr == nil {
			for _, t := range q.Tasks {
				if t.RunID == id && slices.ContainsFunc(starting, func(p string) bool { return strings.HasPrefix(t.Title, p) }) {
					tasks = append(tasks, t.ID)
				}
			}
		}
	}
	if err == nil && len(tasks) > 0 {
		if q, qerr := e.Queue(); qerr == nil {
			for _, t := range q.Tasks {
				if slices.Contains(tasks, t.ID) && t.SessionID != "" {
					working, helped = append(working, t.SessionID), append(helped, t.SessionID)
				}
			}
		}
		for _, task := range tasks {
			_, rerr := e.RemoveTask(task)
			afkWarn(rerr)
		}
	}
	if err == nil {
		// Those that wait to go on after a limit have sessions already.
		e.unqueueRun(id)
		for _, sid := range working {
			if sid != "" {
				e.stopTurn(sid, "The AFK run was stopped.")
			}
		}
		e.stopHelpersOf(ctx, helped...)
	}
	return r, err
}

// QADone marks a finished issue as checked by the user, which takes it out of the
// attention view.
func (e *Engine) QADone(ctx context.Context, runID, issue string) error {
	_, err := e.changeRun(runID, func(r *config.AFKRun) error {
		for i := range r.Steps {
			if r.Steps[i].Issue == issue && r.Steps[i].State == config.StepQA {
				r.Steps[i].State = config.StepQADone
				return nil
			}
		}
		return errors.New("that issue is not waiting for QA")
	})
	return err
}

// failRun stops a run at a failure. A run of several issues at once winds down
// instead: it keeps the first reason, starts nothing new, and stops with that reason
// once the issues in flight have finished and been merged (WFL-007).
func failRun(r *config.AFKRun, reason string) {
	if !r.Parallel() {
		endRun(r, config.RunStopped, reason)
		return
	}
	if r.Winding == "" {
		r.Winding = reason
	}
}

// failRunNow is failRun where the run is not being changed already; a save that
// fails is logged, and the next tick meets the failure again.
func (e *Engine) failRunNow(id, reason string) {
	afkWarn(e.changeRunErr(id, func(r *config.AFKRun) error { failRun(r, reason); return nil }))
}

func endRun(r *config.AFKRun, state, reason string) {
	r.State, r.Reason, r.EndedAt = state, reason, time.Now().UTC()
	// An issue sent back that the run did not come to is the user's again, with what they
	// wrote, to send back once more (WFL-016).
	for i := range r.Steps {
		if s := &r.Steps[i]; s.State == config.StepSentBack {
			s.State, s.Note = config.StepQA, strings.TrimSpace(s.Note+" "+notDoneAgain)
		}
	}
	if !r.Parallel() {
		return
	}
	// A run of several issues at once ends with others in progress: nothing follows
	// them any more, so each is open again, with why.
	for i := range r.Steps {
		if s := &r.Steps[i]; s.InProgress() {
			s.State, s.Starting, s.EndedAt = config.StepFailed, false, r.EndedAt
			s.Note = strings.TrimSpace(s.Note + " The run ended while it was in progress.")
		}
	}
}

// KickRuns has the schedule loop look at the queue and the runs now, rather than at
// its next tick.
func (e *Engine) KickRuns() {
	select {
	case e.afkKick <- struct{}{}:
	default:
	}
}

// runAFK moves every active run on: follows its issue's session, then its review,
// then queues the next issue, or ends the run.
func (e *Engine) runAFK(ctx context.Context, now time.Time) {
	e.afkStep.Lock()
	defer e.afkStep.Unlock()
	all, err := e.runs()
	if err != nil {
		log.Printf("engine: afk runs: %v", err)
		return
	}
	for _, r := range all.Runs {
		switch {
		case r.Active():
			e.stepRun(ctx, r.ID, now)
		case r.Parallel():
			// A run that ended on the tick its last issue was merged, or whose save
			// of an archive failed, still has those sessions to archive.
			e.archiveMerged(ctx, r)
		}
	}
}

// stepRun moves one run on by what has happened since.
func (e *Engine) stepRun(ctx context.Context, id string, now time.Time) {
	all, err := e.runs()
	if err != nil {
		return
	}
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == id })
	if i < 0 {
		return
	}
	r := all.Runs[i]
	w, werr := e.usableWorkflow(r.WorkflowID)
	if !e.grantApproved(r.Approved, r.ProjectRoot, r.Mode, r.Allow) {
		werr = errGrantChanged
	}
	if werr != nil {
		e.endRunNow(id, config.RunStopped, werr.Error())
		if r.Parallel() {
			e.unqueueRun(id)
		}
		return
	}
	if r.Parallel() {
		e.stepParallel(ctx, r, w, now)
		return
	}
	cur := r.Current()
	switch {
	case cur != nil && cur.State == config.StepWorking:
		e.followIssue(ctx, r, *cur, w, now)
	case cur != nil && cur.State == config.StepReviewing:
		e.followReview(ctx, r, *cur, w, now)
	case r.State == config.RunRunning:
		e.nextIssue(ctx, r, w, now)
	}
}

// afkWarn logs a save that failed where the next tick looks again and tries again.
func afkWarn(err error) {
	if err != nil {
		log.Printf("engine: afk runs: %v", err)
	}
}

// endRunNow ends the run with a reason; a save that fails is logged, and the run
// goes on, so the next tick ends it again.
func (e *Engine) endRunNow(id, state, reason string) {
	_, err := e.changeRun(id, func(r *config.AFKRun) error { endRun(r, state, reason); return nil })
	afkWarn(err)
}

// trySetStep changes the run's step in progress for an issue and says whether it
// was saved.
func (e *Engine) trySetStep(id, issue string, fn func(r *config.AFKRun, s *config.AFKStep)) error {
	_, err := e.changeRun(id, func(r *config.AFKRun) error {
		if s := r.Step(issue); s != nil {
			fn(r, s)
		}
		return nil
	})
	return err
}

// setStep changes the run's step in progress for an issue where a save that fails
// can wait for the next tick, which looks at the step again.
func (e *Engine) setStep(id, issue string, fn func(r *config.AFKRun, s *config.AFKStep)) {
	afkWarn(e.trySetStep(id, issue, fn))
}

// recoverStarting settles a step saved as Starting whose task was not recorded: the
// run's task for the issue is the step's if the queue has it, and if not the step is
// taken back so the issue is queued once, now. It says whether the step has its task.
func (e *Engine) recoverStarting(r config.AFKRun, s config.AFKStep, q config.Queue) bool {
	prefix := issueTitle(s)
	if i := slices.IndexFunc(q.Tasks, func(t config.Task) bool { return t.RunID == r.ID && strings.HasPrefix(t.Title, prefix) }); i >= 0 {
		task := q.Tasks[i].ID
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.TaskID, st.Starting = task, false })
		return true
	}
	afkWarn(e.changeRunErr(r.ID, func(r *config.AFKRun) error {
		if st := r.Step(s.Issue); st != nil && st.Starting && st.TaskID == "" {
			r.Drop(s)
		}
		return nil
	}))
	return false
}

// changeRunErr is changeRun for a caller that wants only the error.
func (e *Engine) changeRunErr(id string, fn func(r *config.AFKRun) error) error {
	_, err := e.changeRun(id, fn)
	return err
}

// followIssue follows the session working on an issue, through the queue's task.
func (e *Engine) followIssue(ctx context.Context, r config.AFKRun, s config.AFKStep, w config.Workflow, now time.Time) {
	q, err := e.Queue()
	if err != nil {
		return
	}
	if s.Starting {
		// Saved before its task was made, and the run was cut off since: find the
		// task, or take the step back so the issue is queued once.
		if e.recoverStarting(r, s, q) {
			e.KickRuns()
		}
		return
	}
	i := slices.IndexFunc(q.Tasks, func(t config.Task) bool { return t.ID == s.TaskID })
	if i < 0 {
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.State, st.Note, st.EndedAt = config.StepFailed, "its task left the queue", time.Now().UTC()
			failRun(r, fmt.Sprintf("The task for %s was taken off the queue.", s.Issue))
		})
		return
	}
	t := q.Tasks[i]
	t, limit, err := e.goOnLater(ctx, t)
	if err != nil {
		return // not known now: the next tick reads again
	}
	// Why it has not started or does not go on, on the run where the Board shows it.
	if waiting := waitsFor(q, t); waiting != s.Waiting {
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.Waiting = waiting })
	}
	switch t.State {
	case config.TaskWaiting:
		if t.GoOn && s.SessionID == "" {
			// It stopped at a limit before this saw it at work.
			e.adoptSession(ctx, r.ID, s.Issue, t.SessionID)
		}
		// A budget reached holds the task; the run stops rather than wait for a new
		// period, which may be next month.
		// When what was spent cannot be read, the queue holds the task and says so,
		// and the run waits with it rather than stop for a budget it cannot see.
		budgets, err := e.budgetStates(ctx, now)
		if err != nil {
			return
		}
		if note := budgetHeld(budgets, r.ProfileID); note != "" {
			e.RemoveTask(t.ID)
			what := "not started: "
			if t.GoOn {
				what = notContinued
			}
			e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
				st.State, st.Note, st.EndedAt = config.StepFailed, what+note, time.Now().UTC()
				failRun(r, "A budget is reached: "+note+".")
			})
		}
	case config.TaskRunning:
		// Once its start is over: a run stopped before that takes the task off the queue, and
		// one that fails may leave no session.
		if t.SessionID != "" && !t.Starting && s.SessionID == "" {
			e.adoptSession(ctx, r.ID, s.Issue, t.SessionID)
		}
	case config.TaskFailed:
		if limit != nil {
			t.Note = cmp.Or(t.Note, limit.why)
		}
		opened := e.openUnchecked(ctx, s, cmp.Or(s.SessionID, t.SessionID))
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.SessionID = cmp.Or(st.SessionID, t.SessionID)
			st.State, st.Note, st.EndedAt = config.StepFailed, strings.TrimSpace(t.Note+" "+opened), time.Now().UTC()
			reason := fmt.Sprintf("The session for %s failed: %s", s.Issue, cmp.Or(t.Note, "see the session"))
			if opened != "" {
				reason = strings.TrimRight(reason, ".") + ". " + opened
			}
			failRun(r, reason)
		})
	case config.TaskDone:
		if s.SessionID == "" {
			e.adoptSession(ctx, r.ID, s.Issue, t.SessionID)
		}
		e.finishIssue(ctx, r.ID, s.Issue, t.SessionID, w)
	}
}

// planningSession is the session a run was started from, when it is of the run's
// project.
func (e *Engine) planningSession(ctx context.Context, sid, projectID string) string {
	if sid == "" {
		return ""
	}
	if ses, err := e.store.GetSession(ctx, sid); err == nil && ses.ProjectID == projectID {
		return sid
	}
	return ""
}

// adoptSession records the session working on an issue, and the first one's worktree
// as the run's; in a run of several issues at once, where the run has a worktree of
// its own, the session's worktree and branch as the issue's.
func (e *Engine) adoptSession(ctx context.Context, id, issue, sid string) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return
	}
	afkWarn(e.changeRunErr(id, func(r *config.AFKRun) error {
		if s := r.Step(issue); s != nil {
			s.SessionID = sid
			if r.Parallel() {
				s.Branch, s.Worktree = ses.OwnBranch(), ses.Worktree
			}
		}
		if r.Anchor == "" && ses.Worktree != "" {
			r.Anchor, r.Worktree, r.Branch = sid, ses.Worktree, ses.OwnBranch()
		}
		return nil
	}))
}

// finishIssue looks at an issue whose session has ended: done by its file, its
// leftovers committed, then reviewed. A session that ended without marking it done
// stops the run: the next issue may depend on it.
func (e *Engine) finishIssue(ctx context.Context, id, issue, sid string, w config.Workflow) {
	all, _ := e.runs()
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == id })
	if i < 0 {
		return
	}
	r := all.Runs[i]
	s := r.Step(issue)
	if s == nil || e.askedCheckGoesOn(sid) {
		return
	}
	stop := func(note, reason string) {
		e.setStep(id, issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.State, st.Note, st.EndedAt = config.StepFailed, note, time.Now().UTC()
			failRun(r, reason)
		})
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		stop(err.Error(), fmt.Sprintf("The session for %s is gone.", s.Issue))
		return
	}
	env, err := e.localEnv(ses.WorkRoot(), nil)
	if err != nil {
		stop(err.Error(), fmt.Sprintf("The folder of %s cannot be read.", s.Issue))
		return
	}
	// Its work is on another branch when the session switched to one: committing or
	// merging the session's own would call an issue done that this run's branch does not
	// have. Nothing is moved, so what is there stays for the user to look at.
	if on := leftBranch(ctx, env, ses); on != "" {
		own := ses.OwnBranch()
		stop(fmt.Sprintf("its session left its worktree on %s, not on its own branch %s", on, own),
			fmt.Sprintf("%s's session ended on %s, not on its own branch %s, so its work is not in the run. Nothing was merged or removed; look at %s.", s.Issue, on, own, ses.WorkRoot()))
		return
	}
	b, err := env.FS().ReadFile(s.Path)
	if err != nil {
		stop("its file is gone", fmt.Sprintf("%s's file is gone from the run's worktree.", s.Issue))
		return
	}
	if is := backlog.ParseIssue(s.Path, b); is.Status != backlog.StatusDone {
		why := e.endedBecause(ctx, sid)
		stop("its session "+why, fmt.Sprintf("%s's session %s; see the session for more.", s.Issue, why))
		return
	}
	// Its file is the agent's word; the project's check, if it has one, decides with it
	// (HRN-024). Before the commit, so that what fails it stays as its session left it.
	unchecked, fails, wait := e.checkHolds(ctx, r, sid)
	if wait {
		return
	}
	if fails != "" {
		again := openAgain(ctx, env, *s)
		stop("marked done, but "+fails+". "+again, fmt.Sprintf("%s is marked done, but %s; see its session for more. %s", s.Issue, fails, again))
		return
	}
	commit, note, err := e.commitLeftovers(ctx, env, *s)
	if note = strings.TrimSpace(unchecked + " " + note); err != nil {
		// The next issue would start on these changes, and commit them as its own.
		stop("what its session left could not be committed: "+err.Error(), fmt.Sprintf("What %s's session left could not be committed: %s", s.Issue, err))
		return
	}
	e.stopFinished(sid)
	// Then a second agent reviews it, before the next issue changes the worktree it
	// reads (WFL-006).
	if !w.Review.Off {
		// The step is saved as reviewing before the review is made, and a save that
		// fails makes no review: a second one would be a second paid session.
		if err := e.trySetStep(id, issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.Commit, st.Note, st.State, st.Starting = commit, note, config.StepReviewing, true
		}); err != nil {
			stop("its review could not be recorded: "+err.Error(), fmt.Sprintf("The run could not save %s's review step: %v", s.Issue, err))
			return
		}
		e.startReview(ctx, id, *s, sid, w, env, false)
		return
	}
	e.setStep(id, issue, func(r *config.AFKRun, st *config.AFKStep) {
		st.Commit, st.Note, st.State, st.EndedAt = commit, note, r.Reviewed(), time.Now().UTC()
	})
	e.KickRuns()
}

// leftBranch says what a session's worktree env is on when that is not the session's own
// branch; "" when it is, or the session has none.
func leftBranch(ctx context.Context, env environment.Environment, ses session.Session) string {
	own := ses.OwnBranch()
	if own == "" {
		return ""
	}
	head, _ := git(ctx, env, "symbolic-ref", "--quiet", "--short", "HEAD")
	switch head = strings.TrimSpace(head); head {
	case own:
		return ""
	case "":
		return "no branch"
	}
	return "the branch " + head
}

// startReview makes the review of the step saved as Starting and records it; with
// recovering, a review its session already has for the issue is the step's.
func (e *Engine) startReview(ctx context.Context, id string, s config.AFKStep, sid string, w config.Workflow, env environment.Environment, recovering bool) {
	if recovering {
		for _, c := range e.subagentsOf(ctx, sid) {
			if c.Title == "Review: "+s.Issue && slices.Contains(c.Tags, ReviewTag) {
				e.setStep(id, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.ReviewID, st.Starting = c.ID, false })
				return
			}
		}
	}
	all, err := e.runs()
	if err != nil {
		return
	}
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == id })
	if i < 0 {
		return
	}
	reviewer, err := e.reviewIssue(ctx, all.Runs[i], s, sid, w, env)
	if err == nil {
		e.setStep(id, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.ReviewID, st.Starting = reviewer, false })
		return
	}
	e.setStep(id, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
		st.Note = strings.TrimSpace(st.Note + " Not reviewed: " + err.Error())
		st.State, st.Starting, st.EndedAt = r.Reviewed(), false, time.Now().UTC()
	})
	e.KickRuns()
}

// endedBecause says, for an issue that is not done, how its session's last turn ended,
// so the run does not call a cancelled or failed turn one that merely forgot to mark
// the issue done.
func (e *Engine) endedBecause(ctx context.Context, sid string) string {
	// From the end: the last turn's stop reason, and the last error since the last
	// message the user sent, which is the first one met before a user message.
	var stop, problem string
	var haveStop, haveProblem, sawUser bool
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		switch ev.Type {
		case event.UserMessageChunk:
			sawUser = true
		case event.Error:
			if !sawUser && !haveProblem {
				var d event.ErrorData
				if json.Unmarshal(ev.Data, &d) == nil {
					problem = d.Message
				}
				haveProblem = true
			}
		case event.TurnEnded:
			if !haveStop {
				var d event.TurnEndedData
				if json.Unmarshal(ev.Data, &d) == nil {
					stop = d.StopReason
				}
				haveStop = true
			}
		}
		return haveStop && (sawUser || haveProblem)
	})
	if err != nil {
		return "ended without marking it done"
	}
	switch harness.StopReason(stop) {
	case harness.StopCancelled:
		return "was stopped before it marked the issue done"
	case harness.StopError:
		return "failed before it marked the issue done" + withProblem(problem)
	case harness.StopMaxTokens:
		return "ran out of output room before it marked the issue done"
	case harness.StopMaxTurns:
		return "reached its limit of steps before it marked the issue done"
	case harness.StopRefusal:
		return "was refused by the model before it marked the issue done"
	}
	if problem != "" {
		return "hit a problem before it marked the issue done" + withProblem(problem)
	}
	return "ended without marking it done"
}

// withProblem is an error's text as a clause that follows a sentence.
func withProblem(problem string) string {
	if problem = strings.TrimSpace(problem); problem == "" {
		return ""
	}
	return " (" + strings.TrimRight(problem, ".") + ")"
}

// commitLeftovers commits what an issue's session left uncommitted and returns the
// commit the issue ends at, with a note when it committed. A commit that fails, or
// is skipped because the repository's config names programs, is an error with git's
// message or the reason: the next issue's session would start on these changes, and
// they would end up in its commit (WFL-006).
func (e *Engine) commitLeftovers(ctx context.Context, env environment.Environment, s config.AFKStep) (string, string, error) {
	note := ""
	// Not even git status, which can run a content filter, in a repository whose config
	// names programs; its worktree could not have been made so, so something changed it.
	if why := blocked(ctx, env); why != "" {
		return "", "", errors.New(why)
	}
	out, err := gitOK(ctx, env, "status", "--porcelain")
	if err != nil {
		return "", "", fmt.Errorf("git status: %w", err)
	}
	if strings.TrimSpace(out) != "" {
		msg := fmt.Sprintf("%s: %s", s.Issue, s.Title)
		before, _ := git(ctx, env, "rev-parse", "--verify", "--quiet", "HEAD")
		if err := gitOKWaiting(ctx, env, "add", "--all"); err != nil {
			return "", "", fmt.Errorf("git add: %w", err)
		}
		// Status also lists what add does not stage, such as a submodule's own changes,
		// and its output carries git's warnings: only what is staged is committed.
		_, code, ok := gitCode(ctx, env, "diff", "--cached", "--quiet")
		if !ok || code > 1 {
			return "", "", errors.New("git could not say what was staged")
		}
		if code == 1 {
			if err := gitOKWaiting(ctx, env, "commit", "--quiet", "-m", msg); err != nil {
				return "", "", fmt.Errorf("git commit: %w", err)
			}
			note = "Its session left changes uncommitted; the run committed them."
			// The issue's work, so its session's (GUI-051).
			if s.SessionID != "" {
				e.committed(ctx, s.SessionID, env, strings.TrimSpace(before))
			}
		}
	}
	head, _ := git(ctx, env, "rev-parse", "HEAD")
	return strings.TrimSpace(head), note, nil
}

// lockWait is how long the run's own commit waits for another git process to let go of
// the index. On Windows a git process the session's own commit left running can hold
// it after the session's turn has ended, and failing then stopped a run of several
// issues at once (CI, 2026-12-13 and 2026-12-15).
const lockWait = 10 * time.Second

// gitOKWaiting is gitWrite that tries again, for up to lockWait, while git says another
// process holds the index. A lock that stays still fails, with git's words.
func gitOKWaiting(ctx context.Context, env environment.Environment, args ...string) error {
	deadline := time.Now().Add(lockWait)
	var locked error
	for {
		_, err := gitWrite(ctx, env, args...)
		if err != nil && locked != nil && ctx.Err() != nil {
			return locked // cut off while it waited: the lock is why
		}
		if err == nil || !strings.Contains(err.Error(), "index.lock") || time.Now().After(deadline) {
			return err
		}
		locked = err
		select {
		case <-ctx.Done():
			return err
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// followReview follows the review of the current issue; once it has answered, or
// failed, the issue waits for the user's QA. One that stopped at a limit of its agent's
// account is a task of the queue's from then on, which goes on after the reset (WFL-005).
func (e *Engine) followReview(ctx context.Context, r config.AFKRun, s config.AFKStep, w config.Workflow, now time.Time) {
	if s.Starting {
		// Saved before the review was made, and the run was cut off since (or the
		// save of its session failed): the session the issue has for it, or one.
		ses, err := e.store.GetSession(ctx, s.SessionID)
		if err == nil {
			env, err := e.localEnv(ses.WorkRoot(), nil)
			if err == nil {
				e.startReview(ctx, r.ID, s, s.SessionID, w, env, true)
				return
			}
		}
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.Note = strings.TrimSpace(st.Note + " Not reviewed: its session cannot be read.")
			st.State, st.Starting, st.EndedAt = r.Reviewed(), false, time.Now().UTC()
		})
		return
	}
	// over ends the review with a note, and the run as well with a reason.
	over := func(note, reason string) {
		e.stopFinished(s.ReviewID)
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) {
			st.State, st.EndedAt, st.Waiting = r.Reviewed(), time.Now().UTC(), ""
			st.Note = strings.TrimSpace(st.Note + " " + note)
			if reason != "" {
				failRun(r, reason)
			}
		})
		e.KickRuns()
	}
	ses, err := e.store.GetSession(ctx, s.ReviewID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		over("Its review session is gone.", "")
		return
	case err != nil:
		return // not known now: the next tick reads again
	case e.neverPrompted(ctx, s.ReviewID):
		// The app was stopped after the review was made and before it was asked: it is
		// made again, saved first as one that is, and the one never asked goes.
		if err := e.trySetStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.ReviewID, st.Starting = "", true }); err != nil {
			afkWarn(err)
			return
		}
		if err := e.DeleteSession(ctx, ses.ID); err != nil {
			afkWarn(err)
		}
		s.ReviewID, s.Starting = "", true
		e.followReview(ctx, r, s, w, now)
		return
	}
	q, err := e.Queue()
	if err != nil {
		return
	}
	t := config.Task{Title: ses.Title, ProjectRoot: r.ProjectRoot, ProfileID: r.ReviewProfileID, RunID: r.ID, SessionID: s.ReviewID, State: e.taskState(ctx, s.ReviewID)}
	if i := slices.IndexFunc(q.Tasks, func(t config.Task) bool { return t.RunID == r.ID && t.SessionID == s.ReviewID }); i >= 0 {
		t = q.Tasks[i]
	}
	t, limit, err := e.goOnLater(ctx, t)
	if err != nil {
		return
	}
	if waiting := waitsFor(q, t); waiting != s.Waiting {
		e.setStep(r.ID, s.Issue, func(r *config.AFKRun, st *config.AFKStep) { st.Waiting = waiting })
	}
	switch {
	case t.State == config.TaskWaiting:
		// As for an issue: a budget reached stops the run rather than wait for a new
		// period, and one that cannot be read waits.
		budgets, err := e.budgetStates(ctx, now)
		if err != nil {
			return
		}
		if note := budgetHeld(budgets, r.ReviewProfileID); note != "" {
			e.RemoveTask(t.ID)
			over("Not reviewed: "+notContinued+note+".", "A budget is reached: "+note+".")
		}
	case t.State == config.TaskRunning:
	case limit != nil:
		// What comes next would not be reviewed either.
		over("Not reviewed: "+limit.why+".", fmt.Sprintf("The review of %s failed: %s.", s.Issue, limit.why))
	case t.State == config.TaskFailed:
		over("Its review failed; see the review session.", "")
	default:
		over("", "")
	}
}

// issueTitle starts the title of a step's task and session.
func issueTitle(s config.AFKStep) string { return "AFK " + s.Label() + ": " }

// nextIssue queues the next ready AFK issue, one the user sent back first (WFL-016), or
// ends the run. A run with issues in progress, as one of several issues at once has, does
// not end for want of another.
func (e *Engine) nextIssue(ctx context.Context, r config.AFKRun, w config.Workflow, now time.Time) {
	end := func(state, reason string) {
		e.endRunNow(r.ID, state, reason)
	}
	busy := r.InProgress() > 0
	again := r.SentBack()
	if slices.ContainsFunc(r.Steps, func(s config.AFKStep) bool { return s.State == config.StepMerging }) {
		// It is opened again by a commit in the run's worktree, where a merge session is
		// at work now.
		again = nil
	}
	if again == nil && r.SentBackOnly {
		if !busy {
			end(config.RunFinished, "What you sent back is done again.")
		}
		return
	}
	if again == nil && r.Taken() >= r.MaxIssues {
		if !busy {
			end(config.RunFinished, fmt.Sprintf("It did its cap of %d issues.", r.MaxIssues))
		}
		return
	}
	project, err := e.store.GetProject(ctx, r.ProjectID)
	if errors.Is(err, store.ErrProjectNotFound) {
		end(config.RunStopped, "Its project is gone.")
		return
	}
	if err != nil {
		// Not known now, as when the app is closing under the tick: the next reads again.
		return
	}
	root := project.Root
	if r.Anchor != "" {
		anchor, err := e.store.GetSession(ctx, r.Anchor)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			// Not known now, as above: the next tick reads again.
			return
		}
		if err != nil || anchor.Worktree == "" || !environment.IsDir(anchor.Worktree) {
			end(config.RunStopped, "Its worktree is gone.")
			return
		}
		root = anchor.Worktree
	}
	info, err := e.projectBacklog(ctx, project, root, w)
	if err != nil {
		end(config.RunStopped, "Its backlog cannot be read: "+err.Error())
		return
	}
	skip := func(id string) bool { return !r.Chose(id) || r.Latest(id) != nil }
	if r.Parallel() {
		tried := skip
		skip = func(id string) bool { return tried(id) || !e.blockersIn(ctx, root, r.Branch, info.Issues, id) }
	}
	next, ok := backlog.NextAFK(info.Issues, skip)
	if again != nil {
		next, ok = backlog.Item{}, true
	}
	if !ok && busy {
		return
	}
	if !ok {
		left := 0
		for _, it := range info.Issues {
			if it.State != backlog.Done && r.Chose(it.ID) {
				left++
			}
		}
		reason := "Every AFK issue is done."
		switch {
		case len(r.Issues) > 0 && left == 0:
			reason = "Every issue you chose is done."
		case len(r.Issues) > 0:
			reason = fmt.Sprintf("None of the issues you chose is ready: %d %s on another.", left, plural(left, "waits", "wait"))
		case left > 0:
			reason = fmt.Sprintf("No AFK issue is ready; %d open issues are blocked or for a person.", left)
		}
		end(config.RunFinished, reason)
		return
	}
	budgets, err := e.budgetStates(ctx, now)
	if err != nil && budgetCovers(e.Config().Budgets, r.ProfileID) {
		// What was spent cannot be read now, and a budget that covers the run may be
		// reached: no issue is queued, and the next tick reads again (PRV-017).
		if ctx.Err() == nil {
			log.Printf("engine: afk runs: what was spent cannot be read, so %s queues no next issue yet: %v", r.ID, err)
		}
		return
	}
	if note := budgetHeld(budgets, r.ProfileID); note != "" {
		e.failRunNow(r.ID, "A budget is reached: "+note+".")
		return
	}
	env, err := e.localEnv(root, nil)
	if err != nil {
		end(config.RunStopped, err.Error())
		return
	}
	if again != nil {
		err := e.reopenInRun(ctx, env, r, *again)
		if err == nil {
			info, err = e.projectBacklog(ctx, project, root, w)
		}
		i := slices.IndexFunc(info.Issues, func(it backlog.Item) bool { return it.ID == again.Issue })
		if err == nil && i < 0 {
			err = errors.New("its file is gone from the run's worktree")
		}
		if err != nil {
			e.failRunNow(r.ID, fmt.Sprintf("%s was sent back and could not be opened again: %v", again.Issue, err))
			return
		}
		next = info.Issues[i]
	}
	b, _ := env.FS().ReadFile(next.Path)
	commits := cmp.Or(recentCommits(ctx, env), "(none)")
	prompt := config.Render(w.AFK.Prompt, map[string]string{
		"input": "", "backlog": w.BacklogDir(), "issues": backlog.Summary(info.Issues), "commits": commits,
		"issue": next.Path, "issueText": strings.TrimSpace(backlog.Body(b)),
	})
	step := config.AFKStep{Issue: next.ID, Path: next.Path, Title: next.Title, State: config.StepWorking, Starting: true, StartedAt: now.UTC()}
	if again != nil {
		step.Again = again.Again + 1
		prompt = strings.TrimSpace(prompt) + "\n\n" + sentBackPrompt
	}
	task := config.Task{
		Title: issueTitle(step) + next.Title, Prompt: strings.TrimSpace(prompt), ProjectRoot: project.Root, ProfileID: r.ProfileID,
		Mode: r.Mode, EnvironmentID: r.EnvironmentID, Workflow: r.WorkflowID, Allow: slices.Clone(r.Allow), RunID: r.ID, Tags: []string{AFKTag},
		ModelOption: r.ModelOption, Model: r.Model, EffortOption: r.EffortOption, Effort: r.Effort,
	}
	switch {
	case r.Parallel():
		// A worktree of its own, from the run's branch as it now stands (WFL-007).
		task.Worktree, task.WorktreeFrom = true, r.Branch
	case r.Anchor != "":
		task.ShareWorktreeOf = r.Anchor
	default:
		task.Worktree = true
	}
	// The step is saved as starting before the task is made: a save that fails
	// queues nothing, and a run cut off after it finds the task before it makes one.
	if err := e.changeRunErr(r.ID, func(r *config.AFKRun) error {
		if s := r.SentBack(); step.Again > 0 {
			if s == nil || s.Issue != step.Issue {
				return errors.New("it is no longer sent back")
			}
			s.State = config.StepReopened
		}
		r.Steps = append(r.Steps, step)
		return nil
	}); err != nil {
		e.failRunNow(r.ID, "Its next issue could not be recorded, so it was not started: "+err.Error())
		return
	}
	q, err := e.AddTask(task)
	if err != nil {
		e.setStep(r.ID, next.ID, func(r *config.AFKRun, st *config.AFKStep) {
			st.State, st.Starting, st.Note, st.EndedAt = config.StepFailed, false, "not queued: "+err.Error(), time.Now().UTC()
			failRun(r, "Its next issue could not be queued: "+err.Error())
		})
		return
	}
	added := q.Tasks[len(q.Tasks)-1]
	e.setStep(r.ID, next.ID, func(r *config.AFKRun, st *config.AFKStep) { st.TaskID, st.Starting = added.ID, false })
}

// sessionRules are a run's commands as a session's allow rules.
func sessionRules(allow []string) []permission.Rule {
	var out []permission.Rule
	for _, c := range allow {
		out = append(out, permission.Rule{Tool: "shell", Command: c, Effect: permission.Allow, Scope: permission.ScopeSession})
	}
	return out
}

// afkAttention lists the issues waiting for the user's QA, for the attention view.
func (e *Engine) afkAttention(ctx context.Context, names map[string]string) []AttentionItem {
	all, err := e.runs()
	if err != nil {
		return nil
	}
	var out []AttentionItem
	for _, r := range all.Runs {
		for _, s := range r.Steps {
			if s.State != config.StepQA || s.SessionID == "" {
				continue
			}
			ses, err := e.store.GetSession(ctx, s.SessionID)
			if err != nil {
				continue
			}
			qa := &QAItem{RunID: r.ID, Issue: s.Issue, Title: s.Title, Path: s.Path, ReviewID: s.ReviewID, Branch: r.Branch, Note: s.Note, SentBack: s.SentBack}
			if s.ReviewID != "" {
				qa.Reply = e.lastReply(ctx, s.ReviewID)
			}
			out = append(out, AttentionItem{Session: ses, ProjectName: names[ses.ProjectID], QA: qa})
		}
	}
	return out
}

// QAItem is an issue an AFK run finished, waiting for the user's QA (WFL-006).
type QAItem struct {
	RunID    string `json:"runId"`
	Issue    string `json:"issue"`
	Title    string `json:"title"`
	Path     string `json:"path"`
	ReviewID string `json:"reviewId"`
	Branch   string `json:"branch"`
	Note     string `json:"note"`
	// SentBack is what the user wrote when they sent it back, if the run ended before it
	// was done again (WFL-016).
	SentBack string `json:"sentBack"`
	// Reply is the start of the review's answer.
	Reply string `json:"reply"`
}
