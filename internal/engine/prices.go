package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// Today's list prices, fetched when the user asks for them and never otherwise
// (PRV-018, SEC-009). The vendors publish their prices as pages, not as data;
// LiteLLM keeps them in one public file, which names the vendor's page per model.
// The request says nothing about this copy of the app.

const publicPriceList = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"

// maxPriceList bounds the file, about 7 MB in December 2026.
const maxPriceList = 64 << 20

// PriceUpdate is what an update of the list prices did.
type PriceUpdate struct {
	AsOf string `json:"asOf"`
	// Added are the models that had no price, Changed those with another one from
	// today on.
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
}

// UpdatePrices fetches today's list prices and puts them in force. On a failure the
// prices stay as they were.
func (e *Engine) UpdatePrices(ctx context.Context) (PriceUpdate, error) {
	if netguard.LocalOnly() {
		return PriceUpdate{}, errors.New("the app is set to connect to nothing but this computer")
	}
	e.pricesMu.Lock()
	defer e.pricesMu.Unlock()
	address := publicPriceList
	if e.priceList != "" {
		address = e.priceList
	}
	b, err := fetchPriceList(ctx, address)
	if err != nil {
		return PriceUpdate{}, err
	}
	public, err := config.ParsePublicPrices(b)
	if err != nil {
		return PriceUpdate{}, err
	}
	fetched, added, changed := config.MergePublicPrices(config.LoadFetchedPrices(e.dataDir), public, time.Now().Format(time.DateOnly))
	if err := config.SaveFetchedPrices(e.dataDir, fetched); err != nil {
		return PriceUpdate{}, err
	}
	config.UseFetchedPrices(fetched)
	if e.onChange != nil {
		e.onChange(ConfigChange{Files: []string{config.FetchedPricesFile}})
	}
	return PriceUpdate{AsOf: fetched.AsOf, Added: added, Changed: changed}, nil
}

func fetchPriceList(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Freeloop-price-update")
	// The file is at this address or nowhere: a redirect is not followed.
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch the price list: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the price list's server answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxPriceList+1))
	if err != nil {
		return nil, fmt.Errorf("could not fetch the price list: %w", err)
	}
	if len(b) > maxPriceList {
		return nil, errors.New("the price list is too large")
	}
	return b, nil
}
