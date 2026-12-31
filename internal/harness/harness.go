// Package harness defines what every harness offers the engine (HRN-001):
// the built-in loop and external agents over ACP. The GUI never
// special-cases one; everything it shows comes from the events a session
// emits.
package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/web"
)

// Emitter records an event in the session's transcript; the store persists
// it before the UI sees it.
type Emitter func(typ event.Type, data any)

// Folder is a folder added to a session besides its own (ENV-011). Trusted says it
// is a trusted project of its own, whose instruction files the agent may read.
type Folder struct {
	Path    string
	Trusted bool
}

// Params is what a session runs with.
type Params struct {
	// AllowUnattended says why auto or bypass mode cannot hold for the session, or
	// nil when it can; for a mode the user chose approving an agent's plan.
	AllowUnattended func(permission.Mode) error
	SessionID       string
	Env             environment.Environment
	Broker          *permission.Broker
	Provider        provider.Provider
	Model           string
	// Fallback takes a model call the provider keeps failing with
	// retryable errors (PRV-010); nil for none.
	Fallback *Fallback
	// ContextWindow is the model's context size in tokens; 0 when unknown,
	// which turns automatic compaction off (HRN-013).
	ContextWindow int
	Effort        string
	Mode          permission.Mode
	// History restores a built-in session's context after a restart.
	History []provider.Message
	// Attachment reads one of the session's stored images, for history
	// that names images restored without their data (SES-015).
	Attachment func(name string) ([]byte, error)
	// DisabledTools are not offered to the model (the environment's tool
	// list, ENV-002).
	DisabledTools []string
	// Profile settings (HRN-003): text added to the system prompt, the only
	// tools offered when set, a cap on model calls per prompt (the
	// harness's own when 0), and whether project instruction files are
	// left out.
	SystemPrompt   string
	Tools          []string
	MaxTurns       int
	NoInstructions bool
	// Trusted, when set, is asked before every model call; project
	// instruction files are read only while it returns true (SEC-006).
	Trusted func() bool
	// Folders, when set, are the folders the user added to the session besides its
	// own (ENV-011), asked before every model call so a change holds at the next.
	Folders func() []Folder
	// Skills are the session's enabled skills, asked at every model call
	// so toggles apply at once (SKL-002, SKL-004); nil means none.
	Skills SkillSource
	// SkillPlugin is a folder, as the session's environment sees it, laid
	// out as a Claude Code plugin with the session's enabled skills, for an
	// external agent whose preset takes one (SKL-008); "" for none.
	SkillPlugin string
	// MCP are the session's MCP tools (MCP-003), asked at every model call
	// so servers that start or stop are picked up; nil means none.
	MCP MCPSource
	// Subagents runs the task tool's child agents (HRN-014); nil offers no
	// task tool, as for a subagent itself.
	Subagents Subagents
	// OwnSubagents shows the subagents an external agent starts by itself (HRN-025);
	// nil has the agent say nothing of them, as while it is only read from.
	OwnSubagents OwnSubagents
	// MessageWaits says that a message waits for the turn to end. A turn that goes on
	// only for the agent's own subagents ends for it (HRN-025); nil for none, ever.
	MessageWaits func() bool
	// OwnTurn makes what an external agent went on to do by itself a turn (HRN-026) and
	// returns its context. The session records its start, and the engine has it followed by
	// OwnTurns.OwnTurn. It returns nil while a turn goes on, which that is a part of then; nil
	// itself is for none, ever.
	OwnTurn func() context.Context
	// Web backs the web_fetch and web_search tools (HRN-017); nil offers
	// neither.
	Web WebSource
	// Optimizer rewrites the shell tool's approved commands so their output
	// costs fewer tokens (HRN-019); nil for none.
	Optimizer CommandOptimizer
	// MCPServers are passed to an external agent on session creation, so
	// it uses the same servers (MCP-004). Secrets are resolved.
	MCPServers []MCPServerSpec
	// Options are the choices the session's agent last reported, put back when it
	// starts again, since a new process begins with its defaults (PRV-014).
	Options []OptionValue
	// ExternalID, when set, is the harness-side session to load instead of
	// starting a new one (SES-003).
	ExternalID string
	// Recap, when set, is the conversation so far as text, for an agent that could
	// not load ExternalID and so starts with no memory of it (SES-003).
	Recap func() string
	Emit  Emitter
}

// CommandOptimizer is asked about every shell command the broker has approved,
// so switching it applies from the next command (HRN-019).
type CommandOptimizer interface {
	// Rewrite is asked with raw set when the model wants the command as written:
	// nothing rewrites it, but the variables stay, so rtk recall finds its data.
	Rewrite(ctx context.Context, command string, raw bool) Rewrite
	// Original returns what the model wrote, for a command it made for an external
	// agent's hook: the agent asks about what it is going to run.
	Original(command string) (original, via string, ok bool)
	// Folder returns, once, the folder the agent's hook said it runs a command it made
	// in: "" when the hook did not say, or when asked again with no hook having made
	// the command since, as for a rewrite the model wrote out itself.
	Folder(command string) string
}

// Rewrite is what to run for an approved command. Via names the optimizer when
// Command differs from what was approved; it is empty when the command stays
// as it is. Env is added to the command either way, while an optimizer is on.
type Rewrite struct {
	Command string
	Via     string
	// Shown is the rewrite without what only finds the program, for the record.
	Shown string
	Env   map[string]string
}

// WebSource reads the web for the built-in harness (HRN-017). The broker
// has approved a call before it gets here.
type WebSource interface {
	// Fetch returns a public page as text.
	Fetch(ctx context.Context, url string) (WebPage, error)
	// CanSearch reports whether a search endpoint is configured.
	CanSearch() bool
	Search(ctx context.Context, query string) ([]web.Result, error)
}

// WebPage is a fetched page.
type WebPage struct {
	URL       string
	Title     string
	Text      string
	Truncated bool
}

// MCPServerSpec is an MCP server as an external agent receives it.
type MCPServerSpec struct {
	Name      string
	Transport string // stdio | http
	Command   string
	Args      []string
	Env       map[string]string
	URL       string
	Headers   map[string]string
	// Own marks the app's own server, HelperServer, whose tools reach only the
	// engine, which asks for what they do itself (HRN-023).
	Own bool
}

// HelperServer names the MCP server the app gives an external agent's session for
// its helper tools (HRN-023). A user's server of that name is not given alongside it.
const HelperServer = "freeloop_helpers"

// MCPSource lists a session's MCP tools and calls them.
type MCPSource interface {
	Tools() []MCPTool
	// Call runs the tool named as Tools listed it.
	Call(ctx context.Context, name string, input json.RawMessage) (text string, isError bool, err error)
}

var unsafeToolChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// MCPToolName is mcp__<server>__<tool>, how rules, hooks and models name an MCP tool
// (MCP-003), made safe for providers that allow only letters, digits, _ and - in at most
// 64 characters.
func MCPToolName(server, tool string) string {
	name := unsafeToolChars.ReplaceAllString("mcp__"+server+"__"+tool, "_")
	if len(name) > 64 {
		sum := sha256.Sum256([]byte(name))
		name = name[:55] + "_" + hex.EncodeToString(sum[:])[:8]
	}
	return name
}

// MCPTool is one MCP tool as the model sees it: Name is
// mcp__<server>__<tool>, made safe for every provider.
type MCPTool struct {
	Name        string
	Description string
	InputSchema map[string]any
	Server      string
	Tool        string
}

// SkillSource lists a session's enabled skills and reads them.
type SkillSource interface {
	Enabled() []SkillEntry
	// Load returns a skill's SKILL.md body, or with file set one of its
	// files, relative to the skill's folder.
	Load(name, file string) (SkillContent, error)
}

// SkillEntry is what the system prompt lists for a skill.
type SkillEntry struct {
	Name        string
	Description string
}

// SkillContent is a loaded skill or skill file.
type SkillContent struct {
	Text string
	// Dir is the skill's absolute folder, for running its scripts; Files
	// lists its other files when the body was loaded.
	Dir   string
	Files []string
}

// Resumable is implemented by sessions with a harness-side ID the engine
// keeps for loading them after a restart (SES-003).
type Resumable interface {
	ExternalID() string
}

// FolderTaker is implemented by sessions on an external agent (ENV-011, issue 099):
// TakesFolders says the agent declared that it takes more folders than its own and was
// given Params.Folders as it started; one that did not reaches them through the app's
// file requests alone.
type FolderTaker interface {
	TakesFolders() bool
}

// ModelSetter is implemented by sessions whose model can change between
// turns (PRV-006): the built-in harness's.
type ModelSetter interface {
	SetModel(p provider.Provider, model string, contextWindow int)
}

// EffortSetter is implemented by sessions that take an effort from the app
// (PRV-014): the built-in harness's.
type EffortSetter interface {
	SetEffort(effort string)
}

// Option is a setting of a session the user can change while it runs: ACP's
// session config options, and the same two for the built-in harness (PRV-014).
type Option struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Category string         `json:"category"`
	Current  string         `json:"current"`
	Choices  []OptionChoice `json:"choices"`
	// Custom means a value that is not listed can be typed.
	Custom bool `json:"custom"`
}

// OptionChoice is one value of an Option.
type OptionChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Group       string `json:"group"`
}

// OptionValue is a choice to put back.
type OptionValue struct {
	ID, Value string
}

// The categories the app offers. An agent's mode stays out: permissions are the
// app's to set, and an agent must not offer a way around them (SEC-003).
const (
	OptionModel  = "model"
	OptionEffort = "thought_level"
)

// Configurable is implemented by sessions whose agent reports options.
type Configurable interface {
	Options() []Option
	SetOption(ctx context.Context, id, value string) error
}

// ParseOptions reads ACP's configOptions, keeping the selects the app offers,
// model first. What it cannot read is left out.
func ParseOptions(raw []byte) []Option {
	type choice struct {
		Value       string   `json:"value"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Options     []choice `json:"options"`
	}
	var in []struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Category     string   `json:"category"`
		Type         string   `json:"type"`
		CurrentValue any      `json:"currentValue"`
		Options      []choice `json:"options"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []Option
	for _, want := range []string{OptionModel, OptionEffort} {
		for _, o := range in {
			current, isText := o.CurrentValue.(string)
			if o.Category != want || o.Type != "select" || !isText || o.ID == "" {
				continue
			}
			opt := Option{ID: o.ID, Name: o.Name, Category: o.Category, Current: current}
			for _, c := range o.Options {
				if c.Value != "" {
					opt.Choices = append(opt.Choices, OptionChoice{Value: c.Value, Name: c.Name, Description: c.Description})
				}
				for _, g := range c.Options {
					if g.Value != "" {
						opt.Choices = append(opt.Choices, OptionChoice{Value: g.Value, Name: g.Name, Description: g.Description, Group: c.Name})
					}
				}
			}
			if len(opt.Choices) > 0 {
				out = append(out, opt)
			}
		}
	}
	return out
}

// StoredSession is a session an agent keeps by itself (SES-020).
type StoredSession struct {
	ID        string
	Title     string
	Folder    string
	UpdatedAt time.Time
}

// StopReason says why a prompt ended.
type StopReason string

const (
	StopEndTurn   StopReason = "end_turn"
	StopMaxTokens StopReason = "max_tokens"
	StopMaxTurns  StopReason = "max_turns"
	StopRefusal   StopReason = "refusal"
	StopCancelled StopReason = "cancelled"
	StopError     StopReason = "error"
)

// Prompt is one user message: its text and the files it mentions, which the
// engine reads and embeds the way an ACP client embeds resources (GUI-004).
type Prompt struct {
	Text string
	// Expanded is Text with a profile's slash command written out, for
	// the model; "" when Text names none. The transcript shows Text, what the user typed.
	// The engine sets it for every harness (GUI-004).
	Expanded  string
	Resources []Resource
	// Images are pictures the user attached (SES-015), with their data;
	// the engine has stored each as an attachment of the session.
	Images []provider.Image
	// Note is for the model, before the message. The transcript does not show it:
	// the user did not write it.
	Note string
	// Via is where the user sent it from, for the transcript, when not this
	// computer's window (GUI-052). The model does not see it.
	Via string
}

// ModelText is the prompt's text as the model gets it.
func (p Prompt) ModelText() string {
	if p.Expanded != "" {
		return p.Expanded
	}
	return p.Text
}

// Subagents runs a child agent on a task and returns its final reply and
// the session that holds its transcript. A child runs on the parent's model
// and mode until the user chooses others for it.
type Subagents interface {
	Run(ctx context.Context, description, prompt string) (SubagentResult, error)
	// Start starts a helper on a task and returns at once, the helper working
	// (HRN-023). Its agent stays when it has answered.
	Start(ctx context.Context, req HelperRequest) (Helper, error)
	// Profiles are the profiles a helper may be, the session's own first.
	Profiles(ctx context.Context) []HelperProfile
	// Wait returns the session's helpers named by their sessions, all of them
	// for none named, once each has settled, or once one has for any, or at the
	// timeout as they then are.
	Wait(ctx context.Context, ids []string, any bool, timeout time.Duration) ([]Helper, error)
	// Send sends one of the session's helpers another message, which it takes
	// once its turn, if one runs, has ended. The helper is working from then on.
	Send(ctx context.Context, id, text string) (Helper, error)
	// Stop stops one of the session's helpers' turn and the messages queued behind it.
	Stop(ctx context.Context, id string) (Helper, error)
	// Choices lists the models and modes the user can give the children, and
	// what the next one gets.
	Choices(ctx context.Context) (SubagentChoices, error)
	// Choose sets what the children started from now on run on and may do
	// without asking. Only the user's answer may set it: a form, which no
	// rule, mode or hook answers (SEC-001).
	Choose(ctx context.Context, c SubagentChoice) error
}

// A helper's states: at work, or settled with its turn ended, failed, stopped, or
// waiting for the user's answer.
const (
	HelperWorking = "working"
	HelperDone    = "done"
	HelperFailed  = "failed"
	HelperStopped = "stopped"
	HelperWaiting = "waiting"
)

// HelperRequest is a helper to start: what it is called, what it is told, and the
// profile it runs on, the session's own when empty.
type HelperRequest struct {
	Description string
	Prompt      string
	Profile     string
}

// HelperProfile is a profile a helper may be: its agent and the model it runs on,
// empty when the agent's own.
type HelperProfile struct {
	ID          string
	Name        string
	Description string
	Agent       string
	Model       string
}

// Helper is a session another session started to work for it (HRN-023), with its
// last answer once it has settled.
type Helper struct {
	SessionID string
	Name      string
	State     string
	Text      string
	Model     string
	Mode      permission.Mode
}

// Settled reports a helper that is not at work.
func (h Helper) Settled() bool { return h.State != HelperWorking }

// SubagentChoice is a model, and a permission mode, for subagents.
type SubagentChoice struct {
	Provider string
	Model    string
	Mode     permission.Mode
}

// SubagentModel is a model the user can give subagents.
type SubagentModel struct {
	Provider     string
	ProviderName string
	Model        string
}

// SubagentChoices are what the user can give subagents, and what they get now.
type SubagentChoices struct {
	Models  []SubagentModel
	Modes   []permission.Mode
	Current SubagentChoice
}

// SubagentResult is a finished subagent, with the model and mode it ran on.
type SubagentResult struct {
	SessionID string
	Text      string
	Model     string
	Mode      permission.Mode
}

// OwnSubagents makes the sessions that show what an external agent's own subagents do
// (HRN-025): the agent starts them, the app only watches.
type OwnSubagents interface {
	// Open returns the session that shows the subagent the agent knows as id, made at the
	// first call. name is what it is called now.
	Open(id, name string) (OwnSubagent, error)
}

// OwnSubagent is the session that shows one subagent of an external agent's own.
type OwnSubagent interface {
	SessionID() string
	// Emit records an event in its transcript.
	Emit(typ event.Type, data any)
}

// SubagentStopper is implemented by sessions on an agent whose own subagents can be
// stopped one by one (HRN-025). id is the agent's; the error says why one cannot be.
type SubagentStopper interface {
	StopSubagent(id string) error
}

// AfterTurn is implemented by sessions on an agent that may go on once its turn is over
// (NFR-PERF-004): works says that it is at work by itself now, and waits that there is
// something it comes back to, such as a command it left running or a time it set itself.
type AfterTurn interface {
	AfterTurn() (works, waits bool)
}

// OwnTurns is implemented by sessions on an agent that may go to work by itself once its turn
// is over (HRN-026).
type OwnTurns interface {
	// OwnTurn follows the turn that Params.OwnTurn began, whose context is ctx, until it is
	// over. Cancelling ctx stops it, as it does Prompt's.
	OwnTurn(ctx context.Context) (StopReason, error)
}

// Fallback is the model a call goes to when the session's model keeps
// failing with retryable errors (PRV-010).
type Fallback struct {
	Provider provider.Provider
	Model    string
}

// Resource is a file, or an MCP server's resource, embedded in a prompt.
type Resource struct {
	// Path is relative to the project root, or a label for an MCP
	// resource; URI is the file's file:// form or the resource's URI.
	Path string
	URI  string
	Text string
	// Server is the MCP server an attached resource came from (MCP-007).
	Server string
	// Link is a file attached to a message as a path, too large or not text to go in
	// it: copied into the project, it has no Text, and the agent reads it with its own
	// tools (SES-019). Size is its size in bytes.
	Link bool
	Size int64
}

// Session is one running conversation.
type Session interface {
	// Prompt runs one user turn to completion. Cancelling ctx stops it.
	Prompt(ctx context.Context, p Prompt) (StopReason, error)
	Mode() permission.Mode
	// SetMode takes effect on the next tool call (GUI-007).
	SetMode(m permission.Mode)
	// Close ends the session and any process it runs.
	Close() error
}

// ResourceText is a resource as text for a model: a file by its path, an
// MCP resource by its server and URI.
func ResourceText(r Resource) string {
	if r.Link {
		return fmt.Sprintf("<attachment path=%q bytes=\"%d\">\nThe user attached this file. It is in the project at this path and is not included here: read what you need from it with your tools.\n</attachment>", r.Path, r.Size)
	}
	if r.Server != "" {
		return fmt.Sprintf("<resource server=%q uri=%q>\n%s\n</resource>", r.Server, r.URI, r.Text)
	}
	if !strings.HasPrefix(r.URI, "file://") {
		return fmt.Sprintf("<resource name=%q uri=%q>\n%s\n</resource>", r.Path, r.URI, r.Text)
	}
	return fmt.Sprintf("<file path=%q>\n%s\n</file>", r.Path, r.Text)
}

type toolCallKey struct{}

// WithToolCall marks ctx as running the tool call id, so what the call
// asks of the user (an MCP server's input request, MCP-008) shows on it.
func WithToolCall(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, toolCallKey{}, id)
}

// ToolCall returns the tool call ctx runs, or "".
func ToolCall(ctx context.Context) string {
	id, _ := ctx.Value(toolCallKey{}).(string)
	return id
}

// ErrSignIn marks a prompt an external agent refused because it is not
// signed in to its own account; prompts queued behind it would fail the
// same way.
var ErrSignIn = errors.New("the agent is not signed in")

// ErrAgentExited marks a prompt that failed because an external agent's process
// ended. The session itself is fine; the next prompt can start the agent again.
var ErrAgentExited = errors.New("the agent exited")

// ReasonDropper is a session whose agent gets no note with a refusal: ACP's answer to
// a permission request has no field for one. The engine sends such a note on as the
// user's next message when it is feedback on a plan.
type ReasonDropper interface {
	DropsReasons() bool
}
