package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// List prices the user fetched (PRV-018), over the ones that ship with the app and
// under the user's own rows. They come from LiteLLM's public price file, one JSON
// object by model, in US dollars per token. It is text from strangers: only names
// and prices are read from it, and only plain ones.

// FetchedPricesFile keeps them in the data folder.
const FetchedPricesFile = "prices.json"

// FetchedPrices is what differs from the built-in list, and the day it was fetched.
type FetchedPrices struct {
	AsOf   string  `json:"asOf"`
	Prices []Price `json:"prices"`
}

// LoadFetchedPrices reads the fetched prices, or none.
func LoadFetchedPrices(dir string) FetchedPrices {
	var f FetchedPrices
	b, err := os.ReadFile(filepath.Join(dir, FetchedPricesFile))
	if err != nil || json.Unmarshal(b, &f) != nil {
		return FetchedPrices{}
	}
	f.Prices, _ = validatePrices(f.Prices)
	return f
}

// SaveFetchedPrices keeps them.
func SaveFetchedPrices(dir string, f FetchedPrices) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, FetchedPricesFile), b)
}

type priceList struct {
	asOf   string
	prices []Price
}

// inForce is the list prices in force, for the whole process as local-only mode is:
// the store tells a long prompt by them too.
var inForce atomic.Pointer[priceList]

func init() { UseFetchedPrices(FetchedPrices{}) }

// UseFetchedPrices puts them in force over the built-in list.
func UseFetchedPrices(f FetchedPrices) {
	asOf := max(PricesAsOf, f.AsOf)
	inForce.Store(&priceList{asOf: asOf, prices: overBuiltin(stillFetched(f))})
}

// ListPrices are the list prices in force and the day they are from.
func ListPrices() ([]Price, string) {
	l := inForce.Load()
	return slices.Clone(l.prices), l.asOf
}

// overBuiltin puts fetched rows before the built-in ones, and of all of them those
// that begin later first, so that a change the built-in list knows of ahead of time
// still comes into force after a fetch.
func overBuiltin(fetched []Price) []Price {
	out := slices.Concat(fetched, builtinPrices)
	slices.SortStableFunc(out, func(a, b Price) int { return cmp.Compare(b.From, a.From) })
	return out
}

// stillFetched leaves out the models a newer built-in list has: an update of the app
// brings its own prices for them.
func stillFetched(f FetchedPrices) []Price {
	if f.AsOf >= PricesAsOf {
		return f.Prices
	}
	return slices.DeleteFunc(slices.Clone(f.Prices), func(p Price) bool {
		return slices.ContainsFunc(builtinPrices, func(b Price) bool { return b.Model == p.Model })
	})
}

// PublicPrice is a model's price in the public file. A price it does not give is -1.
type PublicPrice struct {
	model       string
	short, long rates
	longOver    int64
}

type rates struct{ input, output, read, write, write1h float64 }

// publicVendors are the vendors whose own API prices are taken, by the file's name
// for them, and whether their cache writes are charged: OpenAI's and Google's are
// not counted, since a call's usage does not say.
var publicVendors = map[string]bool{"anthropic": true, "openai": false, "gemini": false}

var (
	publicModel = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	publicLong  = regexp.MustCompile(`^input_cost_per_token_above_([1-9][0-9]{0,4})k_tokens$`)
)

// maxPublicPrice is the most a million tokens can plausibly cost.
const maxPublicPrice = 10_000

// minPublicModels is how few models the file can plausibly price.
const minPublicModels = 10

// ParsePublicPrices reads the public file.
func ParsePublicPrices(b []byte) ([]PublicPrice, error) {
	var file map[string]json.RawMessage
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, errors.New("the price list is not one the app can read")
	}
	byName := map[string]PublicPrice{}
	for key, raw := range file {
		var entry map[string]any
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		vendor, _ := entry["litellm_provider"].(string)
		writes, known := publicVendors[vendor]
		mode, _ := entry["mode"].(string)
		name, prefixed := strings.CutPrefix(key, "gemini/")
		if !known || mode != "chat" && mode != "responses" || !publicModel.MatchString(name) {
			continue
		}
		if _, twice := byName[name]; twice && !prefixed {
			continue
		}
		if p, ok := publicPrice(name, entry, writes); ok {
			byName[name] = p
		}
	}
	if len(byName) < minPublicModels {
		return nil, errors.New("the price list has no prices the app can read")
	}
	out := make([]PublicPrice, 0, len(byName))
	for _, p := range byName {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b PublicPrice) int { return cmp.Compare(a.model, b.model) })
	return out, nil
}

func publicPrice(name string, entry map[string]any, writes bool) (PublicPrice, bool) {
	ok := true
	// rate is a price per million tokens, rounded where dividing it by a million was
	// not exact.
	rate := func(key string) float64 {
		v, given := entry[key]
		if !given || v == nil {
			return -1
		}
		perToken, isNumber := v.(float64)
		r := math.Round(perToken*1e12) / 1e6
		if !isNumber || r < 0 || r > maxPublicPrice {
			ok = false
		}
		return r
	}
	read := func(suffix string) rates {
		r := rates{input: rate("input_cost_per_token" + suffix), output: rate("output_cost_per_token" + suffix), read: rate("cache_read_input_token_cost" + suffix), write: -1, write1h: -1}
		if writes {
			r.write, r.write1h = rate("cache_creation_input_token_cost"+suffix), rate("cache_creation_input_token_cost_above_1hr"+suffix)
		}
		return r
	}
	p := PublicPrice{model: name, short: read("")}
	for key := range entry {
		if m := publicLong.FindStringSubmatch(key); m != nil {
			k, _ := strconv.ParseInt(m[1], 10, 64)
			if over := k * 1000; p.longOver == 0 || over < p.longOver {
				p.longOver = over
			}
		}
	}
	if p.longOver > 0 {
		p.long = read("_above_" + strconv.FormatInt(p.longOver/1000, 10) + "k_tokens")
		ok = ok && p.long.input > 0 && p.long.output > 0
	}
	return p, ok && p.short.input > 0 && p.short.output > 0
}

// or takes the price of old where the file gives none.
func (r rates) or(old Price) rates {
	pick := func(v, old float64) float64 {
		if v < 0 {
			return old
		}
		return v
	}
	return rates{r.input, r.output, pick(r.read, old.CacheRead), pick(r.write, old.CacheWrite), pick(r.write1h, old.CacheWrite1h)}
}

func (r rates) row(model, from string, longOver int64) listPrice {
	return listPrice{model: model, from: from, input: r.input, output: r.output, read: r.read, write: r.write, write1h: r.write1h, longOver: longOver}
}

// MergePublicPrices adds to f what the public file has otherwise than the list in
// force on day. A model without a price gets one for all time. A price that changed
// holds from day, which is when it is first known, so that usage before keeps the
// price it was spent at. A model the file no longer has keeps its price.
func MergePublicPrices(f FetchedPrices, public []PublicPrice, day string) (merged FetchedPrices, added, changed []string) {
	kept := stillFetched(f)
	list := overBuiltin(kept)
	find := func(model string) (Price, bool) {
		i := slices.IndexFunc(list, func(p Price) bool { return p.Model == model && p.From <= day })
		if i < 0 {
			return Price{}, false
		}
		return list[i], true
	}
	undated := map[string]bool{}
	for _, p := range public {
		undated[p.model] = true
	}
	var rows []Price
	for _, p := range public {
		// A dated name goes by the price of its model.
		if m := datedName.FindStringSubmatch(p.model); m != nil {
			if _, listed := find(m[1]); listed || undated[m[1]] {
				continue
			}
		}
		old, known := find(p.model)
		oldLong, _ := find(p.model + LongPromptSuffix)
		from := ""
		if known {
			from = day
		}
		short := p.short.or(old).row(p.model, from, p.longOver).rows()
		same := known && samePrice(short[0], old)
		var long []Price
		if p.longOver > 0 {
			long = p.long.or(oldLong).row(p.model+LongPromptSuffix, from, 0).rows()
			same = same && samePrice(long[0], oldLong)
		}
		if same {
			continue
		}
		// The long prompt's first: the pattern of the dated names would match it too.
		rows = append(append(rows, long...), short...)
		if known {
			changed = append(changed, p.model)
		} else {
			added = append(added, p.model)
		}
	}
	return FetchedPrices{AsOf: day, Prices: append(rows, kept...)}, added, changed
}

func samePrice(a, b Price) bool {
	a.From, b.From = "", ""
	return a == b
}
