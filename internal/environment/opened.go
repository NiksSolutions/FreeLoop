package environment

import (
	"path/filepath"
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
	if !strings.HasPrefix(name, "/") {
		name = dir + "/" + name
	}
	at := "/"
	for _, part := range strings.Split(name, "/") {
		switch part {
		case "", ".":
		case "..":
			at = filepath.Dir(realTarget(at))
		default:
			at = filepath.Join(at, part)
		}
	}
	return at, true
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
