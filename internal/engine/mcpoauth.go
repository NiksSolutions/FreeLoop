package engine

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/mcp"
	"github.com/FinanceNik/Freeloop/internal/netguard"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// OAuth for remote MCP servers (MCP-006). The MCP SDK runs the protocol:
// protected resource and authorization server metadata, client
// registration (a pre-registered client ID when the server's entry names
// one, else Dynamic Client Registration), the authorization code flow with
// PKCE, the issuer check and token refresh. The app adds the loopback
// redirect, the sign-in page in the user's browser, and the Keychain: one
// item per server holds the client and the tokens, so a restart does not
// ask again. A background start never opens a browser; the server waits
// in the sign_in state for the user's "Sign in".

// signInTimeout bounds how long a sign-in waits for the browser; signInReading is added for
// a page that is not on the server's own site, as the user first reads where it leads.
// signInLongest bounds a server's start with a sign-in in it.
const (
	signInTimeout = 5 * time.Minute
	signInReading = 5 * time.Minute
	signInLongest = signInTimeout + signInReading + time.Minute
)

type interactiveKey struct{}

// signingIn marks a server start the user asked to sign in for.
func signingIn(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

func isSigningIn(ctx context.Context) bool {
	v, _ := ctx.Value(interactiveKey{}).(bool)
	return v
}

// oauthRecord is what the Keychain keeps for a server.
type oauthRecord struct {
	// Server is the URL the sign-in was for; a server whose URL changed
	// signs in again rather than hand its tokens to the new address.
	Server       string           `json:"server"`
	ClientID     string           `json:"clientId"`
	ClientSecret string           `json:"clientSecret,omitempty"`
	AuthURL      string           `json:"authUrl"`
	TokenURL     string           `json:"tokenUrl"`
	AuthStyle    oauth2.AuthStyle `json:"authStyle"`
	Scopes       []string         `json:"scopes,omitempty"`
	Token        *oauth2.Token    `json:"token"`
}

func (r oauthRecord) config() *oauth2.Config {
	return &oauth2.Config{
		ClientID: r.ClientID, ClientSecret: r.ClientSecret, Scopes: r.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: r.AuthURL, TokenURL: r.TokenURL, AuthStyle: r.AuthStyle},
	}
}

func oauthRef(serverID string) secrets.Ref {
	return secrets.Ref{Service: "freeloop", Account: "mcp-oauth/" + serverID}
}

func (e *Engine) loadOAuth(s config.MCPServer) (oauthRecord, bool) {
	v, err := e.secrets.Get(oauthRef(s.ID))
	if err != nil {
		return oauthRecord{}, false
	}
	var r oauthRecord
	if json.Unmarshal([]byte(v), &r) != nil || r.Token == nil {
		return oauthRecord{}, false
	}
	if r.Server != s.URL {
		e.secrets.Delete(oauthRef(s.ID))
		return oauthRecord{}, false
	}
	return r, true
}

// oauthSecrets are the secret values in a stored sign-in, for redaction.
func oauthSecrets(stored string) []string {
	var r oauthRecord
	if json.Unmarshal([]byte(stored), &r) != nil {
		return nil
	}
	out := []string{r.ClientSecret}
	if r.Token != nil {
		out = append(out, r.Token.AccessToken, r.Token.RefreshToken)
	}
	return out
}

func (e *Engine) saveOAuth(serverID string, r oauthRecord) {
	b, _ := json.Marshal(r)
	if err := e.secrets.Set(oauthRef(serverID), string(b)); err != nil {
		log.Printf("mcp %s: keep the sign-in in the Keychain: %v", serverID, err)
	}
	// From now, not only from the next start: a registration's client secret too.
	for _, secret := range oauthSecrets(string(b)) {
		e.remember(secret)
	}
}

// savingSource hands out a server's tokens, refreshing them when they
// expire, and keeps each new one in the Keychain.
type savingSource struct {
	e   *Engine
	id  string
	src oauth2.TokenSource

	mu   sync.Mutex
	rec  oauthRecord
	last string
}

func (s *savingSource) Token() (*oauth2.Token, error) {
	t, err := s.src.Token()
	if err != nil {
		return nil, fmt.Errorf("refresh the sign-in: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.AccessToken != s.last {
		s.last = t.AccessToken
		s.rec.Token = t
		s.e.saveOAuth(s.id, s.rec)
	}
	return t, nil
}

// clientMetadataURL is the app's Client ID Metadata Document (MCP-006, OQ-024): an
// authorization server that supports them takes this address as the app's client ID and
// reads its metadata from it, so a sign-in needs no registration, even where a server
// allows none. The file is site/oauth/client-metadata.json, which GitHub Pages serves
// (.github/workflows/pages.yml); a test holds it to what the app sends.
const clientMetadataURL = "https://nikssolutions.github.io/FreeLoop/oauth/client-metadata.json"

// signInPorts are the loopback ports a sign-in's callback tries first, in this order,
// and the document lists: a server that compares redirect URIs exactly accepts only
// these. One that takes any loopback port, as RFC 8252 asks, accepts the free port a
// server falls back to when all three are held or busy.
var signInPorts = []int{23817, 23818, 23819}

// callbackPort gives a server the port for its sign-in's callback: the one it had while
// that is still free, else the first of signInPorts no other server holds and nothing
// listens on, else any free port, so two servers never share one.
func (e *Engine) callbackPort(serverID string) (int, error) {
	e.portsMu.Lock()
	defer e.portsMu.Unlock()
	if e.callbackPorts == nil {
		e.callbackPorts = map[string]int{}
	}
	held := map[int]bool{}
	for id, p := range e.callbackPorts {
		if id != serverID {
			held[p] = true
		}
	}
	try := signInPorts
	if p, ok := e.callbackPorts[serverID]; ok {
		try = append([]int{p}, signInPorts...)
	}
	for _, p := range try {
		if !held[p] && loopbackFree(p) {
			e.callbackPorts[serverID] = p
			return p, nil
		}
	}
	p, err := freeLoopbackPort()
	if err == nil {
		e.callbackPorts[serverID] = p
	}
	return p, err
}

// loopbackFree reports whether nothing listens on the loopback port.
func loopbackFree(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

// oauthHandler returns the OAuth handler for an HTTP server: the tokens
// from an earlier sign-in, or none until the user signs in.
func (e *Engine) oauthHandler(s config.MCPServer) (auth.OAuthHandler, error) {
	port, err := e.callbackPort(s.ID)
	if err != nil {
		return nil, err
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	client := oauthClient(s.URL)
	saving := func(ctx context.Context, rec oauthRecord) oauth2.TokenSource {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
		return &savingSource{e: e, id: s.ID, rec: rec, src: rec.config().TokenSource(ctx, rec.Token)}
	}
	cfg := &auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName:              "FreeLoop",
			ClientURI:               "https://github.com/NiksSolutions/FreeLoop",
			RedirectURIs:            []string{redirect},
			GrantTypes:              []string{"authorization_code", "refresh_token"},
			ResponseTypes:           []string{"code"},
			TokenEndpointAuthMethod: "none",
		}},
		RedirectURL:              redirect,
		AuthorizationCodeFetcher: e.fetchCode(s, port),
		RequestRefreshToken:      true,
		Client:                   client,
		NewTokenSource: func(ctx context.Context, c *oauth2.Config, t *oauth2.Token) (oauth2.TokenSource, error) {
			rec := oauthRecord{Server: s.URL, ClientID: c.ClientID, ClientSecret: c.ClientSecret, AuthURL: c.Endpoint.AuthURL, TokenURL: c.Endpoint.TokenURL,
				AuthStyle: c.Endpoint.AuthStyle, Scopes: c.Scopes, Token: t}
			e.saveOAuth(s.ID, rec)
			return saving(context.Background(), rec), nil
		},
	}
	// A client ID the user entered comes first, as the MCP authorization spec orders
	// them; the SDK would put the document before it, so it is offered only without one.
	// Registration is the fallback where a server supports neither.
	if s.OAuthClientID != "" {
		cfg.PreregisteredClient = &oauthex.ClientCredentials{ClientID: s.OAuthClientID}
	} else {
		cfg.ClientIDMetadataDocumentConfig = &auth.ClientIDMetadataDocumentConfig{URL: clientMetadataURL}
	}
	if rec, ok := e.loadOAuth(s); ok {
		e.remember(rec.Token.AccessToken)
		e.remember(rec.Token.RefreshToken)
		cfg.InitialTokenSource = saving(context.Background(), rec)
	}
	h, err := auth.NewAuthorizationCodeHandler(cfg)
	if err != nil {
		return nil, err
	}
	return signInGate{h}, nil
}

// signInGate lets the authorization flow run only when the user asked to
// sign in: otherwise not even a client registration goes out.
type signInGate struct{ auth.OAuthHandler }

func (g signInGate) Authorize(ctx context.Context, req *http.Request, resp *http.Response) error {
	if !isSigningIn(ctx) {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return mcp.ErrSignIn
	}
	err := g.OAuthHandler.Authorize(ctx, req, resp)
	// The SDK's words for it name no way out. Found with GitHub's server, whose
	// sign-in at github.com neither registers apps nor takes the client document
	// (2026-12-02).
	if err != nil && strings.Contains(err.Error(), "no configured client registration methods") {
		return &mcp.PlainError{Msg: noRegistration}
	}
	return err
}

// noRegistration is what a sign-in that cannot start says.
const noRegistration = `This server's sign-in lets no app register itself, so FreeLoop cannot sign in to it. ` +
	`Give it a token instead: Edit, then Add a secret named Authorization with the value "Bearer <token>". ` +
	`Or enter the OAuth client ID of an app you registered with it.`

// fetchCode shows the sign-in page in the user's browser and waits for the
// authorization server to redirect back to the loopback port. The MCP server names the
// page and gets what the user allows on it, so a malicious one could name a provider the
// user trusts. A page that is not on the server's own site therefore does not open by
// itself: the server's card names both hosts (MCPServerInfo.SignInElsewhere), and the user
// goes on from there or cancels.
func (e *Engine) fetchCode(s config.MCPServer, port int) auth.AuthorizationCodeFetcher {
	return func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
		// The page comes from the server's metadata: only a web page
		// opens, never another scheme.
		if !webPage(args.URL) {
			return nil, fmt.Errorf("the sign-in page %q is not an https address", args.URL)
		}
		// The state the SDK put in the sign-in page's address: only a
		// redirect that carries it back ends the wait.
		u, _ := url.Parse(args.URL)
		want := u.Query().Get("state")
		if want == "" {
			return nil, errors.New("the sign-in page carries no state")
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return nil, fmt.Errorf("listen for the sign-in: %w", err)
		}
		got := make(chan url.Values, 1)
		srv := &http.Server{
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       10 * time.Second,
			MaxHeaderBytes:    16 << 10,
			Handler:           callbackHandler(want, got),
			ErrorLog:          log.New(io.Discard, "", 0),
		}
		go srv.Serve(ln)
		defer stopCallback(srv)

		e.setSignInURL(s.ID, args.URL)
		defer e.setSignInURL(s.ID, "")
		wait := signInTimeout
		if !ownSite(siteHost(s.URL), siteHost(args.URL)) {
			wait += signInReading
		} else if e.openURL != nil {
			if err := e.openURL(args.URL); err != nil {
				log.Printf("mcp %s: open the sign-in page: %v", s.ID, err)
			}
		}
		select {
		case q := <-got:
			if errText := q.Get("error"); errText != "" {
				if d := q.Get("error_description"); d != "" {
					errText += ": " + d
				}
				return nil, fmt.Errorf("the sign-in was refused: %s", errText)
			}
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
			return nil, fmt.Errorf("the sign-in was not finished in the browser within %d minutes", int(wait.Minutes()))
		}
	}
}

// callbackHandler answers the loopback redirect of a sign-in. Any page in
// the browser and any local process can reach the address, so a request
// that is not a GET of /callback carrying the sign-in's state, and a code
// or an error, gets a plain 400 and is otherwise ignored: the sign-in keeps
// waiting for the real redirect. Only the right state ends it, with the
// code or as a failure with the authorization server's error.
func callbackHandler(want string, got chan<- url.Values) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 0)
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/callback" ||
			subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(want)) != 1 ||
			(q.Get("code") == "" && q.Get("error") == "") {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		msg := "Signed in. You can close this tab and return to FreeLoop."
		if q.Get("error") != "" {
			msg = "The sign-in did not complete: " + q.Get("error") + ". Return to FreeLoop to try again."
		}
		page := fmt.Sprintf("<!doctype html><meta charset=utf-8><title>FreeLoop</title><p style=\"font:15px system-ui;margin:3em\">%s</p>", html.EscapeString(msg))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(page)))
		io.WriteString(w, page)
		select {
		case got <- q:
		default:
		}
	})
}

// stopCallback stops the loopback server of a sign-in once the page it is sending has
// gone out, so the browser shows "Signed in" and not a dropped connection; a page not
// sent within two seconds is cut off.
func stopCallback(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if srv.Shutdown(ctx) != nil {
		srv.Close()
	}
}

func (e *Engine) setSignInURL(serverID, u string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.signIns == nil {
		e.signIns = map[string]string{}
	}
	if u == "" {
		delete(e.signIns, serverID)
	} else {
		e.signIns[serverID] = u
	}
}

func (e *Engine) signInURL(serverID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.signIns[serverID]
}

// SignInMCPServer starts a remote server and runs its sign-in in the
// user's browser when the server asks for one.
func (e *Engine) SignInMCPServer(ctx context.Context, id string) (MCPServerInfo, error) {
	ctx, cancel := context.WithTimeout(signingIn(ctx), signInLongest)
	defer cancel()
	err := e.StartMCPServer(ctx, id)
	s, _ := e.mcpServer(id)
	return e.mcpInfo(s), err
}

// SignOutMCPServer forgets a server's sign-in and stops it.
func (e *Engine) SignOutMCPServer(id string) error {
	e.mcp.Stop(id)
	if err := e.secrets.Delete(oauthRef(id)); err != nil && !errors.Is(err, secrets.ErrNotFound) {
		return err
	}
	return nil
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// oauthClient is the HTTP client for a server's OAuth requests: serverClient
// over http.DefaultTransport, so the local-only switch covers it
// (NFR-OFF-003) and a server's metadata cannot point the app at services on
// this computer or its network. It follows no redirect from https to http, as
// the SDK does in discovery; the token exchange, registration and refresh use
// this client.
func oauthClient(serverURL string) *http.Client {
	return serverClient(serverURL, http.DefaultTransport)
}

// serverClient is the HTTP client for a server the user set up whose answers
// can send the app elsewhere: an OAuth server's metadata, a registry's
// redirects. It refuses private and loopback addresses unless the server
// itself is on one (by address or by what its name resolves to), and then
// takes that server only. Every request's host is checked before it is sent,
// proxied ones too, and a direct connection's address once more after it is
// made. A redirect from https to http is not followed. rt carries the requests.
func serverClient(serverURL string, rt http.RoundTripper) *http.Client {
	u, _ := url.Parse(serverURL)
	if u != nil && hostIsPrivate(u.Hostname()) {
		// Only the server itself: its answers still cannot point at anything
		// else on this computer or its network, whatever its name resolves to later.
		return &http.Client{Timeout: 30 * time.Second, CheckRedirect: serverRedirects(u.Host),
			Transport: ownHostOnly{host: u.Host, own: rt, others: publicTransport(rt)}}
	}
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: serverRedirects(""), Transport: publicTransport(rt)}
}

// serverRedirects is serverClient's redirect policy: no https to http, and
// no hop to a private address other than own, the server's own host when it
// is on one.
func serverRedirects(own string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fmt.Errorf("refused a redirect from https to %s", req.URL.Scheme)
		}
		if (own == "" || !strings.EqualFold(req.URL.Host, own)) && hostIsPrivate(req.URL.Hostname()) {
			return fmt.Errorf("refused %s: this request may not reach a private address", req.URL.Host)
		}
		return nil
	}
}

// ownHostOnly sends requests to one host directly and the rest through others.
type ownHostOnly struct {
	host        string
	own, others http.RoundTripper
}

func (t ownHostOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.EqualFold(r.URL.Host, t.host) {
		return t.own.RoundTrip(r)
	}
	return t.others.RoundTrip(r)
}

// publicClient is an HTTP client that reaches public addresses only: every
// request's host is checked before it is sent, each redirect's too, and a
// direct connection's address once more after it is made, so a name that
// resolves differently the second time gets no further. It goes through
// http.DefaultTransport, so the local-only switch covers it.
func publicClient() *http.Client {
	return &http.Client{Transport: publicTransport(http.DefaultTransport), Timeout: 30 * time.Second}
}

// proxyAddrKey marks a request's context with the address of the proxy it
// goes through, which its connection is to.
type proxyAddrKey struct{}

// publicTransport is publicClient's transport over rt.
func publicTransport(rt http.RoundTripper) http.RoundTripper {
	base, ok := rt.(*http.Transport)
	if !ok {
		return publicOnly{next: rt}
	}
	t := base.Clone()
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second}).DialContext
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		// A connection to the request's own proxy is the proxy's; the
		// request's host was checked before it was sent. Any other is
		// direct, whatever a request with another scheme would do.
		if proxy, _ := ctx.Value(proxyAddrKey{}).(string); proxy != "" && strings.EqualFold(proxy, addr) {
			return c, nil
		}
		if ap, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil && netguard.PrivateAddr(ap.Addr()) {
			c.Close()
			return nil, fmt.Errorf("refused %s: this request may not reach a private address", addr)
		}
		return c, nil
	}
	return publicOnly{next: t, proxy: t.Proxy}
}

// publicOnly refuses a request whose host is private or resolves to a
// private address, and marks one that proxy sends through a proxy.
type publicOnly struct {
	next  http.RoundTripper
	proxy func(*http.Request) (*url.URL, error)
}

func (p publicOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if hostIsPrivate(r.URL.Hostname()) {
		return nil, fmt.Errorf("refused %s: this request may not reach a private address", r.URL.Host)
	}
	if p.proxy != nil {
		if u, err := p.proxy(r); err == nil && u != nil {
			r = r.WithContext(context.WithValue(r.Context(), proxyAddrKey{}, proxyAddr(u)))
		}
	}
	return p.next.RoundTrip(r)
}

// proxyAddr is the address the transport dials for a proxy, with its
// scheme's port when it names none.
func proxyAddr(u *url.URL) string {
	if port := u.Port(); port != "" {
		return net.JoinHostPort(u.Hostname(), port)
	}
	port := map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[u.Scheme]
	return net.JoinHostPort(u.Hostname(), port)
}

// hostIsPrivate reports a host that is, or whose name resolves to, a
// private or loopback address. In local-only mode no name is looked up:
// the connection is refused anyway, and the name must not leave the Mac.
func hostIsPrivate(host string) bool {
	if privateHost(host) {
		return true
	}
	if _, err := netip.ParseAddr(host); err == nil || netguard.LocalOnly() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(ips, netguard.PrivateAddr)
}

func privateHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && netguard.PrivateAddr(ip)
}

// webPage reports an https address, or an http one on this computer.
func webPage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return u.Hostname() != ""
	}
	if u.Scheme != "http" {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && ip.Unmap().IsLoopback()
}

// siteHost is the host of an address as a sign-in compares and shows it: no port, no dot at
// its end, and small letters, as a capital I passes for an l. Only ASCII's are made small:
// the look-alike İ would become the plain i it is there to pass for.
func siteHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSuffix(u.Hostname(), "."))
}

// domainName matches a host that is a name in some domain, in the letters DNS knows: no
// address, and no name a browser would first turn into another.
var domainName = regexp.MustCompile(`^([a-z0-9_-]+\.)+[a-z][a-z0-9-]*$`)

// ownSite reports whether a sign-in page's host is on the MCP server's own site: the same
// host, or one a parent domain of the other. More takes a list of public suffixes, so this
// errs twice. A server at mcp.example.com that signs in at auth.example.com counts as
// sending the user elsewhere, which costs them a click. And a parent domain that many
// share, as github.io is of someone.github.io, counts as the site of each.
func ownSite(server, page string) bool {
	under := func(host, parent string) bool {
		return domainName.MatchString(host) && domainName.MatchString(parent) && strings.HasSuffix(host, "."+parent)
	}
	return server == page || under(server, page) || under(page, server)
}
