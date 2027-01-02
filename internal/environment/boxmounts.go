package environment

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// A box has of this computer what its confinement names, as mounts (ENV-012).

const (
	// maxBoxWalk is how many files are looked through for what to mount read-only.
	maxBoxWalk = 1_000_000
	// maxBoxMounts bounds what Docker is asked to mount.
	maxBoxMounts = 2000
)

// boxMount is a file or folder of this computer that a box has, under the name it has here.
type boxMount struct {
	at string
	// from is what is there instead, for what the box is not to see; "" for at itself.
	from  string
	write bool
	// file says it is no folder.
	file bool
	// linked says that at holds installed packages whose files other projects have too
	// (Confinement.Linked), which the box has read-only. write is true all the same, or the watch
	// would go into every folder in there. unwatched is a mount that is there for such packages
	// alone: nothing looks after it, as no program goes by what it is of.
	linked, unwatched bool
	// is what was there when the mounts were worked out, identified.
	is os.FileInfo
}

// identified has fi, which is from os.Stat or os.Lstat, know which file it is of. On Windows Go
// looks that up when os.SameFile first asks, by the name, which may be another file's by then.
func identified(fi os.FileInfo, err error) (os.FileInfo, error) {
	if err == nil {
		os.SameFile(fi, fi)
	}
	return fi, err
}

// boxMounts are what a box has for c. closed and empty are a folder and a file with nothing in
// them, which cover what it is not to see. What does not exist cannot be mounted: the watch
// over the box is there for that.
func (c Confinement) boxMounts(closed, empty string) ([]boxMount, error) {
	if len(c.Write) == 0 {
		return nil, errors.New("a sandbox needs a project")
	}
	at := map[string]boxMount{}
	for _, p := range c.Write {
		fi, err := identified(os.Stat(p))
		if err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", p)
		}
		at[p] = boxMount{at: p, write: true, is: fi}
	}
	// writable is the innermost folder with p in it that the box writes, "" for none.
	writable := func(p string) string {
		found := ""
		for _, w := range c.Write {
			if p != w && within(p, w) && len(w) > len(found) {
				found = w
			}
		}
		return found
	}
	// real is p without a link in it, when that is still in a folder the box writes: Docker
	// follows a link when it mounts, and one of a repository's may lead anywhere. A link that
	// leads out of these folders leads nowhere in the box.
	real := func(p string) (string, os.FileInfo, bool) {
		p, err := filepath.EvalSymlinks(p)
		if err != nil || writable(p) == "" {
			return "", nil, false
		}
		fi, err := identified(os.Lstat(p))
		return p, fi, err == nil
	}
	walked, err := c.Walk(slices.Concat(c.Write, c.Read), maxBoxWalk, InstalledDirs)
	if err != nil {
		return nil, err
	}
	// A folder mounted on itself keeps its place: moved aside, edited and moved back, .git
	// would have another config.
	for _, p := range slices.Concat(c.NoMove, walked.NoMove) {
		if p, fi, ok := real(p); ok && fi.IsDir() {
			if _, there := at[p]; !there {
				at[p] = boxMount{at: p, write: true, is: fi}
			}
		}
	}
	for _, p := range slices.Concat(c.Protected, walked.Protected, bareRepositories(walked.Protected)) {
		// A folder the box writes that is in a protected one is mounted on top of it.
		if p, fi, ok := real(p); ok && !slices.Contains(c.Write, p) {
			at[p] = boxMount{at: p, file: !fi.IsDir(), is: fi}
		}
	}
	for _, p := range slices.Concat(c.Read, c.ReadAlways) {
		fi, err := os.Stat(p)
		if _, there := at[p]; there || err != nil || writable(p) != "" {
			continue
		}
		// Read-only holds for a file, and not for what listens at a socket, such as Docker.
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is no folder or file, and a program could get out of the sandbox through it; take it off the environment's list", p)
		}
		at[p] = boxMount{at: p, file: !fi.IsDir()}
	}
	// The box runs as the user and could open a folder that they closed. On a Mac and on
	// Windows so does what hands Docker the folders, and nothing gets in there or on it.
	if runtime.GOOS != "linux" {
		walked.Closed = nil
	}
	for _, p := range slices.Concat(c.NoAccess, walked.NoAccess, walked.Closed) {
		fi, err := identified(os.Lstat(p))
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		for _, m := range slices.Concat(c.Write, c.Read) {
			if within(m, p) {
				return nil, fmt.Errorf("%s is closed to every session, and %s is in it", p, m)
			}
			if within(p, m) {
				at[p] = boxMount{at: p, from: map[bool]string{true: closed, false: empty}[fi.IsDir()], file: !fi.IsDir(), is: fi}
			}
		}
	}
	// covered reports what is in a folder that is read-only or closed, which holds for all in
	// it but for a folder the box writes there. What is closed is so only by another such.
	covered := func(p string, closed bool) bool {
		for _, dir := range outer(p) {
			if slices.Contains(c.Write, dir) {
				return false
			}
			if m, there := at[dir]; there && !m.write && (m.from != "" || !closed) {
				return true
			}
		}
		return false
	}
	// What is above a file or folder that is read-only keeps its place too: another folder put
	// there would bring its own, a repository with settings for git, say, which no mount is on.
	// Not above one that is read-only for its name alone: packages with an AGENTS.md each are
	// common, and nothing could be renamed from one into another. The watch tells of those.
	for _, p := range slices.Collect(maps.Keys(at)) {
		if at[p].write || slices.Contains(walked.Named, p) {
			continue
		}
		for _, dir := range outer(p) {
			if writable(dir) == "" || covered(dir, false) {
				break
			}
			if _, there := at[dir]; there {
				continue
			}
			if fi, err := identified(os.Lstat(dir)); err == nil && fi.IsDir() {
				at[dir] = boxMount{at: dir, write: true, is: fi}
			}
		}
	}
	// Packages that other projects have too, the caches among them, which Docker mounts on top,
	// and the folders above them, to keep their place.
	forLinked := func(p string, linked bool) {
		p, fi, ok := real(p)
		if !ok || slices.Contains(c.Write, p) || covered(p, false) {
			return
		}
		m, there := at[p]
		if !there {
			m = boxMount{at: p, write: true, file: !fi.IsDir(), is: fi, unwatched: true}
		}
		m.linked = m.linked || linked
		at[p] = m
	}
	for _, l := range c.Linked {
		for _, p := range l.ReadOnly {
			forLinked(p, true)
		}
		for _, p := range l.Caches {
			forLinked(p, false)
		}
	}
	for _, p := range c.AboveLinked() {
		forLinked(p, false)
	}
	var out []boxMount
	for p, m := range at {
		// One that is only to keep its place does so in a read-only one, and as a mount of its
		// own it would be there to write.
		if slices.Contains(c.Write, p) || !covered(p, m.from != "") {
			out = append(out, m)
		}
	}
	if len(out) > maxBoxMounts {
		return nil, fmt.Errorf("the sandbox would have to keep %d files and folders of this project as they are or in their place, more than the %d it can", len(out), maxBoxMounts)
	}
	slices.SortFunc(out, func(a, b boxMount) int { return strings.Compare(a.at, b.at) })
	return out, nil
}

// bareRepositories are what else is to be read-only in the bare repositories whose HEAD is
// among protected: what decides which programs git runs there.
func bareRepositories(protected []string) []string {
	var out []string
	for _, p := range protected {
		if dir := filepath.Dir(p); FoldPath(filepath.Base(p)) == "head" && LooksBare(dir) {
			for _, name := range []string{"commondir", "config", "config.worktree", "hooks"} {
				out = append(out, filepath.Join(dir, name))
			}
		}
	}
	return out
}

// within reports whether p is dir or inside it, both as they are spelled.
func within(p, dir string) bool {
	return below(filepath.ToSlash(p), filepath.ToSlash(dir))
}

// outer are the folders p is in, from the innermost.
func outer(p string) []string {
	var out []string
	for dir := filepath.Dir(p); dir != p; p, dir = dir, filepath.Dir(dir) {
		out = append(out, dir)
	}
	return out
}

// arg is the mount for docker run's --mount, whose value is a line of CSV.
func (m boxMount) arg(inside func(string) string) string {
	from := m.from
	if from == "" {
		from = m.at
	}
	fields := []string{"type=bind", "src=" + from, "dst=" + inside(m.at)}
	if !m.write || m.linked {
		fields = append(fields, "readonly")
	}
	for i, f := range fields {
		if strings.ContainsAny(f, "\",\r\n") {
			fields[i] = `"` + strings.ReplaceAll(f, `"`, `""`) + `"`
		}
	}
	return strings.Join(fields, ",")
}
