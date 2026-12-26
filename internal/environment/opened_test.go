package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A program opens a name from the folder it works in, on each system in that system's way: a
// .. after a link leaves the folder the link leads to on macOS and Linux, and is taken off the
// name first on Windows.
func TestOpenedIsWhereAProgramOpensAName(t *testing.T) {
	if farPaths {
		t.Skip("a Mac's and Linux's names")
	}
	root, elsewhere := Canonical(t.TempDir()), Canonical(t.TempDir())
	os.MkdirAll(filepath.Join(elsewhere, "deep"), 0o755)
	os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	if err := os.Symlink(filepath.Join(elsewhere, "deep"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"a.txt":                 root + "/a.txt",
		"./sub//a.txt":          root + "/sub/a.txt",
		"sub/../a.txt":          root + "/a.txt",
		"~/a.txt":               root + "/~/a.txt",
		"~":                     root + "/~",
		`C:\a.txt`:              root + `/C:\a.txt`,
		"link/../a.txt":         elsewhere + "/a.txt",
		root + "/link/../a.txt": elsewhere + "/a.txt",
		// More than any path has: the top stays the top.
		"link/" + strings.Repeat("../", 40): "/",
		"/etc/../a.txt":                     filepath.Dir(realTarget("/etc")) + "/a.txt",
		"/":                                 "/",
	} {
		want = filepath.Clean(want)
		if got, ok := Opened(root, name); got != want || !ok {
			t.Errorf("%s opens %s, %v; want %s", name, got, ok, want)
		}
	}
}

// Windows's reading of a name is tested on every system.
func TestOpenedOnWindows(t *testing.T) {
	for _, c := range []struct{ dir, name, want string }{
		{`C:\repo`, `a.txt`, `C:\repo\a.txt`},
		{`C:\repo`, `sub/a.txt`, `C:\repo\sub/a.txt`},
		{`C:\repo`, `~/a.txt`, `C:\repo\~/a.txt`},
		{`C:\repo`, `D:\a.txt`, `D:\a.txt`},
		{`C:\repo`, `d:/a.txt`, `d:/a.txt`},
		{`C:\repo`, `\\server\share\a.txt`, `\\server\share\a.txt`},
		{`C:\repo`, `//server/share/a.txt`, `//server/share/a.txt`},
		// At the top of the folder's drive, outside the project.
		{`C:\repo`, `\Users\me\a.txt`, `C:\Users\me\a.txt`},
		{`C:\repo`, `/a.txt`, `C:/a.txt`},
		// In a folder only the program knows.
		{`C:\repo`, `C:a.txt`, ``},
		{`C:\repo`, `D:`, ``},
		{`\\server\share\repo`, `\a.txt`, ``},
		{`\\server\share\repo`, `a.txt`, `\\server\share\repo\a.txt`},
	} {
		got, ok := openedOnWindows(c.dir, c.name)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s from %s opens %s, %v; want %s", c.name, c.dir, got, ok, c.want)
		}
	}
}
