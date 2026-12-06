package provider

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAQuietStreamEnds(t *testing.T) {
	old := StallTimeout
	StallTimeout = 100 * time.Millisecond
	defer func() { StallTimeout = old }()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("first"))
		w.(http.Flusher).Flush()
		if r.URL.Path == "/slow" {
			for range 4 {
				time.Sleep(50 * time.Millisecond)
				w.Write([]byte("more"))
				w.(http.Flusher).Flush()
			}
			return
		}
		<-release
	}))
	defer srv.Close()
	defer close(release)
	resp, err := KeyClient().Get(srv.URL + "/quiet")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); !errors.Is(err, ErrStalled) {
		t.Errorf("a quiet stream gave %v", err)
	}
	if retry, _ := Retryable(ErrStalled); !retry {
		t.Error("a stalled call is not retried")
	}
	// Slow is not stalled: each byte starts the wait over.
	resp, err = KeyClient().Get(srv.URL + "/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Errorf("a slow stream gave %v", err)
	}
}

// A server loading a model has LoadTimeout for its first byte, whether its
// headers come first or with it; after that byte StallTimeout holds again, and
// one that sends nothing at all still ends.
func TestALoadingServerHasLongerForItsFirstByte(t *testing.T) {
	defer func(s, l time.Duration) { StallTimeout, LoadTimeout = s, l }(StallTimeout, LoadTimeout)
	StallTimeout, LoadTimeout = 100*time.Millisecond, time.Second
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/headers-first":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			time.Sleep(400 * time.Millisecond)
		case "/loads":
			time.Sleep(400 * time.Millisecond)
		case "/then-quiet":
			w.Write([]byte("first"))
			w.(http.Flusher).Flush()
			<-release
			return
		case "/silent":
			<-release
			return
		}
		w.Write([]byte("loaded"))
	}))
	defer srv.Close()
	defer close(release)
	read := func(client *http.Client, path string) (string, error) {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	for _, path := range []string{"/loads", "/headers-first"} {
		if got, err := read(LoadingClient(), path); err != nil || got != "loaded" {
			t.Errorf("%s: a load within the allowance gave %q, %v", path, got, err)
		}
		if _, err := read(KeyClient(), path); !errors.Is(err, ErrStalled) {
			t.Errorf("%s: without the allowance, %v", path, err)
		}
	}
	start := time.Now()
	if _, err := read(LoadingClient(), "/then-quiet"); !errors.Is(err, ErrStalled) || time.Since(start) >= LoadTimeout {
		t.Errorf("quiet after the first byte: %v after %s", err, time.Since(start))
	}
	start = time.Now()
	if _, err := read(LoadingClient(), "/silent"); !errors.Is(err, ErrStalled) || time.Since(start) < LoadTimeout {
		t.Errorf("a silent server: %v after %s", err, time.Since(start))
	}
}
