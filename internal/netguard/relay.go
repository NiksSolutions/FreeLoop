package netguard

import (
	"context"
	_ "embed"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

// RelayScript runs beside a container that has no network of its own (ENV-012), on Node.js,
// with the port to listen on as its argument, and after it a program to run along, if any.
// ServeRelay is its other end.
//
//go:embed relay.js
var RelayScript string

// relayStreams is how many connections one container has at a time. RelayScript counts on no
// more than 1000.
const relayStreams = 1000

// ServeRelay gives the programs of a container without a network this proxy. conn leads to
// the relay beside it, RelayScript, which sends each of their connections as an HTTP/2
// stream. ready is called when the relay takes connections. The program it runs along reads
// what is sent on given, which nobody closes; what it prints is in the relay's error output.
// ServeRelay returns when conn has ended, and closes it. Those connections need no password,
// as nothing but the container gets to its relay.
func (e *Egress) ServeRelay(conn io.ReadWriteCloser, ready func(), given <-chan []byte) {
	one := &relayConn{ReadWriteCloser: conn, closed: make(chan struct{})}
	var h2 http.Protocols
	h2.SetUnencryptedHTTP2(true)
	var once sync.Once
	srv := &http.Server{
		Protocols: &h2,
		// One connection may have little on the way, near as the other end is, so that some
		// whose server does not read keep none of the others waiting. All of them together
		// may have the most Go allows.
		HTTP2:          &http.HTTP2Config{MaxConcurrentStreams: relayStreams, MaxReceiveBufferPerStream: 64 << 10, MaxReceiveBufferPerConnection: 4<<20 - 1},
		MaxHeaderBytes: 4 << 10,
		ErrorLog:       log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ready":
				once.Do(ready)
				return
			case "/given":
				for {
					select {
					case b := <-given:
						if _, err := w.Write(b); err != nil || http.NewResponseController(w).Flush() != nil {
							return
						}
					case <-r.Context().Done():
						return
					}
				}
			}
			e.relay(w, r)
		}),
	}
	srv.Serve(&oneListener{conn: one, closed: one.closed})
	one.Close()
}

// relay is one connection of a program in the container.
func (e *Egress) relay(w http.ResponseWriter, r *http.Request) {
	here, there := net.Pipe()
	defer here.Close()
	select {
	case e.relayed <- relayedConn{there}:
	case <-r.Context().Done():
		return
	case <-e.closed:
		return
	}
	out := http.NewResponseController(w)
	w.WriteHeader(http.StatusOK)
	if out.Flush() != nil {
		return
	}
	go func() {
		io.Copy(here, r.Body)
		here.Close()
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := here.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil || out.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// relayedConn is a connection that came through a relay, for the proxy's server.
type relayedConn struct{ net.Conn }

type relayedKey struct{}

// markRelayed has authorized tell a relayed connection from one of this computer's.
func markRelayed(ctx context.Context, c net.Conn) context.Context {
	if _, ok := c.(relayedConn); ok {
		return context.WithValue(ctx, relayedKey{}, true)
	}
	return ctx
}

// relayedListener hands the proxy's server the connections relay takes.
type relayedListener struct{ e *Egress }

func (l relayedListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.e.relayed:
		return c, nil
	case <-l.e.closed:
		return nil, net.ErrClosed
	}
}

func (relayedListener) Close() error   { return nil }
func (relayedListener) Addr() net.Addr { return relayAddr{} }

// relayConn is a program's standard input and output as a connection. It has no deadlines:
// the server sets none on it.
type relayConn struct {
	io.ReadWriteCloser
	once   sync.Once
	closed chan struct{}
}

func (c *relayConn) Close() (err error) {
	c.once.Do(func() {
		err = c.ReadWriteCloser.Close()
		close(c.closed)
	})
	return err
}

func (*relayConn) LocalAddr() net.Addr              { return relayAddr{} }
func (*relayConn) RemoteAddr() net.Addr             { return relayAddr{} }
func (*relayConn) SetDeadline(time.Time) error      { return nil }
func (*relayConn) SetReadDeadline(time.Time) error  { return nil }
func (*relayConn) SetWriteDeadline(time.Time) error { return nil }

type relayAddr struct{}

func (relayAddr) Network() string { return "relay" }
func (relayAddr) String() string  { return "relay" }
