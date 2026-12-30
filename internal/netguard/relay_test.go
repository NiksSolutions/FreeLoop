package netguard

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// inContainer is the relay as a container runs it, on this computer's Node.js, and the
// proxy it leads to.
type inContainer struct {
	*Egress
	// addr is where programs of the container find the relay.
	addr string
	// given is what the program run along reads.
	given chan []byte
	// end stops the relay, and ended is closed once ServeRelay has returned.
	end   func()
	ended chan struct{}

	mu      sync.Mutex
	refused []Refused
	// said are the lines of the relay's error output.
	said []string
}

func relayed(t *testing.T, hosts ...string) *inContainer {
	t.Helper()
	return relayedWith(t, nil, hosts...)
}

// relayedWith has the relay run a program along.
func relayedWith(t *testing.T, program []string, hosts ...string) *inContainer {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no Node.js")
	}
	c := &inContainer{ended: make(chan struct{}), given: make(chan []byte, 10)}
	c.Egress = NewEgress(hosts, func(r Refused) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.refused = append(c.refused, r)
	})
	c.allowPrivate = true
	t.Cleanup(c.Close)
	script := filepath.Join(t.TempDir(), "relay.js")
	if err := os.WriteFile(script, []byte(RelayScript), 0o600); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.addr = free.Addr().String()
	free.Close()
	_, port, _ := net.SplitHostPort(c.addr)
	cmd := exec.Command(node, append([]string{script, port}, program...)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	errs, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c.end = sync.OnceFunc(func() { cmd.Process.Kill() })
	ready, read := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(read)
		for lines := bufio.NewScanner(errs); lines.Scan(); {
			c.mu.Lock()
			c.said = append(c.said, lines.Text())
			c.mu.Unlock()
		}
	}()
	go func() {
		c.ServeRelay(struct {
			io.Reader
			io.WriteCloser
		}{out, in}, func() { close(ready) }, c.given)
		<-read
		cmd.Wait()
		close(c.ended)
	}()
	t.Cleanup(func() {
		c.end()
		<-c.ended
	})
	select {
	case <-ready:
	case <-c.ended:
		t.Fatalf("the relay ended: %q", c.said)
	case <-time.After(20 * time.Second):
		t.Fatal("the relay did not start")
	}
	return c
}

// client is a program in the container, which has nothing but the relay's address.
func (c *inContainer) client(user *url.Userinfo) *http.Client {
	tr := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", User: user, Host: c.addr}), MaxIdleConnsPerHost: 100}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

func (c *inContainer) toldOf() []Refused {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.refused)
}

func listed(srv *httptest.Server) string { return srv.Listener.Addr().String() }

func status(t *testing.T, c *http.Client, u string) int {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatalf("%s: %v", u, err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

// ENV-012: programs of a container without a network reach the listed hosts through its
// relay, without a password, and nothing else.
func TestRelay(t *testing.T) {
	hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(w, io.MultiReader(strings.NewReader("hello "), r.Body))
	})
	plain, secure, other := httptest.NewServer(hello), httptest.NewTLSServer(hello), httptest.NewServer(hello)
	defer plain.Close()
	defer secure.Close()
	defer other.Close()
	c := relayed(t, listed(plain), listed(secure))
	client := c.client(nil)
	client.Transport.(*http.Transport).TLSClientConfig = secure.Client().Transport.(*http.Transport).TLSClientConfig
	for _, u := range []string{plain.URL, secure.URL} {
		res, err := client.Post(u, "text/plain", strings.NewReader("there"))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "hello there" {
			t.Errorf("%s: %s %q", u, res.Status, body)
		}
	}
	for range 2 {
		if got := status(t, client, other.URL); got != http.StatusForbidden {
			t.Errorf("a host that is not listed: %d", got)
		}
	}
	if told := c.toldOf(); len(told) != 1 || told[0].Private || told[0].Listed() != listed(other) {
		t.Errorf("told of %v", told)
	}
	if web := (Refused{Host: "example.com", Port: 443}); web.Listed() != "example.com" {
		t.Errorf("a web server is listed as %s", web.Listed())
	}

	// Another list holds from the next connection on, and says again what it refuses.
	c.SetHosts([]string{listed(other)})
	if got := status(t, client, other.URL); got != http.StatusOK {
		t.Errorf("a host listed since: %d", got)
	}
	if got := status(t, client, plain.URL); got != http.StatusForbidden {
		t.Errorf("a host no longer listed: %d", got)
	}
	if told := c.toldOf(); len(told) != 2 {
		t.Errorf("told of %v", told)
	}

	// The user's own command has a pass for as long as it runs.
	user, end := c.Pass()
	if got := status(t, c.client(user), plain.URL); got != http.StatusOK {
		t.Errorf("with a pass: %d", got)
	}
	end()
	if got := status(t, c.client(user), plain.URL); got != http.StatusForbidden {
		t.Errorf("with a pass that has ended: %d", got)
	}
}

// Local-only mode closes the relay too, and a listed host that leads to this computer is
// refused, as in the system's sandbox.
func TestRelayKeepsToPublicHosts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c := relayed(t, listed(srv), "nothing.invalid")
	client := c.client(nil)
	SetLocalOnly(true)
	got := status(t, client, srv.URL)
	SetLocalOnly(false)
	if got != http.StatusForbidden {
		t.Errorf("in local-only mode: %d", got)
	}
	// A listed host that cannot be reached was not refused.
	if got := status(t, client, "http://nothing.invalid/"); got != http.StatusBadGateway {
		t.Errorf("a host without an address: %d", got)
	}
	if told := c.toldOf(); len(told) != 0 {
		t.Errorf("told of %v", told)
	}
	c.allowPrivate = false
	if got := status(t, client, srv.URL); got != http.StatusForbidden {
		t.Errorf("an address on this computer: %d", got)
	}
	if told := c.toldOf(); len(told) != 1 || !told[0].Private {
		t.Errorf("told of %v", told)
	}
}

// Everything arrives, whole, however many ask at once and however slowly one reads.
func TestRelayCarriesEverything(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<18) // 4 MiB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			h := sha256.New()
			io.Copy(h, r.Body)
			fmt.Fprintf(w, "%x", h.Sum(nil))
			return
		}
		w.Write(big)
	}))
	defer srv.Close()
	c := relayed(t, listed(srv))
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			client := c.client(nil)
			defer client.CloseIdleConnections()
			if i%2 == 0 {
				res, err := client.Post(srv.URL, "", bytes.NewReader(big))
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				if sum, _ := io.ReadAll(res.Body); string(sum) != fmt.Sprintf("%x", sha256.Sum256(big)) {
					t.Errorf("an upload arrived as %s", sum)
				}
				return
			}
			res, err := client.Get(srv.URL)
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			if got, err := io.ReadAll(res.Body); err != nil || !bytes.Equal(got, big) {
				t.Errorf("a download of %d bytes, %v", len(got), err)
			}
		})
	}
	wg.Wait()

	// The server is long done, and closed the connection, when this one reads the end.
	conn, err := net.Dial("tcp", c.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Little next to the answer, and more than one of the pieces Linux sends on loopback.
	conn.(*net.TCPConn).SetReadBuffer(128 << 10)
	fmt.Fprintf(conn, "GET %s/ HTTP/1.0\r\nHost: %s\r\n\r\n", srv.URL, listed(srv))
	time.Sleep(500 * time.Millisecond)
	got, err := io.ReadAll(conn)
	if _, body, _ := bytes.Cut(got, []byte("\r\n\r\n")); err != nil || !bytes.Equal(body, big) {
		t.Errorf("a slow reader had %d of %d bytes, %v", len(body), len(big), err)
	}
}

// Connections that nobody reads from hold up none of the others.
func TestRelayStalledConnections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/endless" {
			chunk := make([]byte, 64<<10)
			for {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		}
		io.WriteString(w, "hello")
	}))
	defer srv.CloseClientConnections()
	c := relayed(t, listed(srv))
	for range 100 {
		conn, err := net.Dial("tcp", c.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "GET %s/endless HTTP/1.1\r\nHost: %s\r\n\r\n", srv.URL, listed(srv))
	}
	time.Sleep(time.Second)
	client := c.client(nil)
	client.Timeout = 10 * time.Second
	if got := status(t, client, srv.URL); got != http.StatusOK {
		t.Errorf("beside a hundred stalled connections: %d", got)
	}
}

// Nor do connections keep the program that runs along from hearing and being heard, however
// many are stuck either way.
func TestRelayHearsItsProgram(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			<-stop // and reads nothing
			return
		}
		for chunk := make([]byte, 64<<10); ; {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.CloseClientConnections()
	defer close(stop)
	c := relayedWith(t, []string{"node", "-e", `process.stdin.on("data", (b) => process.stdout.write(b))`}, listed(srv))
	for i := range 150 {
		conn, err := net.Dial("tcp", c.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if i%2 == 0 {
			fmt.Fprintf(conn, "GET %s/ HTTP/1.1\r\nHost: %s\r\n\r\n", srv.URL, listed(srv))
			continue
		}
		fmt.Fprintf(conn, "POST %s/ HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n\r\n", srv.URL, listed(srv), 1<<30)
		go func() {
			for chunk := make([]byte, 64<<10); ; {
				if _, err := conn.Write(chunk); err != nil {
					return
				}
			}
		}()
	}
	time.Sleep(3 * time.Second)
	for i := range 3 {
		line, began := fmt.Sprint("line ", i), time.Now()
		c.given <- []byte(line + "\n")
		heard := func() bool { c.mu.Lock(); defer c.mu.Unlock(); return slices.Contains(c.said, line) }
		for !heard() && time.Since(began) < 10*time.Second {
			time.Sleep(time.Millisecond)
		}
		if took := time.Since(began); !heard() {
			t.Fatalf("line %d did not come back", i)
		} else {
			t.Logf("line %d came back after %v", i, took.Round(time.Millisecond))
		}
	}
}

// A program that runs along with the relay reads what it is given, what it says arrives by
// the line, and the relay ends with it: there is no way out without the watch.
func TestRelayRunsAProgram(t *testing.T) {
	c := relayedWith(t, []string{"node", "-e", `console.log("one"); process.stdout.write("tw"); setTimeout(() => console.log("o"), 50);
		let got = ""; process.stdin.on("data", (b) => { got += b; if (got.endsWith("d\n")) { console.log("read", got.length); setTimeout(() => process.exit(0), 100) } })`})
	c.given <- append(bytes.Repeat([]byte("x"), 1<<20), '\n')
	time.Sleep(200 * time.Millisecond)
	c.given <- []byte("more\nend\n")
	select {
	case <-c.ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the relay outlived its program")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Equal(c.said, []string{"one", "two", "read 1048586", "node ended (0)"}) {
		t.Errorf("said %q", c.said)
	}
}

// ServeRelay ends with the relay, and the relay with the proxy's end of it.
func TestRelayEnds(t *testing.T) {
	c := relayed(t)
	c.end()
	select {
	case <-c.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("ServeRelay outlived the relay")
	}

	// What says it is the relay may be anything, and this proxy waits for it no longer than
	// it runs.
	here, there := net.Pipe()
	ended := make(chan struct{})
	e := NewEgress(nil, nil)
	defer e.Close()
	go func() {
		e.ServeRelay(there, func() { t.Error("ready") }, nil)
		close(ended)
	}()
	here.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
	here.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("ServeRelay outlived something else")
	}
}
