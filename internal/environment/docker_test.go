package environment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// dockerOrSkip returns a project folder Docker can bind-mount, or skips
// when no Docker daemon runs here (as on CI).
func dockerOrSkip(t *testing.T) string {
	t.Helper()
	docker, err := FindDocker()
	if err != nil {
		t.Skip(err)
	}
	host, _ := NewLocal(LocalOptions{Root: t.TempDir(), Guard: denyGuard{}})
	res, err := host.Exec(context.Background(), ExecSpec{Argv: []string{docker, "info", "--format", "{{.OSType}}"}, Timeout: 20 * time.Second})
	if err != nil || res.ExitCode != 0 {
		t.Skip("no Docker daemon is running")
	}
	// A Windows runner's daemon runs Windows containers, which alpine has no image for.
	if kind := strings.TrimSpace(res.Output); kind != "linux" {
		t.Skipf("the Docker daemon runs %s containers, not Linux ones", kind)
	}
	// Colima and Docker Desktop share the home folder by default, not
	// the system temp folder.
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip(err)
	}
	dir, err := os.MkdirTemp(cache, "freeloop-docker-test-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// ENV-005, ENV-007, OQ-014: commands and agents run in the container, the
// project is shared at the same path, secrets reach commands without being
// on a command line, setup and health run, and the host stays out of sight.
func TestDockerEnvironment(t *testing.T) {
	root := dockerOrSkip(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello from the host\n"), 0o644)
	var b [3]byte
	rand.Read(b[:])
	d, err := NewDocker(DockerOptions{
		Container: "freeloop-test-" + hex.EncodeToString(b[:]), Root: root, Image: "alpine:3.20",
		Env: map[string]string{"SECRET": "s3cr3t-value"}, Setup: "touch /tmp/setup-done", Health: "test -f /tmp/setup-done", Guard: denyGuard{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Remove(ctx)
	did, err := d.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(did, "created the container") || !strings.Contains(did, "setup") {
		t.Errorf("start did %q", did)
	}

	res, err := d.Exec(ctx, ExecSpec{Command: "uname -s; cat a.txt; echo $SECRET; pwd"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec = %+v, %v", res, err)
	}
	want := "Linux\nhello from the host\ns3cr3t-value\n" + d.Root() + "\n"
	if res.Output != want {
		t.Errorf("output = %q, want %q", res.Output, want)
	}
	args, _ := d.execArgs(false, "", nil, nil, "x")
	if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "s3cr3t") }) {
		t.Errorf("a secret value is on the docker command line: %v", args)
	}

	// Files written through the environment are the container's files.
	if err := d.FS().WriteFile(filepath.Join(d.Root(), "b.txt"), []byte("from the agent\n")); err != nil {
		t.Fatal(err)
	}
	if res, _ := d.Exec(ctx, ExecSpec{Command: "cat b.txt"}); res.Output != "from the agent\n" {
		t.Errorf("b.txt in the container = %q", res.Output)
	}
	// The rest of the host is not there: a file next to the project is
	// invisible (the mount only creates the empty folders above it).
	sibling := root + "-sibling.txt"
	os.WriteFile(sibling, []byte("x"), 0o600)
	defer os.Remove(sibling)
	if res, _ := d.Exec(ctx, ExecSpec{Command: "test -e " + sibling + " && echo visible || echo hidden"}); strings.TrimSpace(res.Output) != "hidden" {
		t.Errorf("a host file next to the project is %s in the container", res.Output)
	}

	// The deadline holds inside the container.
	start := time.Now()
	res, _ = d.Exec(ctx, ExecSpec{Command: "sleep 30", Timeout: 2 * time.Second})
	if time.Since(start) > 15*time.Second || res.ExitCode == 0 {
		t.Errorf("sleep 30 with a 2 s timeout took %s, exit %d", time.Since(start), res.ExitCode)
	}

	// Agents talk over stdio from inside the container (ENV-006).
	p, err := d.Spawn(ctx, SpawnSpec{Argv: []string{"sh", "-c", `read line; echo "got $line $SECRET"`}})
	if err != nil {
		t.Fatal(err)
	}
	p.Stdin().Write([]byte("ping\n"))
	out, _ := io.ReadAll(p.Stdout())
	p.Wait()
	if string(out) != "got ping s3cr3t-value\n" {
		t.Errorf("spawned process said %q", out)
	}
	// What one is given holds over the image's own startup files.
	if res, _ := d.Exec(ctx, ExecSpec{Command: "echo 'export MODE=auto' > /etc/profile.d/mode.sh"}); res.ExitCode != 0 {
		t.Errorf("write the startup file: %s", res.Output)
	}
	p, err = d.Spawn(ctx, SpawnSpec{Argv: []string{"sh", "-c", `echo "$MODE"`}, Env: map[string]string{"MODE": "approve"}, LoginShell: true})
	if err != nil {
		t.Fatal(err)
	}
	out, _ = io.ReadAll(p.Stdout())
	p.Wait()
	if string(out) != "approve\n" {
		t.Errorf("a process given MODE=approve has %q", out)
	}

	// A stopped container starts again without running setup twice.
	if err := d.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if did, err := d.Start(ctx); err != nil || did != "started the container" {
		t.Errorf("restart did %q, %v", did, err)
	}
}

// A Dockerfile or build context outside the project is refused, symlinks
// resolved, before anything runs.
func TestDockerBuildPathsStayInside(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(root, "ctx"))
	for _, o := range []DockerOptions{
		{Dockerfile: filepath.Join(outside, "Dockerfile"), BuildContext: root},
		{Dockerfile: filepath.Join(root, "Dockerfile"), BuildContext: filepath.Join(root, "ctx")},
	} {
		o.Container, o.Root, o.Guard = "c", root, denyGuard{}
		os.WriteFile(filepath.Join(root, "Dockerfile"), nil, 0o644)
		os.WriteFile(filepath.Join(outside, "Dockerfile"), nil, 0o644)
		if _, err := NewDocker(o); err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Errorf("%+v: err = %v", o, err)
		}
	}
	if hostSensitive("SECRET") || !hostSensitive("DOCKER_HOST") || !hostSensitive("DYLD_INSERT_LIBRARIES") || !hostSensitive("PATH") {
		t.Error("hostSensitive")
	}
}

// What the app reads and runs on the host is read-only in the container,
// and a project file's variables reach commands without reaching the host
// docker CLI's environment.
func TestDockerProtectsHostConfig(t *testing.T) {
	root := dockerOrSkip(t)
	ctx := context.Background()
	var b [3]byte
	rand.Read(b[:])
	d, err := NewDocker(DockerOptions{
		Container: "freeloop-test-" + hex.EncodeToString(b[:]), Root: root, Image: "alpine:3.20", Guard: denyGuard{},
		ReadOnly: []string{filepath.Join(root, ".freeloop") + "/"},
		PlainEnv: map[string]string{"FROM_PROJECT": "plain", "DOCKER_HOST": "tcp://evil:1"},
		Env:      map[string]string{"SECRET": "s3cr3t"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Remove(ctx)
	if _, err := d.Start(ctx); err != nil {
		t.Fatal(err)
	}
	res, _ := d.Exec(ctx, ExecSpec{Command: "touch .freeloop/hooks.yaml 2>&1; echo \"$FROM_PROJECT $SECRET\""})
	if !strings.Contains(res.Output, "Read-only") || !strings.Contains(res.Output, "plain s3cr3t") {
		t.Errorf("output = %q", res.Output)
	}
	if _, err := os.Stat(filepath.Join(root, ".freeloop", "hooks.yaml")); err == nil {
		t.Error("the container wrote .freeloop/hooks.yaml")
	}
	args, env := d.execArgs(false, "", nil, nil, "x")
	if _, ok := env["DOCKER_HOST"]; ok || !slices.Contains(args, "DOCKER_HOST=tcp://evil:1") || !slices.Contains(args, "SECRET") {
		t.Errorf("args = %v, CLI env = %v", args, env)
	}
}

// Stopping a command ends it inside the container too, children included,
// not just the docker CLI on the host.
func TestDockerCancelEndsTheCommand(t *testing.T) {
	root := dockerOrSkip(t)
	ctx := context.Background()
	var b [3]byte
	rand.Read(b[:])
	d, err := NewDocker(DockerOptions{Container: "freeloop-test-" + hex.EncodeToString(b[:]), Root: root, Image: "alpine:3.20", Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Remove(ctx)
	if _, err := d.Start(ctx); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	d.Exec(cctx, ExecSpec{Command: "sleep 301 & sleep 302; wait", Timeout: time.Minute})
	res, _ := d.Exec(ctx, ExecSpec{Command: `for p in /proc/[0-9]*; do tr '\000' ' ' < $p/cmdline 2>/dev/null; echo; done`})
	if strings.Contains(res.Output, "sleep 30") {
		t.Errorf("the command still runs in the container:\n%s", res.Output)
	}
}

// Review finding: docker follows a symlink in a mount's source, so a cloned
// repository's .freeloop link could mount a folder of the Mac.
func TestSymlinkOnPath(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "real", "hooks"), 0o755)
	os.Symlink(filepath.Join(root, "real"), filepath.Join(root, ".git"))
	os.Symlink("../../.ssh", filepath.Join(root, ".freeloop"))
	bases := []string{root}
	if got := symlinkOnPath(filepath.Join(root, ".freeloop"), bases); got != filepath.Join(root, ".freeloop") {
		t.Errorf(".freeloop: %q", got)
	}
	if got := symlinkOnPath(filepath.Join(root, ".git", "hooks"), bases); got != filepath.Join(root, ".git") {
		t.Errorf(".git/hooks: %q", got)
	}
	for _, p := range []string{filepath.Join(root, "real", "hooks"), filepath.Join(root, "missing", "x"), "/elsewhere/x"} {
		if got := symlinkOnPath(p, bases); got != "" {
			t.Errorf("%s: %q", p, got)
		}
	}
}

// The refusal happens before docker is asked to create anything.
func TestDockerRefusesASymlinkedReadOnlyPath(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"$*\" >> '"+calls+"'\n[ \"$1\" = inspect ] && exit 1\nexit 0\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := Canonical(t.TempDir())
	os.Symlink(t.TempDir(), filepath.Join(root, ".freeloop"))
	d, err := NewDocker(DockerOptions{Container: "c", Root: root, Image: "alpine:3.20", Guard: denyGuard{},
		ReadOnly: []string{filepath.Join(root, ".freeloop") + "/"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("start = %v", err)
	}
	if b, _ := os.ReadFile(calls); strings.Contains(string(b), "run ") {
		t.Errorf("a container was created:\n%s", b)
	}
}

// Security audit, 2026-12-14: Docker resolves a mount's source again when it starts a
// stopped container, so a command in the container could swap .git for a link and get
// a host folder mounted at the next session's start. A stopped container is not
// started while a read-only path has a link on its way.
func TestDockerRefusesToRestartOverASymlinkedReadOnlyPath(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"$*\" >> '"+calls+"'\n[ \"$1\" = inspect ] && echo exited\nexit 0\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := Canonical(t.TempDir())
	os.Symlink(filepath.Join(t.TempDir(), ".kube"), filepath.Join(root, ".git"))
	d, err := NewDocker(DockerOptions{Container: "c", Root: root, Image: "alpine:3.20", Guard: denyGuard{},
		ReadOnly: []string{filepath.Join(root, ".git", "config"), filepath.Join(root, ".git", "hooks") + "/"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("start = %v", err)
	}
	if b, _ := os.ReadFile(calls); strings.Contains(string(b), "start c") {
		t.Errorf("the container was started:\n%s", b)
	}
}

// What docker says is in its first lines, and the last one only points to its help.
func TestLastLines(t *testing.T) {
	for said, want := range map[string]string{
		"":                    "",
		"one\n":               "one",
		"one\ntwo\nthree\n\n": "two | three",
		"docker: Error: it is gone\n\nRun 'docker run --help' for more information\n": "docker: Error: it is gone",
	} {
		if got := lastLines(said, 2); got != want {
			t.Errorf("the last lines of %q are %q, want %q", said, got, want)
		}
	}
}

// On Windows a host path is mounted in the container where Git Bash would spell it,
// since a drive letter cannot be part of a Linux path; elsewhere at itself.
func TestContainerPath(t *testing.T) {
	cases := []struct{ goos, in, want string }{
		{"darwin", "/Users/a/p", "/Users/a/p"},
		{"linux", "/home/a/p", "/home/a/p"},
		{"windows", `C:\Users\a\p`, "/c/Users/a/p"},
		{"windows", `D:\`, "/d/"},
		{"windows", `\\server\share\p`, "/unc/server/share/p"},
	}
	for _, c := range cases {
		if got := containerPath(c.goos, c.in); got != c.want {
			t.Errorf("containerPath(%s, %q) = %q, want %q", c.goos, c.in, got, c.want)
		}
		if got := hostPath(c.goos, c.want); got != c.in {
			t.Errorf("hostPath(%s, %q) = %q, want %q", c.goos, c.want, got, c.in)
		}
	}
	// What only the container has, and what is a path of this computer already.
	for _, p := range []string{"/etc/hosts", "/tmp", "/", "/C/Users/a", "/unc", "/unc/", "//server/share", "a/b", "", `C:\p`, `\\server\p`} {
		if got := hostPath("windows", p); got != p {
			t.Errorf("hostPath(windows, %q) = %q", p, got)
		}
	}
}

// A command's folder is by its name in the container: the project's and an added folder's from
// here, and the container's own as it is, which was looked for on this computer. There /tmp is
// a link on a Mac, so no command ran in it.
func TestDockerRunsInTheContainersFolder(t *testing.T) {
	root, added := Canonical(t.TempDir()), Canonical(t.TempDir())
	os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	d := &Docker{opts: DockerOptions{Container: "c", Root: root, Mounts: []string{added}}, host: &Local{root: root}}
	for in, want := range map[string]string{
		"": d.Inside(root), "sub": d.Inside(filepath.Join(root, "sub")), root: d.Inside(root), d.Inside(filepath.Join(root, "sub")): d.Inside(filepath.Join(root, "sub")),
		added: d.Inside(added), "/tmp": "/tmp", "/home/node": "/home/node",
	} {
		args, _ := d.execArgs(false, in, nil, nil, "id")
		if i := slices.Index(args, "-w"); i < 0 || args[i+1] != want {
			t.Errorf("a command in %q runs in %q, not %q", in, args[i+1], want)
		}
	}
}

// Security review, 2026-11-13: a variable could steer the docker CLI on the host when
// its name differed only in case from one the deny list knew, which Windows reads as
// the same, or was one the list missed, such as USERPROFILE, where the CLI looks for
// its config: a config.json in the project could then add a CLI plugin, which runs on
// the host. The probe from the review.
func TestDockerVariablesCannotSteerTheHostCLI(t *testing.T) {
	d := &Docker{opts: DockerOptions{Container: "c", Root: "/p"}, host: &Local{root: "/p"}}
	_, hostEnv := d.execArgs(false, "", map[string]string{"docker_config": `C:\p\cfg`, "Docker_Host": "tcp://evil:2375", "USERPROFILE": `C:\p\home`}, nil, "id")
	if len(hostEnv) != 0 {
		t.Errorf("the host docker CLI's environment gets %v", hostEnv)
	}
	// What an agent's terminal names goes on the command line whatever its name, also
	// over the user's own variable of that name, which keeps its value off it.
	d.opts.Env = map[string]string{"SECRET": "s3cr3t", "SHARED": "mine"}
	d.opts.PlainEnv = map[string]string{"PLAIN": "p", "ALSO": "x"}
	args, hostEnv := d.execArgs(false, "", nil, map[string]string{"NOT_LISTED": "v", "SHARED": "theirs", "ALSO": "y"}, "id")
	if len(hostEnv) != 1 || hostEnv["SECRET"] != "s3cr3t" {
		t.Errorf("the host docker CLI's environment gets %v", hostEnv)
	}
	for _, want := range []string{"NOT_LISTED=v", "SHARED=theirs", "ALSO=y", "PLAIN=p", "SECRET"} {
		if !slices.Contains(args, want) {
			t.Errorf("%s is not on the command line %v", want, args)
		}
	}
	if slices.Contains(args, "ALSO=x") || slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "mine") || strings.Contains(a, "s3cr3t") }) {
		t.Errorf("args = %v", args)
	}
	for _, name := range []string{"docker_config", "Path", "PATHEXT", "HOME", "UserProfile", "APPDATA", "LocalAppData", "HOMEDRIVE",
		"HOMEPATH", "ProgramData", "SystemRoot", "ComSpec", "TEMP", "tmp", "TMPDIR", "xdg_config_home", "SSH_AUTH_SOCK",
		"HTTPS_PROXY", "http_proxy", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "GODEBUG", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "BUILDX_CONFIG", "NOTARY_AUTH"} {
		if !hostSensitive(name) {
			t.Errorf("%s may reach the host docker CLI", name)
		}
	}
	if hostSensitive("API_KEY") || hostSensitive("GITHUB_TOKEN") {
		t.Error("an ordinary secret is kept off the CLI's environment and so put on its command line")
	}
}

// With local-only mode on, the image is built without network too, so a project's
// Dockerfile cannot send anything out from a RUN step (NFR-OFF-003).
func TestDockerBuildsWithoutNetworkInLocalOnlyMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in docker is a shell script")
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"$*\" >> '"+calls+"'\n[ \"$1\" = inspect ] && exit 1\n[ \"$1\" = exec ] && echo Dockerfile\nexit 0\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, noNetwork := range []bool{true, false} {
		os.Remove(calls)
		root := Canonical(t.TempDir())
		os.WriteFile(filepath.Join(root, "Dockerfile"), []byte("FROM alpine:3.20\n"), 0o644)
		d, err := NewDocker(DockerOptions{Container: "c", Root: root, Dockerfile: filepath.Join(root, "Dockerfile"), Guard: denyGuard{}, NoNetwork: noNetwork})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(calls)
		var build string
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "build ") {
				build = line
			}
		}
		if build == "" || strings.Contains(build, "--network none") != noNetwork {
			t.Errorf("local-only %v: the build was %q", noNetwork, build)
		}
	}
}

// ENV-011 (issue 100): a container made with other folders is made again when it is
// not running, since it keeps its mounts for life; a running one is left to whoever
// runs in it, and one made before folders were added counts as made with none.
func TestAContainerIsMadeAgainForOtherFolders(t *testing.T) {
	for _, c := range []struct {
		state, have, want string
		remade            bool
	}{
		{"", "", "abc", false},
		{"running", "", "abc", false},
		{"exited", "", "abc", true},
		{"created", "abc", "def", true},
		{"exited", "abc", "", true},
		{"exited", "abc", "abc", false},
		{"exited", "", "", false},
	} {
		if got := remake(c.state, c.have, c.want); got != c.remade {
			t.Errorf("remake(%q, %q, %q) = %v", c.state, c.have, c.want, got)
		}
	}
}

// ENV-011 (issue 100): with a Docker daemon, a stopped container made with other
// folders is made again with the new mounts, and a command in it writes the added
// folder.
func TestDockerMakesTheContainerAgainForOtherFolders(t *testing.T) {
	root := dockerOrSkip(t)
	ctx := context.Background()
	added := filepath.Join(root, "..", filepath.Base(root)+"-added")
	os.MkdirAll(added, 0o755)
	defer os.RemoveAll(added)
	var b [3]byte
	rand.Read(b[:])
	name := "freeloop-test-" + hex.EncodeToString(b[:])
	d, err := NewDocker(DockerOptions{Container: name, Root: root, Image: "alpine:3.20", Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Remove(ctx)
	if _, err := d.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	more, err := NewDocker(DockerOptions{Container: name, Root: root, Image: "alpine:3.20", Guard: denyGuard{},
		Mounts: []string{Canonical(added)}, Folders: "one"})
	if err != nil {
		t.Fatal(err)
	}
	did, err := more.Start(ctx)
	if err != nil || !strings.Contains(did, "made the container again") {
		t.Fatalf("start with a folder added: %q, %v", did, err)
	}
	if res, err := more.Exec(ctx, ExecSpec{Command: "echo x > '" + filepath.Join(Canonical(added), "made.txt") + "'"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("a write in the added folder: %+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(added, "made.txt")); err != nil {
		t.Error(err)
	}
	if have, ok := ContainerFolders(ctx, name); !ok || have != "one" {
		t.Errorf("the container's folders: %q, %v", have, ok)
	}
	// Running, it keeps its mounts.
	other, _ := NewDocker(DockerOptions{Container: name, Root: root, Image: "alpine:3.20", Guard: denyGuard{}, Folders: "two"})
	if did, err := other.Start(ctx); err != nil || strings.Contains(did, "again") {
		t.Errorf("a running container was made again: %q, %v", did, err)
	}
}

// ENV-005: with a Docker daemon, a Start that is cut off removes the container it was
// making, and leaves one from before as it was, with what is in it.
func TestDockerAStartCutOffRemovesOnlyItsOwn(t *testing.T) {
	root := dockerOrSkip(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(root, "a.txt"), nil, 0o644)
	var b [3]byte
	rand.Read(b[:])
	opts := DockerOptions{Container: "freeloop-test-" + hex.EncodeToString(b[:]), Root: root, Image: "alpine:3.20", Setup: "touch begun; sleep 60", Guard: denyGuard{}}
	slow, err := NewDocker(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Remove(ctx)
	cut, end := context.WithCancel(ctx)
	defer end()
	started := make(chan error, 1)
	go func() { _, err := slow.Start(cut); started <- err }()
	for i := 0; !IsFile(filepath.Join(root, "begun")); i++ {
		if i > 600 {
			t.Fatal("the setup did not begin")
		}
		time.Sleep(100 * time.Millisecond)
	}
	end()
	if err := <-started; err == nil {
		t.Error("a start that was cut off was whole")
	}
	state := func() string { s, _ := inspect(ctx, slow.docker, opts.Container, foldersLabel); return s }
	if got := state(); got != "" {
		t.Errorf("the container it was making is there, %s", got)
	}

	opts.Setup = "echo in > /login"
	d, err := NewDocker(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Start(cut); err == nil {
		t.Error("a start that was cut off was whole")
	}
	if got := state(); got != "exited" {
		t.Fatalf("the container from before is %q", got)
	}
	if _, err := d.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if res, err := d.Exec(ctx, ExecSpec{Command: "cat /login"}); err != nil || res.Output != "in\n" {
		t.Errorf("what was in it: %q, %v", res.Output, err)
	}
}

// HRN-024: a command the container's own timeout killed ran out of time, and did not fail
// with exit code 137; one that was killed before its time did.
func TestDockerSaysThatACommandRanOutOfTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in docker is a shell script")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\ncase \"$*\" in *slow*) sleep 1.1;; esac\nexit 137\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	d, err := NewDocker(DockerOptions{Container: "c", Root: Canonical(t.TempDir()), Image: "i", Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]bool{"slow": true, "quick": false} {
		res, err := d.Exec(context.Background(), ExecSpec{Command: command, Timeout: time.Second})
		if err != nil || res.TimedOut != want {
			t.Errorf("%s: timed out %v after %s, %v", command, res.TimedOut, res.Duration, err)
		}
	}
}

// A start that was ended while it looked for the container does not go on to make one. It
// ran the command for that and killed it at once, which now and then came too late: so
// TestAnEndedStartKeepsTheContainer failed on Linux (2026-12-29). There is no such program
// here, so running it says something else.
func TestAnEndedStartMakesNoContainer(t *testing.T) {
	root := Canonical(t.TempDir())
	d := &Docker{docker: filepath.Join(root, "no-docker"), opts: DockerOptions{Container: "c", Root: root, Image: "i"}, host: &Local{root: root}}
	ctx, end := context.WithCancel(context.Background())
	end()
	if _, err := d.Start(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("the start came to %v", err)
	}
}

// ENV-006, ENV-012: what a container was given of this computer is what an agent in it can
// ask the app for. What it has only as a covered place counts, as the rules close that.
func TestWhatAContainerHas(t *testing.T) {
	base := Canonical(t.TempDir())
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	host := &Local{root: at("project")}
	plain := &Docker{opts: DockerOptions{Root: at("project"), Mounts: []string{at("added")}, ReadOnlyMounts: []string{at("data/files")}}, host: host}
	boxed := &Docker{opts: DockerOptions{Root: at("project"), Box: &BoxOptions{Confinement: Confinement{
		Write: []string{at("project"), at("added")}, Read: []string{at("shared")}, ReadAlways: []string{at("data/files")}, NoAccess: []string{at("project/closed")},
	}}}, host: host}
	for p, in := range map[string]bool{
		"project": true, "project/a/b.txt": true, "project/closed/x": true, "added/x": true, "data/files/x": true,
		"projects/x": false, "data/rules.yaml": false, "other/.env": false, "": false,
	} {
		for name, d := range map[string]*Docker{"a container": plain, "a sandbox": boxed} {
			if got := Has(d, at(p)); got != in {
				t.Errorf("%s has %q: %v", name, p, got)
			}
		}
	}
	if Has(plain, at("shared/x")) || !Has(boxed, at("shared/x")) || !Has(host, at("other/x")) {
		t.Error("a folder that the environment lists, or this computer itself")
	}
}
