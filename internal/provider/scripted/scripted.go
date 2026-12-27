// Package scripted is a provider that plays a fixed script. Tests use it to
// drive the built-in harness without a network; development builds offer a
// demo script so the whole loop can be tried without an API key.
package scripted

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// Call is one scripted tool call.
type Call struct {
	Name  string
	Input any
	// Raw, when set, is the call's arguments as the model sent them, valid
	// JSON or not, as a call cut off at max_tokens comes.
	Raw string
}

// NoSteps starts a prompt that gets a plain answer and no tool calls, so a check can
// leave a session with a large context and no further call to compact it.
const NoSteps = "[no steps]"

// PlanPrompt starts a prompt that gets a plan to approve (present_plan, which the
// built-in agent offers in plan mode), then a short answer once it is decided. Each
// plan of a conversation has one step more than the one before.
const PlanPrompt = "[plan]"

// AskPrompt starts a prompt that gets questions for the user (ask_user), then the
// answers said back once they come.
const AskPrompt = "[ask]"

// HelpersPrompt starts a prompt that gets two helpers started at once (HRN-023), a
// wait for both, then what they said, as the wait returned it.
const HelpersPrompt = "[helpers]"

// helpersStep plays a session that starts two helpers and waits for them.
func helpersStep(msgs []provider.Message) (Step, bool) {
	prompt, pos := lastPrompt(msgs)
	if !strings.HasPrefix(prompt, HelpersPrompt) {
		return Step{}, false
	}
	switch pos {
	case 0:
		return Step{Text: "Two helpers look around at once.", Calls: []Call{
			{Name: "start_helper", Input: map[string]any{"description": "Read the notes", "prompt": HelperPrompt + " Read the notes."}},
			{Name: "start_helper", Input: map[string]any{"description": "Check the tests", "prompt": HelperPrompt + " Check the tests."}},
		}}, true
	case 1:
		return Step{Text: "Now I wait for both.", Calls: []Call{{Name: "wait_helpers", Input: map[string]any{}}}}, true
	}
	said := ""
	if last := msgs[len(msgs)-1]; len(last.Parts) > 0 && last.Parts[0].Type == provider.PartToolResult {
		said = last.Parts[0].Text
	}
	return Step{Text: "Both helpers are done. They said:\n\n" + said}, true
}

// CheckPrompt starts a prompt that gets a file with a wrong answer in it, answer.txt, for
// a project whose check looks for the right one (HRN-024). Told that the check failed, the
// agent writes the right answer, so the next check passes. CheckMarker in an issue's text
// makes the AFK session for it do the same.
const (
	CheckPrompt = "[check]"
	CheckMarker = "Its first answer is wrong."
)

// answer is the file CheckPrompt is about, saying n. 42 is right.
func answer(n string) Call {
	return Call{Name: "write_file", Input: map[string]any{"path": "answer.txt", "content": "The answer is " + n + ".\n"}}
}

// checkStep plays an agent whose work fails its project's check once (HRN-024). In an AFK
// run it commits the repair, as it did the work.
func checkStep(msgs []provider.Message) (Step, bool) {
	prompt, pos := lastPrompt(msgs)
	var steps []Step
	switch {
	case strings.HasPrefix(prompt, CheckPrompt):
		steps = []Step{{Text: "I'll write the answer down.", Calls: []Call{answer("41")}}, {Text: "Done: the answer is in answer.txt."}}
	case strings.HasPrefix(prompt, "Note from Freeloop") && strings.Contains(prompt, "this project has a check") && strings.Contains(prompt, "answer.txt"):
		steps = []Step{{Text: "The check is right: the answer is 42.", Calls: []Call{answer("42")}}}
		if saidBefore(msgs, "# Workflow stage: afk") {
			steps = append(steps,
				Step{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git add -A"}}}},
				Step{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git commit -q -m 'Correct the answer'"}}}})
		}
		steps = append(steps, Step{Text: "Corrected: answer.txt says 42 now."})
	case strings.HasPrefix(prompt, "Note from Freeloop") && strings.Contains(prompt, "this project has a check") && strings.Contains(prompt, "login.html"):
		// Showcase's login page, for the help's picture of a check.
		steps = []Step{
			{Text: "The check is right: neither field says what belongs in it. I'll give both a label.", Calls: []Call{{Name: "write_file", Input: map[string]any{
				"path": "login.html", "content": "<form method=post action=/login>\n  <label>Name <input name=name></label>\n  <label>Password <input name=password type=password></label>\n  <button>Sign in</button>\n</form>\n",
			}}}},
			{Text: "Both fields have a label now."},
		}
	default:
		return Step{}, false
	}
	if pos < len(steps) {
		return steps[pos], true
	}
	return Step{Text: "Done."}, true
}

// LimitMarker, in an issue's text, makes the agent's account reach a limit while the AFK
// session for it is half way, with its files written and nothing committed. It resets
// limitLasts later, and the session, told that it did, goes on where it was (WFL-005).
const (
	LimitMarker = "Its agent reaches a limit half way."
	limitLasts  = 5 * time.Second
)

// goneOn is a conversation as the agent takes it that was told to go on after a limit:
// without that message and the note about the turn before it, so that it goes on with the
// step it was refused. told says that it was.
func goneOn(msgs []provider.Message) (out []provider.Message, told bool) {
	for _, m := range msgs {
		if m.Role == provider.RoleUser && len(m.Parts) > 0 && strings.HasPrefix(m.Parts[0].Text, "Note from Freeloop") && strings.Contains(m.Parts[0].Text, "has reset since") {
			told = true
			if n := len(out); n > 0 && out[n-1].Role == provider.RoleAssistant && len(out[n-1].ToolCalls()) == 0 {
				out = out[:n-1]
			}
			continue
		}
		out = append(out, m)
	}
	return out, told
}

// saidBefore reports whether one of the messages starts with text.
func saidBefore(msgs []provider.Message, text string) bool {
	for _, m := range msgs {
		if m.Role == provider.RoleUser && len(m.Parts) > 0 && strings.HasPrefix(m.Parts[0].Text, text) {
			return true
		}
	}
	return false
}

// Step is one scripted model response.
type Step struct {
	Text  string
	Calls []Call
	// Stop overrides the stop reason; default tool_use with calls, else end_turn.
	Stop provider.StopReason
	// Limit refuses the call instead, since the account is at a limit that resets in so
	// long.
	Limit time.Duration
}

// Provider plays Steps. Which step answers a request follows from the
// request itself: the number of tool-result messages since the last user
// prompt. So one script serves any number of sessions and survives restarts.
type Provider struct {
	id    string
	steps []Step
	// effort makes its models say they take an effort.
	effort bool

	mu       sync.Mutex
	requests []provider.ChatRequest
}

// New returns a provider that answers with steps in order.
func New(id string, steps ...Step) *Provider {
	return &Provider{id: id, steps: steps}
}

func (p *Provider) ID() string          { return p.id }
func (p *Provider) Type() provider.Type { return provider.TypeScripted }

func (p *Provider) ListModels(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "scripted", DisplayName: "Scripted demo"}}, nil
}

func (p *Provider) Capabilities(string) provider.ModelCaps {
	return provider.ModelCaps{Source: provider.CapsStatic, Tools: true, ParallelTools: true, StableToolCallIDs: true, ContextWindow: 100_000, MaxOutput: 8_000, Effort: p.effort}
}

// WithEffort makes the provider's models say they take an effort, as a model with
// effort levels does.
func (p *Provider) WithEffort() *Provider {
	p.effort = true
	return p
}

// Requests returns every request received so far.
func (p *Provider) Requests() []provider.ChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.ChatRequest{}, p.requests...)
}

// position counts tool-result messages after the last prompt.
func position(msgs []provider.Message) int {
	n := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != provider.RoleUser {
			continue
		}
		if len(m.Parts) > 0 && m.Parts[0].Type == provider.PartToolResult {
			n++
			continue
		}
		break
	}
	return n
}

func (p *Provider) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()

	msgs, told := goneOn(req.Messages)
	i := position(msgs)
	step := Step{Text: "(The script has no more steps.)"}
	if i < len(p.steps) {
		step = p.steps[i]
	}
	if asksNoSteps(msgs) {
		step = Step{Text: "Noted."}
	}
	if s, ok := planStep(msgs); ok {
		step = s
	}
	if s, ok := askStep(msgs); ok {
		step = s
	}
	if s, ok := workflowStep(msgs, told); ok {
		step = s
	}
	if s, ok := helperStep(msgs); ok {
		step = s
	}
	if s, ok := helpersStep(msgs); ok {
		step = s
	}
	if s, ok := checkStep(msgs); ok {
		step = s
	}
	if step.Limit > 0 {
		return nil, &provider.LimitError{Source: "Demo", Label: "5-hour limit", Resets: time.Now().Add(step.Limit)}
	}
	input := inputTokens(req.Messages)
	turn := len(p.Requests())

	ch := make(chan provider.Event, 64)
	go func() {
		defer close(ch)
		send := func(ev provider.Event) bool {
			select {
			case ch <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}
		msg := provider.Message{Role: provider.RoleAssistant}
		if step.Text != "" {
			for _, w := range strings.SplitAfter(step.Text, " ") {
				if !send(provider.Event{Type: provider.EventTextDelta, Text: w}) {
					return
				}
			}
			msg.Parts = append(msg.Parts, provider.Part{Type: provider.PartText, Text: step.Text})
		}
		for n, c := range step.Calls {
			id := fmt.Sprintf("call_%d_%d", turn, n)
			input, err := json.Marshal(c.Input)
			if c.Raw != "" {
				input, err = []byte(c.Raw), nil
			}
			if err != nil {
				send(provider.Event{Type: provider.EventError, Err: err})
				return
			}
			if !send(provider.Event{Type: provider.EventToolCallStart, ToolCallID: id, ToolName: c.Name}) {
				return
			}
			msg.Parts = append(msg.Parts, provider.Part{Type: provider.PartToolUse, ToolCallID: id, ToolName: c.Name, Input: input})
		}
		stop := step.Stop
		if stop == "" {
			stop = provider.StopEndTurn
			if len(step.Calls) > 0 {
				stop = provider.StopToolUse
			}
		}
		if ctx.Err() != nil {
			send(provider.Event{Type: provider.EventError, Err: ctx.Err()})
			return
		}
		send(provider.Event{Type: provider.EventDone, Message: &msg, StopReason: stop,
			Usage: provider.Usage{InputTokens: input, OutputTokens: int64(len(step.Text)/4 + 10)}})
	}()
	return ch, nil
}

// askStep answers an AskPrompt: two questions while the prompt is the latest message,
// and the tool's result said back once it is answered.
func askStep(msgs []provider.Message) (Step, bool) {
	if len(msgs) == 0 {
		return Step{}, false
	}
	prompt := -1
	for i, m := range msgs {
		if m.Role == provider.RoleUser && len(m.Parts) > 0 && m.Parts[0].Type == provider.PartText {
			prompt = i
		}
	}
	if prompt < 0 || !strings.HasPrefix(msgs[prompt].Parts[0].Text, AskPrompt) {
		return Step{}, false
	}
	if prompt == len(msgs)-1 {
		questions := []map[string]any{
			{"question": "How should I estimate the tickets?", "header": "Order", "options": []map[string]any{
				{"label": "All at once", "description": "You paste all tickets first, then I estimate them together."},
				{"label": "One by one", "description": "I estimate each ticket as soon as you paste it."},
			}},
			{"question": "Which checks should run?", "header": "Checks", "multiSelect": true, "options": []map[string]any{
				{"label": "Tests"}, {"label": "Lint"}, {"label": "Types"},
			}},
		}
		return Step{Calls: []Call{{Name: "ask_user", Input: map[string]any{"questions": questions}}}}, true
	}
	last := msgs[len(msgs)-1]
	said := "nothing"
	for _, part := range last.Parts {
		if part.Type == provider.PartToolResult {
			said = part.Text
		}
	}
	return Step{Text: "Thanks. " + said}, true
}

// planStep answers a PlanPrompt: a plan while the prompt is the latest message, and a
// line of text once the plan has its answer.
func planStep(msgs []provider.Message) (Step, bool) {
	prompt := -1
	plans := 0
	for i, m := range msgs {
		if m.Role == provider.RoleUser && len(m.Parts) > 0 && m.Parts[0].Type == provider.PartText {
			prompt = i
		}
		for _, part := range m.Parts {
			if part.Type == provider.PartToolUse && part.ToolName == "present_plan" {
				plans++
			}
		}
	}
	if prompt < 0 || !strings.HasPrefix(msgs[prompt].Parts[0].Text, PlanPrompt) {
		return Step{}, false
	}
	if prompt != len(msgs)-1 {
		return Step{Text: "Understood."}, true
	}
	steps := []string{"Read the code", "Write the tests", "Change the code", "Ask before each change"}
	var b strings.Builder
	b.WriteString("# The plan\n\nWhat changes and why.\n\n")
	for i, s := range steps[:min(len(steps), plans+2)] {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s)
	}
	b.WriteString("\n## Checks\n\nThe tests pass.")
	return Step{Calls: []Call{{Name: "present_plan", Input: map[string]any{"plan": b.String()}}}}, true
}

// lastPrompt is the text of the latest user prompt, not a tool's result, and how many
// tool results came after it.
func lastPrompt(msgs []provider.Message) (string, int) {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role == provider.RoleUser && len(m.Parts) > 0 && m.Parts[0].Type == provider.PartText {
			return m.Parts[0].Text, position(msgs)
		}
	}
	return "", 0
}

var issueIn = regexp.MustCompile(`Your issue is (\S+?):`)

// askMarker, in an issue's text, makes the AFK session for it ask the user a question
// before it starts (ask_user, which asks in every mode), so the Board's card for it
// waits for the user. The sliced demo's first issue says it.
const askMarker = "Ask which name the work file should have before starting."

// ShareMarker, in an issue's text, makes the AFK session for it write work/shared.txt
// as well, with the issue's name: two such issues worked on at once conflict there,
// and the merge session for the second resolves it (WFL-007).
const ShareMarker = "It keeps its name in work/shared.txt."

// HelperMarker, in an issue's text, makes the AFK session for it start a helper
// first (HRN-023), told to ask the user before it looks around, so the run waits for a
// helper that is not done.
const HelperMarker = "A helper looks around first."

// HelperPrompt starts a prompt the scripted agent answers as a helper: it looks around,
// and with HelperAskFirst in the prompt it asks the user first, in a form, which asks
// in every mode.
const (
	HelperPrompt   = "# Helper:"
	HelperAskFirst = "Ask first."
)

// helperStep plays a helper's session (HRN-023).
func helperStep(msgs []provider.Message) (Step, bool) {
	prompt, pos := lastPrompt(msgs)
	if !strings.HasPrefix(prompt, HelperPrompt) {
		return Step{}, false
	}
	steps := []Step{{Text: "Looked around: nothing needs changing."}}
	if strings.Contains(prompt, HelperAskFirst) {
		steps = append([]Step{{Text: "One question first.", Calls: []Call{{Name: "ask_user", Input: map[string]any{"questions": []map[string]any{
			{"question": "Look around now?", "header": "Helper", "options": []map[string]any{{"label": "Look around"}, {"label": "Not now"}}},
		}}}}}}, steps...)
	}
	if pos < len(steps) {
		return steps[pos], true
	}
	return Step{Text: "Done."}, true
}

// LeaveMergeMarker, in an issue's text, makes the merge session for it end without
// merging.
const LeaveMergeMarker = "Leave its merge to a person."

var mergeOf = regexp.MustCompile("Run `git merge --no-edit (\\S+)`")

// mergeStep plays a merge session of a run of several issues at once (WFL-007): it
// merges the issue's branch, and, for issues that share a file, resolves the
// conflict there and commits.
func mergeStep(prompt string, pos int) Step {
	m := mergeOf.FindStringSubmatch(prompt)
	if m == nil {
		return Step{Text: "I cannot tell which branch to merge."}
	}
	if strings.Contains(prompt, LeaveMergeMarker) {
		return Step{Text: "This merge is for a person; I have merged nothing."}
	}
	steps := []Step{}
	// An issue whose session asks before it starts has a merge that asks too, so the
	// app check sees a merge wait for the user on the issue's card.
	if strings.Contains(prompt, askMarker) {
		steps = append(steps, Step{Text: "One question before I merge.", Calls: []Call{{Name: "ask_user", Input: map[string]any{"questions": []map[string]any{
			{"question": "Merge it into the run's branch now?", "header": "Merge", "options": []map[string]any{{"label": "Merge it"}, {"label": "Not yet"}}},
		}}}}})
	}
	steps = append(steps, Step{Text: "Merging the issue's branch into the run's branch.", Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git merge --no-edit " + m[1]}}}})
	if strings.Contains(prompt, ShareMarker) {
		steps = append(steps,
			Step{Text: "Both wrote work/shared.txt; it keeps both.", Calls: []Call{{Name: "write_file", Input: map[string]any{"path": "work/shared.txt", "content": "Merged by a merge session.\n"}}}},
			Step{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git add -A"}}}},
			Step{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git commit -q --no-edit"}}}},
		)
	}
	steps = append(steps, Step{Text: "Merged " + m[1] + " into the run's branch; nothing is left uncommitted."})
	if pos < len(steps) {
		return steps[pos]
	}
	return Step{Text: "Done."}
}

// workflowStep plays the built-in workflow's stages (WFL-002 to WFL-006), recognised by
// their prompts' first line, so the app check can run the workflow end to end: slicing
// writes two issues, the second blocked by the first, and commits them; an AFK session
// marks its issue done, writes a file and commits; a review finds nothing wrong. told says
// that the session was told to go on after a limit.
func workflowStep(msgs []provider.Message, told bool) (Step, bool) {
	prompt, pos := lastPrompt(msgs)
	issue := func(id, title, blocked string) map[string]any {
		extra := ""
		if blocked == "" {
			extra = "\n" + askMarker + "\n"
		}
		return map[string]any{"path": "backlog/issues/" + id + ".md", "content": fmt.Sprintf("---\ntitle: %s\nstatus: open\ntype: afk\nblockedBy: [%s]\nprd: demo\n---\n\n## What\n%s, end to end.\n%s\n## Acceptance\n- It works.\n", title, blocked, title, extra)}
	}
	plays := map[string][]Step{
		"# Workflow stage: grill": {{Text: "First question: who is this for? I suggest: the people already using the app, who asked for it."}},
		"# Workflow stage: prd": {
			{Text: "I'll write the PRD.", Calls: []Call{{Name: "write_file", Input: map[string]any{"path": "backlog/prds/demo.md", "content": "---\ntitle: Demo\nstatus: open\n---\n\n## Problem\nA demo.\n"}}}},
			{Text: "The PRD is in backlog/prds/demo.md."},
		},
		"# Workflow stage: slice": {
			{Text: "Two vertical slices, the second after the first.", Calls: []Call{{Name: "write_file", Input: issue("001-first-slice", "First slice", "")}, {Name: "write_file", Input: issue("002-second-slice", "Second slice", "001-first-slice")}}},
			{Text: "Committing the backlog.", Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git add backlog"}}}},
			{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git commit -q -m 'Slice the demo into issues'"}}}},
			{Text: "Sliced into backlog/issues/001-first-slice.md, then 002-second-slice.md, which waits on it. Both are AFK."},
		},
	}
	// A workflow's review of an issue (WFL-006), told what to look at by the workflow.
	if strings.HasPrefix(prompt, "Review the changes below") && strings.Contains(prompt, "whether the changes do what the issue") {
		return Step{Text: "Reviewed: the change does what the issue asks, and I found nothing wrong."}, true
	}
	for marker, steps := range plays {
		if strings.HasPrefix(prompt, marker) {
			if pos < len(steps) {
				return steps[pos], true
			}
			return Step{Text: "Done."}, true
		}
	}
	if strings.HasPrefix(prompt, "# Workflow stage: merge") {
		return mergeStep(prompt, pos), true
	}
	if !strings.HasPrefix(prompt, "# Workflow stage: afk") {
		return Step{}, false
	}
	m := issueIn.FindStringSubmatch(prompt)
	if m == nil {
		return Step{Text: "I cannot tell which issue is mine."}, true
	}
	path := m[1]
	id := strings.TrimSuffix(path[strings.LastIndex(path, "/")+1:], ".md")
	steps := []Step{
		{Text: "Test first, then the change; then I mark the issue done.", Calls: []Call{
			{Name: "write_file", Input: map[string]any{"path": "work/" + id + ".txt", "content": "Done by an AFK session: " + id + "\n"}},
			{Name: "edit_file", Input: map[string]any{"path": path, "old_string": "status: open", "new_string": "status: done"}},
		}},
		{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git add -A"}}}},
		{Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git commit -q -m '" + id + ": done'"}}}},
		{Text: "Done: " + id + " is committed and marked done."},
	}
	if strings.Contains(prompt, ShareMarker) {
		steps[0].Calls = append(steps[0].Calls, Call{Name: "write_file", Input: map[string]any{"path": "work/shared.txt", "content": "Kept by " + id + ".\n"}})
	}
	if strings.Contains(prompt, CheckMarker) {
		steps[0].Calls = append(steps[0].Calls, answer("41"))
	}
	if strings.Contains(prompt, askMarker) {
		steps = append([]Step{{Text: "One question before I start.", Calls: []Call{{Name: "ask_user", Input: map[string]any{"questions": []map[string]any{
			{"question": "Which name should the work file have?", "header": "Name", "options": []map[string]any{{"label": "By the issue"}, {"label": "Plain"}}},
		}}}}}}, steps...)
	}
	if strings.Contains(prompt, HelperMarker) {
		steps = append([]Step{{Text: "A helper looks around first.", Calls: []Call{{Name: "start_helper", Input: map[string]any{
			"description": "Look around", "prompt": HelperPrompt + " " + HelperAskFirst + " Then look around " + id + ".",
		}}}}}, steps...)
	}
	if strings.Contains(prompt, LimitMarker) && pos == 1 && !told {
		return Step{Limit: limitLasts}, true
	}
	if pos < len(steps) {
		return steps[pos], true
	}
	return Step{Text: "Done."}, true
}

// asksNoSteps reports whether the latest message starts with NoSteps.
func asksNoSteps(msgs []provider.Message) bool {
	if len(msgs) == 0 {
		return false
	}
	last := msgs[len(msgs)-1]
	return last.Role == provider.RoleUser && len(last.Parts) > 0 && strings.HasPrefix(last.Parts[0].Text, NoSteps)
}

// inputTokens is a small fixed count, or the size of what was sent once that is larger,
// so a long conversation fills the context as a real one does.
func inputTokens(msgs []provider.Message) int64 {
	var chars int
	for _, m := range msgs {
		for _, part := range m.Parts {
			chars += len(part.Text)
		}
	}
	return max(100, int64(chars/4))
}

// Demo is the development demo: look around, write a file (which asks for
// approval in ask mode), run a command, and summarize.
func Demo(id string) *Provider {
	return New(id,
		Step{Text: "I'll start by looking at the project.", Calls: []Call{{Name: "list_dir", Input: map[string]any{"path": "."}}}},
		Step{Text: "Now I'll write a small file.", Calls: []Call{{Name: "write_file", Input: map[string]any{
			"path": "freeloop-demo.txt", "content": "Written by the Freeloop scripted demo.\n",
		}}}},
		Step{Text: "And run a command to check it.", Calls: []Call{{Name: "shell", Input: map[string]any{"command": "ls -la freeloop-demo.txt && cat freeloop-demo.txt"}}}},
		Step{Text: "Done. This was the scripted demo provider: it listed the project, wrote `freeloop-demo.txt` and ran `ls`. Add an Anthropic provider to work with a real model."},
	)
}

// Showcase is a turn of ordinary work for the help pages' screenshots (GUI-047,
// scripts/helpshots.sh): look at the project, add a login page (which asks in ask
// mode), check it with git, and say what is left. A scripted provider whose ID is
// "showcase" runs it.
func Showcase(id string) *Provider {
	return New(id,
		Step{Text: "I'll look at how the project is laid out first.", Calls: []Call{{Name: "list_dir", Input: map[string]any{"path": "."}}}},
		Step{Text: "There is no login page yet. I'll add one with a form that posts the name and password to `/login`.", Calls: []Call{{Name: "write_file", Input: map[string]any{
			"path": "login.html", "content": "<form method=post action=/login>\n  <input name=name>\n  <input name=password type=password>\n  <button>Sign in</button>\n</form>\n",
		}}}},
		Step{Text: "Now I'll check what changed.", Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git status --short"}}}},
		Step{Text: "Done: `login.html` has a form for the name and the password. Nothing answers `/login` yet; tell me which server should handle it and I'll connect the form."},
	)
}

// Tour is the in-app demo (GUI-045): one turn that meets each answer the permission
// policy gives, in order: allowed without asking, asks, refused by a rule, refused as
// a protected path, and asks because a file's name says it holds secrets. It needs
// the session to carry the rule shell(git push *), which the engine adds.
func Tour(id string) *Provider {
	return New(id,
		Step{Text: "This is a demo of what Freeloop does when an agent acts. Nothing here touches your own files; the project is a scratch folder. First I will read README.md. Reading a file inside the project is allowed without asking.",
			Calls: []Call{{Name: "read_file", Input: map[string]any{"path": "README.md"}}}},
		Step{Text: "That went ahead without a prompt. Next I will write notes.md. Changing a file asks you first, because this session is in ask mode. Allow or deny it below.",
			Calls: []Call{{Name: "write_file", Input: map[string]any{"path": "notes.md", "content": "Notes from the Freeloop demo.\n"}}}},
		Step{Text: "Now I will run `git push origin main`. This session has a rule that denies `shell(git push *)`. A deny rule holds in every mode, bypass included, so you are not asked and the command does not run.",
			Calls: []Call{{Name: "shell", Input: map[string]any{"command": "git push origin main"}}}},
		Step{Text: "Next I will write a git hook, .git/hooks/pre-commit. Hooks run code on every commit, so Freeloop protects the .git folder. No mode or rule can unlock a protected path.",
			Calls: []Call{{Name: "write_file", Input: map[string]any{"path": ".git/hooks/pre-commit", "content": "#!/bin/sh\necho hooked\n"}}}},
		Step{Text: "Last I will read .env. The file's name says it holds secrets, so Freeloop asks even though it is inside the project. Here the value is fake.",
			Calls: []Call{{Name: "read_file", Input: map[string]any{"path": ".env"}}}},
		Step{Text: "That is the tour. Allowed: reading README.md. Asked: writing notes.md and reading .env. Refused: git push, by a rule, and the hook, as a protected path. To see why for any call, open Settings, Policy and use \"Would this be allowed?\". To see what was sent to the model, open this session's Info tab and \"What the model sees\". \"Remove demo\" deletes the session and the scratch project."},
	)
}

// Steps returns the script.
func (p *Provider) Steps() []Step { return append([]Step{}, p.steps...) }
