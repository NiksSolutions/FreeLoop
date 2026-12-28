package engine

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// External harnesses (HRN-005, HRN-006) are ACP agents described by presets:
// the built-in Claude Code preset and any presets/harnesses/*.yaml. Each
// preset also brings a profile of the same ID, so it can be chosen at once.

// HarnessInfo is a harness as the new-session form lists it.
type HarnessInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // builtin | acp
	Description string `json:"description"`
	Notes       string `json:"notes"`
	// Letters are the preset's own mark letters (GUI-034); empty takes the name's
	// initials.
	Letters string `json:"letters,omitempty"`
	// Registry is the version of an agent added from an ACP agent registry, which
	// was not tried with Freeloop and may act without asking (HRN-015).
	Registry string `json:"registry,omitempty"`
	// UsesProvider is set for harnesses that run on one of the app's
	// providers; an external agent brings its own model access.
	UsesProvider bool `json:"usesProvider"`
	// TakesOptimizer is set for an agent a token optimizer can reach, through a
	// hook (HRN-019); the built-in harness always can.
	TakesOptimizer bool `json:"takesOptimizer"`
	// Modes lists the permission modes the agent's preset maps; empty for the
	// built-in harness, which has every mode but auto.
	Modes []string `json:"modes,omitempty"`
	// Missing says why the agent cannot start here, such as its command
	// not being on the login PATH (Node.js for npx); empty when it can.
	Missing string `json:"missing,omitempty"`
	// Node is set when what is missing is a Node.js the app can download for
	// it (HRN-022).
	Node *NodeNeed `json:"node,omitempty"`
	// Custom marks a harness made from a template, whose source the user
	// edits (HRN-011).
	Custom bool `json:"custom"`
	// SignIn says the agent has a command of its own to sign in with, which a
	// session's Sign in runs in a terminal tab (HRN-022).
	SignIn bool `json:"signIn,omitempty"`
	// OwnCommands says the agent runs its commands itself, so that a sandbox does not
	// hold them (GUI-058).
	OwnCommands bool `json:"ownCommands"`
}

func (e *Engine) loadPresets() {
	list, issues := config.LoadPresets(e.dataDir)
	e.mu.Lock()
	e.presets = list
	e.issues[issuePresets] = issues
	e.mu.Unlock()
}

func (e *Engine) preset(id string) (config.HarnessPreset, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.presets {
		if p.ID == id {
			return p, nil
		}
	}
	return config.HarnessPreset{}, fmt.Errorf("no harness %q; its preset may have been removed", id)
}

// harnessFolders are the folders the user's own harnesses run from (Watch).
func (e *Engine) harnessFolders() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, p := range e.presets {
		if p.Watch != "" {
			out = append(out, environment.Canonical(p.Watch))
		}
	}
	return out
}

// addedVersion is the version a preset was added from a registry at, or "".
func addedVersion(p config.HarnessPreset) string {
	if p.Registry == nil {
		return ""
	}
	return p.Registry.Version
}

// ListHarnesses returns the built-in harness and every preset.
func (e *Engine) ListHarnesses() []HarnessInfo {
	out := []HarnessInfo{{ID: builtin.ID, Name: "Built-in", Kind: "builtin", Description: "Freeloop's own agent loop on your providers.", UsesProvider: true}}
	e.mu.Lock()
	presets := slices.Clone(e.presets)
	e.mu.Unlock()
	for _, p := range presets {
		missing := e.presetBlocked(p)
		var need *NodeNeed
		if missing == "" {
			_, missing, need = e.agentNode(p)
		}
		out = append(out, HarnessInfo{ID: p.ID, Name: p.Name, Kind: "acp", Description: p.Description, Notes: p.Notes, Letters: p.Letters, Missing: missing, Node: need, Modes: slices.Sorted(maps.Keys(p.Modes)), Custom: p.Watch != "", Registry: addedVersion(p), TakesOptimizer: e.hookProgram != "" && p.TakesCommandHook(), SignIn: len(p.SignIn) > 0, OwnCommands: runsOwnCommands(p.ID)})
	}
	return out
}

// commandCache remembers for a minute whether commands exist, since
// asking the login shell takes a moment.
type commandCache struct {
	mu   sync.Mutex
	seen map[string]commandSeen
}

type commandSeen struct {
	missing string
	at      time.Time
}

// missingCommand checks that cmd starts from the user's login shell, as an
// agent does, and says what to install when it does not.
func (e *Engine) missingCommand(cmd string) string {
	e.commands.mu.Lock()
	if c, ok := e.commands.seen[cmd]; ok && time.Since(c.at) < time.Minute {
		e.commands.mu.Unlock()
		return c.missing
	}
	e.commands.mu.Unlock()
	missing := ""
	env, err := e.localEnv(e.home, nil)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		res, err := env.Exec(ctx, environment.ExecSpec{Command: "command -v " + shellQuote(cmd), Timeout: 10 * time.Second})
		cancel()
		if err != nil || res.ExitCode != 0 {
			missing = fmt.Sprintf("%s is not on your login PATH", cmd)
			switch filepath.Base(cmd) {
			case "npx", "node", "npm":
				missing += "; " + nodeHint(goruntime.GOOS, 0)
			case "uvx", "uv":
				missing += "; " + uvHint(goruntime.GOOS)
			}
		}
	}
	e.commands.mu.Lock()
	if e.commands.seen == nil {
		e.commands.seen = map[string]commandSeen{}
	}
	e.commands.seen[cmd] = commandSeen{missing: missing, at: time.Now()}
	e.commands.mu.Unlock()
	return missing
}

// nodeHint says how to install Node.js on goos, at version needs or later (0 for
// any): Homebrew on a Mac, winget on Windows. On Linux a distribution's own package
// may be older, and Debian's and Ubuntu's leave npx out, so the snap is named.
func nodeHint(goos string, needs int) string {
	which := "Node.js"
	if needs > 0 {
		which = fmt.Sprintf("Node.js %d or later", needs)
	}
	switch goos {
	case "darwin":
		return "install " + which + " (for example with Homebrew: brew install node)"
	case "windows":
		return "install " + which + " (for example with winget install OpenJS.NodeJS.LTS) and restart Freeloop"
	}
	return "install " + which + " with npm (a distribution's own package may be older or lack npx; sudo snap install node --classic has the current one)"
}

// uvHint says how to install uv on goos.
func uvHint(goos string) string {
	switch goos {
	case "darwin":
		return "install uv (brew install uv)"
	case "windows":
		return "install uv (winget install astral-sh.uv) and restart Freeloop"
	}
	return "install uv (with your package manager)"
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// presetProfiles are the profiles the presets bring, except where a
// profile file of the same ID exists.
func (e *Engine) presetProfiles(files []config.Profile) []config.Profile {
	e.mu.Lock()
	presets := slices.Clone(e.presets)
	e.mu.Unlock()
	var out []config.Profile
	for _, p := range presets {
		if !slices.ContainsFunc(files, func(f config.Profile) bool { return f.ID == p.ID }) {
			out = append(out, config.PresetProfile(p))
		}
	}
	return out
}

// openServers are the approved MCP servers an external agent's session is given: those it
// uses, without any a deny rule closes. An agent may run a tool without asking, as Copilot
// CLI does one its server calls read-only, and no rule is looked at then; a server it was
// not given it does not have.
func (e *Engine) openServers(sid string, prof config.Profile) []config.MCPServer {
	// Deny rules are in force whether or not every file could be read.
	rules, _ := e.rules.Rules(sid)
	return slices.DeleteFunc(e.sessionServers(prof), func(s config.MCPServer) bool { return permission.ClosesMCPServer(rules, s.ID) })
}

// agentServers are the session's approved MCP servers with their secrets,
// for an external agent's session/new (MCP-004).
func (e *Engine) agentServers(ses session.Session, prof config.Profile, env config.Environment) []harness.MCPServerSpec {
	var out []harness.MCPServerSpec
	for _, s := range e.openServers(ses.ID, prof) {
		// The app's own server has the name.
		if s.ID == harness.HelperServer {
			continue
		}
		l, err := e.mcpLaunch(s)
		if err != nil {
			continue
		}
		spec := harness.MCPServerSpec{Name: s.ID, Transport: s.Transport, Command: s.Command, Args: s.Args, Env: map[string]string{}, URL: s.URL, Headers: map[string]string{}}
		for k, v := range s.Env {
			spec.Env[k] = v
		}
		for k, v := range l.Env {
			spec.Env[k] = v
		}
		for k, v := range s.Headers {
			spec.Headers[k] = v
		}
		for k, v := range l.Headers {
			spec.Headers[k] = v
		}
		out = append(out, spec)
	}
	if own, ok := e.helperServer(ses, prof, env); ok {
		out = append(out, own)
	}
	return out
}

// helperServer is the app's own MCP server for session ses's helper tools (HRN-023):
// this program, run as helper-mcp with the headless socket and the session, which the
// agent starts with its other servers. None for a helper, whose helpers would be a
// second level; for a profile that turns helpers off; in a container, where neither
// the program nor the socket is; and while the socket is not served.
func (e *Engine) helperServer(ses session.Session, prof config.Profile, env config.Environment) (harness.MCPServerSpec, bool) {
	e.mu.Lock()
	socket := e.socket
	e.mu.Unlock()
	if socket == "" || e.hookProgram == "" || ses.ParentID != "" || !prof.HelpersOn() || env.Kind == string(environment.KindDocker) {
		return harness.MCPServerSpec{}, false
	}
	return harness.MCPServerSpec{Name: harness.HelperServer, Transport: "stdio", Command: e.hookProgram, Args: []string{HelperMCPArg, socket, ses.ID}, Env: map[string]string{}, Own: true}, true
}

// HelperMCPArg is the program's first argument that runs it as the app's own MCP
// server for a session's helper tools (HRN-023).
const HelperMCPArg = "helper-mcp"
