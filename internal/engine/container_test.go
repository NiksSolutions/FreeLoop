package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// standIn is a docker whose containers are this computer: what runs in one runs here,
// with a home folder and programs of its own first on the PATH. It keeps the state of one
// container and its labels. The file bare leaves its containers their own programs alone.
type standIn struct{ dir string }

// standInGuard is what a stand-in answers for what looks after its container
// (environment.DockerOptions.Keep), which has nothing to tell and is not among its calls. It
// goes by the container's state in the current folder.
const standInGuard = `case "$*" in
info*) echo 'linux []'; exit ;;
"image inspect"*) echo sha256:0; exit ;;
"rm -f -v "*-guard|ps*|volume*) exit ;;
wait*) while [ "$(cat state 2>/dev/null)" = running ]; do sleep 0.05; done; exit ;;
*watch.py*)
	read -r given
	echo '["ready"]' >&2
	echo "$given" | sed 's/.*"at":"\([^"]*\)".*/["there","\1\/inside"]/' >&2
	while read -r ask; do echo "$ask" | sed 's/,"names"//' >&2; done
	exit ;;
*mount.py*) echo '{}'; exit ;;
*"probe: made"*) printf 'CapEff: 0\nNoNewPrivs: 1\nproject: seen\nproject: written\nprobe: made\n'; exit ;;
esac
`

// dockerHere puts a standIn first on the PATH.
func dockerHere(t *testing.T) standIn {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("the stand-in docker is a shell script")
	}
	d := standIn{t.TempDir()}
	os.MkdirAll(d.path("home"), 0o755)
	os.MkdirAll(d.path("bin"), 0o755)
	// The shell in a container is no login shell here: a Mac's puts the PATH in another
	// order.
	os.WriteFile(d.path("docker"), []byte(`#!/bin/sh
cd '`+d.dir+`'
`+standInGuard+`echo "$*" >> calls
wait_in() { [ "$(cat hold 2>/dev/null)" != "$1" ] || { mv hold held; while [ -f held ]; do sleep 0.02; done; }; }
case "$1" in
inspect)
	wait_in inspect
	[ -f state ] || exit 1
	label=folders
	case "$*" in *freeloop.made*) label=made ;; esac
	echo "$(cat state) $(cat $label)" ;;
run)
	[ ! -f state ] || { echo "the container name is already in use"; exit 125; }
	: > folders
	for a do case "$a" in freeloop.folders=*) echo "${a#*=}" > folders ;; freeloop.made=*) echo "${a#*=}" > made ;; esac; done
	echo running > state
	wait_in run ;;
start) echo running > state ;;
stop|kill) wait_in stop; [ ! -f state ] || echo exited > state ;;
rm) rm -f state ;;
exec)
	export HOME="$PWD/home" PATH="$PWD/bin:$PATH"
	[ ! -f bare ] || PATH="$PWD/bin"
	shift
	while :; do
		case "$1" in
		-e) case "$2" in *=*) export "$2" ;; esac; shift 2 ;;
		-w) cd "$2" || exit; shift 2 ;;
		-*) shift ;;
		*) shift; break ;;
		esac
	done
	[ "$1 $2" != "sh -lc" ] || { shift 2; set -- sh -c "$@"; }
	exec "$@" ;;
esac
`), 0o755)
	t.Setenv("PATH", d.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return d
}

func (d standIn) path(parts ...string) string {
	return filepath.Join(append([]string{d.dir}, parts...)...)
}

// calls is what docker was called with, a call to a line.
func (d standIn) calls() string {
	b, _ := os.ReadFile(d.path("calls"))
	return string(b)
}

// hold has docker wait the next time it is called to inspect, once it has run a container,
// or before it stops one: held returns when it does, and letGo has it go on.
func (d standIn) hold(what string) { os.WriteFile(d.path("hold"), []byte(what), 0o644) }

func (d standIn) held(t *testing.T) {
	t.Helper()
	until(t, "docker to be called", func() bool { return environment.IsFile(d.path("held")) })
}

func (d standIn) letGo() { os.Remove(d.path("held")) }

// state is the container's: running or exited, or "" when there is none.
func (d standIn) state() string {
	b, _ := os.ReadFile(d.path("state"))
	return strings.TrimSpace(string(b))
}

// called says how often docker was called to do what: run, start, stop or rm.
func (d standIn) called(what string) (n int) {
	for line := range strings.SplitSeq(d.calls(), "\n") {
		if strings.HasPrefix(line, what+" ") {
			n++
		}
	}
	return n
}

// boxSession is a session of the reference agent in a container. more is what its preset
// has besides, or a command of its own, and auth what the agent says when it is not signed
// in (acptest.AuthVar).
func boxSession(t *testing.T, more, auth string) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	e := openTest(t, dir)
	t.Cleanup(func() {
		if !e.isClosing() {
			e.Close()
		}
	})
	if exe, _ := os.Executable(); !strings.HasPrefix(more, "command: ") {
		more = "command: " + exe + "\n" + more
	}
	os.MkdirAll(filepath.Join(dir, config.PresetsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.PresetsDir, "ref.yaml"),
		[]byte("name: Reference agent\n"+more+"\nenv:\n  "+acptest.EnvVar+": \"1\"\n  "+acptest.AuthVar+": \""+auth+"\"\n"), 0o600)
	os.MkdirAll(filepath.Join(dir, config.EnvironmentsDir), 0o700)
	os.WriteFile(filepath.Join(dir, config.EnvironmentsDir, "box.yaml"), []byte("name: Box\nkind: docker\nimage: alpine:3.20\n"), 0o600)
	e.loadPresets()
	e.loadEnvironments()
	e.loadProfiles()
	approvePending(t, e)
	approveFiles(t, e)
	project := t.TempDir()
	os.WriteFile(filepath.Join(project, "a.txt"), []byte("a"), 0o644)
	ses, err := e.CreateSession(context.Background(), CreateSessionRequest{ProjectRoot: project, ProfileID: "ref", EnvironmentID: "box", Mode: "accept_edits"})
	if err != nil {
		t.Fatal(err)
	}
	return e, ses.ID
}

// GUI-012, HRN-022: in a container too a shell opens without the session's agent, which may
// not start before it is signed in: Codex without an API key does not, so nothing opened
// that it could be signed in from (found 2026-12-29). The container runs for as long as
// one of them is in it: an agent that did not start leaves the shell alone.
func TestAContainersTerminalNeedsNoAgent(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	e, sid := boxSession(t, "signIn: [ref, login]", "session")
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	info, err := e.OpenTerminal(ctx, sid, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	e.WriteTerminal(info.ID, []byte("echo in-$FREELOOP_EXEC-$((6*7))\n"))
	if got, _ := screenFor(t, out, info.ID, "-42"); strings.Contains(got, "in--42") || !strings.HasPrefix(info.Where, "container") {
		t.Errorf("not in the container, but in %s:\n%s", info.Where, got)
	}
	if e.live(sid) != nil {
		t.Error("the terminal started the agent")
	}

	if _, err := e.Prompt(ctx, sid, "hello"); err == nil {
		t.Fatal("an agent that is not signed in started")
	}
	if d := lastError(t, e, sid); !d.SignIn || !strings.Contains(d.Message, "Click Sign in") {
		t.Errorf("signing in is not offered: %+v", d)
	}
	e.WriteTerminal(info.ID, []byte("echo still-$((6*7))\n"))
	screenFor(t, out, info.ID, "still-42")
	if docker.called("run") != 1 || docker.called("stop") != 0 {
		t.Errorf("the container did not run on under the shell:\n%s", docker.calls())
	}

	if err := e.CloseTerminal(info.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the container stops once nobody is in it", func() bool { return docker.called("stop") == 1 })
}

// lastError is the last error the session's transcript says.
func lastError(t *testing.T, e *Engine, sid string) (d event.ErrorData) {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type == event.Error {
			d = event.ErrorData{}
			json.Unmarshal(ev.Data, &d)
		}
	}
	return d
}

// HRN-022: Sign in runs the agent's own command in the session's container, where the agent
// keeps its login, without starting the agent, and the command a preset has for a
// container instead of the other. It was refused there. The container stops again when the
// command has ended.
func TestSignInRunsInTheContainer(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	for name, c := range map[string]struct{ preset, says string }{
		"the one command":    {`signIn: [sh, -c, 'echo "signing in, $FREELOOP_EXEC"']`, "signing in, "},
		"one for containers": {"signIn: [sh, -c, echo here]\nsignInContainer: [sh, -c, 'echo \"with a code, $FREELOOP_EXEC\"']", "with a code, "},
	} {
		stops := docker.called("stop")
		e, sid := boxSession(t, c.preset, "session")
		out, cancel := e.SubscribeTerminals()
		info, err := e.SignInAgent(ctx, sid)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, ended := screenFor(t, out, info.ID, "")
		cancel()
		_, id, found := strings.Cut(got, c.says)
		if !ended || !found || strings.TrimSpace(id) == "" {
			t.Errorf("%s did not run in the container:\n%s", name, got)
		}
		if e.live(sid) != nil {
			t.Errorf("%s: signing in started the agent", name)
		}
		until(t, "the container stops when signing in is over", func() bool { return docker.called("stop") > stops })
		e.DeleteSession(ctx, sid)
	}
}

// A terminal stays when the session's agent stops, for its idle time or to be restarted,
// and the agent starts again in the container the terminal is in.
func TestTheContainerOutlivesItsAgentUnderATerminal(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	e, sid := boxSession(t, "", "")
	ch, unsubscribe := e.Subscribe()
	defer unsubscribe()
	out, cancel := e.SubscribeTerminals()
	defer cancel()
	if _, err := e.Prompt(ctx, sid, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, sid)
	info, err := e.OpenTerminal(ctx, sid, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.RestartAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	until(t, "the agent stops", func() bool { return e.live(sid) == nil })
	e.WriteTerminal(info.ID, []byte("echo still-$((6*7))\n"))
	screenFor(t, out, info.ID, "still-42")
	if _, err := e.Prompt(ctx, sid, "again"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, sid)
	if docker.called("run") != 1 || docker.called("start") != 0 || docker.called("stop") != 0 {
		t.Errorf("the container did not run on:\n%s", docker.calls())
	}
	// Archiving ends them all, and the container with them.
	if err := e.ArchiveSession(ctx, sid, true); err != nil {
		t.Fatal(err)
	}
	until(t, "the container stops with the session", func() bool { return docker.called("stop") == 1 })
}

// ENV-011: the agent's start makes the container again for the folders the session has by
// then, also when a terminal had it running with those from before.
func TestAnAgentsStartTakesTheFoldersATerminalDidNotHave(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	e, sid := boxSession(t, "", "")
	ch, unsubscribe := e.Subscribe()
	defer unsubscribe()
	if _, err := e.OpenTerminal(ctx, sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	folder := environment.Canonical(t.TempDir())
	if _, err := e.AddFolder(ctx, sid, folder); err != nil {
		t.Fatal(err)
	}
	if _, err := e.OpenTerminal(ctx, sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	if docker.called("run") != 1 {
		t.Errorf("a second terminal made the container again, under the first")
	}
	if _, err := e.Prompt(ctx, sid, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, sid)
	var last string
	for line := range strings.SplitSeq(docker.calls(), "\n") {
		if strings.HasPrefix(line, "run ") {
			last = line
		}
	}
	if !strings.Contains(last, "-v "+folder+":"+folder) {
		t.Errorf("the agent's container does not have the folder:\n%s", docker.calls())
	}
	if info, _ := e.SessionFolders(ctx, sid); info.NextStart {
		t.Error("the folder still waits for the next start")
	}
}

// A session deleted while its container is being made leaves none behind, and none is made
// in what is left of the deleting.
func TestADeletedSessionLeavesNoContainer(t *testing.T) {
	docker := dockerHere(t)
	ctx := context.Background()
	e, sid := boxSession(t, "", "")
	docker.hold("run")
	opened := make(chan error, 1)
	go func() {
		_, err := e.OpenTerminal(ctx, sid, 80, 24)
		opened <- err
	}()
	docker.held(t)
	if err := e.DeleteSession(ctx, sid); err != nil {
		t.Fatal(err)
	}
	<-opened
	if docker.state() != "" {
		t.Errorf("the container is still there:\n%s", docker.calls())
	}

	e, sid = boxSession(t, "", "")
	if err := e.removeContainer(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.OpenTerminal(ctx, sid, 80, 24); !errors.Is(err, store.ErrNotFound) || docker.state() != "" {
		t.Errorf("a container was made for a session on its way out: %v", err)
	}
}

// ENV-007: a container whose environment is unhealthy does not run on, and the session says
// why nothing opened in it.
func TestAnUnhealthyContainerStops(t *testing.T) {
	docker := dockerHere(t)
	e, sid := boxSession(t, "", "")
	boxWith(t, e, SaveEnvironmentRequest{Health: "echo no database; exit 1"})
	if _, err := e.OpenTerminal(context.Background(), sid, 80, 24); err == nil || !strings.Contains(err.Error(), "no database") {
		t.Errorf("the terminal came to %v", err)
	}
	if docker.state() != "exited" {
		t.Errorf("the container is %s", docker.state())
	}
	if got := healths(t, e, sid); !slices.Equal(got, []string{"unhealthy"}) {
		t.Errorf("the session says of its environment: %q", got)
	}
}

// boxWith changes the environment of boxSession.
func boxWith(t *testing.T, e *Engine, r SaveEnvironmentRequest) {
	t.Helper()
	r.ID, r.Name, r.Kind, r.Image = "box", "Box", "docker", "alpine:3.20"
	if _, err := e.SaveEnvironment(r); err != nil {
		t.Fatal(err)
	}
}

// healths is what the session's transcript says of its environment, start by start.
func healths(t *testing.T, e *Engine, sid string) (out []string) {
	t.Helper()
	evs, err := e.Events(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		var d struct{ Status string }
		if ev.Type == event.EnvHealth && json.Unmarshal(ev.Data, &d) == nil {
			out = append(out, d.Status)
		}
	}
	return out
}

// SKL-008: a terminal's start of the container leaves the skills of the session's agent
// alone, which the agent's own start may be writing: both can wait for a worktree's setup,
// and the agent then ran without them (found 2026-12-29).
func TestATerminalLeavesTheAgentsSkillsAlone(t *testing.T) {
	docker := dockerHere(t)
	e, sid := boxSession(t, "skills: claude-plugin", "")
	plugin, err := config.WriteSessionPlugin(e.dataDir, sid, map[string][]byte{"skills/a/SKILL.md": []byte("a")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.OpenTerminal(context.Background(), sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(plugin, "skills", "a", "SKILL.md")); err != nil || string(b) != "a" {
		t.Errorf("the agent's skill is %q, %v", b, err)
	}
	if !strings.Contains(docker.calls(), "-v "+plugin+":"+plugin+":ro") {
		t.Errorf("the container does not have the skills:\n%s", docker.calls())
	}
}

// SES-016: a run command runs in a terminal of the session: in its container without its
// agent, and on this computer.
func TestTheRunCommandRunsWhereTheSessionDoes(t *testing.T) {
	dockerHere(t)
	ctx := context.Background()
	e, boxed := boxSession(t, "", "session")
	here, _ := demoSession(t, e, "here", "ask")
	for sid, want := range map[string]string{boxed: "in the container", here.ID: "on this computer"} {
		out, cancel := e.SubscribeTerminals()
		info, err := e.openTerminal(ctx, sid, `[ -n "$FREELOOP_EXEC" ] && echo "in the container" || echo "on this computer"`)
		if err != nil {
			t.Fatal(err)
		}
		if got, ended := screenFor(t, out, info.ID, ""); !ended || !strings.Contains(got, want) {
			t.Errorf("the run command did not run %s:\n%s", want, got)
		}
		cancel()
	}
	if e.live(boxed) != nil {
		t.Error("the run command started the agent")
	}
}
