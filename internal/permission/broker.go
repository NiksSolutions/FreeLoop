// Package permission is the single chokepoint for side effects (SEC-003).
// Every tool call from every harness asks the Broker, which applies, in
// order: the fixed path policy, deny rules, the session's mode, allow rules,
// the default policy for reads, and queues the rest for the user. Deny wins
// at every scope. Nothing is approved by timeout. Every decision is recorded
// in the transcript with its actor (SEC-007).
package permission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
)

// Mode is a session's permission mode (SEC-001).
type Mode string

const (
	ModeAsk         Mode = "ask"
	ModeAcceptEdits Mode = "accept_edits"
	ModePlan        Mode = "plan"
	// ModeAuto leaves it to the agent's own auto mode. The broker treats what the
	// agent still asks as in ask mode, and never sees what it does not.
	ModeAuto   Mode = "auto"
	ModeBypass Mode = "bypass"
)

// Modes lists every mode in display order.
var Modes = []Mode{ModeAsk, ModeAcceptEdits, ModePlan, ModeAuto, ModeBypass}

func (m Mode) Valid() bool { return slices.Contains(Modes, m) }

// Unattended reports a mode only the user can choose, in a session: a file, a
// profile, a schedule or a fork never starts in it (SEC-001).
func (m Mode) Unattended() bool { return m == ModeAuto || m == ModeBypass }

// Kind is ACP's tool kind.
type Kind string

const (
	KindRead       Kind = "read"
	KindEdit       Kind = "edit"
	KindDelete     Kind = "delete"
	KindMove       Kind = "move"
	KindSearch     Kind = "search"
	KindExecute    Kind = "execute"
	KindThink      Kind = "think"
	KindFetch      Kind = "fetch"
	KindSwitchMode Kind = "switch_mode"
	KindOther      Kind = "other"
)

func (k Kind) writes() bool { return k == KindEdit || k == KindDelete || k == KindMove }
func (k Kind) reads() bool  { return k == KindRead || k == KindSearch }

// Files reports a kind of call that names the files it reads or changes.
func (k Kind) Files() bool { return k.reads() || k.writes() }

// Option is one answer the user can give, shaped like ACP's PermissionOption.
type Option struct {
	ID   string `json:"optionId"`
	Name string `json:"name"`
	Kind string `json:"kind"` // allow_once | allow_always | reject_once | reject_always
}

// Why "Allow always" saves no rule for a request (Request.NoRule).
const (
	NoRuleCall       = "call"
	NoRuleCredential = "credential"
)

// noRule is why "Allow always" would save no rule for req, or "" when it would save one
// or the request does not offer it.
func noRule(req Request, root string) string {
	always := slices.ContainsFunc(req.Options, func(o Option) bool { return o.Kind == "allow_always" })
	if !always || req.Kind == KindSwitchMode || req.Form != nil {
		return ""
	}
	if _, ok := RuleFor(req, root, ScopeSession); !ok {
		return NoRuleCall
	}
	if _, ok := RuleFor(req, root, ScopeGlobal); !ok {
		return NoRuleCredential
	}
	return ""
}

// DefaultOptions are offered when a request names none.
var DefaultOptions = []Option{
	{ID: "allow_once", Name: "Allow once", Kind: "allow_once"},
	{ID: "allow_always", Name: "Allow always", Kind: "allow_always"},
	{ID: "reject_once", Name: "Deny", Kind: "reject_once"},
}

// HelperTool names, with the helper's profile after a colon, the request to start a
// helper session (HRN-023), which the engine makes for every harness: a rule for
// "helper:*" covers every helper, one for "helper:codex" helpers on that profile.
const HelperTool = "helper"

// HelperToolFor is the tool a request to start a helper on profile names.
func HelperToolFor(profile string) string { return HelperTool + ":" + profile }

// startsHelper reports a request to start a helper: one the engine makes, never an
// agent, whose tools are named for their kind or prefixed.
func (r Request) startsHelper() bool {
	return r.Kind == KindOther && strings.HasPrefix(r.Tool, HelperTool+":")
}

// Request is one tool call asking to run.
type Request struct {
	ID         string          `json:"requestId"`
	SessionID  string          `json:"sessionId"`
	ToolCallID string          `json:"toolCallId"`
	Tool       string          `json:"tool"`
	Kind       Kind            `json:"kind"`
	Title      string          `json:"title"`
	Input      json.RawMessage `json:"input,omitempty"`
	// MCPTool is the MCP tool an external agent's call uses, named as the app names one
	// (mcp__<server>__<tool>), when the agent says which. Tool is the call's kind alone
	// (acp:other), as for any of its tools; Names has both.
	MCPTool string `json:"mcpTool,omitempty"`
	// ToolUnsaid says an external agent's call may be an MCP tool's and does not say
	// which, so no deny rule for one can be checked against it.
	ToolUnsaid bool `json:"toolUnsaid,omitempty"`
	// Paths the call reads or writes, absolute and clean.
	Paths []string `json:"paths,omitempty"`
	// PathUnsaid says an external agent's call opens a file it does not name in full, or may
	// open one it does not name at all. Paths are those it may mean, and it may mean another,
	// so neither a rule nor the policy can say that it stays where it may write.
	PathUnsaid bool   `json:"pathUnsaid,omitempty"`
	Command    string `json:"command,omitempty"`
	// Contained says this command runs in the sandbox, and so it needs no
	// approval (ENV-009). Only a caller that runs the command itself can promise
	// that, or one whose agent is in the sandbox whole, with all it runs (ENV-012).
	Contained Containment `json:"contained,omitempty"`
	// RewrittenReadOnly says the command is one the agent would not have asked
	// about before a token optimizer rewrote it, and that only reads (HRN-019). Only
	// a caller holding the original can say so, and Command is that original.
	RewrittenReadOnly bool `json:"rewrittenReadOnly,omitempty"`
	// LeavesSandbox asks to run a command outside the sandbox: no rule covers
	// it, so it always reaches the user.
	LeavesSandbox bool `json:"leavesSandbox,omitempty"`
	// External says an external agent runs the call itself, in its own process, and
	// Paths are only what it chose to name: its tool may read more. A caller that runs
	// the call itself knows what it reads. So an external read, search or think that
	// names no path is not known to stay inside the project, and the read policy does
	// not allow it.
	External bool `json:"external,omitempty"`
	// HookFailed says which guard hook failed and how, when that is why the call
	// is put to the user although a rule or the mode would have allowed it
	// (EXT-005).
	HookFailed string `json:"hookFailed,omitempty"`
	// NoRule says "Allow always" would save no rule for this call, and why, so the
	// window can say it before the user chooses: NoRuleCall when one rule cannot cover
	// the call, NoRuleCredential when its command carries a password or a token, which
	// holds for a rule everywhere only (RuleFor).
	NoRule string `json:"noRule,omitempty"`
	// Detail says what the request asks beyond its call's card: for a helper's start,
	// the agent, model and mode it would get and what it is told (HRN-023).
	Detail  string    `json:"detail,omitempty"`
	Options []Option  `json:"options"`
	Created time.Time `json:"createdAt"`
	// Form is set when the request asks the user for input rather than
	// for permission: an MCP server's elicitation (MCP-008). It is always
	// put to the user; no rule, mode or hook answers it.
	Form *Form `json:"form,omitempty"`
	// Subagent is the subagent of the agent's own that asks, when one does (HRN-025). Its
	// session shows the request and the answer as well. SessionID stays the session its
	// agent works in, whose rules, mode and folders hold.
	Subagent *Subagent `json:"subagent,omitempty"`
}

// Subagent names a subagent an agent started by itself, and the session that shows it, which
// is "" when none could be made.
type Subagent struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
}

// Containment is how a command is held in the sandbox.
type Containment string

const (
	// ContainedProject can write the project.
	ContainedProject Containment = "project"
	// ContainedReadOnly cannot, or is a command that does not (OnlyReads), so plan mode can
	// run it too.
	ContainedReadOnly Containment = "read_only"
)

// Form is an MCP server's request for input: fields described by a JSON
// schema, or a URL for the user to open.
type Form struct {
	Server  string          `json:"server"`
	Message string          `json:"message"`
	Schema  json.RawMessage `json:"schema,omitempty"`
	URL     string          `json:"url,omitempty"`
}

// FormOptions answer a form: send the answers, or decline.
var FormOptions = []Option{
	{ID: "accept", Name: "Send", Kind: "allow_once"},
	{ID: "decline", Name: "Decline", Kind: "reject_once"},
}

// Context is the session state a request is judged in.
type Context struct {
	Mode Mode
	Root string
	// Folders are the folders added to the session (ENV-011), each inside it as Root
	// is and with Root's floor; rules written relative stay relative to Root. Left nil,
	// the broker asks its FolderSource.
	Folders []string
	// Waits, when set, is told that a request waits for the user, and then that it no
	// longer does, and records what the session does now, which the broker leaves to it:
	// an external agent may ask between its turns, and through a subagent of its own.
	Waits func(waits bool)
}

// folders are the session's folders, Root first.
func (pc Context) folders() []string {
	return append([]string{pc.Root}, pc.Folders...)
}

// FolderSource returns the folders added to a session (ENV-011), asked at each
// request so that adding or removing one holds at the next.
type FolderSource func(sessionID string) []string

// Outcome of a request.
type Outcome string

const (
	Allowed   Outcome = "allowed"
	Denied    Outcome = "denied"
	Cancelled Outcome = "cancelled"
)

// Actor is who decided.
type Actor string

const (
	ActorUser          Actor = "user"
	ActorMode          Actor = "mode"
	ActorProtectedPath Actor = "protected_path"
	ActorPolicy        Actor = "policy"
	ActorRule          Actor = "rule"
	// ActorHook is a pre_tool_use or permission_request hook (EXT-005).
	ActorHook Actor = "hook"
	// ActorSandbox ran a command because it cannot leave the sandbox (ENV-009).
	ActorSandbox Actor = "sandbox"
)

// Hooks runs the user's hooks for a request (EXT-005). Hooks can block but
// never approve.
type Hooks interface {
	// PreToolUse runs for a call the path policy and the deny rules let
	// through, before it is allowed or asked about.
	PreToolUse(ctx context.Context, pc Context, req Request) HookResult
	// PermissionRequest runs before the user is asked.
	PermissionRequest(ctx context.Context, pc Context, req Request) HookResult
}

// HookResult is what a request's hooks said. Both empty lets the call go on.
type HookResult struct {
	// Block is the reason a hook gave for blocking the call: it is denied.
	Block string
	// Failed says which hook failed and how: it timed out, could not start, was
	// killed or exited with a code other than 0 and 2. A guard that did not answer
	// has not let the call through, so the user is asked, whatever the mode or an
	// allow rule says; a failure never denies or allows by itself.
	Failed string
}

// Decision is the broker's answer.
type Decision struct {
	RequestID  string  `json:"requestId"`
	ToolCallID string  `json:"toolCallId"`
	Outcome    Outcome `json:"outcome"`
	OptionID   string  `json:"optionId,omitempty"`
	Actor      Actor   `json:"actor"`
	Reason     string  `json:"reason,omitempty"`
	// Rule is the rule that decided, when Actor is rule.
	Rule *Rule `json:"rule,omitempty"`
	// Persisted is the rule "Allow always" created.
	Persisted *Rule `json:"persisted,omitempty"`
	// Answers are a form's values (MCP-008). They go back to the asker but
	// not into the transcript, which records only the decision.
	Answers map[string]any `json:"-"`
	// Via says where the user decided when not in this computer's window:
	// "phone:<device>" (GUI-052). The actor is the user all the same.
	Via string `json:"via,omitempty"`
	// Subagent is the request's.
	Subagent *Subagent `json:"subagent,omitempty"`
}

// Emitter records an event in a session's transcript.
type Emitter func(sessionID string, typ event.Type, data any)

// Broker is safe for concurrent use.
type Broker struct {
	policy  *Policy
	emit    Emitter
	rules   RuleSource
	sink    RuleSink
	hooks   Hooks
	folders FolderSource

	mu      sync.Mutex
	next    int
	pending map[string]*pending

	// waiting counts the requests that wait for the user, by session. The lock is held
	// as a session's status is recorded, so that the last one recorded is the last there is.
	waitingMu sync.Mutex
	waiting   map[string]int
}

type pending struct {
	req    Request
	pc     Context
	answer chan Decision

	// Guarded by Broker.mu. An answer and a cancellation are mutually exclusive:
	// whichever moves the request out of open first ends it, and "Allow always"
	// saves its rule only once it has done so, so a rule is saved if and only if
	// the answer that saved it is the request's decision.
	state requestState
	// cancel is a cancellation that came while an answer was saving its rule. The
	// answer wins if the rule is saved; if saving fails, the cancellation ends the
	// request.
	cancel *Decision
}

type requestState int

const (
	// open waits for an answer or a cancellation.
	open requestState = iota
	// saving is held by an answer saving its "Allow always" rule.
	saving
	// done has its decision on the answer channel.
	done
)

// finish ends p with d unless it has ended already. Call it with Broker.mu held.
func (p *pending) finish(d Decision) {
	if p.state == done {
		return
	}
	p.state = done
	p.answer <- d // buffered, and sent to once
}

// NewBroker returns a broker that records decisions through emit.
func NewBroker(policy *Policy, emit Emitter) *Broker {
	return &Broker{policy: policy, emit: emit, pending: map[string]*pending{}}
}

// SetRules connects the rules in force and the store for "Allow always".
// Call it before the first Request.
func (b *Broker) SetRules(source RuleSource, sink RuleSink) {
	b.rules, b.sink = source, sink
}

// SetHooks connects the hooks. Call it before the first Request.
func (b *Broker) SetHooks(h Hooks) { b.hooks = h }

// SetFolders connects where a session's added folders come from (ENV-011). Call it
// before the first Request.
func (b *Broker) SetFolders(f FolderSource) { b.folders = f }

// withFolders fills in the folders added to the request's session, when the caller
// named none.
func (b *Broker) withFolders(pc Context, sessionID string) Context {
	if pc.Folders == nil && b.folders != nil && sessionID != "" {
		pc.Folders = b.folders(sessionID)
	}
	return pc
}

// Policy returns the fixed path policy.
func (b *Broker) Policy() *Policy { return b.policy }

// Request decides req, asking the user when neither the path policy nor the
// mode settles it. It blocks until the user answers or ctx ends.
func (b *Broker) Request(ctx context.Context, pc Context, req Request) Decision {
	b.mu.Lock()
	b.next++
	req.ID = fmt.Sprintf("perm_%d_%d", time.Now().UnixMilli(), b.next)
	b.mu.Unlock()
	if len(req.Options) == 0 {
		req.Options = DefaultOptions
	}
	req.Created = time.Now().UTC()
	pc = b.withFolders(pc, req.SessionID)

	d, settled := b.evaluate(pc, req)
	if req.Form != nil {
		// Input only the user can give.
		d, settled = Decision{}, false
	}
	// Two answers under one ID would let the user's "Deny" pick an allow: such a
	// request is refused before anyone is asked.
	if dup := duplicateOption(req.Options); dup != "" {
		d, settled = Decision{Outcome: Denied, Actor: ActorPolicy, Reason: fmt.Sprintf("the request offers two answers named %q", dup)}, true
	}
	// Hooks run only for calls that are not denied already: a deny wins
	// without running anything.
	if b.hooks != nil && req.Form == nil && (!settled || d.Outcome != Denied) {
		pre := b.hooks.PreToolUse(ctx, pc, req)
		switch {
		case pre.Block != "":
			d, settled = Decision{Outcome: Denied, Actor: ActorHook, Reason: pre.Block}, true
		case pre.Failed != "":
			// A guard that failed has not let the call through: the user decides,
			// even where the mode or an allow rule would have allowed it.
			d, settled = Decision{}, false
			req.HookFailed = pre.Failed
		}
		if !settled && ctx.Err() == nil {
			perm := b.hooks.PermissionRequest(ctx, pc, req)
			switch {
			case perm.Block != "":
				d, settled = Decision{Outcome: Denied, Actor: ActorHook, Reason: perm.Block}, true
			case perm.Failed != "":
				req.HookFailed = strings.TrimPrefix(req.HookFailed+"; "+perm.Failed, "; ")
			}
		}
		// A hook Stop ended has not answered either, and nobody is left to ask.
		if req.HookFailed != "" && !settled && ctx.Err() != nil {
			d, settled = Decision{Outcome: Cancelled, Actor: ActorUser, Reason: "the turn was cancelled"}, true
		}
	}
	if !settled {
		req.NoRule = noRule(req, pc.Root)
		d = b.ask(ctx, pc, req)
	}
	d.RequestID, d.ToolCallID, d.Subagent = req.ID, req.ToolCallID, req.Subagent
	b.record(req, event.PermissionDecided, d)
	return d
}

// record puts what happened to req in the transcript of its session, and in that of the
// subagent that asks.
func (b *Broker) record(req Request, typ event.Type, data any) {
	b.emit(req.SessionID, typ, data)
	if req.Subagent != nil && req.Subagent.SessionID != "" {
		b.emit(req.Subagent.SessionID, typ, data)
	}
}

// DenyRules are the deny rules in force for a session, for an agent that is told them as it
// starts (issue 186). They count whether or not every file with rules could be read.
func (b *Broker) DenyRules(sessionID string) []Rule {
	if b.rules == nil {
		return nil
	}
	rules, _ := b.rules.Rules(sessionID)
	return slices.DeleteFunc(slices.Clone(rules), func(r Rule) bool { return r.Effect != Deny })
}

// Refuse judges by the deny rules alone a call that an agent is about to make and may not
// ask about (issue 186), in a session rooted at root. A refusal is recorded as any other.
// Without one nothing is said: the call is not allowed by that, and is judged when the agent
// asks.
func (b *Broker) Refuse(root string, req Request) (Decision, bool) {
	for _, r := range b.DenyRules(req.SessionID) {
		if !r.Matches(req, root) {
			continue
		}
		b.mu.Lock()
		b.next++
		d := byRule(&r)
		d.RequestID, d.ToolCallID = fmt.Sprintf("perm_%d_%d", time.Now().UnixMilli(), b.next), req.ToolCallID
		b.mu.Unlock()
		b.emit(req.SessionID, event.PermissionDecided, d)
		return d, true
	}
	return Decision{}, false
}

// byRule is what a rule that matches a call makes of it.
func byRule(r *Rule) Decision {
	outcome := Allowed
	if r.Effect == Deny {
		outcome = Denied
	}
	return Decision{Outcome: outcome, Actor: ActorRule, Reason: fmt.Sprintf("%s (%s rule)", r, r.Scope), Rule: r}
}

// WriteDenied returns a test for the paths a deny rule refuses writing, for what a
// machine elsewhere would change here (ENV-008). A rule with no path covers every path.
func (b *Broker) WriteDenied(sessionID, root string) func(path string) bool {
	return b.denied(sessionID, root, true, "write_file", "edit_file")
}

// ReadDenied returns a test for the paths a deny rule refuses reading, for what would
// leave this Mac (ENV-008). Unlike Hidden, which keeps a search useful, a rule with no
// path counts.
func (b *Broker) ReadDenied(sessionID, root string) func(path string) bool {
	return b.denied(sessionID, root, true, "read_file", "grep", "glob")
}

// Hidden returns a test for the paths a deny rule refuses reading, for leaving them out
// of search results: a search names a folder, and a deny rule on a file inside it would
// otherwise be read through grep.
func (b *Broker) Hidden(sessionID, root string) func(path string) bool {
	return b.denied(sessionID, root, false, "read_file", "grep", "glob")
}

// denied returns a test for the paths a deny rule keeps from one of tools. It reads the
// rules once, for all the paths of one search or one copy; everyPath counts a rule that
// names no path, which covers each. Rules that cannot be loaded refuse everything.
func (b *Broker) denied(sessionID, root string, everyPath bool, tools ...string) func(path string) bool {
	if b.rules == nil {
		return func(string) bool { return false }
	}
	rules, err := b.rules.Rules(sessionID)
	if err != nil {
		return func(string) bool { return true }
	}
	var deny []Rule
	for _, r := range rules {
		if r.Effect == Deny && r.Command == "" && (r.Path != "" || everyPath) && slices.ContainsFunc(tools, r.toolMatches) {
			deny = append(deny, r)
		}
	}
	return func(path string) bool {
		return slices.ContainsFunc(deny, func(r Rule) bool { return r.Path == "" || r.matchPath(root, path) })
	}
}

// evaluate applies the path policy and the mode. It returns false when the
// user has to decide.
func (b *Broker) evaluate(pc Context, req Request) (Decision, bool) {
	var rules []Rule
	var rulesErr error
	if b.rules != nil {
		rules, rulesErr = b.rules.Rules(req.SessionID)
	}
	return b.decide(pc, req, rules, rulesErr)
}

// decide is evaluate over rules already gathered: the one place a call is judged,
// for a real request and for Explain alike (SEC-018).
func (b *Broker) decide(pc Context, req Request, rules []Rule, rulesErr error) (Decision, bool) {
	deny := func(a Actor, why string) (Decision, bool) {
		return Decision{Outcome: Denied, Actor: a, Reason: why}, true
	}
	allow := func(a Actor, why string) (Decision, bool) {
		return Decision{Outcome: Allowed, Actor: a, Reason: why}, true
	}

	match := func(effect Effect) *Rule {
		for i := range rules {
			if rules[i].Effect == effect && rules[i].Matches(req, pc.Root) {
				return &rules[i]
			}
		}
		return nil
	}

	folders := pc.folders()
	// A file the call does not name in full may be one outside.
	outside := req.PathUnsaid
	for _, p := range req.Paths {
		if why := b.policy.readRefusal(p); why != "" {
			return deny(ActorProtectedPath, why)
		}
		if req.Kind.writes() {
			if why := b.policy.writeRefusal(folders, p); why != "" {
				return deny(ActorProtectedPath, why)
			}
		}
		if !b.policy.inside(folders, p) {
			outside = true
		}
	}

	// A read inside the project is allowed. An external agent's that names no path may
	// read anything, so it is not one (issue 079).
	readInside := (req.Kind.reads() || req.Kind == KindThink) && !outside && (len(req.Paths) > 0 || !req.External) &&
		!b.policy.secret(folders, req.Paths)

	if r := match(Deny); r != nil {
		return byRule(r), true
	}
	// Rules that cannot be read may include deny rules: fail closed and
	// ask for everything except reads inside the project.
	if rulesErr != nil {
		switch {
		case readInside:
			return allow(ActorPolicy, "reads inside the project are allowed")
		case pc.Mode == ModePlan && req.Kind.writes():
			// No rule is needed to know a mode refuses this.
			return deny(ActorMode, "plan mode is read-only until the plan is approved")
		}
		return Decision{}, false
	}

	// A rewritten command names its files only in its text, and a search can reach
	// them with no name at all, so a deny rule on a path cannot be checked against
	// it: whatever the rule's tool, the user decides instead (HRN-019, SEC-002).
	rewrittenReadOnly := req.Kind == KindExecute && req.RewrittenReadOnly &&
		!slices.ContainsFunc(rules, func(r Rule) bool { return r.Effect == Deny && r.Path != "" })
	rewrittenHidesPath := req.Kind == KindExecute && req.RewrittenReadOnly && !rewrittenReadOnly

	// A command whose program or subcommand is built when it runs, renamed, or read from
	// a shell's input cannot be compared with a deny rule that might apply to it (unseen),
	// nor can a request that does not say its command (issue 079), so no allow rule approves
	// it, and bypass mode refuses it: bypass asks no one, and a deny rule wins at every scope
	// (SEC-003).
	//
	// The sandbox needs no approval, so nothing but a shell deny rule stands between the
	// model and a command there. While such a rule could apply to what the line does not
	// say, a flag or another word of the rule's in a variable too (hidden), the user decides,
	// in plan mode's read-only sandbox as well (issue 068). Bypass mode refuses none of those:
	// it would stop every rm -f "$x" under deny rm -rf *, and has no one to ask.
	unseen, hidden := false, false
	if req.Kind == KindExecute {
		unseen, hidden = hidesFromDenyRules(rules, req.Command)
	}
	// The same for an external agent's call that does not say which tool it uses, while a
	// deny rule for an MCP tool could mean it.
	unnamed := req.ToolUnsaid && slices.ContainsFunc(rules, DeniesSomeMCPTool)

	switch pc.Mode {
	case ModeBypass:
		// Leaving the sandbox asks every time, whatever the mode: a user who chose
		// a sandbox has not chosen to let the model walk out of it.
		if req.LeavesSandbox {
			return Decision{}, false
		}
		if unseen && strings.TrimSpace(req.Command) == "" {
			return deny(ActorPolicy, "the request does not say which command it runs, so your deny rules cannot be checked against it")
		}
		if unseen {
			return deny(ActorPolicy, "the command builds, renames or reads from its input what it runs, so your deny rules cannot be checked against it")
		}
		if unnamed {
			return deny(ActorPolicy, "the request does not say which tool it uses, so your deny rules for MCP tools cannot be checked against it")
		}
		if req.PathUnsaid {
			what := "what it does"
			if req.Kind.Files() {
				what = "which file it opens"
			}
			return deny(ActorPolicy, "the request does not say in full "+what+", so the protected paths and your deny rules cannot be checked against it")
		}
		return allow(ActorMode, "bypass mode")
	case ModePlan:
		switch {
		case req.Kind == KindSwitchMode:
			return Decision{}, false
		case req.Kind.reads() || req.Kind == KindThink:
		case req.startsHelper():
			// It changes nothing itself, and its helper only reads (HRN-023).
		case req.Kind == KindExecute && req.Contained == ContainedReadOnly && hidden:
			return Decision{}, false
		case req.Kind == KindExecute && req.Contained == ContainedReadOnly:
			return allow(ActorSandbox, "it runs in the sandbox, read-only")
		case rewrittenReadOnly:
			return allow(ActorPolicy, "it only reads inside the project")
		case rewrittenHidesPath:
			return Decision{}, false
		default:
			return deny(ActorMode, "plan mode is read-only until the plan is approved")
		}
	}
	if req.Kind != KindSwitchMode && !req.LeavesSandbox && !unseen && !unnamed && !req.PathUnsaid {
		if r := match(Allow); r != nil {
			return byRule(r), true
		}
	}
	if rewrittenReadOnly {
		return allow(ActorPolicy, "it only reads inside the project")
	}
	if req.Kind == KindExecute && req.Contained != "" {
		if hidden {
			return Decision{}, false
		}
		return allow(ActorSandbox, "it runs in the sandbox")
	}
	if pc.Mode == ModeAcceptEdits && req.Kind.writes() && len(req.Paths) > 0 && !outside && !b.policy.actedOn(folders, req.Paths) {
		return allow(ActorMode, "accept-edits mode allows edits inside the project")
	}

	if readInside {
		return allow(ActorPolicy, "reads inside the project are allowed")
	}
	return Decision{}, false
}

func (b *Broker) ask(ctx context.Context, pc Context, req Request) Decision {
	p := &pending{req: req, pc: pc, answer: make(chan Decision, 1)}
	b.mu.Lock()
	b.pending[req.ID] = p
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, req.ID)
		b.mu.Unlock()
	}()

	b.record(req, event.PermissionRequested, req)
	waits := pc.Waits
	if waits == nil {
		waits = func(waits bool) { b.waits(req.SessionID, waits) }
	}
	waits(true)
	defer waits(false)

	select {
	case d := <-p.answer:
		return d
	case <-ctx.Done():
		// The cancellation ends the request only if no answer has: an "Allow always"
		// saving its rule is waited for, so the rule and the decision agree.
		b.cancel(p, Decision{Outcome: Cancelled, Actor: ActorUser, Reason: "the turn was cancelled"})
		return <-p.answer
	}
}

// waits records that a session waits for the user and, once none of its requests does any
// more, that it goes on.
func (b *Broker) waits(sid string, waits bool) {
	b.waitingMu.Lock()
	defer b.waitingMu.Unlock()
	if b.waiting == nil {
		b.waiting = map[string]int{}
	}
	if waits {
		b.waiting[sid]++
	} else {
		b.waiting[sid]--
	}
	status := "waiting_permission"
	if b.waiting[sid] == 0 {
		delete(b.waiting, sid)
		status = "running"
	}
	b.emit(sid, event.SessionStatus, event.SessionStatusData{Status: status})
}

// cancel ends p as cancelled, unless an answer has ended it or is saving its rule.
func (b *Broker) cancel(p *pending, d Decision) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch p.state {
	case open:
		p.finish(d)
	case saving:
		if p.cancel == nil {
			p.cancel = &d
		}
	}
}

// ErrUnknownRequest is returned by Decide for a request that is not pending.
var ErrUnknownRequest = errors.New("permission: no pending request with that ID")

// Decide answers a pending request with one of its options. For an
// allow_always option the broker stores a rule for the call in scope
// (default session) before the call runs.
func (b *Broker) Decide(requestID, optionID, reason string, scope Scope) error {
	return b.DecideWith(requestID, optionID, reason, scope, nil)
}

// DecideWith is Decide with a form's answers, for a request with a Form.
func (b *Broker) DecideWith(requestID, optionID, reason string, scope Scope, answers map[string]any) error {
	return b.DecideVia(requestID, optionID, reason, scope, answers, "")
}

// DecideVia is DecideWith from somewhere other than this computer's window, which
// the decision records (GUI-052).
func (b *Broker) DecideVia(requestID, optionID, reason string, scope Scope, answers map[string]any, via string) error {
	b.mu.Lock()
	p, ok := b.pending[requestID]
	ok = ok && p.state == open // not answered, cancelled or being answered already
	b.mu.Unlock()
	if !ok {
		return ErrUnknownRequest
	}
	i := slices.IndexFunc(p.req.Options, func(o Option) bool { return o.ID == optionID })
	if i < 0 {
		return fmt.Errorf("permission: request %s has no option %q", requestID, optionID)
	}
	d := Decision{Outcome: Denied, OptionID: optionID, Actor: ActorUser, Reason: reason, Via: via}
	if p.req.Form != nil && p.req.Options[i].Kind == "allow_once" {
		d.Answers = answers
	}
	var rule *Rule
	switch p.req.Options[i].Kind {
	case "allow_once":
		d.Outcome = Allowed
	case "allow_always":
		d.Outcome = Allowed
		// An agent's plan approval may say "always" for the mode it goes on in. That
		// is a choice about this plan, not a rule for later ones.
		if p.req.Kind == KindSwitchMode {
			break
		}
		if scope == "" {
			scope = ScopeSession
		}
		if scope != ScopeSession && scope != ScopeGlobal {
			return fmt.Errorf("permission: unknown scope %q", scope)
		}
		if b.sink == nil {
			return errors.New("permission: rules cannot be saved")
		}
		r, ok := RuleFor(p.req, p.pc.Root, scope)
		if !ok {
			why := "one rule cannot cover this call"
			if noRule(p.req, p.pc.Root) == NoRuleCredential {
				why = "the command carries what looks like a password or a token, which a rule everywhere would keep in rules.yaml"
			}
			d.Reason = strings.TrimSpace(d.Reason + " Allowed once: " + why + ", so none was saved.")
			break
		}
		rule = &r
	}

	b.mu.Lock()
	if p.state != open {
		b.mu.Unlock()
		return ErrUnknownRequest
	}
	if rule == nil {
		p.finish(d)
		b.mu.Unlock()
		return nil
	}
	// The answer claims the request before its rule is saved: no cancellation can
	// end the request while the rule is saved, and no rule is saved for a request
	// that has ended.
	p.state = saving
	b.mu.Unlock()
	err := b.sink.AddRule(p.req.SessionID, *rule)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		// No rule, so no answer: the request waits again, or ends as cancelled if a
		// cancellation came meanwhile.
		p.state = open
		if p.cancel != nil {
			p.finish(*p.cancel)
		}
		return fmt.Errorf("permission: save rule: %w", err)
	}
	d.Persisted = rule
	p.finish(d)
	return nil
}

// CancelSession ends every request a session is waiting on, as a cancelled turn would:
// for a session that continued elsewhere, whose questions nobody will answer (HRN-020).
// An "Allow always" already saving its rule still answers its request.
func (b *Broker) CancelSession(sid, reason string) {
	b.mu.Lock()
	var ps []*pending
	for _, p := range b.pending {
		if p.req.SessionID == sid {
			ps = append(ps, p)
		}
	}
	b.mu.Unlock()
	for _, p := range ps {
		b.cancel(p, Decision{Outcome: Cancelled, Actor: ActorUser, Reason: reason})
	}
}

// Pending returns the requests waiting for the user, oldest first.
func (b *Broker) Pending() []Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Request, 0, len(b.pending))
	for _, p := range b.pending {
		out = append(out, p.req)
	}
	slices.SortFunc(out, func(a, b Request) int { return a.Created.Compare(b.Created) })
	return out
}

// duplicateOption returns an option ID that two of options share, or "".
func duplicateOption(options []Option) string {
	seen := map[string]bool{}
	for _, o := range options {
		if seen[o.ID] {
			return o.ID
		}
		seen[o.ID] = true
	}
	return ""
}
