package permission

import (
	"regexp"
	"slices"
	"strings"
)

// What the launchers in wrappers need besides their options with a value (SEC-002): the
// command comes after a file or a mask, is a line of its own after -c, or follows a
// subcommand such as exec. With these launchers unknown, `setsid git push`, `flock
// /tmp/l git push`, `script -q /dev/null git push` and `uv run git push` ran past `deny
// shell(git push *)` in bypass mode and in the sandbox (review of 2026-12-23). The tables
// name what is common and are not complete: a shell deny rule stays a guard against
// mistakes.

// gnuWrappers are the wrappers Homebrew installs with a g before their name.
var gnuWrappers = []string{"env", "nice", "nohup", "stdbuf", "time", "timeout", "xargs"}

// plainWrapper is the name wrapper name is known by here: timeout for gtimeout.
func plainWrapper(name string) string {
	if rest, ok := strings.CutPrefix(name, "g"); ok && slices.Contains(gnuWrappers, rest) {
		return rest
	}
	return name
}

// wordOptions are the launchers' options, long or of several letters after one dash,
// whose value is the next word.
var wordOptions = map[string][]string{
	"arch":             {"-arch", "-d", "-e"},
	"xcrun":            {"--sdk", "-sdk", "--toolchain", "-toolchain"},
	"flock":            {"--timeout", "--wait", "--conflict-exit-code"},
	"dbus-run-session": {"--config-file", "--dbus-daemon"},
	"systemd-run": {"--unit", "--property", "--description", "--slice", "--uid", "--gid", "--nice", "--working-directory", "--setenv",
		"--host", "--machine", "--service-type", "--on-active", "--on-calendar"},
	"parallel": {"--jobs", "--max-procs", "--max-args", "--max-lines", "--max-chars", "--arg-file", "--colsep", "--delay", "--delimiter", "--env",
		"--halt", "--joblog", "--load", "--memfree", "--results", "--retries", "--sshlogin", "--tagstring", "--timeout", "--tmpdir", "--workdir"},
	// The long names of letters in wrappers: without them the program of env --chdir . git push
	// was the . (2027-01-01).
	"env": {"--unset", "--chdir", "--argv0"},
	"sudo": {"--user", "--group", "--host", "--prompt", "--close-from", "--role", "--type", "--other-user", "--chdir", "--chroot",
		"--command-timeout"},
	"nice": {"--adjustment"}, "time": {"--format", "--output"}, "timeout": {"--kill-after", "--signal"}, "stdbuf": {"--input", "--output", "--error"},
	"ionice": {"--class", "--classdata", "--pid"}, "watch": {"--interval"}, "strace": {"--output", "--user", "--attach", "--env"}, "ltrace": {"--output"},
	"xargs":   {"--max-args", "--max-procs", "--max-chars", "--delimiter", "--arg-file", "--process-slot-var"},
	"unshare": {"--root", "--wd", "--setuid", "--setgid", "--propagation", "--setgroups", "--map-user", "--map-group"},
}

// operands is how many words stand between a launcher's options and its command: the
// time of timeout, repeat's count, the file of flock and script, taskset's mask.
// chrt's priority may be left out, so it is only skipped as a number (skipOperands).
var operands = map[string]int{"timeout": 1, "repeat": 1, "flock": 1, "script": 1, "taskset": 1, "chrt": 1}

// skipOperands takes those words off, and a -- after them.
func skipOperands(name string, words []string) []string {
	n := min(operands[name], len(words))
	if name == "chrt" && n > 0 && strings.Trim(words[0], "0123456789") != "" {
		n = 0
	}
	words = words[n:]
	if n > 0 && len(words) > 0 && words[0] == "--" {
		words = words[1:]
	}
	return words
}

// inputRunners start a shell, or read the commands to run, when they are given none:
// echo 'git push' | script -q /dev/null.
var inputRunners = []string{"script", "su", "runuser", "unshare", "parallel"}

// startsShell reports an option of sudo and doas that starts a shell when no command
// follows it: echo 'git push' | sudo -s.
func startsShell(name, opt string) bool {
	switch {
	case name != "sudo" && name != "doas":
		return false
	case strings.HasPrefix(opt, "--"):
		return opt == "--shell" || opt == "--login"
	}
	flags := opt[1:]
	if i := strings.IndexAny(flags, wrappers[name]); i >= 0 {
		flags = flags[:i] // the rest is that option's value
	}
	return strings.ContainsAny(flags, "si")
}

// lineOption is how a program is given a whole line to run.
type lineOption struct {
	letter byte     // the option's letter, 0 for none
	long   string   // its long names, a space between them
	subs   []string // the subcommands that take it, when not the program itself
	// after is how many words that are no option may stand before it, -1 for any number.
	// One after more is of the command that runs: flock /tmp/l git -c a=b push.
	after int
}

var lineOptions = map[string]lineOption{
	"script": {letter: 'c', long: "command", after: 1}, "flock": {letter: 'c', long: "command", after: 1},
	"su": {letter: 'c', long: "command session-command", after: -1}, "runuser": {letter: 'c', long: "command session-command", after: -1},
	"npx": {letter: 'c', long: "call"}, "npm": {letter: 'c', long: "call", subs: []string{"exec", "x"}},
	"mise": {letter: 'c', long: "command", subs: []string{"exec", "x"}, after: -1},
	"nix":  {letter: 'c', long: "command", subs: []string{"develop", "shell"}, after: -1}, "nix-shell": {long: "run command", after: -1},
	"git": {letter: 'x', long: "exec", subs: []string{"rebase"}, after: -1},
	// The shells' own: bash's callbacks, and zsh's emulate sh -c.
	"mapfile": {letter: 'C', after: -1}, "readarray": {letter: 'C', after: -1}, "compgen": {letter: 'C', after: -1}, "emulate": {letter: 'c', after: -1},
}

// optionLine returns the line program name is given with its lineOption among words, and
// whether it is given one.
func optionLine(name string, words []string) (string, bool) {
	opt, ok := lineOptions[name]
	if !ok || opt.subs != nil && (len(words) == 0 || !slices.Contains(opt.subs, unquoted(words[0]))) {
		return "", false
	}
	if opt.subs != nil {
		words = words[1:]
	}
	line := func(value string, rest []string) string {
		return strings.TrimSpace(value + " " + literal(strings.Join(rest, " ")))
	}
	for i := 0; i < len(words); i++ {
		w := literal(words[i])
		if !strings.HasPrefix(w, "-") {
			if opt.after--; opt.after == -1 {
				return "", false
			}
			continue
		}
		if long, ok := strings.CutPrefix(w, "--"); ok {
			if n, value, _ := strings.Cut(long, "="); n != "" && slices.Contains(strings.Fields(opt.long), n) {
				return line(value, words[i+1:]), true
			}
		} else if at := strings.IndexByte(w, opt.letter); opt.letter != 0 && at > 0 {
			return line(w[at+1:], words[i+1:]), true
		}
		if takesNext(w, wrappers[name], wordOptions[name]) {
			i++
		}
	}
	return "", false
}

// gitLine returns the line git runs in each submodule, or at each step of a bisect, whose words
// come after its own (words, from its subcommand on).
func gitLine(words []string) (string, bool) {
	own := map[string]string{"submodule": "foreach", "bisect": "run"}
	for i, want := 0, ""; i < len(words); i++ {
		w := unquoted(words[i])
		switch {
		case i == 0:
			want = own[w]
		case strings.HasPrefix(w, "-"):
		case want == "" || w != want:
			return "", false
		default:
			words = runner{}.skipOptions(words[i+1:])
			return literal(strings.Join(words, " ")), len(words) > 0
		}
	}
	return "", false
}

// trapSignal is a word trap takes after its line: trap 'rm x' EXIT INT.
var trapSignal = regexp.MustCompile(`(?i)^(?:(?:sig)?(?:exit|z?err|debug|return|hup|int|quit|term|abrt|alrm|pipe|usr[12]|chld|cont|tstp|winch)|[0-9]+)$`)

// trapLine returns where the line trap runs begins and ends in its words: after a --, and
// before the signals.
func trapLine(words []string) (first, end int) {
	first, end = 1, len(words)
	if words[1] == "--" {
		first = 2
	}
	for end > first && trapSignal.MatchString(words[end-1]) {
		end--
	}
	return first, end
}

// A runner runs the command after one of its subcommands, as uv run pytest does; its
// other subcommands run none.
type runner struct {
	subs []string
	// valued and words are its options with a value, before the subcommand and after it,
	// as in wrappers and wordOptions.
	valued string
	words  []string
	// operands is how many words stand before the command.
	operands int
	// dashes says the command stands after a --, with whatever else before it.
	dashes bool
}

var runners = map[string]runner{
	"uv": {subs: []string{"run"}, valued: "pw", words: []string{"--with", "--with-editable", "--with-requirements", "--python", "--extra", "--no-extra", "--group",
		"--no-group", "--only-group", "--package", "--directory", "--project", "--env-file", "--index", "--index-url", "--default-index", "--extra-index-url"}},
	"poetry": {subs: []string{"run"}, valued: "CP", words: []string{"--directory", "--project"}},
	"pipenv": {subs: []string{"run"}, words: []string{"--python"}},
	"bundle": {subs: []string{"exec"}, words: []string{"--gemfile"}},
	"pnpm":   {subs: []string{"exec"}, valued: "CF", words: []string{"--dir", "--filter"}},
	"yarn":   {subs: []string{"exec"}, words: []string{"--cwd"}},
	"direnv": {subs: []string{"exec"}, operands: 1},
	"mise":   {subs: []string{"exec", "x"}, valued: "Cj", words: []string{"--cd", "--jobs"}, dashes: true},
	"op":     {subs: []string{"run"}, words: []string{"--account", "--env-file", "--environment"}, dashes: true},
}

// command returns what r runs of the words after its name, and false when it runs none.
func (r runner) command(words []string) ([]string, bool) {
	words = r.skipOptions(words)
	if len(words) == 0 || !slices.Contains(r.subs, unquoted(words[0])) {
		return nil, false
	}
	words = words[1:]
	if r.dashes {
		i := slices.Index(words, "--")
		return words[i+1:], i >= 0
	}
	words = r.skipOptions(words)
	words = words[min(r.operands, len(words)):]
	return words, len(words) > 0
}

func (r runner) skipOptions(words []string) []string {
	for len(words) > 0 && strings.HasPrefix(words[0], "-") {
		opt := words[0]
		words = words[1:]
		if len(words) > 0 && takesNext(opt, r.valued, r.words) {
			words = words[1:]
		}
	}
	return words
}

// inputMark is what xargs and parallel put their input in the place of, when opt, or the first
// of the words after it, names it: -I %, -I%, -J %, -i% and --replace=%.
func inputMark(opt string, words []string) string {
	if strings.HasPrefix(opt, "--") {
		_, mark, _ := strings.Cut(opt, "--replace=")
		return mark
	}
	switch i := strings.IndexAny(opt, "iIJ"); {
	case i < 0:
		return ""
	case i == len(opt)-1 && opt[i] != 'i' && len(words) > 0:
		return words[0]
	default:
		return opt[i+1:]
	}
}

// takesNext reports an option whose value is the word after it: a cluster that ends in a
// letter of valued (-iu NAME), or a word of words.
func takesNext(opt, valued string, words []string) bool {
	if slices.Contains(words, opt) {
		return true
	}
	i := strings.IndexAny(opt[1:], valued)
	return i >= 0 && i == len(opt)-2 && !strings.HasPrefix(opt, "--")
}
