package environment

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// What a login shell's startup files change of what a command is to get, put right after
// they ran.
//
// A folder is put first on PATH, so what it holds wins over the same command anywhere
// else: the Node.js the app downloaded for the agents (HRN-022). The files may reorder
// PATH (macOS's path_helper puts the system's folders first).
//
// The variables a process is given are set once more. With COPILOT_ALLOW_ALL=true in the
// user's .zprofile the agent approved its own calls, against its preset (SEC-003).

// shellName is a variable's name a shell can set.
var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envAgain is a line for the login shell that sets env's variables again, for the command
// that follows it, and the variables to start the shell with. A command line is for every
// user of the computer to read, so the values come under second names, which end there.
// PATH stays as the startup files leave it. So does what the shell lets nobody set, such as
// UID: it is tried in a subshell, since the failure would end the shell.
func envAgain(env map[string]string) (line string, all map[string]string) {
	all = map[string]string{}
	maps.Copy(all, env)
	for i, k := range slices.Sorted(maps.Keys(env)) {
		if strings.EqualFold(k, "PATH") || !shellName.MatchString(k) {
			continue
		}
		second := fmt.Sprintf("FREELOOP_AGAIN_%d", i)
		all[second] = env[k]
		line += fmt.Sprintf(`[ "${%[1]s-}" = "$%[2]s" ] || { (export %[1]s="$%[2]s") 2>/dev/null && export %[1]s="$%[2]s"; }; unset %[2]s; `, k, second)
	}
	return line, all
}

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
