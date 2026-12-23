package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// What a workflow run cost (WFL-015): from the usage each of its sessions recorded,
// priced as the Usage page prices it, each call at the price of its day. Planning is the session
// the run was started from, up to the moment it began; Issues and Reviews are the
// run's sessions. In a run of several issues at once (WFL-007) the merge sessions are
// the issues' work, so they count in Issues, and Merges says how much of it they
// were. An unpriced model, or an agent that gave no tokens, is said, never counted
// as nothing.
//
// The Board asks every few seconds, so every part comes from the usage per day and
// session the store keeps, as the Usage page's do, a deleted session's included, and no
// transcript is read (NFR-PERF-002). Usage per day cannot tell a call before the run
// began from a later one that day, so the planning session's rows are kept in the run
// as it begins.

// CostByModel is what one model cost in a part of a run.
type CostByModel struct {
	ProviderID string  `json:"providerId"`
	Model      string  `json:"model"`
	Cost       float64 `json:"cost"`
	Priced     bool    `json:"priced"`
}

// CostPart is a part of a run's cost: the priced sum, its models, and whether
// anything in it has no price or no tokens.
type CostPart struct {
	Cost     float64       `json:"cost"`
	Unpriced bool          `json:"unpriced"`
	Models   []CostByModel `json:"models"`
}

// IssueCost is an issue's session, review and merge sessions, with the commit the
// issue ended at.
type IssueCost struct {
	CostPart
	Issue  string `json:"issue"`
	Commit string `json:"commit"`
}

// RunCost is a run's cost, in parts and by issue.
type RunCost struct {
	RunID    string   `json:"runId"`
	Planning CostPart `json:"planning"`
	Issues   CostPart `json:"issues"`
	// Merges is the part of Issues that was merge sessions; nothing in a run of one
	// issue at a time.
	Merges   CostPart    `json:"merges"`
	Reviews  CostPart    `json:"reviews"`
	Total    float64     `json:"total"`
	Unpriced bool        `json:"unpriced"`
	PerIssue []IssueCost `json:"perIssue"`
}

// RunCost says what a run cost.
func (e *Engine) RunCost(ctx context.Context, runID string) (RunCost, error) {
	all, err := e.runs()
	if err != nil {
		return RunCost{}, err
	}
	i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.ID == runID })
	if i < 0 {
		return RunCost{}, errors.New("no such run")
	}
	return e.runCost(ctx, all.Runs[i]), nil
}

func (e *Engine) runCost(ctx context.Context, r config.AFKRun) RunCost {
	prices := config.EffectivePrices(e.Config())
	out := RunCost{RunID: r.ID, PerIssue: []IssueCost{}}
	if r.PlanningSession != "" {
		out.Planning = e.planningCost(ctx, prices, r)
	}
	var issues, reviews, merges []string
	helpers := e.helpersBy(ctx)
	for _, s := range r.Steps {
		issues, reviews, merges = append(issues, s.SessionID), append(reviews, s.ReviewID), append(merges, s.Merges()...)
		// An issue's helpers worked on it (HRN-023), and a merge session's on its merge.
		issues = append(issues, helpers[s.SessionID]...)
		for _, m := range s.Merges() {
			merges = append(merges, helpers[m]...)
		}
	}
	used := e.usedBy(ctx, slices.Concat(issues, reviews, merges))
	// An issue the user sent back has a step for each time it was done (WFL-016).
	for i, s := range r.Steps {
		if s.Again > 0 {
			continue
		}
		var sids []string
		commit := ""
		for _, st := range r.Steps[i:] {
			if st.Issue == s.Issue {
				sids, commit = append(sids, stepSessionsWith(st, helpers)...), cmp.Or(st.Commit, commit)
			}
		}
		out.PerIssue = append(out.PerIssue, IssueCost{CostPart: used.cost(prices, sids...), Issue: s.Issue, Commit: commit})
	}
	out.Issues = used.cost(prices, slices.Concat(issues, merges)...)
	out.Merges = used.cost(prices, merges...)
	out.Reviews = used.cost(prices, reviews...)
	out.Total = out.Planning.Cost + out.Issues.Cost + out.Reviews.Cost
	out.Unpriced = out.Planning.Unpriced || out.Issues.Unpriced || out.Reviews.Unpriced
	return out
}

// stepSessions are the sessions that worked on a step's issue: its own, its review
// and its merge sessions.
func stepSessions(s config.AFKStep) []string {
	return append([]string{s.SessionID, s.ReviewID}, s.Merges()...)
}

// stepSessionsWith is stepSessions with the helpers of the issue's session and its
// merge sessions (HRN-023), from helpers by the session they work for.
func stepSessionsWith(s config.AFKStep, helpers map[string][]string) []string {
	out := stepSessions(s)
	for _, sid := range append([]string{s.SessionID}, s.Merges()...) {
		out = append(out, helpers[sid]...)
	}
	return out
}

// issueCost is the cost of a run's steps for an issue: one, and one more for each time
// the user sent it back (WFL-016).
func (e *Engine) issueCost(ctx context.Context, steps ...config.AFKStep) IssueCost {
	var out IssueCost
	var sids []string
	helpers := e.helpersBy(ctx)
	for _, s := range steps {
		sids = append(sids, stepSessionsWith(s, helpers)...)
		out.Issue, out.Commit = s.Issue, cmp.Or(s.Commit, out.Commit)
	}
	out.CostPart = e.sessionCost(ctx, config.EffectivePrices(e.Config()), sids...)
	return out
}

// sessionCost prices what the sessions' model calls used, by model.
func (e *Engine) sessionCost(ctx context.Context, prices []config.Price, sids ...string) CostPart {
	return e.usedBy(ctx, sids).cost(prices, sids...)
}

// sessionsUsed is what sessions used per day and model, as the store counted it from
// their usage events (store.UsageReader), so a run costs what its calls cost on the
// Usage page: a fork's copied calls were counted in its source.
type sessionsUsed struct {
	rows map[string][]config.DayUsage
	err  error
}

// usedBy reads what the sessions used from the store's usage per day.
func (e *Engine) usedBy(ctx context.Context, sids []string) sessionsUsed {
	rows, err := e.store.SessionsUsage(ctx, sids)
	return sessionsUsed{rows: rows, err: err}
}

// cost prices what some of the sessions used, by model. Usage that could not be read
// is said as unpriced, not counted as nothing.
func (s sessionsUsed) cost(prices []config.Price, sids ...string) CostPart {
	var rows []config.DayUsage
	unread := false
	for _, sid := range sids {
		if sid != "" {
			rows, unread = append(rows, s.rows[sid]...), unread || s.err != nil
		}
	}
	part := priceRows(prices, rows)
	part.Unpriced = part.Unpriced || unread
	return part
}

// priceRows prices usage per day by model (priceCalls). A turn an agent reported no
// tokens for is said as unpriced.
func priceRows(prices []config.Price, rows []config.DayUsage) CostPart {
	var calls []usedOn
	unreported := false
	for _, r := range rows {
		unreported = unreported || r.Unreported > 0
		// Only calls with tokens are counted (store.UsageReader.Read); a row has none
		// when it holds only turns the agent reported nothing for.
		if r.Input+r.Output+r.CacheRead+r.CacheWrite <= 0 {
			continue
		}
		calls = append(calls, usedOn{day: r.Day, u: store.Used{ProviderID: r.ProviderID, Model: r.Model,
			Input: r.Input, Output: r.Output, CacheRead: r.CacheRead, CacheWrite: r.CacheWrite, CacheWrite1h: r.CacheWrite1h, Calls: r.Calls}})
	}
	part := priceCalls(prices, calls)
	part.Unpriced = part.Unpriced || unreported
	return part
}

// planningSoFar is what a planning session has spent as a run begins, from its usage
// per day brought up to its transcript, and the moment the run begins, which those
// rows hold for. Nil when there is no planning session or its usage cannot be read,
// which leaves the planning to be read from the transcript when first asked.
func (e *Engine) planningSoFar(ctx context.Context, sid string) ([]config.DayUsage, time.Time) {
	if sid == "" {
		return nil, time.Now().UTC()
	}
	rows, at, err := e.store.SessionUsageNow(ctx, sid)
	if err != nil {
		log.Printf("engine: the planning of a run from %s: %v", sid, err)
		return nil, time.Now().UTC()
	}
	if rows == nil {
		// Nothing spent, which is kept, apart from nothing kept (nil).
		rows = []config.DayUsage{}
	}
	return rows, at.UTC()
}

// plannedUse is what a run's planning session's calls used before the run began.
type plannedUse struct {
	calls      []usedOn
	unreported bool
}

// planningCost prices what a run's planning session's calls used before the run began:
// the rows kept as it began. A run recorded before they were kept (1.0.2), or whose
// planning could not be read then, has none; its planning session's transcript is read
// up to the start the first time, and what it used kept: once the start has passed no
// call can come before it.
func (e *Engine) planningCost(ctx context.Context, prices []config.Price, r config.AFKRun) CostPart {
	if r.PlanningUsage != nil {
		return priceRows(prices, r.PlanningUsage)
	}
	key := r.ID + "\x00" + r.PlanningSession + "\x00" + r.StartedAt.Format(time.RFC3339Nano)
	var p plannedUse
	if v, ok := e.planned.Load(key); ok {
		p = v.(plannedUse)
	} else {
		var err error
		p.calls, p.unreported, err = e.foldUse(ctx, r.StartedAt, r.PlanningSession)
		if err == nil && !r.StartedAt.IsZero() && time.Now().After(r.StartedAt) {
			e.planned.Store(key, p)
		}
	}
	part := priceCalls(prices, p.calls)
	part.Unpriced = part.Unpriced || p.unreported
	return part
}

// foldUse reads what the sessions' model calls used, before a moment when one is
// given, from their transcripts, as the store's usage per day reads them. A session
// that cannot be read adds nothing, and the error says so.
func (e *Engine) foldUse(ctx context.Context, before time.Time, sids ...string) ([]usedOn, bool, error) {
	var calls []usedOn
	unreported := false
	var errs []error
	for _, sid := range sids {
		if sid == "" {
			continue
		}
		// As every total of usage reads it (store.UsageReader).
		usage, err := e.store.SessionUsageReader(ctx, sid)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		evs, err := e.store.Events(ctx, sid, 0)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		usage.FromStart(evs)
		for _, ev := range evs {
			u, ok := usage.Read(ev)
			if !ok || (!before.IsZero() && !ev.TS.Before(before)) {
				continue
			}
			if u.Unreported {
				unreported = true
				continue
			}
			// The day as the store counts usage by day.
			calls = append(calls, usedOn{day: ev.TS.In(time.Local).Format(time.DateOnly), u: u})
		}
	}
	return calls, unreported, errors.Join(errs...)
}

// usedOn is what a model call used, and on which day (YYYY-MM-DD).
type usedOn struct {
	day string
	u   store.Used
}

// priceCalls sums calls by model, each at the price that held on its day, as the
// Usage page prices them (config.FindPriceOn).
func priceCalls(prices []config.Price, calls []usedOn) CostPart {
	type key struct{ provider, model, day string }
	type tokens struct{ in, out, cr, cw, cw1h int64 }
	used := map[key]*tokens{}
	var order []key
	for _, c := range calls {
		// The model is the one the tokens count under, a long prompt's apart.
		k := key{c.u.ProviderID, c.u.Model, c.day}
		t := used[k]
		if t == nil {
			t = &tokens{}
			used[k] = t
			order = append(order, k)
		}
		t.in, t.out, t.cr, t.cw, t.cw1h = t.in+c.u.Input, t.out+c.u.Output, t.cr+c.u.CacheRead, t.cw+c.u.CacheWrite, t.cw1h+c.u.CacheWrite1h
	}
	part := CostPart{Models: []CostByModel{}}
	index := map[[2]string]int{}
	for _, k := range order {
		i, seen := index[[2]string{k.provider, k.model}]
		if !seen {
			i = len(part.Models)
			index[[2]string{k.provider, k.model}] = i
			part.Models = append(part.Models, CostByModel{ProviderID: k.provider, Model: k.model, Priced: true})
		}
		m := &part.Models[i]
		if p, ok := config.FindPriceOn(prices, k.provider, k.model, k.day); ok {
			t := used[k]
			c := p.Cost(t.in, t.out, t.cr, t.cw, t.cw1h)
			m.Cost += c
			part.Cost += c
		} else {
			m.Priced = false
			part.Unpriced = true
		}
	}
	return part
}

// runWork is the run, issue and commit a session worked on.
type runWork struct{ run, label, issue, commit string }

// runSessions maps the sessions of AFK runs, their issues', reviews' and merges', to
// what they worked on.
func (e *Engine) runSessions(ctx context.Context) map[string]runWork {
	out := map[string]runWork{}
	all, err := e.runs()
	if err != nil {
		return out
	}
	names := map[string]string{}
	if projects, err := e.store.ListProjects(ctx); err == nil {
		for _, p := range projects {
			names[p.ID] = p.Name
		}
	}
	helpers := e.helpersBy(ctx)
	for _, r := range all.Runs {
		label := fmt.Sprintf("%s · %s", cmp.Or(names[r.ProjectID], filepath.Base(r.ProjectRoot)), r.StartedAt.Local().Format("2006-01-02 15:04"))
		for _, s := range r.Steps {
			for _, sid := range stepSessionsWith(s, helpers) {
				if sid != "" {
					out[sid] = runWork{run: r.ID, label: label, issue: s.Issue, commit: s.Commit}
				}
			}
		}
	}
	return out
}

// pullRequestCost is the line a pull request drafted from a run's branch carries:
// what the run cost, by part and model. Empty for a session of no run. The session of a
// run of several issues at once that holds its branch works on no issue, and its pull
// request is the whole run's (WFL-007).
func (e *Engine) pullRequestCost(ctx context.Context, sid string) string {
	run := e.runSessions(ctx)[sid].run
	if all, err := e.runs(); err == nil && run == "" {
		if i := slices.IndexFunc(all.Runs, func(r config.AFKRun) bool { return r.Anchor == sid }); i >= 0 {
			run = all.Runs[i].ID
		}
	}
	if run == "" {
		return ""
	}
	rc, err := e.RunCost(ctx, run)
	if err != nil {
		return ""
	}
	var parts []string
	for _, p := range []struct {
		name string
		part CostPart
	}{{"Planning", rc.Planning}, {"Issues", rc.Issues}, {"Reviews", rc.Reviews}} {
		if len(p.part.Models) == 0 {
			continue
		}
		var models []string
		for _, m := range p.part.Models {
			// An agent that names no model adds no empty name.
			if m.Model != "" && !slices.Contains(models, m.Model) {
				models = append(models, m.Model)
			}
		}
		line := fmt.Sprintf("%s %s", p.name, costWords(p.part.Cost, p.part.Unpriced))
		if len(models) > 0 {
			line += " on " + strings.Join(models, ", ")
		}
		parts = append(parts, line)
	}
	if len(parts) == 0 {
		return ""
	}
	parts = append(parts, "total "+costWords(rc.Total, rc.Unpriced))
	return "Cost of this AFK run, estimated by Freeloop: " + strings.Join(parts, " · ") + "."
}

// costWords writes an amount in US dollars, saying when part of it has no price.
func costWords(cost float64, unpriced bool) string {
	if unpriced && cost == 0 {
		return "unpriced"
	}
	out := fmt.Sprintf("$%.2f", cost)
	if cost > 0 && cost < 0.01 {
		out = "<$0.01"
	}
	if unpriced {
		out += " + unpriced"
	}
	return out
}
