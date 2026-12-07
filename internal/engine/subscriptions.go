package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// SubscriptionValue is a subscription and what its agent's work would have cost at the
// prices in the price table, month by month (PRV-016).
type SubscriptionValue struct {
	config.Subscription
	// AgentName is the agent's name, from its preset; its ID once the preset is gone.
	AgentName string `json:"agentName"`
	// Months are calendar months, newest first: the month in progress, and those
	// before it back to the first with any work in the last subscriptionMonths.
	Months []SubscriptionMonth `json:"months"`
}

// SubscriptionMonth is one calendar month of a subscribed agent's work.
type SubscriptionMonth struct {
	// Month is YYYY-MM, in local time.
	Month string  `json:"month"`
	Cost  float64 `json:"cost"`
	// DaysGone is how many of the month's DaysIn days have begun: all of them, but in
	// the month in progress, which is projected from them.
	DaysGone int `json:"daysGone"`
	DaysIn   int `json:"daysIn"`
	// Unpriced says some of the work had no price, and Unreported counts turns the agent
	// gave no tokens for: neither is in Cost, so the work was worth more.
	Unpriced   bool  `json:"unpriced"`
	Unreported int64 `json:"unreported"`
	// WeeklyPeak is the highest share of a weekly limit the agent reported for a week
	// that overlaps the month, or -1 when it reported none.
	WeeklyPeak float64 `json:"weeklyPeak"`
}

// subscriptionMonths is how many calendar months the usage page looks back over.
const subscriptionMonths = 6

// Subscriptions returns each declared subscription with what its agent's work was worth.
func (e *Engine) Subscriptions(ctx context.Context) ([]SubscriptionValue, error) {
	return e.subscriptionValues(ctx, time.Now())
}

func (e *Engine) subscriptionValues(ctx context.Context, now time.Time) ([]SubscriptionValue, error) {
	cfg := e.Config()
	if len(cfg.Subscriptions) == 0 {
		return []SubscriptionValue{}, nil
	}
	first := firstSubscriptionMonth(now)
	rows, err := e.store.UsageRowsSince(ctx, first.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	periods, err := e.store.LimitPeriods(ctx, first)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, s := range cfg.Subscriptions {
		if p, err := e.preset(s.Agent); err == nil {
			names[s.Agent] = p.Name
		}
	}
	return subscriptionValues(cfg.Subscriptions, names, rows, periods, config.EffectivePrices(cfg), now), nil
}

// firstSubscriptionMonth is the first day of the oldest month looked at.
func firstSubscriptionMonth(now time.Time) time.Time {
	now = now.In(time.Local)
	return time.Date(now.Year(), now.Month()-subscriptionMonths+1, 1, 0, 0, 0, 0, time.Local)
}

// week is how long a weekly limit runs, up to its reset.
const week = 7 * 24 * time.Hour

// subscriptionValues prices each subscription's agent's work by month. names gives an
// agent's name by its ID, which is what its limit reports are under.
func subscriptionValues(subs []config.Subscription, names map[string]string, rows []store.UsageRow, periods []store.LimitPeriod, prices []config.Price, now time.Time) []SubscriptionValue {
	now = now.In(time.Local)
	out := make([]SubscriptionValue, 0, len(subs))
	for _, s := range subs {
		v := SubscriptionValue{Subscription: s, AgentName: cmp.Or(names[s.Agent], s.Agent)}
		var months []SubscriptionMonth
		for start := firstSubscriptionMonth(now); !start.After(now); start = start.AddDate(0, 1, 0) {
			end := start.AddDate(0, 1, 0)
			m := SubscriptionMonth{Month: start.Format("2006-01"), DaysIn: end.AddDate(0, 0, -1).Day(), WeeklyPeak: -1}
			m.DaysGone = m.DaysIn
			if now.Before(end) {
				m.DaysGone = now.Day()
			}
			for _, r := range rows {
				if r.HarnessID != s.Agent || !strings.HasPrefix(r.Day, m.Month+"-") {
					continue
				}
				m.Unreported += r.Unreported
				if r.InputTokens+r.OutputTokens+r.CacheReadTokens+r.CacheWriteTokens == 0 {
					continue // only unreported turns
				}
				if p, ok := config.FindPriceOn(prices, r.ProviderID, r.Model, r.Day); ok {
					m.Cost += p.Cost(r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.CacheWrite1hTokens)
				} else {
					m.Unpriced = true
				}
			}
			for _, p := range periods {
				// A week that overlaps the month, from the reset that ends it.
				if p.Source == v.AgentName && strings.HasPrefix(p.Window, "seven_day") && shownLimit(p.Window) && p.ResetsAt.After(start) && p.ResetsAt.Add(-week).Before(end) {
					m.WeeklyPeak = max(m.WeeklyPeak, p.Peak)
				}
			}
			months = append(months, m)
		}
		// From the first month with anything to say; the month in progress always.
		for len(months) > 1 && months[0].Cost == 0 && !months[0].Unpriced && months[0].Unreported == 0 && months[0].WeeklyPeak < 0 {
			months = months[1:]
		}
		slices.Reverse(months)
		v.Months = months
		out = append(out, v)
	}
	return out
}
