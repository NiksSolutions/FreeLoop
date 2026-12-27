package environment

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// How the shell is told what to run.
//
// On a Mac and on Linux a program is started with a list of arguments, and the shell gets
// each as it is. Windows has one line of text for all of them, which every program takes
// apart by its own rules, and Git Bash's are not those os/exec writes for: started by a
// program that is not one of its own, it expands braces, wildcards, ~ and @file, takes quotes
// away, reads two backslashes in quotes as one and cuts a text in quotes off after 8,186
// characters (build_argv and globify in its dcrt0.cc, read on 2026-12-27). So an agent got
// --rules={files} as --rules=files, and a command could be another than the one the rules had
// judged: with one of three backslashes at a line's end lost, the next line was a command of
// its own (SEC-002).
//
// So on Windows that line is the same whatever is to run, and the rest goes in variables,
// which nothing reads on the way. They end before anything else runs.

const (
	// scriptVar holds what the shell runs, and argVar with a number each argument of the
	// program it becomes.
	scriptVar = "FREELOOP_SCRIPT"
	argVar    = "FREELOOP_ARG_"
	// runScript is all that is on Git Bash's command line.
	runScript = `eval "unset -v ` + scriptVar + `; $` + scriptVar + `"`
	// maxShellText is how many characters go in one variable: Windows takes 32,767, its
	// name among them.
	maxShellText = 32_000
)

// shellStart is how shell, given up to its -c, is started on goos to run script and then,
// when there is an argv, to become that program: the command line, and variables to set after
// all others, so that none given to the command can stand in for them.
func shellStart(goos string, shell []string, script string, argv []string) (line []string, vars map[string]string, err error) {
	if goos != "windows" {
		if len(argv) > 0 {
			script += `exec "$0" "$@"`
		}
		return slices.Concat(shell, []string{script}, argv), map[string]string{}, nil
	}
	vars = map[string]string{}
	if len(argv) > 0 {
		var set, unset strings.Builder
		for i, a := range argv {
			name := argVar + strconv.Itoa(i)
			vars[name] = a
			set.WriteString(` "$` + name + `"`)
			unset.WriteString(" " + name)
		}
		script += "set --" + set.String() + "; unset -v" + unset.String() + `; exec "$@"`
	}
	vars[scriptVar] = script
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		if n := len(utf16.Encode([]rune(vars[name]))); n > maxShellText {
			return nil, nil, fmt.Errorf("environment: %d characters are more than Windows hands to a command, which is %d: put the text in a file and run or read that", n, maxShellText)
		}
	}
	return slices.Concat(shell, []string{runScript}), vars, nil
}
