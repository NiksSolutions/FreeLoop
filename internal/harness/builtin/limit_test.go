package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// refusing is a model whose account is at a limit.
type refusing struct {
	provider.Provider
	err   error
	calls int
}

func (p *refusing) Stream(context.Context, provider.ChatRequest) (<-chan provider.Event, error) {
	p.calls++
	return nil, p.err
}

// WFL-005: a call refused at a limit of the account ends the turn at once, with the limit
// recorded before the error, as an external agent's refusal is. Other errors record none.
func TestACallRefusedAtALimitRecordsIt(t *testing.T) {
	resets := time.Now().Add(time.Hour)
	for _, c := range []struct {
		name string
		err  error
		want *event.LimitData
	}{
		{"with a reset", &provider.LimitError{Source: "Demo", Label: "5-hour limit", Resets: resets}, &event.LimitData{Source: "Demo", Refused: "five_hour",
			Windows: []event.LimitWindow{{ID: "five_hour", Label: "5-hour limit", UsedPercent: 100, ResetsAt: resets.Unix(), Status: "rejected"}}}},
		{"without one", &provider.LimitError{Source: "Demo", Label: "5-hour limit"}, &event.LimitData{Source: "Demo", Refused: "five_hour",
			Windows: []event.LimitWindow{{ID: "five_hour", Label: "5-hour limit", UsedPercent: 100, Status: "rejected"}}}},
		{"another error", errors.New("no such model"), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setup(t, permission.ModeAsk)
			p := &refusing{Provider: f.prov, err: c.err}
			f.sess.(harness.ModelSetter).SetModel(p, "m", 0)
			stop, err := f.sess.Prompt(context.Background(), harness.Prompt{Text: "go"})
			if stop != harness.StopError || !errors.Is(err, c.err) || p.calls != 1 {
				t.Fatalf("ended with %s, %v after %d calls", stop, err, p.calls)
			}
			var got *event.LimitData
			for i, ev := range f.log.all() {
				if ev.Type != event.LimitUpdate {
					continue
				}
				got = &event.LimitData{}
				json.Unmarshal(ev.Data, got)
				if next := f.log.all()[i+1].Type; next != event.Error {
					t.Errorf("a %s follows the limit, want the error", next)
				}
			}
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(c.want)
			if string(a) != string(b) {
				t.Errorf("recorded %s, want %s", a, b)
			}
		})
	}
}
