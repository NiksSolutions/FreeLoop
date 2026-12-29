package environment

import (
	"path"
	"runtime"
	"strings"
)

// Opened is the file a program working in dir opens by name, absolute, for judging what an
// agent does by itself. It is that program's reading of the name, where Resolve is the app's
// own: a ~ is a name like any other, and a .. after a link leaves the folder the link leads
// to. It is false when more than dir decides it.
func Opened(dir, name string) (string, bool) {
	if farPaths {
		return openedOnWindows(dir, name)
	}
	return openedInside(runtime.GOOS, dir, name), true
}

// openedInside is Opened as a Mac and Linux read a name, on this computer or in a container
// on one that runs goos. dir is by its name on this computer, and the file by the container's.
func openedInside(goos, dir, name string) string {
	if !strings.HasPrefix(name, "/") {
		name = containerPath(goos, dir) + "/" + name
	}
	at := "/"
	for part := range strings.SplitSeq(name, "/") {
		switch part {
		case "", ".":
		case "..":
			// A link in a folder of this computer leads the container where it leads here.
			if here := hostPath(goos, at); goos != "windows" || here != at {
				at = containerPath(goos, realTarget(here))
			}
			at = path.Dir(path.Clean(at))
		default:
			at = path.Join(at, part)
		}
	}
	return at
}

// openedOnWindows is Opened for a name as Windows reads it. Windows takes a .. off a name
// before it looks at links, as cleaning the result does. \a.txt is at the top of dir's drive,
// and C:a.txt in whatever folder is current on its own.
func openedOnWindows(dir, name string) (string, bool) {
	slash := func(i int) bool { return i < len(name) && (name[i] == '\\' || name[i] == '/') }
	drive := func(p string) bool { return len(p) >= 2 && p[1] == ':' }
	switch {
	case slash(0) && slash(1), drive(name) && slash(2):
		return name, true
	case drive(name):
		return "", false
	case slash(0):
		if !drive(dir) {
			return "", false
		}
		return dir[:2] + name, true
	}
	return dir + `\` + name, true
}
