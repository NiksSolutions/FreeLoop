package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// tooLong refuses, as an API does, a request whose messages are longer than limit
// tokens by estimate, or every one when limit is 0, except a summary request, which it
// answers with a short summary; others it answers "ok".
type tooLong struct {
	mu       sync.Mutex
	limit    int64
	requests []provider.ChatRequest
}

func (p *tooLong) ID() string                                               { return "long" }
func (p *tooLong) Type() provider.Type                                      { return provider.TypeScripted }
func (p *tooLong) ListModels(context.Context) ([]provider.ModelInfo, error) { return nil, nil }
func (p *tooLong) Capabilities(string) provider.ModelCaps                   { return provider.ModelCaps{Tools: true} }

func (p *tooLong) Stream(_ context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	text := "ok"
	if req.System == compactPrompt {
		text = "the summary"
	} else if n := estimate(req.Messages); p.limit == 0 || n > p.limit {
		return nil, &provider.HTTPError{Status: 400, Message: fmt.Sprintf("prompt is too long: %d tokens > %d maximum", n, p.limit)}
	}
	ch := make(chan provider.Event, 1)
	ch <- provider.Event{Type: provider.EventDone, Message: &provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Type: provider.PartText, Text: text}}}, StopReason: provider.StopEndTurn}
	close(ch)
	return ch, nil
}

// longSession is a session whose history is about 10,000 tokens by estimate, on p with
// no window known.
func longSession(t *testing.T, f *fixture, p provider.Provider) *session {
	t.Helper()
	params := f.sess.(*session).p
	params.History = nil
	for i := range 20 {
		role := provider.RoleUser
		if i%2 == 1 {
			role = provider.RoleAssistant
		}
		params.History = append(params.History, provider.Message{Role: role, Parts: []provider.Part{{Type: provider.PartText, Text: fmt.Sprintf("%d %s", i, strings.Repeat("x", 2000))}}})
	}
	sess, err := Harness{}.NewSession(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	s := sess.(*session)
	s.SetModel(p, "m", 0)
	return s
}

func compactions(f *fixture) int {
	n := 0
	for _, ev := range f.log.all() {
		if ev.Type == event.CompactionUpdate {
			var d event.CompactionData
			json.Unmarshal(ev.Data, &d)
			if d.Status == "completed" {
				n++
			}
		}
	}
	return n
}

// Issue 109 (HRN-013): a context the model refuses as too long, with no window known,
// is compacted once into half the size refused, the call made again, and the size
// remembered for the model, so the next compaction comes before it; no window is
// guessed before.
func TestAnOverflowCompactsAndRetries(t *testing.T) {
	f := setup(t, permission.ModeAsk)
	p := &tooLong{limit: 6000}
	s := longSession(t, f, p)
	if s.needsCompaction() {
		t.Fatal("a window was guessed for a model with none known")
	}
	if reason, err := s.Prompt(context.Background(), harness.Prompt{Text: "go on"}); err != nil || reason != harness.StopEndTurn {
		t.Fatalf("Prompt = %s, %v", reason, err)
	}
	if len(p.requests) != 3 || p.requests[1].System != compactPrompt || p.requests[2].System == compactPrompt {
		t.Fatalf("requests: %d", len(p.requests))
	}
	refused := estimate(p.requests[0].Messages)
	if got := estimate(p.requests[1].Messages); got > refused/2 {
		t.Errorf("the summary request was %d tokens, more than half of the %d refused", got, refused)
	}
	if n := compactions(f); n != 1 {
		t.Errorf("%d compactions", n)
	}
	s.mu.Lock()
	window, o := s.effectiveWindow(), s.overflowed["m"]
	s.mu.Unlock()
	if o == 0 || int64(window) != o || o < refused-50 || o > refused+50 {
		t.Errorf("remembered %d (window %d) for a refusal of %d", o, window, refused)
	}
	// It now compacts before the size refused.
	s.mu.Lock()
	for s.projected() < int64(compactAt*float64(o)) {
		s.history = append(s.history, provider.Message{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: strings.Repeat("y", 4000)}}})
	}
	s.mu.Unlock()
	if !s.needsCompaction() {
		t.Error("no compaction before the size the model refused")
	}
	// A window known larger than what was refused gives way to the refusal.
	s.SetModel(p, "m", int(o)*4)
	s.mu.Lock()
	window = s.effectiveWindow()
	s.mu.Unlock()
	if int64(window) != o {
		t.Errorf("the window %d, with %d refused", window, o)
	}
}

// A second refusal after the compaction ends the turn, naming the setting that fixes it.
func TestASecondOverflowEndsTheTurn(t *testing.T) {
	f := setup(t, permission.ModeAsk)
	p := &tooLong{}
	s := longSession(t, f, p)
	reason, err := s.Prompt(context.Background(), harness.Prompt{Text: "go on"})
	if reason != harness.StopError || err == nil || !strings.Contains(err.Error(), "Context limit") || !strings.Contains(err.Error(), "prompt is too long") {
		t.Fatalf("Prompt = %s, %v", reason, err)
	}
	if len(p.requests) != 3 || p.requests[1].System != compactPrompt {
		t.Errorf("requests: %d", len(p.requests))
	}
}

// /compact with no window known fits its request into half the history.
func TestCompactWithNoWindowHalves(t *testing.T) {
	f := setup(t, permission.ModeAsk)
	p := &tooLong{limit: 1 << 30}
	s := longSession(t, f, p)
	s.mu.Lock()
	history := estimate(s.history)
	s.mu.Unlock()
	if reason, err := s.Prompt(context.Background(), harness.Prompt{Text: "/" + CompactCommand}); err != nil || reason != harness.StopEndTurn {
		t.Fatalf("Prompt = %s, %v", reason, err)
	}
	if len(p.requests) != 1 || p.requests[0].System != compactPrompt {
		t.Fatalf("requests: %d", len(p.requests))
	}
	if got := estimate(p.requests[0].Messages); got > history/2+50 {
		t.Errorf("the summary request was %d tokens, of a history of %d", got, history)
	}
}
