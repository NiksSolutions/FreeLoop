package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// ModelCost is one model's tokens on a day and their estimated cost
// (PRV-008); Priced is false when the price table has no entry for it.
type ModelCost struct {
	ProviderID       string  `json:"providerId"`
	Model            string  `json:"model"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	Calls            int64   `json:"calls"`
	Cost             float64 `json:"cost"`
	Priced           bool    `json:"priced"`
	// TurnTotals and Unreported say how an external agent counted (PRV-008).
	TurnTotals int64 `json:"turnTotals"`
	Unreported int64 `json:"unreported"`
}

// DayCost is a day's usage across sessions. Cost adds up the priced models;
// Unreported counts turns an agent gave no tokens for, which it cannot include.
type DayCost struct {
	Day        string      `json:"day"`
	Cost       float64     `json:"cost"`
	Unreported int64       `json:"unreported"`
	Models     []ModelCost `json:"models"`
}

// Usage returns the estimated cost per day for the last days days, today
// included, newest first; days without model calls are left out. Costs come
// from the current price table, a day at the price that held on it (a row's
// From), so a price that changes later leaves earlier days as they were; a
// price added for a model that had none applies to its past usage too.
func (e *Engine) Usage(ctx context.Context, days int) ([]DayCost, error) {
	if days <= 0 {
		days = 30
	}
	since := time.Now().AddDate(0, 0, 1-days).Format(time.DateOnly)
	rows, err := e.store.UsageSince(ctx, since)
	if err != nil {
		return nil, err
	}
	prices := config.EffectivePrices(e.Config())
	out := []DayCost{}
	for _, u := range rows {
		if len(out) == 0 || out[len(out)-1].Day != u.Day {
			out = append(out, DayCost{Day: u.Day})
		}
		d := &out[len(out)-1]
		m := ModelCost{ProviderID: u.ProviderID, Model: u.Model, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
			CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, Calls: u.Calls, TurnTotals: u.TurnTotals, Unreported: u.Unreported}
		d.Unreported += u.Unreported
		if u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens == 0 {
			// Only unreported turns: no tokens to price, and no model to show. An
			// adjustment has no calls of its own but does have tokens, which cost.
			continue
		}
		if p, ok := config.FindPriceOn(prices, u.ProviderID, u.Model, u.Day); ok {
			m.Cost, m.Priced = p.Cost(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWrite1hTokens), true
			d.Cost += m.Cost
		}
		d.Models = append(d.Models, m)
	}
	return out, nil
}

// UsageRow is a store row with its estimated cost, in all and per kind of
// token, so the dashboard can split cost the way it splits tokens.
type UsageRow struct {
	store.UsageRow
	Cost           float64 `json:"cost"`
	CostInput      float64 `json:"costInput"`
	CostOutput     float64 `json:"costOutput"`
	CostCacheRead  float64 `json:"costCacheRead"`
	CostCacheWrite float64 `json:"costCacheWrite"`
	// SavedByCache is what the cache reads would have cost as plain input
	// tokens, less what they did.
	SavedByCache float64 `json:"savedByCache"`
	Priced       bool    `json:"priced"`
	// Run, Issue and Commit say which AFK run, issue and commit the row's session
	// worked on, and RunLabel names the run (WFL-015); empty outside runs.
	Run      string `json:"run"`
	RunLabel string `json:"runLabel"`
	Issue    string `json:"issue"`
	Commit   string `json:"commit"`
}

// UsageReport is the usage the analytics view works from (PRV-008): one row
// per day, session and model from Since to Until (local dates, inclusive),
// newest first, costed with the current price table.
type UsageReport struct {
	Since string     `json:"since"`
	Until string     `json:"until"`
	Rows  []UsageRow `json:"rows"`
}

// MaxUsageDays bounds a report.
const MaxUsageDays = 731

// UsageReport returns the last days days of usage, today included.
func (e *Engine) UsageReport(ctx context.Context, days int) (UsageReport, error) {
	if days <= 0 || days > MaxUsageDays {
		days = MaxUsageDays
	}
	now := time.Now()
	rep := UsageReport{Since: now.AddDate(0, 0, 1-days).Format(time.DateOnly), Until: now.Format(time.DateOnly)}
	rows, err := e.store.UsageRowsSince(ctx, rep.Since)
	if err != nil {
		return UsageReport{}, err
	}
	prices := config.EffectivePrices(e.Config())
	ofRun := e.runSessions(ctx)
	rep.Rows = make([]UsageRow, 0, len(rows))
	for _, u := range rows {
		r := UsageRow{UsageRow: u}
		if w, ok := ofRun[u.SessionID]; ok {
			r.Run, r.RunLabel, r.Issue, r.Commit = w.run, w.label, w.issue, w.commit
		}
		if p, ok := config.FindPriceOn(prices, u.ProviderID, u.Model, u.Day); ok {
			r.Cost, r.Priced = p.Cost(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWrite1hTokens), true
			r.CostInput = p.Cost(u.InputTokens, 0, 0, 0, 0)
			r.CostOutput = p.Cost(0, u.OutputTokens, 0, 0, 0)
			r.CostCacheRead = p.Cost(0, 0, u.CacheReadTokens, 0, 0)
			r.CostCacheWrite = p.Cost(0, 0, 0, u.CacheWriteTokens, u.CacheWrite1hTokens)
			r.SavedByCache = max(0, p.Cost(u.CacheReadTokens, 0, 0, 0, 0)-r.CostCacheRead)
		}
		rep.Rows = append(rep.Rows, r)
	}
	return rep, nil
}

// SaveUsagePicture writes the cost summary's picture (GUI-029) where the user chose. It
// must be a PNG of a sane size: the page can call this, and model output must not be
// able to write anything else through it.
func (e *Engine) SaveUsagePicture(_ context.Context, path, encoded string) error {
	if !filepath.IsAbs(path) {
		return errors.New("the picture needs an absolute path")
	}
	if len(encoded) > maxUsagePicture {
		return errors.New("the picture is too large")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return fmt.Errorf("the picture: %w", err)
	}
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return errors.New("the picture is not a PNG")
	}
	env, err := e.localEnv(filepath.Dir(path), nil)
	if err != nil {
		return err
	}
	return env.FS().WriteFile(path, data)
}

const maxUsagePicture = 16 << 20

// ExportUsage writes the last days days of usage as CSV to path, one line
// per day, session and model, for a spreadsheet.
func (e *Engine) ExportUsage(ctx context.Context, days int, path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("the export needs an absolute path")
	}
	rep, err := e.UsageReport(ctx, days)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"day", "session", "title", "project", "agent", "provider", "model", "input", "output", "cache_read", "cache_write", "calls", "cost_usd", "run", "issue", "commit"})
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	for _, r := range rep.Rows {
		cost := ""
		if r.Priced {
			cost = strconv.FormatFloat(r.Cost, 'f', 6, 64)
		}
		w.Write([]string{r.Day, r.SessionID, cell(r.Title), cell(r.ProjectRoot), r.HarnessID, cell(r.ProviderID), cell(r.Model),
			n(r.InputTokens), n(r.OutputTokens), n(r.CacheReadTokens), n(r.CacheWriteTokens), n(r.Calls), cost, r.Run, cell(r.Issue), r.Commit})
	}
	w.Flush()
	env, err := e.localEnv(filepath.Dir(path), nil)
	if err != nil {
		return err
	}
	return env.FS().WriteFile(path, b.Bytes())
}

// cell keeps a spreadsheet from running text that starts like a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// RecentUsageReport is the last hours of usage (GUI-023).
type RecentUsageReport struct {
	StepMinutes int `json:"stepMinutes"`
	// Starts are when each step begins, empty ones too, in milliseconds since 1970.
	Starts []int64 `json:"starts"`
	// Rows are the usage by step, project, agent and model.
	Rows []RecentRow `json:"rows"`
}

// RecentRow is one step's use by one project, agent and model.
type RecentRow struct {
	Start       int64   `json:"start"`
	ProjectID   string  `json:"projectId"`
	ProjectRoot string  `json:"projectRoot"`
	HarnessID   string  `json:"harnessId"`
	ProviderID  string  `json:"providerId"`
	Model       string  `json:"model"`
	Input       int64   `json:"input"`
	Output      int64   `json:"output"`
	CacheRead   int64   `json:"cacheRead"`
	CacheWrite  int64   `json:"cacheWrite"`
	Calls       int64   `json:"calls"`
	Cost        float64 `json:"cost"`
	Unpriced    int64   `json:"unpriced"`
}

// RecentUsage returns the last hours of usage, up to two days: every 15 minutes
// for up to 12 hours, else every 30, which keeps the bars readable in a pane.
func (e *Engine) RecentUsage(ctx context.Context, hours int) (RecentUsageReport, error) {
	if hours < 1 || hours > 48 {
		return RecentUsageReport{}, fmt.Errorf("recent usage covers 1 to 48 hours, not %d", hours)
	}
	step := 15 * time.Minute
	if hours > 12 {
		step = 30 * time.Minute
	}
	n := int(time.Duration(hours) * time.Hour / step)
	since := time.Now().Truncate(step).Add(-time.Duration(n-1) * step)
	rows, err := e.store.RecentUsage(ctx, since)
	if err != nil {
		return RecentUsageReport{}, err
	}
	out := RecentUsageReport{StepMinutes: int(step / time.Minute), Starts: make([]int64, n), Rows: []RecentRow{}}
	for i := range out.Starts {
		out.Starts[i] = since.Add(time.Duration(i) * step).UnixMilli()
	}
	prices := config.EffectivePrices(e.Config())
	for _, u := range rows {
		i := int(u.Start.Sub(since) / step)
		if i < 0 || i >= n {
			continue
		}
		row := RecentRow{Start: out.Starts[i], ProjectID: u.ProjectID, ProjectRoot: u.ProjectRoot, HarnessID: u.HarnessID, ProviderID: u.ProviderID, Model: u.Model,
			Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Calls: u.Calls}
		if p, ok := config.FindPriceOn(prices, u.ProviderID, u.Model, u.Start.In(time.Local).Format(time.DateOnly)); ok {
			row.Cost = p.Cost(u.Input, u.Output, u.CacheRead, u.CacheWrite, u.CacheWrite1h)
		} else {
			row.Unpriced = u.Calls
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

// book records what one of the app's own model calls (a commit message, a skill's test)
// used, as a usage event in its session or, with none, against the day (PRV-008). A
// call that was cut off books what the provider had reported by then, marked partial.
func (e *Engine) book(sid, providerID, model string, u provider.Usage, partial bool) {
	if u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens == 0 {
		return
	}
	d := event.UsageData{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens, Partial: partial, ProviderID: providerID, Model: model}
	if sid != "" {
		e.emit(sid, event.UsageUpdate, d)
		return
	}
	if err := e.store.AddSessionlessUsage(context.Background(), time.Now(), d); err != nil {
		log.Printf("engine: usage of %s: %v", model, err)
	}
}
