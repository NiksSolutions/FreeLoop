package archtest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What handling a vendor's consumer sign-in would take: its sign-in or web addresses,
// the shape of its sign-in tokens, or the place its agent keeps the login. A remote
// MCP server's own OAuth (MCP-006) names none of them.
var signInMarkers = []struct {
	what string
	re   *regexp.Regexp
}{
	{"a vendor's sign-in or web address", regexp.MustCompile(`(?i)(claude\.ai|claude\.com|anthropic\.com)/[^"'\s]*oauth|claude\.ai/api/|auth\.openai\.com|chatgpt\.com/backend-api|accounts\.google\.com/o/oauth2|oauth2\.googleapis\.com|apps\.googleusercontent\.com|github\.com/login/(oauth|device)|copilot_internal|api\.githubcopilot\.com/(chat|models|responses)`)},
	{"a vendor's sign-in token", regexp.MustCompile(`sk-ant-o[ar]t|\bgh[ou]_|\bya29\.`)},
	{"where an agent keeps its login", regexp.MustCompile(`\.credentials\.json|Claude Code-credentials|oauth_creds\.json|"auth\.json"|hosts\.yml`)},
}

// The files that name where an agent keeps its login, and why.
var loginPlacesNamed = map[string]string{
	"internal/permission/policy.go": "it lists them among the paths nothing may read, in any mode (SEC-013)",
}

// The file that lists the hosts an agent's own program reaches from its sandbox's container
// (ENV-012), and the name of one it signs in at. The app sends nothing there, so the name
// alone may stand there, and no address on it.
const (
	agentHostsNamed = "internal/config/presets.go"
	agentSignInHost = `"auth.openai.com"`
)

// signInHandling returns the lines of one source file that look like handling a
// vendor's sign-in; rel is its slash-separated path from the repository root.
func signInHandling(rel string, src []byte) []string {
	var out []string
	for i, line := range strings.Split(string(src), "\n") {
		if rel == agentHostsNamed {
			line = strings.ReplaceAll(line, agentSignInHost, "")
		}
		for _, m := range signInMarkers {
			if !m.re.MatchString(line) {
				continue
			}
			if _, ok := loginPlacesNamed[rel]; ok && m.what == "where an agent keeps its login" {
				continue
			}
			out = append(out, fmt.Sprintf("%s:%d: %s: %s", rel, i+1, m.what, strings.TrimSpace(line)))
		}
	}
	return out
}

// HRN-008: the code search for vendor sign-in handling. The app's Go and the window's
// TypeScript name no vendor's sign-in address, sign-in token or stored login, except
// to refuse reading the login.
func TestNoVendorSignInHandling(t *testing.T) {
	var checked int
	for _, top := range []string{"internal", "cmd", "frontend/src", "frontend/phone"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			name := d.Name()
			source := strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".ts") || strings.HasSuffix(name, ".tsx")
			if d.IsDir() || !source || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".test.ts") {
				return nil
			}
			checked++
			rel, _ := filepath.Rel(root, path)
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, v := range signInHandling(filepath.ToSlash(rel), src) {
				t.Error(v)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked == 0 {
		t.Fatal("no source files checked; is root wrong?")
	}
	for rel := range loginPlacesNamed {
		if len(signInHandling("elsewhere/"+rel, []byte(readRepo(t, rel)))) == 0 {
			t.Errorf("%s no longer names a login; drop it from loginPlacesNamed", rel)
		}
	}
}

func TestSignInHandlingIsDetected(t *testing.T) {
	for _, line := range []string{
		`const tokenURL = "https://console.anthropic.com/v1/oauth/token"`,
		`authorize := "https://claude.ai/oauth/authorize?code=true"`,
		`req.Header.Set("Cookie", c); get("https://claude.ai/api/organizations")`,
		`"https://auth.openai.com/oauth/token"`,
		`"https://chatgpt.com/backend-api/codex/responses"`,
		`"https://accounts.google.com/o/oauth2/v2/auth"`,
		`"https://github.com/login/device/code"`,
		`"https://api.github.com/copilot_internal/v2/token"`,
		`strings.HasPrefix(tok, "sk-ant-oat01-")`,
		`if strings.HasPrefix(v, "gho_") {`,
		`filepath.Join(home, ".claude", ".credentials.json")`,
		`secrets.Ref{Service: "Claude Code-credentials"}`,
		`filepath.Join(home, ".gemini", "oauth_creds.json")`,
	} {
		if len(signInHandling("internal/engine/x.go", []byte(line))) != 1 {
			t.Errorf("not found: %s", line)
		}
	}
	hosts := []byte(`Hosts: []string{"api.openai.com", ` + agentSignInHost + `},`)
	if len(signInHandling("internal/engine/x.go", hosts)) != 1 || len(signInHandling(agentHostsNamed, hosts)) != 0 ||
		len(signInHandling(agentHostsNamed, []byte(`"https://auth.openai.com/oauth/token"`))) != 1 {
		t.Error("a host an agent signs in at may stand only among those its sandbox reaches")
	}
	for _, line := range []string{
		`{urls: []string{"https://claude.ai/apple-touch-icon.png"}}`,
		`url: "https://api.githubcopilot.com/mcp/",`,
		`Endpoint: oauth2.Endpoint{AuthURL: r.AuthURL, TokenURL: r.TokenURL}`,
		`filepath.Join(home, ".claude", "settings.json")`,
	} {
		if v := signInHandling("internal/engine/x.go", []byte(line)); len(v) != 0 {
			t.Errorf("flagged: %v", v)
		}
	}
	if v := signInHandling("internal/permission/policy.go", []byte(`filepath.Join(home, ".claude", ".credentials.json"),`)); len(v) != 0 {
		t.Errorf("the refusal flagged: %v", v)
	}
	if v := signInHandling("internal/permission/policy.go", []byte(`"https://claude.ai/oauth/authorize"`)); len(v) != 1 {
		t.Errorf("an address in the refusal's file is not flagged: %v", v)
	}
}
