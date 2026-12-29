package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// publicFile is a public price list with the entries given and enough others to be
// taken for one.
func publicFile(t *testing.T, entries map[string]map[string]any) []byte {
	t.Helper()
	all := map[string]any{"sample_spec": map[string]any{"input_cost_per_token": "a text", "litellm_provider": "one of these"}}
	for i := range minPublicModels {
		all[fmt.Sprintf("filler-%d", i)] = map[string]any{"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 1e-6, "output_cost_per_token": 2e-6}
	}
	for name, e := range entries {
		all[name] = e
	}
	b, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func public(t *testing.T, entries map[string]map[string]any) []PublicPrice {
	t.Helper()
	out, err := ParsePublicPrices(publicFile(t, entries))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func chat(vendor string, input, output float64, more map[string]any) map[string]any {
	e := map[string]any{"litellm_provider": vendor, "mode": "chat", "input_cost_per_token": input / 1e6, "output_cost_per_token": output / 1e6}
	for k, v := range more {
		e[k] = v
	}
	return e
}

// daysOn is the day n days after the built-in list's, which has the last word over a fetch
// before it.
func daysOn(t *testing.T, n int) string {
	t.Helper()
	day, err := time.Parse(time.DateOnly, PricesAsOf)
	if err != nil {
		t.Fatal(err)
	}
	return day.AddDate(0, 0, n).Format(time.DateOnly)
}

// PRV-018: a new model is priced on every day; a changed price holds from the day it
// was fetched; what is the same stays as it is, and so does all of it the next time.
func TestFetchedPrices(t *testing.T) {
	list := public(t, map[string]map[string]any{
		"claude-new-9": chat("anthropic", 4, 20, map[string]any{"cache_read_input_token_cost": 2e-7, "cache_creation_input_token_cost": 5e-6, "cache_creation_input_token_cost_above_1hr": 8e-6,
			"input_cost_per_token_above_100k_tokens": 8e-6, "output_cost_per_token_above_100k_tokens": 3e-5, "input_cost_per_token_above_100k_tokens_batches": 1e-6}),
		// OpenAI's cache writes are not counted, so they are no change of price.
		"gpt-5.4-mini":            chat("openai", 0.75, 4.5, map[string]any{"cache_read_input_token_cost": 7.5e-8, "cache_creation_input_token_cost": 1e-6}),
		"gpt-4.1":                 chat("openai", 3, 9, nil),
		"claude-opus-4-20250514":  chat("anthropic", 1, 1, nil),
		"gemini-3.5-flash-lite":   chat("vertex_ai-language-models", 9, 9, nil),
		"gemini/gemini-new-flash": chat("gemini", 1, 3, nil),
	})
	before, fetched, later := daysOn(t, 0), daysOn(t, 1), daysOn(t, 2)
	f, added, changed := MergePublicPrices(FetchedPrices{}, list, fetched)
	added = slices.DeleteFunc(added, func(s string) bool { return s[:6] == "filler" })
	if !slices.Equal(added, []string{"claude-new-9", "gemini-new-flash"}) || !slices.Equal(changed, []string{"gpt-4.1"}) {
		t.Fatalf("added %v, changed %v", added, changed)
	}
	prices := overBuiltin(f.Prices)
	for _, c := range []struct {
		model, day          string
		input, output, read float64
	}{
		{"claude-new-9", "2026-01-01", 4, 20, 0.2},
		{"claude-new-9-20261220", fetched, 4, 20, 0.2},
		{"claude-new-9 (long prompt)", fetched, 8, 30, 0},
		{"gpt-4.1", before, 2, 8, 0.5},
		// The file gives no price for a cache read, so the one known stays.
		{"gpt-4.1", fetched, 3, 9, 0.5},
		{"gpt-4.1-2025-04-14", fetched, 3, 9, 0.5},
		{"claude-opus-4-20250514", fetched, 15, 75, 1.5},
		{"gemini-3.5-flash-lite", fetched, 0.3, 2.5, 0.03},
	} {
		p, ok := FindPriceOn(prices, "", c.model, c.day)
		if !ok || p.Input != c.input || p.Output != c.output || p.CacheRead != c.read {
			t.Errorf("%s on %s: %+v, %v", c.model, c.day, p, ok)
		}
	}
	if p, _ := FindPriceOn(prices, "", "claude-new-9", fetched); p.CacheWrite != 5 || p.CacheWrite1h != 8 || p.LongPromptOver != 100_000 {
		t.Errorf("claude-new-9 = %+v", p)
	}
	again, added, changed := MergePublicPrices(f, list, later)
	if len(added)+len(changed) != 0 || len(again.Prices) != len(f.Prices) || again.AsOf != later {
		t.Errorf("a second time: added %v, changed %v", added, changed)
	}
}

// A price the built-in list knows will change still changes after a fetch before it.
func TestAFetchKeepsAPriceToCome(t *testing.T) {
	list := public(t, map[string]map[string]any{"gemini/gemini-4-argon": chat("gemini", 3, 15, map[string]any{"cache_read_input_token_cost": 1e-7})})
	f, _, changed := MergePublicPrices(FetchedPrices{}, list, "2026-11-20")
	if !slices.Equal(changed, []string{"gemini-4-argon"}) {
		t.Fatalf("changed %v", changed)
	}
	for day, want := range map[string]float64{"2026-11-19": 2, "2026-11-20": 3, "2026-12-01": 4} {
		if p, _ := FindPriceOn(overBuiltin(f.Prices), "", "gemini-4-argon", day); p.Input != want {
			t.Errorf("on %s: %v, want %v", day, p.Input, want)
		}
	}
}

// A built-in list newer than the fetch has the last word on the models it names.
func TestANewerBuiltinListWins(t *testing.T) {
	old := FetchedPrices{AsOf: "2026-11-01", Prices: []Price{{Model: "gpt-4.1", From: "2026-11-01", Input: 7}, {Model: "only-fetched", Input: 5}}}
	prices := overBuiltin(stillFetched(old))
	if p, _ := FindPriceOn(prices, "", "gpt-4.1", "2026-12-24"); p.Input != 2 {
		t.Errorf("gpt-4.1 = %+v", p)
	}
	if p, _ := FindPriceOn(prices, "", "only-fetched", "2026-12-24"); p.Input != 5 {
		t.Errorf("only-fetched = %+v", p)
	}
}

// What is not a plain name with plausible prices is left out, and a file with next to
// nothing in it is refused.
func TestPublicPricesAreChecked(t *testing.T) {
	list := public(t, map[string]map[string]any{
		"claude-*":        chat("anthropic", 1, 1, nil),
		"x (long prompt)": chat("openai", 1, 1, nil),
		"openai/slash":    chat("openai", 1, 1, nil),
		"negative":        chat("openai", -1, 1, nil),
		"huge":            chat("openai", 1e9, 1, nil),
		"free":            chat("openai", 0, 0, nil),
		"other-vendor":    chat("azure", 1, 1, nil),
		"a-text":          {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": "1", "output_cost_per_token": 1e-6},
		"a-picture":       {"litellm_provider": "openai", "mode": "image_generation", "input_cost_per_token": 1e-6, "output_cost_per_token": 1e-6},
	})
	if len(list) != minPublicModels {
		t.Errorf("%d models: %+v", len(list), list)
	}
	for _, bad := range []string{"", "<html>", "[]", "{}", `{"gpt-x":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":1e-6,"output_cost_per_token":1e-6}}`} {
		if _, err := ParsePublicPrices([]byte(bad)); err == nil {
			t.Errorf("%q was read as a price list", bad)
		}
	}
}

func TestFetchedPricesAreKept(t *testing.T) {
	dir := t.TempDir()
	if f := LoadFetchedPrices(dir); f.AsOf != "" || len(f.Prices) != 0 {
		t.Errorf("none: %+v", f)
	}
	want := FetchedPrices{AsOf: "2026-12-24", Prices: []Price{{Model: "m", Input: 1, LongPromptOver: 1000}}}
	if err := SaveFetchedPrices(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := LoadFetchedPrices(dir); got.AsOf != want.AsOf || !slices.Equal(got.Prices, want.Prices) {
		t.Errorf("got %+v", got)
	}
	os.WriteFile(filepath.Join(dir, FetchedPricesFile), []byte(`{"asOf":"2026-12-24","prices":[{"model":"m","input":-1}]}`), 0o600)
	if got := LoadFetchedPrices(dir); len(got.Prices) != 0 {
		t.Errorf("a negative price was kept: %+v", got)
	}
}
