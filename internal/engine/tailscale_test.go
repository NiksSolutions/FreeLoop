package engine

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// GUI-052: a warning tailscale writes beside its answer, as Homebrew's command does when
// its version is not the Mac app's, does not make a running tailnet look disconnected.
func TestTailscaleWarningIsNotItsAnswer(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("a shell script stands in for tailscale")
	}
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	bin := environment.Canonical(t.TempDir())
	fake := filepath.Join(bin, "tailscale")
	script := `#!/bin/sh
echo 'Warning: client version "1.104.7-a" != tailscaled server version "1.104.7-b"' >&2
case "$1" in
status) echo '{"BackendState":"Running","CertDomains":["mac.tail1.ts.net"],"Self":{"DNSName":"mac.tail1.ts.net."}}' ;;
serve) echo '{"TCP":{"8443":{"HTTPS":true}},"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:34217"}}}}}' ;;
esac
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env, err := e.localEnv(e.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := tailscaleAt(ctx, env, fake, 34217)
	if !info.Running || info.Name != "mac.tail1.ts.net" || !info.HTTPS || !info.Serving || info.Error != "" {
		t.Errorf("info = %+v", info)
	}
}

// GUI-052: the tailnet's port counts as serving the phone only when it reaches this
// app's phone server. Found on 2026-12-09: the port's number anywhere in tailscale's
// answer counted, so another program served there, or another server whose address ends
// in the number, read as the phone being served, and the page never said that nothing
// was.
func TestServedOnTheTailnetMeansThisApp(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, status string
		ours         bool
		other        string
	}{
		{"this app", `{"TCP":{"8443":{"HTTPS":true}},"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:34217"}}}}}`, true, ""},
		{"this app as localhost", `{"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://localhost:34217"}}}}}`, true, ""},
		{"nothing", `{}`, false, ""},
		{"another program on the port", `{"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:3000"}}}}}`, false, "http://127.0.0.1:3000"},
		{"this app on another port only", `{"Web":{"mac.tail1.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:34217"}}}}}`, false, ""},
		{"a target that ends in the port's number", `{"Web":{"mac.tail1.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8443"}}}}}`, false, ""},
		{"another computer's port", `{"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://192.168.1.5:34217"}}}}}`, false, "http://192.168.1.5:34217"},
		{"this app under a path only", `{"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/app":{"Proxy":"http://127.0.0.1:34217"}}}}}`, false, "http://127.0.0.1:34217"},
		{"a folder", `{"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Path":"/srv/site"}}}}}`, false, "/srv/site"},
		{"a forwarded TCP port", `{"TCP":{"8443":{"TCPForward":"127.0.0.1:5432"}}}`, false, "tcp://127.0.0.1:5432"},
		{"not JSON", `No serve config`, false, ""},
	} {
		if ours, other := servedOn(c.status, PhoneHTTPSPort, 34217); ours != c.ours || other != c.other {
			t.Errorf("%s: served = %v, %q; want %v, %q", c.name, ours, other, c.ours, c.other)
		}
	}
}
