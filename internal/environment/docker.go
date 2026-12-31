package environment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// KindDocker is a container on this machine (ENV-005).
const KindDocker Kind = "docker"

// DockerOptions configures a Docker environment.
type DockerOptions struct {
	// Container names the session's container; it is created on Start
	// unless it exists.
	Container string
	// Root is the project folder on the host. It is bind-mounted at the
	// same path inside the container, so paths mean the same on both sides.
	Root string
	// Image runs the container; Dockerfile and BuildContext, when set,
	// build it first (from a devcontainer.json "build").
	Image        string
	Dockerfile   string
	BuildContext string
	// Env reaches every command and agent; values are passed through the
	// docker CLI's own environment, never on its command line, except for
	// names that would steer the CLI itself (hostSensitive), which go on
	// the command line like PlainEnv.
	Env map[string]string
	// PlainEnv also reaches every command, its values on the docker
	// command line: values from project files (devcontainer.json), which
	// are not secrets and must not reach the docker CLI's own environment.
	PlainEnv map[string]string
	// Mounts are more host directories bind-mounted read-write at the same
	// path: the main checkout's .git for a session in a git worktree, so
	// git works inside the container. One may be in a folder of ReadOnly.
	Mounts []string
	// ReadOnlyMounts are host directories bind-mounted read-only at the
	// same path, such as a session's skill plugin (SKL-008).
	ReadOnlyMounts []string
	// ReadOnly are paths inside Root or Mounts mounted read-only in the container,
	// so a command there cannot change what the app reads and runs on the
	// host (.freeloop/, the devcontainer files). A missing directory ending
	// in / is created first; other missing paths are skipped.
	ReadOnly []string
	// NoNetwork creates the container without a network, and builds its image
	// with none for its RUN steps (local-only mode, NFR-OFF-003). Pulling a base
	// image is the Docker daemon's own doing, which this does not cover.
	NoNetwork bool
	// Setup runs once after the container is created; Health before every
	// session start (ENV-007).
	Setup  string
	Health string
	Guard  Guard
	// Keep has ReadOnly looked after while the container runs, as in a box (ENV-012), since a
	// mount alone does not hold; nil leaves it at that. Of it Base, Instance, Aside, Before,
	// Say and Ended count. Repositories are the folders of the project's own
	// repositories, which stay in their place.
	Keep         *BoxOptions
	Repositories []string
	// Box makes the container a sandbox of the app's (ENV-012), which has Image, the mounts,
	// NoNetwork's network, Setup and Health from there.
	Box *BoxOptions
	// Folders names the folders added to the session (ENV-011), which Mounts
	// carries, and the one of its agent's files (HarnessPreset.Files), which
	// ReadOnlyMounts does. The container keeps it as a label, and Start makes again one
	// that was made with other folders and is not running, since a container keeps its
	// mounts for life. "" for none, as for a container made before folders were added.
	Folders string
}

// A container's labels: foldersLabel names the folders it was made with, and madeLabel the
// Start that made it, for undo.
const (
	foldersLabel = "freeloop.folders"
	madeLabel    = "freeloop.made"
)

// remake says a container in state, made with the folders have, is made again for
// want: one not running whose folders differ. A running one keeps its mounts until
// it stops: whoever runs in it would lose the container under them.
func remake(state, have, want string) bool {
	return state != "" && state != "running" && have != want
}

// inspect is the status of the container name (running, exited, created, or "" when it
// does not exist, or Docker did not say) and what it has as label, "" for nothing.
func inspect(ctx context.Context, docker, name, label string) (state, value string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, docker, "inspect", "-f", `{{.State.Status}} {{index .Config.Labels "`+label+`"}}`, name)
	cmd.Env = baseEnv()
	noWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", ""
	}
	state, value, _ = strings.Cut(strings.TrimSpace(string(out)), " ")
	if value == "<no value>" {
		value = ""
	}
	return state, value
}

// ContainerFolders says whether the container name exists and which folders label
// it was made with, when Docker is installed (ENV-011).
func ContainerFolders(ctx context.Context, name string) (folders string, exists bool) {
	docker, err := FindDocker()
	if err != nil {
		return "", false
	}
	state, folders := inspect(ctx, docker, name, foldersLabel)
	return folders, state != ""
}

// Docker runs commands and agents in a container and reads and writes the
// bind-mounted project on the host, under the same path policy as a local
// environment. Inside the container only the project and the image are
// visible: an approved command cannot reach the rest of the user's files.
type Docker struct {
	opts   DockerOptions
	docker string
	host   *Local // the host side: files, and the docker CLI's processes
	box    *box   // the running one, for Box and Keep
}

// dockerDirs are where the docker CLI is looked for when it is not on the
// app's PATH, as for an app started from Finder.
var dockerDirs = []string{"/opt/homebrew/bin", "/usr/local/bin", "/Applications/Docker.app/Contents/Resources/bin"}

// dockerDirsWindows are where Docker Desktop puts the CLI on Windows.
var dockerDirsWindows = []string{`C:\Program Files\Docker\Docker\resources\bin`}

// A host path is mounted in the container at the same path, so a path means the same
// on both sides. A Windows path cannot be a Linux container's, so there C:\Users\a\p
// is mounted at /c/Users/a/p, as Git Bash spells it (containerPath).
func bind(host, suffix string) string {
	return host + ":" + containerPath(runtime.GOOS, host) + suffix
}

// containerPath is where host path p is in the container: p itself, or on Windows the
// drive letter as a folder and slashes for backslashes. A UNC path, \\server\share\p,
// becomes /unc/server/share/p.
func containerPath(goos, p string) string {
	if goos != "windows" {
		return p
	}
	if rest, ok := strings.CutPrefix(p, `\\`); ok {
		return "/unc/" + strings.ReplaceAll(rest, `\`, "/")
	}
	if len(p) >= 2 && p[1] == ':' {
		return "/" + strings.ToLower(p[:1]) + strings.ReplaceAll(p[2:], `\`, "/")
	}
	return strings.ReplaceAll(p, `\`, "/")
}

// hostPath is the reverse of containerPath: the file of this computer that is p in the
// container, and p itself for one that only the container has.
func hostPath(goos, p string) string {
	if goos != "windows" || !strings.HasPrefix(p, "/") {
		return p
	}
	first, rest, _ := strings.Cut(p[1:], "/")
	rest = strings.ReplaceAll(rest, "/", `\`)
	switch {
	case first == "unc" && rest != "":
		return `\\` + rest
	case len(first) == 1 && first[0] >= 'a' && first[0] <= 'z':
		return strings.ToUpper(first) + `:\` + rest
	}
	return p
}

// FindDocker returns the docker CLI's path.
func FindDocker() (string, error) {
	if p, err := exec.LookPath("docker"); err == nil {
		return p, nil
	}
	dirs, name := dockerDirs, "docker"
	if runtime.GOOS == "windows" {
		dirs, name = dockerDirsWindows, "docker.exe"
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	switch runtime.GOOS {
	case "windows":
		return "", errors.New("the docker command is not installed; install Docker Desktop")
	case "linux":
		return "", errors.New("the docker command is not installed; install Docker Engine or Docker Desktop")
	}
	return "", errors.New("the docker command is not installed; install Docker Desktop, or Colima and the docker CLI (brew install colima docker)")
}

// NewDocker returns a Docker environment; Start creates or starts its
// container.
func NewDocker(opts DockerOptions) (*Docker, error) {
	if opts.Container == "" || (opts.Image == "" && opts.Dockerfile == "" && opts.Box == nil) {
		return nil, errors.New("environment: a Docker environment needs a container name and an image or Dockerfile")
	}
	// A project's devcontainer.json names the Dockerfile and build context;
	// both must stay inside the project, symlinks resolved, or a build could
	// send the user's home folder to the image.
	for _, p := range []string{opts.Dockerfile, opts.BuildContext} {
		if p != "" && !resolvesInside(opts.Root, p) {
			return nil, fmt.Errorf("environment: %s is outside the project", p)
		}
	}
	for _, b := range []*BoxOptions{opts.Box, opts.Keep} {
		if b != nil && b.Say == nil {
			b.Say = func(string) {}
		}
	}
	docker, err := FindDocker()
	if err != nil {
		return nil, err
	}
	host, err := NewLocal(LocalOptions{Root: opts.Root, Guard: opts.Guard})
	if err != nil {
		return nil, err
	}
	return &Docker{opts: opts, docker: docker, host: host}, nil
}

func (d *Docker) Kind() Kind                  { return KindDocker }
func (d *Docker) Root() string                { return d.host.Root() }
func (d *Docker) Resolve(p string) string     { return d.host.Resolve(p) }
func (d *Docker) Contains(p string) bool      { return d.host.Contains(p) }
func (d *Docker) FS() FileSystem              { return d.host.FS() }
func (d *Docker) cli(args ...string) []string { return append([]string{d.docker}, args...) }

// Inside, Outside and Opened are the container's names for files (Renamer).
func (d *Docker) Inside(p string) string  { return containerPath(runtime.GOOS, p) }
func (d *Docker) Outside(p string) string { return hostPath(runtime.GOOS, p) }
func (d *Docker) Opened(dir, name string) (string, bool) {
	return openedInside(runtime.GOOS, dir, name), true
}

// folder is where in the container a command runs that is given cwd: where that is on this
// computer when the container has it from here, and else in the container's own folder of
// that name, such as /tmp.
func (d *Docker) folder(cwd string) string {
	if at := d.Resolve(cwd); d.Has(at) {
		return d.Inside(at)
	}
	return cwd
}

// Has reports whether the container was given the file or folder p of this computer, named
// as Resolve does.
func (d *Docker) Has(p string) bool {
	mounts := slices.Concat([]string{d.Root()}, d.opts.Mounts, d.opts.ReadOnlyMounts)
	if d.opts.Box != nil {
		c := d.opts.Box.Confinement
		mounts = slices.Concat(c.Write, c.Read, c.ReadAlways)
	}
	return slices.ContainsFunc(mounts, func(m string) bool { return LexicallyWithin(m, p) })
}

// run runs the docker CLI on the host.
func (d *Docker) run(ctx context.Context, timeout time.Duration, env map[string]string, args ...string) (ExecResult, error) {
	// A start that has ended asks Docker for nothing more: Exec would start the command,
	// to kill it at once.
	if err := ctx.Err(); err != nil {
		return ExecResult{}, err
	}
	res, err := d.host.Exec(ctx, ExecSpec{Argv: d.cli(args...), Env: env, Timeout: timeout, MaxOutput: 64 << 10})
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("docker %s: %s", args[0], lastLines(res.Output, 4))
	}
	return res, err
}

// lastLines are the last n lines of s, without the one that says where docker's help is.
func lastLines(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); strings.HasPrefix(s[i+1:], "Run 'docker ") {
		s = strings.TrimSpace(s[:max(i, 0)])
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// Start creates the container on first use (building the image when it
// comes from a Dockerfile, then running the setup command), starts it when
// it is stopped, and runs the health check. It returns what it did, for
// the transcript.
func (d *Docker) Start(ctx context.Context) (_ string, err error) {
	if d.opts.Box != nil {
		return d.startBox(ctx)
	}
	var did []string
	state, have := inspect(ctx, d.docker, d.opts.Container, foldersLabel)
	if d.opts.Keep != nil {
		if state, err = d.takesUp(ctx, state); err != nil {
			return "", err
		}
	}
	// The folders it needs changed since the container was made (ENV-011).
	if remake(state, have, d.opts.Folders) {
		if err := d.Remove(ctx); err != nil {
			return "", err
		}
		state = ""
		did = append(did, "made the container again for the folders it needs now")
	}
	if state != "running" {
		defer func() {
			if err != nil && d.box != nil {
				d.box.halt() // nobody is in it yet
			}
		}()
		done, err := d.begin(ctx, state == "")
		if err != nil {
			return "", err
		}
		did = append(did, done...)
	}
	// A bind mount of a folder Docker's VM does not share comes up empty.
	if res, err := d.Exec(ctx, ExecSpec{Argv: []string{"ls", "-A", containerPath(runtime.GOOS, d.Root())}, Timeout: time.Minute}); err != nil || res.ExitCode != 0 || strings.TrimSpace(res.Output) == "" {
		if entries, _ := os.ReadDir(d.Root()); len(entries) > 0 {
			return strings.Join(did, ", "), fmt.Errorf("the container cannot see %s; Docker's VM shares only some folders (Colima shares your home folder by default)", d.Root())
		}
	}
	if d.opts.Health != "" {
		res, err := d.Exec(ctx, ExecSpec{Command: d.opts.Health, Timeout: 2 * time.Minute})
		if err != nil || res.ExitCode != 0 {
			return strings.Join(did, ", "), fmt.Errorf("the environment is unhealthy: %s", lastLines(res.Output, 6))
		}
	}
	return strings.Join(did, ", "), nil
}

// begin has the container run that does not, a new one with its setup command, and returns what
// it did.
func (d *Docker) begin(ctx context.Context, isNew bool) (did []string, err error) {
	image := d.opts.Image
	if isNew && d.opts.Dockerfile != "" {
		image = "freeloop-" + d.opts.Container
		buildCtx := d.opts.BuildContext
		if buildCtx == "" {
			buildCtx = filepath.Dir(d.opts.Dockerfile)
		}
		// In local-only mode the build has no network either, as the container
		// will not: a RUN step cannot send the project anywhere. One that needs
		// to download fails, and the error says why.
		build := []string{"build", "-q", "-t", image}
		if d.opts.NoNetwork {
			build = append(build, "--network", "none")
		}
		if _, err := d.run(ctx, MaxTimeout, nil, append(build, "-f", d.opts.Dockerfile, buildCtx)...); err != nil {
			if d.opts.NoNetwork {
				return nil, fmt.Errorf("%w (local-only mode builds the image without network, so a step that downloads fails; build it once with local-only mode off, or use an image)", err)
			}
			return nil, err
		}
		did = append(did, "built the image")
	}
	// Docker resolves a mount's source again each time it starts a stopped
	// container, so a link put in the project since it was created, for one the
	// container itself made of its .git, would be followed now.
	if link := d.readOnlyLink(); link != "" {
		return nil, linkRefused(link)
	}
	readOnly, err := d.readOnly()
	if err != nil {
		return nil, err
	}
	if !isNew {
		if err := d.looksAfter(ctx, func() error {
			_, err := d.run(ctx, 2*time.Minute, nil, "start", d.opts.Container)
			return err
		}); err != nil {
			return nil, err
		}
		return append(did, "started the container"), nil
	}
	made := newExecID()
	if err := d.looksAfter(ctx, func() error {
		_, err := d.run(ctx, MaxTimeout, nil, d.createArgs(image, made, readOnly)...)
		return err
	}); err != nil {
		d.undo(ctx, made)
		return nil, err
	}
	did = append(did, "created the container from "+image)
	if d.opts.Setup != "" {
		res, err := d.Exec(ctx, ExecSpec{Command: d.opts.Setup, Timeout: MaxTimeout, MaxOutput: 64 << 10})
		if err != nil || res.ExitCode != 0 {
			// Cut off with its start or its container, it is to run again.
			if state, _ := inspect(context.WithoutCancel(ctx), d.docker, d.opts.Container, madeLabel); ctx.Err() != nil || d.Ended() || state == "exited" {
				d.undo(ctx, made)
			}
			return nil, fmt.Errorf("the setup command failed: %s", lastLines(res.Output, 6))
		}
		did = append(did, "ran the setup command")
	}
	return did, nil
}

// createArgs is the docker run command line of the container, labelled made.
func (d *Docker) createArgs(image, made string, readOnly []string) []string {
	args := []string{"run", "-d", "--init", "--name", d.opts.Container, "--label", "app=freeloop", "--label", madeLabel + "=" + made, "-v", bind(d.Root(), "")}
	if d.opts.Folders != "" {
		args = append(args, "--label", foldersLabel+"="+d.opts.Folders)
	}
	if d.opts.NoNetwork {
		args = append(args, "--network", "none")
	}
	for _, m := range d.opts.Mounts {
		args = append(args, "-v", bind(filepath.Clean(m), ""))
	}
	for _, m := range d.opts.ReadOnlyMounts {
		args = append(args, "-v", bind(filepath.Clean(m), ":ro"))
	}
	for _, p := range d.inPlace() {
		args = append(args, "-v", bind(p, ""))
	}
	for _, p := range readOnly {
		args = append(args, "-v", bind(p, ":ro"))
	}
	return append(args, "-w", containerPath(runtime.GOOS, d.Root()), image, "sleep", "infinity")
}

// readOnly is what there is of ReadOnly in the folders the container writes, with its folders
// made where they are missing.
func (d *Docker) readOnly() ([]string, error) {
	var out []string
	for _, p := range d.opts.ReadOnly {
		dir := strings.HasSuffix(p, "/") || strings.HasSuffix(p, string(filepath.Separator))
		p = filepath.Clean(p)
		if !d.mounts(p) || slices.Contains(out, p) {
			continue
		}
		if _, err := os.Lstat(p); err != nil {
			if !dir {
				continue
			}
			if err := os.MkdirAll(p, 0o755); err != nil {
				return nil, fmt.Errorf("prepare %s: %w", p, err)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// undo removes the container the Start called made was making: one that is there counts as set
// up, so the next start would leave out the setup command. It removes no other: inspect knows
// none either when it is cut off itself, and one from before has the agent's login in it (found
// 2026-12-29).
func (d *Docker) undo(ctx context.Context, made string) {
	ctx = context.WithoutCancel(ctx)
	if _, by := inspect(ctx, d.docker, d.opts.Container, madeLabel); by == made {
		d.Remove(ctx)
	}
}

// Stop stops the container; Remove deletes it.
func (d *Docker) Stop(ctx context.Context) error {
	if d.opts.Box != nil {
		return d.stopBox(ctx)
	}
	if b := d.keptBy(); b != nil {
		b.halt() // which stops it, and looks at its files once more
		return b.left
	}
	_, err := d.run(ctx, time.Minute, nil, "stop", "-t", "2", d.opts.Container)
	return err
}

func (d *Docker) Remove(ctx context.Context) error {
	if b := d.keptBy(); b != nil {
		b.halt()
	}
	_, err := d.run(ctx, time.Minute, nil, "rm", "-f", d.opts.Container)
	return err
}

// execArgs is the docker exec command line: the app's and the user's variables by
// name only, their values in the CLI's own environment, so a secret is on no command
// line; a name that would steer the CLI there goes on the command line instead. The
// variables a request named (request) are not secret, and always go on the command
// line: what an agent names never reaches the docker CLI on this computer.
func (d *Docker) execArgs(interactive bool, cwd string, env, request map[string]string, execID string) ([]string, map[string]string) {
	args := []string{"exec", "-e", execMarker + "=" + execID}
	if interactive {
		args = append(args, "-i")
	}
	args = append(args, "-w", d.folder(cwd))
	all := map[string]string{}
	maps.Copy(all, d.opts.Env)
	maps.Copy(all, env)
	for k := range request {
		delete(all, k)
	}
	for k, v := range d.opts.PlainEnv {
		_, set := all[k]
		if _, asked := request[k]; !set && !asked {
			args = append(args, "-e", k+"="+v)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if hostSensitive(k) {
			args = append(args, "-e", k+"="+all[k])
			delete(all, k)
			continue
		}
		args = append(args, "-e", k)
	}
	for _, k := range slices.Sorted(maps.Keys(request)) {
		args = append(args, "-e", k+"="+request[k])
	}
	return append(args, d.opts.Container), all
}

// symlinkOnPath returns the first symlink at or above p, below the base that
// holds it, or "".
// readOnlyLink is the first symbolic link on the way to a read-only path in the
// project or a mount, or "". Docker follows a link in a mount's source, so a
// repository's link could mount a folder of the host into the container.
func (d *Docker) readOnlyLink() string {
	bases := append([]string{d.Root()}, d.opts.Mounts...)
	for _, p := range d.opts.ReadOnly {
		if link := symlinkOnPath(filepath.Clean(p), bases); link != "" {
			return link
		}
	}
	return ""
}

func linkRefused(link string) error {
	return fmt.Errorf("%s is a symbolic link, which the container cannot be kept away from; remove it to use this environment", link)
}

func symlinkOnPath(p string, bases []string) string {
	for _, base := range bases {
		base = filepath.Clean(base)
		rel, err := filepath.Rel(base, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		cur := base
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 {
				return cur
			}
		}
		return ""
	}
	return ""
}

// hostSensitive reports names that would change what the docker CLI on the host does
// if they were in its environment: where it finds its config and plugins (DOCKER_*,
// HOME, USERPROFILE and the other folders Windows names), which daemon and proxy it
// talks to, how programs and libraries are found, and Go's own settings. Windows reads
// a name in any case as the same, so the check ignores case everywhere.
func hostSensitive(name string) bool {
	name = strings.ToUpper(name)
	switch name {
	case "PATH", "PATHEXT", "HOME", "TMPDIR", "TEMP", "TMP", "SHELL", "USER", "USERNAME", "LOGNAME",
		"USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE", "HOMEPATH", "PROGRAMDATA", "PROGRAMFILES",
		"PROGRAMFILES(X86)", "PROGRAMW6432", "COMMONPROGRAMFILES", "ALLUSERSPROFILE", "PUBLIC",
		"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PSMODULEPATH",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"GODEBUG", "GOTRACEBACK", "GOMAXPROCS", "GOGC", "GOMEMLIMIT", "TZ", "ZONEINFO", "TERM", "COLUMNS", "LINES":
		return true
	}
	for _, p := range []string{"DOCKER_", "DYLD_", "LD_", "XDG_", "BUILDKIT_", "BUILDX_", "COMPOSE_", "NOTARY_", "SSH_",
		"OTEL_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// resolvesInside reports whether p, with symlinks resolved, is root or
// inside it.
func resolvesInside(root, p string) bool {
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	q, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(r, q)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// login is the shell's option for a command: a login shell's, for what an image sets up in
// its profile. In a box that file belongs to the agent, whose home folder it is in.
func (d *Docker) login() string {
	if d.opts.Box != nil {
		return "-c"
	}
	return "-lc"
}

// Exec runs a command inside the container. A shell command runs with sh
// -lc, under timeout -s KILL so the deadline holds inside the container
// too, where killing the docker CLI would not reach.
func (d *Docker) Exec(ctx context.Context, spec ExecSpec) (ExecResult, error) {
	d.unhalted()
	if d.Ended() {
		return ExecResult{}, errors.New("the " + d.box.what + " was stopped, so nothing runs in it; your next message starts it again")
	}
	if d.opts.Box != nil && d.opts.Box.Pass != nil && spec.Network == NetworkAll {
		proxy, end := d.opts.Box.Pass()
		defer end()
		env := ProxyEnv(proxy)
		maps.Copy(env, spec.Env)
		spec.Env = env
	}
	id := newExecID()
	args, env := d.execArgs(spec.Stdin != nil, spec.Cwd, spec.Env, spec.RequestEnv, id)
	timeout := spec.timeout()
	if len(spec.Argv) > 0 && spec.LoginShell {
		args = append(append(args, "sh", d.login(), `exec "$0" "$@"`), spec.Argv...)
	} else if len(spec.Argv) > 0 {
		args = append(args, spec.Argv...)
	} else {
		secs := fmt.Sprint(int(timeout.Seconds()))
		args = append(args, "sh", "-c", `if command -v timeout >/dev/null 2>&1; then exec timeout -s KILL "$1" sh "$2" "$0"; else exec sh "$2" "$0"; fi`, spec.Command, secs, d.login())
	}
	res, err := d.host.Exec(ctx, ExecSpec{Argv: d.cli(args...), Env: env, Timeout: timeout + 5*time.Second, Longest: timeout + 5*time.Second, MaxOutput: spec.MaxOutput,
		Stdin: spec.Stdin, SeparateStderr: spec.SeparateStderr, Live: spec.Live})
	// Ending the docker CLI on the host leaves the command running in the
	// container; a cancel or timeout ends it there too.
	if ctx.Err() != nil || res.TimedOut {
		d.killExec(id)
	}
	// The container's own timeout ends the command first, by a kill, which would read as
	// the command failing.
	if err == nil && res.ExitCode == 137 && len(spec.Argv) == 0 && res.Duration >= timeout.Truncate(time.Second) {
		res.TimedOut = true
	}
	return res, err
}

// execMarker is the variable every command and agent in the container runs
// with, set to an ID of its own, so killExec finds it and its children.
const execMarker = "FREELOOP_EXEC"

func newExecID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// killScript kills every process in the container whose environment holds
// the marker with the ID in $1, the command and whatever it started.
const killScript = `for p in /proc/[0-9]*; do
  [ "${p#/proc/}" = "$$" ] && continue
  if tr '\000' '\n' < "$p/environ" 2>/dev/null | grep -qx "` + execMarker + `=$1"; then kill -KILL "${p#/proc/}" 2>/dev/null; fi
done`

// killExec ends a command or agent started with id inside the container.
func (d *Docker) killExec(id string) {
	d.unhalted()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	d.host.Exec(ctx, ExecSpec{Argv: d.cli("exec", d.opts.Container, "sh", "-c", killScript, "sh", id), Timeout: 15 * time.Second})
}

// containerProcess is an agent in the container; Kill also ends it there.
type containerProcess struct {
	Process
	kill func()
}

func (p *containerProcess) Kill() {
	p.Process.Kill()
	p.kill()
}

// Spawn starts a long-running process inside the container with stdio
// pipes, an ACP agent for example (ENV-006).
func (d *Docker) Spawn(ctx context.Context, spec SpawnSpec) (Process, error) {
	id := newExecID()
	line, given := "", spec.Env
	if spec.LoginShell {
		line, given = envAgain(spec.Env)
	}
	args, env := d.execArgs(true, spec.Cwd, given, nil, id)
	if spec.LoginShell {
		args = append(args, "sh", d.login(), line+`exec "$0" "$@"`)
	}
	d.unhalted()
	p, err := d.host.Spawn(ctx, SpawnSpec{Argv: d.cli(append(args, spec.Argv...)...), Env: env})
	if err != nil {
		return nil, err
	}
	var once sync.Once
	kill := func() { once.Do(func() { d.killExec(id) }) }
	go func() {
		<-ctx.Done()
		kill()
	}()
	return &containerProcess{Process: p, kill: kill}, nil
}

// RemoveContainer deletes a container by name, when Docker is installed, with what a box
// has besides (ENV-012); a session's container goes when the session is deleted.
func RemoveContainer(ctx context.Context, name string) error {
	docker, err := FindDocker()
	if err != nil {
		return nil
	}
	if err := untilRemoved(ctx, func() error {
		cmd := exec.CommandContext(ctx, docker, "rm", "-f", "-v", guardName(name), name)
		cmd.Env = baseEnv()
		noWindow(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			err = fmt.Errorf("docker rm: %s", lastLines(string(out), 2))
		}
		return err
	}); err != nil {
		return err
	}
	// The image Start built for the container from a Dockerfile, and a box's home folder, if
	// any.
	for _, args := range [][]string{{"image", "rm", "freeloop-" + name}, {"volume", "rm", homeVolume(name)}} {
		cmd := exec.CommandContext(ctx, docker, args...)
		cmd.Env = baseEnv()
		noWindow(cmd)
		cmd.Run()
	}
	return nil
}
