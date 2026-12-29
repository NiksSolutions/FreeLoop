package config

import (
	"math"
	"slices"
	"testing"
)

func TestFindPrice(t *testing.T) {
	prices := []Price{
		{ProviderID: "work", Model: "claude-*", Input: 1},
		{Model: "claude-*", Input: 2},
		{Model: "gpt-x", Input: 3},
	}
	for _, c := range []struct {
		provider, model string
		input           float64
		ok              bool
	}{
		{"work", "claude-big", 1, true},
		{"home", "claude-big", 2, true},
		{"home", "gpt-x", 3, true},
		{"home", "gpt-x-mini", 0, false},
		{"home", "", 0, false},
		// An agent's names for a model (PRV-008).
		{"", "openai/gpt-x", 3, true},
		{"", "gpt-x/high", 3, true},
		{"", "local/stand-in", 0, false},
		// A model on the user's own provider is not taken for a cloud model.
		{"ollama", "someone/gpt-x", 0, false},
	} {
		p, ok := FindPrice(prices, c.provider, c.model)
		if ok != c.ok || p.Input != c.input {
			t.Errorf("FindPrice(%s, %s) = %+v, %v", c.provider, c.model, p, ok)
		}
	}
	p := Price{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	if got := p.Cost(1e6, 1e6, 1e6, 1e6, 0); math.Abs(got-22.05) > 1e-9 {
		t.Errorf("cost = %v", got)
	}
}

func TestValidatePrices(t *testing.T) {
	c := Default()
	c.Prices = []Price{{Model: "ok", Input: 1}, {Model: "", Input: 1}, {Model: "[", Input: 1}, {Model: "neg", Output: -2}, {Model: "nan", Input: math.NaN()}}
	issues := c.Validate()
	if len(c.Prices) != 1 || c.Prices[0].Model != "ok" || len(issues) != 4 || issues[0].Field != "prices[1]" {
		t.Errorf("prices = %+v, issues = %+v", c.Prices, issues)
	}
}

// OQ-023: every model with a list price is found under its name and its dated
// names, a long prompt pays the long rate, and an hour's cache write its own.
func TestBuiltinPrices(t *testing.T) {
	prices := builtinPrices
	for _, c := range []struct {
		model         string
		input, output float64
	}{
		{"claude-fable-5-2", 8, 40},
		{"claude-opus-5-6", 4, 20},
		{"claude-sonnet-5-6", 2, 10},
		{"claude-opus-5-5", 4, 20},
		{"claude-opus-4-5-20251101", 5, 25},
		{"claude-opus-4-20250514", 15, 75},
		{"claude-sonnet-4-5-20250929", 3, 15},
		{"claude-haiku-4-5-20251001", 1, 5},
		{"claude-3-5-haiku-20241022", 0.8, 4},
		{"claude-haiku-5-5", 0.1, 0.5},
		{"claude-haiku-5-5 (long prompt)", 0.5, 2.5},
		{"gpt-6.3-astra", 8, 40},
		{"gpt-6.3-astra (long prompt)", 16, 60},
		{"gpt-6.2-sol", 2, 10},
		{"gpt-6.2-sol (long prompt)", 4, 15},
		{"gpt-5", 1.25, 10},
		{"gpt-5-mini", 0.25, 2},
		{"gpt-5-2025-08-07", 1.25, 10},
		{"gpt-5.5-2026-04-23 (long prompt)", 10, 45},
		{"gemini-3.1-pro-preview (long prompt)", 4, 18},
		{"gemini-4-neon", 3, 15},
		{"gemini-helium", 1.5, 7.5},
	} {
		p, ok := FindPrice(prices, "", c.model)
		if !ok || p.Input != c.input || p.Output != c.output {
			t.Errorf("%s: %+v, %v; want %v, %v", c.model, p, ok, c.input, c.output)
		}
	}
	for _, unknown := range []string{"", "llama3.2", "gpt-5-unknown", "anthropic.claude-opus-5-5"} {
		if p, ok := FindPrice(prices, "", unknown); ok {
			t.Errorf("%q priced as %+v", unknown, p)
		}
	}
	for _, c := range []struct {
		model  string
		prompt int64
		want   string
	}{
		{"claude-haiku-5-5", 100_000, "claude-haiku-5-5"},
		{"claude-haiku-5-5", 100_001, "claude-haiku-5-5 (long prompt)"},
		{"claude-opus-5-5", 900_000, "claude-opus-5-5"},
		{"gpt-5.4", 272_001, "gpt-5.4 (long prompt)"},
		{"unknown", 900_000, "unknown"},
	} {
		if got := PricedModel(c.model, c.prompt); got != c.want {
			t.Errorf("PricedModel(%s, %d) = %s", c.model, c.prompt, got)
		}
	}
	opus, _ := FindPrice(prices, "", "claude-opus-5-5")
	if got := opus.Cost(0, 0, 0, 3e6, 1e6); math.Abs(got-18) > 1e-9 {
		t.Errorf("2M 5-minute and 1M 1-hour writes cost %v, want 18", got)
	}
	plain := Price{CacheWrite: 2}
	if got := plain.Cost(0, 0, 0, 1e6, 1e6); math.Abs(got-2) > 1e-9 {
		t.Errorf("a row without an hour's rate charged %v, want 2", got)
	}
}

// Through OpenRouter this model's ID has its vendor in front, and a cache read costs
// a tenth of an input, near enough.
// PRV-008: an agent may write a version's dot as a dash or the other way round, as
// Copilot CLI's claude-opus-5.5 is the list's claude-opus-5-5, and its usage is priced
// by the list's row. Found on 2026-12-09 in real usage: two models Copilot CLI named
// that way counted as free. Only an agent's usage, which names no provider.
func TestAnAgentsSpellingOfAModelIsPriced(t *testing.T) {
	prices := builtinPrices
	for _, c := range [][2]string{
		{"claude-opus-5.5", "claude-opus-5-5"}, {"claude-sonnet-5.5", "claude-sonnet-5-5"}, {"claude-3.5-haiku", "claude-3-5-haiku"},
		{"gpt-5-4", "gpt-5.4"}, {"anthropic/claude-opus-5.5", "claude-opus-5-5"}, {"claude-opus-5.5/high", "claude-opus-5-5"},
		{"gpt-5-4 (long prompt)", "gpt-5.4 (long prompt)"},
	} {
		got, ok := FindPrice(prices, "", c[0])
		want, _ := FindPrice(prices, "", c[1])
		if !ok || got.Model != want.Model || got.Input != want.Input || got.Output != want.Output {
			t.Errorf("%s: %+v, %v; want the price of %s, %+v", c[0], got, ok, c[1], want)
		}
	}
	// The name as written comes first: gpt-5 with a date is not gpt-5.2.
	if p, _ := FindPrice(prices, "", "gpt-5-2025-08-07"); p.Input != 1.25 {
		t.Errorf("gpt-5-2025-08-07 = %+v", p)
	}
	for _, unknown := range []string{"anthropic.claude-opus-5-5", "llama3.2", "gpt-4-1106-preview"} {
		if p, ok := FindPrice(prices, "", unknown); ok {
			t.Errorf("%q priced as %+v", unknown, p)
		}
	}
	if p, ok := FindPrice(prices, "ollama", "claude-opus-5.5"); ok {
		t.Errorf("a provider's own model priced by another spelling: %+v", p)
	}
	// A long prompt is still told apart by the list's row.
	if got := PricedModel("gpt-5-4", 272_001); got != "gpt-5-4 (long prompt)" {
		t.Errorf("PricedModel = %q", got)
	}
}

func TestQwenFlashIsPriced(t *testing.T) {
	p, ok := FindPrice(builtinPrices, "openrouter", "qwen/qwen3.8-flash")
	if !ok || p.Input != 0.15 || p.Output != 0.47 || p.CacheRead != 0.016 {
		t.Errorf("%v %+v", ok, p)
	}
	if _, ok := FindPrice(builtinPrices, "openrouter", "qwen/qwen3.8-max-prime"); ok {
		t.Error("the row reaches another Qwen model, at the wrong price")
	}
}

// PRV-008: a price holds from a day; a day is priced by the newest row that has
// begun by then, so a change of price leaves earlier days as they were.
func TestPriceHoldsFromADay(t *testing.T) {
	prices := []Price{
		{Model: "m", From: "2026-12-01", Input: 4},
		{Model: "m", Input: 2},
	}
	for _, c := range []struct {
		day   string
		input float64
	}{{"2026-11-30", 2}, {"2026-12-01", 4}, {"2027-01-05", 4}} {
		if p, ok := FindPriceOn(prices, "", "m", c.day); !ok || p.Input != c.input {
			t.Errorf("on %s: %+v, %v", c.day, p, ok)
		}
	}
	// Only a row that has begun applies: with none, the model has no price.
	if _, ok := FindPriceOn(prices[:1], "", "m", "2026-11-30"); ok {
		t.Error("a price that has not begun applied")
	}
	// The built-in table's changes of a price are dated too.
	for _, c := range []struct {
		model, day string
		input      float64
	}{
		{"gemini-4-argon", "2026-11-30", 2}, {"gemini-4-argon", "2026-12-01", 4},
		{"gemini-4-carbon", "2026-11-30", 2}, {"gemini-4-carbon", "2026-12-01", 4},
		{"gpt-5.6-sol", "2026-11-29", 4}, {"gpt-5.6-sol", "2026-11-30", 5},
		{"gpt-5.6-sol (long prompt)", "2026-11-29", 8}, {"gpt-5.6-sol (long prompt)", "2026-11-30", 10},
		{"gemini-3.8-flash", "2026-12-31", 0.75}, {"gemini-3.8-flash", "2027-01-01", 1.5},
		{"gemini-2.5-pro", "2026-11-30", 1.25}, {"gemini-2.5-pro", "2026-12-01", 0.75}, {"gemini-2.5-pro", "2027-01-01", 1.5},
		{"gemini-2.5-pro (long prompt)", "2026-11-30", 2.5}, {"gemini-2.5-pro (long prompt)", "2026-12-01", 0.75},
	} {
		if p, ok := FindPriceOn(builtinPrices, "", c.model, c.day); !ok || p.Input != c.input {
			t.Errorf("%s on %s: %+v, %v; want %v", c.model, c.day, p, ok, c.input)
		}
	}
	// A long prompt's price changes on the day its model's does.
	days := map[string][]string{}
	for _, l := range listPrices {
		days[l.model] = append(days[l.model], l.from)
	}
	for _, l := range listPrices {
		if long := l.model + LongPromptSuffix; l.longOver > 0 && !slices.Equal(days[long], days[l.model]) {
			t.Errorf("%s has prices from %q, and for a long prompt from %q", l.model, days[l.model], days[long])
		}
	}
	c := Default()
	c.Prices = []Price{{Model: "ok", From: "soon", Input: 1}, {Model: "ok", From: "2026-12-01", Input: 1}}
	if issues := c.Validate(); len(c.Prices) != 1 || len(issues) != 1 {
		t.Errorf("prices = %+v, issues = %+v", c.Prices, issues)
	}
}
