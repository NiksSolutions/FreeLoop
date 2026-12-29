package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
)

// refPackage is what the stand-in npx starts, the reference agent, and refPreset a preset
// that starts it so.
const (
	refPackage = "@ref/agent@1.0.0"
	refPreset  = "args: [-y, \"" + refPackage + "\"]"
)

// npxIn gives d's containers an npm and an npx that keep a package as npm's do: npx
// installs the one of --package into the _npx folder of its cache, whose lockfile comes
// last, and takes a folder that is there without one for installed, and fails to start
// what is not in it. The file fails, in the container's home folder, is what npm says as a
// download fails, slow has one take longer than any test, and global says the package is
// installed for all. It returns what npx was called with, each call after the folder it ran
// in.
func npxIn(t *testing.T, d standIn) (calls func() []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{
		"npm": `case "$*" in
"config get cache") echo "$HOME/.npm" ;;
"ls -g --depth=0 ` + refPackage + `") [ -f "$HOME/global" ] ;;
*) exit 1 ;;
esac`,
		"npx": `echo "$PWD: $*" >> "$HOME/npx.calls"
cache=$HOME/.npm pkg=
for a do case "$a" in --cache=*) cache=${a#*=} ;; --package=*) pkg=${a#*=} ;; esac; done
at=$cache/_npx/` + npxFolder(refPackage) + `/node_modules
if [ -n "$pkg" ]; then
	[ ! -f "$HOME/fails" ] || { cat "$HOME/fails" >&2; exit 1; }
	mkdir -p "$at" "$cache/_cacache/of-$pkg"
	[ ! -f "$HOME/slow" ] || exec sleep 60
	touch "$at/.package-lock.json"
	exit
fi
[ -f "$at/.package-lock.json" ] || [ -f "$HOME/global" ] || { echo "sh: 1: agent: Permission denied" >&2; exit 126; }
[ "$3" != login ] || { echo "signing in from $PWD"; exit; }
exec '` + exe + `'`,
	} {
		if err := os.WriteFile(d.path("bin", name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return func() []string {
		b, _ := os.ReadFile(d.path("home", "npx.calls"))
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

// notices are the notices of a session's transcript that hold text.
func notices(t *testing.T, e *Engine, sid, text string) (out []string) {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		var d event.NoticeData
		if ev.Type == event.Notice && json.Unmarshal(ev.Data, &d) == nil && strings.Contains(d.Message, text) {
			out = append(out, d.Message)
		}
	}
	return out
}

// ENV-006, HRN-022: an agent npx starts is downloaded into a new container before it is
// started, so a slow download has a time of its own (it was cut off with the start, after
// two minutes). The session says so, and a later start in the container downloads nothing.
func TestAnAgentIsDownloadedBeforeItStarts(t *testing.T) {
	docker := dockerHere(t)
	npx := npxIn(t, docker)
	ctx := context.Background()
	e, sid := boxSession(t, "command: npx\n"+refPreset, "")
	ch, cancel := e.Subscribe()
	defer cancel()
	for i, message := range []string{"hello", "again"} {
		if _, err := e.Prompt(ctx, sid, message); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, e, ch, sid)
		if n := len(npx()); n != 2+i {
			t.Fatalf("npx ran %d times by message %d:\n%s", n, i+1, strings.Join(npx(), "\n"))
		}
		if err := e.RestartAgent(ctx, sid); err != nil {
			t.Fatal(err)
		}
		until(t, "the agent to stop", func() bool { return e.live(sid) == nil })
	}
	for i, want := range []string{" --package=" + refPackage + " -c true", ": -y " + refPackage, ": -y " + refPackage} {
		if !strings.HasSuffix(npx()[i], want) {
			t.Errorf("npx's call %d is %q, not …%s", i+1, npx()[i], want)
		}
	}
	// A repository's node_modules or .npmrc would choose what npx runs, with the
	// environment's secrets and the login in the container.
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range npx() {
		if strings.HasPrefix(call, ses.WorkRoot()) {
			t.Errorf("npx ran in the project: %s", call)
		}
	}
	if said := notices(t, e, sid, "Downloading"); len(said) != 1 || !strings.Contains(said[0], "Downloading Reference agent into this session's container") {
		t.Errorf("the session said of the download: %q", said)
	}
	// npm's downloads are kept where it looks for them, for another package's sake.
	if _, err := os.Stat(docker.path("home", ".npm", "_cacache", "of-@ref")); err != nil {
		t.Error(err)
	}
}

// An image made with the agent installed in it needs no download: npx takes that one.
func TestAnAgentOfTheImageIsNotDownloaded(t *testing.T) {
	docker := dockerHere(t)
	npx := npxIn(t, docker)
	e, sid := boxSession(t, "command: npx\n"+refPreset, "")
	ch, cancel := e.Subscribe()
	defer cancel()
	os.WriteFile(docker.path("home", "global"), nil, 0o644)
	if _, err := e.Prompt(context.Background(), sid, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, sid)
	if calls := npx(); len(calls) != 1 || !strings.HasSuffix(calls[0], ": -y "+refPackage) {
		t.Errorf("npx was called with\n%s", strings.Join(calls, "\n"))
	}
	if said := notices(t, e, sid, "Downloading"); len(said) != 0 {
		t.Errorf("a download was announced: %q", said)
	}
}

// A download that is stopped in the middle leaves nothing npx would take for the agent, and
// half an agent from before is put aside: a second message started one, and failed for good
// (found 2026-12-29 with Codex).
func TestAnAgentIsNeverHalfDownloaded(t *testing.T) {
	docker := dockerHere(t)
	npxIn(t, docker)
	ctx := context.Background()
	whole := downloadTime
	defer func() { downloadTime = whole }()
	downloadTime = 100 * time.Millisecond

	e, sid := boxSession(t, "command: npx\n"+refPreset, "")
	ch, cancel := e.Subscribe()
	defer cancel()
	slow, kept := docker.path("home", "slow"), docker.path("home", ".npm", "_npx", npxFolder(refPackage))
	os.WriteFile(slow, nil, 0o644)
	if _, err := e.Prompt(ctx, sid, "hello"); err == nil {
		t.Fatal("an agent started that was not downloaded")
	}
	if d := lastError(t, e, sid); !strings.Contains(d.Message, "was not downloaded") || !strings.Contains(d.Message, "send the message again") {
		t.Errorf("the session says %q", d.Message)
	}
	if _, err := os.Stat(kept); err == nil {
		t.Error("npx finds half an agent")
	}

	// As a start that was cut off in 1.2.1 left it.
	os.MkdirAll(filepath.Join(kept, "node_modules", "half"), 0o755)
	os.Remove(slow)
	downloadTime = whole
	if _, err := e.Prompt(ctx, sid, "again"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, sid)
	if _, err := os.Stat(filepath.Join(kept, "node_modules", "half")); err == nil {
		t.Error("the half agent is still there")
	}
	if aside, _ := filepath.Glob(docker.path("home", ".npm", "freeloop.*", "half", "node_modules", "half")); len(aside) != 1 {
		t.Errorf("the half agent was put aside as %q", aside)
	}
}

// A download that fails says why in npm's own words, and one in an image without Node.js
// says what the image lacks. Neither starts the agent.
func TestAnAgentThatCannotBeDownloadedSaysWhy(t *testing.T) {
	docker := dockerHere(t)
	npx := npxIn(t, docker)
	ctx := context.Background()
	e, sid := boxSession(t, "command: npx\n"+refPreset, "")
	os.WriteFile(docker.path("home", "fails"), []byte("npm error code ENOTFOUND\nnpm error errno ENOTFOUND\nnpm error network request to https://registry.npmjs.org/@ref%2fagent failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org\nnpm error network This is a problem related to network connectivity.\n"), 0o644)
	if _, err := e.Prompt(ctx, sid, "hello"); err == nil {
		t.Fatal("an agent started that was not downloaded")
	}
	if d := lastError(t, e, sid); d.Message != "Reference agent could not be downloaded into the session's container: network request to https://registry.npmjs.org/@ref%2fagent failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org" {
		t.Errorf("the session says %q", d.Message)
	}
	if n := len(npx()); n != 1 {
		t.Errorf("npx ran %d times", n)
	}

	for _, tool := range []string{"sh", "ls", "mktemp"} {
		at, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		os.Symlink(at, docker.path("bin", tool))
	}
	os.Remove(docker.path("bin", "npx"))
	os.WriteFile(docker.path("bare"), nil, 0o644)
	if _, err := e.Prompt(ctx, sid, "again"); err == nil {
		t.Fatal("an agent started without Node.js")
	}
	if d := lastError(t, e, sid); !strings.Contains(d.Message, "runs on Node.js, which the image of this session's container does not have") {
		t.Errorf("the session says %q", d.Message)
	}
	if said := notices(t, e, sid, "Downloading"); len(said) != 1 {
		t.Errorf("a download was announced that did not begin: %q", said)
	}
}

func TestWhatNpmSays(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]string{
		"npm warn exec The following package was not found\nnpm error code ETARGET\nnpm error notarget No matching version found for semver@99.0.0.\nnpm error notarget In most cases\n": "notarget No matching version found for semver@99.0.0.",
		"npm ERR! code ENOSPC\nnpm ERR! syscall write\nnpm ERR! errno -28\nnpm ERR! nospc ENOSPC: no space left on device, write\n":                                                      "nospc ENOSPC: no space left on device, write",
		"mkdir: cannot create directory: Read-only file system\n\n":                                                                                                                      "mkdir: cannot create directory: Read-only file system",
		"": "npm does not say why", // it was ended, as by a Docker that stopped
	} {
		if got := npmSays(out); got != want {
			t.Errorf("npmSays(%q) = %q, want %q", out, got, want)
		}
	}
}

// HRN-022: what signs an agent in is downloaded in its terminal, where the user sees it, in
// the same way, and starts outside the project.
func TestSigningInDownloadsInTheTerminal(t *testing.T) {
	docker := dockerHere(t)
	npx := npxIn(t, docker)
	ctx := context.Background()
	e, sid := boxSession(t, "command: npx\n"+refPreset+"\nsignIn: [npx, -y, \""+refPackage+"\", login]", "session")
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	for i, downloads := range []bool{true, false} {
		out, cancel := e.SubscribeTerminals()
		info, err := e.SignInAgent(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := screenFor(t, out, info.ID, "")
		cancel()
		if strings.Contains(got, "Downloading "+refPackage) != downloads || !strings.Contains(got, "signing in from ") {
			t.Errorf("sign-in %d shows:\n%s", i+1, got)
		}
	}
	for _, call := range npx() {
		if strings.HasPrefix(call, ses.WorkRoot()) {
			t.Errorf("npx ran in the project: %s", call)
		}
	}

	// One that fails is over: npx on its own would download it in place.
	os.Rename(docker.path("home", ".npm"), docker.path("home", "npm-before"))
	os.WriteFile(docker.path("home", "fails"), []byte("npm error code ENOTFOUND\nnpm error network request failed\n"), 0o644)
	before := len(npx())
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.SignInAgent(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := screenFor(t, out, info.ID, ""); !strings.Contains(got, "npm error network request failed") || len(npx()) != before+1 {
		t.Errorf("a failed download, with %d calls of npx, shows:\n%s", len(npx())-before, got)
	}
}

func TestNpxPackage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"npx", "-y", "@agentclientprotocol/codex-acp@2.5.0"}, "@agentclientprotocol/codex-acp@2.5.0"},
		{[]string{"npx", "--yes", "opencode-ai@1.19.5", "acp"}, "opencode-ai@1.19.5"},
		{[]string{"npx", "some-agent"}, "some-agent"},
		{[]string{"npx", "-y", "--package=a", "b"}, ""},
		{[]string{"npx", "-y", "./agent"}, ""},
		{[]string{"npx", "-y", "github:someone/agent"}, ""},
		{[]string{"npx", "-y", "agent@$(id)"}, ""},
		{[]string{"npx"}, ""},
		{[]string{"goose", "acp"}, ""},
		{nil, ""},
	} {
		if got := npxPackage(c.argv); got != c.want {
			t.Errorf("npxPackage(%q) = %q, want %q", c.argv, got, c.want)
		}
	}
	// As npx 11 names it, seen 2026-12-29.
	if got := npxFolder("semver@7.6.3"); got != "efc2fc194987058d" {
		t.Errorf("npxFolder = %s", got)
	}
}
