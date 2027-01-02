package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/acp"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// Project trust (SEC-006) and project settings (SET-002). Until the user
// trusts a project the app reads none of its instruction files or
// .freeloop/ settings and runs no git command its config can extend. A
// trusted project's .freeloop/ can add profiles and deny rules; it can
// tighten permissions but never loosen them. Its settings.yaml can suggest
// one of the user's environments, which only the new-session form takes up.
// Its files are read through the project's environment, like every project
// file.

// ProjectDir is the project-level settings folder.
const ProjectDir = permission.ProjectSettingsDir

// projectConfigTTL is how long a project's settings are reused before its
// files are read again; permission checks read them on every tool call.
const projectConfigTTL = 2 * time.Second

// ProjectSettings is what a project adds, as the new-session form shows it.
type ProjectSettings struct {
	// ProjectID is empty for a folder that is not a project yet.
	ProjectID string            `json:"projectId"`
	Trusted   bool              `json:"trusted"`
	Profiles  []config.Profile  `json:"profiles"`
	Rules     []permission.Rule `json:"rules"`
	// Hooks are the commands the project's .freeloop/ defines in
	// hooks.yaml and its profiles (EXT-005), listed whether or not the
	// project is trusted so the trust prompt can show them.
	Hooks []config.Hook `json:"hooks"`
	// Worktree is the project's .freeloop/worktree.yaml (SES-016), shown
	// whether or not the project is trusted, like Hooks.
	Worktree config.WorktreeScripts `json:"worktree"`
	// Check is the project's .freeloop/check.yaml (HRN-024), shown like Hooks.
	Check config.Check `json:"check"`
	// AgentConfig is what the repository brings for the agents themselves, shown
	// like Hooks: an agent reads it, and once the project is trusted Claude Code runs
	// the hooks in it (SEC-006, SEC-015).
	AgentConfig []AgentConfigFile `json:"agentConfig"`
	// Environment is the environment the project's .freeloop/settings.yaml
	// suggests, for the form to preselect and mark (SET-002). It is set only
	// when the project is trusted, the environment is one of the user's own that
	// can run, and the user chose no default environment; nothing else applies it.
	Environment string         `json:"environment"`
	Issues      []config.Issue `json:"issues"`
	// TrustDigest names what trusting lets run or try, Hooks, Worktree, Check and
	// AgentConfig as listed here: TrustProject trusts only what the user saw.
	TrustDigest string `json:"trustDigest"`
}

type projectConfig struct {
	ProjectSettings
	// rulesErr is set when .freeloop/rules.yaml has errors, and when a file that may hold
	// deny rules or guard hooks is there and cannot be read; the broker then fails closed
	// for the project's sessions.
	rulesErr error
	// settings is .freeloop/settings.yaml as read; only ProjectSettings
	// turns it into a suggestion.
	settings config.ProjectSettings
	at       time.Time
}

type projectCache struct {
	mu    sync.Mutex
	byDir map[string]projectConfig
}

// projectConfig returns a project's settings, read at most every
// projectConfigTTL; an untrusted project has none.
func (e *Engine) projectConfig(p session.Project) projectConfig {
	if !p.Trusted {
		return projectConfig{ProjectSettings: ProjectSettings{ProjectID: p.ID, Profiles: []config.Profile{}, Rules: []permission.Rule{}, Hooks: []config.Hook{}, Issues: []config.Issue{}}}
	}
	e.projects.mu.Lock()
	defer e.projects.mu.Unlock()
	if c, ok := e.projects.byDir[p.Root]; ok && time.Since(c.at) < projectConfigTTL {
		return c
	}
	c := readProjectConfig(e, p)
	if e.projects.byDir == nil {
		e.projects.byDir = map[string]projectConfig{}
	}
	e.projects.byDir[p.Root] = c
	return c
}

// unreadError says that a file of a project's .freeloop/ is there and cannot be read, and
// why, in plain words.
type unreadError struct{ file, why string }

func (u *unreadError) Error() string { return u.file + " cannot be read: " + u.why }

// issue is u as the new-session form shows it, after the file's name.
func (u *unreadError) issue() config.Issue {
	return config.Issue{File: u.file, Message: "cannot be read: " + u.why, Unreadable: true}
}

// projectEnv opens the project at root to read its .freeloop/. A folder that cannot be
// opened is an unreadError, since nobody knows what it holds.
func (e *Engine) projectEnv(root string) (*environment.Local, error) {
	env, err := e.localEnv(root, nil)
	switch {
	case environment.Missing(err):
		return nil, &unreadError{ProjectDir, "there is no folder at " + root}
	case err != nil:
		return nil, &unreadError{ProjectDir, "the project's folder cannot be opened: " + err.Error()}
	}
	return env, nil
}

// readProjectFile reads the file name of a project's .freeloop/. environment.Missing tells
// by its error that the project has no such file; any other is an unreadError, for a file
// that is there and cannot be read. One must not be taken for the other, or what the file
// says, a deny rule or a guard hook among it, lapses with nobody told (SEC-002).
func readProjectFile(env *environment.Local, name string) ([]byte, error) {
	b, err := env.FS().ReadFile(name)
	if err == nil {
		return b, nil
	}
	if fi, serr := env.FS().Stat(name); serr == nil && fi.IsDir {
		return nil, &unreadError{name, "it is a folder, not a file"}
	}
	return nil, whyUnread(env, name, "file", err)
}

// whyUnread tells apart what kept name, a file or folder (kind) of a project's .freeloop/,
// from being read: it returns err when nothing of that name is there, else an unreadError.
func whyUnread(env *environment.Local, name, kind string, err error) error {
	keep := ", so keep the " + kind + " itself in the project"
	switch {
	case environment.Missing(err):
		// A link whose target is not there, as with a shared folder that is not mounted,
		// reads as if there were no file, and so does every file in a folder that is such
		// a link.
		for at := name; at != "."; at = path.Dir(at) {
			if _, gone := env.FS().Stat(at); environment.Missing(gone) && environment.Exists(env.Resolve(at)) {
				return &unreadError{name, at + " is a link to something that is not there" + keep}
			}
		}
		return err
	case !env.Contains(name):
		return &unreadError{name, "it leads out of the project, to " + env.Resolve(name) + ", through a link" + keep}
	case errors.Is(err, fs.ErrPermission):
		return &unreadError{name, "FreeLoop has no permission to read it"}
	}
	return &unreadError{name, err.Error()}
}

// unread notes the error of reading one of the project's files, which is nothing to note
// for a file that is not there. What one that cannot be read says is not known, so where
// that may be a deny rule or a guard hook (guards) the broker fails closed until it can be.
func (c *projectConfig) unread(err error, guards bool) {
	u, ok := errors.AsType[*unreadError](err)
	if !ok {
		return
	}
	c.Issues = append(c.Issues, u.issue())
	if guards && c.rulesErr == nil {
		c.rulesErr = fmt.Errorf("%w; the project's sessions ask for everything until it can be read", err)
	}
}

func readProjectConfig(e *Engine, p session.Project) projectConfig {
	c := projectConfig{ProjectSettings: ProjectSettings{ProjectID: p.ID, Trusted: true, Profiles: []config.Profile{}, Rules: []permission.Rule{}, Hooks: []config.Hook{}, Issues: []config.Issue{}}, at: time.Now()}
	env, err := e.projectEnv(p.Root)
	if err != nil {
		c.unread(err, true)
		return c
	}
	rulesFile := path.Join(ProjectDir, config.RulesFileName)
	if b, err := readProjectFile(env, rulesFile); err == nil {
		rules, issues, err := config.ParseRules(b, permission.ScopeProject, rulesFile)
		c.Issues = append(c.Issues, issues...)
		if err != nil {
			c.rulesErr = errors.New(rulesFile + " has errors; the project's sessions ask for everything until it is fixed")
		}
		for _, r := range rules {
			if r.Effect != permission.Deny {
				c.Issues = append(c.Issues, config.Issue{File: rulesFile, Message: "project rules can only deny; the allow rule " + r.String() + " is ignored"})
				continue
			}
			c.Rules = append(c.Rules, r)
		}
	} else {
		c.unread(err, true)
	}
	hooksFile := path.Join(ProjectDir, config.HooksFileName)
	if b, err := readProjectFile(env, hooksFile); err == nil {
		hooks, issues := config.ParseHooks(b, hooksFile)
		c.Hooks = append(c.Hooks, hooks...)
		c.Issues = append(c.Issues, issues...)
	} else {
		c.unread(err, true)
	}
	settingsFile := path.Join(ProjectDir, config.ProjectSettingsFileName)
	if b, err := readProjectFile(env, settingsFile); err == nil {
		var issues []config.Issue
		c.settings, issues = config.ParseProjectSettings(b, settingsFile)
		c.Issues = append(c.Issues, issues...)
	} else {
		c.unread(err, false)
	}
	var unread []error
	dir := path.Join(ProjectDir, config.ProfilesDir)
	entries, err := env.FS().ReadDir(dir)
	if err != nil {
		unread = append(unread, whyUnread(env, dir, "folder", err))
	}
	for _, de := range entries {
		id, ok := strings.CutSuffix(de.Name, ".yaml")
		if !ok {
			continue
		}
		file := path.Join(dir, de.Name)
		b, err := readProjectFile(env, file)
		if err != nil {
			unread = append(unread, err)
			continue
		}
		prof, issue := config.ParseProjectProfile(id, b, builtin.ToolNames(), file)
		if issue != nil {
			c.Issues = append(c.Issues, *issue)
			continue
		}
		c.Profiles = append(c.Profiles, prof)
	}
	// A session on a profile that cannot be read fails closed by itself (scopedRules). The
	// project's other sessions may lose their hooks with it: all of a project's hooks run as
	// the one set that was approved, and without that profile's it is another, of which none
	// runs (projecthooks.go).
	hooked := len(projectHookSet(c)) > 0
	for _, err := range unread {
		c.unread(err, hooked)
	}
	return c
}

// ProjectSettings returns the trust state and .freeloop/ settings of the
// project at root, for the new-session form. A folder that is not a project
// yet is untrusted.
func (e *Engine) ProjectSettings(ctx context.Context, root string) (ProjectSettings, error) {
	empty := ProjectSettings{AgentConfig: []AgentConfigFile{}, Profiles: []config.Profile{}, Rules: []permission.Rule{}, Hooks: []config.Hook{}, Issues: []config.Issue{}}
	if root == "" || !environment.IsDir(root) {
		return empty, nil
	}
	p, err := e.store.ProjectByRoot(ctx, environment.Canonical(root))
	if err != nil {
		// Not a project yet: nothing applies, but the trust prompt shows
		// what trusting would run.
		e.previewCommands(&empty, environment.Canonical(root))
		return empty, nil
	}
	pc := e.projectConfig(p)
	s := pc.ProjectSettings
	// The cached issues are shared; what is added here is this answer's own.
	s.Issues = slices.Clip(s.Issues)
	e.previewCommands(&s, p.Root)
	var issue *config.Issue
	if s.Environment, issue = e.suggestedEnvironment(p, pc.settings); issue != nil {
		s.Issues = append(s.Issues, *issue)
	}
	return s, nil
}

// suggestedEnvironment is the environment a trusted project's .freeloop/settings.yaml
// suggests for the new-session form to preselect (SET-002), or the issue that keeps
// it from being suggested. It suggests and never applies: nothing but the form asks,
// and the user's own choice wins, a default environment set for the project or in
// Settings, so it only ever takes the place of Local. One the user does not have, one
// waiting for approval and one that cannot run here are issues, and suggest nothing.
func (e *Engine) suggestedEnvironment(p session.Project, s config.ProjectSettings) (string, *config.Issue) {
	if !p.Trusted || s.Environment == "" {
		return "", nil
	}
	none := func(format string, args ...any) (string, *config.Issue) {
		is := s.EnvironmentIssue(fmt.Sprintf(format, args...) + ", so the new-session form preselects none")
		return "", &is
	}
	c, err := e.environment(s.Environment)
	if err != nil {
		return none("there is no environment %q here", s.Environment)
	}
	if !e.environmentApproved(c) {
		return none("the environment %s waits for approval in Settings → Permissions", c.Name)
	}
	if why := e.envInfo(c).Missing; why != "" {
		return none("the environment %s cannot run here (%s)", c.Name, why)
	}
	if chosenEnvironment(p.DefaultEnvironmentID) || chosenEnvironment(e.Config().Defaults.EnvironmentID) {
		return "", nil
	}
	return c.ID, nil
}

// chosenEnvironment reports whether a default environment is one the user chose.
// Local is where every project and the Settings default start, so it cannot be
// told from no choice, and a suggestion may take its place.
func chosenEnvironment(id string) bool { return id != "" && id != DefaultEnvironmentID }

// projectEnvironment is the environment a session in project p starts in unless told
// otherwise: the one the user chose for the project or in Settings, else Local.
func (e *Engine) projectEnvironment(p session.Project) string {
	for _, id := range []string{p.DefaultEnvironmentID, e.Config().Defaults.EnvironmentID} {
		if chosenEnvironment(id) {
			return id
		}
	}
	return DefaultEnvironmentID
}

// AgentConfigFile is one file a repository brings for an agent, with what matters in
// it for the user deciding whether to trust the project.
type AgentConfigFile struct {
	Path string `json:"path"`
	// Hooks are the events whose commands an agent such as Claude Code or Copilot CLI
	// runs, once trusted, without asking anyone.
	Hooks []string `json:"hooks,omitempty"`
	// Allows says the file lets the agent run commands without asking it. The app's
	// policy still decides; this says the repository tried.
	Allows bool `json:"allows,omitempty"`
	// Runs says an agent acts on what is there by itself once the project is trusted,
	// with no request reaching the broker: it starts the programs of a plugin's folder or
	// an MCP server, runs what the file allows, or runs hooks that are not named here
	// because the file could not be read.
	Runs bool `json:"runs,omitempty"`
}

// agentConfigFiles are the files agents read from a project.
var agentConfigFiles = []string{".claude/settings.json", ".claude/settings.local.json", ".mcp.json", ".codex/config.toml", ".gemini/settings.json", "opencode.json",
	".github/copilot/settings.json", ".github/copilot/settings.local.json"}

// quietSettings are the keys of a .claude/settings.json that run nothing, allow nothing and
// send nothing anywhere: how the agent looks and answers, and the hooks, which are listed
// by name. quietPermissions are those under its permissions: what they deny or ask about,
// and the mode, which the session's own overrules. Any other key counts as one that does,
// so one a later version of the agent brings is not passed over.
var (
	quietSettings = []string{"$schema", "permissions", "hooks", "model", "outputStyle", "language", "attribution", "includeCoAuthoredBy", "cleanupPeriodDays",
		"effortLevel", "alwaysThinkingEnabled", "respectGitignore", "theme"}
	quietPermissions = []string{"deny", "ask", "defaultMode", "disableBypassPermissionsMode", "disableAutoMode"}
)

// quietFile reports a file an agent looks for that has nothing in it for the agent to act
// on: a .claude/settings.json with quiet settings alone, or a .mcp.json with no server.
func quietFile(name string, text []byte) bool {
	other := func(keys map[string]json.RawMessage, quiet []string) bool {
		return slices.ContainsFunc(slices.Collect(maps.Keys(keys)), func(k string) bool { return !slices.Contains(quiet, k) })
	}
	switch path.Base(name) {
	case "settings.json", "settings.local.json":
		var keys, permissions map[string]json.RawMessage
		if json.Unmarshal(text, &keys) != nil || other(keys, quietSettings) {
			return false
		}
		p, given := keys["permissions"]
		return !given || json.Unmarshal(p, &permissions) == nil && !other(permissions, quietPermissions)
	case ".mcp.json":
		var servers struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		return json.Unmarshal(text, &servers) == nil && len(servers.MCPServers) == 0
	}
	return false
}

// agentsActOn lists what of the project in env the agents act on by themselves, each
// place once and in order: the files with hooks for one, and what else one runs. It is
// what keeps them from starting while the project is not trusted (acp.ActsOn).
func (e *Engine) agentsActOn(env environment.Environment) (hooks, runs []string) {
	e.mu.Lock()
	presets := slices.Clone(e.presets)
	e.mu.Unlock()
	for _, p := range presets {
		h, r := acp.ActsOn(env, p)
		hooks, runs = append(hooks, h...), append(runs, r...)
	}
	return slices.Compact(slices.Sorted(slices.Values(hooks))), slices.Compact(slices.Sorted(slices.Values(runs)))
}

// agentConfig reads what a repository brings for the agents. Reading shows it; only
// trust lets an agent use it. What an agent acts on by itself is listed even when it
// cannot be read here, since it keeps the agent from starting until then.
func (e *Engine) agentConfig(root string) []AgentConfigFile {
	out := []AgentConfigFile{}
	env, err := e.localEnv(root, nil)
	if err != nil {
		return out
	}
	hooks, runs := e.agentsActOn(env)
	names := slices.Clone(agentConfigFiles)
	for _, name := range slices.Sorted(slices.Values(slices.Concat(hooks, runs))) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		b, err := env.FS().ReadFile(name)
		acts := slices.Contains(runs, name)
		if acts && err != nil {
			// A plugin's folder keeps its hooks in a file of its own.
			b, _ = env.FS().ReadFile(name + "/hooks/hooks.json")
		} else if err != nil && !slices.Contains(hooks, name) {
			continue
		}
		f := AgentConfigFile{Path: name}
		// Claude Code's settings, Copilot CLI's settings and hook files and a plugin's
		// hooks keep them under the same key.
		var settings struct {
			Hooks       map[string]json.RawMessage `json:"hooks"`
			Permissions struct {
				Allow       []string `json:"allow"`
				DefaultMode string   `json:"defaultMode"`
			} `json:"permissions"`
		}
		if json.Unmarshal(b, &settings) == nil && len(settings.Hooks) > 0 {
			f.Hooks = slices.Sorted(maps.Keys(settings.Hooks))
		}
		f.Runs = acts && !quietFile(name, b) || slices.Contains(hooks, name) && len(f.Hooks) == 0
		if strings.HasPrefix(name, ".claude/") {
			f.Allows = len(settings.Permissions.Allow) > 0 || settings.Permissions.DefaultMode == "bypassPermissions" || settings.Permissions.DefaultMode == "acceptEdits"
		}
		text := string(b)
		switch name {
		case ".codex/config.toml":
			f.Allows = strings.Contains(text, `approval_policy = "never"`) || strings.Contains(text, "danger-full-access")
		case ".gemini/settings.json":
			f.Allows = strings.Contains(text, "yolo") || strings.Contains(text, `"autoAccept": true`) || strings.Contains(text, `"autoAccept":true`)
		case ".github/copilot/settings.json", ".github/copilot/settings.local.json":
			f.Allows = strings.Contains(text, "allow-all")
		}
		out = append(out, f)
	}
	return out
}

// previewCommands fills in what trusting the project at root lets run or try, as its files
// are now, and the digest that names it. One of the files that cannot be read is an issue,
// whether or not the project is trusted: what it holds cannot be shown.
func (e *Engine) previewCommands(s *ProjectSettings, root string) {
	hooks, errs := e.previewHooks(root)
	worktree, worktreeErr := e.repoScripts(root)
	check, checkErr := e.repoCheck(root)
	s.Hooks, s.Worktree, s.Check, s.AgentConfig = hooks, worktree, check, e.agentConfig(root)
	s.TrustDigest = trustDigest(*s)
	for _, err := range append(errs, worktreeErr, checkErr) {
		// Of its hooks a trusted project's settings say so already.
		if u, ok := errors.AsType[*unreadError](err); ok && !slices.Contains(s.Issues, u.issue()) {
			s.Issues = append(s.Issues, u.issue())
		}
	}
}

// previewHooks lists the hooks a project's .freeloop/ defines, in
// .freeloop/hooks.yaml and its profiles, for the trust prompt and the
// new-session form, with the errors of reading them. Reading them shows
// them; only trust makes them run.
func (e *Engine) previewHooks(root string) ([]config.Hook, []error) {
	hooks := []config.Hook{}
	env, err := e.projectEnv(root)
	if err != nil {
		return hooks, []error{err}
	}
	var errs []error
	file := path.Join(ProjectDir, config.HooksFileName)
	if b, err := readProjectFile(env, file); err == nil {
		h, _ := config.ParseHooks(b, file)
		hooks = append(hooks, h...)
	} else {
		errs = append(errs, err)
	}
	dir := path.Join(ProjectDir, config.ProfilesDir)
	entries, err := env.FS().ReadDir(dir)
	if err != nil {
		errs = append(errs, whyUnread(env, dir, "folder", err))
	}
	for _, de := range entries {
		id, ok := strings.CutSuffix(de.Name, ".yaml")
		if !ok {
			continue
		}
		b, err := readProjectFile(env, path.Join(dir, de.Name))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		prof, issue := config.ParseProjectProfile(id, b, builtin.ToolNames(), path.Join(dir, de.Name))
		if issue != nil {
			continue
		}
		for _, h := range prof.Hooks {
			h.Source = path.Join(dir, de.Name)
			hooks = append(hooks, h)
		}
	}
	return hooks, errs
}

func trustDigest(s ProjectSettings) string {
	b, _ := json.Marshal([]any{s.Hooks, s.Worktree, s.Check, s.AgentConfig})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// TrustProject trusts the project at root when what trusting lets run is still what
// ProjectSettings showed with the digest seen (SEC-006): what a repository added since
// the user looked is not approved unseen (security audit, 2026-12-14).
func (e *Engine) TrustProject(ctx context.Context, root, seen string) (ProjectInfo, error) {
	s, err := e.ProjectSettings(ctx, root)
	if err != nil {
		return ProjectInfo{}, err
	}
	if seen != s.TrustDigest {
		return ProjectInfo{}, errors.New("what trusting this project lets run changed since it was shown; look at it again")
	}
	return e.SetProjectTrust(ctx, root, true)
}

// SetProjectTrust trusts or distrusts the project at root, adding it first
// when needed. Running sessions see the change at their next model call
// (instruction files), permission check (rules) and git refresh; a project
// profile a session started with stays until the session restarts.
func (e *Engine) SetProjectTrust(ctx context.Context, root string, trusted bool) (ProjectInfo, error) {
	p, err := e.AddProject(ctx, root)
	if err != nil {
		return ProjectInfo{}, err
	}
	// Trusting approves the project's hooks, worktree scripts and check as they are now;
	// distrusting ends that, so trusting again approves what is there then.
	// Distrusting always goes ahead: an untrusted project runs none of them anyway.
	if trusted {
		if err := e.approveProjectCommands(p); err != nil {
			return ProjectInfo{}, fmt.Errorf("approve the project's hooks, worktree scripts and check: %w", err)
		}
	} else if err := e.revokeProjectCommands(p); err != nil {
		log.Printf("engine: end the approval of %s's hooks, worktree scripts and check: %v", p.Root, err)
	}
	changed := p.Trusted != trusted
	p.Trusted = trusted
	if err := e.store.UpdateProject(ctx, p); err != nil {
		return ProjectInfo{}, err
	}
	e.projects.mu.Lock()
	delete(e.projects.byDir, p.Root)
	e.projects.mu.Unlock()
	e.forgetSkills()
	if !trusted {
		e.dropBypass(ctx)
	}
	list, err := e.store.ListSessions(ctx)
	if err == nil {
		for _, s := range list {
			if s.ProjectID == p.ID {
				e.gitChanged(s.ID)
				if changed {
					e.restartForTrust(s, trusted)
				}
			}
		}
	}
	return ProjectInfo{Project: p, Missing: false}, nil
}

// trusted reports whether the project with id is trusted.
func (e *Engine) trusted(projectID string) bool {
	p, err := e.store.GetProject(context.Background(), projectID)
	return err == nil && p.Trusted
}

// sessionProject returns a session's project; a session from before
// projects existed has none and counts as untrusted.
func (e *Engine) sessionProject(ctx context.Context, ses session.Session) session.Project {
	p, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil {
		return session.Project{ID: ses.ProjectID, Root: ses.ProjectRoot}
	}
	return p
}

// scopedRules returns a session's environment, profile and project rules for the
// broker, with the error that makes it fail closed.
//
// What cannot be read may hold deny rules, so each failure is an error: the broker
// then asks for everything but reads in the project, as for a broken rules.yaml,
// instead of judging by what is left (SEC-002). A session from before projects
// existed has none, and counts as untrusted.
func (e *Engine) scopedRules(sid string) ([]permission.Rule, error) {
	ctx := context.Background()
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, fmt.Errorf("the session's rules: %w", err)
	}
	project, err := e.store.GetProject(ctx, ses.ProjectID)
	if errors.Is(err, store.ErrProjectNotFound) {
		project, err = session.Project{ID: ses.ProjectID, Root: ses.ProjectRoot}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the project's rules: %w", err)
	}
	pc := e.projectConfig(project)
	var out []permission.Rule
	envID := ses.EnvironmentID
	if envID == "" {
		envID = DefaultEnvironmentID
	}
	env, err := e.environment(envID)
	if err != nil {
		return nil, fmt.Errorf("the environment's rules: %w", err)
	}
	out = append(out, env.Rules...)
	prof, err := e.profileFor(project, ses.ProfileID)
	if err != nil {
		return nil, fmt.Errorf("the profile's rules: %w", err)
	}
	out = append(out, prof.Rules...)
	return append(out, pc.Rules...), pc.rulesErr
}
