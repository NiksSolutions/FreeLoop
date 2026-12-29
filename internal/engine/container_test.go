package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
)

// standIn is a docker whose containers are this computer: what runs in one runs here,
// with a home folder and programs of its own first on the PATH. It keeps the state of one
// container and the folders it is labelled with. The file bare leaves its containers their
// own programs alone, and slow has one take a second to make.
type standIn struct{ dir string }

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
echo "$*" >> calls
case "$1" in
inspect) [ -f state ] || exit 1; echo "$(cat state) $(cat folders)" ;;
run)
	[ ! -f slow ] || sleep 1
	: > folders
	for a do case "$a" in freeloop.folders=*) echo "${a#*=}" > folders ;; esac; done
	echo running > state ;;
start) echo running > state ;;
stop) [ ! -f state ] || echo exited > state ;;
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
