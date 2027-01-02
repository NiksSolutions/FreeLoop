//go:build linux

package linux

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// bwrapPaths are where bubblewrap is looked for: absolute, since a PATH the agent
// can influence must not choose what enforces the sandbox.
var bwrapPaths = []string{"/usr/bin/bwrap", "/bin/bwrap", "/usr/local/bin/bwrap"}

// maxPatternWalk bounds how many entries the sandbox looks through for what its path
// patterns match when a command starts: nested repositories, instruction files, what a
// deny rule names. A project bigger than that fails closed: its commands do not run.
// Only folders a pattern can match in are looked through (environment.WalkStarts).
var maxPatternWalk = 200_000

// Bubblewrap confines commands with bubblewrap on Linux (ENV-009, OQ-037), as Seatbelt
// does on macOS. Seatbelt allows by default and denies; bubblewrap builds what the
// command sees out of mounts, so the guarantees are kept another way:
//
//   - other programs: a private process namespace, so none can be seen, signalled or
//     read, and a new terminal session, so none can be fed input;
//   - files: the root read-only; the project, its caches and temp files writable;
//     the home folder emptied, with what may be read mounted back;
//   - sockets: /tmp, /var/tmp, /run and the home folder are fresh, so Docker's, the
//     SSH agent's, D-Bus's and the keyring's sockets are out of reach, and any other
//     program's socket is hidden too (sockets.go);
//   - network: always a namespace of its own, so the host's abstract sockets are out
//     of reach: none, or the sandbox's own loopback, or with all of it pasta's full
//     network. network says how each reaches this computer's loopback.
//
// What it cannot do is protect a path that does not exist when the command starts:
// only existing paths can be mounted read-only. Nor does a mount outlast its file. When
// something outside replaces one, as git config does with .git/config, the kernel takes
// the mount off in here too, and a command that still runs can write the new file, or read
// one that was hidden. The next command has its mounts again, and of what became of git's
// settings meanwhile the user is told (environment.lookover).
type Bubblewrap struct {
	// noPasta leaves pasta out even where it is installed, for tests of the
	// sandbox without it.
	noPasta bool
}

// Confine wraps argv in bwrap for c. An error means the command must not run.
func (b Bubblewrap) Confine(c environment.Confinement, argv []string) ([]string, error) {
	bwrap := firstFile(bwrapPaths)
	if bwrap == "" {
		return nil, errors.New("the sandbox needs bubblewrap: install the bubblewrap package")
	}
	n, err := b.network(c)
	if err != nil {
		return nil, err
	}
	args, err := bubblewrapArgs(c, n)
	if err != nil {
		return nil, err
	}
	out := append(append(append(slices.Clone(n.pasta), bwrap), args...), "--")
	return append(append(out, n.bridge...), argv...), nil
}

// bubblewrapArgs are bwrap's options for c with the network of n, in order: later mounts
// go on top.
func bubblewrapArgs(c environment.Confinement, n netPlan) ([]string, error) {
	if c.Home == "" || len(c.Write) == 0 {
		return nil, errors.New("a sandbox needs a home folder and a project")
	}
	a := []string{
		"--die-with-parent", "--new-session",
		"--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try",
	}
	// Never the host's network namespace, even for all of the network: that would
	// open the host's abstract sockets, X11's and D-Bus's among them, which no
	// mount can hide (security review, 2026-11-13).
	switch {
	case n.pasta != nil:
		// pasta's network namespace, whose loopback it serves. bwrap starts in it as
		// root of pasta's user namespace, which owns that network: as that, a command
		// could bring up pasta's interface and reach out through it. So the command
		// gets a user namespace of its own, as the user, with no capabilities.
		a = append(a, "--unshare-user", "--uid", strconv.Itoa(os.Getuid()), "--gid", strconv.Itoa(os.Getgid()), "--cap-drop", "ALL")
	default:
		a = append(a, "--unshare-net")
	}
	// Other programs' sockets the command would see (sockets.go). Those under a
	// folder mounted back go on top of it, below; the rest go first, so that what
	// is emptied or mounted next goes on top of them.
	a = append(a, "--ro-bind", "/", "/")
	var readOnly, readMounted []string
	type mount struct {
		path string
		args []string
	}
	var mounts, covers []mount
	for _, s := range socketCovers(shownSockets(hostSockets(), c.Home, append(slices.Clone(c.Write), c.Scratch...), c.Read)) {
		if s.dir {
			readOnly = append(readOnly, s.path)
		}
		if slices.ContainsFunc(c.Read, func(r string) bool { return within(s.path, r) }) {
			covers = append(covers, mount{s.path, s.args})
		} else {
			a = append(a, s.args...)
		}
	}

	a = append(a, "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp", "--tmpfs", "/run")
	// /var/run is usually a link to /run; a folder of its own gets emptied too.
	// /var/tmp is the other place for temp files and their sockets.
	for _, d := range []string{"/var/run", "/var/tmp"} {
		if isDir(d) {
			a = append(a, "--tmpfs", d)
		}
	}
	for _, d := range socketDirs {
		if isDir(d) {
			a = append(a, "--tmpfs", d)
			readOnly = append(readOnly, d)
		}
	}
	a = append(a, n.mounts...)
	a = append(a, "--tmpfs", c.Home)

	// What can be read and written, outer folders first so inner mounts go on top,
	// and a folder's sockets covered after it is mounted.
	for _, p := range c.Read {
		mounts = append(mounts, mount{p, []string{"--ro-bind", p, p}})
		readMounted = append(readMounted, p)
	}
	write := "--bind"
	if c.ReadOnly {
		write = "--ro-bind"
	}
	for _, p := range c.Write {
		mounts = append(mounts, mount{p, []string{write, p, p}})
		readMounted = append(readMounted, p)
	}
	for _, p := range c.Scratch {
		mounts = append(mounts, mount{p, []string{"--bind", p, p}})
		readMounted = append(readMounted, p)
	}
	mounts = append(mounts, covers...)
	slices.SortStableFunc(mounts, func(x, y mount) int { return depth(x.path) - depth(y.path) })
	for _, m := range mounts {
		if environment.Exists(m.path) {
			a = append(a, m.args...)
		}
	}

	walked, err := c.Walk(append(append(append([]string{}, c.Write...), c.Scratch...), c.Read...), maxPatternWalk, nil)
	if err != nil {
		return nil, err
	}
	// A folder mounted on itself cannot be renamed or removed (EBUSY), and what is
	// inside stays writable: .git cannot be moved aside, edited and moved back. In a
	// read-only sandbox the mount is read-only too: a read-write one reopened .git to
	// plan mode's commands (security audit, 2026-12-14).
	bind := "--bind"
	if c.ReadOnly {
		bind = "--ro-bind"
	}
	stay := slices.Concat(c.NoMove, walked.NoMove, c.AboveLinked())
	// A folder to write that is in one of these is mounted once more, and outer ones come
	// first: one mounted later is on top of those in it.
	for _, p := range c.Write {
		if slices.ContainsFunc(stay, func(s string) bool { return p != s && within(p, s) }) {
			stay = append(stay, p)
		}
	}
	slices.SortStableFunc(stay, func(x, y string) int { return depth(x) - depth(y) })
	for _, p := range stay {
		if isDir(p) {
			a = append(a, bind, p, p)
		}
	}
	// Installed packages that other projects have too, and on top of a whole folder of them the
	// caches that tools keep in there.
	for _, l := range c.Linked {
		for _, p := range l.ReadOnly {
			if environment.Exists(p) {
				a = append(a, "--ro-bind", p, p)
			}
		}
		for _, p := range l.Caches {
			if isDir(p) {
				a = append(a, bind, p, p)
			}
		}
	}
	// Never written: read-only on top of the project.
	for _, p := range append(slices.Clone(c.Protected), walked.Protected...) {
		if environment.Exists(p) {
			a = append(a, "--ro-bind", p, p)
		}
	}
	// Neither read nor written: an empty folder or file in its place. Under the home
	// folder only what was mounted back is there to hide.
	mounted := func(p string) bool {
		return slices.ContainsFunc(readMounted, func(m string) bool { return within(p, m) })
	}
	for _, p := range append(slices.Clone(c.NoAccess), walked.NoAccess...) {
		if within(p, c.Home) && !mounted(p) {
			continue
		}
		switch {
		case isDir(p):
			a = append(a, "--tmpfs", p)
			readOnly = append(readOnly, p)
		case environment.Exists(p):
			a = append(a, "--ro-bind", "/dev/null", p)
		}
	}
	for _, p := range c.ReadAlways {
		if environment.Exists(p) {
			a = append(a, "--ro-bind", p, p)
		}
	}
	// Last, so the folders the mounts above needed could be made in them: nothing is
	// written to the emptied home folder or a hidden one, which would seem to work and
	// then be gone, and would let a command create the probe the self-test looks for.
	for _, p := range append(readOnly, c.Home) {
		a = append(a, "--remount-ro", p)
	}
	return a, nil
}

// within reports whether p is dir or inside it.
func within(p, dir string) bool {
	p, dir = filepath.Clean(p), filepath.Clean(dir)
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

func depth(p string) int { return strings.Count(filepath.Clean(p), string(filepath.Separator)) }

func isDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}
