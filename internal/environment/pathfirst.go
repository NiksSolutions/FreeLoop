package environment

import (
	"path/filepath"
	"runtime"
	"strings"
)

// A folder put first on PATH, so what it holds wins over the same command anywhere
// else: the Node.js the app downloaded for the agents (HRN-022). A login shell's
// startup files may reorder PATH (macOS's path_helper puts the system's folders
// first), so a command run through one gets the folder after they ran.

// shellPath is folder p as the login shell spells it on PATH: unchanged on a Mac
// and on Linux, Git Bash's form on Windows (C:\Users\me is /c/Users/me; OQ-043).
func shellPath(goos, p string) string {
	if goos != "windows" {
		return p
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

// PathFirst is a line for the login shell that puts dir first on PATH, for the
// command that follows it.
func PathFirst(dir string) string {
	return "PATH=" + quoteSh(shellPath(runtime.GOOS, dir)) + `${PATH:+:"$PATH"}; export PATH; `
}

// pathFirstEnv is env with dir first on its PATH, for a process started without
// the login shell. The PATH it had, the last one where it had several, is
// replaced rather than repeated.
func pathFirstEnv(env []string, dir string) []string {
	key, value := "PATH", ""
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		// Windows calls it Path, and does not mind the case.
		if k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			key, value = k, v
			continue
		}
		out = append(out, kv)
	}
	if value != "" {
		dir += string(filepath.ListSeparator) + value
	}
	return append(out, key+"="+dir)
}
