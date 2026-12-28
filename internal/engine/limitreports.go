package engine

import (
	"context"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/store"
)

// limitHistory is how far back the usage page looks for a limit's past runs.
const limitHistory = 90 * 24 * time.Hour

// LimitPeriod is one run of an account's limit, as its agent reported it (GUI-028).
type LimitPeriod struct {
	Source     string    `json:"source"`
	Window     string    `json:"window"`
	Label      string    `json:"label"`
	ResetsAt   time.Time `json:"resetsAt"`
	Used       float64   `json:"used"`
	Peak       float64   `json:"peak"`
	LastReport time.Time `json:"lastReport"`
	Warned     int       `json:"warned"`
	Refused    int       `json:"refused"`
	// Pace is what a forecast is read from, for a run in progress with enough
	// reports to say something; nil otherwise.
	Pace *LimitPace `json:"pace,omitempty"`
}

// LimitPace is where a run stood at the start of the stretch its pace is read over:
// from there to now it rose from Used to the run's peak. Long says the stretch is
// the last two days of a run of days, not the whole of a run of hours.
type LimitPace struct {
	From time.Time `json:"from"`
	Used float64   `json:"used"`
	Long bool      `json:"long"`
}

const (
	// paceLookback is how far back a long run's pace is read: recent enough to follow
	// a change of habit, long enough to cover a night.
	paceLookback = 48 * time.Hour
	// longRun is from where a run counts as one of days.
	longRun = 24 * time.Hour
	// paceReports is how many reports a stretch needs before it says a pace.
	paceReports = 3
)

// limitPaces reads each run in progress's pace from its reports (in order per run):
// where its running peak stood at the start of the stretch. Parallel sessions report
// in any order, so the running peak is what counts, as for the run's own figure.
func limitPaces(trail []store.LimitPoint, now time.Time) map[limitRun]LimitPace {
	out := map[limitRun]LimitPace{}
	for i := 0; i < len(trail); {
		j := i
		for j < len(trail) && trail[j].Source == trail[i].Source && trail[j].Window == trail[i].Window && trail[j].ResetsAt.Equal(trail[i].ResetsAt) {
			j++
		}
		run := trail[i:j]
		i = j
		first := run[0]
		if !first.ResetsAt.After(now) {
			continue
		}
		long := first.ResetsAt.Sub(first.At) > longRun
		from := first.At
		if long && now.Add(-paceLookback).After(from) {
			from = now.Add(-paceLookback)
		}
		// The stretch starts at the last report up to from, or at from itself with
		// what had been used by then.
		pace := LimitPace{From: first.At, Used: first.Used, Long: long}
		peak, after := 0.0, 0
		for _, p := range run {
			peak = max(peak, p.Used)
			if p.At.After(from) {
				after++
				continue
			}
			pace.From, pace.Used = from, peak
		}
		if pace.From.Equal(first.At) {
			after-- // the first report is the start, not a step from it
		}
		if after+1 < paceReports {
			continue
		}
		out[limitRun{first.Source, first.Window, first.ResetsAt.Unix()}] = pace
	}
	return out
}

type limitRun struct {
	source, window string
	resets         int64
}

// Limits returns the runs of each limit agents have reported, newest first. It asks no
// agent or vendor anything: it is what the sessions' model calls already brought back.
func (e *Engine) Limits(ctx context.Context) ([]LimitPeriod, error) {
	now := time.Now()
	all, err := e.limitPeriods(ctx, now.Add(-limitHistory))
	if err != nil {
		return nil, err
	}
	trail, err := e.store.LimitTrail(ctx, now)
	if err != nil {
		return nil, err
	}
	paces := limitPaces(trail, now)
	out := make([]LimitPeriod, 0, len(all))
	for _, p := range all {
		if !shownLimit(p.Window) {
			continue
		}
		if pace, ok := paces[limitRun{p.Source, p.Window, p.ResetsAt.Unix()}]; ok {
			p.Pace = &pace
		}
		out = append(out, p)
	}
	return out, nil
}

// shownLimit reports whether a limit window is one to show. An agent's window for
// use beyond the plan ("seven_day_overage_included") is a second weekly figure
// beside the weekly limit, and says little to someone who has not bought overage;
// it is still recorded, and still holds the queue when it refuses (GUI-028).
func shownLimit(window string) bool {
	return !strings.Contains(window, "overage")
}

// limitPeriods are the runs of every limit agents reported, shown or not, that end from
// since on.
func (e *Engine) limitPeriods(ctx context.Context, since time.Time) ([]LimitPeriod, error) {
	rows, err := e.store.LimitPeriods(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make([]LimitPeriod, 0, len(rows))
	for _, r := range rows {
		out = append(out, LimitPeriod{Source: r.Source, Window: r.Window, Label: r.Label, ResetsAt: r.ResetsAt, Used: r.Used, Peak: r.Peak, LastReport: r.LastReport, Warned: r.Warned, Refused: r.Refused})
	}
	return out, nil
}
