package builtin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// Context compaction (HRN-013): when a model call's context reaches
// compactAt of the model's window, or on /compact, the model summarises the
// conversation and the session continues from the summary. The current turn
// is kept as it is when it is small enough; the transcript keeps everything
// and records the compaction, and history_message events with reset set
// tell Restore to start over.

// CompactCommand is the slash command that compacts on request.
const CompactCommand = "compact"

// compactAt is the share of the context window that triggers compaction.
const compactAt = 0.8

// keepTurnAt caps how much of the window the kept current turn may use.
const keepTurnAt = 0.25

const compactPrompt = `You are compacting the history of a coding session so the work can continue in a fresh context. Write a summary for yourself that keeps everything needed to carry on:

- the user's goal and every request and constraint they gave, in their words where it matters;
- decisions made and why;
- files read, created or changed, with what changed, by path;
- commands run and their results, errors included;
- the current state and the next steps.

Be specific: paths, names, numbers, error messages. Do not call tools. Reply with the summary only.`

// needsCompaction reports whether the next model call's context passes
// compactAt of the window: the last call's context plus an estimate of what
// was added since, so one large tool result cannot push a call past the
// window unnoticed.
func (s *session) needsCompaction() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	window := s.effectiveWindow()
	return window > 0 && float64(s.projected()) >= compactAt*float64(window) && len(s.history) > 2
}

// effectiveWindow is the model's window, or the context it refused as too long this
// session when that is smaller or no window is known (issue 109); 0 when neither is
// known, as no window is guessed. Callers hold s.mu.
func (s *session) effectiveWindow() int {
	window := s.window
	if o := s.overflowed[s.model]; o > 0 && (window == 0 || o < int64(window)) {
		window = int(o)
	}
	return window
}

// overflowedAt records that the model refused a context of size tokens as longer than
// its own (issue 109).
func (s *session) overflowedAt(size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.overflowed == nil {
		s.overflowed = map[string]int64{}
	}
	if o := s.overflowed[s.model]; o == 0 || size < o {
		s.overflowed[s.model] = size
	}
}

// fitBudget is what a summary request may fill (issue 109): summaryBudget of the
// model's window when it is known and was not refused below; with no window known,
// half of the context the model refused or, on /compact, half of the history itself.
// Callers hold s.mu.
func (s *session) fitBudget(msgs []provider.Message) int64 {
	o := s.overflowed[s.model]
	switch {
	case s.window > 0 && (o == 0 || int64(s.window) <= o):
		return int64(summaryBudget * float64(s.window))
	case o > 0:
		return o / 2
	}
	return estimate(msgs) / 2
}

// projected is the context the next call would send. Callers hold s.mu.
func (s *session) projected() int64 {
	since := s.history[min(s.contextLen, len(s.history)):]
	if s.context == 0 {
		since = s.history
	}
	return s.context + estimate(since)
}

// summaryBudget is the share of the window a summary request may fill; a
// larger one is shortened by fitForSummary.
const summaryBudget = 0.7

// cutKeep is how much of a text the fit step keeps when it cuts one.
const cutKeep = 1000

// fitForSummary shortens a summary request until it fits budget tokens (by
// estimate), so a history too big for the window can still be summarised.
// It always ends, in three steps that each touch a thing once: tool results
// longer than cutKeep are cut, the longest first; then the oldest messages
// are left out, a tool call together with its results so the request stays
// one every provider takes, with a note at the top saying how many; then,
// when the last message alone is still too big, its text is cut as a
// result's is. The last message's final part, the instruction compact put
// there, is never touched. msgs itself is not changed. A cancelled ctx ends
// it with the context's error; a budget nothing can meet returns the
// smallest request it could make.
func fitForSummary(ctx context.Context, msgs []provider.Message, budget int64) ([]provider.Message, error) {
	if budget <= 0 || estimate(msgs) <= budget {
		return msgs, nil
	}
	out := make([]provider.Message, len(msgs))
	total := 0 // characters, as estimate counts them
	for i, m := range msgs {
		out[i] = m
		out[i].Parts = slices.Clone(m.Parts)
		total += size(out[i])
	}
	fits := func(extra int) bool { return int64((total+extra)/4) <= budget }

	// cut shortens the parts of out[from:] that want picks, the longest
	// first and each once, until the request fits.
	cut := func(from int, want func(mi, pi int) bool) error {
		type ref struct{ mi, pi int }
		var long []ref
		for i := from; i < len(out); i++ {
			for j, p := range out[i].Parts {
				if len(p.Text) > cutKeep && want(i, j) {
					long = append(long, ref{i, j})
				}
			}
		}
		slices.SortStableFunc(long, func(a, b ref) int {
			return len(out[b.mi].Parts[b.pi].Text) - len(out[a.mi].Parts[a.pi].Text)
		})
		for _, r := range long {
			if fits(0) {
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			p := &out[r.mi].Parts[r.pi]
			// Leave a cut that would not shorten the text.
			if short := cutText(p.Text); len(short) < len(p.Text) {
				total -= len(p.Text) - len(short)
				p.Text = short
			}
		}
		return ctx.Err()
	}

	if err := cut(0, func(mi, pi int) bool { return out[mi].Parts[pi].Type == provider.PartToolResult }); err != nil {
		return nil, err
	}

	// Leave out the oldest messages. The last one, which carries the
	// instruction, stays.
	last := len(out) - 1
	start := 0
	note := func() provider.Part {
		text := fmt.Sprintf("[%d earlier messages were left out to fit the summary]", start)
		if start == 1 {
			text = "[1 earlier message was left out to fit the summary]"
		}
		return provider.Part{Type: provider.PartText, Text: text}
	}
	for start < last && !fits(partSize(note())) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		total -= size(out[start])
		start++
		// The results of a call that went go with it.
		for start < last && hasToolResults(out[start]) {
			total -= size(out[start])
			start++
		}
		if start == last && hasToolResults(out[last]) {
			total -= size(out[last])
			out[last].Parts = slices.DeleteFunc(out[last].Parts, func(p provider.Part) bool { return p.Type == provider.PartToolResult })
			total += size(out[last])
		}
	}

	// One message too big on its own: cut its text, the instruction aside.
	if start == last && !fits(partSize(note())) {
		err := cut(last, func(mi, pi int) bool {
			return pi < len(out[mi].Parts)-1 && out[mi].Parts[pi].Type != provider.PartToolResult
		})
		if err != nil {
			return nil, err
		}
	}
	if start == 0 {
		return out, nil
	}
	// The note joins a first message of the user's, or stands before the
	// assistant's as one, so the roles still alternate. A first message
	// with tool results cannot be: those went with their call.
	rest := out[start:]
	if rest[0].Role == provider.RoleUser {
		rest[0].Parts = append([]provider.Part{note()}, rest[0].Parts...)
		return rest, nil
	}
	return append([]provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{note()}}}, rest...), nil
}

// cutText keeps the first cutKeep bytes of text, up to a whole character,
// and says how much went.
func cutText(text string) string {
	keep := cutKeep
	for keep > 0 && !utf8.RuneStart(text[keep]) {
		keep--
	}
	return text[:keep] + fmt.Sprintf("\n[%d more characters left out to fit the summary]", len(text)-keep)
}

func hasToolResults(m provider.Message) bool {
	return slices.ContainsFunc(m.Parts, func(p provider.Part) bool { return p.Type == provider.PartToolResult })
}

// partSize and size count a part's and a message's characters as estimate
// does.
func partSize(p provider.Part) int {
	return len(p.Text) + len(p.Input) + len(p.ToolName) + 16
}

func size(m provider.Message) int {
	n := 0
	for _, p := range m.Parts {
		n += partSize(p)
	}
	return n
}

// estimate is a rough token count of messages: four characters a token.
func estimate(msgs []provider.Message) int64 {
	n := 0
	for _, m := range msgs {
		n += size(m)
	}
	return int64(n / 4)
}

// compact summarises the history and replaces it with the summary, plus the
// current turn when that is small.
func (s *session) compact(ctx context.Context, reason string) error {
	s.mu.Lock()
	before, window := s.projected(), s.effectiveWindow()
	history := slices.Clone(s.history)
	s.mu.Unlock()
	if len(history) == 0 {
		return errors.New("there is nothing to compact yet")
	}
	s.p.Emit(event.CompactionUpdate, event.CompactionData{Status: "started", Reason: reason, ContextTokens: before})

	// The summary request: the history, then the instruction as the last
	// user message.
	ask := provider.Part{Type: provider.PartText, Text: "Summarise the session so far as instructed."}
	msgs := slices.Clone(history)
	if last := len(msgs) - 1; msgs[last].Role == provider.RoleUser {
		m := msgs[last]
		m.Parts = append(slices.Clone(m.Parts), ask)
		msgs[last] = m
	} else {
		msgs = append(msgs, provider.Message{Role: provider.RoleUser, Parts: []provider.Part{ask}})
	}
	// The request always fits: with no window known, into half of what was refused or
	// of the history itself, never a window guessed (issue 109).
	s.mu.Lock()
	budget := s.fitBudget(msgs)
	s.mu.Unlock()
	var err error
	if msgs, err = fitForSummary(ctx, msgs, budget); err != nil {
		return err
	}
	prov, model := s.current()
	// The record of what was sent says what this call is (NFR-PRIV-003).
	sctx := provider.WithPurpose(ctx, provider.PurposeCompaction, "The conversation so far, to be summarised")
	// The tools go along, as an API may require with a history of tool calls, but
	// may not be called. A model that calls one anyway, where the API cannot say
	// so, is asked once more with none offered.
	req := provider.ChatRequest{Model: model, System: compactPrompt, Messages: msgs, Tools: s.toolSpecs(s.Mode()), NoToolCalls: true, Effort: s.p.Effort}
	summary, called, err := s.complete(sctx, prov, req)
	if err == nil && called && strings.TrimSpace(summary) == "" {
		req.Tools = nil
		summary, _, err = s.complete(sctx, prov, req)
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(summary) == "" {
		return errors.New("the model returned an empty summary")
	}

	head := provider.Part{Type: provider.PartText, Text: fmt.Sprintf("<summary of the session so far>\n%s\n</summary>\n\nThe conversation above was compacted into this summary. Continue from it.", strings.TrimSpace(summary))}
	next := []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{head}}}
	// Mid-turn, keep the turn in progress (from its prompt on) when it
	// fits; it starts with the user's message, which joins the summary
	// message. Between turns (/compact) nothing is in progress.
	if start := currentTurn(history); reason == "auto" && start >= 0 && window > 0 && float64(estimate(history[start:])) < keepTurnAt*float64(window) {
		next[0].Parts = append(next[0].Parts, history[start].Parts...)
		next = append(next, history[start+1:]...)
	} else if reason == "auto" {
		next[0].Parts = append(next[0].Parts, provider.Part{Type: provider.PartText, Text: "Continue the task."})
	}
	s.replaceHistory(next)
	after := estimate(next)
	s.mu.Lock()
	s.context, s.contextLen = after, len(next)
	s.mu.Unlock()
	s.p.Emit(event.CompactionUpdate, event.CompactionData{Status: "completed", Reason: reason, ContextTokens: before, AfterTokens: after, Summary: strings.TrimSpace(summary)})
	if window > 0 && after >= int64(window) {
		return errors.New("the conversation does not fit the model's context even after compaction")
	}
	return nil
}

// currentTurn returns the index of the user message that started the turn
// in progress, or -1.
func currentTurn(history []provider.Message) int {
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Role == provider.RoleUser && len(m.Parts) > 0 && m.Parts[0].Type != provider.PartToolResult {
			return i
		}
	}
	return -1
}

// replaceHistory swaps the whole history and records it so Restore
// rebuilds the compacted one.
func (s *session) replaceHistory(msgs []provider.Message) {
	s.mu.Lock()
	s.history = slices.Clone(msgs)
	s.mu.Unlock()
	for i, m := range msgs {
		d := map[string]any{"index": i, "message": m}
		if i == 0 {
			d["reset"] = true
		}
		s.p.Emit(event.HistoryMessage, d)
	}
}

// complete runs one model call without streaming it into the transcript
// and returns its text, and whether it called a tool. Its tokens are
// recorded for cost estimates.
func (s *session) complete(ctx context.Context, prov provider.Provider, req provider.ChatRequest) (string, bool, error) {
	ch, err := prov.Stream(ctx, req)
	if err != nil {
		return "", false, err
	}
	for ev := range ch {
		switch ev.Type {
		case provider.EventDone:
			u := ev.Usage
			s.p.Emit(event.UsageUpdate, event.UsageData{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
				CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, ProviderID: prov.ID(), Model: req.Model})
			var sb strings.Builder
			called := false
			if ev.Message != nil {
				for _, p := range ev.Message.Parts {
					if p.Type == provider.PartText {
						sb.WriteString(p.Text)
					}
				}
				called = len(ev.Message.ToolCalls()) > 0
			}
			return sb.String(), called, nil
		case provider.EventError:
			return "", false, ev.Err
		}
	}
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	return "", false, errors.New("the provider stream ended without a response")
}
