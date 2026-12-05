package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
)

// What a model call used, as every total of usage counts it (PRV-008). The index of
// usage by day, recent usage by five minutes, what each commit cost (GUI-051) and what
// a run cost (WFL-015) each read a session's usage events through a UsageReader, so
// they count the same calls, under the same model, with the same tokens.

// Used is what one usage event used.
type Used struct {
	// ProviderID and Model are what its tokens count under: the call's own, else the
	// model in force, with a long prompt's apart (config.PricedModel).
	ProviderID, Model                                  string
	Input, Output, CacheRead, CacheWrite, CacheWrite1h int64
	// Calls is how many model calls it stands for: none for an adjustment.
	Calls int64
	// TurnTotal is an external agent's total for a turn, from its answer, not a call.
	TurnTotal bool
	// Unreported is a turn an external agent reported no tokens for. It has none, and
	// a total says it is missing them.
	Unreported bool
}

// UsageReader reads a session's events in order and says what each usage event used.
// A call that does not name its model counts under the model in force: the one the
// reader starts on, changed by each model_changed event.
type UsageReader struct {
	provider, model string
	copied          int64
}

// NewUsageReader starts on a session's provider and model as its row has them, and
// counts nothing up to copied: the events a fork copied from its source (SES-009),
// whose usage was counted there.
func NewUsageReader(provider, model string, copied int64) *UsageReader {
	return &UsageReader{provider: provider, model: model, copied: copied}
}

// SessionUsageReader starts a UsageReader on one session as its row has it: its
// provider, model and copied_seq. A total that reads one session at a time outside
// the store starts here, so it cannot count a fork's copied calls again.
func (s *Store) SessionUsageReader(ctx context.Context, sid string) (*UsageReader, error) {
	var provider, model string
	var copied int64
	err := s.db.QueryRowContext(ctx, `SELECT provider_id, model, copied_seq FROM sessions WHERE id = ?`, sid).Scan(&provider, &model, &copied)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: usage of %s: %w", sid, err)
	}
	return NewUsageReader(provider, model, copied), nil
}

// FromStart sets the model in force for reading a session from its first event. Its
// row holds the model now; before a first change that is not the one in force, which
// is not recorded, so it is the one the first call named, and otherwise none, which
// prices nothing rather than at the wrong model.
func (r *UsageReader) FromStart(events []event.Event) {
	for _, ev := range events {
		if ev.Type != event.ModelChanged {
			continue
		}
		r.provider, r.model = "", ""
		for _, e := range events {
			if e.Type == event.ModelChanged {
				break
			}
			var d event.UsageData
			if e.Type == event.UsageUpdate && json.Unmarshal(e.Data, &d) == nil && d.Model != "" {
				r.provider, r.model = d.ProviderID, d.Model
				break
			}
		}
		return
	}
}

// Read takes the session's next event and says what it used, when it is a usage
// event that counts: one with tokens, or a turn the agent reported none for.
func (r *UsageReader) Read(ev event.Event) (Used, bool) {
	switch ev.Type {
	case event.ModelChanged:
		var d event.ModelChangedData
		if json.Unmarshal(ev.Data, &d) == nil && d.Model != "" {
			r.provider, r.model = cmp.Or(d.ProviderID, r.provider), d.Model
		}
	case event.UsageUpdate:
		if ev.Seq <= r.copied {
			return Used{}, false
		}
		var d event.UsageData
		if json.Unmarshal(ev.Data, &d) != nil {
			return Used{}, false
		}
		if d.Measured == event.MeasuredNone {
			return Used{ProviderID: r.provider, Unreported: true}, true
		}
		// A report of the context's size alone used nothing.
		if d.InputTokens+d.OutputTokens+d.CacheReadTokens+d.CacheWriteTokens <= 0 {
			return Used{}, false
		}
		return Used{
			ProviderID: cmp.Or(d.ProviderID, r.provider), Model: pricedModel(cmp.Or(d.Model, r.model), d),
			Input: d.InputTokens, Output: d.OutputTokens, CacheRead: d.CacheReadTokens, CacheWrite: d.CacheWriteTokens, CacheWrite1h: d.CacheWrite1hTokens,
			Calls: callCount(d), TurnTotal: d.Measured == event.MeasuredTurn,
		}, true
	}
	return Used{}, false
}

// pricedModel is the model a usage event counts under. An adjustment or a turn's
// total is a sum of several calls, so its size says nothing about one prompt.
func pricedModel(model string, d event.UsageData) string {
	if !d.OnePrompt() {
		return model
	}
	return config.PricedModel(model, d.InputTokens+d.CacheReadTokens+d.CacheWriteTokens)
}

// callCount is how many model calls a usage event stands for.
func callCount(d event.UsageData) int64 {
	if d.Adjustment {
		return 0
	}
	return 1
}
