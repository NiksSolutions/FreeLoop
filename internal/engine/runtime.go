package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// runtime is a live session: its harness session and the prompt it is
// running, if any. Prompts sent while one runs wait in a queue and start at
// the next turn boundary (GUI-004).
type runtime struct {
	hs harness.Session
	// keepTitle leaves the session's title alone when its agent names the session:
	// the user chose the title, or it is an imported session's (SES-004, SES-020). It
	// is asked for with keepsTitle.
	keepTitle atomic.Bool
	sid       string
	harnessID string
	// agentFiles fingerprints the folder of an agent its preset watches,
	// as it was when the agent started (HRN-011).
	agentFiles string
	projectID  string
	profileID  string
	// commands are the profile's slash commands, which the engine writes out for
	// every harness, and advertised is how the session lists them (GUI-004).
	commands   []config.Command
	advertised event.AvailableCommandsData
	// Tool calls in progress, for post_tool_use hooks (EXT-005).
	callsMu sync.Mutex
	calls   map[string]hookCall
	// Hooks the session was told do not run for want of approval (SET-005).
	unapproved map[string]bool
	env        environment.Environment
	// envCfg is the environment as it was when the session started (GUI-058).
	envCfg config.Environment
	// host is the session's folder on this computer, where the app's own git
	// commands run even when env is a container.
	host *environment.Local
	// noCheckpoints is set once a snapshot failed (SES-014).
	noCheckpoints bool
	// optimizer rewrites a built-in session's commands (HRN-019).
	optimizer *sessionOptimizer
	// agentTools are the MCP servers and skills an external agent started with
	// (issue 093); nil for the built-in agent, which looks them up on every call.
	agentTools *SessionTools
	// restart is why the agent is to stop when its turn ends, so its next start
	// takes up what changed (SES-026); guarded by mu.
	restart string
	// toldOptimizer is the optimizer the model last heard about (HRN-019). Only the
	// turn running reads or writes it, and turns run one at a time.
	toldOptimizer string

	// Git state, refreshed after tool calls and turns (SES-006).
	gitMu   sync.Mutex
	base    string
	lastGit event.GitStateData
	// gitWaits is set while a refresh is started that has not read yet.
	gitWaits atomic.Bool

	// jobs are the git refreshes in flight, which stopRuntime waits for.
	jobs sync.WaitGroup

	mu   sync.Mutex
	busy bool
	// idleSince is when the last turn ended, or what the agent went on with after it, or
	// the runtime started; the idle stop counts from it (OQ-053).
	idleSince time.Time
	// stopped is set once stop began: nothing starts on this runtime
	// again, and a caller that fetched it earlier fetches a new one.
	stopped bool
	// replace is set with stopped when the stop does not end the session (its idle
	// time ran out, its agent exited): a prompt that meets the runtime starts a new
	// one rather than asking to be sent again.
	replace bool
	// halted makes the second of two stops wait for the first.
	halted sync.Once
	// starting is set while the turn's checkpoint is taken, before the agent has
	// the prompt; a stop then leaves saying so to the turn, in stopWhy, so it
	// follows the message.
	starting bool
	stopWhy  string
	// check is the project's check the turn that just ended is held for, until its
	// outcome is recorded (HRN-024, turncheck.go); guarded by mu.
	check *config.Check
	// turnBase is the checkpoint the turn began from, "" without one, turnBegan when it
	// began, and round how many failed checks went back to the agent since the user's
	// message. Only the turn running reads or writes them.
	turnBase  string
	turnBegan time.Time
	round     int
	// unchecked says no check looked at the last turn that was not stopped, since a subagent
	// of the agent's own was at work (HRN-025); guarded by mu.
	unchecked bool
	// asked says an AFK run asked for the check (startCheck), so that it and those of its
	// rounds run whatever changed; written under mu, by the turn running.
	asked  bool
	cancel context.CancelFunc
	// closeEgress stops the session's proxy to its listed hosts (ENV-010).
	closeEgress func()
	// leave gets the agent out of the session's container (enterContainer); nil without
	// one.
	leave func()
	// handoff goes with the session's first prompt (HRN-012).
	handoff *harness.Resource
	// turn is the running turn's context, which Stop cancels; hooks run
	// for the turn use it.
	turn  context.Context
	queue []queued
	done  chan struct{} // closed when the current prompt and queue finish
}

// stop ends the runtime: its turn, its queue, its agent and its environment. It
// returns how many queued prompts it dropped; a second call waits for the first to
// finish.
func (r *runtime) stop() (dropped int) {
	r.mu.Lock()
	r.stopped = true
	dropped = len(r.queue)
	r.queue = nil
	if r.cancel != nil {
		r.cancel()
	}
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
	r.halted.Do(r.halt)
	return dropped
}

// halt closes what the runtime started, once its turn has let go.
func (r *runtime) halt() {
	if r.hs != nil {
		r.hs.Close()
	}
	// What the session's commands left running in the background ends with it
	// (NFR-REL-005).
	for _, env := range []environment.Environment{r.env, r.host} {
		if l, ok := env.(interface{ StopLingering() }); ok {
			l.StopLingering()
		}
	}
	if r.closeEgress != nil {
		r.closeEgress()
	}
	// A session's container stops with it, unless a terminal is open in it, and starts
	// again on its next prompt.
	if r.leave != nil {
		r.leave()
	}
	if s, ok := r.env.(*environment.SSH); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		s.Close(ctx)
		cancel()
	}
}

// hostEnv is session ses's folder on this computer with its environment's
// variables, FREELOOP_PORT among them, which vars holds: where its commands run, or
// what its container or sandbox is set up from.
func (e *Engine) hostEnv(ses session.Session, envCfg config.Environment) (host *environment.Local, vars map[string]string, err error) {
	if vars, err = e.resolveEnv(envCfg); err != nil {
		return nil, nil, err
	}
	if ses.PortBase > 0 {
		vars["FREELOOP_PORT"] = strconv.Itoa(ses.PortBase)
	}
	if !environment.IsDir(ses.WorkRoot()) {
		return nil, nil, missingRoot(ses)
	}
	host, err = environment.NewLocal(environment.LocalOptions{
		Root: ses.WorkRoot(), Env: vars,
		// The folders the user added hold at the next write (ENV-011).
		Guard:      e.broker.Policy().GuardFolders(ses.WorkRoot(), func() []string { return e.addedFolders(ses.ID) }),
		NoSSHAgent: !envCfg.ShareSSHAgent(),
	})
	return host, vars, err
}

// noAgentOverSSH refuses an external agent in the SSH environment c.
func noAgentOverSSH(c config.Environment) error {
	return fmt.Errorf("the %s environment runs commands on %s, and so far only the built-in agent can work that way", c.Name, c.Host)
}

// live returns the running session for sid; nil for one that has not started.
func (e *Engine) live(sid string) *runtime {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runtimes[sid]
}

// runtimeFor returns the live session for sid, starting it on first use:
// environment, provider, restored history and the built-in harness.
func (e *Engine) runtimeFor(ctx context.Context, sid string) (r *runtime, err error) {
	if r := e.live(sid); r != nil {
		return r, nil
	}
	// Nothing new starts while the app quits.
	ctx, ended, err := e.startCtx(ctx, sid)
	if err != nil {
		return nil, err
	}
	defer func() { err = ended(err) }()
	// One start per session at a time: a second caller waits for the
	// first and then finds its runtime, so a session's container starts
	// once and its session_start hooks run once.
	lock, _ := e.startLocks.LoadOrStore(sid, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	if r := e.live(sid); r != nil {
		return r, nil
	}
	return e.startRuntime(ctx, sid)
}

// startRuntime is runtimeFor for a session that has none, under its start lock.
func (e *Engine) startRuntime(ctx context.Context, sid string) (*runtime, error) {
	// A new worktree is set up before its session starts (SES-016).
	if err := e.waitSetup(ctx, sid); err != nil {
		return nil, err
	}
	// The row decides the mode this session starts in; the transcript is the truth.
	if err := e.store.Reconcile(ctx, sid); err != nil {
		return nil, err
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			e.startLocks.Delete(sid) // no lock kept for an ID that is no session
		}
		return nil, err
	}
	if ses.Subagent {
		e.startLocks.Delete(sid)
		return nil, errSubagent
	}
	// Whatever dropBypass missed, nothing starts in a mode that does not hold.
	if permission.Mode(ses.Mode).Unattended() {
		if why := e.unattendedRefusal(ses); why != nil {
			e.endUnattended(sid, permission.Mode(ses.Mode), why)
			ses.Mode = string(permission.ModeAsk)
		}
	}
	var preset config.HarnessPreset
	var p *configuredProvider
	if ses.HarnessID == builtin.ID {
		if p, err = e.provider(ses.ProviderID); err != nil {
			return nil, err
		}
		if err := e.requireTools(ctx, ses.ProviderID, ses.Model); err != nil {
			return nil, err
		}
	} else if preset, err = e.runnablePreset(ses.HarnessID); err != nil {
		return nil, err
	}
	envCfg, err := e.usableEnvironmentOf(ses)
	if err != nil {
		return nil, err
	}
	project := e.sessionProject(ctx, ses)
	prof, err := e.profileFor(project, ses.ProfileID)
	if err != nil {
		return nil, err
	}
	// An agent in half a checkout would take the missing files for deleted ones (SES-010).
	if err := e.wholeWorktree(ctx, ses); err != nil {
		return nil, err
	}
	e.startSessionServers(prof)
	effort := sessionEffort(ses, prof)
	host, vars, err := e.hostEnv(ses, envCfg)
	if err != nil {
		return nil, err
	}
	// An external agent that takes skills gets the session's (SKL-008).
	plugin, pluginDir := e.sessionPlugin(sid, preset, envCfg.Kind == string(environment.KindDocker), project, prof)
	var env environment.Environment = host
	closeEgress, leave := func() {}, func() {}
	if envCfg.Kind == string(environment.KindDocker) {
		if env, leave, err = e.enterContainer(ctx, sid, true, func(c *sharedContainer) (*environment.Docker, error) {
			return e.dockerEnv(ctx, c, ses, project, envCfg, vars, host, pluginDir)
		}); err != nil {
			return nil, err
		}
	} else if isSSH(envCfg) {
		// An external agent would need its own login and paths over there. It is not
		// run on this computer instead, which would be out of what the user chose.
		if ses.HarnessID != builtin.ID {
			return nil, noAgentOverSSH(envCfg)
		}
		if env, err = e.sshEnv(ctx, ses, envCfg, vars, host); err != nil {
			return nil, err
		}
	} else if envCfg.SandboxOn() {
		sandboxed, closeIt, err := e.sandboxEnv(ctx, ses, envCfg, vars)
		if err != nil {
			return nil, err
		}
		if err := e.startSandbox(ctx, sid, ses.HarnessID, sandboxed); err != nil {
			closeIt()
			return nil, err
		}
		env, closeEgress = sandboxed, closeIt
	}
	// A container started for a runtime that then fails to start stops
	// again instead of running on.
	ready := false
	defer func() {
		if ready {
			return
		}
		leave()
		if e.live(sid) != nil {
			return
		}
		closeEgress()
		if s, ok := env.(*environment.SSH); ok {
			sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			s.Close(sctx)
		}
	}()
	events, err := e.store.Events(ctx, sid, 0)
	if err != nil {
		return nil, err
	}
	e.rules.restore(sid, events)
	r := &runtime{env: env, envCfg: envCfg, host: host, closeEgress: closeEgress, leave: leave, base: ses.BaseCommit, sid: sid, harnessID: ses.HarnessID, projectID: ses.ProjectID, profileID: ses.ProfileID, handoff: pendingHandoff(events), idleSince: time.Now()}
	r.keepTitle.Store(ses.ImportedFrom != "" || titleChosen(ses, events))
	if preset.Watch != "" {
		r.agentFiles = config.DirFingerprint(preset.Watch)
	}
	e.mu.Lock()
	e.starting[sid] = r
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		if e.starting[sid] == r {
			delete(e.starting, sid)
		}
		e.mu.Unlock()
	}()
	if why := e.runHooks(ctx, r, sid, config.HookSessionStart, []string{""}, map[string]any{
		"harness": ses.HarnessID, "providerId": ses.ProviderID, "model": ses.Model, "profileId": ses.ProfileID, "mode": ses.Mode,
	}).Block; why != "" {
		return nil, fmt.Errorf("a session_start hook stopped the session: %s", why)
	}
	lastCommands := []byte(`{"availableCommands":[]}`)
	for _, ev := range events {
		switch ev.Type {
		case event.GitState:
			json.Unmarshal(ev.Data, &r.lastGit)
		case event.AvailableCommandsUpdate:
			lastCommands = ev.Data
		}
	}
	r.commands, r.advertised = prof.Commands, commandsOf(prof)
	// An external agent's own commands stay listed until it advertises them again:
	// the profile's replace only the profile's.
	listed := r.advertised
	if ses.HarnessID != "" && ses.HarnessID != builtin.ID {
		listed = withAgentCommands(r.advertised, lastCommands)
	}
	if b, _ := json.Marshal(listed); !bytes.Equal(b, lastCommands) {
		// The profile's commands changed since the session last ran.
		e.emit(sid, event.AvailableCommandsUpdate, listed)
	}
	history := builtin.Restore(events)
	if n := builtin.LostMessages(history); n > 0 {
		e.emit(sid, event.Notice, event.NoticeData{Message: fmt.Sprintf("%d messages of this conversation could not be read from its saved record, so the model does not have them. The rest it still has.", n)})
	}
	params := harness.Params{
		AllowUnattended: func(m permission.Mode) error {
			ses, err := e.store.GetSession(context.Background(), sid)
			if err != nil {
				return err
			}
			ses.Mode = string(m)
			return e.unattendedRefusal(ses)
		},
		SessionID:      sid,
		Env:            env,
		Broker:         e.broker,
		Model:          ses.Model,
		Effort:         effort,
		Options:        lastOptions(events),
		Mode:           permission.Mode(ses.Mode),
		History:        history,
		Attachment:     func(name string) ([]byte, error) { return e.store.Attachment(sid, name) },
		DisabledTools:  envCfg.DisabledTools,
		SystemPrompt:   prof.SystemPrompt,
		Tools:          prof.Tools,
		MaxTurns:       prof.MaxTurns,
		NoInstructions: prof.Instructions == "none",
		Trusted:        func() bool { return e.trusted(ses.ProjectID) },
		Folders:        func() []harness.Folder { return e.sessionFolders(sid) },
		Web:            sessionWeb{e: e},
		MCP:            sessionMCP{e: e, sid: sid, projectID: ses.ProjectID, root: ses.ProjectRoot, profileID: ses.ProfileID},
		Skills:         sessionSkills{e: e, projectID: ses.ProjectID, root: ses.ProjectRoot, profileID: ses.ProfileID},
		SkillPlugin:    environment.Inside(env, plugin),
		Emit: func(typ event.Type, data any) {
			if typ == event.SessionInfoUpdate && e.keepsTitle(r) {
				return
			}
			if typ == event.AvailableCommandsUpdate {
				// An agent's own commands, listed with the profile's.
				data = withAgentCommands(r.advertised, data)
			}
			data, held := e.holdForCheck(r, typ, data)
			if held {
				return
			}
			e.emit(sid, typ, data)
			r.noteWork(typ)
			if e.toolHooks(r, sid, typ, data) || typ == event.TurnEnded {
				e.refreshGitLater(r)
			}
		},
	}
	// A subagent gets no task tool of its own (HRN-014), and a profile can turn
	// helpers off (HRN-023).
	if ses.ParentID == "" && prof.HelpersOn() {
		params.Subagents = sessionSubagents{e: e, sid: sid}
	}
	var hs harness.Session
	if p != nil {
		params.Provider = e.limit(p, sid)
		if f := e.fallbackOf(prof); f != nil {
			if fp, err := e.provider(f.Provider); err == nil {
				params.Fallback = &harness.Fallback{Provider: e.limit(fp, sid), Model: f.Model}
			} else {
				log.Printf("engine: the fallback of profile %s: %s", prof.ID, e.redactText(err.Error()))
			}
		}
		if caps, err := e.ModelCapabilities(ctx, ses.ProviderID, ses.Model, false); err == nil {
			params.ContextWindow = caps.ContextWindow
		}
		// A token optimizer's program is on this computer, and commands are not.
		if !isSSH(envCfg) {
			r.optimizer = &sessionOptimizer{e: e, sid: sid, env: env}
			params.Optimizer = r.optimizer
		}
		hs, err = builtin.Harness{}.NewSession(ctx, params)
	} else {
		if e.agentTakesOptimizer(ses.HarnessID, envCfg) {
			r.optimizer = &sessionOptimizer{e: e, sid: sid, env: env, agent: true}
			params.Optimizer = r.optimizer
		}
		params.MCPServers = e.agentServers(ses, prof, envCfg)
		r.agentTools = e.startedTools(params.MCPServers, preset, project, prof)
		r.agentTools.Folders = e.folderList(sid)
		r.agentTools.denies = e.passedOn(ses, preset)
		params.ExternalID = ses.ExternalID
		params.Recap = func() string { return recapOf(ses, events) }
		// The subagents its agent starts by itself (HRN-025).
		params.OwnSubagents = ownSubagents{e: e, r: r}
		params.MessageWaits = func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return len(r.queue) > 0
		}
		params.OwnTurn = func() context.Context { return e.beginOwnTurn(r) }
		// A box has none of the user's own settings for the agent.
		if why := e.signInWarning(preset); why != "" && !envCfg.Boxed {
			e.emit(sid, event.Notice, event.NoticeData{Message: why})
		}
		var h acp.Harness
		err = e.downloadAgent(ctx, preset, env, func(what string) { e.emit(sid, event.Notice, event.NoticeData{Message: what}) })
		if err == nil {
			h, err = e.agentHarness(preset, env)
		}
		if err == nil {
			hs, err = h.NewSession(ctx, params)
		}
	}
	if err != nil {
		return nil, err
	}
	if rs, ok := hs.(harness.Resumable); ok && rs.ExternalID() != ses.ExternalID {
		if err := e.store.SetExternalID(ctx, sid, rs.ExternalID()); err != nil {
			log.Printf("engine: record the external session of %s: %v", sid, err)
		}
	}
	// Whether the agent took the session's folders itself (issue 099).
	if ft, ok := hs.(harness.FolderTaker); ok && r.agentTools != nil {
		r.agentTools.FoldersDirect = ft.TakesFolders()
	}

	// A start takes seconds, and the mode, the model or the effort can change meanwhile,
	// where no runtime takes it.
	had := ses
	if err := e.takeRow(ctx, hs, &had, prof); err != nil {
		hs.Close()
		return nil, err
	}
	existing, err := e.install(r, hs)
	if err != nil {
		// Not ready: the deferred cleanup stops what this start began.
		hs.Close()
		return nil, err
	}
	// Installed, or another caller won the race: that one is in the container too, so it stays.
	ready = true
	if existing != nil {
		hs.Close()
		leave()
		return existing, nil
	}
	// A change between the look above and here found no runtime either; one after this
	// finds it (tellRunning). A mode that cannot be read is not guessed: the start is undone.
	if err := e.takeRow(ctx, hs, &had, prof); err != nil {
		e.mu.Lock()
		delete(e.runtimes, sid)
		e.mu.Unlock()
		ready = false
		hs.Close()
		return nil, err
	}
	return r, nil
}

// install makes r, driven by hs, its session's runtime, unless there is one, which it
// returns, or the app quits.
func (e *Engine) install(r *runtime, hs harness.Session) (*runtime, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if existing, ok := e.runtimes[r.sid]; ok {
		return existing, nil
	}
	if e.closing {
		return nil, errClosing
	}
	r.hs = hs
	e.refreshGitLater(r)
	e.runtimes[r.sid] = r
	return nil, nil
}

// takeRow has hs go on as its session's row says now. What a start read of it is old when the
// user tightened the mode, or bypass ended (SEC-001), or they chose another model or effort
// (PRV-006, PRV-014) while the session started. had is the row hs goes by, brought up to date.
func (e *Engine) takeRow(ctx context.Context, hs harness.Session, had *session.Session, prof config.Profile) error {
	now, err := e.store.GetSession(context.WithoutCancel(ctx), had.ID)
	if err != nil {
		return err
	}
	if m := permission.Mode(now.Mode); m.Valid() && m != hs.Mode() {
		hs.SetMode(m)
	}
	if now.ProviderID != had.ProviderID || now.Model != had.Model {
		if err := e.useModel(ctx, hs, now.ID, now.ProviderID, now.Model); err != nil {
			return err
		}
	}
	if effort := sessionEffort(now, prof); effort != sessionEffort(*had, prof) {
		useEffort(hs, effort)
	}
	*had = now
	return nil
}

// tellRunning has a change of session sid reach its agent: tell has the harness go by it, and
// record writes it to the session's row. One that is starting has no runtime yet and may have
// read its row already, so after the row is written the runtime is looked for once more.
// runtimeFor installs it and then reads the row, so one of the two sees the other's.
func (e *Engine) tellRunning(sid string, tell func(hs harness.Session), record func()) {
	r := e.live(sid)
	if r != nil {
		tell(r.hs)
	}
	record()
	if r != nil {
		return
	}
	if r = e.live(sid); r != nil {
		tell(r.hs)
	}
}

// refreshGitLater refreshes the git state in the background, counted in
// the runtime's jobs. One that waits and has not read yet does for this one too.
func (e *Engine) refreshGitLater(r *runtime) {
	if r.gitWaits.Swap(true) {
		return
	}
	r.jobs.Add(1)
	e.goSafely("a git refresh", func() {
		defer r.jobs.Done()
		e.refreshGit(r)
	})
}

// refreshGit records the session's git state when it changed, with the commits
// HEAD moved forward over since this runtime last looked (GUI-051), as the app's
// when it made one git could not be read after. A read that fails changes nothing,
// so the next good one lists what HEAD moved over meanwhile (issue 114).
func (e *Engine) refreshGit(r *runtime) {
	r.gitMu.Lock()
	defer r.gitMu.Unlock()
	r.gitWaits.Store(false)
	ctx := context.Background()
	trusted := e.trusted(r.projectID)
	st, ok := gitState(ctx, r.host, trusted)
	if !ok {
		return
	}
	_, appMade := e.takeUnrecorded(r.sid)
	st.BaseCommit = r.base
	if sameGit(st, r.lastGit) || (!st.Repo && !r.lastGit.Repo) {
		return
	}
	prev := r.lastGit
	r.lastGit = st
	if prev.Repo && st.Repo {
		st.Commits = newCommits(ctx, r.host, prev.Head, st.Head, trusted)
		if appMade && len(st.Commits) > 0 {
			st.Cause = event.CauseCommit
		}
	}
	e.emit(r.sid, event.GitState, st)
}

// errStopped is a message sent while its session was being stopped, by an
// archive, a delete or a restart of its agent.
var errStopped = errors.New("the session stopped while the message was sent; send it again")

// errClosing refuses to start a session while the app quits.
var errClosing = errors.New("FreeLoop is quitting")

// PromptResult says whether the prompt started or waits for the current one.
type PromptResult struct {
	Queued bool `json:"queued"`
}

// Prompt sends a user message to a session. It returns at once; the turn
// runs in the background and reports through events.
func (e *Engine) Prompt(ctx context.Context, sid, text string) (PromptResult, error) {
	return e.PromptWith(ctx, sid, PromptRequest{Text: text})
}

// PromptRequest is a message with MCP resources attached (MCP-007).
type PromptRequest struct {
	Text      string        `json:"text"`
	Resources []ResourceRef `json:"resources"`
	// Images are pictures the user attached (SES-015).
	Images []ImageInput `json:"images"`
	// Files are text files the user attached from anywhere on the Mac (SES-019).
	Files []FileInput `json:"files"`
	// Copied are files AttachFiles copied into the session's folder, sent as paths.
	Copied []CopiedInput `json:"copied"`
}

// queued is a prompt waiting for its turn. Resources are read when it
// runs; inline ones came with an MCP prompt.
type queued struct {
	text   string
	refs   []ResourceRef
	inline []harness.Resource
	// images were stored as the session's attachments when queued.
	images []provider.Image
	// noMentions is set for text the user did not type (an MCP prompt's, a
	// subagent's, a review's): its @ words attach no files.
	noMentions bool
	// via is where the user sent it from, when not this computer's window.
	via string
	// note is for the model, before the message, and not shown: a failed check that goes
	// with a message which was waiting (HRN-024).
	note string
	// check says there is no message: the project's check is to run for the turn that
	// ended before (startCheck).
	check bool
	// own says there is no message either: the agent went on by itself (beginOwnTurn).
	own bool
	// round is how many failed checks went back to the agent with this one, when it waited
	// for a limit's reset (goOn), and 0 otherwise.
	round int
	// gate says why the prompt is not to be sent after all, asked as its turn starts,
	// when a stop of the turn already reaches it: an AFK run's, once the run ended.
	gate func() error
}

// PromptWith sends a message with attached resources; see Prompt.
func (e *Engine) PromptWith(ctx context.Context, sid string, req PromptRequest) (PromptResult, error) {
	images, err := e.storeImages(ctx, sid, req.Images)
	if err != nil {
		return PromptResult{}, err
	}
	if len(req.Files)+len(req.Copied) > maxMentions {
		return PromptResult{}, fmt.Errorf("a message can carry %d files", maxMentions)
	}
	files, err := attachedFiles(req.Files, len(req.Text))
	if err != nil {
		return PromptResult{}, err
	}
	copies, err := e.attachedCopies(ctx, sid, req.Copied)
	if err != nil {
		return PromptResult{}, err
	}
	files = append(files, copies...)
	return e.enqueue(ctx, sid, queued{text: req.Text, refs: req.Resources, images: images, inline: files})
}

func (e *Engine) enqueue(ctx context.Context, sid string, q queued) (PromptResult, error) {
	text := q.text
	if text == "" && len(q.images) == 0 && len(q.inline) == 0 && !q.check {
		return PromptResult{}, errors.New("empty message")
	}
	r, err := e.runtimeFor(ctx, sid)
	if err != nil {
		return PromptResult{}, e.startFailed(sid, err)
	}
	if ses, err := e.store.GetSession(ctx, sid); err == nil && ses.Title == defaultTitle {
		if t := titleFrom(text); t != "" {
			e.emit(sid, event.SessionInfoUpdate, map[string]string{"title": t})
		}
	}
	res, replace, err := e.start(r, q)
	// A runtime stopped for its idle time or its agent exiting is replaced, once: a
	// scheduled, AFK or phone prompt has nobody to send it again. One stopped for an
	// archive or a delete is not, and none while the app quits.
	if replace {
		if e.isClosing() {
			return PromptResult{}, errClosing
		}
		e.retire(r)
		if r, err = e.runtimeFor(ctx, sid); err != nil {
			return PromptResult{}, e.startFailed(sid, err)
		}
		res, _, err = e.start(r, q)
	}
	return res, err
}

// startFailed records a session that could not start, as an error in it, and returns
// err. An unknown session has nowhere to record it. A start ended or refused because the
// session was archived or the app quits, or refused since only a subagent is shown there,
// leaves the session as it was.
func (e *Engine) startFailed(sid string, err error) error {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errEnded) || errors.Is(err, errSubagent) || errors.Is(err, errClosing) || e.isClosing() {
		return err
	}
	e.emit(sid, event.Error, event.ErrorData{Message: err.Error(), SignIn: errors.Is(err, harness.ErrSignIn) && e.canSignIn(sid)})
	e.emit(sid, event.SessionStatus, event.SessionStatusData{Status: string(session.StatusError)})
	return err
}

func (e *Engine) isClosing() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closing
}

// start runs q on r, or queues it behind the turn running there. A stopped runtime
// takes nothing, and replace says whether a new one should.
func (e *Engine) start(r *runtime, q queued) (res PromptResult, replace bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return PromptResult{}, r.replace, errStopped
	}
	if r.busy && q.check {
		// The turn going on ends with a check of its own.
		return PromptResult{}, false, nil
	}
	if r.busy {
		r.queue = append(r.queue, q)
		return PromptResult{Queued: true}, false, nil
	}
	e.begin(r, q)
	return PromptResult{}, false, nil
}

// begin runs q on r, which nothing holds, and returns its turn's context. Called with r.mu
// held.
func (e *Engine) begin(r *runtime, q queued) context.Context {
	r.busy = true
	r.done = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.turn = cancel, ctx
	go e.run(r, q, ctx)
	return ctx
}

// run works through a prompt and then the queue. Each prompt's cancel
// function is installed under r.mu together with taking the prompt, so a
// Cancel can never fall between the two.
func (e *Engine) run(r *runtime, q queued, ctx context.Context) {
	// What follows the session reads its status, which comes before the turn lets go.
	defer e.KickRuns()
	for {
		// The checkpoint runs under the turn's context, so Stop does not wait for it. A turn
		// of the agent's own has begun, and its harness stops it.
		r.mu.Lock()
		r.starting = !q.own
		r.mu.Unlock()
		e.beginRound(ctx, r, q)
		r.mu.Lock()
		r.starting = false
		stopped, why := ctx.Err() != nil && !q.own, r.stopWhy
		r.stopWhy = ""
		r.mu.Unlock()
		if !stopped && q.gate != nil {
			if refused := q.gate(); refused != nil {
				stopped, why = true, refused.Error()
			}
		}
		var err error
		switch {
		case stopped && q.check:
			e.checkNotStarted(r.sid, why)
		case stopped:
			e.stoppedBeforeStart(r.sid, q, why)
		default:
			switch {
			case q.check:
				e.holdAskedCheck(ctx, r)
			case q.own:
				err = e.followOwnTurn(ctx, r)
			default:
				err = e.sendPrompt(ctx, r, q)
			}
			if err != nil {
				log.Printf("engine: prompt: %s", e.redactText(err.Error()))
			}
			// The session stays busy through its check: messages wait, and Stop stops it.
			// A failure goes back to the agent, by itself or with a message that waits.
			if next, nextCtx, again := e.checkTurn(ctx, r, q, err == nil); again {
				q, ctx = next, nextCtx
				continue
			}
		}
		r.mu.Lock()
		r.cancel()
		r.cancel = nil
		// The agent is gone. Drop the runtime, so the next message starts it again
		// and asks it to load the session (NFR-REL-002). It takes no prompt from here:
		// one that meets it starts the new one.
		if errors.Is(err, harness.ErrAgentExited) {
			dropped := len(r.queue)
			r.queue = nil
			r.busy = false
			r.stopped, r.replace = true, true
			r.idleSince = time.Now()
			msg := "The agent stopped. Your next message starts it again."
			if dropped > 0 {
				msg = fmt.Sprintf("The agent stopped, so %d queued %s not sent. Your next message starts it again.", dropped, plural(dropped, "message was", "messages were"))
			}
			// Before the turn lets go: Close waits for turns first and then for the work
			// begun by then, so work begun later would run on a closed store.
			e.goSafely("stopping a session's agent", func() {
				e.emit(r.sid, event.Notice, event.NoticeData{Message: msg})
				e.retire(r)
			})
			close(r.done)
			r.mu.Unlock()
			return
		}
		// Queued prompts would fail the same way until the user signs in. The notice
		// goes out after the lock: emitting takes e.mu, and stopIfIdle takes e.mu and
		// then this one.
		if errors.Is(err, harness.ErrSignIn) && len(r.queue) > 0 {
			n := len(r.queue)
			r.queue = nil
			r.busy = false
			r.idleSince = time.Now()
			close(r.done)
			r.mu.Unlock()
			e.emit(r.sid, event.Notice, event.NoticeData{Message: fmt.Sprintf("%d queued %s not sent; send %s again after signing in.", n, plural(n, "message was", "messages were"), plural(n, "it", "them"))})
			return
		}
		if len(r.queue) == 0 {
			r.busy = false
			r.idleSince = time.Now()
			// A restart asked for during the turn, now that it is over (SES-026); begun
			// before the turn lets go, as above. It waits for r.mu.
			if why := r.restart; why != "" {
				e.goSafely("restarting a session's agent", func() { e.restartIdle(r.sid, why) })
			}
			close(r.done)
			r.mu.Unlock()
			return
		}
		q, r.queue = r.queue[0], r.queue[1:]
		ctx, r.cancel = context.WithCancel(context.Background())
		r.turn = ctx
		r.mu.Unlock()
	}
}

// sendPrompt has the agent take q's turn, with what goes with its message.
func (e *Engine) sendPrompt(ctx context.Context, r *runtime, q queued) error {
	p := harness.Prompt{Text: q.text, Via: q.via}
	if !q.noMentions {
		p = e.embedMentions(r.sid, r.env, q.text)
		p.Via = q.via
	}
	p.Images, p.Note = q.images, q.note
	r.mu.Lock()
	if r.handoff != nil {
		p.Resources = append([]harness.Resource{*r.handoff}, p.Resources...)
		r.handoff = nil
	}
	r.mu.Unlock()
	p.Resources = append(p.Resources, q.inline...)
	p.Resources = append(p.Resources, e.readResources(ctx, r, q.refs)...)
	e.startFailedServers(ctx, r)
	return e.promptSafely(r, ctx, p)
}

// turnSafely runs a turn, and turns a panic in it into this session's error: a bug in one
// turn must not take down the app and every other session with it.
func (e *Engine) turnSafely(r *runtime, turn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("engine: session %s panicked: %v\n%s", r.sid, v, debug.Stack())
			err = fmt.Errorf("internal error: %v", v)
			e.emit(r.sid, event.Error, map[string]string{"message": "Something went wrong inside FreeLoop and this turn stopped. The details are in its log."})
			e.emit(r.sid, event.TurnEnded, map[string]string{"stopReason": string(harness.StopError)})
			e.emit(r.sid, event.SessionStatus, map[string]string{"status": string(session.StatusError)})
		}
	}()
	return turn()
}

// promptSafely has the agent take a prompt.
func (e *Engine) promptSafely(r *runtime, ctx context.Context, p harness.Prompt) error {
	return e.turnSafely(r, func() error {
		p.Note = strings.TrimSpace(e.optimizerNote(ctx, r) + "\n\n" + p.Note)
		// A profile's slash command is written out here, for every harness alike: the
		// agent gets its prompt, and the transcript keeps what the user typed.
		if text := expandCommand(p.Text, r.commands); text != strings.TrimSpace(p.Text) {
			p.Expanded = text
		}
		_, err := r.hs.Prompt(ctx, p)
		return err
	})
}

// stoppedBeforeStart records a turn stopped while its checkpoint was taken, before
// the agent had the message: as an agent stopped at once would record it, the message,
// why it stopped and the turn's end as cancelled, so what waits for the turn to end (a
// queued task, an AFK step) sees it end.
func (e *Engine) stoppedBeforeStart(sid string, q queued, why string) {
	e.emit(sid, event.TurnStarted, struct{}{})
	e.emit(sid, event.UserMessageChunk, event.MessageChunk{Content: event.ContentBlock{Type: "text", Text: q.text}, Via: q.via})
	for _, img := range q.images {
		e.emit(sid, event.UserMessageChunk, event.MessageChunk{Content: event.ContentBlock{Type: "image", URI: event.AttachmentURI(img.Name), MimeType: img.MediaType}})
	}
	if why != "" {
		e.emit(sid, event.Notice, event.NoticeData{Message: why})
	}
	e.emit(sid, event.TurnEnded, event.TurnEndedData{StopReason: string(harness.StopCancelled)})
	e.emit(sid, event.SessionStatus, event.SessionStatusData{Status: string(session.StatusIdle)})
}

// unsent is what a notice adds for n queued prompts dropped.
func unsent(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" %d queued %s not sent.", n, plural(n, "message was", "messages were"))
}

// release ends something other than a turn that held the session busy (a
// rewind), starting the queued prompts if any.
func (e *Engine) release(r *runtime) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.queue) == 0 || r.stopped {
		r.queue = nil
		r.busy = false
		r.idleSince = time.Now()
		close(r.done)
		return
	}
	var q queued
	q, r.queue = r.queue[0], r.queue[1:]
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.turn = cancel, ctx
	go e.run(r, q, ctx)
}

// Cancel stops a session's running turn and drops its queued prompts; the
// user asked for it. In a subagent's session it stops the subagent alone (HRN-025), and
// says so when its agent cannot do that.
func (e *Engine) Cancel(sid string) error {
	if o := e.helpers.own(sid); o != nil {
		return o.stop("You stopped this subagent.")
	}
	why := "You stopped the turn."
	switch {
	case e.checking(sid):
		why = "You stopped the check."
	case !e.turnRunning(sid) && e.subagentsWork(sid):
		why = "You stopped the subagents of this session."
	}
	e.stopTurn(sid, why)
	return nil
}

// stopTurn cancels a session's running turn and drops its queued prompts,
// saying in the transcript why, since an agent reports every stop the same
// way, and how many queued prompts were not sent. A turn stopped before its agent
// had the prompt says it after the prompt. The turn stops its subagents; those an agent
// has at work after one are stopped here (HRN-025).
func (e *Engine) stopTurn(sid, why string) {
	r := e.live(sid)
	if r == nil {
		return
	}
	if !e.turnRunning(sid) && e.stopSubagents(sid, why) > 0 {
		e.emit(sid, event.Notice, event.NoticeData{Message: why})
		return
	}
	r.mu.Lock()
	why += unsent(len(r.queue))
	dropped := len(r.queue) > 0
	r.queue = nil
	running := r.cancel != nil
	if running {
		r.cancel()
	}
	later := running && r.starting
	if later {
		r.stopWhy = why
	}
	r.mu.Unlock()
	if (running || dropped) && !later {
		e.emit(sid, event.Notice, event.NoticeData{Message: why})
	}
}

// SetMode changes a session's permission mode; it applies from the next tool
// call. Bypass needs permissions.allowBypass in config.yaml (SEC-001).
func (e *Engine) SetMode(ctx context.Context, sid, mode string) error {
	m := permission.Mode(mode)
	if !m.Valid() {
		return fmt.Errorf("unknown mode %q", mode)
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	if ses.Subagent {
		return errSubagent
	}
	now := permission.Mode(ses.Mode)
	if m.Unattended() {
		ses.Mode = mode
		if err := e.unattendedRefusal(ses); err != nil {
			return err
		}
	}
	e.setMode(sid, m, now)
	return nil
}

// setMode puts session sid in mode m: through its runtime, which records it, else in its
// row, which says now. One that is starting is looked for again, as by tellRunning (SEC-001).
func (e *Engine) setMode(sid string, m, now permission.Mode) {
	live := func() bool {
		r := e.live(sid)
		if r != nil {
			r.hs.SetMode(m)
		}
		return r != nil
	}
	if live() {
		return
	}
	if m != now {
		e.emit(sid, event.CurrentModeUpdate, event.CurrentModeData{CurrentModeID: string(m)})
	}
	live()
}

// unattendedRefusal says why a session's auto or bypass mode does not hold. Auto needs
// an agent with such a mode, a project the user trusts and rules that can be read: an
// agent's own mode acts out of the broker's sight, as bypass does on such an agent, so the
// broker cannot ask for everything there as it does while they cannot be (SEC-002).
func (e *Engine) unattendedRefusal(ses session.Session) error {
	if permission.Mode(ses.Mode) == permission.ModeBypass {
		return e.bypassRefusal(ses.ProjectID)
	}
	e.mu.Lock()
	i := slices.IndexFunc(e.presets, func(p config.HarnessPreset) bool { return p.ID == ses.HarnessID })
	offered := i >= 0 && e.presets[i].Modes[string(permission.ModeAuto)] != ""
	e.mu.Unlock()
	if !offered {
		return errors.New("this agent has no auto mode")
	}
	if !e.trusted(ses.ProjectID) {
		return errors.New("auto mode is not available in a project you have not trusted")
	}
	if _, err := e.rules.Rules(ses.ID); err != nil {
		return fmt.Errorf("auto mode needs rules that can be read: %w", err)
	}
	return nil
}

// bypassRefusal says why bypass mode does not hold in a project now (SEC-001).
func (e *Engine) bypassRefusal(projectID string) error {
	if !e.Config().Permissions.AllowBypass {
		return errors.New("bypass mode is off; turn it on in Settings to allow it")
	}
	if !e.commandApproved(config.BypassFingerprint()) {
		return errors.New("bypass mode was turned on in config.yaml and has not been approved; approve it in Settings")
	}
	if !e.trusted(projectID) {
		return errors.New("bypass mode is not available in a project you have not trusted")
	}
	return nil
}

// dropBypass ends bypass in every session where it no longer holds: what allowed
// it can go after the mode was chosen, in Settings, in the file, with a project's
// trust or while the app was closed (SEC-001). Call it with no lock held.
func (e *Engine) dropBypass(ctx context.Context) {
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		// runtimeFor checks again before a session can act.
		log.Printf("engine: bypass check: %v", err)
		return
	}
	for _, ses := range list {
		if !permission.Mode(ses.Mode).Unattended() {
			continue
		}
		if why := e.unattendedRefusal(ses); why != nil {
			e.endUnattended(ses.ID, permission.Mode(ses.Mode), why)
		}
	}
}

// endUnattended puts a session back to asking and says why in its transcript.
func (e *Engine) endUnattended(sid string, mode permission.Mode, why error) {
	name := "Bypass"
	if mode == permission.ModeAuto {
		name = "Auto mode"
	}
	e.emit(sid, event.Notice, event.NoticeData{Message: name + " ended, and this session now asks: " + why.Error()})
	e.setMode(sid, permission.ModeAsk, mode)
}

// DecideRequest answers a pending permission request.
type DecideRequest struct {
	RequestID string `json:"requestId"`
	OptionID  string `json:"optionId"`
	Reason    string `json:"reason"`
	// Scope for "Allow always": session (default) or global.
	Scope string `json:"scope"`
	// Answers fill in a form request (MCP-008).
	Answers map[string]any `json:"answers,omitempty"`
}

// PromptFrom sends a message from elsewhere than this computer's window, which the
// transcript records: via is "phone:<device>" (GUI-052). Its pictures are checked and
// stored as the window's are (SES-015, issue 058).
func (e *Engine) PromptFrom(ctx context.Context, sid, text, via string, images []ImageInput) (PromptResult, error) {
	stored, err := e.storeImages(ctx, sid, images)
	if err != nil {
		return PromptResult{}, err
	}
	return e.enqueue(ctx, sid, queued{text: text, via: via, images: stored})
}

// ErrDecideOnLaptop refuses an answer that only this computer's window may give.
var ErrDecideOnLaptop = errors.New("answer this on the computer: from elsewhere only a plain request can be allowed or denied once")

// DecideOnce answers a pending request from elsewhere than this computer's window
// (GUI-052): only with an option whose kind is allow_once or reject_once, looked up
// here, since an agent names its options as it likes; never a form, which "allow"
// would send empty, nor a plan, whose options choose the mode that follows.
func (e *Engine) DecideOnce(requestID, optionID, via string) error {
	for _, r := range e.broker.Pending() {
		if r.ID != requestID {
			continue
		}
		if r.Form != nil || r.Kind == permission.KindSwitchMode {
			return ErrDecideOnLaptop
		}
		i := slices.IndexFunc(r.Options, func(o permission.Option) bool { return o.ID == optionID })
		if i < 0 || (r.Options[i].Kind != "allow_once" && r.Options[i].Kind != "reject_once") {
			return ErrDecideOnLaptop
		}
		return e.broker.DecideVia(requestID, optionID, "", "", nil, via)
	}
	return permission.ErrUnknownRequest
}

// Decide answers a pending permission request.
func (e *Engine) Decide(req DecideRequest) error {
	var asked *permission.Request
	for _, r := range e.broker.Pending() {
		if r.ID == req.RequestID {
			asked = &r
			break
		}
	}
	if err := e.broker.DecideWith(req.RequestID, req.OptionID, req.Reason, permission.Scope(req.Scope), req.Answers); err != nil {
		return err
	}
	e.forwardPlanFeedback(asked, req)
	return nil
}

// forwardPlanFeedback sends the user's note on a plan they sent back as their next
// message, to an agent whose answer cannot carry one (ACP): without it "keep planning"
// would reach the agent with no word of what to change.
func (e *Engine) forwardPlanFeedback(asked *permission.Request, req DecideRequest) {
	note := strings.TrimSpace(req.Reason)
	if asked == nil || asked.Kind != permission.KindSwitchMode || note == "" {
		return
	}
	i := slices.IndexFunc(asked.Options, func(o permission.Option) bool { return o.ID == req.OptionID })
	if i < 0 || !strings.HasPrefix(asked.Options[i].Kind, "reject") {
		return
	}
	r := e.live(asked.SessionID)
	if r == nil {
		return
	}
	if d, ok := r.hs.(harness.ReasonDropper); !ok || !d.DropsReasons() {
		return
	}
	sid, whose := asked.SessionID, ""
	if asked.Subagent != nil {
		whose = fmt.Sprintf(" of the subagent %q", asked.Subagent.Name)
	}
	go e.safely("sending feedback on a plan", func() {
		if _, err := e.Prompt(context.Background(), sid, "My feedback on the plan"+whose+":\n\n"+note); err != nil {
			log.Printf("engine: plan feedback for %s: %s", sid, e.redactText(err.Error()))
		}
	})
}

// PendingPermissions returns every request waiting for the user, across
// sessions, oldest first.
func (e *Engine) PendingPermissions() []permission.Request {
	list := e.broker.Pending()
	for i, r := range list {
		// The transcript shows these redacted; so does this.
		list[i].Title, list[i].Command, list[i].Input = e.redactText(r.Title), e.redactText(r.Command), e.redact(r.Input)
	}
	return list
}

// recover closes out sessions the app left mid-turn: pending requests are
// recorded as cancelled, the tool calls still running as failed, the open turn as
// ended, and the session as idle. Which
// sessions those are, the transcripts say, read from their ends: after a power loss
// the database can be behind them, a row saying idle while its transcript ends inside
// a turn (NFR-REL-001). A session at rest is not written to, so a second start has
// nothing left to do.
func (e *Engine) recover(ctx context.Context) {
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		log.Printf("engine: recover: %v", err)
		return
	}
	for _, ses := range list {
		e.closeCutOff(ctx, ses)
	}
	// Left are the subagents of agents' own that were at work after a turn (HRN-025).
	if list, err = e.store.SubagentsAtWork(ctx); err != nil {
		log.Printf("engine: recover: %v", err)
	}
	for _, ses := range list {
		e.closeCutOff(ctx, ses)
	}
}

// closeCutOff closes out one session, if the app left it mid-turn, and before that the
// subagents its agent started by itself: no others are looked at, as there can be thousands
// (HRN-025).
func (e *Engine) closeCutOff(ctx context.Context, ses session.Session) {
	tail, err := e.readTail(ctx, ses.ID)
	if err == nil && !busy(ses.Status) && !tail.inTurn && !tail.busy {
		return
	}
	if err == nil && !ses.Subagent {
		for _, c := range e.subagentsOf(ctx, ses.ID) {
			if c.Subagent {
				e.closeCutOff(ctx, c)
			}
		}
		// The card of a subagent's run is closed with it.
		tail, err = e.readTail(ctx, ses.ID)
	}
	if err != nil {
		log.Printf("engine: recover %s: %v", ses.ID, err)
		return
	}
	for id, call := range tail.open {
		e.emit(ses.ID, event.PermissionDecided, permission.Decision{
			RequestID: id, ToolCallID: call, Outcome: permission.Cancelled, Actor: permission.ActorUser, Reason: "the app quit",
		})
	}
	for _, call := range tail.running {
		e.emit(ses.ID, event.ToolCallUpdate, cutOff(call))
	}
	if tail.inTurn {
		e.emit(ses.ID, event.TurnEnded, event.TurnEndedData{StopReason: string(harness.StopCancelled)})
	}
	// The turn had ended and its check had not (HRN-024).
	if tail.checking {
		e.emit(ses.ID, event.TurnCheck, event.TurnCheckData{Status: event.CheckInterrupted, Command: tail.check})
	}
	// An archived session stays archived.
	status := session.StatusIdle
	if ses.Status == session.StatusArchived {
		status = session.StatusArchived
	}
	e.emit(ses.ID, event.SessionStatus, event.SessionStatusData{Status: string(status)})
	if ses.Subagent {
		e.closeSubagent(ses, tail.card)
	}
}

// cutOff ends a call the app was stopped in the middle of, as by a kill, which would show
// as running for ever: it failed, and says why after what else it holds.
func cutOff(call string, holds ...any) map[string]any {
	return map[string]any{
		"toolCallId": call, "status": "failed",
		"content": append(holds, map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "FreeLoop stopped before it finished."}}),
	}
}

// busy reports a status of a session at work, which no session has at the start.
func busy(s session.Status) bool {
	return s == session.StatusRunning || s == session.StatusWaitingPermission || s == session.StatusQueued
}

// transcriptTail is what the end of a transcript says about its last turn: whether
// it is still open, which of its permission requests are undecided (requestId to
// toolCallId), which of its tool calls never finished, oldest first, whether the
// last status recorded is busy, or was lost after the turn ended, and whether the check
// after it was still to come or running, with its command once it had begun. card is the
// call that stands for the open turn of a subagent (HRN-025).
type transcriptTail struct {
	inTurn   bool
	busy     bool
	open     map[string]string
	running  []string
	checking bool
	check    string
	card     *event.CallRef
}

// readTail reads a transcript from its end only as far as the answer needs: back to
// its last status if that is of a session at rest, else to its last turn's start or
// end, or to an import's end. A session at rest costs a read of the file's end.
func (e *Engine) readTail(ctx context.Context, sid string) (transcriptTail, error) {
	tail := transcriptTail{open: map[string]string{}}
	decided := map[string]bool{}
	finished := map[string]bool{}
	var running []string
	// checked says a check was recorded after the last turn, and over that it had ended.
	status, checked, over := false, false, false
	err := e.store.ScanBack(ctx, sid, func(ev event.Event) bool {
		var d struct {
			Status     string `json:"status"`
			RequestID  string `json:"requestId"`
			ToolCallID string `json:"toolCallId"`
			Command    string `json:"command"`
			Checking   bool   `json:"checking"`
			Sent       string `json:"sent"`
		}
		switch ev.Type {
		case event.TurnCheck:
			// The last one says whether the agent was to go on: a failure sent back whose
			// turn never began is cut off too.
			if json.Unmarshal(ev.Data, &d); !checked {
				tail.check, checked, over = d.Command, true, event.TurnCheckData{Status: d.Status, Sent: d.Sent}.Over()
			}
		case event.SessionStatus:
			if status {
				return false
			}
			status = true
			json.Unmarshal(ev.Data, &d)
			if !busy(session.Status(d.Status)) {
				return true
			}
			tail.busy = true
		case event.PermissionDecided:
			json.Unmarshal(ev.Data, &d)
			decided[d.RequestID] = true
		case event.PermissionRequested:
			if json.Unmarshal(ev.Data, &d); !decided[d.RequestID] {
				tail.open[d.RequestID] = d.ToolCallID
			}
		case event.ToolCallUpdate:
			if json.Unmarshal(ev.Data, &d); d.Status == "completed" || d.Status == "failed" {
				finished[d.ToolCallID] = true
			}
		case event.ToolCall:
			if json.Unmarshal(ev.Data, &d); d.Status != "completed" && d.Status != "failed" && !finished[d.ToolCallID] {
				running = append(running, d.ToolCallID)
			}
		case event.TurnStarted:
			var started event.TurnStartedData
			json.Unmarshal(ev.Data, &started)
			tail.inTurn, tail.card = true, started.Card
			// Read from the end, the calls came newest first.
			slices.Reverse(running)
			tail.running = running
			return true
		case event.TurnEnded:
			// Every turn's end is followed by a status; one missing was lost.
			tail.busy = tail.busy || !status
			json.Unmarshal(ev.Data, &d)
			// A check an AFK run asked for follows a turn that said nothing of one.
			tail.checking = !over && (d.Checking || checked)
			return true
		case event.SessionImported:
			// What came before is the imported history, which holds no turn of
			// this app's.
			return true
		}
		return false
	})
	return tail, err
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
