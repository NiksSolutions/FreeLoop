package permission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
)

type recorder struct {
	mu     sync.Mutex
	events []event.Type
	// asked are the requests put to the user.
	asked []Request
}

func (r *recorder) emit(_ string, typ event.Type, data any) {
	r.mu.Lock()
	r.events = append(r.events, typ)
	if req, ok := data.(Request); ok && typ == event.PermissionRequested {
		r.asked = append(r.asked, req)
	}
	r.mu.Unlock()
}

// lastAsked is the last request put to the user, if any.
func (r *recorder) lastAsked() (Request, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.asked) == 0 {
		return Request{}, false
	}
	return r.asked[len(r.asked)-1], true
}

func setup(t *testing.T) (*Broker, *recorder, string, string) {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	rec := &recorder{}
	return NewBroker(NewPolicy(home, filepath.Join(home, "Library", "Application Support", "freeloop")), rec.emit), rec, home, root
}

// decide runs Request and, if it waits for the user, answers with option.
func decide(t *testing.T, b *Broker, pc Context, req Request, option string) Decision {
	t.Helper()
	got := make(chan Decision, 1)
	go func() { got <- b.Request(context.Background(), pc, req) }()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case d := <-got:
			return d
		case <-deadline:
			t.Fatal("request neither settled nor queued")
		default:
		}
		if p := b.Pending(); len(p) == 1 {
			if option == "" {
				t.Fatalf("request %+v was queued, expected it settled", req)
			}
			if err := b.Decide(p[0].ID, option, "", ""); err != nil {
				t.Fatal(err)
			}
			return <-got
		}
		time.Sleep(time.Millisecond)
	}
}

func TestModeTable(t *testing.T) {
	b, _, _, root := setup(t)
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, "a.go")}}
	shell := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "make test"}
	read := Request{SessionID: "s", Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(root, "a.go")}}

	for _, c := range []struct {
		mode   Mode
		req    Request
		answer string // "" means it must settle without asking
		want   Outcome
		actor  Actor
	}{
		{ModeAsk, read, "", Allowed, ActorPolicy},
		{ModeAsk, write, "allow_once", Allowed, ActorUser},
		{ModeAsk, shell, "reject_once", Denied, ActorUser},
		{ModeAcceptEdits, write, "", Allowed, ActorMode},
		{ModeAcceptEdits, shell, "allow_once", Allowed, ActorUser},
		{ModePlan, write, "", Denied, ActorMode},
		{ModePlan, shell, "", Denied, ActorMode},
		{ModePlan, read, "", Allowed, ActorPolicy},
		{ModeBypass, write, "", Allowed, ActorMode},
		{ModeBypass, shell, "", Allowed, ActorMode},
	} {
		d := decide(t, b, Context{Mode: c.mode, Root: root}, c.req, c.answer)
		if d.Outcome != c.want || d.Actor != c.actor {
			t.Errorf("%s %s: got %s by %s, want %s by %s", c.mode, c.req.Tool, d.Outcome, d.Actor, c.want, c.actor)
		}
	}
}

func TestProtectedPathsHoldInBypass(t *testing.T) {
	b, _, home, root := setup(t)
	pc := Context{Mode: ModeBypass, Root: root}
	for _, req := range []Request{
		{Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(home, ".ssh", "config")}},
		{Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(home, ".ssh", "id_ed25519")}},
		{Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, ".git", "config")}},
		// A project's .freeloop/ can add hooks, which run commands.
		{Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, ".freeloop", "hooks.yaml")}},
		{Tool: "edit_file", Kind: KindEdit, Paths: []string{filepath.Join(root, ".freeloop", "profiles", "p.yaml")}},
		{Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(home, "elsewhere.txt")}},
		{Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(home, "Library", "Application Support", "freeloop", "config.yaml")}},
	} {
		d := decide(t, b, pc, req, "")
		if d.Outcome != Denied || d.Actor != ActorProtectedPath {
			t.Errorf("%v: got %s by %s", req.Paths, d.Outcome, d.Actor)
		}
	}
}

func TestReadOutsideRootAsksExceptInBypass(t *testing.T) {
	b, _, home, root := setup(t)
	req := Request{Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(home, ".zshrc")}}
	if d := decide(t, b, Context{Mode: ModeAcceptEdits, Root: root}, req, "allow_once"); d.Actor != ActorUser {
		t.Errorf("accept-edits read outside root decided by %s", d.Actor)
	}
	if d := decide(t, b, Context{Mode: ModeBypass, Root: root}, req, ""); d.Outcome != Allowed {
		t.Errorf("bypass read outside root: %s", d.Outcome)
	}
}

func TestPlanApprovalAsks(t *testing.T) {
	b, _, _, root := setup(t)
	req := Request{Tool: "present_plan", Kind: KindSwitchMode, Options: []Option{
		{ID: "approve_ask", Name: "Approve", Kind: "allow_once"},
		{ID: "keep_planning", Name: "Keep planning", Kind: "reject_once"},
	}}
	d := decide(t, b, Context{Mode: ModePlan, Root: root}, req, "approve_ask")
	if d.Outcome != Allowed || d.OptionID != "approve_ask" {
		t.Errorf("got %+v", d)
	}
}

func TestCancelResolvesPendingAsCancelled(t *testing.T) {
	b, rec, _, root := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan Decision, 1)
	go func() {
		got <- b.Request(ctx, Context{Mode: ModeAsk, Root: root}, Request{SessionID: "s", Tool: "shell", Kind: KindExecute})
	}()
	for len(b.Pending()) == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if d := <-got; d.Outcome != Cancelled {
		t.Errorf("outcome = %s", d.Outcome)
	}
	if len(b.Pending()) != 0 {
		t.Error("request still pending after cancel")
	}
	want := []event.Type{event.PermissionRequested, event.SessionStatus, event.SessionStatus, event.PermissionDecided}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.events) != len(want) {
		t.Fatalf("events = %v", rec.events)
	}
	for i := range want {
		if rec.events[i] != want[i] {
			t.Errorf("events = %v, want %v", rec.events, want)
		}
	}
}

func TestDecideErrors(t *testing.T) {
	b, _, _, _ := setup(t)
	if err := b.Decide("nope", "allow_once", "", ""); !errors.Is(err, ErrUnknownRequest) {
		t.Errorf("err = %v", err)
	}
}

func TestGuard(t *testing.T) {
	_, _, home, root := setup(t)
	g := NewPolicy(home, filepath.Join(home, "appdata")).Guard(root)
	if err := g.CheckRead(filepath.Join(home, ".aws", "credentials")); !errors.Is(err, environment.ErrProtected) {
		t.Errorf("CheckRead ~/.aws: %v", err)
	}
	if err := g.CheckRead(filepath.Join(home, ".zshrc")); err != nil {
		t.Errorf("CheckRead ~/.zshrc: %v (outside-root reads are the broker's call)", err)
	}
	if err := g.CheckWrite(filepath.Join(root, "x.go")); err != nil {
		t.Errorf("CheckWrite inside root: %v", err)
	}
	if err := g.CheckWrite(filepath.Join(root, ".git", "HEAD")); !errors.Is(err, environment.ErrProtected) {
		t.Errorf("CheckWrite .git: %v", err)
	}
	if err := g.CheckWrite(filepath.Join(root+"-sibling", "x")); !errors.Is(err, environment.ErrProtected) {
		t.Errorf("CheckWrite sibling dir with root as prefix: %v", err)
	}
}

// memRules is a RuleSource and RuleSink for tests.
type memRules struct {
	global  []Rule
	session map[string][]Rule
	err     error
}

func (m *memRules) Rules(sid string) ([]Rule, error) {
	return append(append([]Rule{}, m.global...), m.session[sid]...), m.err
}

func (m *memRules) AddRule(sid string, r Rule) error {
	if r.Scope == ScopeGlobal {
		m.global = append(m.global, r)
		return nil
	}
	if m.session == nil {
		m.session = map[string][]Rule{}
	}
	m.session[sid] = append(m.session[sid], r)
	return nil
}

// A rewritten command names its files only in its text, and a search can reach
// them with no name at all, so a path deny rule cannot be checked against it.
func TestRewrittenReadOnlyAsksWhenAPathIsDenied(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{}
	b.SetRules(rules, rules)
	read := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "cat .env", RewrittenReadOnly: true}
	for _, mode := range []Mode{ModeAsk, ModePlan} {
		if d := decide(t, b, Context{Mode: mode, Root: root}, read, ""); d.Outcome != Allowed {
			t.Errorf("%s, no rules: %+v", mode, d)
		}
	}
	rules.global = []Rule{{Tool: "read_file", Path: ".env", Effect: Deny, Scope: ScopeGlobal}}
	for _, mode := range []Mode{ModeAsk, ModePlan} {
		if d := decide(t, b, Context{Mode: mode, Root: root}, read, "reject_once"); d.Actor != ActorUser {
			t.Errorf("%s, a path denied: %+v", mode, d)
		}
	}
	// A deny rule on a command does not stop the shortcut: it is checked itself.
	rules.global = []Rule{{Tool: "shell", Command: "git push*", Effect: Deny, Scope: ScopeGlobal}}
	if d := decide(t, b, Context{Mode: ModeAsk, Root: root}, read, ""); d.Outcome != Allowed {
		t.Errorf("a command denied: %+v", d)
	}
}

func TestRulesInEvaluation(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{}
	b.SetRules(rules, rules)
	gitStatus := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "git status"}
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, "a.go")}}

	// No rule: ask.
	if d := decide(t, b, Context{Mode: ModeAsk, Root: root}, gitStatus, "reject_once"); d.Actor != ActorUser {
		t.Errorf("without rules: %+v", d)
	}

	// Allow always (session scope) creates a rule; the next identical call
	// is approved by it.
	d := decide(t, b, Context{Mode: ModeAsk, Root: root}, gitStatus, "allow_always")
	if d.Outcome != Allowed || d.Persisted == nil || d.Persisted.Command != "git status" || d.Persisted.Scope != ScopeSession {
		t.Fatalf("allow always = %+v", d)
	}
	d = decide(t, b, Context{Mode: ModeAsk, Root: root}, gitStatus, "")
	if d.Outcome != Allowed || d.Actor != ActorRule || d.Rule == nil {
		t.Errorf("second call = %+v", d)
	}
	// The session rule does not leak into another session.
	other := gitStatus
	other.SessionID = "other"
	if d := decide(t, b, Context{Mode: ModeAsk, Root: root}, other, "reject_once"); d.Actor != ActorUser {
		t.Errorf("session rule applied to another session: %+v", d)
	}

	// Deny wins over allow, across scopes, and even in bypass mode.
	rules.global = append(rules.global, Rule{Effect: Deny, Tool: "shell", Command: "git *", Scope: ScopeGlobal})
	for _, mode := range []Mode{ModeAsk, ModeBypass} {
		if d := decide(t, b, Context{Mode: mode, Root: root}, gitStatus, ""); d.Outcome != Denied || d.Actor != ActorRule {
			t.Errorf("%s: deny rule lost to %+v", mode, d)
		}
	}

	// An allow rule cannot lift plan mode's read-only rule.
	rules.global = []Rule{{Effect: Allow, Tool: "write_file", Scope: ScopeGlobal}}
	if d := decide(t, b, Context{Mode: ModePlan, Root: root}, write, ""); d.Outcome != Denied || d.Actor != ActorMode {
		t.Errorf("plan mode with an allow rule = %+v", d)
	}
	if d := decide(t, b, Context{Mode: ModeAsk, Root: root}, write, ""); d.Outcome != Allowed || d.Actor != ActorRule {
		t.Errorf("ask mode with an allow rule = %+v", d)
	}
	// Nor protected paths.
	git := write
	git.Paths = []string{filepath.Join(root, ".git", "config")}
	if d := decide(t, b, Context{Mode: ModeAsk, Root: root}, git, ""); d.Actor != ActorProtectedPath {
		t.Errorf("allow rule opened a protected path: %+v", d)
	}
}

func TestAllowAlwaysGlobalScope(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{}
	b.SetRules(rules, rules)
	got := make(chan Decision, 1)
	go func() {
		got <- b.Request(context.Background(), Context{Mode: ModeAsk, Root: root}, Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "make test"})
	}()
	for len(b.Pending()) == 0 {
		time.Sleep(time.Millisecond)
	}
	if err := b.Decide(b.Pending()[0].ID, "allow_always", "", "planet"); err == nil {
		t.Error("unknown scope accepted")
	}
	if err := b.Decide(b.Pending()[0].ID, "allow_always", "", ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if d := <-got; d.Persisted == nil || d.Persisted.Scope != ScopeGlobal || len(rules.global) != 1 {
		t.Errorf("decision = %+v, global rules = %+v", d, rules.global)
	}
}

// SEC-002: "Allow always" everywhere on a command that carries a password allows it once
// and saves nothing, the request having said so before the user chose; for the session it
// saves a rule, which is kept in the transcript the command is in already.
func TestAllowAlwaysKeepsACredentialOutOfGlobalRules(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{}
	b.SetRules(rules, rules)
	ask := func(cmd string, scope Scope) (Request, Decision) {
		got := make(chan Decision, 1)
		go func() {
			got <- b.Request(context.Background(), Context{Mode: ModeAsk, Root: root}, Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: cmd})
		}()
		for len(b.Pending()) == 0 {
			time.Sleep(time.Millisecond)
		}
		req := b.Pending()[0]
		if err := b.Decide(req.ID, "allow_always", "", scope); err != nil {
			t.Fatal(err)
		}
		return req, <-got
	}
	const withPassword = "mysql --password=hunter2 app"
	req, d := ask(withPassword, ScopeGlobal)
	if req.NoRule != NoRuleCredential {
		t.Errorf("the request's NoRule = %q", req.NoRule)
	}
	if d.Outcome != Allowed || d.Persisted != nil || len(rules.global) != 0 || !strings.Contains(d.Reason, "password") {
		t.Errorf("decision = %+v, global rules = %+v", d, rules.global)
	}
	if _, d := ask(withPassword, ScopeSession); d.Persisted == nil || d.Persisted.Scope != ScopeSession {
		t.Errorf("for the session: %+v", d)
	}
	if req, d := ask("make test", ScopeGlobal); req.NoRule != "" || d.Persisted == nil {
		t.Errorf("a plain command: NoRule = %q, decision = %+v", req.NoRule, d)
	}
}

// Review finding: protected paths were compared case-sensitively, but APFS
// opens .GIT as .git and ~/.SSH as ~/.ssh.
func TestProtectedPathsIgnoreCase(t *testing.T) {
	b, _, home, root := setup(t)
	for _, req := range []Request{
		{Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, ".GIT", "hooks", "pre-commit")}},
		{Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, ".Git", "config")}},
		{Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(home, ".SSH", "id_ed25519")}},
		{Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(home, "library", "keychains", "login.keychain-db")}},
	} {
		for _, mode := range []Mode{ModeAcceptEdits, ModeBypass} {
			if d := decide(t, b, Context{Mode: mode, Root: root}, req, ""); d.Actor != ActorProtectedPath {
				t.Errorf("%s %v: %s by %s", mode, req.Paths, d.Outcome, d.Actor)
			}
		}
	}
	g := NewPolicy(home, filepath.Join(home, "appdata")).Guard(root)
	if err := g.CheckWrite(filepath.Join(root, ".GIT", "config")); err == nil {
		t.Error("guard allowed a write to .GIT/config")
	}
}

// Review finding: unreadable rules (which may hold deny rules) must not let
// modes or allow rules auto-approve.
func TestUnreadableRulesFailClosed(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{global: []Rule{{Effect: Allow, Tool: "shell", Scope: ScopeGlobal}}, err: errors.New("rules.yaml: bad YAML")}
	b.SetRules(rules, rules)
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, "a.go")}}
	shell := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "ls"}
	read := Request{SessionID: "s", Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(root, "a.go")}}
	for _, mode := range []Mode{ModeAcceptEdits, ModeBypass} {
		if d := decide(t, b, Context{Mode: mode, Root: root}, write, "allow_once"); d.Actor != ActorUser {
			t.Errorf("%s write with broken rules decided by %s", mode, d.Actor)
		}
		if d := decide(t, b, Context{Mode: mode, Root: root}, shell, "allow_once"); d.Actor != ActorUser {
			t.Errorf("%s shell with broken rules decided by %s", mode, d.Actor)
		}
	}
	if d := decide(t, b, Context{Mode: ModeAsk, Root: root}, read, ""); d.Outcome != Allowed {
		t.Errorf("read inside the root = %+v", d)
	}
}

// Recheck finding: the policy only resolved protected directories that
// existed when it was built.
func TestProtectedDirectoryCreatedLaterIsCovered(t *testing.T) {
	home := t.TempDir() // under /var, a link to /private/var on macOS
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := NewPolicy(home, filepath.Join(home, "appdata"))
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "id"), []byte("SECRET"), 0o600)
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(home, ".ssh", "id"), filepath.Join(home, ".SSH", "id")} {
		if b, err := env.FS().ReadFile(p); err == nil {
			t.Errorf("read %s through the guard: %q", p, b)
		}
	}
}

type fakeHooks struct {
	mu                    sync.Mutex
	pre, perm             string // reasons to block with
	preFailed, permFailed string // failures to report
	preCalls              int
	permCalls             int
}

func (h *fakeHooks) PreToolUse(_ context.Context, _ Context, _ Request) HookResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.preCalls++
	return HookResult{Block: h.pre, Failed: h.preFailed}
}

func (h *fakeHooks) PermissionRequest(_ context.Context, _ Context, _ Request) HookResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.permCalls++
	return HookResult{Block: h.perm, Failed: h.permFailed}
}

// A guard hook that failed (timed out, could not start, exited other than 0 or 2)
// lets nothing through unasked: the call goes to the user with the reason, in
// every mode and over an allow rule. It never denies or allows by itself, and a
// deny still wins without running it.
func TestFailedHookAsks(t *testing.T) {
	b, rec, _, root := setup(t)
	rules := &memRules{global: []Rule{
		{Effect: Allow, Tool: "shell", Command: "make test", Scope: ScopeGlobal},
		{Effect: Deny, Tool: "shell", Command: "git push *", Scope: ScopeGlobal},
	}}
	b.SetRules(rules, rules)
	h := &fakeHooks{preFailed: `the pre_tool_use hook "guard.sh" timed out after 1 s`}
	b.SetHooks(h)
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, "a.go")}}
	allowed := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "make test"}
	for _, c := range []struct {
		mode Mode
		req  Request
	}{{ModeAcceptEdits, write}, {ModeBypass, write}, {ModeAsk, allowed}, {ModeBypass, allowed}} {
		d := decide(t, b, Context{Mode: c.mode, Root: root}, c.req, "reject_once")
		if d.Outcome != Denied || d.Actor != ActorUser {
			t.Errorf("%s %s with a failed hook = %+v, want the user's answer", c.mode, c.req.Tool, d)
		}
		if asked, ok := rec.lastAsked(); !ok || asked.HookFailed != h.preFailed || asked.Command != c.req.Command {
			t.Errorf("%s %s: the request does not say the hook failed: %+v", c.mode, c.req.Tool, asked)
		}
	}
	if d := decide(t, b, Context{Mode: ModeAcceptEdits, Root: root}, write, "allow_once"); d.Outcome != Allowed || d.Actor != ActorUser {
		t.Errorf("the user allowing it = %+v", d)
	}

	before := h.preCalls
	push := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "git push origin main"}
	if d := decide(t, b, Context{Mode: ModeBypass, Root: root}, push, ""); d.Outcome != Denied || d.Actor != ActorRule || h.preCalls != before {
		t.Errorf("a denied push with a failed hook = %+v, hooks ran %d times", d, h.preCalls-before)
	}

	// A permission_request hook that fails adds its reason; one that blocks still denies.
	h.preFailed, h.permFailed = "", `the permission_request hook "p" exited with code 1`
	shell := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "ls -la"}
	decide(t, b, Context{Mode: ModeAsk, Root: root}, shell, "reject_once")
	if asked, _ := rec.lastAsked(); asked.HookFailed != h.permFailed || asked.Command != "ls -la" {
		t.Errorf("a failed permission_request hook is not on the request: %+v", asked)
	}
	h.preFailed, h.perm = "pre failed", "blocked by a later hook"
	if d := decide(t, b, Context{Mode: ModeAcceptEdits, Root: root}, write, ""); d.Outcome != Denied || d.Actor != ActorHook {
		t.Errorf("a failed hook and a blocking one = %+v", d)
	}
}

// EXT-005: a pre_tool_use hook blocks even an allowed call; a call already
// denied runs no hook; the permission_request hook runs only before the
// user would be asked; hooks never approve.
func TestHooksBlockButNeverApprove(t *testing.T) {
	b, _, home, root := setup(t)
	h := &fakeHooks{pre: "no shell on Fridays"}
	b.SetHooks(h)
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(root, "a.go")}}
	shell := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "make test"}
	accept := Context{Mode: ModeAcceptEdits, Root: root}

	if d := decide(t, b, accept, write, ""); d.Outcome != Denied || d.Actor != ActorHook || d.Reason != "no shell on Fridays" {
		t.Errorf("allowed write with a blocking hook = %+v", d)
	}
	protected := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(home, ".ssh", "config")}}
	before := h.preCalls
	if d := decide(t, b, accept, protected, ""); d.Actor != ActorProtectedPath || h.preCalls != before {
		t.Errorf("protected write = %+v, hooks ran %d times", d, h.preCalls-before)
	}

	h.pre, h.perm = "", "needs review"
	if d := decide(t, b, accept, write, ""); d.Outcome != Allowed || h.permCalls != 0 {
		t.Errorf("allowed write = %+v, permission hook ran %d times", d, h.permCalls)
	}
	if d := decide(t, b, accept, shell, ""); d.Outcome != Denied || d.Actor != ActorHook || d.Reason != "needs review" {
		t.Errorf("asked shell with a permission hook = %+v", d)
	}
	h.perm = ""
	if d := decide(t, b, accept, shell, "allow_once"); d.Outcome != Allowed || d.Actor != ActorUser {
		t.Errorf("hooks that pass still leave the decision to the user: %+v", d)
	}
}

// Review finding: path deny rules matched case-sensitively on a
// case-insensitive volume, and a search over the folder read the file
// anyway. Searches now leave out what a deny rule hides.
func TestDenyRulesIgnoreCaseAndHideFromSearch(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{global: []Rule{{Effect: Deny, Tool: "*", Path: "secrets/**", Scope: ScopeGlobal}}}
	b.SetRules(rules, rules)
	for _, p := range []string{"secrets/key.txt", "SECRETS/key.txt", "Secrets/KEY.txt"} {
		d := b.Request(context.Background(), Context{Mode: ModeAsk, Root: root}, Request{SessionID: "s", Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(root, p)}})
		if d.Outcome != Denied {
			t.Errorf("read %s: %s", p, d.Outcome)
		}
		if !b.Hidden("s", root, filepath.Join(root, p)) {
			t.Errorf("%s not hidden from searches", p)
		}
	}
	if b.Hidden("s", root, filepath.Join(root, "src", "main.go")) {
		t.Error("an unrelated file is hidden")
	}
}

// ENV-009: a command the caller holds in the sandbox needs no approval, deny
// rules still win, and leaving the sandbox always asks.
func TestSandboxedCommands(t *testing.T) {
	root := t.TempDir()
	policy := NewPolicy(t.TempDir(), t.TempDir())
	emit := func(string, event.Type, any) {}
	b := NewBroker(policy, emit)
	b.SetRules(staticRules{
		{Effect: Deny, Tool: "shell", Command: "rm -rf *"},
		{Effect: Allow, Tool: "shell", Command: "npm install"},
	}, nil)
	req := func(command string, c Containment, leaves bool) Request {
		return Request{SessionID: "s", ToolCallID: "t", Tool: "shell", Kind: KindExecute, Title: command, Command: command, Contained: c, LeavesSandbox: leaves}
	}
	settle := func(mode Mode, r Request) (Decision, bool) {
		return b.evaluate(Context{Mode: mode, Root: root}, r)
	}
	if d, ok := settle(ModeAsk, req("go test", ContainedProject, false)); !ok || d.Outcome != Allowed || d.Actor != ActorSandbox {
		t.Errorf("a contained command: %+v, %v", d, ok)
	}
	if d, ok := settle(ModeAsk, req("rm -rf x", ContainedProject, false)); !ok || d.Outcome != Denied || d.Actor != ActorRule {
		t.Errorf("a deny rule: %+v, %v", d, ok)
	}
	if _, ok := settle(ModeAsk, req("go test", "", false)); ok {
		t.Error("a command not contained was settled without the user")
	}
	if _, ok := settle(ModeAsk, req("npm install", "", true)); ok {
		t.Error("an allow rule covered leaving the sandbox")
	}
	if d, ok := settle(ModeAsk, req("npm install", "", false)); !ok || d.Actor != ActorRule {
		t.Errorf("an allow rule on a normal command: %+v, %v", d, ok)
	}
	if d, ok := settle(ModePlan, req("go test", ContainedProject, false)); !ok || d.Outcome != Denied {
		t.Errorf("a writable sandbox in plan mode: %+v, %v", d, ok)
	}
	if d, ok := settle(ModePlan, req("git log", ContainedReadOnly, false)); !ok || d.Outcome != Allowed || d.Actor != ActorSandbox {
		t.Errorf("a read-only sandbox in plan mode: %+v, %v", d, ok)
	}
	if d, ok := settle(ModePlan, req("git log", "", true)); !ok || d.Outcome != Denied {
		t.Errorf("leaving the sandbox in plan mode: %+v, %v", d, ok)
	}
}

type staticRules []Rule

func (s staticRules) Rules(string) ([]Rule, error) { return s, nil }

// ENV-009: deny rules on paths reach the sandbox's profile, ignoring case and
// covering what is under them.
func TestDeniedPathPatterns(t *testing.T) {
	read, write := DeniedPathPatterns([]Rule{
		{Effect: Deny, Tool: "read_file", Path: "secrets.txt", Literal: true},
		{Effect: Deny, Tool: "*", Path: "**/*.pem"},
		{Effect: Deny, Tool: "write_file", Path: "prod/**"},
		{Effect: Allow, Tool: "read_file", Path: "open.txt"},
		{Effect: Deny, Tool: "shell", Command: "x"},
		{Effect: Deny, Tool: "read_file", Path: `/abs/a"b`},
	}, "/repo")
	if len(read) != 3 || len(write) != 1 {
		t.Fatalf("read %v, write %v", read, write)
	}
	match := func(re, p string, want bool) {
		t.Helper()
		if regexp.MustCompile(re).MatchString(p) != want {
			t.Errorf("%s on %s: want %v", re, p, want)
		}
	}
	match(read[0], "/repo/secrets.txt", true)
	match(read[0], "/repo/SECRETS.TXT", true)
	match(read[0], "/repo/secrets.txt/inner", true)
	match(read[0], "/repo/other/secrets.txt", false)
	match(read[0], "/other/secrets.txt", false)
	match(read[1], "/repo/key.pem", true)
	match(read[1], "/repo/a/b/key.PEM", true)
	match(read[1], "/repo/key.pemx", false)
	match(write[0], "/repo/prod/a/b", true)
	match(write[0], "/repo/production", false)
	if strings.Contains(read[2], `"`) {
		t.Errorf("a quote reached the profile: %s", read[2])
	}
}

// ENV-008: what crosses to or from another machine counts a rule with no path, which a
// search's Hidden does not, and a rule on a command says nothing about files.
func TestReadAndWriteDenied(t *testing.T) {
	cases := []struct {
		rule        Rule
		read, write bool
	}{
		{Rule{Effect: Deny, Tool: "write_file"}, false, true},
		{Rule{Effect: Deny, Tool: "read_file"}, true, false},
		{Rule{Effect: Deny, Tool: "*"}, true, true},
		{Rule{Effect: Deny, Tool: "*", Path: "a.txt"}, true, true},
		{Rule{Effect: Deny, Tool: "*", Path: "other.txt"}, false, false},
		{Rule{Effect: Deny, Tool: "shell", Command: "rm *"}, false, false},
		{Rule{Effect: Allow, Tool: "*"}, false, false},
	}
	root := t.TempDir()
	for _, c := range cases {
		b := NewBroker(NewPolicy(root, filepath.Join(root, "data")), func(string, event.Type, any) {})
		b.SetRules(crossingRules{c.rule}, nil)
		path := filepath.Join(root, "a.txt")
		if got := b.ReadDenied("s", root, path); got != c.read {
			t.Errorf("%+v: ReadDenied = %v", c.rule, got)
		}
		if got := b.WriteDenied("s", root, path); got != c.write {
			t.Errorf("%+v: WriteDenied = %v", c.rule, got)
		}
	}
}

type crossingRules []Rule

func (r crossingRules) Rules(string) ([]Rule, error) { return r, nil }

// A plan's "always" option names the mode the agent goes on in. It is a choice about
// that plan, so it allows it and saves no rule that would approve the next plan.
func TestAPlanApprovedAlwaysSavesNoRule(t *testing.T) {
	b, _, _, root := setup(t)
	rules := &memRules{}
	b.SetRules(rules, rules)
	got := make(chan Decision, 1)
	go func() {
		got <- b.Request(context.Background(), Context{Mode: ModePlan, Root: root}, Request{SessionID: "s", Tool: "acp:switch_mode", Kind: KindSwitchMode,
			Options: []Option{{ID: "auto", Name: "Yes, and use auto mode", Kind: "allow_always"}, {ID: "no", Name: "No, keep planning", Kind: "reject_once"}}})
	}()
	for len(b.Pending()) == 0 {
		time.Sleep(time.Millisecond)
	}
	if err := b.Decide(b.Pending()[0].ID, "auto", "", ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if d := <-got; d.Outcome != Allowed || d.OptionID != "auto" || d.Persisted != nil || len(rules.global)+len(rules.session) != 0 {
		t.Errorf("decision = %+v, rules = %+v %+v", d, rules.global, rules.session)
	}
}

// SEC-003: a request offering two answers under one ID is refused, since the user's
// "Deny" could otherwise pick the allow that shares its name.
func TestTwoAnswersUnderOneIDAreRefused(t *testing.T) {
	b, rec, _, root := setup(t)
	req := Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: "make deploy", Options: []Option{
		{ID: "x", Name: "Allow", Kind: "allow_once"},
		{ID: "x", Name: "Deny", Kind: "reject_once"},
	}}
	d := decide(t, b, Context{Mode: ModeAsk, Root: root}, req, "")
	if d.Outcome != Denied || d.Actor != ActorPolicy || len(b.Pending()) != 0 {
		t.Errorf("decision = %+v", d)
	}
	if len(rec.events) == 0 {
		t.Error("the refusal was not recorded")
	}
}

// An external agent's read, search or think request that names no path was allowed as
// a read inside the project, whatever its tool read, with rules or without (issue 079).
// Its tool runs in its own process and names what it touches only if it chooses to, so
// with no path there is nothing to say it stays inside: the user decides. A call the
// app runs itself, such as the built-in to-do list, is allowed as before, and so is an
// agent's read that names a file inside.
func TestAnAgentsReadThatNamesNothingAsks(t *testing.T) {
	b, _, _, root := setup(t)
	tools := map[Kind]string{KindRead: "read_file", KindSearch: "grep", KindThink: "acp:think"}
	for _, broken := range []bool{false, true} {
		rules := &memRules{}
		if broken {
			rules.err = errors.New("rules.yaml: bad YAML")
		}
		b.SetRules(rules, rules)
		for kind, tool := range tools {
			agents := Request{SessionID: "s", Tool: tool, Kind: kind, External: true}
			for _, mode := range []Mode{ModeAsk, ModeAcceptEdits, ModePlan, ModeAuto} {
				if d, decided := b.evaluate(Context{Mode: mode, Root: root}, agents); decided {
					t.Errorf("broken rules %v: %s naming nothing in %s mode: %+v", broken, kind, mode, d)
				}
			}
			named := agents
			named.Paths = []string{filepath.Join(root, "a.go")}
			if d, decided := b.evaluate(Context{Mode: ModeAsk, Root: root}, named); !decided || d.Outcome != Allowed {
				t.Errorf("broken rules %v: %s naming a file inside: %+v, %v", broken, kind, d, decided)
			}
			own := Request{SessionID: "s", Tool: "todo_write", Kind: kind}
			if d, decided := b.evaluate(Context{Mode: ModeAsk, Root: root}, own); !decided || d.Outcome != Allowed {
				t.Errorf("broken rules %v: the app's own %s naming nothing: %+v, %v", broken, kind, d, decided)
			}
		}
	}
}
