package netguard

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// One server can have many sites. Those of Cloudflare have all of its customers', and give a
// program the one it asks for, so a tunnel to a listed host would lead to any of them. Which
// one it asks for a program says in the open, as it begins to encrypt, and that has to be on
// the list as well. A server may have it say that again (TLS 1.3's retry), and those tried go
// by the first name or break off. What it asks for after that only the server sees:
// Cloudflare's refuses another site then, Google's answers for all of Google's, and Fastly's,
// which has PyPI and crates.io, for many of its customers'.

const (
	// tlsHandshake is the first byte of an encrypted connection.
	tlsHandshake = 0x16
	// hiddenName is the extension with which a TLS client encrypts the site's name too.
	hiddenName = 0xfe0d
)

// noSuchSite is what a TLS server answers that has no site of that name.
var noSuchSite = []byte{0x15, 3, 3, 0, 2, 2, 112}

// tunnel gives a program a connection to host, which is on the list, or with any to one that
// need not be.
func (e *Egress) tunnel(w http.ResponseWriter, r *http.Request, host string, port int, any bool) {
	var upstream net.Conn
	// Nothing is encrypted on this port, and each request says for itself where it goes.
	plain := port == 80 && !any
	if !plain {
		var err error
		if upstream, err = e.dial(r.Context(), "tcp", net.JoinHostPort(host, strconv.Itoa(port))); err != nil {
			e.failed(w, host, port, err)
			return
		}
		defer upstream.Close()
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "this connection cannot be tunnelled", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		return
	}
	if plain {
		e.requests(client, buf.Reader)
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		if !any {
			first, refused := e.begins(buf.Reader, host, port)
			if refused != nil {
				e.tell(*refused)
				if len(first) > 0 {
					client.Write(noSuchSite)
				}
				return
			}
			if _, err := upstream.Write(first); err != nil {
				return
			}
		}
		io.Copy(upstream, buf)
	}()
	go func() {
		io.Copy(client, upstream)
		done <- struct{}{}
	}()
	<-done
}

// begins reads from r how a program begins to use its tunnel to host, for the site it asks
// for. It returns what it took from r, which is TLS or nothing, and the site when that is to
// be refused.
func (e *Egress) begins(r *bufio.Reader, host string, port int) (first []byte, refused *Refused) {
	b, err := r.Peek(1)
	switch {
	case err != nil:
		return nil, nil // it ended without a word
	case b[0] == tlsHandshake:
	case port != 443:
		// A host that is listed with a port of its own may speak anything there.
		return nil, nil
	default:
		// SSH has no sites, and some servers have it here for networks that let nothing else out.
		if b, _ := r.Peek(4); string(b) == "SSH-" {
			return nil, nil
		}
		return nil, &Refused{Host: host, Port: port, Hidden: true}
	}
	var read bytes.Buffer
	hello, err := clientHello(io.TeeReader(r, &read))
	if err != nil {
		return nil, nil // it ended in the middle
	}
	name, plain := "", false
	if hello != nil {
		name = strings.ToLower(hello.ServerName)
		_, err := netip.ParseAddr(host)
		plain = !slices.Contains(hello.Extensions, hiddenName) && (plainHost(name) || name == "" && err == nil)
	}
	switch {
	case !plain:
		return read.Bytes(), &Refused{Host: host, Port: port, Hidden: true}
	case name != "" && name != host && !e.listed(name, port):
		return read.Bytes(), &Refused{Host: name, Port: port}
	}
	return read.Bytes(), nil
}

// clientHello reads the first message of a TLS client, nil when it is none. The error is
// r's.
func clientHello(r io.Reader) (hello *tls.ClientHelloInfo, err error) {
	c := &helloConn{r: r}
	tls.Server(c, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		hello = h
		return nil, errors.New("that was all")
	}}).Handshake()
	return hello, c.err
}

// helloConn has a TLS server read what is there, and what it answers go nowhere.
type helloConn struct {
	net.Conn
	r   io.Reader
	err error
}

func (c *helloConn) Read(p []byte) (n int, err error) {
	n, err = c.r.Read(p)
	c.err = err
	return n, err
}

func (*helloConn) Write(p []byte) (int, error) { return len(p), nil }

// requests answers what comes through a tunnel to the web's port for plain requests, each
// judged by the site it names, as one that comes without a tunnel.
func (e *Egress) requests(client net.Conn, r *bufio.Reader) {
	one := &lastConn{Conn: client, r: r, closed: make(chan struct{})}
	srv := &http.Server{
		ReadHeaderTimeout: 30 * time.Second, MaxHeaderBytes: maxHeaders, ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				http.Error(w, "this is a tunnel already", http.StatusMethodNotAllowed)
				return
			}
			r.URL.Scheme, r.URL.Host = "http", r.Host
			e.answer(w, r, false)
		}),
	}
	srv.Serve(&oneListener{conn: one, closed: one.closed})
	one.Close()
}

// oneListener accepts one connection and nothing after it.
type oneListener struct {
	conn   net.Conn
	closed <-chan struct{}
	taken  bool
}

func (l *oneListener) Accept() (net.Conn, error) {
	if !l.taken {
		l.taken = true
		return l.conn, nil
	}
	<-l.closed
	return nil, net.ErrClosed
}

func (l *oneListener) Close() error   { return nil }
func (l *oneListener) Addr() net.Addr { return l.conn.LocalAddr() }

// lastConn is a connection that was read from through r before, and says when it is closed.
type lastConn struct {
	net.Conn
	r      *bufio.Reader
	once   sync.Once
	closed chan struct{}
}

func (c *lastConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *lastConn) Close() error {
	defer c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}
