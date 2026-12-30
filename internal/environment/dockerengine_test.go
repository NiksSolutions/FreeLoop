package environment

import (
	"slices"
	"strings"
	"testing"
)

// The app starts the Docker the user has, and says what to do about one it cannot start.
func TestDockerEngineAt(t *testing.T) {
	for _, c := range []struct {
		goos, host string
		there      []string
		link       string
		name, does string // of the command, or of the hint
	}{
		{goos: "darwin", host: "unix:///Users/a/.colima/default/docker.sock", there: []string{"/opt/homebrew/bin/colima"}, name: "Colima", does: "colima start --profile default"},
		{goos: "darwin", host: "unix:///Users/a/.colima/work/docker.sock", there: []string{"/usr/local/bin/colima"}, name: "Colima", does: "/usr/local/bin/colima start --profile work"},
		{goos: "darwin", host: "unix:///Users/a/.colima/default/docker.sock", does: "colima start"},
		{goos: "darwin", host: "unix:///Users/a/.docker/run/docker.sock", name: "Docker Desktop", does: "-a Docker"},
		{goos: "darwin", host: "unix:///Users/a/.orbstack/run/docker.sock", name: "OrbStack", does: "-a OrbStack"},
		{goos: "darwin", host: "unix:///Users/a/.rd/docker.sock", name: "Rancher Desktop", does: "-a Rancher Desktop"},
		{goos: "darwin", host: "unix:///var/run/docker.sock", link: "/Users/a/.orbstack/run/docker.sock", there: []string{"/Applications/Docker.app"}, name: "OrbStack", does: "-a OrbStack"},
		{goos: "darwin", host: "unix:///var/run/docker.sock", there: []string{"/Applications/Docker.app", "/Users/a/.colima"}, name: "Docker Desktop", does: "-a Docker"},
		{goos: "darwin", host: "", there: []string{"/Users/a/.colima", "/opt/homebrew/bin/colima"}, name: "Colima", does: "--profile default"},
		{goos: "darwin", host: "unix:///var/run/docker.sock", does: "Start Docker Desktop"},
		{goos: "darwin", host: "ssh://me@server", there: []string{"/Applications/Docker.app"}, does: "ssh://me@server"},
		{goos: "windows", host: "npipe:////./pipe/dockerDesktopLinuxEngine", there: []string{`C:\Program Files\Docker\Docker\Docker Desktop.exe`}, name: "Docker Desktop", does: "Docker Desktop.exe"},
		{goos: "windows", host: "npipe:////./pipe/docker_engine", does: "Start Docker Desktop"},
		{goos: "windows", host: "tcp://10.0.0.2:2375", there: []string{`C:\Program Files\Docker\Docker\Docker Desktop.exe`}, does: "10.0.0.2"},
		{goos: "linux", host: "unix:///home/a/.docker/desktop/docker.sock", name: "Docker Desktop", does: "--user start docker-desktop"},
		{goos: "linux", host: "unix:///run/user/1000/docker.sock", name: "Docker", does: "--user start docker"},
		{goos: "linux", host: "unix:///var/run/docker.sock", does: "sudo systemctl start docker"},
	} {
		e := dockerEngineAt(c.goos, "/Users/a", c.host, func(p string) bool { return slices.Contains(c.there, p) }, func(string) string { return c.link })
		does := strings.Join(e.start, " ")
		if e.start == nil {
			does = e.hint
		}
		if e.name != c.name || (c.name == "") != (e.start == nil) || !strings.Contains(does, c.does) {
			t.Errorf("%s %s: %+v, want %q with %q", c.goos, c.host, e, c.name, c.does)
		}
	}
}
