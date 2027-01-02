package environment

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// A package manager can give a project its packages as hard links into a store that all of the
// user's projects share, as pnpm and Bun do on Linux and Windows and uv does on Windows. What a
// command writes to such a file it writes in the store, and so in every project. That is why a
// sandbox has these packages read-only (Confinement.Linked), and only them: builds and tests
// keep their caches beside them, in node_modules/.cache or .vite, which have to go on working.
//
// They are looked for when the sandbox is set up. What is linked in later is not read-only until
// it is set up again, but for what comes into a folder that is read-only already.

const (
	// mostLinked is how many packages are read-only one by one. With more, the folders that hold
	// the most are as a whole: Linux's sandbox makes its mounts anew for every command, and a
	// command that makes a container cannot be long on Windows. Of these folders there are no
	// more than mostLinkedIn.
	mostLinked   = 50
	mostLinkedIn = 100
	// filesLooked is how many files of a package are looked at. A manager links them all or
	// none, but for a few that it writes itself, such as Python's RECORD.
	filesLooked = 10
	// ownStore is the store pnpm makes in a project where it can link into no other, as in a
	// sandbox. No other project has what is in there.
	ownStore = ".pnpm-store"
)

// linkedStores are the folders in a node_modules in which pnpm, Bun, Deno and Yarn have all of
// its packages, and nothing else.
var linkedStores = []string{".pnpm", ".bun", ".deno", ".store"}

// usualCaches are the folders that tools make for themselves in a node_modules: webpack and
// Babel, Vite, Vitest, TypeScript as Vite's templates set it up, Astro and Nitro. Vite, for one,
// builds nothing where it cannot make its own.
var usualCaches = []string{".cache", ".vite", ".vite-temp", ".vitest-cache", ".tmp", ".astro", ".nitro"}

// LinkedPackages are the installed packages in one folder whose files other projects have too.
type LinkedPackages struct {
	// In is the folder, such as a node_modules. ReadOnly are the packages in it, a folder or a
	// file each, or In itself when Whole.
	In       string
	ReadOnly []string
	Whole    bool
	// Caches are the folders in one that is Whole which tools go on writing: what they made for
	// themselves, and the usual ones (usualCaches).
	Caches []string
}

// FindLinked looks for linked packages in the folders c writes, and all says that it got to
// every one. In a node_modules that is Whole it makes the usual caches that are not there yet,
// as no tool can make its own in there then.
func (c Confinement) FindLinked() (out []LinkedPackages, all bool) {
	l := linkLook{write: c.Write, left: maxBoxWalk}
	var roots []string
	for _, p := range c.Write {
		if !slices.Contains(c.Repositories, p) {
			roots = append(roots, filepath.ToSlash(p))
		}
	}
	for _, root := range Outermost(roots) {
		l.root, l.own = filepath.FromSlash(root), nil
		l.folder(l.root, nil)
	}
	all = l.left > 0
	found := slices.DeleteFunc(l.found, func(in *LinkedPackages) bool { return len(in.ReadOnly) == 0 })
	if len(found) > mostLinkedIn {
		found, all = found[:mostLinkedIn], false
	}
	for {
		n, most := 0, &LinkedPackages{}
		for _, in := range found {
			n += len(in.ReadOnly)
			if len(in.ReadOnly) > len(most.ReadOnly) {
				most = in
			}
		}
		if n <= mostLinked || len(most.ReadOnly) < 2 {
			break
		}
		most.Whole, most.ReadOnly = true, []string{most.In}
	}
	for _, in := range found {
		if in.Whole {
			in.makeCaches()
		} else {
			in.Caches = nil
		}
		out = append(out, *in)
	}
	return out, all
}

// linkedPackage reports a file of an installed package that has another name elsewhere, in a
// package manager's store and so in other projects.
func linkedPackage(p string) bool {
	installed := func(dir string) bool {
		return slices.ContainsFunc(InstalledDirs, func(n string) bool { return FoldPath(n) == FoldPath(filepath.Base(dir)) })
	}
	if !slices.ContainsFunc(outer(p), installed) {
		return false
	}
	_, names := fileNames(p)
	return names > 1
}

// makeCaches makes those of the usual caches that a node_modules does not have yet.
func (l *LinkedPackages) makeCaches() {
	if FoldPath(filepath.Base(l.In)) != "node_modules" {
		return
	}
	for _, name := range usualCaches {
		if at := filepath.Join(l.In, name); !slices.Contains(l.Caches, at) && os.Mkdir(at, 0o755) == nil {
			l.Caches = append(l.Caches, at)
		}
	}
}

// AboveLinked are the folders that what is in Linked is in, up to those in Write, which keep
// their place: a package moved with one would have another path, and the next command could
// write it there.
func (c Confinement) AboveLinked() (out []string) {
	readOnly := func(dir string) bool {
		return slices.ContainsFunc(c.Linked, func(l LinkedPackages) bool {
			return slices.ContainsFunc(l.ReadOnly, func(p string) bool { return within(dir, p) })
		})
	}
	for _, l := range c.Linked {
		for _, p := range l.ReadOnly {
			for _, dir := range outer(p) {
				if !slices.ContainsFunc(c.Write, func(w string) bool { return dir != w && within(dir, w) }) {
					break
				}
				if !readOnly(dir) && !slices.Contains(out, dir) {
					out = append(out, dir)
				}
			}
		}
	}
	return out
}

// linkLook is one look for linked packages.
type linkLook struct {
	found []*LinkedPackages
	// left is how many more files and folders it looks at.
	left int
	// write are the folders the sandbox writes, root is the one of them it is in, and own are
	// the files in the store there (ownStore), nil until one is asked for.
	write []string
	root  string
	own   map[fileID]bool
}

// fileID tells a file from every other on this computer.
type fileID [2]uint64

// read is what is in dir, nothing once it has looked at too much.
func (l *linkLook) read(dir string) []os.DirEntry {
	if l.left <= 0 {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	l.left -= len(entries) + 1
	return entries
}

// folder looks for folders of installed packages in dir, which is the project's own, or in a
// Python environment, venv: there a package can have files beside site-packages too, such as a
// program.
func (l *linkLook) folder(dir string, venv *LinkedPackages) {
	for _, e := range l.read(dir) {
		at := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			if venv != nil && l.linked(at) {
				venv.ReadOnly = append(venv.ReadOnly, at)
			}
			continue
		}
		switch name := FoldPath(e.Name()); {
		case name == ".git" || name == ownStore:
		case !slices.ContainsFunc(InstalledDirs, func(n string) bool { return FoldPath(n) == name }),
			// The session's own folder may be in one that someone named vendor, and is no package.
			slices.ContainsFunc(l.write, func(w string) bool { return within(w, at) }):
			l.folder(at, venv)
		default:
			in := &LinkedPackages{In: at}
			l.found = append(l.found, in)
			if name == ".venv" || name == "venv" {
				l.folder(at, in)
			} else {
				l.packages(at, in)
			}
		}
	}
}

// packages looks at the packages in dir, which is in.In or a folder in it.
func (l *linkLook) packages(dir string, in *LinkedPackages) {
	node := FoldPath(filepath.Base(dir)) == "node_modules"
	for _, e := range l.read(dir) {
		name, at, linked := e.Name(), filepath.Join(dir, e.Name()), false
		switch {
		case !e.IsDir():
			linked = l.linked(at) // a Python module can be one file
		case node && slices.Contains(linkedStores, name):
			linked = l.store(at)
		case node && name[0] == '.':
			if name != ".bin" && len(in.Caches) < mostLinked {
				in.Caches = append(in.Caches, at)
			}
		case node && name[0] == '@':
			l.packages(at, in)
		default:
			// One that was copied, as those are that a script still writes, can have others in it.
			if linked = l.looksLinked(at); !linked {
				l.packages(filepath.Join(at, "node_modules"), in)
			}
		}
		if linked {
			in.ReadOnly = append(in.ReadOnly, at)
		}
	}
}

// store reports linked packages in dir, one of linkedStores, and looks no further than the first.
func (l *linkLook) store(dir string) bool {
	for _, e := range l.read(dir) {
		if !e.IsDir() {
			continue
		}
		at, in := filepath.Join(dir, e.Name()), &LinkedPackages{}
		if l.looksLinked(at) {
			return true
		}
		if l.packages(filepath.Join(at, "node_modules"), in); len(in.ReadOnly) > 0 {
			return true
		}
	}
	return false
}

// looksLinked looks at a few files of the package in dir.
func (l *linkLook) looksLinked(dir string) (linked bool) {
	if l.linked(filepath.Join(dir, "package.json")) {
		return true
	}
	files := 0
	filepath.WalkDir(dir, func(at string, e fs.DirEntry, err error) error {
		l.left--
		switch {
		case err != nil || at == dir:
		case e.IsDir() && e.Name() == "node_modules":
			return fs.SkipDir // other packages
		case !e.IsDir():
			files++
			linked = l.linked(at)
		}
		if linked || files == filesLooked || l.left <= 0 {
			return fs.SkipAll
		}
		return nil
	})
	return linked
}

// linked reports a file that has another name elsewhere than in a store of the project's own.
func (l *linkLook) linked(p string) bool {
	id, names := fileNames(p)
	if names < 2 {
		return false
	}
	if l.own == nil {
		l.own = map[fileID]bool{}
		filepath.WalkDir(filepath.Join(l.root, ownStore), func(at string, e fs.DirEntry, err error) error {
			if l.left--; l.left <= 0 {
				return fs.SkipAll
			}
			if err == nil && !e.IsDir() {
				stored, _ := fileNames(at)
				l.own[stored] = true
			}
			return nil
		})
	}
	return !l.own[id]
}
