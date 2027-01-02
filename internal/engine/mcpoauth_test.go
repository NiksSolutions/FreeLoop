package engine

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/mcp"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// fakeOAuth is an authorization server and an MCP server that wants its
// tokens, on one test server.
type fakeOAuth struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	valid      map[string]bool
	challenges map[string]string
	registered []string // redirect URIs registered
	refreshes  int
	issued     int
	// cimd has the server take Client ID Metadata Documents; wantClient is the client ID
	// the browser expects; redirects are the redirect URIs it was sent to.
	cimd       bool
	wantClient string
	redirects  []string
	// noDCR has the server register no clients, as GitHub's sign-in does.
	noDCR bool
	// authorize is the sign-in page the server names, when it is not its own.
	authorize string
}

func newFakeOAuth(t *testing.T) *fakeOAuth {
	f := &fakeOAuth{t: t, valid: map[string]bool{}, challenges: map[string]string{}, wantClient: "client-1"}
	server := sdk.NewServer(&sdk.Implementation{Name: "remote", Version: "1"}, nil)
	sdk.AddTool(server, &sdk.Tool{Name: "whoami", Description: "Who am I."},
		func(ctx context.Context, req *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, struct{}, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "signed in"}}}, struct{}{}, nil
		})
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	prm := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"resource": f.srv.URL + "/mcp", "authorization_servers": []string{f.srv.URL}})
	}
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", prm)
	mux.HandleFunc("/.well-known/oauth-protected-resource", prm)
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		meta := map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize", "token_endpoint": f.srv.URL + "/token",
			"registration_endpoint": f.srv.URL + "/register", "response_types_supported": []string{"code"},
			"grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"}, "authorization_response_iss_parameter_supported": true,
		}
		f.mu.Lock()
		if f.cimd {
			meta["client_id_metadata_document_supported"] = true
		}
		if f.noDCR {
			delete(meta, "registration_endpoint")
		}
		if f.authorize != "" {
			meta["authorization_endpoint"] = f.authorize
		}
		f.mu.Unlock()
		writeJSON(w, 200, meta)
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var meta map[string]any
		json.NewDecoder(r.Body).Decode(&meta)
		f.mu.Lock()
		for _, u := range meta["redirect_uris"].([]any) {
			f.registered = append(f.registered, u.(string))
		}
		f.mu.Unlock()
		meta["client_id"] = "client-1"
		writeJSON(w, http.StatusCreated, meta)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if f.challenges[r.Form.Get("code")] != base64.RawURLEncoding.EncodeToString(sum[:]) {
				writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
				return
			}
			delete(f.challenges, r.Form.Get("code"))
		case "refresh_token":
			if r.Form.Get("refresh_token") != "refresh-1" {
				writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
				return
			}
			f.refreshes++
		default:
			writeJSON(w, 400, map[string]string{"error": "unsupported_grant_type"})
			return
		}
		f.issued++
		tok := fmt.Sprintf("access-%d", f.issued)
		f.valid[tok] = true
		writeJSON(w, 200, map[string]any{"access_token": tok, "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-1"})
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ok := f.valid[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		f.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	f.srv = httptest.NewUnstartedServer(mux)
	if addr := os.Getenv("FREELOOP_OAUTH_TEST_SERVER"); addr != "" {
		// For a look at the MCP page: the fake on a fixed address.
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			panic(err)
		}
		f.srv.Listener = ln
	}
	f.srv.Start()
	return f
}

// browser plays the user's browser: it checks the authorization request,
// "signs in", and follows the redirect back to the app.
func (f *fakeOAuth) browser(opened *int) func(string) error {
	return func(raw string) error {
		*opened++
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		q := u.Query()
		f.mu.Lock()
		want := f.wantClient
		f.redirects = append(f.redirects, q.Get("redirect_uri"))
		f.mu.Unlock()
		if !strings.HasPrefix(raw, f.srv.URL+"/authorize?") || q.Get("client_id") != want || q.Get("code_challenge_method") != "S256" ||
			q.Get("response_type") != "code" || q.Get("resource") != f.srv.URL+"/mcp" {
			f.t.Errorf("authorization request = %s", raw)
		}
		code := fmt.Sprintf("code-%d", *opened)
		f.mu.Lock()
		f.challenges[code] = q.Get("code_challenge")
		f.mu.Unlock()
		back := q.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {q.Get("state")}, "iss": {f.srv.URL}}.Encode()
		go func() {
			resp, err := http.Get(back)
			if err != nil {
				f.t.Errorf("redirect back: %v", err)
				return
			}
			resp.Body.Close()
		}()
		return nil
	}
}

// MCP-006: a remote server that wants OAuth waits for the user's sign-in
// instead of opening a browser on its own; signing in registers the app,
// runs the authorization code flow with PKCE through the browser and the
// loopback redirect, and keeps the tokens in the Keychain, so a later start
// needs no browser and refreshes an expired token; signing out forgets them.
func TestMCPOAuthSignIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFakeOAuth(t)
	defer f.srv.Close()
	e := openTest(t, t.TempDir())
	defer e.Close()
	opened := 0
	e.SetOpenURL(f.browser(&opened))

	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{ID: "remote", Name: "Remote", Transport: "http", URL: f.srv.URL + "/mcp", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	info, err = e.ApproveMCPServer(ctx, "remote", info.Fingerprint)
	if err != nil || info.Status.State != mcp.SignIn || info.SignedIn || opened != 0 {
		t.Fatalf("approved without signing in: %+v, %v, browser opened %d", info.Status, err, opened)
	}

	info, err = e.SignInMCPServer(ctx, "remote")
	if err != nil || info.Status.State != mcp.Running || len(info.Status.Tools) != 1 || !info.SignedIn || info.SignInURL != "" || opened != 1 {
		t.Fatalf("sign in: %+v, %v, browser opened %d", info, err, opened)
	}
	// Only the sign-in registered the app, not the start before it.
	if len(f.registered) != 1 || !strings.HasPrefix(f.registered[0], "http://127.0.0.1:") {
		t.Errorf("registered redirects = %v", f.registered)
	}
	res, err := e.mcp.Call(ctx, "remote", "whoami", nil)
	if err != nil || res.Text != "signed in" {
		t.Fatalf("call = %+v, %v", res, err)
	}
	rec, ok := e.loadOAuth(server(e))
	if !ok || rec.Token.AccessToken != "access-1" || rec.ClientID != "client-1" || rec.TokenURL != f.srv.URL+"/token" {
		t.Fatalf("keychain = %+v", rec)
	}

	// A later start uses the kept tokens, refreshing an expired one.
	e.StopMCPServer("remote")
	rec.Token.Expiry = time.Now().Add(-time.Minute)
	e.saveOAuth("remote", rec)
	if err := e.StartMCPServer(ctx, "remote"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if opened != 1 || f.refreshes != 1 {
		t.Errorf("restart: browser opened %d, refreshes %d", opened, f.refreshes)
	}
	if rec, _ := e.loadOAuth(server(e)); rec.Token.AccessToken != "access-2" {
		t.Errorf("the refreshed token was not kept: %+v", rec.Token)
	}

	// A new URL does not inherit the sign-in: its first request carries no
	// token, and the server waits for a sign-in of its own.
	moved, _ := e.mcpServer("remote")
	moved.URL = f.srv.URL + "/mcp?moved=1"
	info, err = e.SaveMCPServer(SaveMCPServerRequest{Server: moved})
	if err != nil {
		t.Fatal(err)
	}
	if info, err = e.ApproveMCPServer(ctx, "remote", info.Fingerprint); err != nil || info.Status.State != mcp.SignIn || info.SignedIn {
		t.Fatalf("after a URL change: %+v, %v", info.Status, err)
	}
	moved.URL = f.srv.URL + "/mcp"
	info, _ = e.SaveMCPServer(SaveMCPServerRequest{Server: moved})
	e.ApproveMCPServer(ctx, "remote", info.Fingerprint)

	// Signing out forgets the tokens; the next start waits for a sign-in.
	if err := e.SignOutMCPServer("remote"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.loadOAuth(server(e)); ok {
		t.Error("the sign-in is still in the Keychain")
	}
	if err := e.StartMCPServer(ctx, "remote"); err != nil || e.mcp.Status("remote").State != mcp.SignIn {
		t.Errorf("after sign-out: %v, %+v", err, e.mcp.Status("remote"))
	}
}

// A remote server's sign-in may not reach this computer or its network; a server
// that is itself on one may.
func TestOAuthClientRefusesPrivateAddresses(t *testing.T) {
	t.Parallel()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer local.Close()
	if _, err := oauthClient("https://mcp.example.com/mcp").Get(local.URL); err == nil || !strings.Contains(err.Error(), "private address") {
		t.Errorf("a remote server reached %s: %v", local.URL, err)
	}
	byName := strings.Replace(local.URL, "127.0.0.1", "localhost", 1)
	if _, err := oauthClient("https://mcp.example.com/mcp").Get(byName); err == nil || !strings.Contains(err.Error(), "private address") {
		t.Errorf("a remote server reached %s by name: %v", byName, err)
	}
	resp, err := oauthClient(local.URL + "/mcp").Get(local.URL)
	if err != nil {
		t.Fatalf("a local server's own sign-in: %v", err)
	}
	resp.Body.Close()
}

// Review finding: the check of a direct connection's address was skipped when
// an https request to it would have been proxied, so with HTTPS_PROXY set and
// HTTP_PROXY not, a plain http name rebound to a private address got through.
func TestDirectConnectionIsCheckedWhenOnlyHTTPSIsProxied(t *testing.T) {
	t.Parallel()
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("reached the private service") }))
	defer private.Close()
	httpsProxy, _ := url.Parse("http://192.0.2.1:3128")
	// The first engine a test beside this one opens writes the transport cloned here.
	netguard.Install()
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = func(r *http.Request) (*url.URL, error) {
		if r.URL.Scheme == "https" {
			return httpsProxy, nil
		}
		return nil, nil
	}
	// DNS rebinding: the name passes the check before the request, then
	// lands on a private address.
	base.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, private.Listener.Addr().String())
	}
	c := &http.Client{Transport: publicTransport(base), Timeout: 10 * time.Second}
	if res, err := c.Get("http://rebind.invalid/token"); err == nil || !strings.Contains(err.Error(), "private address") {
		if res != nil {
			res.Body.Close()
		}
		t.Errorf("a direct connection reached a private address: %v", err)
	}
}

// A proxy on this computer or its network still works: the connection to the
// proxy itself is not refused.
func TestProxiedRequestReachesAPrivateProxy(t *testing.T) {
	t.Parallel()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("proxied " + r.URL.Host)) }))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = http.ProxyURL(pu)
	c := &http.Client{Transport: publicTransport(base), Timeout: 10 * time.Second}
	res, err := c.Get("http://public.invalid/x")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b strings.Builder
	io.Copy(&b, res.Body)
	if b.String() != "proxied public.invalid" {
		t.Errorf("body = %q", b.String())
	}
}

// Review finding: the token exchange, registration and refresh followed any
// redirect, an https one to http included.
func TestOAuthRedirectPolicy(t *testing.T) {
	t.Parallel()
	via := func(raw string) []*http.Request {
		r, _ := http.NewRequest(http.MethodPost, raw, nil)
		return []*http.Request{r}
	}
	req := func(raw string) *http.Request {
		r, _ := http.NewRequest(http.MethodPost, raw, nil)
		return r
	}
	c := oauthClient("https://mcp.example.com/mcp")
	if c.CheckRedirect == nil {
		t.Fatal("the OAuth client follows any redirect")
	}
	if err := c.CheckRedirect(req("http://auth.example.com/token"), via("https://auth.example.com/token")); err == nil {
		t.Error("an https to http redirect was followed")
	}
	if err := c.CheckRedirect(req("https://127.0.0.1/token"), via("https://auth.example.com/token")); err == nil {
		t.Error("a redirect to a private address was followed")
	}
	if err := c.CheckRedirect(req("https://8.8.8.8/token"), via("https://auth.example.com/token")); err != nil {
		t.Errorf("a redirect to a public address: %v", err)
	}
	own := oauthClient("http://127.0.0.1:8123/mcp")
	if err := own.CheckRedirect(req("http://127.0.0.1:8123/token"), via("http://127.0.0.1:8123/register")); err != nil {
		t.Errorf("a local server's redirect to itself: %v", err)
	}
	if err := own.CheckRedirect(req("http://localhost:9999/x"), via("http://127.0.0.1:8123/register")); err == nil {
		t.Error("a local server redirected to another local service")
	}
}

func TestSignInPageScheme(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"https://auth.example.com/authorize?x=1": true, "http://127.0.0.1:9/authorize": true, "http://localhost/a": true,
		"http://auth.example.com/authorize": false, "file:///etc/passwd": false, "javascript:alert(1)": false, "x-app://open": false, "https:///nohost": false,
		"https://:443/nohost": false,
	} {
		if got := webPage(raw); got != want {
			t.Errorf("webPage(%q) = %v", raw, got)
		}
	}
}

// MCP-006: a sign-in page is on the server's own site when its host is the server's, or one
// is a parent domain of the other; what only looks so is not.
func TestOwnSite(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		server, page string
		own          bool
	}{
		{"https://mcp.example.com/mcp", "https://mcp.example.com/authorize", true},
		{"https://mcp.example.com/mcp", "https://user@MCP.Example.com.:8443/authorize", true},
		{"https://mcp.example.com/mcp", "https://example.com/login", true},
		{"https://example.com/mcp", "https://login.example.com/", true},
		{"http://127.0.0.1:3000/mcp", "http://127.0.0.1:9000/authorize", true},
		// Another site, though the first pair may have one owner, which takes more to tell.
		{"https://mcp.example.com/mcp", "https://auth.example.com/", false},
		{"https://evil.example/mcp", "https://accounts.google.com/", false},
		{"https://notexample.com/mcp", "https://example.com/", false},
		{"https://example.com.evil.net/mcp", "https://example.com/", false},
		// Nobody's domain, and the end of an address, which is an address too.
		{"https://example.com/mcp", "https://com/", false},
		{"https://1.2.3.4/mcp", "https://3.4/", false},
		// An İ, whose small letter is a plain i, and a slash that a browser may take for one.
		{"https://github.com/mcp", "https://g\u0130thub.com/", false},
		{"https://evil.example/mcp", "https://github.com\uff0f.evil.example/", false},
	} {
		if got := ownSite(siteHost(c.server), siteHost(c.page)); got != c.own {
			t.Errorf("a server at %s with a sign-in at %s: own site %v, want %v", c.server, c.page, got, c.own)
		}
	}
	for raw, want := range map[string]string{
		"https://x@Accounts.Google.com:443/o/oauth2?next=evil": "accounts.google.com",
		"https://accounts.google.com@evil.example/":            "evil.example",
		"https://xn--ggle-55da.com/":                           "xn--ggle-55da.com",
		"https://[2001:db8::1]:8443/":                          "2001:db8::1",
		"https://g\u0130thub.com/":                             "g\u0130thub.com",
	} {
		if got := siteHost(raw); got != want {
			t.Errorf("siteHost(%q) = %q, want %q", raw, got, want)
		}
	}
}

// server returns the test's "remote" server configuration.
func server(e *Engine) config.MCPServer {
	s, _ := e.mcpServer("remote")
	return s
}

// MCP-006: a sign-in page that is not on the server's own site does not open by itself: a
// malicious server can name a provider the user trusts, and gets what they allow there.
// The server's card names both hosts, and the user cancels, which is no failure, or goes on.
func TestASignInElsewhereWaitsForTheUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFakeOAuth(t)
	defer f.srv.Close()
	const elsewhere = "https://accounts.example.net"
	f.mu.Lock()
	f.authorize = elsewhere + "/authorize"
	f.mu.Unlock()
	e := openTest(t, t.TempDir())
	defer e.Close()
	e.SetOpenURL(func(u string) error {
		t.Errorf("%s opened by itself", u)
		return nil
	})
	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{ID: "remote", Name: "Remote", Transport: "http", URL: f.srv.URL + "/mcp", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApproveMCPServer(ctx, "remote", info.Fingerprint); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		info MCPServerInfo
		err  error
	}
	// signIn clicks Sign in and returns the server's card once it says where the page is.
	signIn := func() (MCPServerInfo, <-chan outcome) {
		t.Helper()
		done := make(chan outcome, 1)
		go func() {
			info, err := e.SignInMCPServer(ctx, "remote")
			done <- outcome{info, err}
		}()
		until(t, "the sign-in to wait for the user", func() bool { return e.signInURL("remote") != "" })
		return e.ListMCPServers()[0], done
	}
	ended := func(done <-chan outcome) outcome {
		t.Helper()
		select {
		case got := <-done:
			return got
		case <-time.After(testWait):
			t.Fatal("the sign-in kept waiting")
			return outcome{}
		}
	}

	card, done := signIn()
	if !card.SignInElsewhere || card.SignInHost != "accounts.example.net" || card.ServerHost != "127.0.0.1" {
		t.Errorf("the card = %+v", card)
	}
	e.StopMCPServer("remote")
	if got := ended(done); got.err != nil || got.info.Status.State != mcp.Stopped || got.info.SignedIn {
		t.Errorf("cancelled: %+v, %v", got.info, got.err)
	}
	until(t, "the cancelled sign-in to be gone", func() bool { return e.signInURL("remote") == "" })

	// The user goes on, signs in there and is sent back.
	card, done = signIn()
	opened := 0
	if err := f.browser(&opened)(strings.Replace(card.SignInURL, elsewhere, f.srv.URL, 1)); err != nil {
		t.Fatal(err)
	}
	if got := ended(done); got.err != nil || got.info.Status.State != mcp.Running || !got.info.SignedIn || got.info.SignInElsewhere || got.info.SignInHost != "" {
		t.Errorf("gone on: %+v, %v", got.info, got.err)
	}
}

// Signing out while a sign-in waits on the browser ends the wait: nothing
// is kept and the server does not come up afterwards.
func TestSignOutEndsAWaitingSignIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFakeOAuth(t)
	defer f.srv.Close()
	e := openTest(t, t.TempDir())
	defer e.Close()
	opened := make(chan struct{}, 1)
	e.SetOpenURL(func(string) error { opened <- struct{}{}; return nil }) // the user never finishes
	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{ID: "remote", Name: "Remote", Transport: "http", URL: f.srv.URL + "/mcp", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	e.ApproveMCPServer(ctx, "remote", info.Fingerprint)
	done := make(chan MCPServerInfo, 1)
	go func() {
		info, err := e.SignInMCPServer(ctx, "remote")
		if err != nil {
			t.Errorf("a sign-in the user ended counts as a failure: %v", err)
		}
		done <- info
	}()
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("the sign-in page did not open")
	}
	if err := e.SignOutMCPServer("remote"); err != nil {
		t.Fatal(err)
	}
	select {
	case info := <-done:
		if info.Status.State != mcp.Stopped || info.SignedIn {
			t.Errorf("the sign-in went on after the sign-out: %+v", info)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sign-in kept waiting after the sign-out")
	}
	if _, ok := e.loadOAuth(server(e)); ok || e.mcp.Status("remote").State == mcp.Running {
		t.Errorf("after the sign-out: kept %v, %+v", ok, e.mcp.Status("remote"))
	}
}

// Any page or local process can reach a sign-in's loopback address. What
// does not carry the sign-in's state, and a code or an error, on a GET of
// /callback gets a 400 and leaves the sign-in waiting; the real redirect
// still completes it, and the authorization server's error with the right
// state ends it as a failure.
func TestSignInCallbackIgnoresStrangers(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	remote := config.MCPServer{ID: "remote", Transport: "http", URL: "https://auth.example.com/mcp"}
	const state = "the-state"
	run := func(t *testing.T, requests []string, wantStatus []int) (*auth.AuthorizationResult, error) {
		port, err := freeLoopbackPort()
		if err != nil {
			t.Fatal(err)
		}
		base := fmt.Sprintf("http://127.0.0.1:%d", port)
		e.SetOpenURL(func(string) error {
			for i, r := range requests {
				method, path, _ := strings.Cut(r, " ")
				req, _ := http.NewRequest(method, base+path, nil)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Errorf("%s: %v", r, err)
					continue
				}
				resp.Body.Close()
				if resp.StatusCode != wantStatus[i] {
					t.Errorf("%s: status %d, want %d", r, resp.StatusCode, wantStatus[i])
				}
			}
			return nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return e.fetchCode(remote, port)(ctx, &auth.AuthorizationArgs{URL: "https://auth.example.com/authorize?state=" + state})
	}

	t.Run("strangers then the redirect", func(t *testing.T) {
		res, err := run(t, []string{
			"GET /callback?state=wrong&code=evil",
			"GET /callback?code=evil",
			"GET /callback?state=wrong&error=access_denied",
			"GET /callback?state=" + state,
			"POST /callback?state=" + state + "&code=evil",
			"GET /other?state=" + state + "&code=evil",
			"GET /callback?state=" + state + "&code=good&iss=https://auth.example.com",
		}, []int{400, 400, 400, 400, 400, 400, 200})
		if err != nil || res.Code != "good" || res.State != state || res.Iss != "https://auth.example.com" {
			t.Fatalf("result = %+v, %v", res, err)
		}
	})

	t.Run("refused with the right state", func(t *testing.T) {
		res, err := run(t, []string{
			"GET /callback?state=wrong&code=evil",
			"GET /callback?state=" + state + "&error=access_denied&error_description=no",
		}, []int{400, 200})
		if err == nil || !strings.Contains(err.Error(), "access_denied: no") {
			t.Fatalf("result = %+v, %v", res, err)
		}
	})

	t.Run("only strangers", func(t *testing.T) {
		port, _ := freeLoopbackPort()
		e.SetOpenURL(func(string) error {
			resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/callback?state=wrong&code=evil", port))
			if err == nil {
				resp.Body.Close()
			}
			return nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		if res, err := e.fetchCode(remote, port)(ctx, &auth.AuthorizationArgs{URL: "https://auth.example.com/authorize?state=" + state}); err == nil {
			t.Fatalf("a wrong state ended the sign-in: %+v", res)
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want the wait to run until its deadline", err)
		}
	})
}

// clientDocument is site/oauth/client-metadata.json, as GitHub Pages serves it.
type clientDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

func readClientDocument(t *testing.T) clientDocument {
	t.Helper()
	b, err := os.ReadFile("../../site/oauth/client-metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc clientDocument
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// MCP-006, OQ-024: the document holds what the MCP authorization spec asks for, its
// client_id is the address the app sends exactly, and it lists every redirect the app
// can send: each of signInPorts, and a port-less one for servers that take any port.
func TestTheClientMetadataDocument(t *testing.T) {
	t.Parallel()
	doc := readClientDocument(t)
	if u, err := url.Parse(doc.ClientID); err != nil || doc.ClientID != clientMetadataURL || u.Scheme != "https" || u.Path == "" {
		t.Errorf("client_id = %q, want %q", doc.ClientID, clientMetadataURL)
	}
	if doc.ClientName != "FreeLoop" || doc.TokenEndpointAuthMethod != "none" || !slices.Equal(doc.ResponseTypes, []string{"code"}) ||
		!slices.Contains(doc.GrantTypes, "authorization_code") || !slices.Contains(doc.GrantTypes, "refresh_token") {
		t.Errorf("document = %+v", doc)
	}
	for _, p := range signInPorts {
		if want := fmt.Sprintf("http://127.0.0.1:%d/callback", p); !slices.Contains(doc.RedirectURIs, want) {
			t.Errorf("redirect_uris lack %s: %v", want, doc.RedirectURIs)
		}
	}
	if !slices.Contains(doc.RedirectURIs, "http://127.0.0.1/callback") {
		t.Errorf("redirect_uris lack the port-less loopback: %v", doc.RedirectURIs)
	}
}

// MCP-006, OQ-024: a server that takes Client ID Metadata Documents gets the document's
// address as the app's client ID and a callback the document lists, and the app
// registers nothing; a client ID the user entered still comes first.
func TestMCPOAuthClientMetadataDocument(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFakeOAuth(t)
	defer f.srv.Close()
	f.mu.Lock()
	f.cimd, f.wantClient = true, clientMetadataURL
	f.mu.Unlock()
	e := openTest(t, t.TempDir())
	defer e.Close()
	opened := 0
	e.SetOpenURL(f.browser(&opened))
	signIn := func(id, clientID string) {
		t.Helper()
		info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{ID: id, Name: id, Transport: "http", URL: f.srv.URL + "/mcp", Enabled: true, OAuthClientID: clientID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.ApproveMCPServer(ctx, id, info.Fingerprint); err != nil {
			t.Fatal(err)
		}
		if info, err := e.SignInMCPServer(ctx, id); err != nil || info.Status.State != mcp.Running || !info.SignedIn {
			t.Fatalf("sign in to %s: %+v, %v", id, info.Status, err)
		}
	}
	signIn("remote", "")
	doc := readClientDocument(t)
	f.mu.Lock()
	registered, redirects := len(f.registered), slices.Clone(f.redirects)
	f.mu.Unlock()
	if registered != 0 {
		t.Errorf("registered %d times, though the server takes the document", registered)
	}
	if len(redirects) != 1 || !slices.Contains(doc.RedirectURIs, redirects[0]) {
		t.Errorf("redirect %v is not in the document's %v", redirects, doc.RedirectURIs)
	}
	if rec, ok := e.loadOAuth(server(e)); !ok || rec.ClientID != clientMetadataURL {
		t.Errorf("kept client ID = %q", rec.ClientID)
	}
	f.mu.Lock()
	f.wantClient = "mine"
	f.mu.Unlock()
	signIn("own", "mine")
	if len(f.registered) != 0 {
		t.Error("a client ID the user entered was registered")
	}
}

// MCP-006: a server whose sign-in registers no app and takes no client document, as
// GitHub's, says what to do instead (a token, or a client ID), in those words alone and
// not under what the SDK was sending, and opens no browser; a client ID entered then
// signs in.
func TestASignInThatRegistersNoAppSaysWhatToDo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFakeOAuth(t)
	defer f.srv.Close()
	f.mu.Lock()
	f.noDCR, f.wantClient = true, "mine"
	f.mu.Unlock()
	e := openTest(t, t.TempDir())
	defer e.Close()
	opened := 0
	e.SetOpenURL(f.browser(&opened))
	s := config.MCPServer{ID: "remote", Name: "Remote", Transport: "http", URL: f.srv.URL + "/mcp", Enabled: true}
	info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApproveMCPServer(ctx, "remote", info.Fingerprint); err != nil {
		t.Fatal(err)
	}
	info, err = e.SignInMCPServer(ctx, "remote")
	if err == nil || err.Error() != noRegistration || info.Status.State != mcp.Failed || info.Status.Error != noRegistration || opened != 0 {
		t.Fatalf("sign in: %+v, %v, browser opened %d", info.Status, err, opened)
	}

	s.OAuthClientID = "mine"
	info, err = e.SaveMCPServer(SaveMCPServerRequest{Server: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApproveMCPServer(ctx, "remote", info.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if info, err := e.SignInMCPServer(ctx, "remote"); err != nil || info.Status.State != mcp.Running || opened != 1 {
		t.Fatalf("with a client ID: %+v, %v, browser opened %d", info.Status, err, opened)
	}
}

// Each server gets its own of signInPorts while one is free, keeps it, and falls back to
// any free port when the rest are held or busy.
func TestCallbackPorts(t *testing.T) {
	t.Parallel()
	for _, p := range signInPorts {
		if !loopbackFree(p) {
			t.Skipf("port %d is in use on this computer", p)
		}
	}
	e := openTest(t, t.TempDir())
	defer e.Close()
	port := func(id string) int {
		t.Helper()
		p, err := e.callbackPort(id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := port("a"), port("b")
	if a != signInPorts[0] || b != signInPorts[1] || port("a") != a {
		t.Errorf("ports a %d, b %d, a again %d; want %v", a, b, port("a"), signInPorts[:2])
	}
	busy, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", signInPorts[2]))
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if c := port("c"); slices.Contains(signInPorts, c) || c == 0 {
		t.Errorf("c took %d, though the fixed ports are held or busy", c)
	}
}
