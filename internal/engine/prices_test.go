package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// PRV-018: the prices are fetched only when asked for, without a word about this copy
// of the app, are in force at once and after a restart, and stay as they were when a
// fetch fails or local-only mode refuses it. Not parallel: the list prices and
// local-only mode are the whole process's.
func TestUpdatePrices(t *testing.T) {
	t.Cleanup(func() { config.UseFetchedPrices(config.FetchedPrices{}) })
	var hits atomic.Int32
	var status atomic.Int32
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if ua := r.Header.Get("User-Agent") + "|" + r.URL.RawQuery; ua != "Freeloop-price-update|" {
			t.Errorf("the request said %q", ua)
		}
		if code := int(status.Load()); code != http.StatusOK {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(code)
			return
		}
		var b strings.Builder
		for i := range 12 {
			fmt.Fprintf(&b, `"fetched-%d":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":3e-06,"output_cost_per_token":4e-06},`, i)
		}
		io.WriteString(w, "{"+strings.TrimSuffix(b.String(), ",")+"}")
	}))
	defer srv.Close()
	dir := t.TempDir()
	e := openTest(t, dir)
	e.priceList = srv.URL
	priced := func() bool {
		p, ok := config.FindPrice(config.EffectivePrices(e.Config()), "", "fetched-3")
		return ok && p.Input == 3 && p.Output == 4
	}
	if hits.Load() != 0 || priced() {
		t.Fatal("prices were fetched unasked")
	}

	netguard.SetLocalOnly(true)
	_, err := e.UpdatePrices(context.Background())
	netguard.SetLocalOnly(false)
	if err == nil || hits.Load() != 0 {
		t.Errorf("local-only mode: %v, %d requests", err, hits.Load())
	}
	for _, code := range []int{http.StatusFound, http.StatusNotFound} {
		status.Store(int32(code))
		if _, err := e.UpdatePrices(context.Background()); err == nil || priced() {
			t.Errorf("answered %d: %v", code, err)
		}
	}
	if hits.Load() != 2 {
		t.Errorf("%d requests: a redirect was followed", hits.Load())
	}
	status.Store(http.StatusOK)
	u, err := e.UpdatePrices(context.Background())
	if err != nil || len(u.Added) != 12 || len(u.Changed) != 0 || !priced() {
		t.Fatalf("%+v, %v", u, err)
	}
	if _, asOf := config.ListPrices(); asOf != u.AsOf {
		t.Errorf("as of %s, want %s", asOf, u.AsOf)
	}
	e.Close()

	config.UseFetchedPrices(config.FetchedPrices{})
	e = openTest(t, dir)
	defer e.Close()
	if !priced() {
		t.Error("the fetched prices are gone after a restart")
	}
}
