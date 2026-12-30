package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// PresetsDir holds ACP agent presets (HRN-005, HRN-006): one YAML file per
// external harness. Adding an agent that speaks ACP needs no Go.
const PresetsDir = "presets/harnesses"

// HarnessPreset describes an external agent the generic ACP client runs.
type HarnessPreset struct {
	ID          string `yaml:"-" json:"id"`
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description"`
	// Letters are the agent's mark (GUI-034): one or two letters or digits its
	// sessions show in the sidebar and its row on the Providers page, unless the user
	// chose others. Empty takes the name's initials. Left out of JSON when empty, so a
	// preset approved before the field keeps its fingerprint.
	Letters string `yaml:"letters,omitempty" json:"letters,omitempty"`
	// Command and Args start the agent; it is run through the login shell
	// so npx and similar resolve.
	Command string   `yaml:"command" json:"command"`
	Args    []string `yaml:"args,omitempty" json:"args"`
	// Files are files of the preset's own, by plain name, for what an agent takes only as a
	// file. The app writes them (WriteAgentFiles), and FilesPlaceholder in Args is the folder
	// they are in. Left out of JSON when empty, as Letters is.
	Files map[string]string `yaml:"files,omitempty" json:"files,omitempty"`
	// Env is added to the agent's environment. Credentials never go here
	// for a subscription agent (HRN-008): it signs in on its own.
	Env map[string]string `yaml:"env,omitempty" json:"env"`
	// Modes maps the app's permission modes to the agent's session modes,
	// so changing the mode in the app also changes it in the agent.
	Modes map[string]string `yaml:"modes,omitempty" json:"modes"`
	// Notes are shown where the preset is chosen, such as how to sign in.
	Notes string `yaml:"notes,omitempty" json:"notes"`
	// Node is the oldest Node.js major the agent's package runs on, for a
	// Command of npx, node or npm (HRN-022); 0 takes any. With an older one on
	// the login PATH the app says so and offers the Node.js it can download.
	Node int `yaml:"node,omitempty" json:"node,omitempty"`
	// SignIn is the agent's own command to sign in to its account, run in a
	// terminal tab when the agent says it is not signed in (HRN-022). The
	// agent signs in by itself; the app passes nothing on (HRN-008).
	SignIn []string `yaml:"signIn,omitempty" json:"signIn,omitempty"`
	// SignInContainer runs instead of SignIn in a session's container, for an agent whose
	// own sign-in has the browser come back to a port it listens on: the user's browser
	// does not reach one in the container.
	SignInContainer []string `yaml:"signInContainer,omitempty" json:"signInContainer,omitempty"`
	// Watch is a folder whose changes restart the agent for idle sessions
	// on their next message: the source of a custom harness (HRN-011).
	Watch string `yaml:"watch,omitempty" json:"watch"`
	// Skills says how the agent is given the skills enabled in the app
	// (SKL-008): SkillsClaudePlugin passes them as a local plugin folder in
	// session/new's _meta.claudeCode.options.plugins; empty, not at all.
	Skills string `yaml:"skills,omitempty" json:"skills"`
	// HideText lists starts of messages the agent sends for machines, not
	// people, which the conversation leaves out.
	HideText []string `yaml:"hideText,omitempty" json:"hideText"`
	// MissingFileIsEmpty answers an agent's read of a file that is not there
	// with no content instead of the protocol's "not found", for an agent that
	// cannot recognize that error when it reads a file before creating it.
	MissingFileIsEmpty bool `yaml:"missingFileIsEmpty,omitempty" json:"missingFileIsEmpty"`
	// SignInCheck warns when the agent's own settings choose a sign-in its vendor's
	// terms speak against (OQ-018). Only a built-in one has it: a file names no file
	// for the app to read.
	SignInCheck *SignInCheck `yaml:"-" json:"-"`
	// DecidesItself says what the agent approves by itself, out of the broker's reach,
	// for the policy page and the check (SEC-018). Plain words; a note with a mode
	// applies in that mode only.
	DecidesItself []AgentNote `yaml:"decidesItself,omitempty" json:"decidesItself"`
	// RepoHooks are where in a project the agent finds hooks it runs by itself, with
	// no permission request reaching the broker: folders whose JSON files are hooks,
	// and JSON settings files with a "hooks" key, or that cannot be read here. In a
	// project the user has not trusted, the agent does not start while one holds any
	// (SEC-006). A name that starts with ../ is one in each folder above the project's,
	// up to the top of its Git repository.
	RepoHooks []string `yaml:"repoHooks,omitempty" json:"repoHooks"`
	// RepoRuns are where in a project the agent finds what else it acts on by itself:
	// programs it starts, such as a plugin's or an MCP server's, and rules that allow its
	// calls. A file or folder counts when it is there, whatever is in it; a name that
	// ends in /* stands for each folder in the one before, and one that starts with ../
	// for the folders above, as in RepoHooks. It keeps the agent from starting as
	// RepoHooks does, but for one on the Claude Agent SDK (LeavesProject). Left out of
	// JSON when empty, as Letters is.
	RepoRuns []string `yaml:"repoRuns,omitempty" json:"repoRuns,omitempty"`
	// AsksNobody are settings of the agent's own on which it asks nobody about what it does,
	// as goose on a provider that is an agent it starts with the questions turned off: no
	// rule, no protected path and no mode of the session would hold. While one has such a
	// value the agent does not start and takes no message (SEC-003, OQ-072). Left out of
	// JSON when empty, as Letters is.
	AsksNobody []UnaskedSetting `yaml:"asksNobody,omitempty" json:"asksNobody,omitempty"`
	// InputCountsCache says the input tokens the agent reports for a turn include
	// the cached ones, as OpenAI's and Gemini's APIs count them, where the app counts
	// them apart and prices them lower (PRV-008). Without it a turn that mostly read
	// the cache cost about ten times what it did.
	InputCountsCache bool `yaml:"inputCountsCache,omitempty" json:"inputCountsCache"`
	// MCPTitle is what the agent puts between an MCP server's name and its tool's in
	// the title it first gives a call, for one that marks no call with its tool: _ in
	// OpenCode's github_create_issue. Deny rules and guard hooks for MCP tools go by it
	// (SEC-002); without it, and without a mark the app knows, the app cannot tell which
	// tool the agent asks about. Not for an agent whose title may be its model's words,
	// which could then name another tool: Copilot CLI shows a call's own description
	// there. Left out of JSON when empty, as Letters is.
	MCPTitle string `yaml:"mcpTitle,omitempty" json:"mcpTitle,omitempty"`
	// MCPUnsaid says the agent was seen to ask about an MCP tool without saying whose it
	// is, so a deny rule for one has the user asked about each of its MCP calls and bypass
	// mode refuse them. The policy page and the check say so (SEC-018).
	MCPUnsaid bool `yaml:"mcpUnsaid,omitempty" json:"mcpUnsaid,omitempty"`
	// Sandbox is what the agent needs in the container the app makes for a sandboxed session
	// (ENV-012). Without it the agent runs there too, and reaches the hosts the environment
	// lists alone. Left out of JSON when empty, as Letters is.
	Sandbox *AgentSandbox `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
	// Registry is where the preset came from when it was added from an ACP agent
	// registry (HRN-015): the agent's entry and version, and for a downloaded
	// program its archive and that archive's SHA-256, all inside what is approved.
	Registry *RegistrySource `yaml:"registry,omitempty" json:"registry,omitempty"`
	// Builtin is set for presets that ship with the app.
	Builtin bool `yaml:"-" json:"builtin"`
}

// AgentSandbox is what an agent needs in a sandbox's container, which has no network, no
// home folder and no login of the user's.
type AgentSandbox struct {
	// Hosts are those the agent itself needs, for its model and to sign in, besides the ones
	// the environment lists.
	Hosts []string `yaml:"hosts,omitempty" json:"hosts,omitempty"`
	// Quiet are hosts it tries and does without, for telemetry or updates. They are refused
	// like any other, and the user is not told.
	Quiet []string `yaml:"quiet,omitempty" json:"quiet,omitempty"`
	// Env is added to its environment there.
	Env map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	// Login are the files in the home folder that hold its login, and as little else as the
	// agent allows. They are in a folder of their own, LoginDir, which all of this agent's
	// sandboxes have, so that the user signs in once. The app makes the links to it and reads
	// none (HRN-008).
	Login []string `yaml:"login,omitempty" json:"login,omitempty"`
	// SignIn are the arguments with which the agent's own program signs in, there.
	SignIn []string `yaml:"signIn,omitempty" json:"signIn,omitempty"`
}

// LoginDir is where a sandbox's container has the agent's login.
const LoginDir = "/login"

// FilesPlaceholder stands in a preset's Args for the folder its Files are in.
const FilesPlaceholder = "{files}"

// AgentNote is one thing an agent decides by itself.
type AgentNote struct {
	Mode string `yaml:"mode,omitempty" json:"mode"`
	Text string `yaml:"text" json:"text"`
}

// SignInCheck is a sign-in chosen in an agent's own JSON settings. The app reads the
// choice and no credentials (HRN-008), and does not change it.
type SignInCheck struct {
	// File is the settings file, relative to the home folder.
	File string
	// Keys are where the choice can be, each a path of JSON keys.
	Keys [][]string
	// Value is the sign-in to warn of.
	Value string
	// Warning is told to the user in the session.
	Warning string
}

// ClaudeCodePresetID is the preset for Claude Code (HRN-006).
const ClaudeCodePresetID = "claude-code"

// TakesCommandHook reports an agent that runs a plugin's hook before each shell
// command, which is how a token optimizer reaches an agent that runs its commands
// itself (HRN-019).
func (p HarnessPreset) TakesCommandHook() bool { return p.Skills == SkillsClaudePlugin }

// ReportsCalls reports an agent that can say what each model call used, as it
// finishes, and not only what a turn did when the turn ends (PRV-008).
func (p HarnessPreset) ReportsCalls() bool { return p.Skills == SkillsClaudePlugin }

// TakesRules reports an agent the app can tell that its rules alone decide, so that nothing
// the agent's own settings allow gets past them (SEC-015).
func (p HarnessPreset) TakesRules() bool { return p.Skills == SkillsClaudePlugin }

// LeavesProject reports an agent the app can tell to take the user's settings and none
// of the project's, so that in a project the user has not trusted it starts and leaves
// alone what it would act on there (SEC-006).
func (p HarnessPreset) LeavesProject() bool { return p.Skills == SkillsClaudePlugin }

// UnaskedSetting is a setting an agent says it has (ACP's session config options), by its ID,
// and the values on which the agent asks nobody.
type UnaskedSetting struct {
	Setting string   `yaml:"setting" json:"setting"`
	Values  []string `yaml:"values" json:"values"`
	// Instead says what the user can do, after what is wrong: "Choose another provider."
	Instead string `yaml:"instead" json:"instead"`
}

// SkillsClaudePlugin is the HarnessPreset.Skills way of agents built on the
// Claude Agent SDK, whose ACP adapter passes _meta.claudeCode.options on to
// the SDK.
const SkillsClaudePlugin = "claude-plugin"

// BuiltinPresets ship with the app; a file with the same ID replaces one.
// The Claude Code preset runs the ACP adapter for Claude Code (first
// published by Zed as @zed-industries/claude-code-acp, now
// @agentclientprotocol/claude-agent-acp), pinned to a version, which drives
// the unmodified Claude Code SDK; Claude Code signs in by itself and the app
// passes it no credentials (OQ-005, HRN-008).
func BuiltinPresets() []HarnessPreset {
	return []HarnessPreset{{
		ID:          ClaudeCodePresetID,
		Name:        "Claude Code",
		Letters:     "CC",
		Description: "Use your Claude subscription or Anthropic account. FreeLoop starts Claude Code, which signs in by itself.",
		Command:     "npx",
		Args:        []string{"-y", "@agentclientprotocol/claude-agent-acp@0.119.2"},
		// The adapter and Claude Code both need Node.js 22. Claude Code asks to sign
		// in when it first starts.
		Node:   22,
		SignIn: []string{"npx", "-y", "@anthropic-ai/claude-code@2.1.355"},
		// Accept edits and bypass are the broker's to apply: in Claude Code's own
		// acceptEdits and bypassPermissions it approves for itself, and wrote into .git/
		// in bypass (SEC-005, SEC-015). Auto stays the agent's, as OQ-032 chose.
		Modes:  map[string]string{"ask": "default", "accept_edits": "default", "plan": "plan", "auto": "auto", "bypass": "default"},
		Notes:  "Needs Node.js 22 or later, which FreeLoop can download for it. Sign in once: Sign in, in the session's Terminal tab or in the session when it asks, starts Claude Code there to sign in; FreeLoop never sees or stores the login.",
		Skills: SkillsClaudePlugin,
		DecidesItself: []AgentNote{{
			Mode: "auto",
			Text: "In auto mode Claude Code approves its own tool calls, and what it does not ask about never reaches FreeLoop. Your deny rules hold all the same. A command that builds what it runs, such as $a push, is not refused there as it is in bypass mode.",
		}, {
			Text: "What Claude Code's own settings allow does not count here. What they forbid it still holds, and what they have it ask about it asks FreeLoop. Without asking, it runs commands that only read, such as ls, calls that a hook of yours allows, and what a subagent does whose definition sets permissionMode to acceptEdits or auto.",
		}, {
			Text: "Claude Code gets your deny rules when it starts, so they hold for what it does without asking too. It refuses such a call itself: the session shows the call as failed, and it is not counted among what the policy held. A new rule for files or MCP tools reaches it when the agent starts again. FreeLoop looks at each command itself, so a rule for commands holds at once and is counted; in a container, and in a project you have not trusted, it cannot, and there such a rule also reaches the agent when it starts again and finds a flag only where the rule has it. If an organization manages your Claude Code, its settings decide instead.",
		}, {
			Text: "In a trusted project Claude Code starts the MCP servers of the project's .mcp.json and the helpers its .claude/settings.json names without asking, and a hook there can allow its calls. In a project you have not trusted it leaves the project's settings, its CLAUDE.md included, alone.",
		}},
		// It reads a .mcp.json in every folder above the project's, past the repository's
		// top too, and settings in the project's own folder alone.
		RepoRuns: []string{".claude/settings.json", ".claude/settings.local.json", ".mcp.json", "../.mcp.json"},
		Sandbox: &AgentSandbox{
			Hosts: []string{"api.anthropic.com", "claude.ai", "platform.claude.com"},
			// The connectors of the user's Claude account, their mail among them, would be a way
			// out of the sandbox.
			Quiet: []string{"mcp-proxy.anthropic.com", "http-intake.logs.us5.datadoghq.com", "browser-intake-us5-datadoghq.com", "downloads.claude.ai", "storage.googleapis.com", "raw.githubusercontent.com"},
			// Its login apart from its settings and conversations. Claude Code does not document
			// the variable, so look at it with each new pin (TestAgentsInTheSandbox).
			Env:    map[string]string{"CLAUDE_SECURESTORAGE_CONFIG_DIR": LoginDir, "DISABLE_AUTOUPDATER": "1"},
			SignIn: []string{"--cli", "auth", "login"},
		},
		Builtin: true,
	}, {
		ID:          "gemini-cli",
		Name:        "Gemini CLI",
		Letters:     "GE",
		Description: "Google's agent, with a Gemini API key.",
		Command:     "npx",
		Args:        []string{"-y", "@google/gemini-cli@0.66.0", "--acp", "--admin-policy=" + FilesPlaceholder + "/freeloop.toml"},
		Files:       map[string]string{"freeloop.toml": geminiRules},
		Node:        20,
		Modes:       askingModes("default", "plan"),
		Notes:       "Needs Node.js 20 or later, which FreeLoop can download for it, and a Gemini API key: add GEMINI_API_KEY as a secret of the session's environment. Do not use a Google login with it: individuals' sign-in no longer works, and Google's terms treat third-party access through one as grounds for suspending an account.",
		SignInCheck: &SignInCheck{
			File:  filepath.Join(".gemini", "settings.json"),
			Keys:  [][]string{{"security", "auth", "selectedType"}, {"selectedAuthType"}},
			Value: "oauth-personal",
			Warning: "Your Gemini CLI settings choose a Google login, and Gemini CLI uses that here too. Google's terms treat third-party access through such a login as grounds for suspending an account, " +
				"and they do not say whether another app starting Gemini CLI counts. Choose an API key in Gemini CLI, with GEMINI_API_KEY as a secret of this session's environment.",
		},
		HideText: []string{"[MODE_UPDATE]"},
		// 0.66.0 gets the error as a plain object, so its check for one that
		// means "not found" fails, and it refuses to create the file.
		MissingFileIsEmpty: true,
		// Its turn's input is Gemini's promptTokenCount, which holds the cached part.
		InputCountsCache: true,
		DecidesItself: []AgentNote{
			{Text: "What Gemini CLI's own settings allow does not count here (tools.allowed, a rule in ~/.gemini/policies). You are asked about what a rule there forbids, and bypass mode allows it, so forbid it in FreeLoop too; a tool you turned off there (tools.exclude) stays off. Without asking, it runs commands that only read, and the tools of an MCP server its settings mark with trust in a folder you trusted in Gemini CLI. Your deny rules do not apply to those. If an organization manages your Gemini CLI, its rules decide instead."},
			{Text: "Gemini CLI does not name the command it asks about where FreeLoop's rules look. You are asked about each one, whatever your allow rules say, and while you have a deny rule for commands bypass mode refuses them."},
		},
		MCPUnsaid: true,
		Sandbox:   &AgentSandbox{Hosts: []string{"generativelanguage.googleapis.com"}, Quiet: []string{"play.googleapis.com"}},
		Builtin:   true,
	}, {
		ID:          "codex",
		Name:        "Codex CLI",
		Letters:     "CX",
		Description: "OpenAI's agent, with an API key or your ChatGPT plan.",
		Command:     "npx",
		Args:        []string{"-y", "@agentclientprotocol/codex-acp@2.5.0"},
		SignIn:      []string{"npx", "-y", "@openai/codex@0.172.0", "login"},
		// With a code to enter in the browser, rather than a page on localhost:1455.
		SignInContainer: []string{"npx", "-y", "@openai/codex@0.172.0", "login", "--device-auth"},
		// Its read-only mode is the one that asks before an edit, and the app
		// decides what to allow; its default asks only about what it finds
		// unsafe.
		Modes: askingModes("read-only", "read-only"),
		Env:   map[string]string{"NO_BROWSER": "1", "DEFAULT_AUTH_REQUEST": `{"methodId":"api-key"}`},
		Notes: "Needs Node.js, which FreeLoop can download for it. Add CODEX_API_KEY or OPENAI_API_KEY as a secret of the session's environment, or sign in once: Sign in, in the session's Terminal tab or in the session when it asks, runs Codex's own login there; FreeLoop never sees or stores the login. OpenAI's documents do not say whether another app may start Codex on a ChatGPT plan, and they recommend an API key for automation, so use one for schedules.",
		DecidesItself: []AgentNote{
			{Text: "Codex runs an MCP tool its server marks as read-only without asking, so a deny rule for that tool alone does not stop it. Under a deny rule for all of a server's tools FreeLoop does not give Codex the server."},
			{Text: "What your own rules in ~/.codex/rules allow Codex runs without asking, so your deny rules do not apply to it."},
			{Text: "The MCP servers in a trusted project's .codex/config.toml start without asking, and what its .codex/rules allow runs without asking. In a project you have not trusted, Codex does not start while it has any."},
		},
		// Its adapter tells it that each session's folder is a trusted one, so it takes these
		// whatever the user answered Codex about the folder. An agent of .codex/agents can
		// have servers and a sandbox of its own, by Codex's documents.
		RepoRuns: []string{".codex/config.toml", ".codex/rules", ".codex/agents"},
		Sandbox: &AgentSandbox{
			Hosts: []string{"api.openai.com", "chatgpt.com", "auth.openai.com"},
			Quiet: []string{"api.github.com"},
			// Its own sandbox cannot start in the app's. This has it leave that out and ask
			// about each command, so look at it with each new pin (TestAgentsInTheSandbox).
			Env:    map[string]string{"CODEX_PATH": "/opt/freeloop/codex.js"},
			Login:  []string{".codex/auth.json"},
			SignIn: []string{"cli", "login", "--device-auth"},
		},
		Builtin: true,
	}, {
		ID:          "goose",
		Name:        "goose",
		Letters:     "GO",
		Description: "Block's open-source agent, on the provider you set up for it.",
		Command:     "goose",
		Args:        []string{"acp"},
		// Its default approves every tool call. It has no read-only mode that
		// keeps reading: plan is chat, with no tools at all.
		Modes: askingModes("approve", "chat"),
		// The mode an agent is started in that goose runs as its provider. Claude Code's
		// own program then keeps to it, whatever mode the session is given.
		Env:   map[string]string{"GOOSE_MODE": "approve"},
		Notes: gooseNotes(),
		DecidesItself: []AgentNote{
			{Text: "goose does not ask about a tool you set to always allow in goose itself, so your deny rules do not apply to it."},
			{Text: "A script in goose's Code Mode, and a subagent started from a recipe or with another agent as its provider, can run commands goose does not ask about. While you have a deny rule for commands, you are asked about each of them, and bypass mode refuses them."},
			{Text: "goose can run another agent as its provider, such as Claude Code or Copilot CLI. It does not say what kind of call that agent asks about, so you are asked about each one, and bypass mode refuses them."},
			{Text: "The plugins in a trusted project's .agents/plugins folder run their hooks and start their programs without asking. In a project you have not trusted, goose does not start while it has any."},
		},
		// It starts Gemini CLI with --yolo and Cursor's agent with --force, whatever its mode,
		// Pi asks nobody by its own documents, and Codex's own program cannot ask there. The
		// other agents it can run ask (TestGooseOnAnotherAgent).
		AsksNobody: []UnaskedSetting{{
			Setting: "provider", Values: []string{"gemini-cli", "cursor-agent", "pi-acp", "codex"},
			Instead: "Choose another provider with goose configure (or in GOOSE_PROVIDER, if you set it), or start Gemini CLI or Codex itself in FreeLoop.",
		}},
		// It turns on every plugin it finds there. Its setting to leave them out takes the
		// place of the user's own list, and misses a path goose spells another way.
		RepoRuns: []string{".agents/plugins/*"},
		Builtin:  true,
	}, {
		ID:          "opencode",
		Name:        "OpenCode",
		Letters:     "OC",
		Description: "The open-source agent, on the providers you set up for it.",
		Command:     "npx",
		Args:        []string{"-y", "opencode-ai@1.19.5", "acp"},
		SignIn:      []string{"npx", "-y", "opencode-ai@1.19.5", "auth", "login"},
		Modes:       askingModes("build", "plan"),
		// Its default allows every tool without asking, and so did its settings, the user's
		// or a trusted project's, until issue 182. The last of its rules that fits a call
		// decides, so these are for a name no settings use, which puts them last: "**" is
		// any tool, for its agents build and plan too, whose own rules come after all
		// others. "tas?" is the task tool, which starts a subagent: over ACP a subagent's
		// question is lost, and one with rules of its own asked nobody.
		Env: map[string]string{
			"OPENCODE_PERMISSION":     `{"*":"ask","**":"ask","tas?":"deny"}`,
			"OPENCODE_CONFIG_CONTENT": `{"mode":{"build":{"permission":{"**":"ask","tas?":"deny"}},"plan":{"permission":{"**":"ask","tas?":"deny"}}}}`,
		},
		Notes: "Needs Node.js, which FreeLoop can download for it. Add a provider once with Sign in, in the session's Terminal tab, which runs OpenCode's own opencode auth login there, or add its API key as a secret of the session's environment. Without one it uses OpenCode's own hosted free models, so your prompts and code go there. FreeLoop sets OPENCODE_CONFIG_CONTENT for it, so keep settings of your own in OpenCode's files.",
		// Each call is first titled by its tool's name, github_create_issue.
		MCPTitle: "_",
		DecidesItself: []AgentNote{
			{Text: "What permission allows in OpenCode's settings, yours or a trusted project's, does not count here. You are asked about what it denies, and bypass mode allows it, so deny it in FreeLoop too. OpenCode starts no subagents here. A slash command of yours or a trusted project's that names an agent runs by that agent's own rules, so your deny rules may not apply to it."},
			{Text: "The plugins, tools and MCP servers a trusted project sets up for OpenCode (opencode.json and .opencode) start without asking. In a project you have not trusted, OpenCode does not start while it has any."},
		},
		// Its settings to leave a project's out still load the project's plugins. What
		// is left out here holds text alone, such as .opencode/skill and the plans it writes.
		RepoRuns: andAbove("opencode.json", "opencode.jsonc", ".opencode/opencode.json", ".opencode/opencode.jsonc",
			".opencode/agent", ".opencode/agents", ".opencode/command", ".opencode/commands", ".opencode/mode", ".opencode/modes",
			".opencode/plugin", ".opencode/plugins", ".opencode/tool", ".opencode/tools"),
		// The hosts of its own models and of its list of all. Those of a provider the user
		// signs it in to are for them to list.
		Sandbox: &AgentSandbox{
			Hosts:  []string{"opencode.ai", "models.opencode.ai"},
			Login:  []string{".local/share/opencode/auth.json"},
			SignIn: []string{"auth", "login"},
		},
		Builtin: true,
	}, {
		// GitHub's own agent, which GitHub offers over ACP for other apps to start;
		// it signs in by itself (HRN-008).
		ID:          "copilot",
		Name:        "Copilot CLI",
		Letters:     "CP",
		Description: "GitHub's agent, with your Copilot plan.",
		Command:     "npx",
		Args:        []string{"-y", "@github/copilot@1.0.109", "--acp"},
		SignIn:      []string{"npx", "-y", "@github/copilot@1.0.109", "login"},
		// Its autopilot mode turns on its own allow-all, so no app mode maps to it.
		Modes: askingModes("https://agentclientprotocol.com/protocol/session-modes#agent", "https://agentclientprotocol.com/protocol/session-modes#plan"),
		// A COPILOT_ALLOW_ALL in the user's shell would approve every tool call.
		Env:   map[string]string{"COPILOT_ALLOW_ALL": "false"},
		Notes: "Needs Node.js, which FreeLoop can download for it, and a Copilot plan, your own or one an organization gives you. Sign in once: Sign in, in the session's Terminal tab or in the session when it asks, runs Copilot CLI's own login there; FreeLoop never sees or stores the login. Each message uses the plan's premium requests as it would in a terminal, and an organization's Copilot policy must allow Copilot CLI.",
		DecidesItself: []AgentNote{
			{Text: "Copilot CLI runs commands it recognizes as read-only without asking, and what you once allowed for a folder in its terminal (\"don't ask again\") it allows here too."},
			{Text: "Copilot CLI runs an MCP tool its server marks as read-only without asking, so a deny rule for that tool alone does not stop it. Under a deny rule for all of a server's tools FreeLoop does not give Copilot CLI the server."},
			{Text: "A trusted project's hooks for Copilot CLI run without asking and can approve its tool calls. In a project you have not trusted, Copilot CLI does not start while it has any."},
		},
		MCPUnsaid: true,
		// Its ACP mode trusts the folder it is started in, and runs these hooks even
		// there, and those of the repository the folder is in; it has no setting the app
		// could pass to stop them.
		RepoHooks: andAbove(".github/hooks", ".github/copilot/settings.json", ".github/copilot/settings.local.json", ".claude/settings.json", ".claude/settings.local.json"),
		// Its turn's input is the model's prompt_tokens, which hold the cached part; it
		// keeps the uncached input as a figure of its own.
		InputCountsCache: true,
		Sandbox: &AgentSandbox{
			Hosts: []string{"github.com", "api.github.com", "*.githubcopilot.com"},
			Quiet: []string{"copilot-telemetry.githubusercontent.com", "origin-tracker.githubusercontent.com", "collector.github.com", "default.exp-tas.com"},
			// Where it keeps its login without a keychain, with the folders it trusts and the
			// list of its plugins.
			Login:  []string{".copilot/config.json"},
			SignIn: []string{"login"},
		},
		Builtin: true,
	}, {
		// Snowflake's agent, which Snowflake documents for editors to start over ACP;
		// it signs in by itself, through the user's Snowflake connection (HRN-008). It
		// needs Snowflake's service, so make verify-agents cannot run it.
		ID:          "cortex-code",
		Name:        "Cortex Code",
		Letters:     "CO",
		Description: "Snowflake's agent, on your Snowflake account.",
		Command:     "cortex",
		Args:        []string{"acp", "serve"},
		// It offers its modes as a setting and not as ACP's session modes. Standard asks
		// about what it rates risky; bypass approves everything, so no app mode maps to
		// it, nor to its auto mode, which only a flag at its start turns on.
		Modes: askingModes("standard", "plan"),
		Notes: cortexNotes(),
		DecidesItself: []AgentNote{
			{Text: "In its standard mode Cortex Code reads and searches files without asking, and may create files and run commands it rates safe without asking too: what it does not ask about never reaches FreeLoop, and your deny rules do not apply to it."},
			{Text: "It runs SQL in Snowflake through its own connection, with that connection's role. It asks before SQL that writes; queries that only read may run without asking."},
			{Text: "Rules in ~/.snowflake/cortex/permissions.json, your own Claude Code hooks in ~/.claude/settings.json and an administrator's managed settings can approve its tool calls too."},
			{Text: "A trusted project's hooks for Cortex Code run without asking and can approve its tool calls. In a project you have not trusted, Cortex Code does not start while it has any."},
		},
		// Its documents name these as a project's settings and hooks, Claude Code's
		// among them. They do not say whether it looks in the folders above.
		RepoHooks: andAbove(".cortex/settings.json", ".cortex/settings.local.json", ".claude/settings.json", ".claude/settings.local.json", ".snowflake/cortex/settings.json"),
		Builtin:   true,
	}}
}

// geminiRules are what Gemini CLI goes by before its own settings (SEC-015, issue 182). By
// itself it ran unasked what tools.allowed or a rule file of the user's allows, in plan mode
// too, and what a project's do in a folder the user trusted in it. They leave to it what only
// reads, and plan mode's files: its tools write nothing but its plan there.
const geminiRules = `# FreeLoop gives Gemini CLI these rules, which come before those of its own settings: it
# asks about whatever can change something or send something away, and FreeLoop's rules
# decide. In plan mode it refuses what it refuses there by itself.

[[rule]]
toolName = ["run_shell_command", "discovered_tool_*", "write_file", "replace"]
decision = "ask_user"
priority = 500
modes = ["default", "autoEdit", "yolo"]

[[rule]]
toolName = "web_fetch"
decision = "ask_user"
priority = 500

[[rule]]
toolName = "*"
mcpName = "*"
decision = "ask_user"
priority = 500
modes = ["default", "autoEdit", "yolo"]

[[rule]]
toolName = ["run_shell_command", "discovered_tool_*"]
decision = "deny"
priority = 500
modes = ["plan"]
denyMessage = "You are in Plan Mode with access to read-only tools."

[[rule]]
toolName = "*"
mcpName = "*"
decision = "deny"
priority = 500
modes = ["plan"]
denyMessage = "You are in Plan Mode with access to read-only tools."

[[rule]]
toolName = "*"
mcpName = "*"
toolAnnotations = { readOnlyHint = true }
decision = "ask_user"
priority = 510
modes = ["plan"]
`

// andAbove is these places in a project, and the same in the folders above it (RepoHooks).
func andAbove(places ...string) []string {
	out := slices.Clone(places)
	for _, p := range places {
		out = append(out, "../"+p)
	}
	return out
}

// askingModes maps the app's modes to an agent's: plan to its read-only mode,
// and all the others to the mode in which it asks before acting, so every
// action reaches the permission broker, which applies the session's real mode
// (SEC-003). An agent left to approve its own edits would act out of the
// app's sight, whichever folder they land in.
func askingModes(asks, readOnly string) map[string]string {
	return map[string]string{"ask": asks, "accept_edits": asks, "plan": readOnly, "bypass": asks}
}

// RegistrySource is a preset's entry in an ACP agent registry.
type RegistrySource struct {
	ID      string `yaml:"id" json:"id"`
	Version string `yaml:"version" json:"version"`
	// Archive and SHA256 are set for a program downloaded from its publisher.
	Archive string `yaml:"archive,omitempty" json:"archive,omitempty"`
	SHA256  string `yaml:"sha256,omitempty" json:"sha256,omitempty"`
}

// Fingerprint identifies what a preset runs. One from a file runs only after the
// user approved exactly this.
func (p HarnessPreset) Fingerprint() string {
	return commandFingerprint("preset", p)
}

// Validate reports a preset that cannot run.
func (p HarnessPreset) Validate() error {
	switch {
	case !idPattern.MatchString(p.ID) || p.ID == "builtin":
		return fieldErr("id", "%q must be lowercase letters, digits and dashes, and not builtin", p.ID)
	case strings.TrimSpace(p.Name) == "":
		return fieldErr("name", "a name is required")
	case strings.TrimSpace(p.Command) == "":
		return fieldErr("command", "a command is required")
	case p.Letters != "" && !sourceLetters.MatchString(p.Letters):
		return fieldErr("letters", "%q is not one or two letters or digits", p.Letters)
	case p.Skills != "" && p.Skills != SkillsClaudePlugin:
		return fieldErr("skills", "%q is not a way to give the agent skills; use %s or leave it out", p.Skills, SkillsClaudePlugin)
	}
	for k := range p.Env {
		if !varName.MatchString(k) {
			return fieldErr("env", "%q is not a valid variable name", k)
		}
	}
	for name := range p.Files {
		if !fileName.MatchString(name) {
			return fieldErr("files", "%q is not a plain file name", name)
		}
	}
	named := slices.ContainsFunc(p.Args, func(a string) bool { return strings.Contains(a, FilesPlaceholder) })
	switch {
	case len(p.Files) > 0 && !named:
		return fieldErr("files", "no argument names their folder, %s, so the agent would not find them", FilesPlaceholder)
	case named && len(p.Files) == 0:
		return fieldErr("args", "%s is the folder of the preset's files, and it has none", FilesPlaceholder)
	}
	if b := p.Sandbox; b != nil {
		if err := validHosts(slices.Concat(b.Hosts, b.Quiet)); err != nil {
			return fieldErr("sandbox", "%v", err)
		}
		for k := range b.Env {
			if !varName.MatchString(k) {
				return fieldErr("sandbox", "%q is not a valid variable name", k)
			}
		}
		for _, l := range b.Login {
			if l == "." || !fs.ValidPath(l) || strings.ContainsAny(l, "\\\n") {
				return fieldErr("sandbox", "login %q must be a file in the home folder, such as .agent/auth.json", l)
			}
		}
	}
	for i, u := range p.AsksNobody {
		if strings.TrimSpace(u.Setting) == "" || len(u.Values) == 0 || slices.Contains(u.Values, "") {
			return fieldErr(fmt.Sprintf("asksNobody[%d]", i), "needs the setting and the values on which the agent asks nobody")
		}
	}
	return nil
}

// LoadPresets returns the built-in presets with those in presets/harnesses/
// on top, sorted by ID.
func LoadPresets(dir string) ([]HarnessPreset, []Issue) {
	out := BuiltinPresets()
	pdir := filepath.Join(dir, PresetsDir)
	issues, err := eachYAML(pdir, func(id string, b []byte) *Issue {
		var p HarnessPreset
		if err := strictDecode(b, &p); err != nil {
			return &Issue{Line: yamlErrorLine(err), Message: err.Error()}
		}
		p.ID = id
		if err := p.Validate(); err != nil {
			is := Issue{Message: err.Error()}
			if fe, ok := errors.AsType[fieldError](err); ok {
				is.Field, is.Message, is.Line = fe.field, fe.msg, fieldLine(b, fe.field)
			}
			return &is
		}
		out = append(slices.DeleteFunc(out, func(x HarnessPreset) bool { return x.ID == id }), p)
		return nil
	})
	if err != nil {
		issues = []Issue{{File: pdir, Message: err.Error()}}
	}
	slices.SortFunc(out, func(a, b HarnessPreset) int { return strings.Compare(a.ID, b.ID) })
	return out, issues
}

// PresetProfile is the profile each preset brings, so the agent can be
// chosen in the new-session form without writing a profile first.
func PresetProfile(p HarnessPreset) Profile {
	return Profile{ID: p.ID, Name: p.Name, Description: p.Description, Harness: p.ID}
}

// RemovePreset deletes presets/harnesses/<id>.yaml.
func RemovePreset(dir, id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("config: %q is not a preset", id)
	}
	if err := os.Remove(filepath.Join(dir, PresetsDir, id+".yaml")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

// SavePreset writes presets/harnesses/<id>.yaml.
func SavePreset(dir string, p HarnessPreset) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return saveYAML(filepath.Join(dir, PresetsDir), p.ID, p)
}

// DirFingerprint describes the files below dir by path, size and
// modification time, skipping dot folders, so a poll can tell a change;
// "" when dir cannot be read.
func DirFingerprint(dir string) string {
	var sb strings.Builder
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != dir && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			fmt.Fprintf(&sb, "%s/%d/%d\n", p, fi.Size(), fi.ModTime().UnixNano())
		}
		return nil
	})
	return sb.String()
}

// gooseNotes says how to install goose: with Homebrew on a Mac, from its own
// instructions elsewhere.
func cortexNotes() string {
	install := "curl -LsS https://ai.snowflake.com/static/cc-scripts/install.sh | sh in a terminal"
	if runtime.GOOS == "windows" {
		install = "irm https://ai.snowflake.com/static/cc-scripts/install.ps1 | iex in PowerShell"
	}
	return "Install it with Snowflake's installer (" + install + ") and run cortex once to choose its Snowflake connection. " +
		"It signs in by itself, in your browser or with a programmatic access token; FreeLoop never sees or stores the login. " +
		"It uses the connection its settings choose, and bills AI credits to that Snowflake account. Its role needs SNOWFLAKE.CORTEX_USER; trial accounts cannot use it."
}

func gooseNotes() string {
	install := "Install it (see goose's own instructions; tested with 1.57.0)"
	if runtime.GOOS == "darwin" {
		install = "Install it (brew install block-goose-cli; tested with 1.57.0)"
	}
	return install + " and choose its provider and key once by running goose configure in a terminal."
}
