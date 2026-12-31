package acp

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"

	sdk "github.com/coder/acp-go-sdk"
)

// An account's limits, for an agent built on the Claude Agent SDK (GUI-028). The
// agent says how much of each it has used, since it is the one signed in. Only these
// numbers are read: Freeloop never sees the sign-in, which is what lets a subscription
// be used through it at all (HRN-008).

// sdkRateLimit is a rate_limit_event's rate_limit_info (checked with Claude Code
// through adapter 0.99.1, and in adapter 0.119.2's code, which reads the same). Utilization is a share of one in the windows, and matches
// what /usage prints as a percentage.
type sdkRateLimit struct {
	// Type is the window that refused the request, when one did. Status is rejected then, and
	// ResetsAt when that window starts anew.
	Type           string                    `json:"rateLimitType"`
	Status         string                    `json:"status"`
	ResetsAt       int64                     `json:"resetsAt"`
	UnifiedWindows map[string]sdkLimitWindow `json:"unifiedWindows"`
}

type sdkLimitWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    int64    `json:"resetsAt"`
	Status      string   `json:"status"`
}

// limitLabels names the windows in words. A window with no name here still shows.
var limitLabels = map[string]string{
	"five_hour":   "5-hour limit",
	"seven_day":   "Weekly limit",
	"monthly_cap": "Monthly spend limit",
}

func limitLabel(id string) string {
	if label, ok := limitLabels[id]; ok {
		return label
	}
	words := strings.ReplaceAll(id, "_", " ")
	return strings.ToUpper(words[:1]) + words[1:] + " limit"
}

// limitStatus puts the agent's word in the event's. An unknown one reads as allowed:
// nothing has been refused that the agent said so of.
func limitStatus(status string) string {
	switch status {
	case "allowed_warning":
		return "warning"
	case "rejected":
		return "rejected"
	}
	return "allowed"
}

// limitWindows are a report's windows, the shortest-lived first. One without a figure
// or a reset time says nothing that can be shown.
func limitWindows(r *sdkRateLimit) []event.LimitWindow {
	out := []event.LimitWindow{}
	for id, w := range r.UnifiedWindows {
		if id == "" || w.Utilization == nil || w.ResetsAt <= 0 {
			continue
		}
		out = append(out, event.LimitWindow{
			ID: id, Label: limitLabel(id), ResetsAt: w.ResetsAt, Status: limitStatus(w.Status),
			UsedPercent: min(100, max(0, *w.Utilization*100)),
		})
	}
	slices.SortFunc(out, func(a, b event.LimitWindow) int {
		if a.ResetsAt != b.ResetsAt {
			return int(a.ResetsAt - b.ResetsAt)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// reportLimits records a report that differs from the last. The agent sends one with
// every model call, and they rarely change.
func (s *session) reportLimits(r *sdkRateLimit) {
	if r == nil {
		return
	}
	windows := limitWindows(r)
	if len(windows) == 0 {
		return
	}
	s.mu.Lock()
	same := slices.Equal(s.lastLimits, windows)
	s.lastLimits = windows
	s.mu.Unlock()
	if !same {
		s.p.Emit(event.LimitUpdate, event.LimitData{Source: s.preset.Name, Windows: windows})
	}
}

// quotaExceeded is ACP's code for a prompt refused since a limit of the account is used
// up (the protocol's "Quota exceeded", unstable as of 2026-12-26).
const quotaExceeded = -32003

// quotaError is the data that comes with it. An agent may leave out any of it. RateLimit
// is what one on the Claude Agent SDK adds: the report that refused the prompt.
type quotaError struct {
	PoolID    string        `json:"poolId"`
	MeterID   string        `json:"meterId"`
	ResetsAt  string        `json:"resetsAt"`
	RateLimit *sdkRateLimit `json:"rateLimit"`
}

// window is the limit that refused the prompt, or "" when the answer names none: Claude
// Code's adapter gives too many requests at once the same code, which passes in seconds
// and is no limit of the account.
func (q quotaError) window() string {
	r := q.RateLimit
	switch {
	case r != nil && r.Type != "" && (q.MeterID == "" || q.PoolID == r.Type):
		// A model's own weekly limit is the meter seven_day, as the account's is, in a
		// pool that has the window's name.
		return r.Type
	case q.MeterID != "":
		return q.MeterID
	case q.ResetsAt != "":
		return "usage"
	}
	return ""
}

// reportRefusal records the limit for which the agent refused a prompt and when it resets,
// so that what waits for it can (WFL-005). It does so each time, also right after the
// agent's own report of the same: that one says how full a limit is, and a full one
// refuses nothing while extra usage pays.
func (s *session) reportRefusal(err error) {
	var re *sdk.RequestError
	if !errors.As(err, &re) || re.Code != quotaExceeded {
		return
	}
	var q quotaError
	if json.Unmarshal(re.Data, &q) != nil {
		return
	}
	id := q.window()
	if id == "" {
		return
	}
	windows := []event.LimitWindow{}
	if q.RateLimit != nil {
		windows = limitWindows(q.RateLimit)
	}
	i := slices.IndexFunc(windows, func(w event.LimitWindow) bool { return w.ID == id })
	if i < 0 {
		i = len(windows)
		windows = append(windows, event.LimitWindow{ID: id, Label: limitLabel(id), UsedPercent: 100})
	}
	windows[i].Status = "rejected"
	// The answer's own time counts: when a retry can pass.
	if at, err := time.Parse(time.RFC3339, q.ResetsAt); err == nil {
		windows[i].ResetsAt = at.Unix()
	}
	s.p.Emit(event.LimitUpdate, event.LimitData{Source: s.preset.Name, Windows: windows, Refused: id})
}
