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
