package engine

import (
	"context"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
)

// GUI-028: an agent's window for use beyond the plan is not shown beside the
// limits, and still holds the agent's tasks when it refuses.
func TestTheOverageWindowIsNotShown(t *testing.T) {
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
