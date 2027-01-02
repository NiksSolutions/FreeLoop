package environment

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// A box is a sandbox the app makes of containers, for a session whose agent runs its
// commands itself (ENV-012). The agent is in one that has the project and nothing else of
// this computer, runs as the user, without a privilege, and has no network. Beside it is its
// guard, which it can neither see nor reach. The guard is the only way out, to the hosts the
// app lists, and watches the project's folders for what a mount cannot hold (box/watch.py).
// If the guard ends, so does the box; and both end with the app, however that ends, since
// each lives for as long as its standard input is open.

// BoxOptions makes a container a box. DockerOptions names it, and has its variables and Guard.
type BoxOptions struct {
	// Base is the image the app's own is built on, and Image one of the user's to put the
	// agent on instead, "" for none. Package is the agent's npm package with its version, ""
	// for a session whose agent is the app's own.
	Base, Image, Package string
	// Relay is what the guard runs and Serve the other end of it (netguard.RelayScript). Pass
	// is the address of the way out for one command of the user's own (NetworkAll), which
	// reaches any public host until end is called. Reach says in words what the rest reach.
	Relay string
	Serve func(conn io.ReadWriteCloser, ready func(), given <-chan []byte)
	Pass  func() (proxy string, end func())
	Reach string
	// Confinement says what the box has of this computer. Make are folders that are made
	// first where they are missing, since what is not there cannot be kept.
	Confinement Confinement
	Make        []string
	// Names are those of files other programs go by, at the top of the folders the box writes
	// and at any depth of them. Without any only what is read-only is looked after.
	Names struct{ Top, Deep []string }
	// Login is the volume that holds the agent's login, "" for none, and LoginFiles where in
	// the home folder the agent looks for it.
	Login      string
	LoginFiles []string
	// GitConfig is git's in the home folder until the agent changes it: the user's name.
	GitConfig string
	// Instance tells this data folder's volumes from those of another. Cache is a folder of
	// the app's for what a box is given, and Aside one for what is taken out of the project.
	Instance, Cache, Aside string
	// Before is what the session's box was started with last, nil for none. One that runs
	// and is as this one would be stays.
	Before *Docker
	// Say tells the user of what takes a while and of what the box did, and Ended why the box
	// ended without being stopped.
	Say   func(string)
	Ended func(why string)
}

const (
	// boxPort is where programs in a box find the way out.
	boxPort = 3128
	// boxInstance labels what is of one data folder.
	boxInstance = "freeloop.instance"
	// boxWait is how long a container is given to start.
	boxWait = 2 * time.Minute
	// maxWatched is how many folders the watch looks after.
	maxWatched = 100_000
)

// boxHears is how long the watch may take to tell of what was done, as a box starts. Tests
// change it.
var boxHears = 10 * time.Second

// BoxProxy is the way out of a box, for ProxyEnv. It takes no password: only the box gets to it.
var BoxProxy = fmt.Sprintf("http://127.0.0.1:%d", boxPort)

// box is a running one, or a user's container that has a guard (DockerOptions.Keep); what says
// which, to the user.
type box struct {
	what   string
	digest string
	// stop ends both containers.
	stop context.CancelFunc
	end  sync.Once
	// ending is closed as soon as the box is to end, and unguarded when its guard has ended.
	ending, unguarded chan struct{}
	// given is what the watch reads.
	given chan []byte
	// halted is held while the keeper halts what runs in it.
	halted sync.RWMutex

	mu sync.Mutex
	// awaited are what the start waits for the watch to say, and early what the watch said of
	// itself meanwhile.
	awaited map[string]chan struct{}
	early   [][]string
	// keeper hears the watch once the box has started.
	keeper *keeper
	// say and ended are the user's, nil before the box has started, and ended when it is stopped.
	say, ended func(string)
	// left is why what runs in it could not be ended, once it is over.
	left error
}

func newBox(what, digest string, stop context.CancelFunc) *box {
	return &box{what: what, digest: digest, stop: stop, ending: make(chan struct{}), unguarded: make(chan struct{}), given: make(chan []byte, 8), awaited: map[string]chan struct{}{}}
}

func (b *box) running() bool {
	select {
	case <-b.ending:
		return false
	default:
		return true
	}
}

// itself is why a box is over whose container ended without FreeLoop.
func (b *box) itself() string {
	if b.what == "sandbox" {
		return "its container ended"
	}
	return "something other than FreeLoop stopped it"
}

// over is the end of a box: why, or "" when it is stopped. It is over when over returns, and
// what the box did past what it may do is undone.
func (b *box) over(why string) {
	b.end.Do(func() {
		close(b.ending)
		b.mu.Lock()
		k := b.keeper
		b.mu.Unlock()
		if k != nil {
			why = k.last(why)
		}
		b.stop()
		b.mu.Lock()
		say, ended := b.say, b.ended
		b.mu.Unlock()
		switch {
		case ended != nil:
			ended(why)
		case why != "" && say != nil:
			say("As the " + b.what + " ended: " + why + ".")
		}
	})
}

// hears has the box tell say and ended, or nobody.
func (b *box) hears(say, ended func(string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.say, b.ended = say, ended
}

// halt ends the box because it is not needed any more.
func (b *box) halt() {
	b.mu.Lock()
	b.ended = nil
	b.mu.Unlock()
	b.over("")
}

// await returns what is closed when the watch says what of path.
func (b *box) await(what, path string) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.waiting(what + " " + path)
}

func (b *box) waiting(for_ string) chan struct{} {
	if b.awaited[for_] == nil {
		b.awaited[for_] = make(chan struct{})
	}
	return b.awaited[for_]
}

// said takes a line of the guard's, and says whether it is the watch's.
func (b *box) said(line string) bool {
	var said []string
	if json.Unmarshal([]byte(line), &said) != nil || len(said) == 0 {
		return false
	}
	b.mu.Lock()
	k := b.keeper
	if k == nil {
		if slices.Contains([]string{"limit", "others", "shut"}, said[0]) {
			b.early = append(b.early, said)
		}
		c := b.waiting(strings.Join(append(said, "")[:2], " "))
		select {
		case <-c:
		default:
			close(c)
		}
	}
	b.mu.Unlock()
	if k != nil {
		k.hear(said)
	}
	return true
}

// tell gives the watch a line, unless it takes none any more.
func (b *box) tell(what any) {
	line, _ := json.Marshal(what)
	select {
	case b.given <- append(line, '\n'):
	case <-b.unguarded:
	case <-time.After(keepLast):
	}
}

// Boxed reports whether env is a box, which nothing that runs in it leaves.
func Boxed(env Environment) bool {
	d, ok := env.(*Docker)
	return ok && d.opts.Box != nil
}

// Agent is what starts the agent a box was made for.
func (d *Docker) Agent() string { return boxAgent }

// unhalted waits while a box's keeper has halted it, as Docker starts nothing in it then.
func (d *Docker) unhalted() {
	if d.box != nil {
		d.box.halted.RLock()
		defer d.box.halted.RUnlock()
	}
}

// Ended says that d is a box, or has a guard, and has ended.
func (d *Docker) Ended() bool { return d.box != nil && !d.box.running() }

// looks are the folders that are looked through for Names: those the box writes, but for a
// repository's own, where only what is read-only matters.
func (o *BoxOptions) looks() []string {
	if len(o.Names.Top)+len(o.Names.Deep) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(o.Confinement.Write), func(p string) bool { return slices.Contains(o.Confinement.Repositories, p) })
}

// startBox starts the box unless it runs, and returns what it did.
func (d *Docker) startBox(ctx context.Context) (string, error) {
	o := d.opts.Box
	uid, gid, err := d.boxUser(ctx)
	if err != nil {
		return "", err
	}
	building := func() {
		o.Say("Making the sandbox for this session's agent. That downloads up to 1 GB and takes a few minutes, once.")
	}
	building = sync.OnceFunc(building)
	guard, err := d.ensureImage(ctx, baseImage(o.Base, o.Relay), building)
	if err != nil {
		return "", err
	}
	id := ""
	if o.Image != "" {
		if id = d.imageID(ctx, o.Image); id == "" && !d.opts.NoNetwork {
			building()
			res, err := d.host.Exec(ctx, ExecSpec{Argv: d.cli("pull", "-q", o.Image), Timeout: boxBuild, Longest: boxBuild})
			if err == nil && (res.ExitCode != 0 || res.TimedOut) {
				err = errors.New(lastLines(res.Output, 4))
			}
			if err != nil {
				return "", fmt.Errorf("the sandbox's image %s could not be downloaded: %w", o.Image, err)
			}
			id = d.imageID(ctx, o.Image)
		}
	}
	image, err := d.ensureImage(ctx, agentImage(guard, o.Package, o.Image, id, uid, gid), building)
	if err != nil {
		if o.Image != "" {
			err = fmt.Errorf("%w (an image for the sandbox needs glibc and libstdc++, as Debian's and Ubuntu's have)", err)
		}
		return "", err
	}

	for _, dir := range o.Make {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("prepare %s: %w", dir, err)
		}
	}
	closed, empty, err := boxCovers(o.Cache)
	if err != nil {
		return "", err
	}
	c := o.Confinement
	for _, dir := range o.looks() {
		c.Protected = append(slices.Clip(c.Protected), d.host.submoduleGits(ctx, dir)...)
	}
	mounts, err := c.boxMounts(closed, empty)
	if err != nil {
		return "", err
	}
	args := d.boxArgs(image, uid, gid, mounts)
	// Windows takes no longer command.
	if runtime.GOOS == "windows" && len(strings.Join(args, " "))+2*len(args) > 32_000 {
		return "", fmt.Errorf("the sandbox would have to keep %d files and folders of this project as they are or in their place, which is more than Windows lets FreeLoop tell Docker", len(mounts))
	}
	watch := d.boxWatch(o, mounts)
	settings, _ := json.Marshal(watch)
	sum := sha256.Sum256(fmt.Appendf(nil, "%q %s", args, settings))
	digest := hex.EncodeToString(sum[:])
	if before := o.Before; before != nil && before.box != nil {
		if before.box.digest == digest && before.box.running() {
			d.box, o.Before = before.box, nil
			d.box.hears(o.Say, o.Ended)
			return "", nil
		}
		before.box.halt()
	}
	o.Before = nil
	remove, err := d.probe(&watch)
	if err != nil {
		return "", err
	}
	defer remove()
	d.removeBox(ctx, guardName(d.opts.Container), d.opts.Container)
	there := make(chan swept, 1)
	go func() {
		// What it does not get to is judged when it turns up.
		ctx, cancel := context.WithTimeout(ctx, sweepMost)
		defer cancel()
		there <- o.sweep(ctx)
	}()
	if err := d.runBox(ctx, args, d.guardArgs(o, guard, uid, gid), watch, digest); err != nil {
		d.stopBox(context.WithoutCancel(ctx))
		return "", err
	}
	if err := d.checkBox(ctx, []string{"exec", d.opts.Container, "/bin/sh"}, mounts, watch); err != nil {
		d.stopBox(context.WithoutCancel(ctx))
		return "", err
	}
	remove()
	d.box.hears(o.Say, o.Ended)
	k := newKeeper(d, d.box, o, guard, mounts, <-there)
	d.box.has(k)
	go k.run()
	return "the agent and its commands run in a container that has the project and nothing else of this computer", nil
}

// has gives the box its keeper, which hears what the watch says from now on.
func (b *box) has(k *keeper) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.keeper = k
	for _, said := range b.early {
		k.hear(said)
	}
}

// boxUser is who runs in a box: the user, so that what is written in the project is theirs.
// A Docker that runs without root has the user as its root, one that gives containers numbers
// of their own has nobody else who could be, and Windows has no such numbers.
func (d *Docker) boxUser(ctx context.Context) (uid, gid int, err error) {
	res, err := d.run(ctx, time.Minute, nil, "info", "--format", "{{.OSType}} {{json .SecurityOptions}}")
	if err != nil {
		return 0, 0, err
	}
	system, options, _ := strings.Cut(strings.TrimSpace(res.Output), " ")
	switch {
	case system != "linux":
		return 0, 0, errors.New("Docker runs Windows containers here, and the sandbox is a Linux one; switch Docker Desktop to Linux containers")
	case strings.Contains(options, "name=rootless"), strings.Contains(options, "name=userns"):
		return 0, 0, nil
	case runtime.GOOS == "windows":
		return 1000, 1000, nil
	}
	return os.Getuid(), os.Getgid(), nil
}

// boxCovers makes the folder and the file that are in a box in place of what it may not see.
func boxCovers(cache string) (closed, empty string, err error) {
	closed, empty = filepath.Join(cache, "closed"), filepath.Join(cache, "empty")
	if err := os.MkdirAll(closed, 0o755); err != nil {
		return "", "", fmt.Errorf("environment: %w", err)
	}
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		return "", "", fmt.Errorf("environment: %w", err)
	}
	return closed, empty, nil
}

func (d *Docker) volume(name, at string) string {
	return "type=volume,src=" + name + ",dst=" + at + ",volume-label=app=freeloop,volume-label=" + boxInstance + "=" + d.opts.Box.Instance
}

// homeVolume holds the home folder of a session's box, the agent's conversation in it. It
// goes with the session, and the box may come and go.
func homeVolume(container string) string { return container + "-home" }

func guardName(container string) string { return container + "-guard" }

// boxArgs is the docker run command line of a box.
func (d *Docker) boxArgs(image string, uid, gid int, mounts []boxMount) []string {
	o := d.opts.Box
	args := []string{
		"run", "-i", "--rm", "--init", "--pull", "never", "--name", d.opts.Container, "--label", "app=freeloop", "--label", boxInstance + "=" + o.Instance,
		"--hostname", "sandbox", "--add-host", "sandbox:127.0.0.1",
		"--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--pids-limit", "4096", "--shm-size", "1g",
		"--user", fmt.Sprintf("%d:%d", uid, gid), "--mount", d.volume(homeVolume(d.opts.Container), boxHome),
	}
	if o.Login != "" {
		args = append(args, "--mount", d.volume(o.Login, boxLogin))
	}
	for _, m := range mounts {
		args = append(args, "--mount", m.arg(d.Inside))
	}
	return append(args, "-w", d.Inside(d.Root()), "--entrypoint", "/bin/sh", image, "-c", "echo up; exec cat >/dev/null")
}

// boxScript runs one of the app's with python3. It comes with the command, so that an image
// made for an older version of the app does as well, and its name after it is for whoever
// looks at what runs.
func boxScript(name string) []string {
	text, _ := boxFiles.ReadFile("box/" + name)
	return []string{"-I", "-c", string(text), name}
}

// guardArgs is that of its guard, which has the folders the box writes to look at. A user's
// container has a network of its own, and its guard nothing to relay.
func (d *Docker) guardArgs(o *BoxOptions, image string, uid, gid int) []string {
	name, network := d.opts.Container, "none"
	does := []string{"--entrypoint", "python3", image}
	if d.opts.Box != nil {
		network = "container:" + name
		does = []string{"--entrypoint", "node", image, "/opt/freeloop/relay.js", fmt.Sprint(boxPort), "python3"}
	}
	does = append(does, boxScript("watch.py")...)
	args := []string{
		// Docker keeps what a container prints, and this one's output is the box's traffic.
		"run", "-i", "--rm", "--init", "--pull", "never", "--name", guardName(name), "--log-driver", "none",
		"--label", "app=freeloop", "--label", boxInstance + "=" + o.Instance,
		"--network", network, "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--pids-limit", "64",
		"--user", fmt.Sprintf("%d:%d", uid, gid),
	}
	for _, p := range o.Confinement.Write {
		args = append(args, "--mount", boxMount{at: p}.arg(d.Inside))
	}
	return append(args, does...)
}

// boxWatch is what watch.py is told.
type boxWatch struct {
	Roots []string `json:"roots"`
	// Kept are the files in them that are read-only or covered, and Held such folders, but for
	// one that others write.
	Kept []string `json:"kept"`
	Held []string `json:"held"`
	Top  []string `json:"top"`
	Deep []string `json:"deep"`
	Skip []string `json:"skip"`
	Dos  bool     `json:"dos"`
	Most int      `json:"most"`
	// At is a folder in which the start makes files for the watch to tell of.
	At string `json:"at"`
}

// boxWatch is that for a box with mounts, the same for the same: At is where probe makes the
// start's own folder.
func (d *Docker) boxWatch(o *BoxOptions, mounts []boxMount) boxWatch {
	w := boxWatch{
		Roots: []string{}, Kept: []string{}, Held: []string{}, Top: append([]string{}, o.Names.Top...), Deep: append([]string{}, o.Names.Deep...),
		Skip: InstalledDirs, Dos: runtime.GOOS == "windows", Most: maxWatched, At: d.Inside(d.Root()),
	}
	for _, p := range o.looks() {
		w.Roots = append(w.Roots, d.Inside(p))
	}
	for _, m := range mounts {
		if m.write || !slices.ContainsFunc(mounts, func(o boxMount) bool { return o.at != m.at && within(m.at, o.at) }) {
			continue
		}
		switch {
		case m.file:
			w.Kept = append(w.Kept, d.Inside(m.at))
			if filepath.Base(m.at) == "config" {
				w.At = d.Inside(filepath.Dir(m.at)) // where a file that is there for a moment disturbs nobody
			}
		case filepath.Base(m.at) == "worktrees" && slices.Contains(o.Confinement.Repositories, filepath.Dir(m.at)):
			// Git writes there for each session in a worktree, this one or another whose container
			// the watch hears of too.
		default:
			w.Held = append(w.Held, d.Inside(m.at))
		}
	}
	return w
}

// probe makes the folder that watch has At, and remove takes it away again, with what is in it.
// It is this start's alone: what looks after another box of the same project hears of it too.
func (d *Docker) probe(watch *boxWatch) (remove func(), err error) {
	at := filepath.Join(d.Outside(watch.At), ".freeloop-probe-"+rand.Text())
	if err := os.Mkdir(at, 0o700); err != nil {
		return nil, fmt.Errorf("environment: %w", err)
	}
	watch.At = d.Inside(at)
	return func() {
		// Windows may take a moment to see that nobody has it open any more.
		for try := 0; os.RemoveAll(at) != nil && try < 20; try++ {
			time.Sleep(50 * time.Millisecond)
		}
	}, nil
}

// runBox starts the two containers and waits until the way out is open and watched.
func (d *Docker) runBox(ctx context.Context, args, guardArgs []string, watch boxWatch, digest string) error {
	o := d.opts.Box
	live, stop := context.WithCancel(context.WithoutCancel(ctx))
	b := newBox("sandbox", digest, stop)
	d.box = b
	ctx, cancel := context.WithTimeout(ctx, boxWait)
	defer cancel()

	up, err := d.host.Spawn(live, SpawnSpec{Argv: d.cli(args...)})
	if err != nil {
		return err
	}
	started := make(chan struct{})
	go func() {
		out := bufio.NewReader(up.Stdout())
		if _, err := out.ReadString('\n'); err == nil {
			close(started)
		}
		io.Copy(io.Discard, out)
		up.Wait()
		b.over(b.itself())
	}()
	select {
	case <-started:
	case <-b.ending:
		return fmt.Errorf("the sandbox did not start: %s%s", lastLines(StderrAfterExit(up), 3), sharedHint(up.Stderr()))
	case <-ctx.Done():
		return fmt.Errorf("the sandbox did not start: %w", ctx.Err())
	}

	open := make(chan struct{})
	if err := d.runGuard(ctx, live, guardArgs, watch, func(guard Process) {
		o.Serve(struct {
			io.Reader
			io.WriteCloser
		}{guard.Stdout(), guard.Stdin()}, sync.OnceFunc(func() { close(open) }), b.given)
	}, open); err != nil {
		return err
	}
	return d.boxHome(ctx, false)
}

// runGuard starts the guard of d.box and waits until it watches, and until open is closed, nil
// for one that opens nothing. serve is at its other end for as long as it runs, and the box ends
// with it.
func (d *Docker) runGuard(ctx, live context.Context, args []string, watch boxWatch, serve func(guard Process), open <-chan struct{}) error {
	b := d.box
	b.tell(watch)
	guard, err := d.host.Spawn(live, SpawnSpec{Argv: d.cli(args...), Lines: b.said})
	if err != nil {
		return err
	}
	go func() {
		serve(guard)
		guard.Kill()
		guard.Wait()
		close(b.unguarded)
		b.over(strings.TrimSuffix("its guard ended: "+lastLines(guard.Stderr(), 2), ": "))
	}()
	for _, ready := range []<-chan struct{}{open, b.await("ready", "")} {
		if ready == nil {
			continue
		}
		select {
		case <-ready:
		case <-b.ending:
			return fmt.Errorf("the %s's guard did not start: %s%s", b.what, lastLines(StderrAfterExit(guard), 3), sharedHint(guard.Stderr()))
		case <-ctx.Done():
			return fmt.Errorf("the %s's guard did not start: %w", b.what, ctx.Err())
		}
	}
	return nil
}

// KeepLogin has the agent's other boxes know of a login, or the end of one, in this one: for
// when the user may have signed in or out here, or with signedIn just did.
func (d *Docker) KeepLogin(ctx context.Context, signedIn bool) error {
	if d == nil || d.opts.Box == nil || d.box == nil || !d.box.running() || len(d.opts.Box.LoginFiles) == 0 {
		return nil
	}
	return d.boxHome(ctx, signedIn)
}

// boxHome readies the home folder, which keeps what the agent wrote there in its last run.
func (d *Docker) boxHome(ctx context.Context, signedIn bool) error {
	o := d.opts.Box
	mine := ""
	if signedIn {
		mine = "mine"
	}
	res, err := d.host.Exec(ctx, ExecSpec{Argv: d.cli(slices.Concat([]string{"exec", d.opts.Container, "/bin/sh", "-euc", boxHomeScript, "sh", o.GitConfig, mine}, o.LoginFiles)...), Timeout: time.Minute})
	if err == nil && res.ExitCode != 0 {
		err = errors.New(lastLines(res.Output, 3))
	}
	if err != nil {
		return fmt.Errorf("the sandbox's home folder could not be prepared: %w", err)
	}
	return nil
}

// sharedHint says why Docker did not find a folder that is there.
func sharedHint(said string) string {
	if strings.Contains(said, "bind source path does not exist") {
		return ". Docker's virtual machine has only the folders its settings share with it; your home folder is one unless you changed that"
	}
	return ""
}

// boxHomeScript gives git the user's name, $1, and has each file of the agent's login lead to
// the folder all of its boxes have. An agent may write such a file anew or delete it, which
// replaces the link: the login is then as this box has it, unless another box has changed it
// since this one last saw it, and the one here is not known to be the newest ($2).
const boxHomeScript = `if [ -n "$1" ] && [ ! -e "$HOME/.config/git/config" ]; then
  mkdir -p "$HOME/.config/git"
  printf '%s' "$1" > "$HOME/.config/git/config"
fi
mine=$2
shift 2
for f; do
  kept="` + boxLogin + `/$f" own="$HOME/$f" seen="$HOME/.freeloop/$f" changed=
  mkdir -p "$(dirname "$kept")" "$(dirname "$own")" "$(dirname "$seen")"
  if [ -e "$kept" ] && [ -e "$seen" ]; then
    if [ "$kept" -nt "$seen" ] || [ "$seen" -nt "$kept" ]; then changed=1; fi
  elif [ -e "$kept" ] || [ -e "$seen" ]; then
    changed=1
  fi
  if [ ! -L "$own" ] && [ -f "$own" ] && [ -z "$changed" -o -n "$mine" ]; then
    new=$(mktemp "$kept.XXXXXX")
    cp -p "$own" "$new"
    mv -f "$new" "$kept"
  elif [ ! -L "$own" ] && [ ! -e "$own" ] && [ -z "$changed" ]; then
    rm -f "$kept"
  fi
  if [ -e "$kept" ]; then touch -r "$kept" "$seen"; else rm -f "$seen"; fi
  ln -sfn "$kept" "$own"
done`

// boxCheckScript prints what a program in the box can do: its privileges and routes, whether
// it sees the project, $1, and can write it, and which of the paths after $3 it can write
// though it must not, or see though it is covered, which those after "closed" are. For the
// watch to tell of, it makes a file in the folder $2, and where names have more than one
// spelling it opens one by another, that was made on this computer, and makes one by another
// of the folder's, $3.
const boxCheckScript = `cat /proc/self/status
while read -r name rest; do [ "$name" = Iface ] || echo "route: $name"; done < /proc/net/route
if [ -e /proc/net/ipv6_route ]; then
  while read -r a b c d e f g h i name; do [ "$name" = lo ] || echo "route: $name"; done < /proc/net/ipv6_route
fi
[ -z "$(ls -A "$1" 2>/dev/null)" ] || echo "project: seen"
if [ -w "$1" ]; then echo "project: written"; fi
if true > "$2/inside"; then echo "probe: made"; fi
for try in 1 2 3 4 5 6 7 8 9; do [ -f "$2/outside" ] && break; sleep 0.1; done
if [ -f "$2/OUTSIDE" ] && true < "$2/OUTSIDE"; then echo "alias: opened"; fi
if [ -d "$3" ] && true > "$3/around"; then echo "around: made"; fi
shift 3
for p; do
  if [ "$p" = closed ]; then closed=1; continue; fi
  if [ -w "$p" ]; then echo "open: $p"; fi
  if [ -n "$closed" ] && { [ -f "$p" ] && [ -s "$p" ] || [ -d "$p" ] && [ -n "$(ls -A "$p")" ]; }; then echo "open: $p"; fi
done
exit 0`

// checkBox refuses a box that does not hold: nothing runs in it then. run is the docker command
// for a shell in it, or for a user's container one of the app's that has the same mounts.
func (d *Docker) checkBox(ctx context.Context, run []string, mounts []boxMount, watch boxWatch) error {
	// Made here, it shows the watch whether it hears of what happens outside the box.
	if err := os.WriteFile(filepath.Join(d.Outside(watch.At), "outside"), nil, 0o600); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	around := path.Join(path.Dir(watch.At), strings.ToUpper(path.Base(watch.At)))
	args := slices.Concat(run, []string{"-c", boxCheckScript, "sh", d.Inside(d.Root()), watch.At, around})
	var closed []string
	for _, m := range mounts {
		if m.from != "" {
			closed = append(closed, d.Inside(m.at))
		} else if !m.write || m.linked {
			args = append(args, d.Inside(m.at))
		}
	}
	args = append(append(args, "closed"), closed...)
	res, err := d.host.Exec(ctx, ExecSpec{Argv: d.cli(args...), Timeout: time.Minute, SeparateStderr: true, MaxOutput: 1 << 20})
	if err != nil {
		return err
	}
	is := map[string][]string{}
	for line := range strings.SplitSeq(res.Output, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			is[k] = append(is[k], strings.TrimSpace(v))
		}
	}
	const refused = ", so nothing runs in it"
	it := "the " + d.box.what
	switch {
	case res.ExitCode != 0:
		return fmt.Errorf("%s could not be checked%s: %s", it, refused, lastLines(res.Stderr, 3))
	case strings.Trim(strings.Join(is["CapEff"], ""), "0") != "" || len(is["CapEff"]) != 1:
		return fmt.Errorf("%s's programs have privileges they must not have (%s)%s", it, is["CapEff"], refused)
	case !slices.Equal(is["NoNewPrivs"], []string{"1"}):
		return errors.New(it + "'s programs can gain privileges" + refused)
	case len(is["route"]) > 0:
		return fmt.Errorf("%s has a network of its own (%s)%s", it, strings.Join(is["route"], ", "), refused)
	case len(is["open"]) > 0:
		return fmt.Errorf("%s can reach %s, which it must not%s", it, is["open"][0], refused)
	case !slices.Contains(is["project"], "seen"):
		if entries, _ := os.ReadDir(d.Root()); len(entries) > 0 {
			return fmt.Errorf("%s cannot see %s; Docker's VM shares only some folders (Colima shares your home folder by default)", it, d.Root())
		}
	case !slices.Contains(is["project"], "written"):
		return fmt.Errorf("%s cannot write in %s; is it yours?", it, d.Root())
	case len(is["probe"]) == 0:
		return fmt.Errorf("%s cannot write in %s: %s", it, watch.At, lastLines(res.Stderr, 2))
	}
	type sign struct {
		told   <-chan struct{}
		unseen string
	}
	const changes = "what changes in this project's files"
	signs := []sign{{d.box.await("there", watch.At+"/inside"), changes}}
	if len(is["alias"]) > 0 {
		signs = append(signs, sign{d.box.await("opened", watch.At+"/OUTSIDE"), changes})
	}
	if len(is["around"]) > 0 {
		// Where each spelling of a folder's name is a folder of its own to the system in there,
		// what is read-only is so by one of them.
		signs = append(signs, sign{d.box.await("there", watch.At+"/around"), changes + " when a folder's name is written in another case"})
	}
	// Once it answers it has told of all that, and let go of the folder, which can be deleted
	// on Windows too.
	d.box.tell([]string{"now", "0"})
	select {
	case <-d.box.await("now", "0"):
	case <-time.After(boxHears):
	case <-d.box.ending:
		return errors.New(it + "'s guard ended")
	case <-ctx.Done():
		return ctx.Err()
	}
	for _, s := range append(signs, sign{d.box.await("now", "0"), changes}) {
		select {
		case <-s.told:
			continue
		default:
		}
		err := errors.New(it + "'s guard does not see " + s.unseen + refused)
		if s.unseen != changes && runtime.GOOS == "darwin" {
			err = fmt.Errorf("%w; have Docker share this Mac's folders through VirtioFS, a setting of Docker Desktop's and Rancher Desktop's, and of a Colima machine when it is made", err)
		}
		return err
	}
	return nil
}

// endRuns ends what runs in the container, at once when it is hard, and returns when nothing
// does any more, or why that cannot be said. A user's own is there again at the next start,
// with what the agent has in it.
func (d *Docker) endRuns(ctx context.Context, hard bool) error {
	name := d.opts.Container
	var err error
	if d.opts.Box != nil {
		err = d.removeBox(ctx, name)
	} else {
		if !hard {
			if _, err := d.run(ctx, time.Minute, nil, "stop", "-t", "2", name); err == nil {
				return nil
			}
		}
		_, err = d.run(ctx, time.Minute, nil, "kill", name)
	}
	if err == nil {
		return nil
	}
	// It may have ended by itself.
	res, asked := d.run(ctx, 20*time.Second, nil, "inspect", "-f", "{{.State.Status}}", name)
	switch state := strings.TrimSpace(res.Output); {
	case asked == nil && (state == "exited" || state == "created" || state == "dead"):
		return nil
	case asked == nil || res.TimedOut || ctx.Err() != nil:
		return err
	case strings.Contains(strings.ToLower(asked.Error()), "no such "), runtime.GOOS != "linux":
		return nil // where nobody answers for Docker, its virtual machine has ended
	}
	return err
}

// hasEnded says whether Docker says that nothing runs in the container any more.
func (d *Docker) hasEnded(ctx context.Context) bool {
	res, err := d.run(ctx, 20*time.Second, nil, "inspect", "-f", "{{.State.Status}}", d.opts.Container)
	if err != nil {
		said := strings.ToLower(err.Error())
		return strings.Contains(said, "no such object") || strings.Contains(said, "no such container")
	}
	return slices.Contains([]string{"exited", "removing", "dead"}, strings.TrimSpace(res.Output))
}

// removeBox removes a box's containers: with the guard's first, the box is over before.
func (d *Docker) removeBox(ctx context.Context, names ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return untilRemoved(ctx, func() error {
		_, err := d.run(ctx, time.Minute, nil, append([]string{"rm", "-f", "-v"}, names...)...)
		return err
	})
}

// untilRemoved calls rm, which removes containers, until they are gone. Docker removes a box
// by itself once what runs in it has ended, and its name and volumes are taken until it has.
func untilRemoved(ctx context.Context, rm func() error) error {
	for {
		err := rm()
		switch {
		case err != nil && strings.Contains(err.Error(), "already in progress"):
			select {
			case <-ctx.Done():
				return err
			case <-time.After(100 * time.Millisecond):
			}
		case err != nil && strings.Contains(err.Error(), "No such container"):
			return nil
		default:
			return err
		}
	}
}

// SweepBoxes finds what is left of the boxes of instance whose container is not one of has:
// containers a crash left halted, and the home folders of sessions that were deleted while
// Docker did not run. It returns what removes them, and nothing that came after them.
func SweepBoxes(ctx context.Context, instance string, has func(container string) bool) (remove func()) {
	docker, err := FindDocker()
	if err != nil {
		return func() {}
	}
	mine := []string{"--filter", "label=" + boxInstance + "=" + instance}
	var left [][]string
	names, _ := asksDocker(ctx, docker, append([]string{"ps", "-a", "--format", "{{.Names}}"}, mine...)...)
	for name := range strings.FieldsSeq(names) {
		if !has(strings.TrimSuffix(name, guardName(""))) {
			left = append(left, []string{"rm", "-f", "-v", name})
		}
	}
	names, _ = asksDocker(ctx, docker, append([]string{"volume", "ls", "--format", "{{.Name}}"}, mine...)...)
	for name := range strings.FieldsSeq(names) {
		if container, ok := strings.CutSuffix(name, homeVolume("")); ok && !has(container) {
			left = append(left, []string{"volume", "rm", name})
		}
	}
	return func() {
		for _, args := range left {
			asksDocker(ctx, docker, args...)
		}
	}
}

// loginPrefix starts the name of a volume that holds an agent's login.
const loginPrefix = "freeloop-login-"

// LoginVolume is the volume that holds agent's login for all of its boxes of instance.
func LoginVolume(agent, instance string) string { return loginPrefix + agent + "-" + instance }

// Logins are the agents that instance keeps a login for, or has a place for one. While
// Docker does not run there are none to see.
func Logins(ctx context.Context, instance string) []string {
	docker, err := FindDocker()
	if err != nil {
		return nil
	}
	names, _ := asksDocker(ctx, docker, "volume", "ls", "--format", "{{.Name}}", "--filter", "label="+boxInstance+"="+instance)
	var agents []string
	for name := range strings.FieldsSeq(names) {
		agent, ours := strings.CutPrefix(name, loginPrefix)
		if agent, whole := strings.CutSuffix(agent, "-"+instance); ours && whole {
			agents = append(agents, agent)
		}
	}
	return agents
}

// ForgetLogin ends agent's login in all of its boxes of instance, those that run too.
func ForgetLogin(ctx context.Context, agent, instance string) error {
	docker, err := FindDocker()
	if err != nil {
		return err
	}
	volume := LoginVolume(agent, instance)
	_, err = asksDocker(ctx, docker, "volume", "rm", volume)
	if err == nil {
		return nil
	}
	// Docker keeps a volume that a box has, whatever is in it.
	boxes, _ := asksDocker(ctx, docker, "ps", "-q", "--filter", "volume="+volume)
	for id := range strings.FieldsSeq(boxes) {
		if _, err = asksDocker(ctx, docker, "exec", id, "find", boxLogin, "-mindepth", "1", "-delete"); err == nil {
			return nil
		}
	}
	return err
}

// stopBox ends the box for good.
func (d *Docker) stopBox(ctx context.Context) error {
	if d.box != nil {
		d.box.halt()
	}
	return d.removeBox(ctx, guardName(d.opts.Container), d.opts.Container)
}
