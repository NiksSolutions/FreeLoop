//go:build linux

package linux

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// xdgOpen is xdg-open by its usual absolute path, so a PATH that a project's
// environment shaped cannot put another program in its place; where it is elsewhere, by name.
func xdgOpen() string {
	if fi, err := os.Stat("/usr/bin/xdg-open"); err == nil && !fi.IsDir() {
		return "/usr/bin/xdg-open"
	}
	return "xdg-open"
}

// runnable says whether opening path with whatever the desktop chose could run it
// instead of showing it: xdg-open hands a .desktop file, an AppImage, a Java archive or
// an executable file to its handler, which may launch it, and a package to an installer. Anything that is not a plain file, or that
// cannot be looked at, counts as runnable, so it is only ever revealed.
func runnable(path string) bool {
	for _, p := range []string{path, resolve(path)} {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".desktop", ".appimage", ".jar", ".deb", ".rpm", ".flatpak", ".flatpakref":
			return true
		}
	}
	fi, err := os.Stat(path) // follows a link: a file named like text may be a link to a program
	if err != nil || !fi.Mode().IsRegular() {
		return true
	}
	return fi.Mode().Perm()&0o111 != 0
}

// textNames are the names a file opened in the editor may have: text and source
// files, which a desktop hands to an editor or a viewer. xdg-open goes by the type it
// finds, not by what the app means to do, and a type missing from a list of those
// that run, such as Wine's .exe, .msi and .lnk or Java's .jnlp, would be launched; so
// only these are opened (audit #21).
var textNames = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".rst": true, ".adoc": true, ".org": true, ".tex": true, ".log": true,
	".csv": true, ".tsv": true, ".json": true, ".jsonc": true, ".jsonl": true, ".yaml": true, ".yml": true, ".toml": true,
	".ini": true, ".cfg": true, ".conf": true, ".env": true, ".properties": true, ".xml": true, ".svg": true,
	".html": true, ".htm": true, ".css": true, ".scss": true, ".sass": true, ".less": true,
	".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".mts": true, ".cts": true, ".tsx": true, ".jsx": true, ".vue": true, ".svelte": true,
	".go": true, ".mod": true, ".sum": true, ".rs": true, ".py": true, ".pyi": true, ".rb": true, ".php": true, ".pl": true, ".lua": true, ".r": true,
	".java": true, ".kt": true, ".kts": true, ".scala": true, ".groovy": true, ".gradle": true, ".swift": true, ".m": true, ".mm": true,
	".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true, ".hpp": true, ".hh": true, ".cs": true, ".fs": true,
	".zig": true, ".nim": true, ".dart": true, ".ex": true, ".exs": true, ".erl": true, ".hs": true, ".ml": true, ".clj": true, ".elm": true,
	".sql": true, ".graphql": true, ".proto": true, ".tf": true, ".hcl": true, ".nix": true, ".diff": true, ".patch": true, ".lock": true,
	".gitignore": true, ".gitattributes": true, ".editorconfig": true, ".dockerignore": true,
	"makefile": true, "dockerfile": true, "containerfile": true, "license": true, "readme": true, "changelog": true,
	"gemfile": true, "rakefile": true, "procfile": true, "justfile": true, "jenkinsfile": true, "vagrantfile": true,
}

// textFile says path, and the file a link leads to, are named as text, and its start
// holds no NUL, so the type a desktop sniffs from its content is text too.
func textFile(path string) bool {
	for _, p := range []string{path, resolve(path)} {
		base := strings.ToLower(filepath.Base(p))
		if !textNames[filepath.Ext(base)] && !textNames[base] {
			return false
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 8192)
	n, _ := io.ReadFull(f, head)
	return !bytes.Contains(head[:n], []byte{0})
}

// resolve is the file a link leads to, or path where it is not one.
func resolve(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

// reveal is the command that shows path's folder, which holds the file without running it.
func reveal(path string) []string {
	return []string{xdgOpen(), filepath.Dir(path)}
}

// absolute makes path absolute, so a name that begins with a dash is never an option.
func absolute(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// EditorArgv is the command that opens a file in the user's editor. xdg-open goes by the
// file's type and could launch what it is given, so only a plain text file that nothing
// would run is opened; any other is revealed in its folder. A file the desktop would
// not hand to an editor is shown wrongly, never run.
func EditorArgv(path string) []string {
	path = absolute(path)
	if runnable(path) || !textFile(path) {
		return reveal(path)
	}
	return []string{xdgOpen(), path}
}

// PDFArgv is the command that shows a PDF (GUI-035). Only a plain file named .pdf, which
// nothing would run, is opened; any other is revealed in its folder.
func PDFArgv(path string) []string {
	path = absolute(path)
	if runnable(path) || strings.ToLower(filepath.Ext(path)) != ".pdf" {
		return reveal(path)
	}
	return []string{xdgOpen(), path}
}

// FolderArgv is the command that shows a folder in the file manager. Only a directory
// is opened, and not one named like something that runs; any other path is revealed
// in its parent. A project is someone else's code, and this is one click.
func FolderArgv(path string) []string {
	path = absolute(path)
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".desktop", ".appimage":
		default:
			return []string{xdgOpen(), path}
		}
	}
	return reveal(path)
}
