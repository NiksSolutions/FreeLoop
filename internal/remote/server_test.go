package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

type phone struct {
	t      *testing.T
	base   string
	client *http.Client
	login  string
	// token is the key the phone holds, sent as a header (never a cookie, which every
	// port of the same host would receive).
	token string
	// passkey is the phone's passkey (OQ-052), once it made one.
	passkey *authenticator
}

// authorize puts the phone's key and login on a request, as the phone app does.
func (p *phone) authorize(req *http.Request) {
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	if p.login != "" {
		req.Header.Set(tsLogin, p.login)
	}
}

func (p *phone) do(method, path string, body any, extra map[string]string) (*http.Response, map[string]any) {
	p.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, p.base+path, r)
	if method == http.MethodPost {
		req.Header.Set("Origin", p.base)
		req.Header.Set(phoneHeader, "1")
		req.Header.Set("Content-Type", "application/json")
	}
	p.authorize(req)
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// started is the server on a real port, with phone access turned on in Settings.
func started(t *testing.T) (*engine.Engine, *Server, *phone) {
	t.Helper()
	dir := t.TempDir()
	keys := secrets.NewMemory()
	// The notices reach the server as they do in the app (cmd/freeloop).
	var srv atomic.Pointer[Server]
	e, err := engine.Open(engine.Options{DataDir: dir, Secrets: keys, Home: t.TempDir(), Dev: true, WatchInterval: -1, ScheduleInterval: -1,
		OnNotice: func(n engine.Notice) {
			if sv := srv.Load(); sv != nil {
				sv.Notify(n)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	cfg := e.Config()
	cfg.Remote = config.Remote{Enabled: true, Port: freePort(t), Host: "laptop.tail1234.ts.net"}
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	s := New(e, dir, keys, fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>phone</title>")},
		"manifest.webmanifest": {Data: []byte("{}")},
		"icon-192.png":         {Data: []byte("png")},
		"icon-512.png":         {Data: []byte("png")},
		"apple-touch-icon.png": {Data: []byte("png")},
		"sw.js":                {Data: []byte("// worker")},
		"assets/index-1a2b.js": {Data: []byte("// app")},
	})
	srv.Store(s)
	st := e.RemoteState()
	if !st.On {
		t.Fatalf("remote state: %+v", st)
	}
	s.apply(st)
	t.Cleanup(func() { s.apply(engine.RemoteState{}) })
	return e, s, &phone{t: t, base: "http://127.0.0.1:" + strconv.Itoa(st.Port), client: &http.Client{}}
}

// pairPhone pairs the phone and makes its passkey, as the phone app does.
func pairPhone(t *testing.T, s *Server, p *phone) {
	t.Helper()
	pairOnly(t, s, p)
	p.addPasskey()
}

// pairOnly pairs the phone and makes no passkey, as a phone paired before passkeys.
func pairOnly(t *testing.T, s *Server, p *phone) {
	t.Helper()
	ps, err := s.StartPairing()
	if err != nil {
		t.Fatal(err)
	}
	resp, out := p.do("POST", "/api/pair", map[string]string{"code": strings.ToLower(ps.Code), "name": "Test phone"}, nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("pair: %d %v", resp.StatusCode, out)
	}
	id := out["id"].(string)
	if _, out := p.do("GET", "/api/pair/"+id, nil, nil); out["answer"] != "waiting" {
		t.Fatalf("before the answer: %v", out)
	}
	if st := s.Status(); st.Pairing == nil || st.Pairing.Phone != "Test phone" {
		t.Fatalf("Settings does not show the waiting phone: %+v", st.Pairing)
	}
	if err := s.AnswerPairing(true); err != nil {
		t.Fatal(err)
	}
	resp, out = p.do("GET", "/api/pair/"+id, nil, nil)
	token, _ := out["token"].(string)
	if out["answer"] != "allowed" || len(token) < 40 {
		t.Fatalf("after allowing: %v", out)
	}
	if c := resp.Header.Get("Set-Cookie"); c != "" {
		t.Errorf("the key was also sent as a cookie: %s", c)
	}
	p.token = token
	if _, out := p.do("GET", "/api/pair/"+id, nil, nil); out["answer"] != "refused" || out["token"] != nil {
		t.Errorf("the key went out twice: %v", out)
	}
}

// SEC-020: one code takes at most five wrong tries and is then replaced by a new one,
// and wrong codes are slowed, each pause longer than the one before, rather than
// closing the window: anything that reaches the port could otherwise keep the user
// from ever pairing, without knowing the code. While a pause lasts a wrong code is
// refused and not counted, and the right one still pairs, so wrong codes sent as each
// pause ends cannot keep the user out either (audit #40). Settings says how many wrong
// codes were tried.
func TestWrongPairingCodesDoNotCloseTheWindow(t *testing.T) {
	_, s, p := started(t)
	var skew atomic.Int64
	s.now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	defer func() { s.now = time.Now }()
	try := func(code string) (*http.Response, map[string]any) {
		return p.do("POST", "/api/pair", map[string]string{"code": code, "name": "Mine"}, nil)
	}
	ps, err := s.StartPairing()
	if err != nil {
		t.Fatal(err)
	}
	first := ps.Code
	last := 0
	for i := range pairTries {
		if resp, _ := try("AAAA-BBBB-CCCC-DDDD-EEEE"); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("wrong code %d: %d", i+1, resp.StatusCode)
		}
		resp, out := try("ZZZZ-YYYY-XXXX-WWWW-VVVV")
		wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		if resp.StatusCode != http.StatusTooManyRequests || wait < 1 || out["error"] == nil {
			t.Fatalf("a try during the pause after wrong code %d: %d %v, wait %q", i+1, resp.StatusCode, out, resp.Header.Get("Retry-After"))
		}
		if wait <= last && wait < int(pairPauseMax/time.Second) {
			t.Errorf("the pause after wrong code %d is %ds, after the one before %ds", i+1, wait, last)
		}
		last = wait
		skew.Add(int64(time.Duration(wait) * time.Second))
	}
	st := s.Status()
	if st.Pairing == nil {
		t.Fatalf("%d wrong codes closed the window", pairTries)
	}
	if st.Pairing.Code == first || st.Pairing.Wrong != pairTries {
		t.Errorf("after %d wrong codes: code %s (was %s), wrong %d", pairTries, st.Pairing.Code, first, st.Pairing.Wrong)
	}
	// The first code took its five: even the right one no longer pairs.
	if resp, _ := try(first); resp.StatusCode != http.StatusForbidden {
		t.Errorf("the replaced code: %d", resp.StatusCode)
	}
	// The code shown pairs during the pause that wrong code began.
	if resp, out := try(st.Pairing.Code); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the new code during a pause: %d %v", resp.StatusCode, out)
	}
	if st := s.Status(); st.Pairing == nil || st.Pairing.Phone != "Mine" || st.Pairing.Wrong != pairTries+1 {
		t.Errorf("after the new code: %+v", st.Pairing)
	}
	// A new window starts with no wrong codes.
	s.CancelPairing()
	if ps, _ := s.StartPairing(); ps.Wrong != 0 {
		t.Errorf("a new window: %+v", ps)
	}
}

// GUI-052: only a phone paired with a code and the user's yes on this computer gets
// in, from the expected host, not over Funnel, and not with a page elsewhere's post.
func TestPhoneMustBePairedOnThisComputer(t *testing.T) {
	_, s, p := started(t)
	if resp, _ := p.do("GET", "/api/summary", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unpaired: %d", resp.StatusCode)
	}
	if resp, _ := p.do("GET", "/phone/", nil, nil); resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("the app's page: %d %v", resp.StatusCode, resp.Header)
	}
	req, _ := http.NewRequest("GET", p.base+"/phone/", nil)
	req.Host = "evil.example"
	if resp, err := p.client.Do(req); err != nil || resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("a rebound name: %v %v", resp.StatusCode, err)
	}
	req, _ = http.NewRequest("GET", p.base+"/phone/", nil)
	req.Host = "laptop.tail1234.ts.net"
	if resp, err := p.client.Do(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Errorf("the tailnet name: %v %v", resp.StatusCode, err)
	}
	if resp, _ := p.do("GET", "/phone/", nil, map[string]string{tsFunnel: "true"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("over Funnel: %d", resp.StatusCode)
	}

	// No window open: refused. Wrong codes are TestWrongPairingCodesDoNotCloseTheWindow's.
	if resp, _ := p.do("POST", "/api/pair", map[string]string{"code": "x"}, nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("no window: %d", resp.StatusCode)
	}
	// A post without the app's header, as a form elsewhere sends, is refused.
	ps, _ := s.StartPairing()
	req, _ = http.NewRequest("POST", p.base+"/api/pair", strings.NewReader(`{"code":"`+ps.Code+`"}`))
	req.Header.Set("Origin", "https://evil.example")
	if resp, err := p.client.Do(req); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site post: %v %v", resp.StatusCode, err)
	}
	// Refused on this computer: no device.
	_, out := p.do("POST", "/api/pair", map[string]string{"code": ps.Code}, nil)
	s.AnswerPairing(false)
	if _, out := p.do("GET", "/api/pair/"+out["id"].(string), nil, nil); out["answer"] != "refused" {
		t.Errorf("refused: %v", out)
	}
	if len(s.Status().Devices) != 0 {
		t.Fatal("a refused phone was paired")
	}

	p.login = "alice@example.com"
	pairPhone(t, s, p)
	if resp, out := p.do("GET", "/api/summary", nil, nil); resp.StatusCode != http.StatusOK || out["sessions"] == nil {
		t.Fatalf("paired: %d %v", resp.StatusCode, out)
	}
	if st := s.Status(); len(st.Devices) != 1 || st.Devices[0].Login != "alice@example.com" {
		t.Fatalf("devices: %+v", st.Devices)
	}
	// The key under another Tailscale login is refused, and so is the key with no login at
	// all: replayed straight to the port by something that got hold of it.
	p.login = "mallory@example.com"
	if resp, _ := p.do("GET", "/api/summary", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("another login: %d", resp.StatusCode)
	}
	p.login = ""
	if resp, _ := p.do("GET", "/api/summary", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no login header: %d", resp.StatusCode)
	}
	// A cookie is not a key: another page on the same host receives one.
	req, _ = http.NewRequest("GET", p.base+"/api/summary", nil)
	req.AddCookie(&http.Cookie{Name: "freeloop_device", Value: p.token})
	req.Header.Set(tsLogin, "alice@example.com")
	if resp, err := p.client.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the key as a cookie: %v %v", resp.StatusCode, err)
	}
	// A key goes stale after 90 days without use.
	s.now = func() time.Time { return time.Now().Add(91 * 24 * time.Hour) }
	p.login = "alice@example.com"
	if resp, _ := p.do("GET", "/api/summary", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a key unused for 91 days: %d", resp.StatusCode)
	}
	s.now = time.Now
	p.login = "alice@example.com"
	if err := s.RemoveDevice(s.Status().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if resp, _ := p.do("GET", "/api/summary", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a removed phone: %d", resp.StatusCode)
	}
}

// Issue 156: a phone that waits is told how long its code is good, for when it cannot reach the
// computer, and that the code ran out, which it took for the user's no.
func TestAWaitingPhoneHearsThatItsCodeRanOut(t *testing.T) {
	_, s, p := started(t)
	var skew atomic.Int64
	s.now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	defer func() { s.now = time.Now }()
	asks := func(after time.Duration) (id string, seconds float64) {
		ps, err := s.StartPairing()
		if err != nil {
			t.Fatal(err)
		}
		skew.Add(int64(after))
		_, out := p.do("POST", "/api/pair", map[string]string{"code": ps.Code}, nil)
		id, _ = out["id"].(string)
		seconds, _ = out["seconds"].(float64)
		return id, seconds
	}
	answer := func(id string) any {
		_, out := p.do("GET", "/api/pair/"+id, nil, nil)
		return out["answer"]
	}
	id, left := asks(2 * time.Minute)
	if want := (pairLife - 2*time.Minute).Seconds(); left > want || left < want-20 {
		t.Errorf("two minutes into the window the code is good for %v seconds, want %v", left, want)
	}
	skew.Add(int64(time.Duration(left)*time.Second - 20*time.Second))
	if got := answer(id); got != "waiting" {
		t.Errorf("shortly before the end: %v", got)
	}
	skew.Add(int64(time.Minute))
	// Settings looks at the window every few seconds, before the phone asks again.
	if st := s.Status(); st.Pairing != nil {
		t.Errorf("Settings still shows the window: %+v", st.Pairing)
	}
	if got := answer(id); got != "expired" {
		t.Errorf("once the code ran out: %v", got)
	}
	if err := s.AnswerPairing(true); err == nil {
		t.Error("a phone was allowed after its code ran out")
	}
	// Closed or answered on the computer, it was no.
	id, _ = asks(0)
	s.CancelPairing()
	if got := answer(id); got != "refused" {
		t.Errorf("closed on the computer: %v", got)
	}
}

func waitEvent(t *testing.T, ch <-chan event.Event, ok func(event.Event) bool) event.Event {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ok(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("timed out")
		}
	}
}

// GUI-052: from the phone a plain request is allowed once and never always, the
// session is followed live and sent a message, and the transcript says each came
// from the phone.
func TestPhoneApprovesOnceAndPrompts(t *testing.T) {
	e, s, p := started(t)
	pairPhone(t, s, p)
	ctx := context.Background()
	ch, cancel := e.Subscribe()
	defer cancel()
	ses, err := e.StartDemo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, ch, func(ev event.Event) bool { return ev.SID == ses.ID && ev.Type == event.PermissionRequested })
	var req permission.Request
	json.Unmarshal(ev.Data, &req)

	// The stream sends the session from its start.
	sreq, _ := http.NewRequest("GET", p.base+"/api/sessions/"+ses.ID+"/stream?after=0", nil)
	p.authorize(sreq)
	sresp, err := p.client.Do(sreq)
	if err != nil || sresp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %v %v", sresp.StatusCode, err)
	}
	defer sresp.Body.Close()
	lines := bufio.NewScanner(sresp.Body)
	sawRequest := false
	for !sawRequest && lines.Scan() {
		sawRequest = strings.HasPrefix(lines.Text(), "data:") && strings.Contains(lines.Text(), `"permission_requested"`)
	}
	if !sawRequest {
		t.Fatal("the stream did not send the waiting request")
	}

	_, sum := p.do("GET", "/api/summary", nil, nil)
	if att, _ := sum["attention"].([]any); len(att) == 0 {
		t.Fatalf("the summary does not list the waiting request: %v", sum)
	}
	always := ""
	for _, o := range req.Options {
		if o.Kind == "allow_always" {
			always = o.ID
		}
	}
	if always != "" {
		if resp, _ := p.do("POST", "/api/decide", map[string]string{"requestId": req.ID, "optionId": always}, nil); resp.StatusCode != http.StatusForbidden {
			t.Errorf("allow always from the phone: %d", resp.StatusCode)
		}
	}
	if resp, out := p.do("POST", "/api/decide", map[string]string{"requestId": req.ID, "optionId": "allow_once"}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("allow once: %d %v", resp.StatusCode, out)
	}
	ev = waitEvent(t, ch, func(ev event.Event) bool { return ev.SID == ses.ID && ev.Type == event.PermissionDecided })
	var d permission.Decision
	json.Unmarshal(ev.Data, &d)
	if d.Via != "phone:Test phone" || d.Actor != permission.ActorUser || d.Outcome != permission.Allowed {
		t.Errorf("decision: %+v", d)
	}
	// Answer the rest on the computer, then message the session from the phone.
	for {
		ev := waitEvent(t, ch, func(ev event.Event) bool {
			return ev.SID == ses.ID && (ev.Type == event.PermissionRequested || ev.Type == event.TurnEnded)
		})
		if ev.Type == event.TurnEnded {
			break
		}
		json.Unmarshal(ev.Data, &req)
		e.Decide(engine.DecideRequest{RequestID: req.ID, OptionID: "allow_once"})
	}
	if resp, out := p.do("POST", "/api/sessions/"+ses.ID+"/prompt", map[string]string{"text": "thanks, from the gym"}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("prompt: %d %v", resp.StatusCode, out)
	}
	ev = waitEvent(t, ch, func(ev event.Event) bool {
		return ev.SID == ses.ID && ev.Type == event.UserMessageChunk && strings.Contains(string(ev.Data), "from the gym")
	})
	if !strings.Contains(string(ev.Data), `"via":"phone:Test phone"`) {
		t.Errorf("the message does not say it came from the phone: %s", ev.Data)
	}
}

// Off when turned off, and in local-only mode, which would otherwise let
// transcripts leave this computer.
func TestPhoneServerFollowsTheSettings(t *testing.T) {
	e, s, p := started(t)
	cfg := e.Config()
	cfg.Network.LocalOnly = true
	if _, err := e.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	st := e.RemoteState()
	if st.On || st.Why != "local-only" {
		t.Fatalf("local-only: %+v", st)
	}
	s.apply(st)
	if _, err := p.client.Get(p.base + "/phone/"); err == nil {
		t.Error("still listening in local-only mode")
	}
}

// A phone signed out from the computer loses the streams it has open at once, not at the
// next reconnect.
func TestARemovedPhonesStreamEnds(t *testing.T) {
	_, s, p := started(t)
	pairPhone(t, s, p)
	req, _ := http.NewRequest("GET", p.base+"/api/stream", nil)
	p.authorize(req)
	resp, err := p.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %v %v", resp.StatusCode, err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "data:") {
			break
		}
	}
	if err := s.RemoveDevice(s.Status().Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		for lines.Scan() {
		}
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the removed phone's stream stayed open")
	}
}

// GUI-052 (issue 026): the manifest, the icons and the worker come with their own
// content types, the worker's scope is /phone/, and the policy lets it run.
func TestPhoneAppInstallFilesAreServed(t *testing.T) {
	_, _, p := started(t)
	for path, want := range map[string]string{
		"/phone/manifest.webmanifest": "application/manifest+json",
		"/phone/icon-192.png":         "image/png",
		"/phone/icon-512.png":         "image/png",
		"/phone/apple-touch-icon.png": "image/png",
		"/phone/sw.js":                "text/javascript",
	} {
		resp, _ := p.do("GET", path, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d", path, resp.StatusCode)
			continue
		}
		if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, want) {
			t.Errorf("%s: content type %q, want %q", path, got, want)
		}
	}
	resp, _ := p.do("GET", "/phone/sw.js", nil, nil)
	if got := resp.Header.Get("Service-Worker-Allowed"); got != "/phone/" {
		t.Errorf("worker scope header %q", got)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "worker-src 'self'") || !strings.Contains(csp, "manifest-src 'self'") {
		t.Errorf("policy does not allow the worker and manifest: %s", csp)
	}
}

// The phone keeps the app's built files, whose names change with their content; the page
// that names them, and a file that is gone, are asked for each time.
func TestThePhoneKeepsTheAppsFiles(t *testing.T) {
	_, _, p := started(t)
	for path, kept := range map[string]bool{"/phone/assets/index-1a2b.js": true, "/phone/": false, "/phone/assets/index-old.js": false} {
		resp, _ := p.do("GET", path, nil, nil)
		if got := resp.Header.Get("Cache-Control"); strings.Contains(got, "immutable") != kept {
			t.Errorf("%s (%d): Cache-Control %q", path, resp.StatusCode, got)
		}
	}
}

// 076: a phone is paired only once it took its key. One allowed that never came for it,
// as when it lost its connection, leaves nothing when the window closes, and the answer
// is not given once the window's time is up.
func TestAPhoneIsPairedOnlyOnceItTookItsKey(t *testing.T) {
	_, s, p := started(t)
	ps, err := s.StartPairing()
	if err != nil {
		t.Fatal(err)
	}
	_, out := p.do("POST", "/api/pair", map[string]string{"code": ps.Code, "name": "Lost phone"}, nil)
	id, _ := out["id"].(string)
	if err := s.AnswerPairing(true); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Status().Devices); n != 0 {
		t.Errorf("a phone that has not taken its key is listed: %d", n)
	}
	if d, _ := config.LoadDevices(s.dataDir); len(d) != 0 {
		t.Errorf("a phone that has not taken its key is saved: %+v", d)
	}
	// The window's time runs out before the phone asks again.
	s.now = func() time.Time { return time.Now().Add(pairLife + time.Minute) }
	if _, out := p.do("GET", "/api/pair/"+id, nil, nil); out["answer"] != "expired" || out["token"] != nil {
		t.Errorf("after the window closed: %v", out)
	}
	s.now = time.Now
	if d, _ := config.LoadDevices(s.dataDir); len(d) != 0 || len(s.Status().Devices) != 0 {
		t.Errorf("an uncollected phone was kept: %+v", d)
	}
	// Taken in time, it is paired.
	pairPhone(t, s, p)
	if d, _ := config.LoadDevices(s.dataDir); len(d) != 1 || len(s.Status().Devices) != 1 {
		t.Errorf("devices after pairing: %+v", d)
	}
}
