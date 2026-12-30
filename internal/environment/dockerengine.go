package environment

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// A sandbox needs Docker running (ENV-012), and the app starts the one the user has. It is
// the user's program: the app does not stop it.

// dockerEngine is what runs the user's containers.
type dockerEngine struct {
	// name is what the user knows it as, "" for one the app does not know.
	name string
	// start is the command that starts it, nil for one the app cannot start, and hint what
	// the user can do then.
	start []string
	hint  string
}

// macPath is a PATH with what Homebrew installs, which an app started from Finder has not.
const macPath = "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

// dockerEngineAt is the engine behind host, the address the docker command uses. there says
// whether a file or folder exists, and link what it leads to.
func dockerEngineAt(goos, home, host string, there func(string) bool, link func(string) string) dockerEngine {
	socket, local := strings.CutPrefix(host, "unix://")
	if goos == "windows" {
		local = strings.HasPrefix(host, "npipe://")
	}
	if host != "" && !local {
		return dockerEngine{hint: "The docker command is set to use the one at " + host + ", which does not answer."}
	}
	switch goos {
	case "darwin":
		app := func(name, title string) dockerEngine {
			return dockerEngine{name: title, start: []string{"/usr/bin/open", "-g", "-j", "-a", name}}
		}
		colima := func(profile string) dockerEngine {
			for _, p := range []string{"/opt/homebrew/bin/colima", "/usr/local/bin/colima", filepath.Join(home, ".local", "bin", "colima")} {
				if there(p) {
					return dockerEngine{name: "Colima", start: []string{"/usr/bin/env", macPath, p, "start", "--profile", profile}}
				}
			}
			return dockerEngine{hint: "Start it with colima start."}
		}
		if socket == "" || socket == "/var/run/docker.sock" {
			socket = cmp.Or(link("/var/run/docker.sock"), "/var/run/docker.sock")
		}
		if _, rest, ok := strings.Cut(socket, "/.colima/"); ok {
			profile, _, ok := strings.Cut(rest, "/")
			if !ok {
				profile = "default"
			}
			return colima(profile)
		}
		for _, a := range []struct{ in, name, title string }{
			{"/.docker/", "Docker", "Docker Desktop"}, {"/.orbstack/", "OrbStack", "OrbStack"}, {"/.rd/", "Rancher Desktop", "Rancher Desktop"},
		} {
			if strings.Contains(socket, a.in) {
				return app(a.name, a.title)
			}
		}
		// Colima takes its address back when it stops, so nothing says which one it was.
		for _, a := range [][2]string{{"Docker", "Docker Desktop"}, {"OrbStack", "OrbStack"}} {
			if there("/Applications/" + a[0] + ".app") {
				return app(a[0], a[1])
			}
		}
		if there(filepath.Join(home, ".colima")) {
			return colima("default")
		}
		if there("/Applications/Rancher Desktop.app") {
			return app("Rancher Desktop", "Rancher Desktop")
		}
		return dockerEngine{hint: "Start Docker Desktop, or Colima with colima start."}
	case "windows":
		const exe = `C:\Program Files\Docker\Docker\Docker Desktop.exe`
		if there(exe) {
			return dockerEngine{name: "Docker Desktop", start: []string{exe}}
		}
		return dockerEngine{hint: "Start Docker Desktop."}
	}
	switch {
	case strings.Contains(socket, "/.docker/desktop/"):
		return dockerEngine{name: "Docker Desktop", start: []string{"systemctl", "--user", "start", "docker-desktop"}}
	case strings.HasPrefix(socket, "/run/user/"):
		return dockerEngine{name: "Docker", start: []string{"systemctl", "--user", "start", "docker"}}
	}
	return dockerEngine{hint: "Start it with sudo systemctl start docker, and have it start with the computer with sudo systemctl enable docker."}
}

// asksDocker asks the docker command one thing.
func asksDocker(ctx context.Context, docker string, args ...string) (string, error) {
	host, err := NewLocal(LocalOptions{Root: os.TempDir(), Guard: noGuard{}})
	if err != nil {
		return "", err
	}
	res, err := host.Exec(ctx, ExecSpec{Argv: append([]string{docker}, args...), Timeout: 30 * time.Second, SeparateStderr: true})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 || res.TimedOut {
		return "", errors.New(cmp.Or(lastLines(res.Stderr, 2), "it did not answer"))
	}
	return strings.TrimSpace(res.Output), nil
}

// noGuard is the guard of an environment that only runs the app's own commands.
type noGuard struct{}

func (noGuard) CheckRead(string) error  { return ErrProtected }
func (noGuard) CheckWrite(string) error { return ErrProtected }

// DockerState says whether the docker command is installed, whether Docker answers it, and
// if not, whether the app can start it.
func DockerState(ctx context.Context) (installed, running, starts bool) {
	docker, err := FindDocker()
	if err != nil {
		return false, false, false
	}
	if _, err := asksDocker(ctx, docker, "version", "--format", "{{.Server.Os}}"); err == nil {
		return true, true, true
	}
	return true, false, currentEngine(ctx, docker).start != nil
}

func currentEngine(ctx context.Context, docker string) dockerEngine {
	host, _ := asksDocker(ctx, docker, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	home, _ := os.UserHomeDir()
	return dockerEngineAt(runtime.GOOS, home, host, Exists, func(p string) string { to, _ := os.Readlink(p); return to })
}

// dockerStarting has Docker started once, however many sessions wait for it.
var dockerStarting = make(chan struct{}, 1)

// dockerWait is how long Docker is given to start.
const dockerWait = 3 * time.Minute

// StartDocker has Docker running, and starts it if it is not. say tells the user of that.
func StartDocker(ctx context.Context, say func(string)) error {
	docker, err := FindDocker()
	if err != nil {
		return err
	}
	answers := func() error {
		_, err := asksDocker(ctx, docker, "version", "--format", "{{.Server.Os}}")
		return err
	}
	if answers() == nil {
		return nil
	}
	select {
	case dockerStarting <- struct{}{}:
		defer func() { <-dockerStarting }()
	case <-ctx.Done():
		return ctx.Err()
	}
	why := answers()
	if why == nil {
		return nil
	}
	if strings.Contains(why.Error(), "permission denied") {
		return fmt.Errorf("Docker does not let you use it: %w. On Linux, add yourself to the docker group and sign in again", why)
	}
	engine := currentEngine(ctx, docker)
	if engine.start == nil {
		return fmt.Errorf("Docker is not running. %s", engine.hint)
	}
	say(fmt.Sprintf("Docker is not running, so FreeLoop starts %s. That can take a minute.", engine.name))
	if err := StartDetached(engine.start); err != nil {
		return fmt.Errorf("%s could not be started: %w", engine.name, err)
	}
	for end := time.Now().Add(dockerWait); time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		if why = answers(); why == nil {
			return nil
		}
	}
	return fmt.Errorf("%s did not start within %d minutes (%w). Start it yourself, then send the message again", engine.name, int(dockerWait.Minutes()), why)
}
