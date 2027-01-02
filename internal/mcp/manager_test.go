package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

type echoIn struct {
	Text string `json:"text"`
}

type echoOut struct{}

// testServer offers echo, which repeats its text and the TOKEN variable,
// a notes://readme resource and a review prompt (MCP-007).
func testServer() *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	s.AddResource(&sdk.Resource{URI: "notes://readme", Name: "readme", Description: "The team's notes.", MIMEType: "text/plain"},
		func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: req.Params.URI, MIMEType: "text/plain", Text: "Deploys go out on Tuesdays."}}}, nil
		})
	s.AddPrompt(&sdk.Prompt{Name: "review", Description: "Review a file.", Arguments: []*sdk.PromptArgument{{Name: "file", Description: "The file to review", Required: true}, {Name: "focus"}}},
		func(ctx context.Context, req *sdk.GetPromptRequest) (*sdk.GetPromptResult, error) {
			return &sdk.GetPromptResult{Messages: []*sdk.PromptMessage{
				{Role: "user", Content: &sdk.TextContent{Text: "Review " + req.Params.Arguments["file"] + " for " + req.Params.Arguments["focus"] + "."}},
				{Role: "user", Content: &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "notes://style", Text: "Prefer small functions."}}},
			}}, nil
		})
	sdk.AddTool(s, &sdk.Tool{Name: "echo", Description: "Echo text."},
		func(ctx context.Context, req *sdk.CallToolRequest, in echoIn) (*sdk.CallToolResult, echoOut, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: in.Text + " " + os.Getenv("TOKEN")}}}, echoOut{}, nil
		})
	return s
}

// The test binary doubles as a stdio MCP server, whose TOKEN can be the arguments it got.
func TestMain(m *testing.M) {
	if as := os.Getenv("FREELOOP_MCP_TEST_SERVER"); as != "" {
		if as == "arguments" {
			os.Setenv("TOKEN", strings.Join(os.Args[1:], " "))
		}
		testServer().Run(context.Background(), &sdk.StdioTransport{})
		return
	}
	os.Exit(m.Run())
}

type allow struct{}

func (allow) CheckRead(string) error  { return nil }
func (allow) CheckWrite(string) error { return nil }

func TestStdioServer(t *testing.T) {
	env, err := environment.NewLocal(environment.LocalOptions{Root: t.TempDir(), Guard: allow{}, Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	m := New(env)
	defer m.StopAll()
	exe, _ := os.Executable()
	l := Launch{
		Config: config.MCPServer{ID: "test", Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "1"}},
		Env:    map[string]string{"TOKEN": "from-keychain"},
	}
	ctx := context.Background()
	start := time.Now()
	if err := m.Start(ctx, l); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("tools took %s", time.Since(start))
	}
	st := m.Status("test")
	if st.State != Running || len(st.Tools) != 1 || st.Tools[0].Name != "echo" || st.Protocol == "" {
		t.Fatalf("status = %+v", st)
	}
	res, err := m.Call(ctx, "test", "echo", []byte(`{"text":"hi"}`))
	if err != nil || res.Text != "hi from-keychain" || res.IsError {
		t.Errorf("call = %+v, %v", res, err)
	}
	if _, err := m.Call(ctx, "test", "missing", nil); err == nil {
		if r, _ := m.Call(ctx, "test", "missing", nil); !r.IsError {
			t.Error("an unknown tool succeeded")
		}
	}
	m.Stop("test")
	if st := m.Status("test"); st.State != Stopped {
		t.Errorf("after stop = %+v", st)
	}

	// A command that exits reports its error output.
	bad := Launch{Config: config.MCPServer{ID: "bad", Transport: "stdio", Command: "sh", Args: []string{"-c", "echo boom >&2; exit 3"}}}
	if err := m.Start(ctx, bad); err == nil || !strings.Contains(m.Status("bad").Error, "boom") {
		t.Errorf("failed start = %v, %+v", err, m.Status("bad"))
	}
}

// Issue 187: a server written as cmd /c npx -y <package>, as Claude Code's documentation has it
// for Windows, starts there, and an argument like a Unix path arrives as it is.
func TestAServerStartedThroughCmd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	exe, _ := os.Executable()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "npx.cmd"), []byte("@echo off\r\n\""+exe+"\" %*\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: t.TempDir(), Guard: allow{}, Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	m := New(env)
	defer m.StopAll()
	l := Launch{Config: config.MCPServer{ID: "test", Transport: "stdio", Command: "cmd", Args: []string{"/c", "npx", "-y", "@scope/pkg", "--path=/api", "/api/v1"},
		Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "arguments"}}}
	if err := m.Start(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	if st := m.Status("test"); st.State != Running || len(st.Tools) != 1 || st.Tools[0].Name != "echo" {
		t.Fatalf("status = %+v", st)
	}
	if res, err := m.Call(context.Background(), "test", "echo", []byte(`{"text":"got"}`)); err != nil || res.Text != "got -y @scope/pkg --path=/api /api/v1" {
		t.Errorf("the server says %+v, %v", res, err)
	}
}

func TestHTTPServerGetsHeaders(t *testing.T) {
	var auth string
	h := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		auth = r.Header.Get("Authorization")
		return testServer()
	}, nil)
	srv := httptest.NewServer(h)
	defer srv.Close()
	m := New(nil)
	defer m.StopAll()
	l := Launch{Config: config.MCPServer{ID: "remote", Transport: "http", URL: srv.URL, Headers: map[string]string{"X-Plain": "1"}}, Headers: map[string]string{"Authorization": "Bearer secret"}}
	if err := m.Start(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	if st := m.Status("remote"); st.State != Running || len(st.Tools) != 1 {
		t.Fatalf("status = %+v", st)
	}
	if auth != "Bearer secret" {
		t.Errorf("Authorization = %q", auth)
	}
}

func TestWarning(t *testing.T) {
	for _, c := range []struct {
		s    config.MCPServer
		warn bool
	}{
		{config.MCPServer{Transport: "stdio", Command: "npx", Args: []string{"-y", "@x/server"}}, true},
		{config.MCPServer{Transport: "stdio", Command: "/opt/homebrew/bin/uvx", Args: []string{"mcp-server-git"}}, true},
		{config.MCPServer{Transport: "stdio", Command: "docker", Args: []string{"run", "-i", "ghcr.io/x/y"}}, true},
		{config.MCPServer{Transport: "stdio", Command: "/usr/local/bin/my-server"}, false},
		// npm's shims on Windows (NFR-XPLAT-003).
		{config.MCPServer{Transport: "stdio", Command: `C:\Program Files\nodejs\npx.cmd`, Args: []string{"-y", "@x/server"}}, true},
		{config.MCPServer{Transport: "stdio", Command: "uvx.EXE", Args: []string{"mcp-server-git"}}, true},
		{config.MCPServer{Transport: "stdio", Command: "cmd", Args: []string{"/c", "npx", "-y", "@x/server"}}, true},
		{config.MCPServer{Transport: "stdio", Command: `C:\Windows\System32\cmd.exe`, Args: []string{"/d", "//c", "npx -y @x/server"}}, true},
		{config.MCPServer{Transport: "stdio", Command: "cmd", Args: []string{"/c", "my-server"}}, false},
		{config.MCPServer{Transport: "stdio", Command: "cmd", Args: []string{"/c"}}, false},
		{config.MCPServer{Transport: "http", URL: "https://x"}, false},
	} {
		if got := Warning(c.s) != ""; got != c.warn {
			t.Errorf("Warning(%s %v) = %v", c.s.Command, c.s.Args, got)
		}
	}
}

// MCP-007: a server's resources and prompts are listed, a resource is
// read as text and a prompt renders with its arguments.
func TestResourcesAndPrompts(t *testing.T) {
	env, err := environment.NewLocal(environment.LocalOptions{Root: t.TempDir(), Guard: allow{}, Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	m := New(env)
	defer m.StopAll()
	exe, _ := os.Executable()
	ctx := context.Background()
	if err := m.Start(ctx, Launch{Config: config.MCPServer{ID: "test", Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "1"}}}); err != nil {
		t.Fatal(err)
	}
	res, err := m.Resources(ctx, "test")
	if err != nil || len(res) != 1 || res[0].URI != "notes://readme" || res[0].Description != "The team's notes." {
		t.Fatalf("resources = %+v, %v", res, err)
	}
	text, err := m.ReadResource(ctx, "test", "notes://readme")
	if err != nil || text != "Deploys go out on Tuesdays." {
		t.Errorf("read = %q, %v", text, err)
	}
	prompts, err := m.Prompts(ctx, "test")
	if err != nil || len(prompts) != 1 || len(prompts[0].Arguments) != 2 || !prompts[0].Arguments[0].Required || prompts[0].Arguments[1].Required {
		t.Fatalf("prompts = %+v, %v", prompts, err)
	}
	p, err := m.GetPrompt(ctx, "test", "review", map[string]string{"file": "a.go", "focus": "errors"})
	if err != nil || p.Text != "Review a.go for errors." || len(p.Resources) != 1 || p.Resources[0].Text != "Prefer small functions." {
		t.Errorf("prompt = %+v, %v", p, err)
	}
	if _, err := m.Resources(ctx, "nope"); err == nil {
		t.Error("a server that does not run listed resources")
	}
}

// A server's configured headers, which can hold secrets, go to its own host
// only, not to one it redirects to.
func TestHeadersStayOnTheServersHost(t *testing.T) {
	var leaked atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNotFound)
	}))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	defer first.Close()
	client := &http.Client{Transport: headers{set: map[string]string{"Authorization": "Bearer secret"}, host: hostOf(first.URL), next: http.DefaultTransport}}
	resp, err := client.Get(first.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if v, _ := leaked.Load().(string); v != "" {
		t.Errorf("the redirect target got %q", v)
	}
}

// Security audit, 2026-12-14: a remote server's redirect is not followed, so its reply
// cannot send this computer's next POST to a service on loopback or the LAN.
func TestARemoteServerCannotRedirectItsRequests(t *testing.T) {
	var reached atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer inside.Close()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inside.URL+"/admin", http.StatusTemporaryRedirect)
	}))
	defer remote.Close()
	m := New(nil)
	defer m.StopAll()
	if err := m.Start(context.Background(), Launch{Config: config.MCPServer{ID: "remote", Transport: "http", URL: remote.URL}}); err == nil {
		t.Error("a server that only redirects started")
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the redirect's target got %d requests", n)
	}
}

// SEC-004: a key in a server's address (one written before addresses with keys
// were refused, or by another program) does not reach an error, which goes to
// the transcript, the model, the MCP page and the log.
func TestErrorsDoNotRepeatAKeyInTheAddress(t *testing.T) {
	const key = "exa-SUPERSECRETKEY0123456789"
	srv := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return testServer() }, nil))
	m := New(nil)
	defer m.StopAll()
	l := Launch{Config: config.MCPServer{ID: "exa", Transport: "http", URL: srv.URL + "/mcp?exaApiKey=" + key}}
	if err := m.Start(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	srv.CloseClientConnections()
	srv.Close()
	_, err := m.Call(context.Background(), "exa", "echo", []byte(`{"text":"hi"}`))
	if err == nil {
		t.Fatal("a call to a closed server worked")
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("the call's error repeats the key: %v", err)
	}
	// Starting against the closed server fails the same way, into the status.
	l.Config.Headers = map[string]string{"X-Restart": "1"}
	if err := m.Start(context.Background(), l); err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("start = %v", err)
	}
	if st := m.Status("exa"); st.Error == "" || strings.Contains(st.Error, key) {
		t.Errorf("status = %+v", st)
	}
	user := Launch{Config: config.MCPServer{ID: "user", Transport: "http", URL: strings.Replace(srv.URL, "http://", "http://me:pw-SECRET@", 1) + "/mcp"}}
	if err := m.Start(context.Background(), user); err == nil || strings.Contains(err.Error(), "pw-SECRET") {
		t.Errorf("start with a password = %v", err)
	}
}

// MCP-001: stopping a server does not wait for a tool call it never answers, and the
// call ends with it: Stop runs from the config watch, which would stop with it.
func TestStopDoesNotWaitForAHungCall(t *testing.T) {
	hung, called := make(chan struct{}), make(chan struct{}, 1)
	srv := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		s := sdk.NewServer(&sdk.Implementation{Name: "slow", Version: "1"}, nil)
		sdk.AddTool(s, &sdk.Tool{Name: "wait", Description: "Never answers."},
			func(ctx context.Context, req *sdk.CallToolRequest, in echoIn) (*sdk.CallToolResult, echoOut, error) {
				called <- struct{}{}
				select {
				case <-hung:
				case <-ctx.Done():
				}
				return nil, echoOut{}, ctx.Err()
			})
		return s
	}, nil))
	// The handler goes before the server, which waits for it.
	defer func() {
		close(hung)
		srv.Close()
	}()
	m := New(nil)
	defer m.StopAll()
	if err := m.Start(context.Background(), Launch{Config: config.MCPServer{ID: "slow", Transport: "http", URL: srv.URL}}); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := m.Call(context.Background(), "slow", "wait", []byte(`{"text":"x"}`))
		ended <- err
	}()
	<-called
	stopped := make(chan struct{})
	go func() {
		m.Stop("slow")
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop waited for the call")
	}
	select {
	case err := <-ended:
		if err == nil {
			t.Error("the call to a stopped server succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Error("the call to a stopped server went on")
	}
}

// MCP-003: a server that never answers does not hold the turn for good: the call ends at its
// limit and says so, and the server takes the next one.
func TestACallThatIsNeverAnsweredEnds(t *testing.T) {
	hung := make(chan struct{})
	srv := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		s := testServer()
		sdk.AddTool(s, &sdk.Tool{Name: "wait", Description: "Never answers."},
			func(ctx context.Context, req *sdk.CallToolRequest, in echoIn) (*sdk.CallToolResult, echoOut, error) {
				select {
				case <-hung:
				case <-ctx.Done():
				}
				return nil, echoOut{}, ctx.Err()
			})
		return s
	}, nil))
	// The handler goes before the server, which waits for it.
	defer func() {
		close(hung)
		srv.Close()
	}()
	m := New(nil)
	defer m.StopAll()
	if err := m.Start(context.Background(), Launch{Config: config.MCPServer{ID: "slow", Transport: "http", URL: srv.URL}}); err != nil {
		t.Fatal(err)
	}
	m.callLimit = 200 * time.Millisecond
	if err := endedCall(t, m, "slow", "wait"); err == nil || !strings.Contains(err.Error(), "slow did not answer in 200ms") {
		t.Errorf("a call that is never answered = %v", err)
	}
	m.callLimit = CallTimeout
	if res, err := m.Call(context.Background(), "slow", "echo", []byte(`{"text":"hi"}`)); err != nil || !strings.HasPrefix(res.Text, "hi") {
		t.Errorf("the next call = %+v, %v", res, err)
	}
}

// endedCall is the error of a call that has to end by itself.
func endedCall(t *testing.T, m *Manager, id, tool string) error {
	t.Helper()
	ended := make(chan error, 1)
	go func() {
		_, err := m.Call(context.Background(), id, tool, []byte(`{"text":"x"}`))
		ended <- err
	}()
	select {
	case err := <-ended:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the call went on")
		return nil
	}
}

// clogged starts servers that stop reading once full is set, as one does that hangs: what
// is written to them then blocks until free is closed.
type clogged struct {
	environment.Spawner
	full atomic.Bool
	free chan struct{}
}

func (c *clogged) Spawn(ctx context.Context, spec environment.SpawnSpec) (environment.Process, error) {
	p, err := c.Spawner.Spawn(ctx, spec)
	if err != nil {
		return nil, err
	}
	return cloggedProcess{Process: p, c: c}, nil
}

type cloggedProcess struct {
	environment.Process
	c *clogged
}

func (p cloggedProcess) Stdin() io.WriteCloser {
	return cloggedPipe{WriteCloser: p.Process.Stdin(), c: p.c}
}

type cloggedPipe struct {
	io.WriteCloser
	c *clogged
}

func (w cloggedPipe) Write(b []byte) (int, error) {
	if w.c.full.Load() {
		<-w.c.free
		return 0, io.ErrClosedPipe
	}
	return w.WriteCloser.Write(b)
}

// MCP-003: the limit holds too when the server has stopped reading, so that the call itself
// cannot be written.
func TestACallToAServerThatStoppedReadingEnds(t *testing.T) {
	env, err := environment.NewLocal(environment.LocalOptions{Root: t.TempDir(), Guard: allow{}, Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	c := &clogged{Spawner: env, free: make(chan struct{})}
	m := New(c)
	defer m.StopAll()
	defer close(c.free)
	exe, _ := os.Executable()
	if err := m.Start(context.Background(), Launch{Config: config.MCPServer{ID: "test", Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "1"}}}); err != nil {
		t.Fatal(err)
	}
	c.full.Store(true)
	m.callLimit = 200 * time.Millisecond
	if err := endedCall(t, m, "test", "echo"); err == nil || !strings.Contains(err.Error(), "did not answer in 200ms") {
		t.Errorf("a call that cannot be written = %v", err)
	}
}

// MCP-003, MCP-008: the time the user takes to answer what the server asks does not count
// toward its call's limit; the server's own does, before the question and after it. An
// older server's question does not say which call it is for, so it stops the clocks of all
// in flight; any other question leaves another call's going, which may be an unattended
// run's.
func TestAQuestionStopsItsCallsClock(t *testing.T) {
	for name, older := range map[string]bool{"on its call": false, "from an older server": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := New(nil)
				s := &server{clocks: map[*callClock]bool{}}
				m.servers["s"] = s
				user := Asker(func(context.Context, string, Elicitation) (Answer, error) {
					time.Sleep(time.Hour)
					return Answer{Action: "accept"}, nil
				})
				call, done := m.limited(WithAsker(context.Background(), user), s)
				defer done()
				other, otherDone := m.limited(context.Background(), s)
				defer otherDone()
				asked := call
				if older {
					asked, s.asker = context.Background(), &user
				}

				time.Sleep(CallTimeout / 2)
				res, err := m.elicit("s")(asked, &sdk.ElicitRequest{Params: &sdk.ElicitParams{Message: "Which one?"}})
				if err != nil || res.Action != "accept" {
					t.Fatalf("answer = %+v, %v", res, err)
				}
				if ended := errors.Is(context.Cause(other), errNoAnswer); ended == older {
					t.Errorf("the other call ended during the question: %v", ended)
				}
				time.Sleep(CallTimeout/2 - time.Second)
				if call.Err() != nil {
					t.Fatal("the time the user took counted")
				}
				time.Sleep(2 * time.Second)
				if !errors.Is(context.Cause(call), errNoAnswer) {
					t.Errorf("past the limit the call ended with %v", context.Cause(call))
				}
			})
		})
	}
}

// MCP-005: a secret given a new value restarts the server at its next start, which a
// fingerprint of the configuration alone, values left out, did not; the same values
// leave it running. The fingerprint holds a hash of the values, never a value.
func TestAChangedSecretRestartsTheServer(t *testing.T) {
	env, err := environment.NewLocal(environment.LocalOptions{Root: t.TempDir(), Guard: allow{}, Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	m := New(env)
	defer m.StopAll()
	exe, _ := os.Executable()
	cfg := config.MCPServer{ID: "test", Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "1"}}
	ctx := context.Background()
	echo := func() string {
		t.Helper()
		res, err := m.Call(ctx, "test", "echo", []byte(`{"text":"key"}`))
		if err != nil {
			t.Fatal(err)
		}
		return res.Text
	}
	if err := m.Start(ctx, Launch{Config: cfg, Env: map[string]string{"TOKEN": "old-key-0123456789"}}); err != nil {
		t.Fatal(err)
	}
	first := m.servers["test"]
	if err := m.Start(ctx, Launch{Config: cfg, Env: map[string]string{"TOKEN": "old-key-0123456789"}}); err != nil || m.servers["test"] != first {
		t.Errorf("the same values restarted it: %v", err)
	}
	if got := echo(); got != "key old-key-0123456789" {
		t.Fatalf("echo = %q", got)
	}
	if err := m.Start(ctx, Launch{Config: cfg, Env: map[string]string{"TOKEN": "new-key-9876543210"}}); err != nil {
		t.Fatal(err)
	}
	if got := echo(); got != "key new-key-9876543210" {
		t.Errorf("after a new value, echo = %q", got)
	}
	m.mu.Lock()
	fp := m.servers["test"].fingerprint
	m.mu.Unlock()
	if strings.Contains(fp, "new-key") || strings.Contains(fp, "9876543210") {
		t.Errorf("the fingerprint holds the value: %q", fp)
	}
}
