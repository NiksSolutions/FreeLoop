package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// Review finding: a read the policy allowed without asking left an
// approval that let any number of writes to the file through, even in
// plan mode. An approval now covers only its own kind, and a write spends
// it.
func TestApprovalCoversOnlyItsKind(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	file := filepath.Join(root, "package.json")
	os.WriteFile(file, []byte("{}"), 0o644)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	broker := permission.NewBroker(policy, func(string, event.Type, any) {})
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: func(event.Type, any) {}}, env: env, mode: permission.ModePlan, terms: map[string]*terminal{}}
	allow := []sdk.PermissionOption{{OptionId: "ok", Kind: sdk.PermissionOptionKindAllowOnce, Name: "ok"}}
	read := sdk.ToolKindRead
	if _, err := s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{ToolCallId: "t1", Kind: sdk.PatchSet(read), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: file}})},
		Options:  allow,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteTextFile(context.Background(), sdk.WriteTextFileRequest{Path: file, Content: "changed"}); err == nil {
		t.Error("a read's approval let a write through in plan mode")
	}
	if b, _ := os.ReadFile(file); string(b) != "{}" {
		t.Errorf("file = %q", b)
	}

	// An edit approval covers one write.
	s.mode = permission.ModeAcceptEdits
	edit := sdk.ToolKindEdit
	s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{ToolCallId: "t2", Kind: sdk.PatchSet(edit), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: file}})},
		Options:  allow,
	})
	if !s.covered(&s.conversation, []permission.Kind{permission.KindEdit}, env.Resolve(file), "", true) {
		t.Fatal("the edit's approval does not cover its write")
	}
	if s.covered(&s.conversation, []permission.Kind{permission.KindEdit}, env.Resolve(file), "", true) {
		t.Error("the edit's approval covered a second write")
	}
}

// given is a call's raw input as the library keeps it.
func given(input any) sdk.Patch[json.RawMessage] {
	b, _ := json.Marshal(input)
	return sdk.PatchSet(json.RawMessage(b))
}

// metaWith is a message's _meta with these values.
func metaWith(values map[string]any) sdk.Meta {
	meta, err := sdk.NewMeta(values)
	if err != nil {
		panic(err)
	}
	return meta
}

// shortener stands in for a token optimizer that rewrote one command, for an agent
// whose hook said it runs it in dir.
type shortener struct{ made, original, dir string }

func (o shortener) Rewrite(context.Context, string, bool) harness.Rewrite { return harness.Rewrite{} }
func (o shortener) Original(command string) (string, string, bool) {
	if command == o.made {
		return o.original, "Short", true
	}
	return "", "", false
}
func (o shortener) Folder(command string) string {
	if command == o.made {
		return o.dir
	}
	return ""
}

// An agent asks about the command its hook gave it. The user and the rules decide
// about what the model wrote, and a read-only one does not need asking (HRN-019).
func TestRewrittenCommandIsJudgedAsWritten(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var asked []string
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) {
		if typ != event.PermissionRequested {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		b, _ := json.Marshal(data)
		asked = append(asked, string(b))
	})
	var updates []map[string]any
	emit := func(typ event.Type, data any) {
		if m, ok := data.(map[string]any); ok && typ == event.ToolCallUpdate {
			updates = append(updates, m)
		}
	}
	made := `export PATH=/x:"$PATH"; short git status`
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: emit, Optimizer: shortener{made, "git status", root}}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
	options := []sdk.PermissionOption{
		{OptionId: "ok", Kind: sdk.PermissionOptionKindAllowOnce, Name: "ok"},
		{OptionId: "no", Kind: sdk.PermissionOptionKindRejectOnce, Name: "no"},
	}
	execute := sdk.ToolKindExecute
	title := made
	res, err := s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{ToolCallId: "t1", Kind: sdk.PatchSet(execute), Title: sdk.PatchSet(title), RawInput: given(map[string]any{"command": made})},
		Options:  options,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome.Selected == nil || res.Outcome.Selected.OptionId != "ok" {
		t.Errorf("a read-only command was not allowed: %+v", res.Outcome)
	}
	if len(asked) != 0 {
		t.Errorf("a read-only command asked: %v", asked)
	}
	if len(updates) != 1 || updates[0]["via"] != "Short" || updates[0]["toolCallId"] != "t1" {
		t.Errorf("updates = %+v", updates)
	}

	// The same rewrite of a command that writes asks, and shows what the model wrote.
	s.p.Optimizer = shortener{made, "git push", root}
	done := make(chan sdk.RequestPermissionResponse, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		res, _ := s.RequestPermission(ctx, sdk.RequestPermissionRequest{
			ToolCall: sdk.ToolCallUpdate{ToolCallId: "t2", Kind: sdk.PatchSet(execute), Title: sdk.PatchSet(title), RawInput: given(map[string]any{"command": made})},
			Options:  options,
		})
		done <- res
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(asked)
		mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a command that writes did not ask")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	request := asked[0]
	mu.Unlock()
	if !strings.Contains(request, "git push") || strings.Contains(request, "short git") {
		t.Errorf("the request shows the rewrite: %s", request)
	}
	cancel()
	<-done
	if len(updates) != 1 {
		t.Errorf("a command that was not allowed got a note: %+v", updates)
	}

	// In a folder that is a repository the project brought, git would start what its settings
	// name, so the agent's question about it is the user's to answer (review of 2026-12-30).
	lib := filepath.Join(root, "vendor", "lib")
	os.MkdirAll(filepath.Join(lib, "objects"), 0o755)
	os.WriteFile(filepath.Join(lib, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	s.p.Optimizer = shortener{made, "git status", lib}
	ended, end := context.WithCancel(context.Background())
	end() // a question ends at once
	res, err = s.RequestPermission(ended, sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{ToolCallId: "t4", Kind: sdk.PatchSet(execute), Title: sdk.PatchSet(title), RawInput: given(map[string]any{"command": made})},
		Options:  options,
	})
	mu.Lock()
	n := len(asked)
	asked = asked[:1]
	mu.Unlock()
	if err != nil || n != 2 || res.Outcome.Selected != nil && res.Outcome.Selected.OptionId == "ok" {
		t.Errorf("git status in a repository of the project's: asked %d times, %+v, %v", n-1, res.Outcome, err)
	}

	// What an optimizer did not make is judged as it stands.
	other := "short git status"
	s.p.Optimizer = shortener{made, "git status", root}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go func() {
		s.RequestPermission(ctx2, sdk.RequestPermissionRequest{
			ToolCall: sdk.ToolCallUpdate{ToolCallId: "t3", Kind: sdk.PatchSet(execute), Title: sdk.PatchSet(other), RawInput: given(map[string]any{"command": other})},
			Options:  options,
		})
	}()
	deadline = time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(asked)
		mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a command no optimizer made was let through")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Issue 121: with a token optimizer on, a rewritten read of a protected or secret file
// asks, whether it reaches the file from the folder the agent's shell is in, through a
// path attached to an option, or through git's HEAD:.env; ordinary reads in the project
// do not. While a deny rule names a path every rewritten command asks, and a shell deny
// rule refuses what it names (HRN-019, SEC-003, SEC-017).
func TestRewrittenReadsThatAsk(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	sub := filepath.Join(root, "sub")
	os.MkdirAll(sub, 0o755)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o755)
	key := filepath.Join(home, ".ssh", "id_ed25519")
	os.WriteFile(key, []byte("key"), 0o600)
	os.WriteFile(filepath.Join(root, ".env"), []byte("TOKEN=x"), 0o644)
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main"), 0o644)
	os.Symlink(key, filepath.Join(sub, "key"))
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	execute := sdk.ToolKindExecute
	options := []sdk.PermissionOption{
		{OptionId: "ok", Kind: sdk.PermissionOptionKindAllowOnce, Name: "ok"},
		{OptionId: "no", Kind: sdk.PermissionOptionKindRejectOnce, Name: "no"},
	}
	// answer runs the agent's request for the rewrite of original, which its hook said
	// it runs in dir, and says what became of it. The turn is stopped already, so a
	// question ends at once.
	answer := func(rules []permission.Rule, original, dir string) string {
		var mu sync.Mutex
		asked := false
		broker := permission.NewBroker(policy, func(_ string, typ event.Type, _ any) {
			mu.Lock()
			defer mu.Unlock()
			asked = asked || typ == event.PermissionRequested
		})
		saved := &savedRules{rules: rules}
		broker.SetRules(saved, saved)
		made := `export PATH=/x:"$PATH"; short ` + original
		s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: func(event.Type, any) {}, Optimizer: shortener{made, original, dir}}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, err := s.RequestPermission(ctx, sdk.RequestPermissionRequest{
			ToolCall: sdk.ToolCallUpdate{ToolCallId: "t", Kind: sdk.PatchSet(execute), Title: sdk.PatchSet(made), RawInput: given(map[string]any{"command": made})},
			Options:  options,
		})
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case asked:
			return "asks"
		case res.Outcome.Selected != nil && res.Outcome.Selected.OptionId == "ok":
			return "allows"
		case res.Outcome.Selected != nil && res.Outcome.Selected.OptionId == "no":
			return "refuses"
		}
		return fmt.Sprintf("%+v", res.Outcome)
	}
	for _, c := range []struct{ line, dir, want string }{
		{"cat main.go", root, "allows"},
		{"git status", sub, "allows"},
		{"git show HEAD:main.go", root, "allows"},
		// From the folder the agent's shell is in, or one it did not say.
		{"cat key", sub, "asks"},
		{"git status", "", "asks"},
		// A path attached to an option.
		{"grep -f.env pattern", root, "asks"},
		{"grep -rf.env x", root, "asks"},
		{"rg -f.env x", root, "asks"},
		{"rg --file=.env x", root, "asks"},
		{"cat -- .env", root, "asks"},
		{"sed -f.env", root, "asks"},
		{"awk -f.env", root, "asks"},
		// A file in a commit or the index.
		{"git show HEAD:.env", root, "asks"},
		{"git show :.env", root, "asks"},
		{"git cat-file -p HEAD:.env", root, "asks"},
		{"git log -p -- .env", root, "asks"},
		{"git diff HEAD -- .env", root, "asks"},
	} {
		if got := answer(nil, c.line, c.dir); got != c.want {
			t.Errorf("%q in %q: %s, want %s", c.line, c.dir, got, c.want)
		}
	}
	denyEnv := []permission.Rule{{Effect: permission.Deny, Tool: "read_file", Path: ".env", Scope: permission.ScopeGlobal}}
	for _, line := range []string{"cat main.go", "git show HEAD:main.go", "git status"} {
		if got := answer(denyEnv, line, root); got != "asks" {
			t.Errorf("%q with a path denied: %s, want it to ask", line, got)
		}
	}
	denyShow := []permission.Rule{{Effect: permission.Deny, Tool: "shell", Command: "git show *", Scope: permission.ScopeGlobal}}
	if got := answer(denyShow, "git show HEAD:main.go", root); got != "refuses" {
		t.Errorf("git show denied by a rule: %s", got)
	}
}

// An update naming a rewrite shows what the model wrote, and which optimizer ran it.
func TestShowOriginal(t *testing.T) {
	s := &session{p: harness.Params{Optimizer: shortener{"short ls", "ls", ""}}}
	m := map[string]any{"rawInput": map[string]any{"command": "short ls"}, "title": "short ls"}
	s.showOriginal(m)
	if m["title"] != "ls" || m["via"] != "Short" || m["rawInput"].(map[string]any)["command"] != "ls" {
		t.Errorf("m = %+v", m)
	}
	m = map[string]any{"rawInput": map[string]any{"command": "pwd"}, "title": "pwd"}
	s.showOriginal(m)
	if m["title"] != "pwd" || m["via"] != nil {
		t.Errorf("m = %+v", m)
	}
}

// Only what the agent listed can be chosen: its mode, which could loosen the app's
// permissions, stays out of reach even when it offers one (SEC-003).
func TestOnlyListedOptionsCanBeChosen(t *testing.T) {
	raw := []byte(`[{"id":"mode","category":"mode","type":"select","currentValue":"default","options":[{"value":"bypassPermissions","name":"Bypass"}]},
		{"id":"model","name":"Model","category":"model","type":"select","currentValue":"a","options":[{"value":"a","name":"A"}]}]`)
	s := &session{preset: config.HarnessPreset{Name: "Agent"}, options: harness.ParseOptions(raw)}
	if err := s.SetOption(context.Background(), "mode", "bypassPermissions"); err == nil {
		t.Error("the agent's mode could be set")
	}
	if err := s.SetOption(context.Background(), "model", "unlisted"); err == nil {
		t.Error("an unlisted model could be set")
	}
	if got := s.Options(); len(got) != 1 || got[0].ID != "model" {
		t.Errorf("options = %+v", got)
	}
}

// Stopping a turn ends what it was waiting on. The request's own context is the
// connection's and outlives the turn, so the card stayed and a later Allow still
// answered the agent.
func TestStoppingATurnEndsItsApprovals(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, _ := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: rec.emit}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
	turn, stop := context.WithCancel(context.Background())
	defer stop()
	s.mu.Lock()
	s.turn = turn
	s.mu.Unlock()

	got := make(chan sdk.RequestPermissionResponse, 1)
	go func() {
		res, err := s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{
			ToolCall: sdk.ToolCallUpdate{ToolCallId: "t", Title: sdk.PatchSet("Edit"), Kind: sdk.PatchSet(sdk.ToolKindEdit)},
			Options:  []sdk.PermissionOption{{OptionId: "yes", Name: "Allow", Kind: sdk.PermissionOptionKindAllowOnce}},
		})
		if err != nil {
			t.Error(err)
		}
		got <- res
	}()
	for len(broker.Pending()) == 0 {
		time.Sleep(time.Millisecond)
	}
	stop()
	select {
	case res := <-got:
		if res.Outcome.Cancelled == nil {
			t.Errorf("outcome = %+v", res.Outcome)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the request outlived its turn")
	}
	if p := broker.Pending(); len(p) != 0 {
		t.Errorf("still waiting: %+v", p)
	}
}

// SES-003: an agent that cannot load its session gets the conversation in its next
// prompt, and only that one.
func TestAnAgentThatCannotLoadGetsARecap(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1"}}}
	got, err := h.NewSession(context.Background(), harness.Params{
		SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit,
		ExternalID: "old", Recap: func() string { return "the story so far" },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	s := got.(*session)
	if !strings.Contains(rec.text(event.Notice), "recap") {
		t.Errorf("notice: %s", rec.text(event.Notice))
	}
	// A message the agent never had does not use it up.
	if _, err := s.Prompt(context.Background(), harness.Prompt{Text: "look", Images: []provider.Image{{Name: "a.png", MediaType: "image/png"}}}); err == nil {
		t.Error("an agent that reads no images took one")
	}
	if r := s.takeRecap(); r != "the story so far" {
		t.Errorf("recap = %q", r)
	}
	if r := s.takeRecap(); r != "" {
		t.Errorf("a second recap = %q", r)
	}
}

// GUI-028: an agent's limits, from a report captured from Claude Code on 2026-11-03,
// whose 0.11 and 0.2 were what /usage printed as 11% and 20%.
func TestAgentLimits(t *testing.T) {
	rec := &recorder{}
	s := &session{p: harness.Params{SessionID: "x", Emit: rec.emit}, preset: config.HarnessPreset{Name: "Claude Code", Skills: config.SkillsClaudePlugin}, mode: permission.ModeAsk}
	params := json.RawMessage(`{"message":{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1793761200,"rateLimitType":"five_hour","overageStatus":"rejected","overageDisabledReason":"org_level_disabled","isUsingOverage":false,"unifiedWindows":{"five_hour":{"utilization":0.11,"resetsAt":1793761200,"status":"allowed"},"seven_day":{"utilization":0.2,"resetsAt":1794286800,"status":"allowed"}}}}}`)
	for range 2 {
		if _, err := s.HandleExtensionMethod(context.Background(), sdkMessageMethod, params); err != nil {
			t.Fatal(err)
		}
	}
	var got []event.LimitData
	for _, e := range rec.events {
		if e.Type == event.LimitUpdate {
			var d event.LimitData
			json.Unmarshal(e.Data, &d)
			got = append(got, d)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d reports recorded for two that were the same", len(got))
	}
	w := got[0].Windows
	if got[0].Source != "Claude Code" || len(w) != 2 {
		t.Fatalf("%+v", got[0])
	}
	if w[0].ID != "five_hour" || w[0].Label != "5-hour limit" || w[0].ResetsAt != 1793761200 || w[0].Status != "allowed" || w[0].UsedPercent < 10.9 || w[0].UsedPercent > 11.1 {
		t.Errorf("first window: %+v", w[0])
	}
	if w[1].ID != "seven_day" || w[1].UsedPercent < 19.9 || w[1].UsedPercent > 20.1 {
		t.Errorf("second window: %+v", w[1])
	}
	// A status, an unnamed window, and what cannot be shown.
	one := 1.0
	next := limitWindows(&sdkRateLimit{UnifiedWindows: map[string]sdkLimitWindow{
		"seven_day_opus": {Utilization: &one, ResetsAt: 5, Status: "rejected"},
		"no_figure":      {ResetsAt: 5},
		"no_reset":       {Utilization: &one},
	}})
	if len(next) != 1 || next[0].Label != "Seven day opus limit" || next[0].Status != "rejected" || next[0].UsedPercent != 100 {
		t.Errorf("%+v", next)
	}
	// A report with nothing in it does not end a session.
	s.reportLimits(nil)
	s.reportLimits(&sdkRateLimit{})
}

// PRV-008: a process that continues a saved session gets a first result that holds the
// turns before it too (Claude Agent SDK 0.3.355), which were recorded when they ran, so
// they are not added again; later results add only what no message showed. A result
// with nothing in it, as a crash's may be, is not taken for the turns before, and a
// 1M-context row counts with its model's.
func TestUsageAfterALoad(t *testing.T) {
	rec := &recorder{}
	s := &session{p: harness.Params{SessionID: "x", Emit: rec.emit}, preset: config.HarnessPreset{Name: "Claude Code", Skills: config.SkillsClaudePlugin}, mode: permission.ModeAsk}
	s.calls.carried = true
	send := func(msg string) {
		t.Helper()
		if _, err := s.HandleExtensionMethod(context.Background(), sdkMessageMethod, json.RawMessage(`{"message":`+msg+`}`)); err != nil {
			t.Fatal(err)
		}
	}
	call := func(id string, in, out int) string {
		return fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":%q,"model":"claude-opus-5-6","usage":{"input_tokens":%d,"output_tokens":%d}}}`, id, in, out)
	}
	result := func(in, out, in1m int) string {
		return fmt.Sprintf(`{"type":"result","modelUsage":{"claude-opus-5-6":{"inputTokens":%d,"outputTokens":%d},"claude-opus-5-6[1m]":{"inputTokens":%d}}}`, in, out, in1m)
	}
	send(result(0, 0, 0))
	send(call("a", 10, 5))
	send(result(910, 505, 100)) // 1000 in and 500 out before the load
	send(call("b", 20, 7))
	send(result(935, 520, 105)) // 10 in and 8 out that no message showed
	var adjust []event.UsageData
	calls := 0
	for _, e := range rec.events {
		if e.Type != event.UsageUpdate {
			continue
		}
		var d event.UsageData
		json.Unmarshal(e.Data, &d)
		if d.Adjustment {
			adjust = append(adjust, d)
		} else {
			calls++
		}
	}
	want := []event.UsageData{{InputTokens: 10, OutputTokens: 8, Model: "claude-opus-5-6", Adjustment: true}}
	if calls != 2 || !slices.Equal(adjust, want) {
		t.Errorf("%d calls, adjustments %+v, want %+v", calls, adjust, want)
	}
}

// HRN-005, issue 146: Stop ends the turn of an agent that no longer reads what it is sent.
// The message itself still waits in the pipe then, and the cancel behind it.
func TestStopEndsTheTurnOfAnAgentThatReadsNothing(t *testing.T) {
	old := cancelWait
	cancelWait = 300 * time.Millisecond
	defer func() { cancelWait = old }()
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1", acptest.DeafVar: "1"}}}
	hs, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit})
	if err != nil {
		t.Fatal(err)
	}
	s := hs.(*session)
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type ended struct {
		stop harness.StopReason
		err  error
	}
	done := make(chan ended, 1)
	go func() {
		stop, err := s.Prompt(ctx, harness.Prompt{Text: strings.Repeat("more than the pipe holds\n", 1<<16)})
		done <- ended{stop, err}
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case e := <-done:
		if e.stop != harness.StopCancelled || !errors.Is(e.err, harness.ErrAgentExited) {
			t.Errorf("the turn ended %s, %v", e.stop, e.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Stop did not end the turn")
	}
	select {
	case <-s.conn.Done():
	case <-time.After(5 * time.Second):
		t.Error("the agent is still running")
	}
}

// A turn the agent did not end after a cancel is ended by stopping the agent: it
// would go on working under a turn recorded as over. The transcript says the agent
// was stopped, and a request arriving late is refused, not shown.
func TestAnAgentThatIgnoresCancelIsStopped(t *testing.T) {
	old := cancelWait
	cancelWait = 300 * time.Millisecond
	defer func() { cancelWait = old }()
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1"}}}
	hs, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit})
	if err != nil {
		t.Fatal(err)
	}
	s := hs.(*session)
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for !strings.Contains(rec.text(event.AgentMessageChunk), "hanging") {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	stop, err := s.Prompt(ctx, harness.Prompt{Text: "HANG"})
	if stop != harness.StopCancelled || !errors.Is(err, harness.ErrAgentExited) {
		t.Fatalf("stop = %q, err = %v", stop, err)
	}
	if !strings.Contains(rec.text(event.Notice), "did not stop when asked") {
		t.Errorf("no notice: %s", rec.text(event.Notice))
	}
	select {
	case <-s.conn.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the agent is still running")
	}

	// A request that comes after the turn was recorded as ended is refused.
	res, err := s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{ToolCallId: "late", Title: sdk.PatchSet("Edit"), Kind: sdk.PatchSet(sdk.ToolKindEdit)},
		Options:  []sdk.PermissionOption{{OptionId: "yes", Name: "Allow", Kind: sdk.PermissionOptionKindAllowOnce}},
	})
	if err != nil || res.Outcome.Cancelled == nil {
		t.Errorf("late request: %+v, %v", res.Outcome, err)
	}
	if p := broker.Pending(); len(p) != 0 {
		t.Errorf("a late request was shown: %+v", p)
	}
}

// agentRequests is a session in mode with the broker it asks, for the requests an agent
// sends with session/request_permission.
func agentRequests(t *testing.T, mode permission.Mode, rules []permission.Rule) (*session, *permission.Broker, string) {
	t.Helper()
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	broker := permission.NewBroker(policy, func(string, event.Type, any) {})
	saved := &savedRules{rules: rules}
	broker.SetRules(saved, saved)
	return &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: func(event.Type, any) {}}, env: env, mode: mode, terms: map[string]*terminal{}}, broker, root
}

var allowOrNot = []sdk.PermissionOption{
	{OptionId: "ok", Kind: sdk.PermissionOptionKindAllowOnce, Name: "ok"},
	{OptionId: "no", Kind: sdk.PermissionOptionKindRejectOnce, Name: "no"},
}

// answered runs an agent's request and says whether the user was asked, answering "no"
// if so, and which option the agent got.
func answered(t *testing.T, s *session, broker *permission.Broker, tc sdk.ToolCallUpdate) (asked bool, option string) {
	t.Helper()
	return answeredRequest(t, s, broker, sdk.RequestPermissionRequest{ToolCall: tc})
}

// answeredRequest is answered for a whole request, whose options are allowOrNot.
func answeredRequest(t *testing.T, s *session, broker *permission.Broker, r sdk.RequestPermissionRequest) (asked bool, option string) {
	t.Helper()
	r.Options = allowOrNot
	got := make(chan sdk.RequestPermissionResponse, 1)
	go func() {
		res, err := s.RequestPermission(context.Background(), r)
		if err != nil {
			t.Error(err)
		}
		got <- res
	}()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case res := <-got:
			if res.Outcome.Selected == nil {
				return asked, ""
			}
			return asked, string(res.Outcome.Selected.OptionId)
		case <-deadline:
			t.Fatal("the request neither settled nor asked")
		case <-time.After(time.Millisecond):
		}
		if p := broker.Pending(); len(p) == 1 && !asked {
			asked = true
			if err := broker.Decide(p[0].ID, "no", "", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// An agent's read, search or think request that names no location was allowed as a read
// inside the project, whatever its tool read (issue 079). It asks now; one that names a
// file inside is allowed as before.
func TestAnAgentsReadThatNamesNoLocationAsks(t *testing.T) {
	for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModePlan} {
		s, broker, root := agentRequests(t, mode, nil)
		for _, kind := range []sdk.ToolKind{sdk.ToolKindRead, sdk.ToolKindSearch, sdk.ToolKindThink} {
			if asked, _ := answered(t, s, broker, sdk.ToolCallUpdate{ToolCallId: "t1", Kind: sdk.PatchSet(kind), Title: sdk.PatchSet("Search")}); !asked {
				t.Errorf("%s mode: %s naming nothing was not asked about", mode, kind)
			}
			inside := sdk.ToolCallUpdate{ToolCallId: "t2", Kind: sdk.PatchSet(kind), Title: sdk.PatchSet("Read"), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: filepath.Join(root, "a.go")}})}
			if asked, option := answered(t, s, broker, inside); asked || option != "ok" {
				t.Errorf("%s mode: %s naming a file inside: asked %v, %q", mode, kind, asked, option)
			}
		}
	}
}

// Codex gives its command as a list of words. The client read only a string, so the
// broker had no command, and an allow rule or bypass mode let `git push` past a rule
// denying it (issue 079). A list is read as the line it runs; a shape still unknown
// counts as hiding its command while a shell deny rule exists.
func TestAnAgentsCommandInAnotherShape(t *testing.T) {
	rules := []permission.Rule{
		{Effect: permission.Deny, Tool: "shell", Command: "git push *", Scope: permission.ScopeGlobal},
		{Effect: permission.Allow, Tool: "shell", Scope: permission.ScopeGlobal},
	}
	execute := sdk.ToolKindExecute
	for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeBypass} {
		s, broker, _ := agentRequests(t, mode, rules)
		for _, c := range []struct {
			input map[string]any
			want  string
			// asks is whether ask mode puts it to the user: what the rules can read they
			// decide, and what they cannot is asked about, never allowed by a rule.
			asks bool
		}{
			{map[string]any{"command": []any{"git", "push", "origin"}}, "no", false},
			{map[string]any{"command": []any{"/bin/zsh", "-lc", "git push origin"}}, "no", false},
			{map[string]any{"command": []any{"git", "status"}}, "ok", false},
			{map[string]any{"command": "git status"}, "ok", false},
			{map[string]any{"cmd": "git push"}, "no", true},
			{map[string]any{"command": []any{"git", 5}}, "no", true},
			{map[string]any{"command": []any{}}, "no", true},
		} {
			asked, option := answered(t, s, broker, sdk.ToolCallUpdate{ToolCallId: "t", Kind: sdk.PatchSet(execute), Title: sdk.PatchSet("Run"), RawInput: given(c.input)})
			if option != c.want || asked != (c.asks && mode == permission.ModeAsk) {
				t.Errorf("%s mode: %v: got %q, asked %v", mode, c.input, option, asked)
			}
		}
	}
}

// HRN-023: an agent's question about a tool of the app's own helper server is not put
// to the user, who is asked by the engine when the tool starts a helper; it is judged
// as a think call, so a deny rule for the tool still refuses it. Claude Code marks
// such a question in _meta.claudeCode, Codex by is_mcp_tool_approval on a call it
// reported as mcp.<server>.<tool>. Without the app's own server, or for another
// server, the question is asked as any.
func TestTheAppsOwnHelperToolsAreNotAskedAbout(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var asked []string
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) {
		if typ == event.PermissionRequested {
			mu.Lock()
			b, _ := json.Marshal(data)
			asked = append(asked, string(b))
			mu.Unlock()
		}
	})
	own := []harness.MCPServerSpec{{Name: harness.HelperServer, Transport: "stdio", Command: "freeloop", Own: true}}
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: func(event.Type, any) {}, MCPServers: own}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
	options := []sdk.PermissionOption{
		{OptionId: "ok", Kind: sdk.PermissionOptionKindAllowOnce, Name: "ok"},
		{OptionId: "no", Kind: sdk.PermissionOptionKindRejectOnce, Name: "no"},
	}
	other, execute := sdk.ToolKindOther, sdk.ToolKindExecute
	claude := func(server, tool string) sdk.RequestPermissionRequest {
		title := tool
		return sdk.RequestPermissionRequest{Options: options, ToolCall: sdk.ToolCallUpdate{
			ToolCallId: "c1", Kind: sdk.PatchSet(other), Title: sdk.PatchSet(title), RawInput: given(map[string]any{"prompt": "Look around."}),
			Meta: sdk.PatchSet(metaWith(map[string]any{"claudeCode": map[string]any{"toolName": "mcp__" + server + "__" + tool, "mcpServer": map[string]any{"name": server, "source": "client"}}})),
		}}
	}
	// Codex reports the call first, then asks about it by its ID.
	s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: "s1", Update: sdk.StartToolCall("x1", "mcp."+harness.HelperServer+".start_helper", sdk.WithStartKind(execute))})
	codex := sdk.RequestPermissionRequest{Options: options, Meta: metaWith(map[string]any{"is_mcp_tool_approval": true}), ToolCall: sdk.ToolCallUpdate{ToolCallId: "x1", Kind: sdk.PatchSet(execute)}}

	answered := func(r sdk.RequestPermissionRequest) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		res, err := s.RequestPermission(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome.Selected != nil {
			return string(res.Outcome.Selected.OptionId)
		}
		return "cancelled"
	}
	if got := answered(claude(harness.HelperServer, "start_helper")); got != "ok" {
		t.Errorf("Claude Code's question about start_helper: %s", got)
	}
	if got := answered(codex); got != "ok" {
		t.Errorf("Codex's question about start_helper: %s", got)
	}
	mu.Lock()
	if len(asked) != 0 {
		t.Errorf("the user was asked: %v", asked)
	}
	mu.Unlock()

	// Another server's tool, and the app's when it gave the session no server of its
	// own, are asked about: the test's context ends the question.
	if got := answered(claude("deploy", "start_helper")); got != "cancelled" {
		t.Errorf("another server's tool: %s", got)
	}
	s.p.MCPServers = []harness.MCPServerSpec{{Name: harness.HelperServer, Transport: "stdio", Command: "x"}}
	if got := answered(claude(harness.HelperServer, "start_helper")); got != "cancelled" {
		t.Errorf("a user's server of the same name: %s", got)
	}
	mu.Lock()
	if len(asked) != 2 {
		t.Errorf("asked %d times, not 2", len(asked))
	}
	mu.Unlock()

	// A deny rule for the tool refuses it.
	s.p.MCPServers = own
	rules := &savedRules{rules: []permission.Rule{{Effect: permission.Deny, Tool: "mcp__" + harness.HelperServer + "__*", Scope: permission.ScopeGlobal}}}
	broker.SetRules(rules, rules)
	if got := answered(claude(harness.HelperServer, "start_helper")); got != "no" {
		t.Errorf("under a deny rule: %s", got)
	}
}

// SEC-003, SEC-005: a path is judged where the agent opens it. On Windows one may leave out its
// drive, \Users\me\x or /Users/me/x, and was taken for a file in the project (found
// 2026-12-29): accept-edits mode let an edit of it through unasked, and a deny rule for it did
// not hold. Elsewhere there is no drive to leave out.
func TestAPathWithoutItsDriveIsJudgedWhereItIs(t *testing.T) {
	bare := func(p string) string { return strings.TrimPrefix(p, filepath.VolumeName(p)) }
	spelled := map[string]func(string) string{
		"without its drive": bare,
		"with slashes":      func(p string) string { return filepath.ToSlash(bare(p)) },
	}
	if runtime.GOOS == "windows" {
		spelled["as Git Bash does"] = func(p string) string { return "/" + strings.ToLower(p[:1]) + filepath.ToSlash(bare(p)) }
		spelled["with the drive's folder in capitals"] = func(p string) string { return "/" + strings.ToUpper(p[:1]) + filepath.ToSlash(bare(p)) }
	}
	call := func(kind sdk.ToolKind, p string) sdk.ToolCallUpdate {
		return sdk.ToolCallUpdate{ToolCallId: "t1", Kind: sdk.PatchSet(kind), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: p}})}
	}
	for how, spell := range spelled {
		s, broker, root := agentRequests(t, permission.ModeAcceptEdits, nil)
		saved := &savedRules{}
		broker.SetRules(saved, saved)
		file := filepath.Join(filepath.Dir(root), "outside.txt")
		for _, kind := range []sdk.ToolKind{sdk.ToolKindEdit, sdk.ToolKindRead} {
			if _, option := answered(t, s, broker, call(kind, spell(file))); option != "no" {
				t.Errorf("%s: a call to %s %s was let through", how, kind, spell(file))
			}
		}
		if asked, option := answered(t, s, broker, call(sdk.ToolKindEdit, spell(filepath.Join(root, "inside.txt")))); asked || option != "ok" {
			t.Errorf("%s: an edit in the project was asked about: %v, answered %q", how, asked, option)
		}
		// Reading it is let through in bypass mode, but for a deny rule, which may leave the
		// drive out too.
		s.mode = permission.ModeBypass
		if asked, option := answered(t, s, broker, call(sdk.ToolKindRead, spell(file))); asked || option != "ok" {
			t.Errorf("%s: in bypass mode, asked %v and answered %q", how, asked, option)
		}
		for _, rule := range []string{filepath.ToSlash(file), filepath.ToSlash(bare(file)), filepath.ToSlash(bare(filepath.Dir(file))) + "/*.txt"} {
			saved.rules = []permission.Rule{denies("read_file", "", rule)}
			if asked, option := answered(t, s, broker, call(sdk.ToolKindRead, spell(file))); asked || option != "no" {
				t.Errorf("%s: with a deny rule for %s, asked %v and answered %q", how, rule, asked, option)
			}
		}
	}
}
