package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// An agent's own settings can have it ask nobody about what it does, as goose does on a
// provider that is an agent it starts with the questions turned off. No rule, no protected path
// and no mode would then hold, plan mode's promise included, and the session would say nothing
// of it. A preset names such settings (HarnessPreset.AsksNobody). On one of them the agent does
// not start, and takes no message if it changes to one later (SEC-003, OQ-072, issue 179).

// unaskedOn finds one of these settings in what an agent says it can change, and the value it
// has there: "" when there is none.
func unaskedOn(preset config.HarnessPreset, options any) (config.UnaskedSetting, string) {
	raw, err := json.Marshal(options)
	if err != nil {
		return config.UnaskedSetting{}, ""
	}
	var in []struct {
		ID           string `json:"id"`
		CurrentValue any    `json:"currentValue"`
	}
	json.Unmarshal(raw, &in)
	for _, u := range preset.AsksNobody {
		for _, o := range in {
			if v, _ := o.CurrentValue.(string); o.ID == u.Setting && slices.Contains(u.Values, v) {
				return u, v
			}
		}
	}
	return config.UnaskedSetting{}, ""
}

// unasked is why an agent with these settings is not used, or nil.
func unasked(preset config.HarnessPreset, options any) error {
	u, value := unaskedOn(preset, options)
	if value == "" {
		return nil
	}
	why := fmt.Sprintf("%s asks nobody about what it does while its %s is %s, so neither your rules nor the session's mode would hold. %s", preset.Name, u.Setting, value, u.Instead)
	return errors.New(strings.TrimSpace(why))
}

// takeSettings keeps what the agent says of its settings: those the app offers (PRV-014), and
// whether it asks nobody on them.
func (s *session) takeSettings(options any) {
	raw, err := json.Marshal(options)
	if err != nil {
		return
	}
	offered, refused := harness.ParseOptions(raw), unasked(s.preset, options)
	s.mu.Lock()
	s.options, s.refused = offered, refused
	s.mu.Unlock()
}
