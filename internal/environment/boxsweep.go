package environment

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"
)

// The watch beside a box tells at once of what the box does to its folders, and there is what
// it does not see: folders past the number the system watches, what is in installed code, a
// folder it may not read. So the keeper also looks through all of them from time to time, on
// this computer, and once more when the box has ended (ENV-012).

const (
	// sweepOften is how often it does where the watch does not see every folder, and sweepLeast
	// how often at least.
	sweepOften = 5 * time.Second
	sweepLeast = 2 * time.Minute
	// sweepMost is how long somebody waits for it: at a box's start and its end.
	sweepMost = 30 * time.Second
)

// Variables for the tests, which wait less.
var (
	// sweepEvery is how often it does else. It is to take no more than a fiftieth of the time.
	sweepEvery = 30 * time.Second
	// shutFor is how long a folder may be closed to the app: a project's tests may make one
	// for a moment.
	shutFor = 10 * time.Second
)

// shutMost is how many folders may be closed at a time.
const shutMost = 100

// stamp tells that a file is not as it was; zero is for none.
type stamp struct {
	mode              uint64
	size              int64
	modified, changed int64
}

// swept is what a sweep found: files and folders that other programs go by, and folders that
// it could not look into.
type swept struct {
	names, shut []string
	took        time.Duration
	// cut says that it did not get to all of them.
	cut bool
}

// sweep looks through the folders the box writes, and through installed code last, where only
// repositories matter. What it has not seen when ctx ends it leaves out.
func (o *BoxOptions) sweep(ctx context.Context) swept {
	began := time.Now()
	type folder struct {
		at             string
		top, installed bool
	}
	var todo, later []folder
	for _, r := range o.looks() {
		todo = append(todo, folder{at: r, top: true})
	}
	fold := func(names []string) []string {
		out := make([]string, len(names))
		for i, n := range names {
			out[i] = FoldPath(n)
		}
		return out
	}
	top, deep, skip := fold(o.Names.Top), fold(o.Names.Deep), fold(InstalledDirs)
	var out swept
	for len(todo)+len(later) > 0 && ctx.Err() == nil {
		if len(todo) == 0 {
			todo, later = later, nil
		}
		f := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		entries, err := os.ReadDir(f.at)
		// A path may also be longer than this system opens. Then no other program opens a file
		// there either, and one moved out of there is seen where it arrives.
		if errors.Is(err, fs.ErrPermission) {
			out.shut = append(out.shut, f.at)
		}
		for _, e := range entries {
			name, at := FoldPath(e.Name()), filepath.Join(f.at, e.Name())
			switch {
			case name == ".git", name == "head":
				out.names = append(out.names, at)
			case f.installed:
			case slices.Contains(deep, name), f.top && slices.ContainsFunc(top, func(p string) bool { ok, _ := path.Match(p, name); return ok }):
				out.names = append(out.names, at)
			}
			if !e.IsDir() || name == ".git" {
				continue
			}
			if installed := f.installed || slices.Contains(skip, name); installed && !f.installed {
				later = append(later, folder{at: at, installed: true})
			} else {
				todo = append(todo, folder{at: at, installed: installed})
			}
		}
	}
	out.took, out.cut = time.Since(began), len(todo)+len(later) > 0
	return out
}

// installed reports a path in code that was installed into a folder the box writes.
func (k *keeper) installed(p string) bool {
	for _, r := range k.roots {
		if within(p, r.at) {
			return slices.ContainsFunc(outer(p), func(dir string) bool {
				return within(dir, r.at) && slices.ContainsFunc(InstalledDirs, func(n string) bool { return FoldPath(n) == FoldPath(filepath.Base(dir)) })
			})
		}
	}
	return false
}

// sweeps sees to what the last sweep found, and has the next one begin when it is time.
func (k *keeper) sweeps(ctx context.Context) {
	select {
	case found := <-k.found:
		k.swept, k.took.sweep = time.Now(), found.took
		k.foundAll(found)
	default:
	}
	if k.swept.IsZero() || time.Since(k.swept) < ease(cmp.Or(k.every, sweepEvery), 50*k.took.sweep, sweepLeast) {
		return
	}
	k.swept = time.Time{} // until it is through
	go func() {
		found := k.o.sweep(ctx)
		if ctx.Err() == nil {
			k.found <- found
			k.awake()
		}
	}()
}

func (k *keeper) foundAll(found swept) {
	for _, p := range found.names {
		k.todo = append(k.todo, []string{"found", p})
	}
	for _, p := range found.shut {
		k.closed(p)
	}
	if found.cut && k.over {
		k.unseen()
	}
}

// closed notes a folder that the app cannot look into. One that was closed when the box
// started is closed to the box as well.
func (k *keeper) closed(p string) {
	if _, known := k.shut[p]; !known && !k.wasShut[p] && mine(p) {
		k.shut[p] = time.Now()
	}
}

// opens looks at the folders that were closed again.
func (k *keeper) opens() {
	for p, since := range k.shut {
		_, err := os.ReadDir(p)
		switch {
		case !errors.Is(err, fs.ErrPermission):
			delete(k.shut, p)
			if err == nil && !k.swept.IsZero() {
				k.swept = time.Unix(0, 0) // for what is in it
			}
		case k.over || time.Since(since) > shutFor || len(k.shut) > shutMost:
			delete(k.shut, p)
			k.finds(p, "the folder "+k.short(p)+" was closed, and FreeLoop cannot see what is in it. Look at it before you use it")
		}
	}
}
