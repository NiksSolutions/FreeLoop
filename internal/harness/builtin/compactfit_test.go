package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// The fit step of compaction (HRN-013) always ends: it cuts each long tool
// result once, then leaves out the oldest messages, then cuts what is left.

func textMsg(role provider.Role, text string) provider.Message {
	return provider.Message{Role: role, Parts: []provider.Part{{Type: provider.PartText, Text: text}}}
}

func callMsg(id string, input string) provider.Message {
	return provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Type: provider.PartToolUse, ToolCallID: id, ToolName: "read_file", Input: json.RawMessage(input)}}}
}

func resultMsg(id, text string) provider.Message {
	return provider.Message{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartToolResult, ToolCallID: id, Text: text}}}
}

const testAsk = "Summarise the session so far as instructed."

// withAsk ends a history as compact does: the instruction joins a last user
// message, or follows as one.
func withAsk(msgs ...provider.Message) []provider.Message {
	ask := provider.Part{Type: provider.PartText, Text: testAsk}
	if last := len(msgs) - 1; last >= 0 && msgs[last].Role == provider.RoleUser {
		m := msgs[last]
		m.Parts = append(append([]provider.Part{}, m.Parts...), ask)
		msgs[last] = m
		return msgs
	}
	return append(msgs, provider.Message{Role: provider.RoleUser, Parts: []provider.Part{ask}})
}

// fitWithin runs the fit step and fails the test, rather than hanging the
// suite, when it does not come back.
func fitWithin(t *testing.T, ctx context.Context, msgs []provider.Message, budget int64) ([]provider.Message, error) {
	t.Helper()
	type res struct {
		msgs []provider.Message
		err  error
	}
	done := make(chan res, 1)
	go func() {
		out, err := fitForSummary(ctx, msgs, budget)
		done <- res{out, err}
	}()
	select {
	case r := <-done:
		return r.msgs, r.err
	case <-time.After(5 * time.Second):
		t.Fatal("fitForSummary did not return within 5 s")
		return nil, nil
	}
}

// checkRequest fails when msgs is not a request every provider takes: it
// starts with the user, roles alternate, a tool result answers a call in the
// message before it and comes before any text, and the instruction is last.
func checkRequest(t *testing.T, msgs []provider.Message) {
	t.Helper()
	if len(msgs) == 0 || msgs[0].Role != provider.RoleUser {
		t.Fatalf("the request does not start with a user message: %+v", msgs)
	}
	for i, m := range msgs {
		if len(m.Parts) == 0 {
			t.Errorf("message %d is empty", i)
		}
		if i > 0 && m.Role == msgs[i-1].Role {
			t.Errorf("messages %d and %d are both %s", i-1, i, m.Role)
		}
		text := false
		for _, p := range m.Parts {
			switch p.Type {
			case provider.PartText:
				text = true
			case provider.PartToolResult:
				if text {
					t.Errorf("message %d has text before a tool result", i)
				}
				found := false
				if i > 0 {
					for _, c := range msgs[i-1].Parts {
						found = found || (c.Type == provider.PartToolUse && c.ToolCallID == p.ToolCallID)
					}
				}
				if !found {
					t.Errorf("message %d has the result of %s without its call", i, p.ToolCallID)
				}
			}
		}
	}
	for i, m := range msgs[:len(msgs)-1] {
		for _, p := range m.Parts {
			if p.Type != provider.PartToolUse {
				continue
			}
			found := false
			for _, r := range msgs[i+1].Parts {
				found = found || (r.Type == provider.PartToolResult && r.ToolCallID == p.ToolCallID)
			}
			if !found {
				t.Errorf("message %d calls %s and no result follows", i, p.ToolCallID)
			}
		}
	}
	last := msgs[len(msgs)-1]
	if p := last.Parts[len(last.Parts)-1]; last.Role != provider.RoleUser || p.Text != testAsk {
		t.Errorf("the request does not end with the instruction: %+v", last)
	}
}

// The defect of 1.0.0: text and tool inputs alone over the budget, with one
// result over 1000 characters, cut to the same length on every pass for ever.
func TestFitForSummaryEndsWhenCuttingResultsIsNotEnough(t *testing.T) {
	msgs := withAsk(
		textMsg(provider.RoleUser, strings.Repeat("a", 6000)),
		callMsg("c1", `{"path":"`+strings.Repeat("p", 3000)+`"}`),
		resultMsg("c1", strings.Repeat("b", 5000)),
		textMsg(provider.RoleAssistant, "read it"),
	)
	before := estimate(msgs)
	out, err := fitWithin(t, context.Background(), msgs, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got := estimate(out); got > 1000 {
		t.Errorf("the request is %d tokens by estimate, over the budget of 1000", got)
	}
	checkRequest(t, out)
	if estimate(msgs) != before || len(msgs[2].Parts[0].Text) != 5000 {
		t.Error("the fit step changed the history it was given")
	}
}

// A result is cut once: its note appears once, and one whose cut would not
// shorten it is left as it is.
func TestFitForSummaryCutsAResultOnce(t *testing.T) {
	short := strings.Repeat("s", 1020) // a cut plus its note would be longer
	msgs := withAsk(
		textMsg(provider.RoleUser, "read the files"),
		callMsg("c1", `{"path":"a"}`),
		resultMsg("c1", strings.Repeat("b", 9000)),
		callMsg("c2", `{"path":"b"}`),
		resultMsg("c2", short),
		callMsg("c3", `{"path":"c"}`),
		resultMsg("c3", strings.Repeat("d", 4000)),
	)
	// Room for everything once the two long results are cut.
	out, err := fitWithin(t, context.Background(), msgs, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(msgs) {
		t.Fatalf("messages = %d, want %d: nothing had to be left out", len(out), len(msgs))
	}
	for _, i := range []int{2, 6} {
		text := out[i].Parts[0].Text
		if n := strings.Count(text, "left out to fit the summary"); n != 1 || len(text) > 1100 {
			t.Errorf("result %d has %d notes and %d characters", i, n, len(text))
		}
	}
	if got := out[2].Parts[0].Text; !strings.Contains(got, "[8000 more characters left out") {
		t.Errorf("the note = %q", got[1000:])
	}
	if out[4].Parts[0].Text != short {
		t.Errorf("a result barely over the cut was changed: %d characters", len(out[4].Parts[0].Text))
	}
	if got := estimate(out); got > 1000 {
		t.Errorf("the request is %d tokens by estimate", got)
	}
	checkRequest(t, out)

	// The longest goes first, and no more is cut than the budget asks.
	out, err = fitWithin(t, context.Background(), msgs, estimate(msgs)-100)
	if err != nil {
		t.Fatal(err)
	}
	if len(out[2].Parts[0].Text) > 1100 || len(out[6].Parts[0].Text) != 4000 {
		t.Errorf("results are %d and %d characters, want the longest cut alone", len(out[2].Parts[0].Text), len(out[6].Parts[0].Text))
	}
}

// What cutting cannot fit is left out oldest first, a call with its result,
// and a note at the top says how many messages.
func TestFitForSummaryDropsOldestFirst(t *testing.T) {
	var msgs []provider.Message
	for i := range 5 {
		id := fmt.Sprintf("c%d", i)
		msgs = append(msgs,
			textMsg(provider.RoleUser, fmt.Sprintf("request %d %s", i, strings.Repeat("u", 900))),
			callMsg(id, `{"path":"`+strings.Repeat("p", 900)+`"}`),
			resultMsg(id, fmt.Sprintf("result %d %s", i, strings.Repeat("r", 600))),
			textMsg(provider.RoleAssistant, fmt.Sprintf("answer %d", i)),
		)
	}
	msgs = withAsk(msgs...)
	// Each round is about 630 tokens: the budget holds the last two but not the
	// third from its call on, so that call goes with its result.
	out, err := fitWithin(t, context.Background(), msgs, 1600)
	if err != nil {
		t.Fatal(err)
	}
	if got := estimate(out); got > 1600 {
		t.Errorf("the request is %d tokens by estimate, over the budget of 1600", got)
	}
	checkRequest(t, out)
	all, _ := json.Marshal(out)
	for _, gone := range []string{"request 0", "result 0", "answer 0", "request 1", "result 1", "request 2", "result 2", `"c2"`} {
		if strings.Contains(string(all), gone) {
			t.Errorf("%q is still in the request", gone)
		}
	}
	for _, kept := range []string{"answer 2", "request 3", "result 3", "answer 3", "request 4", "result 4", "answer 4"} {
		if !strings.Contains(string(all), kept) {
			t.Errorf("%q was left out", kept)
		}
	}
	// Eleven messages went: two rounds of four, and the third's request, call
	// and result.
	if first := out[0]; first.Role != provider.RoleUser || !strings.Contains(first.Parts[0].Text, "11 earlier messages were left out") {
		t.Errorf("the request starts with %+v", first)
	}
}

// Mid-turn the instruction sits in a message of tool results: when their
// call is left out they go too, and the instruction stays.
func TestFitForSummaryKeepsTheInstructionOfALastResultMessage(t *testing.T) {
	msgs := withAsk(
		textMsg(provider.RoleUser, strings.Repeat("a", 6000)),
		callMsg("c1", `{"path":"`+strings.Repeat("p", 6000)+`"}`),
		resultMsg("c1", "the file"),
	)
	out, err := fitWithin(t, context.Background(), msgs, 500)
	if err != nil {
		t.Fatal(err)
	}
	if got := estimate(out); got > 500 {
		t.Errorf("the request is %d tokens by estimate", got)
	}
	checkRequest(t, out)
	if len(out) != 1 || !strings.Contains(out[0].Parts[0].Text, "2 earlier messages were left out") {
		t.Errorf("the request = %+v", out)
	}
}

// One message larger than the budget has its text cut as a result's is.
func TestFitForSummaryCutsOneOversizedMessage(t *testing.T) {
	msgs := withAsk(
		textMsg(provider.RoleUser, "hello"),
		textMsg(provider.RoleAssistant, "hi"),
		textMsg(provider.RoleUser, "PASTED"+strings.Repeat("x", 50000)),
	)
	out, err := fitWithin(t, context.Background(), msgs, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got := estimate(out); got > 1000 {
		t.Errorf("the request is %d tokens by estimate", got)
	}
	checkRequest(t, out)
	all, _ := json.Marshal(out)
	if !strings.Contains(string(all), "PASTED") || !strings.Contains(string(all), "more characters left out to fit the summary") {
		t.Errorf("the message was not cut with a note: %.300s", all)
	}
	if !strings.Contains(out[0].Parts[0].Text, "2 earlier messages were left out") {
		t.Errorf("the request starts with %q", out[0].Parts[0].Text)
	}

	// A budget nothing can meet still ends, with the instruction kept.
	out, err = fitWithin(t, context.Background(), msgs, 1)
	if err != nil {
		t.Fatal(err)
	}
	checkRequest(t, out)
}

func TestFitForSummaryEndsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	msgs := withAsk(
		textMsg(provider.RoleUser, strings.Repeat("a", 6000)),
		callMsg("c1", `{"path":"a"}`),
		resultMsg("c1", strings.Repeat("b", 5000)),
	)
	if _, err := fitWithin(t, ctx, msgs, 1000); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the context's", err)
	}
	// A history that fits needs no work and no error.
	if out, err := fitWithin(t, ctx, msgs, 1_000_000); err != nil || len(out) != len(msgs) {
		t.Errorf("a history that fits: %d messages, %v", len(out), err)
	}
}

// A history too big for the window even with its results cut compacts: the
// summary request fits, and the session goes on from the summary.
func TestCompactsAHistoryTooBigToSummariseWhole(t *testing.T) {
	f := setup(t, permission.ModeAsk)
	prov := &bigContext{}
	s := f.sess.(*session)
	s.SetModel(prov, "m", 1000)
	s.mu.Lock()
	s.history = []provider.Message{
		textMsg(provider.RoleUser, strings.Repeat("a", 6000)),
		callMsg("c1", `{"path":"`+strings.Repeat("p", 3000)+`"}`),
		resultMsg("c1", strings.Repeat("b", 5000)),
		textMsg(provider.RoleAssistant, "read it"),
	}
	s.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: "/compact"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("/compact did not return within 10 s")
	}
	if len(prov.requests) != 1 || prov.requests[0].System != compactPrompt {
		t.Fatalf("calls = %d", len(prov.requests))
	}
	sent := prov.requests[0].Messages
	if got := estimate(sent); got > int64(summaryBudget*1000) {
		t.Errorf("the summary request is %d tokens by estimate, over the budget", got)
	}
	checkRequest(t, sent)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.history) != 1 || !strings.Contains(s.history[0].Parts[0].Text, "summary of the session") {
		t.Errorf("history after /compact = %+v", s.history)
	}
}
