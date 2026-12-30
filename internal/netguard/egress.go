package netguard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Egress is a sandboxed session's way to the internet (ENV-010). The sandbox
// lets its commands reach only this computer, and this proxy on this computer forwards to
// the hosts an environment lists and refuses the rest. So a command that ignores
// the proxy variables gets no connection at all: it fails closed. TLS passes
// through untouched, and the proxy sees only the site a client asks for (tunnel).
type Egress struct {
	token     string
	onBlocked func(Refused)
	srv       *http.Server
	addr      string
	// relayed takes the connections of a container's relay, and closed ends with the proxy.
	relayed chan relayedConn
	closed  chan struct{}
	end     sync.Once
	// allowPrivate is for tests, whose servers are on loopback.
	allowPrivate bool

	mu    sync.Mutex
	hosts []string
	seen  map[string]bool
	// passes are the passwords with which a command reaches any public host (Pass).
	passes map[string]bool
}

// Refused is a host the proxy refused. Private says it is on the list and leads to this
// computer or its network, where the proxy lets nobody, and Hidden that it is on the list and
// the program did not say in the open which of its sites it wants. Last says that the proxy
// tells of no more until it goes by another list.
type Refused struct {
	Host                  string
	Port                  int
	Private, Hidden, Last bool
}

// Listed is how a list of hosts names the one refused: with its port, unless it is the web's.
func (r Refused) Listed() string {
	if r.Port == 80 || r.Port == 443 {
		return r.Host
	}
	return net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
}

const (
	// proxyUser names the proxy's only client in its URL.
	proxyUser = "freeloop"
	// mostTold is how many refused hosts are told of: a program can make up any number.
	mostTold = 50
	// maxHeaders is what a request may bring besides its body. A program can send a thousand
	// at a time.
	maxHeaders = 64 << 10
)

// StartEgress starts a proxy on loopback for the listed hosts. A password in its
// URL keeps other programs on this computer, sandboxed sessions included, from
// borrowing its list. onBlocked hears once of each host it refuses.
func StartEgress(hosts []string, onBlocked func(Refused)) (*Egress, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("the egress proxy: %w", err)
	}
	e := NewEgress(hosts, onBlocked)
	e.addr = ln.Addr().String()
	go e.srv.Serve(ln)
	return e, nil
}

// NewEgress is StartEgress for a container without a network (ENV-012): the proxy listens
// nowhere on this computer, and the container's relay leads to it (ServeRelay).
func NewEgress(hosts []string, onBlocked func(Refused)) *Egress {
	e := &Egress{hosts: slices.Clone(hosts), token: password(), onBlocked: onBlocked, seen: map[string]bool{}, passes: map[string]bool{},
		relayed: make(chan relayedConn), closed: make(chan struct{})}
	e.srv = &http.Server{Handler: e, ReadHeaderTimeout: 30 * time.Second, MaxHeaderBytes: maxHeaders, ConnContext: markRelayed}
	go e.srv.Serve(relayedListener{e})
	return e
}

func password() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// SetHosts has the proxy go by another list from the next connection on. Of a host it
// refuses it says so again.
func (e *Egress) SetHosts(hosts []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hosts, e.seen = slices.Clone(hosts), map[string]bool{}
}

// Pass returns a user and password with which a command reaches any public host until end
// is called: one of the user's own, such as the setup of a worktree, as it does in the
// system's sandbox (NetworkAll).
func (e *Egress) Pass() (user *url.Userinfo, end func()) {
	pass := password()
	e.mu.Lock()
	e.passes[pass] = true
	e.mu.Unlock()
	return url.UserPassword(proxyUser, pass), func() {
		e.mu.Lock()
		delete(e.passes, pass)
		e.mu.Unlock()
	}
}

// URL is the proxy's address for a command's environment.
func (e *Egress) URL() string {
	return (&url.URL{Scheme: "http", User: url.UserPassword(proxyUser, e.token), Host: e.addr}).String()
}

// Port is the loopback port the proxy listens on.
func (e *Egress) Port() int {
	_, p, _ := net.SplitHostPort(e.addr)
	port, _ := strconv.Atoi(p)
	return port
}

// ServeUnix serves the proxy on a Unix socket at path too, for a sandbox whose
// commands cannot reach this computer's loopback (bubblewrap's, OQ-037); the
// socket is mounted into it. The password is still needed. Close removes it.
func (e *Egress) ServeUnix(path string) error {
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("the egress proxy: %w", err)
	}
	go e.srv.Serve(ln)
	return nil
}

// Token is the proxy's password, for redaction.
func (e *Egress) Token() string { return e.token }

// Close stops the proxy and every connection through it.
func (e *Egress) Close() {
	e.end.Do(func() { close(e.closed) })
	e.srv.Close()
}

// authorized reports a request this proxy is for, and whether a Pass lets it reach any
// public host.
func (e *Egress) authorized(r *http.Request) (ok, any bool) {
	given := []byte(r.Header.Get("Proxy-Authorization"))
	is := func(pass string) bool {
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(proxyUser+":"+pass))
		return subtle.ConstantTimeCompare(given, []byte(want)) == 1
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for pass := range e.passes {
		if is(pass) {
			return true, true
		}
	}
	return r.Context().Value(relayedKey{}) != nil || is(e.token), false
}

// refuse answers a request for a host that is not to be reached, and tells of it.
func (e *Egress) refuse(w http.ResponseWriter, r Refused, why string) {
	e.tell(r)
	http.Error(w, why, http.StatusForbidden)
}

// tell tells of a host that was refused, once.
func (e *Egress) tell(r Refused) {
	what := fmt.Sprint(r.Listed(), r.Private, r.Hidden)
	e.mu.Lock()
	tell := !e.seen[what] && len(e.seen) < mostTold
	if tell {
		e.seen[what] = true
		r.Last = len(e.seen) == mostTold
	}
	e.mu.Unlock()
	if tell && e.onBlocked != nil {
		e.onBlocked(r)
	}
}

// listed reports whether the list has host now.
func (e *Egress) listed(host string, port int) bool {
	e.mu.Lock()
	hosts := e.hosts
	e.mu.Unlock()
	return HostAllowed(hosts, host, port)
}

// errPrivate is a listed host that leads to this computer or its network.
var errPrivate = errors.New("resolves to a private address")

// failed answers a request for a listed host that was not reached. Only one that leads to
// this computer or its network was refused; no other is told of, as when the computer is
// offline, and its program says so itself.
func (e *Egress) failed(w http.ResponseWriter, host string, port int, err error) {
	if errors.Is(err, errPrivate) {
		e.refuse(w, Refused{Host: host, Port: port, Private: true}, err.Error())
		return
	}
	http.Error(w, err.Error(), http.StatusBadGateway)
}

func (e *Egress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ok, any := e.authorized(r)
	if !ok {
		w.Header().Set("Proxy-Authenticate", `Basic realm="freeloop"`)
		http.Error(w, "this proxy is for one session", http.StatusProxyAuthRequired)
		return
	}
	e.answer(w, r, any)
}

// answer has a request reach the host it is for, when the list has that, or with any
// whichever it is.
func (e *Egress) answer(w http.ResponseWriter, r *http.Request, any bool) {
	host, port, err := target(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !any && !e.listed(host, port) {
		e.refuse(w, Refused{Host: host, Port: port}, host+" is not on this environment's list of hosts")
		return
	}
	if LocalOnly() {
		http.Error(w, "the app is set to connect to nothing but this computer", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodConnect {
		e.tunnel(w, r, host, port, any)
		return
	}
	(&httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = r.URL
			p.Out.Host = r.Host
			p.Out.Header.Del("Proxy-Authorization")
			p.Out.Header.Del("Proxy-Connection")
		},
		Transport:    &http.Transport{DialContext: e.dial, DisableKeepAlives: true},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) { e.failed(w, host, port, err) },
	}).ServeHTTP(w, r)
}

// target is the host and port a proxy request is for.
func target(r *http.Request) (string, int, error) {
	authority := r.Host
	scheme := "https"
	if r.Method != http.MethodConnect {
		if r.URL.Scheme != "http" || r.URL.Host == "" {
			return "", 0, errors.New("this proxy takes CONNECT and absolute http URLs")
		}
		authority, scheme = r.URL.Host, "http"
	}
	host, p, err := net.SplitHostPort(authority)
	if err != nil {
		host, p = strings.Trim(authority, "[]"), map[string]string{"https": "443", "http": "80"}[scheme]
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		return "", 0, fmt.Errorf("not a port: %q", p)
	}
	if host = strings.ToLower(strings.TrimSuffix(host, ".")); !plainHost(host) {
		return "", 0, fmt.Errorf("not a host: %.100q", host)
	}
	return host, port, nil
}

// plainHost reports a DNS name, or an address without a zone. The list judges a host by how
// it ends, and anything may stand in a zone: ::ffff:203.0.113.5%x.example.com is an address
// that ends as the names under example.com do.
func plainHost(h string) bool {
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.Zone() == ""
	}
	return len(h) <= 253 && dnsName.MatchString(h)
}

var dnsName = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)

// HostAllowed reports whether a list of hosts covers host and port: "example.com"
// the name itself, "*.example.com" names under it. The web's two ports are
// implied, and an entry names any other: "example.com:8443".
func HostAllowed(hosts []string, host string, port int) bool {
	for _, h := range hosts {
		name, p, hasPort := strings.Cut(strings.ToLower(h), ":")
		if hasPort {
			if strconv.Itoa(port) != p {
				continue
			}
		} else if port != 443 && port != 80 {
			continue
		}
		if rest, wild := strings.CutPrefix(name, "*."); wild {
			if strings.HasSuffix(host, "."+rest) {
				return true
			}
		} else if host == name {
			return true
		}
	}
	return false
}

// PrivateAddr reports an address on this computer or its local network.
func PrivateAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Is6() {
		// An IPv4 address carried inside an IPv6 one reaches the same place, on a
		// network with NAT64 or 6to4 especially.
		b := ip.As16()
		switch {
		case nat64.Contains(ip), compat4.Contains(ip):
			return PrivateAddr(netip.AddrFrom4([4]byte(b[12:16])))
		case sixToFour.Contains(ip):
			return PrivateAddr(netip.AddrFrom4([4]byte(b[2:6])))
		}
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, p := range privateRanges {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

var (
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
	compat4   = netip.MustParsePrefix("::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
	// Not public, though Go does not call them private: shared address space,
	// "this network", IETF protocol assignments, benchmarking, and site-local.
	privateRanges = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("fec0::/10"),
	}
)

// dial connects to the address it checked, so a name that resolves to a public
// address for the check cannot then lead to the local network.
func (e *Egress) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var last error = fmt.Errorf("%s has no address", host)
	for _, ip := range ips {
		if PrivateAddr(ip) && !e.allowPrivate {
			last = fmt.Errorf("%s %w", host, errPrivate)
			continue
		}
		c, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}
