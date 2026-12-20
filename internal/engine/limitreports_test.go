package engine

import (
	"context"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// GUI-028: an agent's window for use beyond the plan is not shown beside the
// limits, and still holds the agent's tasks when it refuses.
func TestTheOverageWindowIsNotShown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, root := queueEngine(t)
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: root, ProfileID: "main"})
	if err != nil {
		t.Fatal(err)
	}
	resets := time.Now().Add(2 * time.Hour).Unix()
	e.emit(ses.ID, event.LimitUpdate, event.LimitData{Source: "Claude Code", Windows: []event.LimitWindow{
		{ID: "five_hour", Label: "5-hour limit", UsedPercent: 40, ResetsAt: resets, Status: "allowed"},
		{ID: "seven_day_overage_included", Label: "Seven day overage included limit", UsedPercent: 100, ResetsAt: resets, Status: "rejected"},
	}})
	e.store.IndexAll(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for len(e.agentsAtLimit(ctx, time.Now())) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if held := e.agentsAtLimit(ctx, time.Now()); len(held) != 1 {
		t.Errorf("a refused overage window holds nothing: %v", held)
	}
	shown, err := e.Limits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(shown) != 1 || shown[0].Window != "five_hour" {
		t.Errorf("shown: %+v", shown)
	}
}

// GUI-028: a pace is read from where a run stood at the start of its stretch: the
// whole of a run of hours, the last two days of a run of days, and nothing from too
// few reports or a run that has reset.
func TestLimitPaces(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	at := func(h float64) time.Time { return now.Add(time.Duration(h * float64(time.Hour))) }
	point := func(window string, resets, when, used float64) store.LimitPoint {
		return store.LimitPoint{Source: "Agent", Window: window, ResetsAt: at(resets), At: at(when), Used: used}
	}
	got := limitPaces([]store.LimitPoint{
		// A run of hours: from its first report.
		point("five_hour", 2, -3, 10), point("five_hour", 2, -2, 30), point("five_hour", 2, -1, 28), point("five_hour", 2, -0.5, 50),
		// A run of days: from two days ago, with the peak reached by then.
		point("seven_day", 72, -90, 5), point("seven_day", 72, -60, 20), point("seven_day", 72, -50, 18), point("seven_day", 72, -30, 30), point("seven_day", 72, -1, 44),
		// Two reports say no pace; nor does a run that is over.
		point("thin", 2, -1, 10), point("thin", 2, -0.5, 20),
		point("over", -1, -5, 10), point("over", -1, -4, 20), point("over", -1, -3, 30),
	}, now)
	if len(got) != 2 {
		t.Fatalf("%d paces: %+v", len(got), got)
	}
	if p := got[limitRun{"Agent", "five_hour", at(2).Unix()}]; !p.From.Equal(at(-3)) || p.Used != 10 || p.Long {
		t.Errorf("the run of hours: %+v", p)
	}
	if p := got[limitRun{"Agent", "seven_day", at(72).Unix()}]; !p.From.Equal(at(-48)) || p.Used != 20 || !p.Long {
		t.Errorf("the run of days: %+v", p)
	}
}
