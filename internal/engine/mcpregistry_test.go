package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/netguard"
)

const registryPageJSON = `{"servers":[
 {"server":{"name":"io.github.acme/files","description":"Files","version":"1.2.3","repository":{"url":"https://github.com/acme/files"},
   "packages":[
     {"registryType":"npm","identifier":"@acme/files","version":"1.2.3","transport":{"type":"stdio"},
      "packageArguments":[{"type":"named","name":"--root","value":"."}],
      "environmentVariables":[{"name":"OPTIONAL_LEVEL","default":"info"},{"name":"ACME_KEY","isRequired":true,"isSecret":true,"default":"sk-template"}]},
     {"registryType":"pypi","identifier":"acme-files","version":"1.2.3","transport":{"type":"stdio"}},
     {"registryType":"oci","identifier":"docker.io/acme/files","version":"1.2.3","transport":{"type":"stdio"}},
     {"registryType":"npm","identifier":"--evil=1; rm -rf ~","version":"1.0.0"},
     {"registryType":"npm","identifier":"bad-version","version":"1.0.0; touch x"},
     {"registryType":"npm","identifier":"asks","version":"1.0.0","packageArguments":[{"type":"positional","isRequired":true}]}],
   "remotes":[
     {"type":"streamable-http","url":"https://mcp.acme.example/mcp","headers":[{"name":"Authorization","isSecret":true,"isRequired":true}]},
     {"type":"sse","url":"https://mcp.acme.example/sse"},
     {"type":"streamable-http","url":"http://plain.example/mcp"}]},
  "_meta":{}},
 {"server":{"name":"com.example/none","description":"<b>hi</b>","version":"1","repository":{"url":"javascript:alert(1)"}}}],
 "metadata":{"nextCursor":"abc","count":2}}`

// MCP-009: results become options pinned to their version, what cannot run here
// is named, and hostile values do not become a command line.
func TestSearchMCPRegistry(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	if _, err := e.SearchMCPRegistry(ctx, "files", ""); err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Errorf("with no address: %v", err)
	}
	var query string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		query = r.URL.Path + "?" + r.URL.RawQuery
		io.WriteString(w, registryPageJSON)
	}))
	defer srv.Close()
	if calls != 0 {
		t.Fatal("connected before an address was set")
	}
	for _, bad := range []string{"http://example.com", "ftp://x", "not a url", "https://registry.example.com/?apiKey=abc"} {
		if err := e.SetMCPRegistryAddress(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if err := e.SetMCPRegistryAddress(srv.URL + "/"); err != nil {
		t.Fatal(err)
	}
	if e.MCPRegistryAddress() != srv.URL {
		t.Errorf("address = %q", e.MCPRegistryAddress())
	}
	page, err := e.SearchMCPRegistry(ctx, "files", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(query, "/v0.1/servers?") || !strings.Contains(query, "search=files") || !strings.Contains(query, "cursor=c1") || !strings.Contains(query, "version=latest") {
		t.Errorf("query = %s", query)
	}
	if page.Next != "abc" || len(page.Servers) != 2 {
		t.Fatalf("page = %+v", page)
	}
	s := page.Servers[0]
	if len(s.Options) != 3 {
		t.Fatalf("options = %+v", s.Options)
	}
	npm := s.Options[0]
	if npm.Command != "npx" || strings.Join(npm.Args, " ") != "-y @acme/files@1.2.3 --root ." {
		t.Errorf("npm = %+v", npm)
	}
	if npm.Variables[0].Name != "ACME_KEY" || npm.Variables[0].Default != "" || !npm.Variables[0].Secret {
		t.Errorf("a secret's default was kept, or it was not first: %+v", npm.Variables)
	}
	if py := s.Options[1]; py.Command != "uvx" || py.Args[0] != "acme-files==1.2.3" {
		t.Errorf("pypi = %+v", py)
	}
	if r := s.Options[2]; r.Transport != "http" || r.URL != "https://mcp.acme.example/mcp" || r.Headers[0].Name != "Authorization" {
		t.Errorf("remote = %+v", r)
	}
	if len(s.Unsupported) != 6 {
		t.Errorf("unsupported = %v", s.Unsupported)
	}
	for _, o := range s.Options {
		if strings.Contains(strings.Join(o.Args, " "), "rm -rf") || strings.Contains(strings.Join(o.Args, " "), "touch") {
			t.Errorf("a hostile value became an argument: %+v", o)
		}
	}
	if page.Servers[1].Repository != "" {
		t.Errorf("a script address was kept as a link: %q", page.Servers[1].Repository)
	}
	netguard.SetLocalOnly(true)
	defer netguard.SetLocalOnly(false)
	if _, err := e.SearchMCPRegistry(ctx, "", ""); err == nil {
		t.Error("searched in local-only mode")
	}
}

// registryNet stands in for the network the registry's requests cross. Names
// under example.com reach public, a registry on the internet as far as the
// client can tell; rebind.example.com passes the check by name and then lands
// on private (DNS rebinding); loopback addresses are dialled as they are, and
// anything else is a failure, so no test reaches the real network.
func registryNet(t *testing.T, public, private *httptest.Server) http.RoundTripper {
	var d net.Dialer
	return &http.Transport{
		TLSClientConfig: public.Client().Transport.(*http.Transport).TLSClientConfig,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			switch host, _, _ := net.SplitHostPort(addr); host {
			case "registry.example.com", "mirror.example.com":
				c, err := d.DialContext(ctx, network, public.Listener.Addr().String())
				if err != nil {
					return nil, err
				}
				return seemsPublic{c}, nil
			case "rebind.example.com":
				return d.DialContext(ctx, network, private.Listener.Addr().String())
			case "127.0.0.1", "localhost", "::1":
				return d.DialContext(ctx, network, addr)
			}
			t.Errorf("dialled %s", addr)
			return nil, fmt.Errorf("the test does not dial %s", addr)
		},
	}
}

// seemsPublic is a connection whose far end looks like an address on the internet.
type seemsPublic struct{ net.Conn }

func (seemsPublic) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(93, 184, 215, 14), Port: 443}
}

// registryRedirects answers with the registry's page or, for a search at
// registry.example.com or at /v0.1/servers on this computer, with a redirect
// to the words searched for.
func registryRedirects(w http.ResponseWriter, r *http.Request) {
	to := r.URL.Query().Get("search")
	if to != "" && (r.Host == "registry.example.com" || (r.URL.Path == "/v0.1/servers" && !strings.HasSuffix(r.Host, ".example.com"))) {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	io.WriteString(w, registryPageJSON)
}

// Issue 116: a registry's answer may not send the app to this computer or its
// network, by address or by a name that resolves there when it is dialled, nor
// from https to plain http; a redirect to another public address is followed.
func TestRegistryRedirectsStayPublic(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	private := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("reached a private service: %s%s", r.Host, r.URL)
	}))
	defer private.Close()
	public := httptest.NewTLSServer(http.HandlerFunc(registryRedirects))
	defer public.Close()
	defer func(rt func() http.RoundTripper) { registryTransport = rt }(registryTransport)
	fake := registryNet(t, public, private)
	registryTransport = func() http.RoundTripper { return fake }
	if err := e.SetMCPRegistryAddress("https://registry.example.com"); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"", "https://mirror.example.com/v0.1/servers?limit=30"} {
		if page, err := e.SearchMCPRegistry(ctx, to, ""); err != nil || len(page.Servers) != 2 {
			t.Errorf("redirected to %q: %+v, %v", to, page, err)
		}
	}
	_, port, _ := net.SplitHostPort(private.Listener.Addr().String())
	for _, to := range []string{
		private.URL, "http://127.0.0.1:" + port, "https://localhost:" + port, "https://[::1]:" + port, "https://[::ffff:127.0.0.1]:" + port,
		"https://10.0.0.1/v0.1/servers", "https://172.16.0.1/", "https://192.168.1.1/", "https://169.254.169.254/latest/meta-data/",
		"https://100.100.100.100/", "https://[fd00::1]/", "https://[fe80::1]/", "https://[64:ff9b::a00:1]/",
		"https://rebind.example.com/v0.1/servers", "http://mirror.example.com/v0.1/servers",
	} {
		if _, err := e.SearchMCPRegistry(ctx, to, ""); !refusedRedirect(err) {
			t.Errorf("redirected to %s: %v", to, err)
		}
	}
}

// refusedRedirect reports an error of the guard's own, not a connection that
// merely failed.
func refusedRedirect(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "may not reach a private address") || strings.Contains(err.Error(), "refused a redirect from https to http"))
}

// Issue 116: a registry on this computer still works, its redirects to itself
// and to public addresses too; it cannot send the app on to another service
// here or on the network.
func TestALocalRegistryKeepsItsOwnRedirects(t *testing.T) {
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("reached another local service: %s%s", r.Host, r.URL)
	}))
	defer other.Close()
	public := httptest.NewTLSServer(http.HandlerFunc(registryRedirects))
	defer public.Close()
	local := httptest.NewServer(http.HandlerFunc(registryRedirects))
	defer local.Close()
	defer func(rt func() http.RoundTripper) { registryTransport = rt }(registryTransport)
	fake := registryNet(t, public, other)
	registryTransport = func() http.RoundTripper { return fake }
	if err := e.SetMCPRegistryAddress(local.URL); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"", "/moved", local.URL + "/moved?page=2", "https://mirror.example.com/v0.1/servers"} {
		if page, err := e.SearchMCPRegistry(ctx, to, ""); err != nil || len(page.Servers) != 2 {
			t.Errorf("redirected to %q: %+v, %v", to, page, err)
		}
	}
	_, port, _ := net.SplitHostPort(other.Listener.Addr().String())
	for _, to := range []string{other.URL, "https://localhost:" + port, "https://10.0.0.1/", "https://192.168.1.1/", "https://rebind.example.com/"} {
		if _, err := e.SearchMCPRegistry(ctx, to, ""); !refusedRedirect(err) {
			t.Errorf("redirected to %s: %v", to, err)
		}
	}
}
