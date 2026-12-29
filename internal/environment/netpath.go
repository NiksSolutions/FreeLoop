package environment

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// farPath reports whether p, read as a Windows path, names a place on another
// computer or a device rather than a file of a drive: it starts with two slashes
// or backslashes, as \\server\share, //server/share, \\?\UNC\server\share,
// \\.\pipe\name and \\?\GLOBALROOT\... do. Looking at such a path, even only to
// resolve its links, opens a connection to that computer, which on Windows signs
// in as the user and so sends their NTLM hash. A drive in the verbatim spelling,
// \\?\C:\..., is a drive and not far. It is a pure function of the string, so it
// is tested on every system; farPaths says whether the system reads paths so.
func farPath(p string) bool {
	p = withoutVerbatimPrefix(p, true)
	sep := func(c byte) bool { return c == '\\' || c == '/' }
	return len(p) >= 2 && sep(p[0]) && sep(p[1])
}

// driveFolder is a drive's folder as programs for Windows write it that take another system's
// paths too: Git Bash's /c/Users, Cygwin's /cygdrive/c/Users, WSL's /mnt/c/Users, and
// /C:/Users out of a file's address.
var driveFolder = regexp.MustCompile(`(?i)^/(?:(?:(?:proc/)?cygdrive|mnt)/)?([a-z]):?(?:/|$)`)

// OnDrive is p, read as a Windows path in a project at root, with the drive it leaves out.
// \Users\me\a.txt is at the top of the drive a program is on: taken for relative, it was
// judged as a file in the project, and an agent then changed one that is not (found
// 2026-12-29). A drive's folder is that drive (driveFolder): what is in C:\c\Users by the
// letter is hardly ever there, and the file on the drive is the one a rule protects. C:a.txt
// is in the folder that drive is at, which is the project for the project's own. A path that
// is relative, or absolute, stays as it is. It is a pure function of the strings, as farPath
// is.
func OnDrive(root, p string) string {
	drive := func(p string) bool {
		return len(p) > 1 && p[1] == ':' && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z'
	}
	slash := func(p string) bool { return p != "" && (p[0] == '\\' || p[0] == '/') }
	p = hostPath("windows", p)
	switch {
	case slash(p) && !slash(p[1:]):
		clean := path.Clean(strings.ReplaceAll(p, `\`, "/"))
		if m := driveFolder.FindStringSubmatch(clean); m != nil {
			return strings.ToUpper(m[1]) + `:\` + strings.ReplaceAll(clean[len(m[0]):], "/", `\`)
		}
		if drive(root) {
			return root[:2] + p
		}
		return "C:" + p
	case !drive(p) || slash(p[2:]):
		return p
	case drive(root) && strings.EqualFold(p[:2], root[:2]):
		return root + `\` + p[2:]
	}
	return p[:2] + `\` + p[2:]
}

// untouchable reports whether abs is not to be looked at on this system: a far
// path outside root, the project, which is approved as a whole. Within a project
// that is itself on a share the share is already connected to.
func untouchable(root, abs string) bool {
	return farPaths && farPath(abs) && !LexicallyWithin(root, abs)
}

// LexicallyWithin reports whether p is root or inside it as spelled, ignoring
// case as the permission policy does, without looking at the disk.
func LexicallyWithin(root, p string) bool {
	r, q := FoldPath(Unaliased(filepath.Clean(root))), FoldPath(Unaliased(filepath.Clean(p)))
	return q == r || strings.HasPrefix(q, strings.TrimSuffix(r, string(filepath.Separator))+string(filepath.Separator))
}

// dosDevice reports whether the last name of p, read as a Windows path, is one Windows
// opens as a device in whatever folder it is: CON, PRN, AUX, NUL, CLOCK$, CONIN$,
// CONOUT$, COM0 to COM9 and LPT0 to LPT9 (with ¹, ² and ³ too), in any case, with
// an extension, trailing spaces or a stream after a colon: C:\p\nul.txt is NUL, and
// reading C:\p\CON waits for someone to type. It is a pure function of the string, so
// it is tested on every system; dosNames says whether the system reads names so.
func dosDevice(p string) bool {
	name := winBase(p)
	if i := strings.IndexAny(name, ".:"); i >= 0 {
		name = name[:i]
	}
	name = strings.ToUpper(strings.TrimRight(name, " "))
	switch name {
	case "CON", "PRN", "AUX", "NUL", "CLOCK$", "CONIN$", "CONOUT$":
		return true
	}
	if rest, ok := strings.CutPrefix(name, "COM"); ok {
		return portSuffix(rest)
	}
	if rest, ok := strings.CutPrefix(name, "LPT"); ok {
		return portSuffix(rest)
	}
	return false
}

// portSuffix is a serial or parallel port's number.
func portSuffix(s string) bool {
	return len(s) == 1 && s[0] >= '0' && s[0] <= '9' || s == "¹" || s == "²" || s == "³"
}

// dosAlias reports whether one name of a path, on Windows, opens something other than
// what it spells: a device (dosDevice), a stream of another file (a colon, as in
// .git::$INDEX_ALLOCATION, which is the folder .git), a name Windows trims (a trailing
// dot or space: ".git." is .git) or a short 8.3 name (GIT~1 can be .git). A check by
// name, such as the sync's on .git, would see one name and the file system another.
func dosAlias(name string) bool {
	if dosDevice(name) || strings.ContainsRune(name, ':') || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return true
	}
	for i := 0; i+1 < len(name); i++ {
		if name[i] == '~' && name[i+1] >= '0' && name[i+1] <= '9' {
			return true
		}
	}
	return false
}

// device refuses, on Windows, a path whose last name Windows opens as a device
// wherever it is (dosDevice): reading CON would wait for typing, and writing COM1
// or PRN would reach hardware. It is not a regular file.
func device(abs string) error {
	if dosNames && dosDevice(abs) {
		return fmt.Errorf("%s names a device on Windows, not a regular file", abs)
	}
	return nil
}
