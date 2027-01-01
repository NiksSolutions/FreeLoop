// Package event defines the versioned session event schema (EXT-002).
//
// The schema is a strict superset of ACP's session/update variants (OQ-012):
// an ACP update maps to an Event with the same type name and the update object,
// minus its sessionUpdate discriminator, as Data. Payload field names follow
// ACP's camelCase. The JSON Schema lives in schemas/events.json and a test keeps
// the two in sync.
package event

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Version is the schema version written into every event's v field.
const Version = 1

// Type names an event variant.
type Type string

// Variants taken one-to-one from ACP's session/update.
const (
	UserMessageChunk        Type = "user_message_chunk"
	AgentMessageChunk       Type = "agent_message_chunk"
	AgentThoughtChunk       Type = "agent_thought_chunk"
	ToolCall                Type = "tool_call"
	ToolCallUpdate          Type = "tool_call_update"
	Plan                    Type = "plan"
	AvailableCommandsUpdate Type = "available_commands_update"
	CurrentModeUpdate       Type = "current_mode_update"
	ConfigOptionUpdate      Type = "config_option_update"
	SessionInfoUpdate       Type = "session_info_update"
	UsageUpdate             Type = "usage_update"
	LimitUpdate             Type = "limit_update"
	Stuck                   Type = "stuck"
	HandedOff               Type = "handed_off"
	ModeRefused             Type = "mode_refused"
	Notice                  Type = "notice"
	// ModelContext records what a model call carries besides the conversation: the
	// system prompt and the tools, when they change (NFR-PRIV-003).
	ModelContext           Type = "model_context"
	CompactionUpdate       Type = "compaction_update"
	CompactionSummaryChunk Type = "compaction_summary_chunk"
)

// Variants Freeloop adds on top of ACP.
const (
	TurnStarted         Type = "turn_started"
	TurnEnded           Type = "turn_ended"
	PermissionRequested Type = "permission_requested"
	PermissionDecided   Type = "permission_decided"
	SessionStatus       Type = "session_status"
	GitState            Type = "git_state"
	ModelChanged        Type = "model_changed"
	EnvHealth           Type = "env_health"
	HookRan             Type = "hook_ran"
	Error               Type = "error"
	// HistoryMessage records a built-in harness context message so a
	// session continues with its full context after a restart (SES-003).
	// The UI does not render it.
	HistoryMessage Type = "history_message"
	// Checkpoint records a snapshot of the session's files at the start of
	// a turn; Rewind restores one (SES-014).
	Checkpoint Type = "checkpoint"
	Rewind     Type = "rewind"
	// Handoff starts a session that continues another with a different
	// profile or harness (HRN-012).
	Handoff Type = "handoff"
	// PullRequest records a pull request opened from the session (SES-011).
	PullRequest Type = "pull_request"
	// TagsChanged sets a session's tags (SES-013).
	TagsChanged Type = "tags_changed"
	// WorktreeSetup reports the setup of a session's own worktree
	// (SES-016).
	WorktreeSetup Type = "worktree_setup"
	// OptimizerChanged records the session's token optimizer (HRN-019).
	OptimizerChanged Type = "optimizer_changed"
	// WorkflowChanged records the session's workflow (WFL-002).
	WorkflowChanged Type = "workflow_changed"
	// WorkflowStage records a stage of the session's workflow starting (WFL-008).
	WorkflowStage Type = "workflow_stage"
	// EffortChanged records the effort a session's model calls ask for (PRV-014).
	EffortChanged Type = "effort_changed"
	// SessionRuleChanged records a rule the user added to or removed from a session.
	SessionRuleChanged Type = "session_rule_changed"
	// SessionImported records where an imported session came from (SES-020).
	// What it replayed comes before it.
	SessionImported Type = "session_imported"
	// StuckDismissed records the user putting away what a stuck event said (HRN-020).
	StuckDismissed Type = "stuck_dismissed"
	// Helper records, in the session that started it, a helper session's start and
	// each state it settled in or left (HRN-023).
	Helper Type = "helper"
	// FoldersChanged sets the folders the user added to a session (ENV-011). Only the
	// engine's AddFolder and RemoveFolder write it.
	FoldersChanged Type = "folders_changed"
	// TurnCheck reports the project's check after a turn (HRN-024): it runs, then how
	// it ended.
	TurnCheck Type = "turn_check"
	// CheckChanged switches the project's check off for a session, or on again (HRN-024).
	CheckChanged Type = "check_changed"
)

// ACPTypes lists the variants that come from ACP, in schema order.
var ACPTypes = []Type{
	UserMessageChunk, AgentMessageChunk, AgentThoughtChunk, ToolCall, ToolCallUpdate,
	Plan, AvailableCommandsUpdate, CurrentModeUpdate, ConfigOptionUpdate, SessionInfoUpdate,
	UsageUpdate, Notice, CompactionUpdate, CompactionSummaryChunk,
}

// FreeloopTypes lists the variants Freeloop adds, in schema order.
var FreeloopTypes = []Type{
	TurnStarted, TurnEnded, PermissionRequested, PermissionDecided, SessionStatus,
	GitState, ModelChanged, EnvHealth, HookRan, Error, HistoryMessage, Checkpoint, Rewind, Handoff,
	PullRequest, TagsChanged, WorktreeSetup, OptimizerChanged, EffortChanged, SessionRuleChanged, SessionImported,
	LimitUpdate, ModeRefused, Stuck, HandedOff, StuckDismissed, ModelContext, WorkflowChanged, WorkflowStage, Helper,
	FoldersChanged, TurnCheck, CheckChanged,
}

// Valid reports whether t is a known variant.
func (t Type) Valid() bool {
	return slices.Contains(ACPTypes, t) || slices.Contains(FreeloopTypes, t)
}

// Event is one line of a session transcript.
type Event struct {
	V    int             `json:"v"`
	Seq  int64           `json:"seq"`
	TS   time.Time       `json:"ts"`
	SID  string          `json:"sid"`
	Type Type            `json:"type"`
	Data json.RawMessage `json:"data"`
}

// ContentBlock is ACP's content block. Schema v0 only fixes the text variant.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// URI and Name describe a resource_link, such as a file mentioned in a
	// prompt. An image block (SES-015) names the session's stored picture
	// as attachment:<name>, in place of ACP's inline data.
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// AttachmentURI is the uri of an image block for a stored attachment.
func AttachmentURI(name string) string { return "attachment:" + name }

// MessageChunk is the payload of the three *_message_chunk / thought variants.
type MessageChunk struct {
	Content ContentBlock `json:"content"`
	// MessageID is the agent's own for the message this is a piece of, "" when it gives none.
	MessageID string `json:"messageId,omitempty"`
	// Via says where a user's message was sent from when not this computer's
	// window: "phone:<device>" (GUI-052), or for what the app sent it. ViaAgent is no
	// message of the user's.
	Via string `json:"via,omitempty"`
}

// ViaAgent marks what an agent told a subagent of its own (HRN-025).
const ViaAgent = "agent"

// Said joins what an agent said from its chunks. One message can follow another with nothing
// between them, as when it goes on after its subagents: their IDs tell them apart, and a blank
// line goes between, as in the conversation (transcript.ts).
type Said struct {
	text strings.Builder
	id   string
}

// Add takes the next chunk and returns what it adds to the text.
func (s *Said) Add(c MessageChunk) string {
	more := c.Content.Text
	if more == "" {
		return ""
	}
	if s.Len() > 0 && c.MessageID != s.id && !strings.HasSuffix(s.String(), "\n\n") && !strings.HasPrefix(more, "\n\n") {
		more = "\n\n" + more
	}
	s.id = c.MessageID
	s.text.WriteString(more)
	return more
}

func (s *Said) String() string { return s.text.String() }

func (s *Said) Len() int { return s.text.Len() }

// Reset forgets it all: what comes next begins the text.
func (s *Said) Reset() { *s = Said{} }

// SessionStatusData is the payload of session_status.
type SessionStatusData struct {
	Status string `json:"status"`
}

// UsageData is the payload of usage_update: one model call's tokens.
type UsageData struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
	// CacheWrite1hTokens is the part of CacheWriteTokens that lasts an hour, which
	// costs more than the usual five minutes.
	CacheWrite1hTokens int64 `json:"cacheWrite1hTokens,omitempty"`
	// Adjustment adds what earlier calls' counts missed; it is no call itself.
	Adjustment bool `json:"adjustment,omitempty"`
	// Partial marks a call that was stopped or failed: the tokens are what the
	// provider had reported by then, and they were spent (PRV-008).
	Partial bool `json:"partial,omitempty"`
	// ContextTokens is the size of the context this call sent, and
	// ContextWindow the model's, for the context meter (HRN-013).
	ContextTokens int64 `json:"contextTokens,omitempty"`
	ContextWindow int   `json:"contextWindow,omitempty"`
	// ProviderID and Model made the call, for cost estimates (PRV-008);
	// empty when the harness does not say (an external agent).
	ProviderID string `json:"providerId,omitempty"`
	Model      string `json:"model,omitempty"`
	// Measured says how an external agent's usage was counted (PRV-008): MeasuredTurn
	// for a turn's total from its answer, MeasuredNone when the agent reported no
	// tokens for the turn. Empty is per model call, as the built-in agent and an agent
	// on the Claude Agent SDK report.
	Measured string `json:"measured,omitempty"`
}

// How usage was measured.
const (
	MeasuredTurn = "turn"
	MeasuredNone = "none"
)

// OnePrompt says whether the tokens are one model call's, so their sum is the size of
// one prompt, which a price for long prompts goes by. An adjustment and a turn's total
// add up several calls.
func (d UsageData) OnePrompt() bool {
	return !d.Adjustment && d.Measured != MeasuredTurn
}

// ModelContextData is the payload of model_context (NFR-PRIV-003): what one kind of
// model call for the session carries besides the conversation. Purpose is a
// provider.Purpose* value; Sent says in words what else went with a call that is not a
// turn, such as the session's diff for a commit message.
type ModelContextData struct {
	Purpose    string    `json:"purpose"`
	ProviderID string    `json:"providerId,omitempty"`
	Model      string    `json:"model"`
	Effort     string    `json:"effort,omitempty"`
	System     string    `json:"system"`
	Tools      []ToolDef `json:"tools"`
	Sent       string    `json:"sent,omitempty"`
}

// ToolDef is a tool as a model is told of it.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// CompactionData is the payload of compaction_update (HRN-013): status
// started or completed, why (auto or manual), the context size before and
// an estimate after, and the summary the session continues from.
type CompactionData struct {
	Status        string `json:"status"`
	Reason        string `json:"reason"`
	ContextTokens int64  `json:"contextTokens"`
	AfterTokens   int64  `json:"afterTokens,omitempty"`
	Summary       string `json:"summary,omitempty"`
}

// GitStateData is the payload of git_state (SES-006).
type GitStateData struct {
	Repo   bool   `json:"repo"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
	// Dirty is the number of changed files, -1 when it was not checked.
	Dirty      int    `json:"dirty"`
	BaseCommit string `json:"baseCommit"`
	// Commits are those HEAD moved forward over since this session last looked,
	// merges left out (GUI-051). A first look, or a move that is not a fast-forward
	// (an amend, a rebase, a switch of branch), lists none.
	Commits []CommitInfo `json:"commits,omitempty"`
	// Cause is "commit" when the app made the commit for this session: the Diff tab's
	// Commit, or an AFK run committing what its session left.
	Cause string `json:"cause,omitempty"`
}

// CauseCommit marks a git_state that follows a commit the app made.
const CauseCommit = "commit"

// CommitInfo is one commit a session's HEAD moved over: when it was committed, and
// its lines added and deleted and files changed, -1 when they were not counted
// because the project is not trusted or its config could run a program.
type CommitInfo struct {
	SHA     string `json:"sha"`
	At      int64  `json:"at"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Files   int    `json:"files"`
}

// CurrentModeData is the payload of current_mode_update.
type CurrentModeData struct {
	CurrentModeID string `json:"currentModeId"`
}

// TurnStartedData is the payload of turn_started.
type TurnStartedData struct {
	// Card is the call that stands for this run where it was started, for a subagent an
	// agent started by itself (HRN-025).
	Card *CallRef `json:"card,omitempty"`
	// Own says that the agent began the turn by itself: no message is in it (HRN-026).
	Own bool `json:"own,omitempty"`
}

// CallRef is a tool call in a session's transcript.
type CallRef struct {
	SessionID  string `json:"sessionId"`
	ToolCallID string `json:"toolCallId"`
}

// SubagentCard begins the ID of a call that stands for a subagent's run (HRN-025).
const SubagentCard = "subagent-"

// TurnEndedData is the payload of turn_ended.
type TurnEndedData struct {
	StopReason string `json:"stopReason"`
	// Checking says the project's check follows (HRN-024): the session is still at work
	// until a turn_check event that is over (TurnCheckData.Over), then an idle status.
	Checking bool `json:"checking,omitempty"`
	// Silent says that the agent, which began the turn by itself, said and did nothing in it
	// that is news, as when it only made its context shorter (HRN-026).
	Silent bool `json:"silent,omitempty"`
}

// How a project's check stands (TurnCheckData.Status).
const (
	CheckRunning = "running"
	CheckPassed  = "passed"
	// CheckFailed is any exit code but 0.
	CheckFailed = "failed"
	// CheckTimeout ran out of time, and CheckError could not start.
	CheckTimeout = "timeout"
	CheckError   = "error"
	// CheckStopped was stopped by the user, or with the session; CheckInterrupted was
	// cut off by the app quitting.
	CheckStopped     = "stopped"
	CheckInterrupted = "interrupted"
	// CheckUnchanged did not run, since the turn changed no file.
	CheckUnchanged = "unchanged"
)

// How a failed check's output went to the agent (TurnCheckData.Sent).
const (
	// SentRound is as a message of the app's own: the agent goes on, and the check runs
	// again when it ends.
	SentRound = "round"
	// SentMessage is with a message that was waiting already.
	SentMessage = "message"
)

// TurnCheckData is the payload of turn_check (HRN-024).
type TurnCheckData struct {
	Status  string `json:"status"`
	Command string `json:"command"`
	// ExitCode is set once the command ended by itself: 0 passed, -1 was killed.
	ExitCode   *int  `json:"exitCode,omitempty"`
	DurationMs int64 `json:"durationMs,omitempty"`
	// Output is the end of what the command printed.
	Output string `json:"output,omitempty"`
	// Error is why the command could not start.
	Error string `json:"error,omitempty"`
	// Round is how many failures went back to the agent since the user's message, before
	// this check, and Rounds how many may.
	Round  int `json:"round,omitempty"`
	Rounds int `json:"rounds,omitempty"`
	// Sent is how a failure went to the agent, "" when it did not, and Held what kept it
	// back, a budget or an account's limit, when that was not the last round.
	Sent string `json:"sent,omitempty"`
	Held string `json:"held,omitempty"`
	// HeldUntil is when the limit resets that held it back, in Unix seconds; 0 for a
	// budget.
	HeldUntil int64 `json:"heldUntil,omitempty"`
	// Tree is the state of the session's files the check passed or failed on, in its
	// checkpoint store: what a turn that reports helpers is compared with.
	Tree string `json:"tree,omitempty"`
}

// Over reports that nothing follows the check: it is not running, and the agent has not
// been sent back to work.
func (d TurnCheckData) Over() bool { return d.Status != CheckRunning && d.Sent != SentRound }

// CheckChangedData is the payload of check_changed (HRN-024).
type CheckChangedData struct {
	Off bool `json:"off"`
}

// CheckpointData is the payload of checkpoint: the snapshot of the
// session's files before a turn and, for the built-in harness, how many
// context messages the session had then.
type CheckpointData struct {
	Commit     string `json:"commit"`
	HistoryLen int    `json:"historyLen"`
}

// RewindData is the payload of rewind: the checkpoint event restored, and
// the snapshot taken of the files just before, which a later rewind can
// return to.
type RewindData struct {
	CheckpointSeq int64  `json:"checkpointSeq"`
	Commit        string `json:"commit"`
	Saved         string `json:"saved"`
	// Context is false when the harness cannot rewind its context, as for
	// an external agent.
	Context bool `json:"context"`
}

// ModeRefusedData is the payload of mode_refused: an agent tried to loosen the mode
// on its own and it stayed as it was (SEC-003, SEC-014).
type ModeRefusedData struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Chosen says the user chose the mode, approving the agent's plan, and Reason why
	// it does not hold; the session then asks instead of staying in plan mode.
	Chosen bool   `json:"chosen,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// StuckData is the payload of stuck: a session that is not getting on, why, and where
// it could continue (HRN-020).
type StuckData struct {
	// Reason is limit, max_turns, tool_failures, rewinds or errors.
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	// ProfileID and ProfileName are the profile suggested; empty for none.
	ProfileID   string `json:"profileId,omitempty"`
	ProfileName string `json:"profileName,omitempty"`
	// Auto says the profile's onLimit will continue there when the turn ends.
	Auto bool `json:"auto,omitempty"`
}

// HandedOffData is the payload of handed_off: the session continued in another,
// the other end of a handoff (HRN-020).
type HandedOffData struct {
	ToSessionID string `json:"toSessionId"`
	ToTitle     string `json:"toTitle"`
	ProfileName string `json:"profileName"`
	Reason      string `json:"reason,omitempty"`
}

// HelperData is the payload of helper: the state a session's helper is in from here
// on (HRN-023): working, or settled as done, failed, stopped or waiting for the user,
// and whether the session was told of it.
type HelperData struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	State     string `json:"state"`
	// Told says the session was given this state: a wait returned it, or the app
	// reported it as a turn of the session's own.
	Told bool `json:"told,omitempty"`
	// Own says it is a subagent the session's agent started by itself (HRN-025), which
	// answers it without the app.
	Own bool `json:"own,omitempty"`
}

// StuckDismissedData is the payload of stuck_dismissed: the user put away what the
// stuck event at StuckSeq said (HRN-020). The session is not stuck again until the next
// stuck event.
type StuckDismissedData struct {
	StuckSeq int64 `json:"stuckSeq"`
}

// LimitData is the payload of limit_update: how much of an account's limits is used,
// as the agent itself reported it (GUI-028).
type LimitData struct {
	// Source names the agent.
	Source  string        `json:"source"`
	Windows []LimitWindow `json:"windows"`
	// Refused is the window, by its ID, for which the agent refused the turn's request.
	// A window can be rejected and the turn go on, as when extra usage pays for it.
	Refused string `json:"refused,omitempty"`
}

// LimitWindow is one limit, such as a five-hour or a weekly one.
type LimitWindow struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	UsedPercent float64 `json:"usedPercent"`
	// ResetsAt is in Unix seconds, 0 when a refusal did not say.
	ResetsAt int64 `json:"resetsAt"`
	// Status is allowed, warning or rejected.
	Status string `json:"status"`
}

// NoticeData is the payload of notice: something the user should know
// that is not an error.
type NoticeData struct {
	Message string `json:"message"`
	// RewoundBy names another session whose rewind put back the files of the folder
	// this one works in (SES-014), for the window to say so in its language; Message
	// says it in English.
	RewoundBy *SessionRef `json:"rewoundBy,omitempty"`
	// Host is one the session's sandbox kept a program from, as a list of hosts names it,
	// for the window to offer to allow. Allowed says the user did (ENV-012).
	Host    string `json:"host,omitempty"`
	Allowed bool   `json:"allowed,omitempty"`
	// SignedIn names the session's agent once the user signed it in, for the window to say
	// so in its language (HRN-022).
	SignedIn string `json:"signedIn,omitempty"`
}

// SessionRef names a session in another's event.
type SessionRef struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// ModelChangedData is the payload of model_changed (PRV-006).
type ModelChangedData struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
}

// EffortChangedData is the payload of effort_changed (PRV-014).
type EffortChangedData struct {
	Effort string `json:"effort"`
}

// SessionImportedData is the payload of session_imported: the agent and its
// session a copy was made from.
type SessionImportedData struct {
	Harness string `json:"harness"`
	Source  string `json:"source"`
	// Copy is the agent's own copy the session continues; empty when the agent
	// cannot copy, and the session continues the original.
	Copy string `json:"copy,omitempty"`
}

// OptimizerChangedData is the payload of optimizer_changed (HRN-019); an
// empty Optimizer means off.
type OptimizerChangedData struct {
	Optimizer string `json:"optimizer"`
	Name      string `json:"name"`
}

// WorkflowChangedData is the payload of workflow_changed (WFL-002); an empty
// Workflow means none.
type WorkflowChangedData struct {
	Workflow string `json:"workflow"`
	Name     string `json:"name"`
}

// WorkflowStageData is the payload of workflow_stage (WFL-008): the stage's
// command, title and kind.
type WorkflowStageData struct {
	Workflow string `json:"workflow"`
	Command  string `json:"command"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
}

// AvailableCommandsData is the payload of available_commands_update: the
// slash commands the session's harness offers, as in ACP.
type AvailableCommandsData struct {
	AvailableCommands []AvailableCommand `json:"availableCommands"`
}

// AvailableCommand is one slash command.
type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Input says what the command expects after its name, as in ACP (GUI-049).
	Input *CommandInput `json:"input,omitempty"`
	// Profile marks a command of the session's profile, which the engine writes out
	// for the agent, among an agent's own (GUI-004).
	Profile bool `json:"profile,omitempty"`
}

// CommandInput is a command's unstructured input: a hint shown where it goes.
type CommandInput struct {
	Hint string `json:"hint"`
}

// ErrorData is the payload of error.
type ErrorData struct {
	Message string `json:"message"`
	// SignIn marks an agent that is not signed in, whose own command to sign in
	// the window can run in a terminal tab (HRN-022).
	SignIn bool `json:"signIn,omitempty"`
}

// PullRequestData is the payload of pull_request: where the pull request
// is and what it proposes.
type PullRequestData struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Base  string `json:"base"`
	Head  string `json:"head"`
	Draft bool   `json:"draft,omitempty"`
}

// WorktreeSetupData is the payload of worktree_setup: running, then done,
// failed or skipped (the user started the session anyway), with what was
// copied and run and the end of the command's output.
type WorktreeSetupData struct {
	Status  string   `json:"status"`
	Copied  []string `json:"copied,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Command string   `json:"command,omitempty"`
	Output  string   `json:"output,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// TagsData is the payload of tags_changed: the session's tags from now on.
type TagsData struct {
	Tags []string `json:"tags"`
}

// FoldersData is the payload of folders_changed: the folders added to the session from
// now on, absolute, besides its own (ENV-011).
type FoldersData struct {
	Folders []string `json:"folders"`
}

// HandoffData is the payload of handoff: the session continued from and
// what the new one is told about it, a model's summary (Generated) or the
// end of its transcript.
type HandoffData struct {
	FromSessionID string `json:"fromSessionId"`
	FromTitle     string `json:"fromTitle"`
	Summary       string `json:"summary"`
	Generated     bool   `json:"generated"`
}
