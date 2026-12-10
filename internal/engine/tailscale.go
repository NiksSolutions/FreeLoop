package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// Tailscale help for sessions from the phone (GUI-052): the app reads, never
// changes, the user's Tailscale setup, and shows the command that makes the phone
// server reachable on their tailnet.

// tailscalePaths are where Tailscale's command is when a desktop app's PATH does not
// have it: the Mac app's own, Windows', and the usual Linux ones.
var tailscalePaths = []string{
	"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
	"/usr/local/bin/tailscale",
	"/opt/homebrew/bin/tailscale",
	"/usr/bin/tailscale",
	`C:\Program Files\Tailscale\tailscale.exe`,
}

// TailscaleInfo is what the phone settings show about Tailscale.
type TailscaleInfo struct {
	Found bool   `json:"found"`
	Path  string `json:"path"`
	// Running says the computer is connected to its tailnet.
	Running bool `json:"running"`
	// Name is this computer's name on the tailnet, as the phone reaches it.
	Name string `json:"name"`
	// HTTPS says the tailnet has HTTPS certificates turned on.
	HTTPS bool `json:"https"`
	// Serving says the tailnet's port reaches this app's phone server, so a paired
	// phone's address answers.
	Serving bool `json:"serving"`
	// ServedElse is what the tailnet's port serves when that is something else, which
	// the command would replace.
	ServedElse string `json:"servedElse,omitempty"`
	Command    string `json:"command"`
	Undo       string `json:"undo"`
	Error      string `json:"error,omitempty"`
}

// PhoneHTTPSPort is the tailnet port the command serves the phone server on: not
// 443, which the user may already serve something on.
const PhoneHTTPSPort = 8443

// Tailscale looks at this computer's Tailscale, reading only.
func (e *Engine) Tailscale(ctx context.Context) TailscaleInfo {
	env, err := e.localEnv(e.home, nil)
	if err != nil {
		return TailscaleInfo{Error: err.Error()}
	}
	program := locateProgram(ctx, env, "tailscale")
	for _, p := range tailscalePaths {
		if program != "" {
			break
		}
		if environment.IsFile(p) {
			program = p
		}
	}
	if program == "" {
		return TailscaleInfo{}
	}
	return tailscaleAt(ctx, env, program, e.Config().Remote.RemotePort())
}

// tailscaleAt asks the tailscale command at program about this computer. Only its
// standard output is its answer: what it writes on standard error, such as Homebrew's
// command warning that its version is not the Mac app's, is not JSON.
func tailscaleAt(ctx context.Context, env environment.Environment, program string, port int) TailscaleInfo {
	info := TailscaleInfo{Found: true, Path: program}
	quoted := program
	if strings.ContainsAny(quoted, " \\") {
		quoted = `"` + quoted + `"`
	}
	info.Command = fmt.Sprintf("%s serve --bg --https=%d http://127.0.0.1:%d", quoted, PhoneHTTPSPort, port)
	info.Undo = fmt.Sprintf("%s serve --https=%d off", quoted, PhoneHTTPSPort)
	run := func(args ...string) (string, bool) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res, err := env.Exec(ctx, environment.ExecSpec{Argv: append([]string{program}, args...), MaxOutput: 1 << 20, SeparateStderr: true})
		if err != nil || res.ExitCode != 0 {
			return "", false
		}
		return res.Output, true
	}
	out, ok := run("status", "--json")
	if !ok {
		info.Error = "tailscale status did not answer; is Tailscale running?"
		return info
	}
	var st struct {
		BackendState string
		CertDomains  []string
		Self         struct {
			DNSName string
		}
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		info.Error = err.Error()
		return info
	}
	info.Running = st.BackendState == "Running"
	info.Name = strings.TrimSuffix(st.Self.DNSName, ".")
	info.HTTPS = len(st.CertDomains) > 0
	if out, ok := run("serve", "status", "--json"); ok {
		info.Serving, info.ServedElse = servedOn(out, PhoneHTTPSPort, port)
	}
	return info
}

// servedOn reads tailscale serve status --json for what the tailnet's httpsPort serves:
// whether that is the server on this computer's port, and else what it is, "" for
// nothing. The port's number somewhere in the answer says neither: another server's
// address may end in it, and what is served there may be another program's.
func servedOn(status string, httpsPort, port int) (ours bool, other string) {
	var st struct {
		TCP map[string]struct {
			TCPForward string
		}
		Web map[string]struct {
			Handlers map[string]struct {
				Proxy, Path, Text string
			}
		}
	}
	if json.Unmarshal([]byte(status), &st) != nil {
		return false, ""
	}
	suffix := ":" + strconv.Itoa(httpsPort)
	for _, host := range slices.Sorted(maps.Keys(st.Web)) {
		if !strings.HasSuffix(host, suffix) {
			continue
		}
		handlers := st.Web[host].Handlers
		for _, mount := range slices.Sorted(maps.Keys(handlers)) {
			h := handlers[mount]
			if mount == "/" && loopbackAt(h.Proxy, port) {
				return true, ""
			}
			what := cmp.Or(h.Proxy, h.Path)
			if what == "" && h.Text != "" {
				what = "a text"
			}
			if other == "" || mount == "/" {
				other = what
			}
		}
	}
	if other == "" {
		if fwd := st.TCP[strconv.Itoa(httpsPort)].TCPForward; fwd != "" {
			other = "tcp://" + fwd
		}
	}
	return false, other
}

// loopbackAt reports a proxy target that is this computer's own port.
func loopbackAt(target string, port int) bool {
	u, err := url.Parse(target)
	if err != nil || u.Port() != strconv.Itoa(port) {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}
