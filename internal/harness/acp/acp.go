// Package acp is the generic ACP client harness (HRN-005): it runs an
// external agent that speaks the Agent Client Protocol over stdio, maps its
// session updates one to one onto Freeloop's events, routes every permission
// request through the broker, and fulfils the agent's file and terminal
// requests through the session's environment, where the path policy holds.
// The agent is spawned with the environment's scrubbed variables only; a
// subscription agent such as Claude Code signs in by itself (HRN-008).
package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// StartTimeout bounds starting the agent: spawning, initialize and
// session/new. npx may download the agent on first use.
const StartTimeout = 2 * time.Minute

// resourceNotFound is ACP's error code for a file or session that is not there.
const resourceNotFound = -32002

// errBrowsing refuses what an agent asks of a process started only to read its sessions.
var errBrowsing = errors.New("this agent was started only to read its sessions")

// Harness runs the agent a preset names.
type Harness struct {
	Preset config.HarnessPreset
	// PathFirst is put first on the agent's PATH: the Node.js the app downloaded,
	// for an agent the login PATH has none new enough for (HRN-022).
	PathFirst string
	// StartDir is the folder the agent's process starts in, when not the project's.
	// npx reads the .npmrc of the folder it starts in and prefers a package that
	// folder's node_modules has, so in a project those would choose the code that
	// runs; the agent learns its project from session/new instead.
	StartDir string
	// FilesDir is the folder the preset's Files are in, as the agent sees it.
	FilesDir string
}

type session struct {
	p         harness.Params
	preset    config.HarnessPreset
	pathFirst string
	startDir  string
	filesDir  string
	env       environment.Environment
	proc      environment.Process
	conn      *agentConn
	id        sdk.SessionId
	caps      sdk.AgentCapabilities
	// agent is the name the agent gave itself when it started, which the preset's need not
	// be: a preset of the user's own may start any of them.
	agent string

	mu   sync.Mutex
	mode permission.Mode
	// modeSetting is the agent's setting for its mode, for an agent that offers its
	// modes as one and not as the protocol's session modes, as Cortex Code does; the
	// preset's mode names are then its values. modeValue is its value as last known.
	modeSetting, modeValue string
	// loading drops the history an agent replays on session/load: the
	// transcript has it already.
	loading bool
	// notLoaded is the earlier session that is not gone on with, since it could not be
	// loaded or asks nobody: what is left of its replay, or comes of it later, is dropped too.
	notLoaded sdk.SessionId
	// replay, while a session is imported (SES-020), takes what the agent replays.
	replay func(event.Type, map[string]any)
	// browsing marks a process started only to list, copy or read the agent's
	// sessions: it may not ask for anything or touch anything.
	browsing bool
	// conversation is the agent's own; its subagents have theirs (subagents.go).
	conversation
	// forms is how many of the agent's forms came with no call they answer.
	forms int
	// calls follows the agent's model calls (calls.go).
	calls callLedger
	// subagents are the folders goose's subagents work in (goose.go).
	subagents gooseFolders
	// lastLimits is the limits last reported, so only a change is recorded.
	lastLimits []event.LimitWindow
	// owedRecap is what the next prompt starts with: the conversation so far, for
	// an agent that could not load it.
	owedRecap string
	// turn is the context of the prompt running, or of one the agent never
	// answered after it was stopped; what the agent asks during it ends with it.
	turn context.Context
	// turns counts the prompts, so a terminal knows the turn it was started in.
	turns int
	terms map[string]*terminal
	next  int
	// options are what the agent reports it can change (PRV-014).
	options []harness.Option
	// own are the rules of the agent's own settings that are passed on to it (ownrules.go).
	own ownRules
	// refused is why it gets no message: on its settings it asks nobody (unasked.go).
	refused error
	// silentSubagents says goose's own settings may have its subagents run on an agent that
	// asks nobody. It is found out before each message (goose.go).
	silentSubagents atomic.Bool

	// children are the agent's own subagents, by the agent's IDs (subagents.go), and messages
	// those between them that were taken.
	children map[sdk.SessionId]*subagent
	messages map[string]bool
	// change wakes the turn that waits for one of them or for the agent.
	change chan struct{}
	// busy says a turn runs, and ran that a subagent worked in it. saying is held as a status
	// is recorded.
	busy, ran bool
	saying    sync.Mutex
	// runs is how many runs of subagents ended since a turn's usage was last recorded.
	runs int
	// states says the agent tells whether it rests, atRest what it told last, and heard when
	// anything was heard of it.
	states, atRest bool
	heard          time.Time
	// after is what the agent goes on with once a turn is over (afterturn.go).
	after afterTurn
	// alone says the agent went to work by itself and is not done, as far as it said, and
	// ownTurn is the turn that makes (ownturn.go). news says that it said or did something
	// since it last ended its work.
	alone, news bool
	ownTurn     *ownTurn
	// wrong and limit are what its last answer says went wrong and its last report of a limit,
	// since it last ended its work (takesWork), which is what alone uses them.
	wrong string
	limit *sdkRateLimit
	// between is what a request that comes between two turns is tied to (duringTurn).
	between    context.Context
	endBetween context.CancelFunc
	// closing says the app ends the agent, and gone that it is there no more.
	closing, gone bool
}

type approval struct {
	kind    permission.Kind
	paths   []string
	command string
	until   time.Time
	// byUser says the user decided, not a rule or the mode.
	byUser bool
	// option is the option the user chose. For a plan it names the mode the agent
	// goes on in, and only that mode counts as approved (SEC-001).
	option string
}

// NewSession starts the agent, initializes it and opens a session in the
// project root with the session's MCP servers.
func (h Harness) NewSession(ctx context.Context, p harness.Params) (harness.Session, error) {
	sp, ok := p.Env.(environment.Spawner)
	switch {
	case !ok:
		return nil, errors.New("acp: this environment cannot start processes")
	case p.Broker == nil || p.Emit == nil:
		return nil, errors.New("acp: Broker and Emit are required")
	}
	mode := p.Mode
	if !mode.Valid() {
		mode = permission.ModeAsk
	}
	if p.Trusted == nil || !p.Trusted() {
		if err := untrustedProject(p.Env, h.Preset); err != nil {
			return nil, err
		}
	}
	s := &session{p: p, preset: h.Preset, pathFirst: h.PathFirst, startDir: h.StartDir, filesDir: h.FilesDir, env: p.Env, mode: mode, terms: map[string]*terminal{}, change: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(ctx, StartTimeout)
	defer cancel()
	own := s.readOwnRules(ctx)
	init, err := s.start(ctx, sp)
	if err != nil {
		return nil, err
	}
	if err := own(); err != nil {
		s.proc.Kill()
		return nil, err
	}
	anew := ""
	if p.ExternalID != "" {
		if anew = s.load(ctx, p.ExternalID); anew == "" {
			s.applyMode(ctx)
			s.restoreOptions(ctx)
			return s, nil
		}
	}
	meta, err := sdk.NewMeta(s.sessionMeta())
	if err != nil {
		return nil, s.startFailed("new session", err)
	}
	ns, err := s.conn.NewSession(ctx, sdk.NewSessionRequest{Cwd: s.inside(s.env.Root()), AdditionalDirectories: s.additionalDirectories(), McpServers: s.mcpServers(), Meta: meta})
	if err != nil {
		if len(init.AuthMethods) > 0 {
			err = signInError(fmt.Sprintf("%v; %s", err, s.signInHow()))
		}
		return nil, s.startFailed("new session", err)
	}
	if err := unasked(s.preset, ns.ConfigOptions); err != nil {
		s.proc.Kill()
		return nil, err
	}
	if anew != "" {
		s.p.Emit(event.Notice, event.NoticeData{Message: fmt.Sprintf("%s started a new session: %s. It does not remember the conversation above, so its next message starts with a recap of it.", s.preset.Name, anew)})
		if p.Recap != nil {
			s.owedRecap = p.Recap()
		}
	}
	s.mu.Lock()
	s.id = ns.SessionId
	if s.notLoaded == s.id {
		s.notLoaded = ""
	}
	s.mu.Unlock()
	s.findModeSetting(ns.Modes, ns.ConfigOptions)
	s.applyMode(ctx)
	s.reportOptions(ns.ConfigOptions)
	s.restoreOptions(ctx)
	return s, nil
}

// start spawns the agent and initializes it.
func (s *session) start(ctx context.Context, sp environment.Spawner) (sdk.InitializeResponse, error) {
	args, err := s.arguments(ctx)
	if err != nil {
		return sdk.InitializeResponse{}, fmt.Errorf("%s was not started: %w", s.preset.Name, err)
	}
	proc, err := sp.Spawn(context.Background(), environment.SpawnSpec{
		Argv: append([]string{s.preset.Command}, args...), Env: s.preset.Env, LoginShell: true, PathFirst: s.pathFirst, Cwd: s.startDir,
	})
	if err != nil {
		return sdk.InitializeResponse{}, err
	}
	s.proc = proc
	pace := newPaced(proc.Stdout())
	s.conn = &agentConn{sdk.NewClientSideConnection(pacedClient{guarded{s}, pace}, proc.Stdin(), pace), pace}
	// Forms (HRN-021): an agent's questions to the user, Claude Code's AskUserQuestion
	// among them, which its adapter leaves off for a client without them.
	can := sdk.ClientCapabilities{Fs: sdk.FileSystemCapabilities{ReadTextFile: true, WriteTextFile: true}, Terminal: true,
		Elicitation: &sdk.ElicitationCapabilities{Form: &sdk.ElicitationFormCapabilities{}}}
	if s.p.OwnSubagents != nil {
		can.Subagents = &sdk.SubagentCapabilities{}
	}
	init, err := s.conn.Initialize(ctx, sdk.InitializeRequest{
		ProtocolVersion: sdk.ProtocolVersionNumber, ClientCapabilities: can,
		ClientInfo: &sdk.Implementation{Name: "freeloop", Version: "0.1"},
	})
	if err != nil {
		return init, s.startFailed("initialize", err)
	}
	if s.p.OwnSubagents != nil {
		go func() {
			<-s.conn.Done()
			s.agentGone()
		}()
	}
	s.caps = init.AgentCapabilities
	if init.AgentInfo != nil {
		s.agent = init.AgentInfo.Name
	}
	return init, nil
}

// arguments are the preset's, with the folder its files are in for FilesPlaceholder. The
// agent need not say when it cannot read them, and Gemini CLI goes on without its rules then
// (SEC-015), so what would keep it from them is an error.
func (s *session) arguments(ctx context.Context) ([]string, error) {
	if len(s.preset.Files) == 0 {
		return s.preset.Args, nil
	}
	switch {
	case s.filesDir == "":
		return nil, errors.New("the files its preset has for it are in no folder")
	case strings.Contains(s.filesDir, ","):
		return nil, fmt.Errorf("FreeLoop's files for it are in %s, and the comma in that name can end it for the agent", s.filesDir)
	case s.env.Kind() == environment.KindDocker:
		// A container has the folders it was made with, and this one may be older.
		argv := []string{"sh", "-c", `for f do [ -r "$f" ] || exit 1; done`, "sh"}
		for name := range s.preset.Files {
			argv = append(argv, s.filesDir+"/"+name)
		}
		if res, err := s.env.Exec(ctx, environment.ExecSpec{Argv: argv}); err != nil {
			return nil, err
		} else if res.ExitCode != 0 {
			return nil, fmt.Errorf("the session's container cannot read FreeLoop's files for it in %s; send the message again, and FreeLoop makes the container again with them", s.filesDir)
		}
	}
	args := slices.Clone(s.preset.Args)
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], config.FilesPlaceholder, s.filesDir)
	}
	return args, nil
}

// TakesFolders says the agent declared that it takes additional directories (ENV-011,
// issue 099), and so was given the session's added folders as it started.
func (s *session) TakesFolders() bool {
	return s.caps.SessionCapabilities.AdditionalDirectories != nil
}

// additionalDirectories are the folders the user added to the session, for an agent
// that declares it takes them; none for one that does not, which reaches them through
// the app's file requests alone, judged there as in the session's folder.
func (s *session) additionalDirectories() []string {
	if !s.TakesFolders() || s.p.Folders == nil {
		return nil
	}
	var out []string
	for _, f := range s.p.Folders() {
		out = append(out, s.inside(f.Path))
	}
	return out
}

// startFailed ends the agent and says what went wrong, with its last words.
func (s *session) startFailed(step string, err error) error {
	s.proc.Kill()
	msg := fmt.Sprintf("%s: %s: %v", s.preset.Name, step, err)
	if tail := strings.TrimSpace(environment.StderrAfterExit(s.proc)); tail != "" {
		msg += " (" + tellingLine(tail) + ")"
	}
	if errors.Is(err, harness.ErrSignIn) {
		return signInError(msg)
	}
	return errors.New(msg)
}

// reportOptions takes what the agent said it can change, and records it, so the
// app knows the choices while the agent is not running.
func (s *session) reportOptions(options []sdk.SessionConfigOption) {
	if len(options) == 0 {
		return
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return
	}
	s.takeSettings(options)
	var m []any
	if json.Unmarshal(raw, &m) == nil {
		s.p.Emit(event.ConfigOptionUpdate, map[string]any{"configOptions": m})
	}
}

// Options implements harness.Configurable.
// currentModel is the model the agent says it is on, from its model setting, or "".
func (s *session) currentModel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.options {
		if o.Category == "model" {
			return o.Current
		}
	}
	// An agent that names no model is on the one its profile says, which prices its
	// turns (PRV-008); the agent is not told, so it is the user's word for it.
	return s.p.Model
}

func (s *session) Options() []harness.Option {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.options)
}

// SetOption implements harness.Configurable. Only what the agent listed can be
// asked for, so an agent's mode or anything else it offers stays out of reach.
func (s *session) SetOption(ctx context.Context, id, value string) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.options, func(o harness.Option) bool { return o.ID == id })
	listed := i >= 0 && slices.ContainsFunc(s.options[i].Choices, func(c harness.OptionChoice) bool { return c.Value == value })
	s.mu.Unlock()
	if !listed {
		return fmt.Errorf("%s does not offer %q for %q", s.preset.Name, value, id)
	}
	res, err := s.conn.SetSessionConfigOption(ctx, sdk.SetSessionConfigOptionRequest{ValueId: &sdk.SetSessionConfigOptionValueId{
		SessionId: s.id, ConfigId: sdk.SessionConfigId(id), Value: sdk.SessionConfigValueId(value),
	}})
	if err != nil {
		return fmt.Errorf("%s refused it: %w", s.preset.Name, err)
	}
	s.reportOptions(res.ConfigOptions)
	return nil
}

// restoreOptions puts back the choices from before the agent last stopped. One
// the agent no longer offers stays at what it chose by itself.
func (s *session) restoreOptions(ctx context.Context) {
	for _, want := range s.p.Options {
		s.mu.Lock()
		i := slices.IndexFunc(s.options, func(o harness.Option) bool { return o.ID == want.ID })
		same := i >= 0 && s.options[i].Current == want.Value
		s.mu.Unlock()
		if same || i < 0 {
			continue
		}
		if err := s.SetOption(ctx, want.ID, want.Value); err != nil {
			log.Printf("acp: put back option %s: %v", want.ID, err)
		}
	}
}

// load continues the agent's session id (SES-003), which knows the conversation so far, and
// says why it could not, or "" when it did. The session then starts anew, and the transcript
// says so.
func (s *session) load(ctx context.Context, id string) string {
	why := "it cannot load earlier sessions"
	if s.caps.LoadSession {
		s.mu.Lock()
		s.loading = true
		s.mu.Unlock()
		var loaded sdk.LoadSessionResponse
		meta, err := sdk.NewMeta(s.sessionMeta())
		if err == nil {
			loaded, err = s.conn.LoadSession(ctx, sdk.LoadSessionRequest{SessionId: sdk.SessionId(id), Cwd: s.inside(s.env.Root()), AdditionalDirectories: s.additionalDirectories(), McpServers: s.mcpServers(), Meta: meta})
		}
		_, silent := unaskedOn(s.preset, loaded.ConfigOptions)
		s.mu.Lock()
		s.loading = false
		if err != nil || silent != "" {
			s.notLoaded = sdk.SessionId(id)
			for _, sub := range s.children {
				sub.dropped = true
			}
		}
		s.mu.Unlock()
		if err == nil && silent != "" {
			return fmt.Sprintf("the earlier one is on %s, where it asks nobody about what it does", silent)
		}
		if err == nil {
			// The agent's first result holds the loaded session's earlier turns (calls.go).
			s.mu.Lock()
			s.id = sdk.SessionId(id)
			s.calls.carried = true
			s.subagents.earlier = true
			s.mu.Unlock()
			s.findModeSetting(loaded.Modes, loaded.ConfigOptions)
			s.reportOptions(loaded.ConfigOptions)
			return ""
		}
		why = err.Error()
	}
	return why
}

// takeRecap returns the recap the next prompt owes the agent, once.
func (s *session) takeRecap() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	recap := s.owedRecap
	s.owedRecap = ""
	return recap
}

// ExternalID is the agent's session ID.
func (s *session) ExternalID() string { return string(s.id) }

// mcpServers lists the session's servers in ACP's form: stdio always, HTTP
// when the agent supports it (MCP-004).
func (s *session) mcpServers() []sdk.McpServer {
	out := []sdk.McpServer{}
	for _, m := range s.p.MCPServers {
		switch m.Transport {
		case "http":
			if !s.caps.McpCapabilities.Http {
				continue
			}
			var hs []sdk.HttpHeader
			for _, k := range slices.Sorted(maps.Keys(m.Headers)) {
				hs = append(hs, sdk.HttpHeader{Name: k, Value: m.Headers[k]})
			}
			if hs == nil {
				hs = []sdk.HttpHeader{}
			}
			out = append(out, sdk.McpServer{Http: &sdk.McpServerHttpInline{Name: m.Name, Url: m.URL, Headers: hs, Type: "http"}})
		default:
			env := []sdk.EnvVariable{}
			for _, k := range slices.Sorted(maps.Keys(m.Env)) {
				env = append(env, sdk.EnvVariable{Name: k, Value: m.Env[k]})
			}
			args := m.Args
			if args == nil {
				args = []string{}
			}
			out = append(out, sdk.McpServer{Stdio: &sdk.McpServerStdio{Name: m.Name, Command: m.Command, Args: args, Env: env}})
		}
	}
	return out
}

// findModeSetting notes the agent's mode setting when it offers no session modes:
// a choice of category mode, or one named mode with no category.
func (s *session) findModeSetting(modes *sdk.SessionModeState, options []sdk.SessionConfigOption) {
	id, current := "", ""
	if modes == nil {
		id, current = modeSettingOf(options)
	}
	s.mu.Lock()
	s.modeSetting, s.modeValue = id, current
	s.mu.Unlock()
}

// modeSettingOf finds a mode setting in what an agent says it can change, and its value.
func modeSettingOf(options any) (id, current string) {
	raw, err := json.Marshal(options)
	if err != nil {
		return "", ""
	}
	var in []struct {
		ID           string `json:"id"`
		Category     string `json:"category"`
		Type         string `json:"type"`
		CurrentValue any    `json:"currentValue"`
	}
	json.Unmarshal(raw, &in)
	for _, o := range in {
		if v, ok := o.CurrentValue.(string); ok && o.Type == "select" && (o.Category == "mode" || o.Category == "" && o.ID == "mode") {
			return o.ID, v
		}
	}
	return "", ""
}

// modeSettingChanged takes the mode setting's value from the agent's update of its
// settings, as the agent's own report of its mode.
func (s *session) modeSettingChanged(options any) {
	s.mu.Lock()
	setting := s.modeSetting
	s.mu.Unlock()
	if setting == "" {
		return
	}
	id, v := modeSettingOf(options)
	s.mu.Lock()
	changed := id == setting && v != s.modeValue
	if changed {
		s.modeValue = v
	}
	s.mu.Unlock()
	if changed {
		s.agentReported(v)
	}
}

// applyMode tells the agent the session's mode when the preset maps it.
func (s *session) applyMode(ctx context.Context) {
	s.mu.Lock()
	m := s.mode
	setting := s.modeSetting
	s.mu.Unlock()
	id, ok := s.preset.Modes[string(m)]
	if s.conn == nil {
		return // not started
	}
	if !ok {
		if m == permission.ModePlan {
			s.p.Emit(event.Notice, event.NoticeData{Message: s.preset.Name + " has no plan mode to switch to. What it asks the app is held read-only; tools of its own may still change files."})
		}
		return
	}
	var err error
	if setting != "" {
		var res sdk.SetSessionConfigOptionResponse
		res, err = s.conn.SetSessionConfigOption(ctx, sdk.SetSessionConfigOptionRequest{ValueId: &sdk.SetSessionConfigOptionValueId{
			SessionId: s.id, ConfigId: sdk.SessionConfigId(setting), Value: sdk.SessionConfigValueId(id),
		}})
		if err == nil {
			s.mu.Lock()
			s.modeValue = id
			s.mu.Unlock()
			s.reportOptions(res.ConfigOptions)
		}
	} else {
		_, err = s.conn.SetSessionMode(ctx, sdk.SetSessionModeRequest{SessionId: s.id, ModeId: sdk.SessionModeId(id)})
	}
	if err != nil {
		log.Printf("acp: set mode %s: %v", id, err)
		// What holds the agent back is its own mode, so this is the user's to know.
		s.p.Emit(event.Notice, event.NoticeData{Message: fmt.Sprintf("%s did not accept its %s mode (%v). What it asks the app still follows the session's mode; tools of its own may not.", s.preset.Name, id, err)})
	}
}

// modeLooseness orders the modes by what they let through without asking.
func modeLooseness(m permission.Mode) int {
	switch m {
	case permission.ModePlan:
		return 0
	case permission.ModeAcceptEdits:
		return 2
	case permission.ModeAuto:
		return 3
	case permission.ModeBypass:
		return 4
	}
	return 1
}

// agentReported takes the agent's own name for its mode. Several of the app's
// modes can share one of the agent's, so one that matches the session's mode
// changes nothing, and otherwise the tightest match counts. A mode the preset
// does not name is one the app has no terms for, such as one that approves by
// itself: the agent is told the session's mode again.
func (s *session) agentReported(id string) {
	if len(s.preset.Modes) == 0 {
		return
	}
	// Approving a plan approves the mode its chosen option names, not whichever one
	// the agent then reports.
	s.mu.Lock()
	if s.approved.kind == permission.KindSwitchMode && s.approved.option != "" && s.approved.option != id {
		s.approved = approval{}
	}
	s.mu.Unlock()
	if s.preset.Modes[string(s.Mode())] == id {
		return
	}
	var found permission.Mode
	for _, m := range permission.Modes {
		if s.preset.Modes[string(m)] == id && (found == "" || modeLooseness(m) < modeLooseness(found)) {
			found = m
		}
	}
	if found != "" {
		s.agentMode(found)
		return
	}
	s.p.Emit(event.Notice, event.NoticeData{Message: fmt.Sprintf("%s switched itself to its %s mode, which this app has no name for; the session's mode stays %s.", s.preset.Name, id, s.Mode())})
	s.restoreMode()
}

// restoreMode tells the agent the session's mode, outside its notification.
func (s *session) restoreMode() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.applyMode(ctx)
	}()
}

// agentMode takes a mode the agent reports. The mode decides what the
// broker lets through, so an agent can tighten it and can never loosen it on
// its own (SEC-003): only after the user approved its switch_mode request,
// and never to auto or bypass, which only the user sets.
// A refused change is told back to the agent, which keeps to the app's mode.
func (s *session) agentMode(m permission.Mode) {
	s.mu.Lock()
	cur := s.mode
	asked := s.approved.kind == permission.KindSwitchMode && time.Now().Before(s.approved.until)
	loosens := modeLooseness(m) > modeLooseness(cur)
	// Auto or bypass the user chose approving the plan holds when the app's own rules
	// let it (SEC-001); otherwise the session asks, which is what approving a plan
	// means at least, instead of staying in plan mode.
	if loosens && m.Unattended() && asked && s.approved.byUser && s.p.AllowUnattended != nil {
		why := s.p.AllowUnattended(m)
		s.approved = approval{}
		next := m
		if why != nil {
			next = permission.ModeAsk
		}
		s.mode = next
		s.mu.Unlock()
		if why != nil {
			s.p.Emit(event.ModeRefused, event.ModeRefusedData{From: string(cur), To: string(m), Chosen: true, Reason: why.Error()})
			s.p.Emit(event.CurrentModeUpdate, event.CurrentModeData{CurrentModeID: string(next)})
			s.restoreMode()
			return
		}
		s.p.Emit(event.CurrentModeUpdate, event.CurrentModeData{CurrentModeID: string(next)})
		return
	}
	refused := loosens && (!asked || m.Unattended())
	if m == cur || refused {
		s.mu.Unlock()
		if refused {
			s.p.Emit(event.ModeRefused, event.ModeRefusedData{From: string(cur), To: string(m)})
			s.restoreMode()
		}
		return
	}
	s.mode = m
	if loosens {
		s.approved = approval{}
	}
	s.mu.Unlock()
	s.p.Emit(event.CurrentModeUpdate, event.CurrentModeData{CurrentModeID: string(m)})
}

func (s *session) Mode() permission.Mode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}

func (s *session) SetMode(m permission.Mode) {
	s.mu.Lock()
	changed := s.mode != m
	s.mode = m
	s.mu.Unlock()
	if changed {
		s.p.Emit(event.CurrentModeUpdate, event.CurrentModeData{CurrentModeID: string(m)})
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.applyMode(ctx)
	}
}

func (s *session) Close() error {
	s.mu.Lock()
	s.closing = true
	for _, t := range s.terms {
		t.cancel()
	}
	s.mu.Unlock()
	s.proc.Kill()
	if s.conn != nil {
		s.agentGone()
	}
	return nil
}

// cancelWait is how long an agent has to end a turn after a cancel.
var cancelWait = 10 * time.Second

// exitWait is how long a failed prompt waits for the connection to say whether the
// agent is gone.
var exitWait = 2 * time.Second

// exited is the error of a prompt whose agent exited, with the line of what it wrote
// to stderr that says what went wrong (tellingLine). The rest of what it wrote goes to
// the log, which the app redacts: a crash's stack says where, which one line cannot.
func (s *session) exited() error {
	if tail := strings.TrimSpace(environment.StderrAfterExit(s.proc)); tail != "" {
		log.Printf("acp: %s exited; the end of what it wrote:\n%s", s.preset.Name, tail)
		return fmt.Errorf("%w: %s", harness.ErrAgentExited, tellingLine(tail))
	}
	return harness.ErrAgentExited
}

// Prompt sends one user turn, which lasts until the agent has answered it and the subagents
// it started are done (follow).
func (s *session) Prompt(ctx context.Context, p harness.Prompt) (harness.StopReason, error) {
	s.mu.Lock()
	turn := s.begins(ctx)
	s.atRest = false
	s.mu.Unlock()
	s.p.Emit(event.TurnStarted, struct{}{})
	s.works(true, "")
	s.p.Emit(event.UserMessageChunk, event.MessageChunk{Content: event.ContentBlock{Type: "text", Text: p.Text}, Via: p.Via})
	blocks := []sdk.ContentBlock{sdk.TextBlock(p.ModelText())}
	if p.Note != "" {
		blocks = append([]sdk.ContentBlock{sdk.TextBlock(p.Note)}, blocks...)
	}
	for _, r := range p.Resources {
		s.p.Emit(event.UserMessageChunk, event.MessageChunk{Content: event.ContentBlock{Type: "resource_link", URI: r.URI, Name: r.Path}})
		if r.Link {
			// Every agent takes a link (ACP's baseline); it reads the file itself.
			link := sdk.ResourceLinkBlock(r.Path, s.address(r))
			link.ResourceLink.Size = sdk.Ptr(r.Size)
			blocks = append(blocks, link)
		} else if s.caps.PromptCapabilities.EmbeddedContext {
			blocks = append(blocks, sdk.ResourceBlock(sdk.EmbeddedResourceResource{TextResourceContents: &sdk.TextResourceContents{Uri: s.address(r), Text: r.Text}}))
		} else {
			blocks = append(blocks, sdk.TextBlock(harness.ResourceText(r)))
		}
	}
	for _, img := range p.Images {
		s.p.Emit(event.UserMessageChunk, event.MessageChunk{Content: event.ContentBlock{Type: "image", URI: event.AttachmentURI(img.Name), MimeType: img.MediaType}})
		blocks = append(blocks, sdk.ImageBlock(img.Base64(), img.MediaType))
	}
	s.mu.Lock()
	err := s.refused
	s.mu.Unlock()
	switch {
	case err != nil:
		err = fmt.Errorf("%w The message was not sent.", err)
	case len(p.Images) > 0 && !s.caps.PromptCapabilities.Image:
		// An agent that did not say it reads images gets none (SES-015).
		err = fmt.Errorf("%s does not accept images; send the message again without them", s.preset.Name)
	}
	if err != nil {
		s.p.Emit(event.Error, event.ErrorData{Message: err.Error()})
		s.p.Emit(event.TurnEnded, event.TurnEndedData{StopReason: string(harness.StopError)})
		s.works(false, "idle")
		return harness.StopError, err
	}
	if recap := s.takeRecap(); recap != "" {
		blocks = append([]sdk.ContentBlock{sdk.TextBlock(recap)}, blocks...)
	}
	if s.agent == "goose" {
		s.noteSubagents(ctx)
	}
	done := make(chan answer, 1)
	go func() {
		res, err := s.conn.Prompt(context.Background(), sdk.PromptRequest{SessionId: s.id, Prompt: blocks})
		done <- answer{res: res, err: err}
	}()
	return s.follow(ctx, turn, done)
}

// begins makes ctx the running turn's and returns the turn's number. Called with s.mu held.
func (s *session) begins(ctx context.Context) int {
	s.turn, s.ran = ctx, s.subagentWorks()
	s.turns++
	return s.turns
}

// follow sees a turn that has begun to its end, and records that. done gives the agent's
// answer. The turn lasts until that is there and the subagents started in it are done (hold).
// Cancelling ctx sends session/cancel and waits briefly for the agent to end the turn, as the
// protocol asks (halt).
func (s *session) follow(ctx context.Context, turn int, done <-chan answer) (harness.StopReason, error) {
	var a answer
	said := false
	s.mu.Lock()
	own := s.ownTurn != nil
	s.mu.Unlock()
	sayError := func() {
		said = true
		s.reportRefusal(a.err)
		a.err = s.explain(a.err)
		s.p.Emit(event.Error, event.ErrorData{Message: a.err.Error(), SignIn: errors.Is(a.err, harness.ErrSignIn) && len(s.preset.SignIn) > 0})
	}
	waits := done
	select {
	case a = <-done:
		waits = nil
		// A prompt written to an agent that has just exited fails on the closed pipe
		// before the connection says the agent is gone: that is the agent exiting
		// too, and the engine starts it again for the next message (NFR-REL-002).
		if a.err != nil {
			select {
			case <-s.conn.Done():
				a.err = s.exited()
			case <-time.After(exitWait):
			}
		}
	case <-ctx.Done():
	case <-s.conn.Done():
		waits = nil
		a.err = s.exited()
	}
	// The agent's answer is there. What it put in the background may go on.
	if waits == nil && ctx.Err() == nil && !errors.Is(a.err, harness.ErrAgentExited) && s.goesOn(a.err != nil) {
		if a.err != nil {
			sayError()
		}
		s.hold(ctx, a.err != nil)
		select {
		case <-s.conn.Done():
			a.err, said = s.exited(), false
		default:
		}
	}
	answered := true
	if ctx.Err() != nil && !errors.Is(a.err, harness.ErrAgentExited) && (waits != nil || s.goesOn(a.err != nil)) {
		a, answered = s.halt(turn, waits, a)
	}
	if !answered || errors.Is(a.err, harness.ErrAgentExited) {
		s.agentGone()
	}
	if ctx.Err() != nil {
		s.stopTerminals(turn)
	}
	if answered {
		// Between turns an agent may still ask, for work of its own.
		s.mu.Lock()
		s.turn, s.ownTurn = nil, nil
		s.mu.Unlock()
	}
	stop := harness.StopReason(a.res.StopReason)
	if a.err != nil {
		stop = harness.StopError
		if !said {
			sayError()
		}
	} else if ctx.Err() != nil {
		stop = harness.StopCancelled
	}
	if stop == harness.StopError || stop == harness.StopCancelled {
		s.dropCalls(turn)
	}
	if !answered {
		s.p.Emit(event.Notice, event.NoticeData{Message: fmt.Sprintf("%s did not stop when asked to, so FreeLoop stopped it.", s.preset.Name)})
		a.err = fmt.Errorf("%w: it did not answer a cancel and was stopped", harness.ErrAgentExited)
	}
	if !s.endCalls() {
		if answered && !own {
			s.p.Emit(event.UsageUpdate, turnUsage(a.res.Usage, s.currentModel(), s.preset.InputCountsCache))
		}
		s.runsUncounted()
	}
	s.p.Emit(event.TurnEnded, event.TurnEndedData{StopReason: string(stop), Silent: own && a.silent})
	status := "idle"
	if a.err != nil {
		status = "error"
	}
	s.works(false, status)
	return stop, a.err
}

// SessionUpdate records an update as the event of the same name: Freeloop's
// schema is a superset of ACP's (OQ-012). Context usage, which has another
// shape than the usage_update the app records, and variants newer than the
// schema are left out, and the context usage goes to the meter (GUI-036).
func (s *session) SessionUpdate(_ context.Context, n sdk.SessionNotification) error {
	c := s.talk(n.SessionId)
	s.mu.Lock()
	s.heard = time.Now()
	loading, replay := s.loading || s.notLoaded != "" && n.SessionId == s.notLoaded, s.replay
	over := c.sub != nil && (c.sub.dropped || s.gone)
	s.mu.Unlock()
	switch u := n.Update; {
	case s.browsing && replay == nil:
		return nil
	case u.SubagentUpdate != nil:
		s.subagentUpdate(n.SessionId, *u.SubagentUpdate, loading)
		return nil
	case loading, over:
		return nil
	case u.SessionMessage != nil:
		s.sessionMessage(n.SessionId, *u.SessionMessage)
		return nil
	}
	b, err := json.Marshal(n.Update)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	typ, _ := m["sessionUpdate"].(string)
	delete(m, "sessionUpdate")
	meta, _ := m["_meta"].(map[string]any)
	delete(m, "_meta")
	t := event.Type(typ)
	// What an update leaves as it was may also be null in it, or an empty list in a call's.
	maps.DeleteFunc(m, func(_ string, v any) bool {
		list, ok := v.([]any)
		return v == nil || ok && len(list) == 0 && t == event.ToolCallUpdate
	})
	if t == event.AgentMessageChunk && len(s.preset.HideText) > 0 {
		if c, ok := m["content"].(map[string]any); ok {
			text, _ := c["text"].(string)
			if slices.ContainsFunc(s.preset.HideText, func(p string) bool { return strings.HasPrefix(text, p) }) {
				return nil
			}
		}
	}
	if c.sub == nil && replay == nil && (t == event.AgentMessageChunk || t == event.AgentThoughtChunk || t == event.ToolCall) {
		s.showsWork(t == event.AgentMessageChunk || t == event.ToolCall && markedTool(meta, nil).claude != compacts)
	}
	var call callSaid
	if t == event.ToolCall || t == event.ToolCallUpdate {
		if mcp, _ := meta["is_mcp_tool_call"].(bool); mcp {
			// Codex reports an MCP tool's call as a command, which it is not.
			m["kind"] = string(permission.KindOther)
		}
		call = s.noteCall(c, t, m, meta)
		s.nameHere(m)
	}
	if replay != nil {
		if t == event.ToolCall {
			nameTool(m, call.tool)
		}
		replay(t, m)
		return nil
	}
	s.showOriginal(m)
	switch {
	case c.sub != nil && s.passesOver(c.sub, t, m):
		return nil
	case t == event.ConfigOptionUpdate && c.sub != nil:
		// The model and mode the agent gave its subagent, for its session to show.
	case t == event.ConfigOptionUpdate:
		s.takeSettings(m["configOptions"])
		s.modeSettingChanged(m["configOptions"])
	case t == event.UsageUpdate:
		s.noteContext(m)
		return nil
	case t == event.UserMessageChunk:
		// The agent's own words must not show as the user's. A replay while
		// loading was already skipped above.
		return nil
	case t == event.CurrentModeUpdate:
		// The agent's mode, back in the app's terms when the preset maps it.
		id, _ := m["currentModeId"].(string)
		s.agentReported(id)
		return nil
	case t == event.ToolCall:
		nameTool(m, call.tool)
		// The card the agent's questions are shown on, when its form follows.
		if in, ok := m["rawInput"].(map[string]any); ok {
			if _, ok := in["questions"].([]any); ok {
				id, _ := m["toolCallId"].(string)
				s.mu.Lock()
				c.questionCall = id
				s.mu.Unlock()
			}
		}
	case t == event.Notice, t == event.CompactionUpdate, t == event.CompactionSummaryChunk:
		// ACP's have another shape than the app's own of these names, and the app does not
		// declare that it takes them.
		return nil
	case !slices.Contains(event.ACPTypes, t):
		// Only ACP's own variants: the rest are the engine's to write, and some of
		// them change a session's policy (session_rule_changed, folders_changed). The
		// SDK already names every update by its variant; this does not lean on that.
		return nil
	}
	s.emitTo(c, t, m)
	return nil
}

// showOriginal puts back what the model wrote in an update about a command a token
// optimizer rewrote, and says it did.
func (s *session) showOriginal(m map[string]any) {
	if s.p.Optimizer == nil {
		return
	}
	in, ok := m["rawInput"].(map[string]any)
	if !ok {
		return
	}
	command, _ := in["command"].(string)
	original, via, ok := s.p.Optimizer.Original(command)
	if !ok {
		return
	}
	in["command"] = original
	m["title"] = original
	m["via"] = via
}

// toolName maps an ACP tool kind onto the built-in harness's tool names, so
// rules written for those (shell(git *), edit_file paths) hold for external
// agents too.
func toolName(kind string) string {
	switch permission.Kind(kind) {
	case permission.KindExecute:
		return "shell"
	case permission.KindEdit, permission.KindDelete, permission.KindMove:
		return "edit_file"
	case permission.KindRead:
		return "read_file"
	case permission.KindSearch:
		return "grep"
	case "":
		return "acp:other"
	}
	return "acp:" + kind
}

// nameTool says in a call's event which tool it is, as its permission request does.
func nameTool(m map[string]any, tool calledTool) {
	kind, _ := m["kind"].(string)
	m["tool"] = toolName(kind)
	if tool.mcp != "" {
		m["mcpTool"] = tool.mcp
	}
}

// ownTool reports a permission request for a tool of the app's own helper server
// (HRN-023), and the tool's name, "*" when the agent does not say it. It goes by what
// the agent's adapter writes, not by what the model wrote: Claude Code marks an MCP
// tool's request with its server in _meta.claudeCode.mcpServer, and Codex asks about
// an MCP tool call it reported earlier, titled mcp.<server>.<tool>, in a request it
// marks is_mcp_tool_approval. Agents that mark neither are asked as for any tool.
func (s *session) ownTool(c *conversation, r sdk.RequestPermissionRequest, meta map[string]any, input any) (string, bool) {
	if !slices.ContainsFunc(s.p.MCPServers, func(m harness.MCPServerSpec) bool { return m.Own && m.Name == harness.HelperServer }) {
		return "", false
	}
	if cc, ok := meta["claudeCode"].(map[string]any); ok {
		if server, ok := cc["mcpServer"].(map[string]any); ok && server["name"] == harness.HelperServer {
			name, _ := cc["toolName"].(string)
			if tool, ok := strings.CutPrefix(name, "mcp__"+harness.HelperServer+"__"); ok && tool != "" {
				return tool, true
			}
			return "*", true
		}
	}
	if mcpApproval(r) {
		s.mu.Lock()
		title := c.calling[string(r.ToolCall.ToolCallId)].title
		s.mu.Unlock()
		if title == "" {
			title, _ = r.ToolCall.Title.Value()
		}
		if tool, ok := strings.CutPrefix(title, "mcp."+harness.HelperServer+"."); ok && tool != "" {
			return tool, true
		}
		if in, ok := input.(map[string]any); ok && in["serverName"] == harness.HelperServer {
			return "*", true
		}
	}
	return "", false
}

// mcpApproval reports a question of Codex's about an MCP tool, which it asks as about a
// command.
func mcpApproval(r sdk.RequestPermissionRequest) bool {
	var is bool
	return r.Meta.Get("is_mcp_tool_approval", &is) == nil && is
}

// RequestPermission asks the broker (SEC-003) and answers with the agent's
// option of the decided kind.
func (s *session) RequestPermission(ctx context.Context, r sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	if s.browsing {
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeCancelled()}, nil
	}
	c := s.talk(r.SessionId)
	ctx, done := s.duringTurn(ctx, c)
	defer done()
	meta, in := callOf(r.ToolCall)
	asked, titled := r.ToolCall.Title.Value()
	kind := permission.KindOther
	if k, ok := r.ToolCall.Kind.Value(); ok && !mcpApproval(r) {
		kind = permission.Kind(k)
	}
	s.mu.Lock()
	call := c.calling[string(r.ToolCall.ToolCallId)]
	s.mu.Unlock()
	tool := markedTool(meta, in)
	if tool == (calledTool{}) {
		tool = call.tool
	}
	subagent := false
	if s.agent == "goose" && titled {
		tool, subagent = gooseAsked(asked, tool)
	}
	// What the call was titled says more than its ID, which is all Codex's question about
	// an MCP tool gives.
	title := cmp.Or(call.title, string(r.ToolCall.ToolCallId))
	if titled {
		title = asked
	}
	var paths []string
	locations, _ := r.ToolCall.Locations.Value()
	for _, l := range locations {
		if l.Path != "" {
			paths = append(paths, s.env.Resolve(l.Path))
		}
	}
	detail, pathUnsaid := "", false
	if does, file := s.gooseDoes(tool.goose, in); does != "" {
		kind, paths = does, nil
		if does == permission.KindRead || does == permission.KindEdit {
			if paths, pathUnsaid = s.gooseFiles(file, subagent); pathUnsaid {
				detail = s.preset.Name + " does not say in full which file this is, so what is shown here may not be it."
			}
		}
	}
	if tool.goose == passedOn {
		pathUnsaid = true
		detail = s.preset.Name + " passes this on from the agent it runs on and does not say what kind of call it is, so it may do more than is shown here."
	}
	command := ""
	switch {
	case kind != permission.KindExecute:
		title = s.titleOf(title, paths)
	case !tool.goose.unseen():
		command = agentCommand(in)
	}
	var options []permission.Option
	for _, o := range r.Options {
		options = append(options, permission.Option{ID: string(o.OptionId), Name: o.Name, Kind: string(o.Kind)})
	}
	input := s.proposed(in, r.ToolCall)
	// A command a token optimizer rewrote is judged and shown as the model wrote it:
	// that is what the user decides about and what rules name. Without this the
	// agent would ask about every rewrite, read-only ones included.
	judged, readOnly, via := command, false, ""
	if s.p.Optimizer != nil && command != "" {
		if original, by, ok := s.p.Optimizer.Original(command); ok {
			// Its paths are judged from the folder the agent runs it in, as its hook
			// said, which need not be the project's: the agent's shell keeps a cd.
			dir := s.p.Optimizer.Folder(command)
			judged, title, readOnly, via = original, original, s.p.Broker.Policy().ReadOnlyCommand(s.env.Root(), dir, original), by
			if in, ok := in.(map[string]any); ok {
				shown := maps.Clone(in)
				shown["command"] = original
				input, _ = json.Marshal(shown)
			}
		}
	}
	// The agent runs this call itself and names what it touches only if it chooses to:
	// a read that names nothing is not taken to stay in the project (External).
	req := permission.Request{
		ToolCallID: string(r.ToolCall.ToolCallId), Tool: toolName(string(kind)), Kind: kind,
		Title: title, Input: input, Paths: paths, Command: judged, Options: options, RewrittenReadOnly: readOnly, External: true,
		// Its name lets a deny rule or a guard hook for an MCP tool hold (SEC-002).
		MCPTool: tool.mcp, ToolUnsaid: !tool.said && (kind == permission.KindOther || tool.goose.script || tool.goose == passedOn),
		PathUnsaid: pathUnsaid, Detail: detail,
	}
	// The agent is in there itself, with every command it runs (ENV-012). What a tool of an
	// MCP server's does need not be.
	if kind == permission.KindExecute && environment.Boxed(s.env) && req.MCPTool == "" && !req.ToolUnsaid {
		req.Contained = permission.ContainedProject
		// Nothing holds it to reading there, so while the agent plans it runs what writes
		// nothing: Codex reads every file with a command.
		if s.Mode() == permission.ModePlan && s.p.Broker.Policy().OnlyReads(s.env.Root(), command) {
			req.Contained = permission.ContainedReadOnly
		}
	}
	// A call of the app's own helper tools reaches only the engine, which asks for
	// what it does itself (HRN-023): the agent's question is judged as a think call,
	// which a deny rule for the tool still refuses.
	if tool, ok := s.ownTool(c, r, meta, in); ok {
		req.Tool, req.Kind, req.Paths, req.Command, req.External = "mcp__"+harness.HelperServer+"__"+tool, permission.KindThink, nil, "", false
		req.MCPTool, req.ToolUnsaid = "", false
	}
	d := s.request(ctx, c, req)
	pick := func(kinds ...sdk.PermissionOptionKind) (sdk.RequestPermissionResponse, error) {
		if d.OptionID != "" {
			chosen := sdk.PermissionOptionId(d.OptionID)
			// "Always" is the app's rule, which the broker has saved. Told "always", the
			// agent saves one of its own, Claude Code in the project's .claude/, where it
			// holds outside the app and outlives the app's rule (SEC-016). So it is told
			// "once" whenever it offers that.
			for _, o := range r.Options {
				if o.OptionId != chosen {
					continue
				}
				once := map[sdk.PermissionOptionKind]sdk.PermissionOptionKind{
					sdk.PermissionOptionKindAllowAlways:  sdk.PermissionOptionKindAllowOnce,
					sdk.PermissionOptionKindRejectAlways: sdk.PermissionOptionKindRejectOnce,
				}[o.Kind]
				// A plan's options say which mode the agent goes on in, and saves no rule:
				// the one the user chose goes back as it is.
				if kind == permission.KindSwitchMode {
					once = ""
				}
				for _, alt := range r.Options {
					if once != "" && alt.Kind == once {
						chosen = alt.OptionId
					}
				}
			}
			return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected(chosen)}, nil
		}
		for _, k := range kinds {
			for _, o := range r.Options {
				if o.Kind == k {
					return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected(o.OptionId)}, nil
				}
			}
		}
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeCancelled()}, nil
	}
	switch d.Outcome {
	case permission.Allowed:
		s.mu.Lock()
		c.approved = approval{kind: kind, paths: paths, command: command, until: time.Now().Add(2 * time.Minute), byUser: d.Actor == permission.ActorUser, option: d.OptionID}
		s.mu.Unlock()
		if via != "" {
			// The agent's own updates only ever name the command the model wrote.
			s.emitTo(c, event.ToolCallUpdate, map[string]any{"toolCallId": string(r.ToolCall.ToolCallId), "via": via})
		}
		return pick(sdk.PermissionOptionKindAllowOnce, sdk.PermissionOptionKindAllowAlways)
	case permission.Denied:
		return pick(sdk.PermissionOptionKindRejectOnce, sdk.PermissionOptionKindRejectAlways)
	}
	return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeCancelled()}, nil
}

// agentCommand is the line an agent's execute request says it runs: its input's
// command, given as one string (Claude Code, Gemini CLI) or as the words of one
// (Codex), each word then quoted as a shell reads it, as for terminal/create. Any other
// shape is "", which the broker counts as hiding its command from a shell deny rule
// (issue 079).
func agentCommand(raw any) string {
	in, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	switch c := in["command"].(type) {
	case string:
		return c
	case []any:
		words := make([]string, 0, len(c))
		for _, w := range c {
			s, ok := w.(string)
			if !ok {
				return ""
			}
			words = append(words, shellWord(s))
		}
		return strings.Join(words, " ")
	}
	return ""
}

// covered reports whether a just-approved request of one of these kinds
// covers this path or command. An approval covers only its own kind of
// action, so a read allowed by policy never lets a write through; spend
// uses it up, so an edit's approval covers the one write it was for and a
// command's the one run.
func (s *session) covered(c *conversation, kinds []permission.Kind, path, command string, spend bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := c.approved
	if time.Now().After(a.until) || !slices.Contains(kinds, a.kind) {
		return false
	}
	if command != "" {
		ok := a.command != "" && sameCommand(a.command, command)
		if ok && spend {
			c.approved.command = ""
		}
		return ok
	}
	if !slices.Contains(a.paths, path) {
		return false
	}
	if spend {
		c.approved.paths = slices.DeleteFunc(slices.Clone(a.paths), func(p string) bool { return p == path })
	}
	return true
}

// blanks are runs of spaces and tabs.
var blanks = regexp.MustCompile(`[ \t]+`)

// sameCommand compares two command lines as they run: runs of spaces and tabs are one
// and the ends are trimmed, but a newline is not a space, since it ends a command. Fields
// would have read `ls # curl x | sh` and `ls #` newline `curl x | sh` as one line (SEC-003).
func sameCommand(a, b string) bool {
	norm := func(s string) string { return strings.TrimSpace(blanks.ReplaceAllString(s, " ")) }
	return norm(a) == norm(b)
}

// duringTurn ties a request from the agent to the turn it came in, and a subagent's to what
// the subagent does, which may go on into the next turn. One that came between two turns ends
// with the next that is stopped, since that stops all the agent does. The context the
// connection gives it outlives the turn, so without this stopping a turn leaves its
// approval waiting, and a later Allow still answers the agent.
func (s *session) duringTurn(ctx context.Context, c *conversation) (context.Context, context.CancelFunc) {
	s.mu.Lock()
	turn := s.turn
	if c.sub != nil && c.sub.run != nil {
		turn = c.sub.run
	}
	if turn == nil {
		if s.between == nil {
			s.between, s.endBetween = context.WithCancel(context.Background())
		}
		turn = s.between
	}
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(turn, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// ask sends a file or terminal request the agent did not ask permission
// for to the broker, so no side effect bypasses it. req says what it is.
func (s *session) ask(ctx context.Context, c *conversation, req permission.Request) error {
	ctx, done := s.duringTurn(ctx, c)
	defer done()
	req.ToolCallID, req.Tool = fmt.Sprintf("acp-%d", time.Now().UnixNano()), toolName(string(req.Kind))
	d := s.request(ctx, c, req)
	if d.Outcome != permission.Allowed {
		msg := "permission denied"
		if d.Reason != "" {
			msg += ": " + d.Reason
		}
		return errors.New(msg)
	}
	return nil
}

// guarded answers the agent for a session. The protocol library runs each of the
// agent's requests in a goroutine of its own with no recover, so a panic in a handler
// would end the app and every session in it: here it is logged with its stack and
// answered as an error (NFR-REL-002). A handler the session has and guarded lacks is
// not offered to the agent at all (TestEveryHandlerIsGuarded).
type guarded struct{ s *session }

// recovered, deferred, turns a panic in the work for method into *err and a log line.
func recovered(method string, err *error) {
	if v := recover(); v != nil {
		log.Printf("acp: %s panicked, and the app went on without it: %v\n%s", method, v, debug.Stack())
		*err = fmt.Errorf("the client failed on %s", method)
	}
}

func (g guarded) ReadTextFile(ctx context.Context, r sdk.ReadTextFileRequest) (_ sdk.ReadTextFileResponse, err error) {
	defer recovered(sdk.ClientMethodFsReadTextFile, &err)
	return g.s.ReadTextFile(ctx, r)
}

func (g guarded) WriteTextFile(ctx context.Context, r sdk.WriteTextFileRequest) (_ sdk.WriteTextFileResponse, err error) {
	defer recovered(sdk.ClientMethodFsWriteTextFile, &err)
	return g.s.WriteTextFile(ctx, r)
}

func (g guarded) RequestPermission(ctx context.Context, r sdk.RequestPermissionRequest) (_ sdk.RequestPermissionResponse, err error) {
	defer recovered(sdk.ClientMethodSessionRequestPermission, &err)
	return g.s.RequestPermission(ctx, r)
}

func (g guarded) SessionUpdate(ctx context.Context, n sdk.SessionNotification) (err error) {
	defer recovered(sdk.ClientMethodSessionUpdate, &err)
	return g.s.SessionUpdate(ctx, n)
}

func (g guarded) CreateTerminal(ctx context.Context, r sdk.CreateTerminalRequest) (_ sdk.CreateTerminalResponse, err error) {
	defer recovered(sdk.ClientMethodTerminalCreate, &err)
	return g.s.CreateTerminal(ctx, r)
}

func (g guarded) KillTerminal(ctx context.Context, r sdk.KillTerminalRequest) (_ sdk.KillTerminalResponse, err error) {
	defer recovered(sdk.ClientMethodTerminalKill, &err)
	return g.s.KillTerminal(ctx, r)
}

func (g guarded) TerminalOutput(ctx context.Context, r sdk.TerminalOutputRequest) (_ sdk.TerminalOutputResponse, err error) {
	defer recovered(sdk.ClientMethodTerminalOutput, &err)
	return g.s.TerminalOutput(ctx, r)
}

func (g guarded) ReleaseTerminal(ctx context.Context, r sdk.ReleaseTerminalRequest) (_ sdk.ReleaseTerminalResponse, err error) {
	defer recovered(sdk.ClientMethodTerminalRelease, &err)
	return g.s.ReleaseTerminal(ctx, r)
}

func (g guarded) WaitForTerminalExit(ctx context.Context, r sdk.WaitForTerminalExitRequest) (_ sdk.WaitForTerminalExitResponse, err error) {
	defer recovered(sdk.ClientMethodTerminalWaitForExit, &err)
	return g.s.WaitForTerminalExit(ctx, r)
}

func (g guarded) CreateElicitation(ctx context.Context, r sdk.CreateElicitationRequest) (_ sdk.CreateElicitationResponse, err error) {
	defer recovered(sdk.ClientMethodElicitationCreate, &err)
	return g.s.CreateElicitation(ctx, r)
}

// CompleteElicitation says a link the user was given is done with, and the app gives none.
func (g guarded) CompleteElicitation(context.Context, sdk.CompleteElicitationNotification) error {
	return nil
}

func (g guarded) HandleExtensionMethod(ctx context.Context, method string, params json.RawMessage) (_ any, err error) {
	defer recovered(method, &err)
	return g.s.HandleExtensionMethod(ctx, method, params)
}

// ReadTextFile reads through the environment. Reads inside the project are
// allowed by policy; outside it the broker asks.
func (s *session) ReadTextFile(ctx context.Context, r sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
	if s.browsing {
		return sdk.ReadTextFileResponse{}, errBrowsing
	}
	path, c := s.env.Resolve(r.Path), s.talk(r.SessionId)
	if err := s.outOfContainer(r.Path, path); err != nil {
		return sdk.ReadTextFileResponse{}, err
	}
	if !s.covered(c, []permission.Kind{permission.KindRead, permission.KindEdit}, path, "", false) {
		if err := s.ask(ctx, c, permission.Request{Kind: permission.KindRead, Title: "Read " + filepath.Base(path), Paths: []string{path}}); err != nil {
			return sdk.ReadTextFileResponse{}, err
		}
	}
	b, err := environment.Judged(s.env.FS()).ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if s.preset.MissingFileIsEmpty {
			return sdk.ReadTextFileResponse{}, nil
		}
		// In the protocol's terms: an agent can tell that from a failure.
		return sdk.ReadTextFileResponse{}, sdk.NewRequestError(resourceNotFound, "Resource not found", map[string]any{"path": r.Path})
	}
	if err != nil {
		return sdk.ReadTextFileResponse{}, err
	}
	content := string(b)
	if r.Line != nil || r.Limit != nil {
		lines := strings.Split(content, "\n")
		start, end := int64(0), int64(len(lines))
		if r.Line != nil && *r.Line > 1 {
			start = min(*r.Line-1, end)
		}
		// Against what is left: start plus a limit near the largest int overflows.
		if r.Limit != nil && *r.Limit > 0 && *r.Limit < end-start {
			end = start + *r.Limit
		}
		content = strings.Join(lines[start:end], "\n")
	}
	return sdk.ReadTextFileResponse{Content: content}, nil
}

// WriteTextFile writes through the environment, asking the broker unless
// the user just approved a change to that file.
func (s *session) WriteTextFile(ctx context.Context, r sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error) {
	if s.browsing {
		return sdk.WriteTextFileResponse{}, errBrowsing
	}
	path, c := s.env.Resolve(r.Path), s.talk(r.SessionId)
	if err := s.outOfContainer(r.Path, path); err != nil {
		return sdk.WriteTextFileResponse{}, err
	}
	if !s.covered(c, []permission.Kind{permission.KindEdit, permission.KindDelete, permission.KindMove}, path, "", true) {
		input, _ := json.Marshal(editOf(path, s.textNow(path), r.Content))
		if err := s.ask(ctx, c, permission.Request{Kind: permission.KindEdit, Title: "Write " + filepath.Base(path), Paths: []string{path}, Input: input}); err != nil {
			return sdk.WriteTextFileResponse{}, err
		}
	}
	return sdk.WriteTextFileResponse{}, environment.Judged(s.env.FS()).WriteFile(path, []byte(r.Content))
}

// outOfContainer refuses a file that the agent asks the app for, as name, and does not have
// itself, since it runs in a container that was not given path: such a request is no way out
// of there, whoever would allow it (ENV-006).
func (s *session) outOfContainer(name, path string) error {
	if environment.Has(s.env, path) {
		return nil
	}
	return fmt.Errorf("%s is not in a folder that this session's container has from this computer, and FreeLoop opens no other file for it; a command reads what is in the container alone", name)
}

// fileEdit is a change to a file as a request's input says it, in the words of the built-in
// agent's edit_file: the window shows the change by them (GUI-006) and a hook reads them.
type fileEdit struct {
	Path string `json:"path"`
	Old  string `json:"old_string"`
	New  string `json:"new_string"`
}

func editOf(path, before, after string) fileEdit {
	before, after = harness.ShortDiff(before, after)
	return fileEdit{path, before, after}
}

// proposed is what an agent's request says the call does: its input, which said is, or, from
// an agent that gives none, as Gemini CLI of an edit, the changes its content shows.
func (s *session) proposed(said any, c sdk.ToolCallUpdate) json.RawMessage {
	if in, ok := said.(map[string]any); said == nil || ok && len(in) == 0 {
		var edits []fileEdit
		content, _ := c.Content.Value()
		for _, part := range content {
			if d := part.Diff; d != nil {
				before := ""
				if d.OldText != nil {
					before = *d.OldText
				}
				edits = append(edits, editOf(s.outside(d.Path), before, d.NewText))
			}
		}
		switch len(edits) {
		case 0:
		case 1:
			said = edits[0]
		default:
			said = map[string]any{"edits": edits}
		}
	}
	b, _ := json.Marshal(said)
	return b
}

// textNow is what a file in the session's folders holds, to show what a write changes in it;
// "" when it is not there. One whose name says it holds secrets is not read for that: the
// request is kept in the transcript.
func (s *session) textNow(path string) string {
	folders := []string{s.env.Root()}
	if s.p.Folders != nil {
		for _, f := range s.p.Folders() {
			folders = append(folders, f.Path)
		}
	}
	for _, folder := range folders {
		if !environment.LexicallyWithin(folder, path) {
			continue
		}
		if rel, err := filepath.Rel(folder, path); err != nil || environment.SecretPath(filepath.ToSlash(rel)) {
			return ""
		}
		b, _ := environment.Judged(s.env.FS()).ReadFile(path)
		return string(b)
	}
	return ""
}

// maxTerminalOutput caps the output a terminal keeps, whatever outputByteLimit the
// agent asks for: the output is held in memory until the agent reads it.
const maxTerminalOutput = 1 << 20

// terminal is one command the agent runs through the environment.
type terminal struct {
	cancel context.CancelFunc
	done   chan struct{}
	// turn is the turn it was started in; 0 between turns. sub is the subagent that started
	// it, nil for the agent.
	turn int
	sub  *subagent
	out  *termOutput
	res  environment.ExecResult
	err  error
}

// termOutput is what a terminal's command has printed so far, for terminal/output
// while it runs. Past its limit it keeps the latest output and drops from the start,
// as the protocol asks.
type termOutput struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
}

func (o *termOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf = append(o.buf, p...)
	// Dropping the start at every write past the limit would copy the whole
	// buffer each time; do it once it holds twice the limit.
	if len(o.buf) > 2*o.limit {
		o.buf = append(o.buf[:0], o.buf[len(o.buf)-o.limit:]...)
		o.truncated = true
	}
	return len(p), nil
}

// text is the output kept, cut at whole characters, as the protocol asks: a character
// cut at the start is dropped, one still being written is left for the next read.
func (o *termOutput) text() (string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	b, truncated := o.buf, o.truncated
	if over := len(b) - o.limit; over > 0 {
		b, truncated = b[over:], true
	}
	if truncated {
		for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
			b = b[1:]
		}
	}
	for i := len(b) - 1; i >= max(0, len(b)-utf8.UTFMax); i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				b = b[:i]
			}
			break
		}
	}
	return string(b), truncated
}

func (s *session) CreateTerminal(ctx context.Context, r sdk.CreateTerminalRequest) (sdk.CreateTerminalResponse, error) {
	if s.browsing {
		return sdk.CreateTerminalResponse{}, errBrowsing
	}
	// The line judged is the command exactly as it runs: its arguments and values
	// quoted as a shell reads them, so that a rule, a hook and the user see what will
	// run and not words that read otherwise (SEC-003). A command given as one string
	// runs through the shell, so it is judged as written.
	words := []string{shellWord(r.Command)}
	for _, a := range r.Args {
		words = append(words, shellWord(a))
	}
	line := strings.Join(words, " ")
	if len(r.Args) == 0 && strings.ContainsAny(r.Command, " ;&|") {
		line = strings.TrimSpace(r.Command)
	}
	// What decides what runs is part of what is approved: PATH=./evil, or a folder
	// with its own Makefile, changes what the same words do.
	for _, v := range slices.Backward(r.Env) {
		if !envName.MatchString(v.Name) {
			return sdk.CreateTerminalResponse{}, fmt.Errorf("%q is not a variable name", v.Name)
		}
		line = v.Name + "=" + shellWord(v.Value) + " " + line
	}
	if r.Cwd != nil && *r.Cwd != "" {
		line = "cd " + shellWord(*r.Cwd) + " && " + line
	}
	// This command runs here, so the sandbox can hold it, unlike the ones an
	// agent runs itself after session/request_permission (ENV-009). The sandbox that
	// the agent is in as well (ENV-012) holds no single command to reading.
	var contained permission.Containment
	readOnly := false
	switch plan := s.Mode() == permission.ModePlan; {
	case !environment.IsSandboxed(s.env), plan && environment.Boxed(s.env):
	case plan:
		contained, readOnly = permission.ContainedReadOnly, true
	default:
		contained = permission.ContainedProject
	}
	c := s.talk(r.SessionId)
	if !s.covered(c, []permission.Kind{permission.KindExecute}, "", line, true) {
		if err := s.ask(ctx, c, permission.Request{Kind: permission.KindExecute, Title: "Run " + line, Command: line, Contained: contained}); err != nil {
			return sdk.CreateTerminalResponse{}, err
		}
	}
	env := map[string]string{}
	for _, v := range r.Env {
		env[v.Name] = v.Value
	}
	// The agent's variables are the request's: never the environment's own, so they
	// cannot steer a program that runs the command for it here, such as docker.
	spec := environment.ExecSpec{Argv: append([]string{r.Command}, r.Args...), RequestEnv: env, Timeout: environment.MaxTimeout}
	if len(r.Args) == 0 && strings.ContainsAny(r.Command, " ;&|") {
		spec = environment.ExecSpec{Command: r.Command, RequestEnv: env, Timeout: environment.MaxTimeout}
	}
	if r.Cwd != nil {
		spec.Cwd = *r.Cwd
	}
	// The agent reads the output as it comes, never the result's own copy.
	out := &termOutput{limit: environment.DefaultMaxOutput}
	if r.OutputByteLimit != nil && *r.OutputByteLimit > 0 {
		out.limit = int(min(*r.OutputByteLimit, maxTerminalOutput))
	}
	spec.Live = out
	spec.ReadOnly = readOnly
	// A command outlives the request and may outlive the turn: an agent can start a
	// dev server in one turn and read it in the next. A turn that is stopped stops the
	// commands started in it (stopTerminals), as a subagent that is stopped does its own
	// (halts), and one started after the stop does not run; the check and the record are
	// under one lock, so none slips between them.
	tctx, cancel := context.WithCancel(context.Background())
	t := &terminal{cancel: cancel, done: make(chan struct{}), out: out, sub: c.sub}
	s.mu.Lock()
	if s.turn != nil && s.turn.Err() != nil || c.sub != nil && c.sub.run != nil && c.sub.run.Err() != nil {
		s.mu.Unlock()
		cancel()
		return sdk.CreateTerminalResponse{}, errors.New("the turn was stopped")
	}
	if s.turn != nil {
		t.turn = s.turns
	}
	s.next++
	id := fmt.Sprintf("term-%d", s.next)
	s.terms[id] = t
	s.mu.Unlock()
	go func() {
		defer close(t.done)
		defer t.sayWhy()
		defer recovered(sdk.ClientMethodTerminalCreate, &t.err)
		t.res, t.err = s.env.Exec(tctx, spec)
	}()
	return sdk.CreateTerminalResponse{TerminalId: sdk.TerminalId(id)}, nil
}

// sayWhy adds to a command's output what the agent cannot see in it: why the command did
// not start, or that the app ended it at the time limit.
func (t *terminal) sayWhy() {
	why := ""
	switch {
	case t.killed():
	case t.res.TimedOut:
		why = fmt.Sprintf("FreeLoop ended this command after %d minutes, the longest one may take.", int(environment.MaxTimeout.Minutes()))
	case t.err != nil:
		why = t.err.Error()
	}
	if why == "" {
		return
	}
	if before, _ := t.out.text(); before != "" && !strings.HasSuffix(before, "\n") {
		why = "\n" + why
	}
	t.out.Write([]byte(why + "\n"))
}

// killed says the agent, a stop or the session's end ended the command.
func (t *terminal) killed() bool { return errors.Is(t.err, context.Canceled) }

// stopTerminals ends the commands started in a turn that was stopped. They stay
// listed, so the agent can still read what they printed and release them.
func (s *session) stopTerminals(turn int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.terms {
		if t.turn == turn {
			t.cancel()
		}
	}
}

func (s *session) terminal(id sdk.TerminalId) (*terminal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.terms[string(id)]
	if !ok {
		return nil, fmt.Errorf("no terminal %s", id)
	}
	return t, nil
}

// notStarted is the exit code of a command that could not start, as a shell has it for one
// it does not find.
const notStarted = 127

// exitStatus is how a command that is over ended, as the protocol has it: its code or, for
// one that was killed, its signal and no code (issue 146).
func (t *terminal) exitStatus() sdk.TerminalExitStatus {
	code, signal := int64(t.res.ExitCode), t.res.Signal
	switch {
	case t.killed(), t.res.TimedOut:
		signal = "SIGKILL"
	case t.err != nil:
		code, signal = notStarted, ""
	}
	if signal != "" {
		return sdk.TerminalExitStatus{Signal: &signal}
	}
	return sdk.TerminalExitStatus{ExitCode: &code}
}

func (s *session) TerminalOutput(_ context.Context, r sdk.TerminalOutputRequest) (sdk.TerminalOutputResponse, error) {
	t, err := s.terminal(r.TerminalId)
	if err != nil {
		return sdk.TerminalOutputResponse{}, err
	}
	var status *sdk.TerminalExitStatus
	select {
	case <-t.done:
		ended := t.exitStatus()
		status = &ended
	default:
	}
	output, truncated := t.out.text()
	return sdk.TerminalOutputResponse{Output: output, Truncated: truncated, ExitStatus: status}, nil
}

func (s *session) WaitForTerminalExit(ctx context.Context, r sdk.WaitForTerminalExitRequest) (sdk.WaitForTerminalExitResponse, error) {
	t, err := s.terminal(r.TerminalId)
	if err != nil {
		return sdk.WaitForTerminalExitResponse{}, err
	}
	select {
	case <-t.done:
	case <-ctx.Done():
		return sdk.WaitForTerminalExitResponse{}, ctx.Err()
	}
	ended := t.exitStatus()
	return sdk.WaitForTerminalExitResponse{ExitCode: ended.ExitCode, Signal: ended.Signal}, nil
}

func (s *session) KillTerminal(_ context.Context, r sdk.KillTerminalRequest) (sdk.KillTerminalResponse, error) {
	t, err := s.terminal(r.TerminalId)
	if err != nil {
		return sdk.KillTerminalResponse{}, err
	}
	t.cancel()
	return sdk.KillTerminalResponse{}, nil
}

func (s *session) ReleaseTerminal(_ context.Context, r sdk.ReleaseTerminalRequest) (sdk.ReleaseTerminalResponse, error) {
	t, err := s.terminal(r.TerminalId)
	if err != nil {
		return sdk.ReleaseTerminalResponse{}, err
	}
	t.cancel()
	s.mu.Lock()
	delete(s.terms, string(r.TerminalId))
	s.mu.Unlock()
	return sdk.ReleaseTerminalResponse{}, nil
}

// tellingLine is the line of what an agent wrote before it stopped that says what went
// wrong: a Go panic's or fatal error's first line, or else the last line that is not a
// frame of a stack trace (Go's, after a tab or "goroutine" or "created by"; Node's,
// after "at"). The last line of a trace says only where a goroutine began, which was
// all a dry run on CI reported of a crash ("connection.go:412 +0x10dd").
func tellingLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "panic: ") || strings.HasPrefix(l, "fatal error: ") {
			return strings.TrimSpace(l)
		}
	}
	frame := func(l string) bool {
		t := strings.TrimSpace(l)
		return t == "" || strings.HasPrefix(l, "\t") || strings.HasPrefix(t, "goroutine ") || strings.HasPrefix(t, "created by ") || strings.HasPrefix(t, "at ")
	}
	for _, line := range slices.Backward(lines) {
		if !frame(line) {
			return strings.TrimSpace(line)
		}
	}
	return strings.TrimSpace(lines[len(lines)-1])
}

// sessionMeta is what session/new and session/load carry beyond the
// protocol, for an agent on the Claude Agent SDK: the request for its token
// counts per model call (calls.go), and the session's skills as a local plugin
// (SKL-008), that no rule but the app's allows a call (ownrules.go), and what the app's rules
// deny (denyrules.go). The plugin brings no
// MCP servers; the session's own reach the agent through the protocol.
func (s *session) sessionMeta() map[string]any {
	if !s.preset.ReportsCalls() {
		return nil
	}
	claude := map[string]any{"emitRawSDKMessages": sdkMessageFilter()}
	// Claude Code's own bypass is never offered: the app's bypass is the broker's,
	// which keeps protected paths, and an agent cannot choose it (SEC-001).
	var passed []string
	if s.p.Broker != nil {
		passed, _ = PassedOn(s.preset, s.p.Broker.DenyRules(s.p.SessionID), s.env.Root())
	}
	options := map[string]any{"allowDangerouslySkipPermissions": false, "managedSettings": s.own.managed(passed)}
	if s.preset.Skills == config.SkillsClaudePlugin && s.p.SkillPlugin != "" {
		options["plugins"] = []map[string]any{{"type": "local", "path": s.p.SkillPlugin, "skipMcpDiscovery": true}}
	}
	s.leaveProject(options)
	claude["options"] = options
	return map[string]any{"claudeCode": claude}
}

// leaveProject has Claude Code take nothing of a project the user has not trusted, as the
// app takes neither its AGENTS.md nor its .freeloop/ (SEC-006, SEC-015): it goes by the
// user's own settings, and none of the project's. By itself it would run the project's
// hooks and helpers and start the servers of its .mcp.json as the session starts, with no
// permission request reaching the broker, and send its requests, with the user's key, to
// the server the project's settings name (issue 181). Hooks are off there altogether, the
// user's own and this app's too: settings given here outrank the files'.
func (s *session) leaveProject(options map[string]any) {
	if s.p.Trusted != nil && s.p.Trusted() {
		return
	}
	options["settingSources"] = []string{"user"}
	options["settings"] = map[string]any{"disableAllHooks": true}
}

// browsingMeta is what session/fork and session/load carry when only browsing a project
// the user has not trusted: Claude Code takes nothing of it as it copies or loads a
// session there, as sessionMeta tells it for a session.
func (s *session) browsingMeta() map[string]any {
	options := map[string]any{}
	if s.leaveProject(options); !s.preset.LeavesProject() || len(options) == 0 {
		return nil
	}
	return map[string]any{"claudeCode": map[string]any{"options": options}}
}

// explain turns the protocol's "authentication required" (-32000) into
// what to do: the agent signs in by itself, with its own command; Freeloop never
// handles the login (HRN-008). A limit of the account (quotaExceeded) reads as the agent
// put it, without the data, which reportRefusal has read.
func (s *session) explain(err error) error {
	var re *sdk.RequestError
	if !errors.As(err, &re) {
		return err
	}
	switch {
	case re.Code == -32000:
		return signInError(fmt.Sprintf("%s needs you to sign in to its own account. %s Then send your message again.", s.preset.Name, s.signInHow()))
	case re.Code == quotaExceeded && strings.TrimSpace(re.Message) != "":
		return errors.New(re.Message)
	}
	return err
}

// signInHow says how the agent signs in: with its own command, which Sign in runs
// in a terminal tab on the Node.js it runs on, or else as its notes say. The
// command itself is not named, since typed into the user's own terminal it may not
// run: Windows' PowerShell refuses npx's script, and Node.js the app downloaded is
// on no PATH but its agents' (found on Windows, 2026-12-15).
func (s *session) signInHow() string {
	switch {
	case len(s.preset.SignIn) > 0:
		return "Click Sign in, in the session or in its Terminal tab: it runs the agent's own sign-in there, and FreeLoop never sees or stores the login."
	case s.preset.Notes != "":
		return s.preset.Notes
	}
	return "Sign in with the agent's own command in a terminal; FreeLoop does not handle its login."
}

// signInError reads as its message and counts as harness.ErrSignIn.
type signInError string

func (e signInError) Error() string        { return string(e) }
func (e signInError) Is(target error) bool { return target == harness.ErrSignIn }

// DropsReasons implements harness.ReasonDropper: ACP's answer carries no note.
func (s *session) DropsReasons() bool { return true }

// questionCallWait is how long a form waits for the call it belongs to.
var questionCallWait = 500 * time.Millisecond

// formCancelled is the answer to a form the user did not answer.
var formCancelled = sdk.CreateElicitationResponse{Cancel: &sdk.CreateElicitationCancel{}}

// CreateElicitation shows an agent's form to the user and answers with what
// they entered (HRN-021): questions it asks, Claude Code's AskUserQuestion among them.
// It goes through the broker, which asks the user in every mode. A link to open is not
// offered, so none comes.
func (s *session) CreateElicitation(ctx context.Context, r sdk.CreateElicitationRequest) (sdk.CreateElicitationResponse, error) {
	if s.browsing || r.Form == nil {
		return formCancelled, nil
	}
	c := &s.conversation
	if in := r.Form.Session; in != nil {
		c = s.talk(in.SessionId)
	}
	ctx, done := s.duringTurn(ctx, c)
	defer done()
	form, err := json.Marshal(r.Form.RequestedSchema)
	if err != nil {
		return formCancelled, nil
	}
	// The agent's call carrying the questions comes as a notification, which may be
	// handled a moment after this request: wait for it a little.
	var id string
	for wait := time.Now().Add(questionCallWait); ; {
		s.mu.Lock()
		id, c.questionCall = c.questionCall, ""
		if id == "" && !time.Now().Before(wait) {
			s.forms++
			id = fmt.Sprintf("form-%d", s.forms)
		}
		s.mu.Unlock()
		if id != "" {
			break
		}
		select {
		case <-ctx.Done():
			return formCancelled, nil
		case <-time.After(20 * time.Millisecond):
		}
	}
	if strings.HasPrefix(id, "form-") {
		// Nothing of the agent's to show it on: a card of its own.
		s.emitTo(c, event.ToolCall, map[string]any{"toolCallId": id, "title": r.Form.Message, "kind": "other", "status": "pending", "tool": "acp:question"})
		defer s.emitTo(c, event.ToolCallUpdate, map[string]any{"toolCallId": id, "status": "completed"})
	}
	d := s.request(ctx, c, permission.Request{
		ToolCallID: id, Tool: "acp:question", Kind: permission.KindOther,
		Title: r.Form.Message, Options: permission.FormOptions,
		Form: &permission.Form{Server: s.preset.Name, Message: r.Form.Message, Schema: form},
	})
	switch d.Outcome {
	case permission.Allowed:
		accept := &sdk.CreateElicitationAccept{}
		b, err := json.Marshal(d.Answers)
		if err == nil {
			err = json.Unmarshal(b, &accept.Content)
		}
		return sdk.CreateElicitationResponse{Accept: accept}, err
	case permission.Denied:
		return sdk.CreateElicitationResponse{Decline: &sdk.CreateElicitationDecline{}}, nil
	}
	return formCancelled, nil
}

// envName is what a shell takes as a variable's name.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// shellWord quotes s as one shell word, unless it needs none.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// turnUsage is a turn's total from its answer, priced by the model the agent says it
// is on, or said not to be there at all (PRV-008). Input that counts the cached tokens
// too, as the preset says, has them taken out, since the app prices them apart; more
// cached than input says they were counted apart after all.
func turnUsage(u *sdk.Usage, model string, inputCountsCache bool) event.UsageData {
	d := event.UsageData{Measured: event.MeasuredTurn, Model: model}
	if u != nil {
		d.InputTokens, d.OutputTokens = u.InputTokens, u.OutputTokens
		if u.CachedReadTokens != nil {
			d.CacheReadTokens = *u.CachedReadTokens
		}
		if u.CachedWriteTokens != nil {
			d.CacheWriteTokens = *u.CachedWriteTokens
		}
		if cached := d.CacheReadTokens + d.CacheWriteTokens; inputCountsCache && cached <= d.InputTokens {
			d.InputTokens -= cached
		}
	}
	if d.InputTokens+d.OutputTokens+d.CacheReadTokens+d.CacheWriteTokens == 0 {
		d.Measured, d.Model = event.MeasuredNone, ""
	}
	return d
}
