package netguard

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// connect asks e for a tunnel to authority, and returns the connection and the answer.
func connect(t *testing.T, e *Egress, authority string, headers ...string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	here, there := net.Pipe()
	t.Cleanup(func() { here.Close() })
	here.SetDeadline(time.Now().Add(10 * time.Second))
	e.relayed <- relayedConn{there}
	fmt.Fprintf(here, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", authority, authority, strings.Join(headers, ""))
	r := bufio.NewReader(here)
	res, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("%s: %v", authority, err)
	}
	return here, r, res.StatusCode
}

// told is an onBlocked that keeps what it hears.
func told() (hear func(Refused), all func() []Refused) {
	c := make(chan Refused, 1000)
	return func(r Refused) { c <- r }, func() (out []Refused) {
		for {
			select {
			case r := <-c:
				out = append(out, r)
			case <-time.After(50 * time.Millisecond):
				return out
			}
		}
	}
}

// What a host is compared with the list by is what is dialled: nothing that is no name and no
// plain address passes, however it ends, and nobody is offered to allow a wildcard.
func TestEgressTakesPlainHosts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	hear, all := told()
	e := NewEgress([]string{"*.example.com", "*.example.com:" + port}, hear)
	defer e.Close()
	e.allowPrivate = true
	for _, host := range []string{
		"[::ffff:127.0.0.1%25x.example.com]", "[::1%25.example.com]", "*.example.com", "*.other.example", "a..example.com", ".example.com",
		"127.0.0.1#.example.com", "é.example.com", "a%25.example.com", strings.Repeat("a.", 130) + "example.com",
	} {
		if c, _, got := connect(t, e, host+":"+port); got != http.StatusBadRequest {
			t.Errorf("a tunnel to %.60s: %d", host, got)
			c.Close()
		}
	}
	for _, host := range []string{"[::ffff:127.0.0.1%25x.example.com]:" + port, "*.example.com"} {
		req := httptest.NewRequest(http.MethodGet, "http://placeholder/", nil)
		req.URL.Host = strings.ReplaceAll(host, "%25", "%")
		w := httptest.NewRecorder()
		if e.answer(w, req, false); w.Code != http.StatusBadRequest {
			t.Errorf("a request to %s: %d", host, w.Code)
		}
	}
	if got := all(); len(got) != 0 {
		t.Errorf("told of %v", got)
	}
	// An address is one, and is not on this list.
	if _, _, got := connect(t, e, "[::ffff:127.0.0.1]:"+port); got != http.StatusForbidden {
		t.Errorf("an address: %d", got)
	}
}

// echConfig is a list with one key to encrypt a TLS client's hello with, public being the
// name that it says in the open.
func echConfig(t *testing.T, public string) []byte {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var c bytes.Buffer
	c.Write([]byte{1, 0, 0x20, 0, 32})
	c.Write(key.PublicKey().Bytes())
	c.Write([]byte{0, 4, 0, 1, 0, 1, 0, byte(len(public))})
	c.WriteString(public)
	c.Write([]byte{0, 0})
	one := binary.BigEndian.AppendUint16([]byte{0xfe, 0x0d}, uint16(c.Len()))
	one = append(one, c.Bytes()...)
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(one))), one...)
}

// A server may have many sites, and gives the one a program asks for. So the name in the
// open at the start of an encrypted connection is on the list too, or the connection ends
// before the server has heard a word.
func TestATunnelLeadsToListedSites(t *testing.T) {
	reached := make(chan string, 10)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello") }))
	srv.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		reached <- h.ServerName
		return nil, nil
	}}
	srv.StartTLS()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	hear, all := told()
	e := NewEgress([]string{"localhost:" + port, "127.0.0.1:" + port, "*.example.com:" + port}, hear)
	defer e.Close()
	e.allowPrivate = true

	for _, c := range []struct {
		about, host string
		cfg         *tls.Config
		refused     string // which site, "" for none
		hidden      bool
	}{
		{about: "the host itself", host: "localhost", cfg: &tls.Config{ServerName: "LocalHost"}},
		{about: "another listed site", host: "localhost", cfg: &tls.Config{ServerName: "a.example.com"}},
		{about: "another site", host: "localhost", cfg: &tls.Config{ServerName: "elsewhere.example"}, refused: "elsewhere.example"},
		{about: "no name", host: "localhost", cfg: &tls.Config{}, refused: "localhost", hidden: true},
		{about: "a hidden name", host: "localhost", cfg: &tls.Config{ServerName: "elsewhere.example", EncryptedClientHelloConfigList: echConfig(t, "a.example.com"), MinVersion: tls.VersionTLS13}, refused: "localhost", hidden: true},
		{about: "an address has no name", host: "127.0.0.1", cfg: &tls.Config{}},
		{about: "another site at an address", host: "127.0.0.1", cfg: &tls.Config{ServerName: "elsewhere.example"}, refused: "elsewhere.example"},
	} {
		e.SetHosts(e.hosts) // so that it tells again
		conn, _, status := connect(t, e, c.host+":"+port)
		if status != http.StatusOK {
			t.Fatalf("%s: %d", c.about, status)
		}
		c.cfg.InsecureSkipVerify = true
		secure := tls.Client(conn, c.cfg)
		err := secure.Handshake()
		got := all()
		if c.refused == "" {
			if err != nil || len(got) != 0 {
				t.Errorf("%s: %v, told of %v", c.about, err, got)
			}
			<-reached
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "unrecognized name") {
			t.Errorf("%s: %v", c.about, err)
		}
		if len(got) != 1 || got[0].Host != c.refused || got[0].Hidden != c.hidden || fmt.Sprint(got[0].Port) != port {
			t.Errorf("%s: told of %+v", c.about, got)
		}
		select {
		case name := <-reached:
			t.Errorf("%s: the server heard of %q", c.about, name)
		default:
		}
	}

	// The user's own command asks for any site.
	user, end := e.Pass()
	defer end()
	conn, _, _ := connect(t, e, "localhost:"+port, "Proxy-Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte(user.String()))+"\r\n")
	if err := tls.Client(conn, &tls.Config{ServerName: "elsewhere.example", InsecureSkipVerify: true}).Handshake(); err != nil {
		t.Errorf("with a pass: %v", err)
	}
}

// What is not encrypted passes on a port of its own, where the user knows what is there, and
// on the web's only when it is SSH, which has no sites. All of what was read goes on.
func TestATunnelsFirstWords(t *testing.T) {
	e := NewEgress([]string{"example.com"}, nil)
	defer e.Close()
	hello := func(name string) string {
		var out bytes.Buffer
		tls.Client(helloTo{w: &out}, &tls.Config{ServerName: name, InsecureSkipVerify: true}).Handshake()
		return out.String()
	}
	split := hello("example.com") // in records of a few bytes each
	var records bytes.Buffer
	for part := range slices.Chunk([]byte(split[5:]), 7) {
		records.Write([]byte{tlsHandshake, 3, 1, 0, byte(len(part))})
		records.Write(part)
	}
	for _, c := range []struct {
		about, says string
		port        int
		passes      bool
	}{
		{"SSH", "SSH-2.0-OpenSSH_10.2\r\n", 443, true},
		{"a plain request", "GET / HTTP/1.1\r\nHost: elsewhere.example\r\n\r\n", 443, false},
		{"another protocol", "\x00\x00\x00\x08\x04\xd2\x16\x2f", 443, false},
		{"another protocol on a port of its own", "\x00\x00\x00\x08\x04\xd2\x16\x2f", 5432, true},
		{"TLS", split, 443, true},
		{"TLS in small records", records.String(), 443, true},
		{"TLS for another site", hello("elsewhere.example"), 443, false},
		{"TLS that is none", "\x16\x03\x01\x00\x05\x02\x00\x00\x01\x00 and more", 443, false},
		{"nothing", "", 443, true},
	} {
		r := bufio.NewReader(strings.NewReader(c.says))
		first, refused := e.begins(r, "example.com", c.port)
		if (refused == nil) != c.passes {
			t.Errorf("%s: refused %+v", c.about, refused)
		}
		if rest, _ := io.ReadAll(r); refused == nil && string(first)+string(rest) != c.says {
			t.Errorf("%s: %q arrives as %q", c.about, c.says, string(first)+string(rest))
		}
	}
}

// helloTo keeps what a TLS client says first.
type helloTo struct {
	net.Conn
	w io.Writer
}

func (c helloTo) Write(p []byte) (int, error)    { return c.w.Write(p) }
func (helloTo) Read([]byte) (int, error)         { return 0, io.EOF }
func (helloTo) SetWriteDeadline(time.Time) error { return nil }
func (helloTo) Close() error                     { return nil }

// A tunnel to the web's plain port has requests in it, and each goes where it says itself.
func TestATunnelOfPlainRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			fmt.Fprintf(w, "hello %s", r.URL.Path)
			return
		}
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", "echo")
		w.WriteHeader(http.StatusSwitchingProtocols)
		c, buf, err := http.NewResponseController(w).Hijack()
		if err == nil {
			io.Copy(c, buf)
			c.Close()
		}
	}))
	defer srv.Close()
	host := srv.Listener.Addr().String()
	hear, all := told()
	e := NewEgress([]string{"example.com", host}, hear)
	defer e.Close()
	e.allowPrivate = true
	conn, r, status := connect(t, e, "example.com:80")
	if status != http.StatusOK {
		t.Fatal(status)
	}
	ask := func(host, path string, more ...string) (int, string) {
		t.Helper()
		fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", path, host, strings.Join(more, ""))
		res, err := http.ReadResponse(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode == http.StatusSwitchingProtocols {
			return res.StatusCode, ""
		}
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := ask(host, "/a"); code != http.StatusOK || body != "hello /a" {
		t.Errorf("a listed site: %d %q", code, body)
	}
	if code, body := ask("elsewhere.example", "/b"); code != http.StatusForbidden {
		t.Errorf("another site: %d %q", code, body)
	}
	if got := all(); len(got) != 1 || got[0].Listed() != "elsewhere.example" {
		t.Errorf("told of %v", got)
	}
	if code, _ := ask(host, "/c", "Connection: Upgrade\r\n", "Upgrade: echo\r\n"); code != http.StatusSwitchingProtocols {
		t.Fatalf("a WebSocket: %d", code)
	}
	io.WriteString(conn, "there\n")
	if line, err := r.ReadString('\n'); line != "there\n" {
		t.Errorf("through it: %q, %v", line, err)
	}
}

// A program that makes hosts up fills neither the app's memory nor the conversation.
func TestEgressTellsOfFew(t *testing.T) {
	hear, all := told()
	e := NewEgress(nil, hear)
	defer e.Close()
	refuse := func(n int) {
		for i := range n {
			w := httptest.NewRecorder()
			e.answer(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("http://h%d.example/", i), nil), false)
			if w.Code != http.StatusForbidden {
				t.Fatal(w.Code)
			}
		}
	}
	refuse(10 * mostTold)
	got := all()
	if len(got) != mostTold || len(e.seen) != mostTold {
		t.Fatalf("told of %d, and keeps %d", len(got), len(e.seen))
	}
	for i, r := range got {
		if r.Last != (i == mostTold-1) {
			t.Errorf("the %d. is the last: %v", i+1, r.Last)
		}
	}
	e.SetHosts([]string{"example.com"})
	if refuse(1); len(all()) != 1 {
		t.Error("nothing is told of after another list")
	}
}
