package environment

import (
	"fmt"
	"maps"
	"regexp"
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
// when there is an argv, to become that program, with the variables given it: the command
// line, and variables to set after all others, so that none given to the command can stand in
// for them.
func shellStart(goos string, shell []string, script string, argv []string, given ...map[string]string) (line []string, vars map[string]string, err error) {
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
		script += asGiven(argv, given, vars) + "set --" + set.String() + "; unset -v" + unset.String() + `; exec "$@"`
	}
	vars[scriptVar] = script
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		if n := len(utf16.Encode([]rune(vars[name]))); n > maxShellText {
			return nil, nil, fmt.Errorf("environment: %d characters are more than Windows hands to a command, which is %d: put the text in a file and run or read that", n, maxShellText)
		}
	}
	return slices.Concat(shell, []string{runScript}), vars, nil
}

// What Git Bash makes of a path.
//
// When it starts a program that is not one of its own, Git Bash turns what looks like a Unix
// path into one of Windows', in arguments and in variables: --path=/api arrives as
// --path=C:/Program Files/Git/api, a token that starts with a slash as another token, and
// cmd's /c as C:/, after which cmd waits for someone to type (issue 187; msys2_path_conv.cc in
// its runtime, read on 2026-12-28). What is written for Git Bash counts on that, npx's own
// script among it and all an agent runs there. An MCP server's arguments are for the server.
//
// Two variables name what Git Bash is to leave alone, by how it begins, and they stay with the
// program and all it starts. So they name only what it would change, and that in full, which
// is how nothing else begins. For cmd's /c that would not do: /c/Users begins so too. It gets
// a second slash, as Git Bash's users write it, which Git Bash takes away.

const (
	keepArgsVar = "FREELOOP_KEEP_ARGS"
	keepVarsVar = "FREELOOP_KEEP_VARS"
	// maxKept is how much of a long argument names it.
	maxKept = 200
)

var (
	// unchanged is what Git Bash hands on as it is, though it has a slash: what starts like a
	// name or a path from here, a URL, and a path that starts with a drive.
	unchanged = regexp.MustCompile(`^(?:--?[\w-]+=)?(?:@?[A-Za-z0-9.\\][^=:'"]*|[A-Za-z][A-Za-z0-9+.-]*://[^\\]*|[A-Za-z]:[\\/][^:]*)$`)
	// forGitBash is what it is still to read, since nothing else on Windows can: a folder as
	// /c/Users/me or a list of them, /dev/null, and //x, which is how one writes /x for it.
	forGitBash = regexp.MustCompile(`^(?:--?[\w-]+=)?(?:/[A-Za-z]/[^:;,]*(?::/[A-Za-z]/[^:;,]*)*|/dev/null|//[^/\\]*)$`)
	// cmdSwitch is one of cmd's own, before the command it runs.
	cmdSwitch = regexp.MustCompile(`^/[A-Za-z][A-Za-z0-9:]*$`)
)

// wouldChange reports an argument, or a variable's value, that Git Bash has to be told to
// leave alone.
func wouldChange(s string) bool {
	return strings.ContainsAny(s, `/\`) && !unchanged.MatchString(s) && !forGitBash.MatchString(s)
}

// asGiven is the script's part that has Git Bash hand argv and the variables given with it on
// as they are, with what it needs put in vars, where argv's arguments are already.
func asGiven(argv []string, given []map[string]string, vars map[string]string) string {
	var script, switches strings.Builder
	rest := argv[1:]
	if strings.TrimSuffix(strings.ToLower(winBase(argv[0])), ".exe") == "cmd" {
		for len(rest) > 0 && cmdSwitch.MatchString(rest[0]) {
			name := argVar + strconv.Itoa(len(argv)-len(rest))
			fmt.Fprintf(&switches, `%[1]s="/$%[1]s"; `, name)
			rest = rest[1:]
		}
	}
	var args, names []string
	for _, a := range rest {
		if !wouldChange(a) {
			continue
		}
		// A semicolon ends a name in the list, so one that starts with it has none.
		a, _, _ = strings.Cut(a, ";")
		if r := []rune(a); len(r) > maxKept {
			a = string(r[:maxKept])
		}
		if a != "" && a != "*" {
			args = append(args, a)
		}
	}
	for _, m := range given {
		for k, v := range m {
			if wouldChange(v) {
				names = append(names, k+"=")
			}
		}
	}
	slices.Sort(names)
	keep := func(list, from string, what []string) {
		if len(what) > 0 {
			// Beside what the user has it leave alone.
			vars[from] = strings.Join(what, ";")
			fmt.Fprintf(&script, `export %[1]s="${%[1]s:+$%[1]s;}$%[2]s"; unset -v %[2]s; `, list, from)
		}
	}
	keep("MSYS2_ARG_CONV_EXCL", keepArgsVar, args)
	keep("MSYS2_ENV_CONV_EXCL", keepVarsVar, slices.Compact(names))
	if switches.Len() > 0 {
		// Where every argument is left alone, nothing would take the second slash away.
		script.WriteString(`case ";${MSYS_NO_PATHCONV+*};${MSYS2_ARG_CONV_EXCL-};" in *";*;"*|*";/;"*) ;; *) ` + switches.String() + `;; esac; `)
	}
	return script.String()
}
