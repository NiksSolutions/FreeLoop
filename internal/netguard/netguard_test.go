package netguard

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
)

// NFR-OFF-003: with the switch on, a request to another host fails before
// any lookup and is recorded; this computer stays reachable; off, nothing
// changes.
func TestLocalOnly(t *testing.T) {
	Install()
	defer SetLocalOnly(false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer srv.Close()

	SetLocalOnly(true)
	var told []string
	OnBlocked(func(b Blocked) { told = append(told, b.Host) })
	if _, err := http.Get("https://api.example.invalid/v1/models"); err == nil || !strings.Contains(err.Error(), "local-only mode blocks the connection to api.example.invalid") {
		t.Errorf("err = %v", err)
	}
	if _, err := http.Get("http://203.0.113.7:8080/"); err == nil {
		t.Error("an IP address outside reached")
	}
	resp, err := http.Get(srv.URL)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("loopback: %v", err)
	}
	resp.Body.Close()
	// A name under .localhost reaches this computer without a lookup.
	resp, err = http.Get(strings.Replace(srv.URL, "127.0.0.1", "some-app.localhost", 1))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf(".localhost: %v", err)
	}
	resp.Body.Close()
	if a := Attempts(); len(a) != 2 || len(told) != 2 || told[0] != "api.example.invalid" {
		t.Errorf("attempts = %+v, told = %v", a, told)
	}
	for host, want := range map[string]bool{"localhost": true, "LOCALHOST": true, "ollama.localhost": true, "127.0.0.1": true, "::1": true, "[::1]": true, "10.0.0.1": false, "example.com": false, "localhost.example.com": false} {
		if Local(host) != want {
			t.Errorf("Local(%q) = %v", host, !want)
		}
	}

	SetLocalOnly(false)
	if err := Check("example.com:443"); err != nil {
		t.Errorf("off: %v", err)
	}
}

// Audit #57: turning the switch on closes the connections kept alive from before it, so
// the next request dials again, where the switch is checked. Turning it on again
// leaves them alone.
func TestTurningOnClosesKeptConnections(t *testing.T) {
	Install()
	defer SetLocalOnly(false)
	SetLocalOnly(false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer srv.Close()
	get := func() (reused bool) {
		t.Helper()
		ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { reused = i.Reused }})
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return reused
	}
	get()
	if !get() {
		t.Fatal("the connection was not kept alive, so this shows nothing")
	}
	SetLocalOnly(true)
	if get() {
		t.Error("a connection kept from before the switch was used after it")
	}
	SetLocalOnly(true)
	if !get() {
		t.Error("turning the switch on again closed the connections")
	}
}
