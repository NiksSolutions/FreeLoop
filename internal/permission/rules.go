package permission

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// Effect of a rule.
type Effect string

const (
	Allow Effect = "allow"
	Deny  Effect = "deny"
)

// Scope is where a rule lives (SEC-002). M1 has global (rules.yaml in the
// app data directory) and session; environment, profile and project scopes
// arrive with those features.
type Scope string

const (
	ScopeGlobal  Scope = "global"
	ScopeSession Scope = "session"
	// ScopeEnvironment rules come from an environment file (SEC-002).
	ScopeEnvironment Scope = "environment"
	// ScopeProfile rules come from a harness profile (HRN-003).
	ScopeProfile Scope = "profile"
	// ScopeProject rules come from a trusted project's .freeloop/ and can
	// only deny (SET-002).
	ScopeProject Scope = "project"
)

// Rule is Freeloop's canonical rule (OQ-010): a tool, and optionally a
// command or a path pattern.
//
//   - tool: a tool name such as shell or write_file, or a pattern such as
//     mcp__github__* or *.
//   - command (shell): an exact command, or a prefix written "git *", which
//     matches "git" and anything starting with "git ".
//   - path (file tools): a glob with ** for any depth, relative to the
//     project root, or absolute.
//   - literal: the command or path is matched as written, never as a
//     pattern. "Allow always" sets it, so approving `rm -rf *` or a file
//     named `**` approves exactly that and nothing more.
//
// A rule with neither command nor path matches every call of its tools.
//
// Shell deny rules see through common wrappers (variable assignments, env,
// command, exec, a leading backslash, subshells, sh -c '...', cmd /c and
// PowerShell's -Command, and the launchers of launchers.go) and read the
// program by name whatever its path, Windows extension or letter case
// (programName), but a shell can always spell a command another way; until
// shell commands run in a sandbox, deny rules for shell are a guard against
// mistakes, not against a determined agent.
type Rule struct {
	Effect  Effect `yaml:"effect" json:"effect"`
	Tool    string `yaml:"tool" json:"tool"`
	Command string `yaml:"command,omitempty" json:"command,omitempty"`
	Path    string `yaml:"path,omitempty" json:"path,omitempty"`
	Literal bool   `yaml:"literal,omitempty" json:"literal,omitempty"`
	// Scope and Source are filled in by whoever loads the rule.
	Scope  Scope  `yaml:"-" json:"scope"`
	Source string `yaml:"-" json:"source"`
	// Pending marks an allow rule from a file the user has not approved, as the
	// app lists it (SET-005). The broker never sees one.
	Pending bool `yaml:"-" json:"pending,omitempty"`
	// Credential marks a rule whose command carries what looks like a password or a
	// token (CarriesCredential), as the app lists it, so the user can remove it: one
	// written by hand, or saved before "Allow always" stopped saving such a rule.
	Credential bool `yaml:"-" json:"credential,omitempty"`
}

// Validate reports a rule that cannot match anything sensible.
func (r Rule) Validate() error {
	switch {
	case r.Effect != Allow && r.Effect != Deny:
		return fmt.Errorf("effect must be allow or deny, not %q", r.Effect)
	case strings.TrimSpace(r.Tool) == "":
		return errors.New("tool is required")
	case r.Command != "" && r.Path != "":
		return errors.New("a rule has a command or a path, not both")
	}
	if _, err := path.Match(r.Tool, ""); err != nil {
		return fmt.Errorf("bad tool pattern %q: %w", r.Tool, err)
	}
	return nil
}

// String renders a rule the way the UI and decisions show it.
func (r Rule) String() string {
	s := string(r.Effect) + " " + r.Tool
	q := ""
	if r.Literal {
		q = "="
	}
	switch {
	case r.Command != "":
		s += fmt.Sprintf("(%s%s)", q, r.Command)
	case r.Path != "":
		s += fmt.Sprintf("(%s%s)", q, r.Path)
	}
	return s
}

// shellOperators split a command line into the commands it runs.
var shellOperators = []string{"&&", "||", ";", "|", "&", "\n"}

// expanding are the characters outside single quotes that let a shell run
// or write more than the words of a line: substitutions and expansions
// ($, backticks, zsh's =(...) and ${(e)...}), redirections, groups and
// zsh glob qualifiers such as *(e:...:), and escapes.
const expanding = "$`<>(){}\\"

// plain reports whether a line is only words a prefix allow rule can
// approve: no expanding character outside single quotes, and none of $,
// backticks or backslashes inside double quotes, where the shell still
// expands them. zsh, the default shell, and sh agree on both. Anything
// else asks.
func plain(cmd string) bool {
	var quote rune
	for _, c := range cmd {
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if strings.ContainsRune("$`\\", c) {
				return false
			}
		case c == '\'' || c == '"':
			quote = c
		case strings.ContainsRune(expanding, c):
			return false
		}
	}
	return quote == 0
}

func normalize(cmd string) string { return strings.Join(strings.Fields(cmd), " ") }

var blanks = regexp.MustCompile(`[ \t]+`)

// exactForm collapses runs of spaces and tabs but keeps newlines, which the
// shell treats as command separators.
func exactForm(cmd string) string { return strings.TrimSpace(blanks.ReplaceAllString(cmd, " ")) }

// wrappers run the command that follows them, with the options that take a
// value, which must not be read as the command. env's -S is read on its own (envSplit),
// and launchers.go says what else stands before the command of some.
var wrappers = map[string]string{
	"env": "uCPLUa", "command": "", "exec": "a", "nohup": "", "time": "fo", "builtin": "", "nice": "n", "sudo": "ughpCrtUDTR", "doas": "uC",
	"ionice": "cnp", "stdbuf": "ioe", "caffeinate": "tw", "xargs": "EILPdnsJRaS", "watch": "n", "timeout": "ks",
	// zsh's precommand modifiers, which run what follows them, and its repeat, which
	// runs it a number of times.
	"noglob": "", "nocorrect": "", "-": "", "repeat": "",
	// Multi-call programs, which run the program they name: busybox sh -c '…'.
	"busybox": "", "toybox": "",
	// A token optimizer's front end (HRN-019).
	"rtk": "",
	// Linux's, in a session, a lock, a namespace or a scheduling of its own.
	"setsid": "", "flock": "wE", "systemd-run": "upEHMC", "dbus-run-session": "", "unshare": "RwSGl", "chrt": "TPD", "taskset": "",
	"strace": "abeEIoOpPsSuUX", "ltrace": "aADeFlnopsuwx",
	// With a terminal or an ssh agent of its own, only heard when it fails, or many at once.
	"script": "tTEIOBmo", "unbuffer": "", "ssh-agent": "aEOPt", "chronic": "", "parallel": "jnNPIaSLsCEd",
	// macOS's: one architecture of a program, and Xcode's tools.
	"arch": "", "xcrun": "",
}

// rtkRunners are rtk's commands that run the command after them.
var rtkRunners = []string{"proxy", "bypass", "run", "err", "test", "summary"}

// keywords come before a command without being one. time is a wrapper, so that its
// options are not read as the command: time -p curl x runs curl.
var keywords = []string{"!", "if", "then", "elif", "else", "do", "while", "until"}

// shells run the line after -c, or the commands they read from their input. The
// program word has been through programName, so /usr/bin/BASH and bash.exe are bash.
var shells = []string{"sh", "bash", "zsh", "dash", "ksh", "ash", "mksh", "yash", "fish", "csh", "tcsh"}

// shellValued are the shells' long options that take a separate value.
var shellValued = []string{"rcfile", "init-file", "emulate", "debug", "debug-output", "profile", "features"}

// shellLine returns the line a shell runs with -c (fish's --command, and its -C, which
// runs before what it reads), and whether it reads its commands from its input instead,
// which no rule sees: with neither -c nor a script, with -s, or with - where the script
// would be (echo 'git push' | sh, sh <<< …). The options that take a value (-o, +o, -O,
// +O, --rcfile) are skipped with it, so bash -O extglob -c 'git push' runs git push. A
// script runs its own lines, as a Makefile does, and is the word it is given for one.
func shellLine(shell string, words []string) (line, script string, fromInput bool) {
	command, stdin := false, false
	i := 0
options:
	for ; i < len(words); i++ {
		w := literal(words[i])
		switch {
		case strings.ContainsAny(w, "$`"):
			break options // what it is shows only when it runs
		case w == "--" || w == "-":
			i++
			break options
		case strings.HasPrefix(w, "--"):
			name, value, attached := strings.Cut(w[2:], "=")
			switch {
			case (name == "command" || name == "init-command") && attached:
				return value + " " + literal(strings.Join(words[i+1:], " ")), "", false
			case name == "command" || name == "init-command":
				command = true
			case name == "version" || name == "help":
				return "", "", false
			case slices.Contains(shellValued, name) && !attached:
				i++
			}
		case len(w) > 1 && (w[0] == '-' || w[0] == '+'):
			command = command || (w[0] == '-' && (strings.ContainsRune(w[1:], 'c') || (shell == "fish" && strings.ContainsRune(w[1:], 'C'))))
			stdin = stdin || (w[0] == '-' && strings.ContainsRune(w[1:], 's'))
			i += strings.Count(w[1:], "o") + strings.Count(w[1:], "O")
		default:
			break options
		}
	}
	switch {
	case command:
		// Without a line, xargs gives it one: echo 'git push' | xargs -0 sh -c.
		return literal(strings.Join(words[min(i, len(words)):], " ")), "", i >= len(words)
	case stdin || i >= len(words):
		return "", "", true
	}
	return "", words[i], false
}

// envSplit reads env's -S (--split-string), which splits the string after it into the
// command env runs: env -S 'git push' runs git push. It returns what of the string is in
// opt itself (-S'git push'), and false for an option that is not -S.
func envSplit(opt string) (string, bool) {
	if long, ok := strings.CutPrefix(opt, "--"); ok {
		name, value, _ := strings.Cut(long, "=")
		return value, name != "" && strings.HasPrefix("split-string", name)
	}
	for i, c := range opt[1:] {
		switch {
		case c == 'S':
			return opt[2+i:], true
		case strings.ContainsRune(wrappers["env"], c):
			return "", false // the rest of the word is this option's value
		}
	}
	return "", false
}

// redirection is a word that redirects a command's input or output: an optional
// descriptor, the operator, and the target when it is in the same word.
var redirection = regexp.MustCompile(`^(?:[0-9]+|\{[A-Za-z_][A-Za-z0-9_]*\})?(?:<<<|<<-|<<|<>|<&|>&|>>!|>>|>\||>!|&>>|&>|<|>)(.*)$`)

// withoutRedirections takes the redirections out of a command's words, with their
// targets, as the shell does before it runs it, wherever they stand: </dev/null git
// push, 2>&1 git push and git 2>/dev/null push all run git push. In words of the shell
// reader (whole) a target is one word.
func withoutRedirections(words []string, whole bool) []string {
	var out []string
	for i := 0; i < len(words); i++ {
		m := redirection.FindStringSubmatch(words[i])
		switch {
		case m == nil:
			out = append(out, words[i])
		case m[1] != "":
			if !whole {
				i = wordEnd(words, i, m[1])
			}
		case i+1 < len(words):
			if i++; !whole {
				i = wordEnd(words, i, words[i])
			}
		}
	}
	return out
}

// withoutClosedGroup is word without the parentheses at its end that no word opened, with
// whatever quotes stand around them. They end a group of a quoted line whose segment goes
// on after it: trap 'true && (git push)' EXIT and sh -c 'true && (git push)' x, cut at the
// &&, leave git push)' and a word more. A word that opens one of its own keeps them.
func withoutClosedGroup(word string) string {
	head := strings.TrimRight(word, `)'"\`)
	if tail := word[len(head):]; strings.Contains(tail, ")") && !strings.Contains(word, "(") {
		return head + strings.ReplaceAll(tail, ")", "")
	}
	return word
}

// wordEnd returns the index of the field that ends the shell word whose text in
// fields[i] starts with text: a quote opened there closes in a later field, or at the
// end of the line ('git push' after <<< is one word).
func wordEnd(fields []string, i int, text string) int {
	var quote rune
	escaped := false
	for {
		for _, c := range text {
			switch {
			case escaped:
				escaped = false
			case c == '\\' && quote != '\'':
				escaped = true
			case quote == 0 && (c == '\'' || c == '"'):
				quote = c
			case c == quote:
				quote = 0
			}
		}
		if quote == 0 || i+1 >= len(fields) {
			return i
		}
		i++
		text = " " + fields[i]
	}
}

// findRunners are find's actions that run the command after them, up to ; or +.
var findRunners = []string{"-exec", "-execdir", "-ok", "-okdir"}

// programName is how a deny rule reads a program word, so that every spelling of one
// program is one name: the last name of a path split at either slash, without the
// extension Windows runs it by (.exe, .cmd, .bat, .com), in lower case, since macOS's
// and Windows' volumes find GIT and Git.EXE as git. Only deny rules read it: a name
// that matches more makes a deny rule stop more, while an allow rule matched this way
// would approve programs the user never named, so allow rules compare as written.
func programName(word string) string {
	if i := strings.LastIndexAny(word, `/\`); i >= 0 {
		word = word[i+1:]
	}
	word = strings.ToLower(word)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		if s, ok := strings.CutSuffix(word, ext); ok && s != "" {
			return s
		}
	}
	return word
}

// programNames are the names a raw program word can run as: as the shell reads it,
// where a backslash escapes, and, when it has one, as Windows reads it, where a
// backslash separates folders ('C:\Git\cmd\git.exe'). Inside quotes a backslash escapes no
// letter, so there that name comes first, and what follows is read as git's options.
func programNames(raw string) []string {
	names := []string{programName(strings.TrimPrefix(unquoted(raw), "="))}
	if i := strings.LastIndex(raw, `\`); i >= 0 {
		if alt := programName(unquoted(raw[i+1:])); alt != "" && alt != names[0] {
			names = append(names, alt)
			if (strings.Count(raw[:i], `"`)+strings.Count(raw[:i], "'"))%2 == 1 {
				slices.Reverse(names)
			}
		}
	}
	return names
}

// denyPattern is a deny rule's command with its program read as programName reads
// the command's, so `deny Git.exe push *` is `deny git push *`.
func denyPattern(pattern string) string {
	f := strings.Fields(pattern)
	if len(f) == 0 || f[0] == "*" {
		return pattern
	}
	f[0] = programName(strings.TrimPrefix(unquoted(f[0]), "="))
	return strings.Join(f, " ")
}

// Windows' command interpreters, whose line a deny rule must read too.
var (
	cmdShells = []string{"cmd"}
	psShells  = []string{"powershell", "pwsh", "powershell_ise"}
)

// cmdLine returns the line cmd /c (or /k, or Git Bash's //c) runs, and whether cmd
// hides from the rules what it runs: a line read from its input, a switch not known,
// escapes (^), variables (%x%, !x!), and its own launchers (call, start), loops and
// conditions, which run a command a rule cannot see as the program.
func cmdLine(words []string) (inner string, hidden bool) {
	for i, w := range words {
		w = unquoted(w)
		s := strings.TrimLeft(w, "/")
		if s == w || s == "" {
			return "", true
		}
		switch unicode.ToLower(rune(s[0])) {
		case 'c', 'k', 'r':
			inner = strings.Join(append([]string{s[1:]}, words[i+1:]...), " ")
			if strings.TrimSpace(inner) == "" || strings.ContainsAny(inner, "^%!") {
				return inner, true
			}
			for _, seg := range segments(inner) {
				f := strings.Fields(strings.Trim(seg, "(){} \t'\""))
				if len(f) > 0 && slices.Contains([]string{"call", "start", "if", "for"}, strings.ToLower(unquoted(f[0]))) {
					return inner, true
				}
			}
			return inner, false
		case 'd', 'q', 's', 'a', 'u', 'e', 'f', 'v', 't':
		default:
			return "", true
		}
	}
	// Without /c, cmd runs what it reads, which no rule sees: echo git push | cmd.
	return "", true
}

// quotedOperator reports a shell operator inside quotes in line.
func quotedOperator(line string) bool {
	var quote rune
	for _, c := range line {
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0 && strings.ContainsRune("&|;\n", c):
			return true
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		}
	}
	return false
}

// psNoValue and psValue are PowerShell's parameters before its command, which may be
// shortened to any prefix (OQ-044 runs commands through Git Bash, but a command can
// start PowerShell itself).
var (
	psNoValue = []string{"noprofile", "nologo", "noninteractive", "noexit", "sta", "mta", "login", "interactive", "nop", "noni", "l", "i"}
	psValue   = []string{"executionpolicy", "ex", "ep", "windowstyle", "w", "inputformat", "if", "outputformat", "o", "of", "workingdirectory", "wd", "configurationname", "settingsfile", "version", "v", "psconsolefile", "configurationfile", "custompipename"}
	// psHiders run or rename a command a rule cannot see as the program.
	psHiders = []string{".", "&", "iex", "invoke-expression", "start-process", "saps", "start", "invoke-command", "icm", "invoke-item", "ii",
		"set-alias", "sal", "new-alias", "nal", "set-item", "si", "new-item", "ni", "start-job", "sajb", "start-threadjob", "invoke-restmethod", "irm", "-encodedcommand"}
)

func psParam(name string, list []string) bool {
	return slices.ContainsFunc(list, func(full string) bool {
		return name == full || (len(name) >= 3 && strings.HasPrefix(full, name))
	})
}

// psLine returns the line PowerShell runs with -Command (or with no parameter before
// it, which Windows PowerShell reads as a command), and whether it hides from the
// rules what it runs: an encoded command, a parameter not known, a command read from
// its input, or a line that builds, calls or renames what it runs.
func psLine(words []string) (inner string, hidden bool) {
	for i := 0; i < len(words); i++ {
		w := unquoted(words[i])
		if !strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "/") {
			inner = strings.Join(words[i:], " ")
			break
		}
		name, _, valued := strings.Cut(strings.ToLower(strings.TrimLeft(w, "-/")), ":")
		switch {
		case name == "":
			return "", true
		case strings.HasPrefix("command", name), name == "cwa", len(name) > 7 && strings.HasPrefix("commandwithargs", name):
			inner = strings.Join(words[i+1:], " ")
		case name == "f" || (len(name) >= 2 && strings.HasPrefix("file", name)):
			// A script runs its own lines, as `bash script.sh` does; "-" is its input.
			return "", i+1 < len(words) && unquoted(words[i+1]) == "-"
		case psParam(name, psValue):
			if !valued {
				i++
			}
			continue
		case psParam(name, psNoValue):
			continue
		default:
			// -EncodedCommand, -e, -ec and anything else not known.
			return "", true
		}
		break
	}
	if inner == "" {
		// Without a command, or with -Command and nothing after it, PowerShell runs what
		// it reads from its input; or the line was cut at an operator inside its quotes.
		return "", true
	}
	if strings.ContainsAny(inner, "$`(){}&@+[]%") || strings.TrimSpace(unquoted(inner)) == "-" {
		return inner, true
	}
	for _, f := range strings.Fields(inner) {
		if slices.Contains(psHiders, strings.ToLower(strings.Trim(unquoted(f), ";"))) {
			return inner, true
		}
	}
	return inner, false
}

// substitution finds what $(...), backticks and process substitution, <(...) and
// >(...), run.
var substitution = regexp.MustCompile("[$<>]\\(([^()]*)\\)|`([^`]*)`")

// unquoted is how the shell reads a word's plain spelling: 'rm', "rm" and r\m are rm.
func unquoted(word string) string { return unquoter.Replace(word) }

var unquoter = strings.NewReplacer("'", "", `"`, "", `\`, "")

func unquotedWords(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = unquoted(w)
	}
	return out
}

// simpleCommands returns the commands a line runs, unwrapped for matching
// deny rules: each segment between operators, without enclosing
// parentheses, braces or quotes, leading assignments, wrapper commands, a
// leading backslash, a zsh =name or a path on the program, every word read as the
// shell reads it, with its quotes and escapes removed; sh -c and eval strings are
// unwrapped recursively.
func simpleCommands(cmd string) []string {
	out, _ := commandsOf(cmd)
	return out
}

// commandsOf is simpleCommands and what it could not see: the programs whose
// subcommand is built or renamed when the line runs ("git $sub", "git -c alias.p=push
// p"), a program with the glob that may spell its subcommand ("git pu*h"), and "" for a
// line whose program is built or read from a shell's input. A deny rule cannot be
// compared with those, so nothing that only a rule allows may go ahead while one could
// apply (SEC-003).
func commandsOf(cmd string) (out, unseen []string) {
	out, unseen, _ = commandsAfter(cmd, 0, false, false)
	return out, unseen
}

// commandsAfter is commandsOf for a line that runs where a GIT_CONFIG_ variable may be
// set already (configured), by the line that runs it, or one whose quotes were taken off
// (bare), of which only the cut reading says anything. built are the line's commands with
// what shows only when it runs as a pattern (asPattern), for mayBe, and "" for one that may
// run another than it seems.
//
// What is unseen or built is for the shell's own reading to say. The line cut at every
// operator has commands in it that are none, of a text in quotes or a comment, and only adds
// what a rule may name.
func commandsAfter(cmd string, depth int, configured, bare bool) (out, unseen, built []string) {
	joined := joinLines(cmd)
	t := takenApart{depth: depth, bare: bare, quotedOperator: quotedOperator(joined), followed: map[string]bool{}}
	r := reading{cut: segments(joined)}
	if !bare {
		r = read(cmd)
	}
	if r.unsure {
		t.unseen = append(t.unseen, "")
	}
	// A substitution runs where it stands, which is not kept here, so one on a line
	// that sets a GIT_CONFIG_ variable anywhere counts as after it.
	subs := substitution.FindAllStringSubmatch(joined, -1)
	afterConfig := configured || len(subs)+len(r.inner)+len(r.sh) > 0 && setsGitConfig(strings.Fields(joined))
	for _, segs := range r.inner {
		t.take(segs, afterConfig, true)
	}
	t.take(r.whole, configured, true)
	t.take(r.sh, afterConfig, true)
	unseen, built = t.unseen, t.built
	for _, m := range subs {
		t.follow(m[1]+m[2], afterConfig)
	}
	t.take(r.cut, configured, false)
	return t.out, unseen, built
}

// takenApart is what commandsAfter found in a line so far.
type takenApart struct {
	out, unseen, built   []string
	depth                int
	bare, quotedOperator bool
	// followed are the lines it ran that were read, with or without a GIT_CONFIG_ variable
	// set: the readings of a line have most of them in common.
	followed map[string]bool
}

// follow reads a line that runs from this one. What runs a line of its own (a substitution,
// sh -c, eval, cmd /c, -Command) is followed maxDepth deep; deeper, the line is one the rules
// cannot see, which only the user may run: four nested shells got past a deny rule (fuzzing,
// 2026-11-20).
func (t *takenApart) follow(line string, configured bool) {
	line = shown(line)
	key := fmt.Sprint(configured, " ", line)
	if t.followed[key] {
		return
	}
	t.followed[key] = true
	if t.depth >= maxDepth {
		t.unseen = append(t.unseen, "")
		return
	}
	out, unseen, built := commandsAfter(line, t.depth+1, configured, t.bare)
	t.out, t.unseen, t.built = append(t.out, out...), append(t.unseen, unseen...), append(t.built, built...)
}

// runsValue is a word that sets what a shell runs, or runs for another name: bash's BASH_ENV
// and PS4 with a substitution in them, and the tables of its and zsh's aliases, functions and
// programs, as in aliases[p]='git push' and aliases=(p 'git push').
var runsValue = regexp.MustCompile("(?s)^(?:(?:BASH_ENV|PS4)=.*(?:[$<]\\(|`|/dev/(?:stdin|fd/)|/proc/)|" +
	"(?:BASH_ALIASES|BASH_CMDS|aliases|galiases|saliases|functions|commands)(?:\\[.*\\]\\+?=|\\+?=\\())")

// take adds the commands of segments, which run one after the other. In those of the shell
// reader (whole) each word is one field, and a parenthesis in one is part of it.
func (t *takenApart) take(segs []string, configured, whole bool) {
	for _, seg := range segs {
		if !whole {
			seg = strings.Trim(seg, "(){} \t'\"")
		}
		fields := withoutRedirections(strings.Fields(seg), whole)
		if !whole {
			for i, w := range fields {
				fields[i] = withoutClosedGroup(w)
			}
		} else if n := len(fields) - 1; n >= 0 && strings.Count(fields[n], "}") > strings.Count(fields[n], "{") {
			// zsh ends a group at a } wherever it stands: { git push }, { git push}.
			if fields[n] = strings.TrimSuffix(fields[n], "}"); fields[n] == "" {
				fields = fields[:n]
			}
		}
		if slices.ContainsFunc(fields, func(w string) bool { return runsValue.MatchString(shown(unquoted(w))) }) {
			t.unseen = append(t.unseen, "")
		}
		// A GIT_CONFIG_ variable set on the line, exported (export, declare -x) or
		// assigned again once it was, reaches every git after it, not only the one it
		// stands before (audit #38).
		configured = configured || setsGitConfig(fields)
		// env -S splits a string into the command it runs, and a GIT_CONFIG_ variable
		// before git may give it an alias.
		envS, gitConfig := false, configured
		// all are the command's words with its launchers, which begin at launched; by is the
		// last of them, and given the number of the one that gives it words of its input.
		all, launched, by, given := fields, -1, "", 0
		wrapped := 0
		for len(fields) > 0 {
			// A subshell or a group after a keyword or a launcher: ! (git push),
			// time { git push; }, if (git push); then (found by fuzzing on 2026-11-20).
			// A { the shell reader left in a longer word is a brace's: {git,push}.
			if g := strings.TrimLeft(fields[0], "({"); g != fields[0] && (!whole || g == "") {
				if fields[0] = g; g == "" {
					fields = fields[1:]
				}
				continue
			}
			f := unquoted(fields[0])
			name := ""
			for _, n := range programNames(fields[0]) {
				if _, ok := wrappers[plainWrapper(n)]; ok {
					name = n
					break
				}
			}
			valued, wrapper := wrappers[plainWrapper(name)]
			// What uv run and the like run, which has their options and subcommand off.
			var runs []string
			if !wrapper {
				for _, n := range programNames(fields[0]) {
					if words, ok := runners[n].command(fields[1:]); ok {
						name, runs = n, words
						break
					}
				}
			}
			switch {
			case f == "coproc":
				// bash's and zsh's coproc runs the command after it, or the group after the
				// name it gives it: coproc p { git push; }.
				fields = fields[1:]
				if len(fields) > 1 && strings.IndexAny(fields[1], "({") == 0 {
					fields = fields[1:]
				} else if len(fields) > 1 && slices.Contains([]string{"if", "while", "until", "for", "select"}, fields[1]) {
					t.unseen = append(t.unseen, "")
				}
			case slices.Contains(keywords, f):
				fields = fields[1:]
			case whole && (f == "for" || f == "select" || f == "function") && slices.ContainsFunc(fields, opensBody):
				// The shell reader cuts a body off, but not behind a redirection or zsh's
				// repeat: >f for x do git push; done.
				fields = fields[slices.IndexFunc(fields, opensBody)+1:]
			case f == "function" && len(fields) > 1:
				fields = fields[2:] // function f { git push; }: the body is read as commands
			case !whole && strings.Index(fields[0], "()") > 0 && shown(fields[0]) == fields[0]:
				// f() { git push; } and f(){ … }: so is this one's.
				if fields[0] = fields[0][strings.Index(fields[0], "()")+2:]; fields[0] == "" {
					fields = fields[1:]
				}
			case whole && assigns(fields[0], by) || !whole && strings.Index(f, "=") > 0:
				gitConfig = gitConfig || strings.HasPrefix(f, "GIT_CONFIG")
				fields = fields[1:] // VAR=value
			case wrapper || runs != nil:
				// A rule can name the wrapper itself, which runs what follows it: deny
				// sudo * stops sudo, whatever it runs. Past maxWrappers in one command
				// the line is one the rules no longer read whole, as past maxDepth.
				if wrapped++; wrapped <= maxWrappers {
					t.out = append(t.out, shown(strings.Join(append([]string{name}, unquotedWords(fields[1:])...), " ")))
				} else if wrapped == maxWrappers+1 {
					t.unseen = append(t.unseen, "")
				}
				if launched < 0 {
					launched = len(all) - len(fields)
				}
				by = plainWrapper(name)
				if fields = fields[1:]; runs != nil {
					fields = runs
					continue
				}
				if name = by; name == "xargs" || name == "parallel" {
					given = wrapped
				}
				// A line of its own: script -c 'git push', flock /tmp/l -c 'git push'.
				if line, ok := optionLine(name, fields); ok {
					t.follow(line, gitConfig)
					fields = nil
					continue
				}
				// Wrapper options such as env -i, and those with a value, such as
				// env -u NAME, sudo -u root and env -iu NAME, where the value is the rest
				// of the word or else the next word. repeat has none: its count is next.
				shell, mark := slices.Contains(inputRunners, name), ""
				for len(fields) > 0 && strings.HasPrefix(fields[0], "-") && name != "repeat" {
					opt := fields[0]
					shell = shell || startsShell(name, opt)
					if s, ok := envSplit(opt); ok && name == "env" {
						if envS = true; s != "" {
							fields[0] = s
						} else {
							fields = fields[1:]
						}
						break
					}
					fields = fields[1:]
					if m := inputMark(opt, fields); m != "" && given == wrapped {
						mark = strings.Map(held, literal(m))
					}
					if len(fields) > 0 && takesNext(opt, valued, wordOptions[name]) {
						fields = fields[1:]
					}
				}
				// Whatever stands for the input, it is {} from here: xargs -I % git %.
				for i := 0; mark != "" && i < len(fields); i++ {
					fields[i] = strings.ReplaceAll(fields[i], mark, "{}")
				}
				fields = skipOperands(name, fields)
				// parallel ::: 'git push' runs the words after the :::, each as a line.
				if shell && (len(fields) == 0 || strings.HasPrefix(fields[0], ":::")) {
					t.unseen = append(t.unseen, "")
				}
				// Some of rtk's own commands run what follows them.
				if name == "rtk" {
					for len(fields) > 0 && (slices.Contains(rtkRunners, fields[0]) || strings.HasPrefix(fields[0], "-")) {
						fields = fields[1:]
					}
				}
			default:
				goto done
			}
		}
	done:
		// timeout $t git push: with a blank in t, the program is another.
		if whole && launched >= 0 && slices.ContainsFunc(all[launched:len(all)-len(fields)], shifts) {
			t.built = append(t.built, "")
		}
		if len(fields) == 0 {
			if given > 0 && wrapped > given {
				// The input says what this launcher runs: echo git push | xargs env.
				t.unseen = append(t.unseen, "")
			}
			continue
		}
		raw := slices.Clone(fields)
		// What the words say once the shell has read them: 'push', "push" and pu""sh are
		// push, and zsh's =git is the program git.
		for i := range fields {
			fields[i] = shown(unquoted(fields[i]))
		}
		// The program by the name every spelling of it shares (programName).
		program := shown(raw[0])
		names := programNames(program)
		fields[0] = names[0]
		// Where the subcommand is, after git's own options, and whether they, or a
		// GIT_CONFIG_ variable, may rename it.
		sub, renamed := 1, false
		if fields[0] == "git" {
			sub, renamed = gitSubcommand(raw, fields)
			renamed = renamed || gitConfig
		}
		// A word of their input follows what xargs and parallel run, before parallel's own.
		args := raw
		if given > 0 {
			if i := slices.IndexFunc(raw, func(w string) bool { return strings.HasPrefix(w, ":::") }); i > 0 {
				args = raw[:i]
			}
			args = append(slices.Clone(args), "{}")
			sub = min(sub, len(args)-1)
		}
		switch {
		case strings.ContainsAny(raw[0], "$`{}") || (strings.ContainsAny(raw[0], "*?[") && raw[0] != "[" && raw[0] != "[["):
			// A glob or a brace in the program word is expanded to the program that runs.
			t.unseen = append(t.unseen, "")
		case wrapped > 0 && strings.HasPrefix(fields[0], "-"), strings.HasPrefix(raw[0], "~") && !strings.Contains(raw[0], "/"):
			// An option the launcher has and nobody here knows, and zsh's g=/usr/bin/git; ~g push.
			t.unseen = append(t.unseen, "")
		case (fields[0] == "alias" || fields[0] == "hash") && slices.ContainsFunc(fields[1:], func(w string) bool {
			return strings.Contains(w, "=") || fields[0] == "hash" && strings.HasPrefix(w, "-") && strings.Contains(w, "p")
		}):
			// An alias defined on the line may rename what runs after it, and so may hash -p.
			t.unseen = append(t.unseen, "")
		case envS && slices.ContainsFunc(raw, func(w string) bool { return strings.Contains(w, `\`) }):
			// env -S reads escapes of its own: env -S 'git\_push' runs git push.
			t.unseen = append(t.unseen, "")
		case renamed:
			t.unseen = append(t.unseen, fields[0])
		case sub < len(args) && strings.ContainsAny(args[sub], "$`"):
			t.unseen = append(t.unseen, fields[0])
		case sub < len(args) && strings.ContainsAny(args[sub], "*?[{"):
			// A glob or a brace may spell the subcommand: git pu*h runs git push. Which
			// words it may spell is for hidesFromDenyRules to say (mayExpand).
			t.unseen = append(t.unseen, fields[0]+" "+shown(unquoted(args[sub])))
		}
		if whole {
			words := []string{fields[0]}
			if slices.ContainsFunc(raw[1:min(sub, len(raw))], shifts) {
				words = append(words, "*")
			}
			for _, w := range args[min(sub, len(args)):] {
				pattern, _ := asPattern(w)
				words = append(words, pattern)
			}
			t.built = append(t.built, strings.Join(words, " "))
		}
		// What takes a line as one word, as env -S 'git push' and watch 'git push' do, has it
		// where the program is.
		if line := literal(program); program != raw[0] && line != program {
			t.follow(line+" "+strings.Join(raw[1:], " "), gitConfig)
		}
		simple := strings.Join(fields, " ")
		t.out = append(t.out, simple)
		for _, alt := range names[1:] {
			t.out = append(t.out, strings.Join(append([]string{alt}, fields[1:]...), " "))
		}
		if g := withoutGitOptions(fields); g != "" {
			t.out = append(t.out, g)
		}
		// script is the word a shell reads its commands from, or that may be its -c, and what
		// may be the run of uv run.
		script := ""
		switch r := runners[fields[0]]; {
		case slices.Contains(shells, fields[0]):
			line, file, fromInput := shellLine(fields[0], raw[1:])
			script = file
			if fromInput {
				t.unseen = append(t.unseen, "")
			}
			if line != "" {
				t.follow(line, gitConfig)
				if slices.Contains([]string{"fish", "csh", "tcsh"}, fields[0]) {
					// Their lines are read as sh's, and have words of their own: and git push.
					t.built = append(t.built, "")
				}
			}
		case (fields[0] == "." || fields[0] == "source") && len(raw) > 1:
			script = raw[1]
		case r.subs != nil:
			if rest := r.skipOptions(raw[1:]); len(rest) > 1 || len(rest) == 1 && shifts(rest[0]) {
				script = rest[0]
			}
		}
		switch file := literal(script); {
		case ownInput.MatchString(file):
			t.unseen = append(t.unseen, "")
		case unsaid.MatchString(file):
			t.built = append(t.built, "")
			if t.depth < maxDepth {
				rest := raw[slices.Index(raw, script)+1:]
				line, _, _ := commandsAfter(literal(strings.Join(rest, " ")), t.depth+1, gitConfig, t.bare)
				t.out = append(t.out, line...)
			}
		}
		// find runs the command after -exec and the like, up to ; or +, and with {} as
		// the program, each file it finds, which no rule sees.
		if fields[0] == "find" || fields[0] == "gfind" {
			for i := 1; i < len(fields); i++ {
				if !slices.Contains(findRunners, fields[i]) {
					continue
				}
				end := i + 1
				for end < len(fields) && fields[end] != ";" && fields[end] != "+" {
					end++
				}
				if end > i+1 && strings.Contains(fields[i+1], "{}") {
					t.unseen = append(t.unseen, "")
				}
				t.follow(strings.Join(raw[i+1:end], " "), gitConfig)
				i = end
			}
		}
		// So do the programs that are given a line with an option, and su, which reads
		// one from its input without it.
		if line, ok := optionLine(fields[0], raw[min(sub, len(raw)):]); ok {
			t.follow(line, gitConfig)
		} else if slices.Contains(inputRunners, fields[0]) {
			t.unseen = append(t.unseen, "")
		}
		if line, ok := gitLine(raw[min(sub, len(raw)):]); ok && fields[0] == "git" {
			t.follow(line, gitConfig)
		}
		// eval runs its words as a line, and trap its first one when its signal comes.
		if (fields[0] == "eval" || fields[0] == "trap") && len(fields) > 1 {
			first, end := 1, len(fields)
			if fields[0] == "trap" {
				first, end = trapLine(fields)
			}
			t.follow(literal(strings.Join(raw[first:end], " ")), gitConfig)
			if t.depth < maxDepth {
				// Without its quotes it is no line a shell reads, so it hides nothing either.
				bare, _, _ := commandsAfter(strings.Join(fields[first:end], " "), t.depth+1, gitConfig, true)
				t.out = append(t.out, bare...)
			}
		}
		// Windows' interpreters run their line too: cmd /c and PowerShell's -Command
		// are read as sh -c is, and what they hide from the rules is unseen.
		var inner string
		var hidden bool
		switch {
		case slices.Contains(cmdShells, fields[0]):
			inner, hidden = cmdLine(shownWords(raw[1:]))
		case slices.Contains(psShells, fields[0]):
			inner, hidden = psLine(shownWords(raw[1:]))
		}
		// segments splits at an operator inside quotes, which sh would not, but cmd and
		// PowerShell then would: their line is not what the segment shows.
		if hidden || (inner != "" && t.quotedOperator) {
			t.unseen = append(t.unseen, "")
		}
		if inner != "" {
			t.follow(inner, gitConfig)
		}
	}
}

var (
	// ownInput is what a shell reads instead of a file with its commands: what a process
	// substitution says, or its input. An option here is one nobody knows.
	ownInput = regexp.MustCompile(`^(?:[<=]\(|/dev/(?:stdin|fd/)|/proc/|-)`)
	// unsaid is a word built when the line runs that does not end like a file's name, as
	// "$HOME/.cargo/env" does.
	unsaid = regexp.MustCompile("(?s)^(?:\\$[\\w@*]*|\\$.*[)}]|`.*`)[^/.]*$")
)

// opensBody reports the word a loop's or a function's commands begin after.
func opensBody(word string) bool { return word == "do" || word == "{" }

// assigns reports a word that sets a variable for the command after it, as a shell reads one,
// or the launcher before it: env takes any with a = in it, and sudo any but a path. So
// /opt/a=b/git is a program, and so is $x=1, which a shell does not read as one.
func assigns(word, launcher string) bool {
	f := unquoted(word)
	switch {
	case assignment.MatchString(f):
		return true
	case strings.Index(f, "=") < 1 || shifts(word):
		return false
	}
	return launcher == "env" || launcher == "sudo" && f[0] != '/'
}

// asPattern is a word as a pattern of what it may be once the line runs: a * for what a
// variable or a substitution says, its own wildcards and braces, and any in quotes held
// (shown). several says that it may be no word, or more than one: a pattern of files, "$@", or
// a variable outside quotes, which a shell cuts at its blanks, so that anything may follow.
func asPattern(word string) (pattern string, several bool) {
	r := shellReader{text: []rune(shown(word))}
	var out strings.Builder
	for quoted := false; r.at < len(r.text); {
		from, c := r.at, r.text[r.at]
		if c == '"' {
			quoted = !quoted
			r.at++
			continue
		}
		r.piece(0, quoted)
		switch {
		case c == '$' || c == '`':
			if r.at == from+1 && r.at < len(r.text) {
				// piece leaves a variable's name where it is.
				if strings.ContainsRune("#?$!@*-", r.text[r.at]) {
					r.at++
				} else {
					for r.at < len(r.text) && strings.ContainsRune(flagLetters+"_0123456789", r.text[r.at]) {
						r.at++
					}
				}
			}
			out.WriteByte('*')
			if !quoted || slices.Contains(r.text[from:r.at], '@') {
				return out.String() + " *", true
			}
			if r.at < len(r.text) && strings.ContainsRune(":[", r.text[r.at]) {
				return out.String(), several // zsh reads on: "$x:t", "$x[1]"
			}
		case !quoted && strings.ContainsRune("*?[{", c):
			out.WriteRune(c)
			// {} is no brace: find and xargs put one word there.
			several = several || c != '{' || r.at == len(r.text) || r.text[r.at] != '}'
		default:
			said := string(r.text[from:r.at])
			if c == '\\' || c == '\'' && !quoted {
				said = literal(said)
			}
			for _, s := range said {
				if strings.ContainsRune(`*?[{\`, s) {
					out.WriteRune(heldAt + s)
				} else {
					out.WriteRune(held(s))
				}
			}
		}
	}
	return out.String(), several
}

// shifts reports a word of a launcher's, or one of git's own options, after which another word
// may be the command than it seems: it may be several words, or none, or an option whose
// letter shows only when the line runs.
func shifts(word string) bool {
	pattern, several := asPattern(word)
	option, _, _ := strings.Cut(pattern, "=")
	return several || strings.HasPrefix(option, "-") && strings.Contains(option, "*")
}

// setsGitConfig reports a word that assigns a GIT_CONFIG_ variable, wherever it stands:
// before a program, after env, export, declare -x or readonly.
func setsGitConfig(words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool {
		w = unquoted(strings.TrimLeft(w, "({"))
		return strings.HasPrefix(w, "GIT_CONFIG") && strings.Contains(w, "=")
	})
}

// shellDenyRule reports a deny rule that compares shell commands.
func shellDenyRule(r Rule) bool {
	ok, _ := path.Match(r.Tool, "shell")
	return ok && r.Effect == Deny && r.Command != ""
}

// hidesFromDenyRules reports a line that may run what a shell deny rule names without
// showing it. unseen: a program built when it runs or read from a shell's input ("$a push",
// "echo git push | sh"), the subcommand of a program a rule names, built, renamed or
// spelled by a glob that may be the rule's word ("git $sub", "git -c alias.p=push p",
// "git pu*h"), or a line that shells may read in another way. hidden: that, or another word
// that may be one the rule names, a flag among them (rm -f "$x"). No line at all hides
// everything: an execute request whose client could not read its command, such as an external
// agent's in a shape it does not know.
func hidesFromDenyRules(rules []Rule, cmd string) (unseen, hidden bool) {
	var patterns [][]string
	for _, r := range rules {
		if f := strings.Fields(denyPattern(r.Command)); shellDenyRule(r) && len(f) > 0 {
			patterns = append(patterns, f)
		}
	}
	if len(patterns) == 0 {
		return false, false
	}
	if strings.TrimSpace(cmd) == "" {
		return true, true
	}
	_, programs, built := commandsAfter(cmd, 0, false, false)
	unseen = slices.ContainsFunc(programs, func(u string) bool {
		program, glob, globbed := strings.Cut(u, " ")
		return u == "" || slices.ContainsFunc(patterns, func(f []string) bool {
			return f[0] == program && (!globbed || len(f) < 2 || mayExpand(glob, f[1]))
		})
	})
	hidden = unseen || slices.ContainsFunc(built, func(c string) bool {
		words := strings.Fields(c)
		return len(words) == 0 || slices.ContainsFunc(patterns, func(f []string) bool { return mayBe(f, words) })
	})
	return unseen, hidden
}

// mayBe reports whether a command, its words as asPattern writes them, may be one rule names
// once what it builds is known: rm -f * may be rm -f -r x, and git * log git push log. A rule
// that names flags finds them anywhere, so there only the other words keep their places, as in
// floatingFlagsMatch. An exact rule names a command with nothing more.
func mayBe(rule, words []string) bool {
	if rule[0] != words[0] || rule[0] == "*" {
		return false
	}
	exact := rule[len(rule)-1] != "*"
	if !exact {
		rule = rule[:len(rule)-1]
	}
	built := func(w string) bool { return strings.ContainsAny(w, "*?[{") }
	// To path.Match no * is a /, which a variable may well say.
	could := func(w, named string) bool {
		return built(w) && mayExpand(strings.ReplaceAll(w, "/", "|"), strings.ReplaceAll(named, "/", "|"))
	}
	names, flags := splitFlags(rule)
	if slices.Contains(rule, "--") {
		flags = append(flags, "--")
	}
	have := words
	if len(flags) > 0 {
		have, _ = splitFlags(words)
	}
	for i := 1; i < len(names); i++ {
		if i >= len(have) {
			return false
		}
		if built(have[i]) || shown(have[i]) != names[i] {
			return could(have[i], names[i])
		}
	}
	if exact && len(have) > len(names) {
		return !slices.ContainsFunc(have[len(names):], func(w string) bool { return !built(w) })
	}
	if i := slices.Index(words, "--"); i > 0 {
		words = words[:i]
	}
	return slices.ContainsFunc(words[1:], func(w string) bool {
		return slices.ContainsFunc(flags, func(flag string) bool { return could(w, flag) })
	})
}

// flagLetters are what a cluster of flags is written with.
const flagLetters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// mayExpand reports whether a word with a glob or a brace in it may become word, a deny
// rule's word after its program, once the shell expands it: pu*h may be push, and * or
// -?f may be -rf, a cluster of flags read as a set (flagSetMatches), while *.o may be
// neither. A brace may be anything, but {} only the name of a file, which find and xargs
// put there, and no flag.
func mayExpand(glob, word string) bool {
	if word == "*" {
		return true
	}
	if rest := strings.ReplaceAll(glob, "{}", ""); rest != glob && flagWord(word) && !strings.ContainsAny(rest, "-*?[{") {
		return false
	}
	if strings.Contains(glob, "{") {
		return true
	}
	if ok, err := path.Match(glob, word); ok || err != nil {
		return true
	}
	return isCluster(word) && strings.ContainsAny(glob[:1], "-*?[") && strings.Trim(glob, flagLetters+"-*?[]!^") == ""
}

// gitValueOptions are git's global options that take a separate value.
var gitValueOptions = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--super-prefix", "--attr-source", "--exec-path"}

// gitSubcommand returns where a git command's subcommand is, after git's own options, and
// whether those may rename it: an alias or an included file set with -c, or a -c value
// built when the line runs, or --config-env, which sets anything from a variable.
func gitSubcommand(raw, fields []string) (int, bool) {
	renamed := false
	i := 1
	for i < len(fields) && strings.HasPrefix(fields[i], "-") {
		opt, _, attached := strings.Cut(fields[i], "=")
		renamed = renamed || opt == "--config-env"
		if slices.Contains(gitValueOptions, opt) && opt != "--exec-path" && !attached && i+1 < len(fields) {
			i++
			key := strings.ToLower(fields[i])
			renamed = renamed || (opt == "-c" && (strings.ContainsAny(raw[i], "$`") || strings.HasPrefix(key, "alias.") || strings.HasPrefix(key, "include")))
		}
		i++
	}
	return i, renamed
}

// withoutGitOptions returns a git command without the global options before
// its subcommand, so a deny rule for "git push *" also matches
// "git -C . push" and "git -c a=b --no-pager push"; "" when fields is not a
// git command with such options.
func withoutGitOptions(fields []string) string {
	if fields[0] != "git" || len(fields) < 2 || !strings.HasPrefix(fields[1], "-") {
		return ""
	}
	i, _ := gitSubcommand(fields, fields)
	return strings.Join(append([]string{"git"}, fields[i:]...), " ")
}

// unquotedLine is a line with its lines joined and every quote and backslash taken out.
// A shell's line quoted inside another's, its quotes closed and reopened around an
// escaped one at each level, is not undone by trimming quotes, and its operators and
// words stay hidden in it; with the quotes gone they are in the clear. A deny rule is
// compared with it as well as with the line, which can only make the rules see more, as
// splitting at a quoted operator already does (found by fuzzing on 2026-11-20).
func unquotedLine(cmd string) string {
	return unquoted(joinLines(cmd))
}

// maxDepth is how deep commandsOf follows lines that run lines of their own.
const maxDepth = 3

// maxWrappers is how many wrappers in one command commandsOf gives a line of their own,
// for a rule that names one; a long chain of them would otherwise cost the square of
// its length.
const maxWrappers = 16

// joinLines removes each backslash before a line break, as a shell does before it
// reads the line: `git \⏎ push origin` runs git push, and a deny rule compared with its
// two lines apart saw neither (SEC-003; found by fuzzing on 2026-11-20). A backslash
// that is itself escaped is left, with its line break: there the line does end. Inside
// single quotes a shell keeps the pair, but a quoted line that reaches a shell through
// -c is read by that shell the same way, and joining it anywhere else only makes the
// rules see more.
func joinLines(cmd string) string {
	if !strings.Contains(cmd, "\\\n") && !strings.Contains(cmd, "\\\r\n") {
		return cmd
	}
	var b strings.Builder
	for i := 0; i < len(cmd); i++ {
		if cmd[i] != '\\' || i+1 == len(cmd) {
			b.WriteByte(cmd[i])
			continue
		}
		switch {
		case cmd[i+1] == '\n':
			i++
		case cmd[i+1] == '\r' && i+2 < len(cmd) && cmd[i+2] == '\n':
			i += 2
		default:
			b.WriteByte(cmd[i])
			b.WriteByte(cmd[i+1])
			i++
		}
	}
	return b.String()
}

// segments splits a command line at shell operators. An & right after < or > is part of
// a redirection (2>&1), not an operator, and splitting there would cut off the command
// after it; &> is split, which in sh it is.
func segments(cmd string) []string {
	parts := []string{cmd}
	for _, op := range shellOperators {
		var next []string
		for _, p := range parts {
			if op == "&" {
				next = append(next, splitAmpersand(p)...)
				continue
			}
			next = append(next, strings.Split(p, op)...)
		}
		parts = next
	}
	var out []string
	for _, p := range parts {
		if n := normalize(p); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// splitAmpersand splits p at each & that does not follow < or >.
func splitAmpersand(p string) []string {
	var out []string
	start := 0
	for i := 0; i < len(p); i++ {
		if p[i] == '&' && (i == 0 || (p[i-1] != '<' && p[i-1] != '>')) {
			out = append(out, p[start:i])
			start = i + 1
		}
	}
	return append(out, p[start:])
}

func commandMatches(pattern, cmd string) bool {
	pattern = normalize(pattern)
	if prefix, ok := strings.CutSuffix(pattern, " *"); ok {
		return cmd == prefix || strings.HasPrefix(cmd, prefix+" ")
	}
	if pattern == "*" {
		return true
	}
	return cmd == pattern
}

// PlainStar reports a rule whose command has a * that stands only for itself, as
// commandMatches reads one that is not a word of its own at the end: git push* stops the
// command written so and no push. In a literal rule that is what was meant.
func (r Rule) PlainStar() bool {
	pattern := normalize(r.Command)
	return !r.Literal && pattern != "*" && strings.Contains(strings.TrimSuffix(pattern, " *"), "*")
}

// flagAliases are, by program, the long names of options that a rule on the short ones
// must see, and the other way round: rm's --recursive is its -r, and git's --force is -f
// in every subcommand that has one. Other long options are words of their own.
var flagAliases = map[string]map[string]string{
	"rm":  {"--recursive": "-r", "--force": "-f"},
	"git": {"--force": "-f"},
}

// shortFlag is a flag word of program as the rules compare it: a long name by its short
// one (flagAliases), and rm's -R by its -r.
func shortFlag(program, w string) string {
	if short, ok := flagAliases[program][w]; ok {
		return short
	}
	if program == "rm" && letterCluster(w) {
		return strings.ReplaceAll(w, "R", "r")
	}
	return w
}

// letterCluster reports a word of single-letter flags, such as -rf.
func letterCluster(w string) bool {
	return len(w) > 1 && w[0] == '-' && strings.Trim(w[1:], flagLetters) == ""
}

// flagForm reads the flag words after the program as sets of letters: -rf, -fr, -r -f
// and rm's --recursive --force are one word, "-fr". A word of the form -x… with
// single-letter flags is merged with the cluster before it, and its letters sorted.
func flagForm(words []string) []string {
	var out []string
	var set string
	flush := func() {
		if set != "" {
			l := strings.Split(set, "")
			slices.Sort(l)
			out = append(out, "-"+strings.Join(slices.Compact(l), ""))
			set = ""
		}
	}
	for i, w := range words {
		if i > 0 {
			w = shortFlag(words[0], w)
		}
		if i > 0 && letterCluster(w) {
			set += w[1:]
			continue
		}
		flush()
		out = append(out, w)
	}
	flush()
	return out
}

// flagSetMatches is commandMatches with flag letters read as sets (flagForm), where the
// command may carry more letters than the rule names: `rm -rf *` stops rm -rfv x.
func flagSetMatches(pattern, cmd string) bool {
	prefix, star := strings.CutSuffix(normalize(pattern), " *")
	pw, cw := flagForm(strings.Fields(prefix)), flagForm(strings.Fields(cmd))
	if len(cw) < len(pw) || (!star && len(cw) != len(pw)) {
		return false
	}
	for i, w := range pw {
		if isCluster(w) && isCluster(cw[i]) && i > 0 {
			if strings.Trim(w[1:], cw[i][1:]) != "" {
				return false
			}
			continue
		}
		if cw[i] != w {
			return false
		}
	}
	return true
}

func isCluster(w string) bool { return len(w) > 1 && w[0] == '-' && w[1] != '-' }

// wordFlags are programs whose options are whole words behind one dash, find's -delete
// and go's -run, so a rule's flag is looked for there as a word and never as letters:
// find's -maxdepth and -links together are not its -delete.
var wordFlags = []string{"find", "go", "java", "javac", "gcc", "g++", "cc", "clang", "clang++", "terraform", "tofu", "openssl", "ffmpeg", "ffprobe", "xcodebuild", "ant", "mvn", "gradle"}

// flagWord reports a word that is an option: not a lone -, and not the -- that ends them.
func flagWord(w string) bool { return len(w) > 1 && w[0] == '-' && w != "--" }

// splitFlags returns a command's words that are no options, in order, and its options as
// the rules compare them (shortFlag). What follows a -- is no option.
func splitFlags(words []string) (rest, flags []string) {
	for i, w := range words {
		switch {
		case i > 0 && w == "--":
			return append(rest, words[i+1:]...), flags
		case i > 0 && flagWord(w):
			flags = append(flags, shortFlag(words[0], w))
		default:
			rest = append(rest, w)
		}
	}
	return rest, flags
}

// floatingFlagsMatch is how a deny rule that ends in * finds the flags it names wherever
// they stand on the command, up to a --: rm -r * stops rm build -rf, which GNU's rm runs
// as rm -rf build, and git push --force * stops git push origin main --force and, by
// flagAliases, git push -f origin. flagSetMatches reads them only where the rule has
// them. The rule's other words are compared in order with the command's other words, so
// the subcommand stays where it is. A flag of letters may be spread over the command's
// clusters, as in flagSetMatches; any other is a word, with or without a value after =,
// so --force-with-lease is not --force. A rule can only stop more this way, and a word of
// a quoted text that reads as the rule's flag stops the command too, as an operator in
// one already does (segments).
//
// Not for a launcher or a shell, whose options come before the command they run and
// whose line holds that command's own: sudo -i * is not sudo ls -i. Nor for a rule with
// a -- of its own, which says where its flags end.
func floatingFlagsMatch(pattern, cmd string) bool {
	prefix, star := strings.CutSuffix(normalize(pattern), " *")
	pw, cw := strings.Fields(prefix), strings.Fields(cmd)
	if !star || len(pw) == 0 || len(cw) == 0 || pw[0] != cw[0] || slices.Contains(pw, "--") {
		return false
	}
	if _, launcher := wrappers[pw[0]]; launcher || slices.Contains(shells, pw[0]) || slices.Contains(cmdShells, pw[0]) || slices.Contains(psShells, pw[0]) {
		return false
	}
	want, wantFlags := splitFlags(pw)
	have, haveFlags := splitFlags(cw)
	if len(wantFlags) == 0 || len(have) < len(want) || !slices.Equal(want, have[:len(want)]) {
		return false
	}
	letters := ""
	for _, f := range haveFlags {
		if letterCluster(f) {
			letters += f[1:]
		}
	}
	byWord := slices.Contains(wordFlags, pw[0])
	for _, f := range wantFlags {
		if slices.ContainsFunc(haveFlags, func(h string) bool {
			return h == f || (strings.HasPrefix(f, "--") && strings.HasPrefix(h, f+"="))
		}) {
			continue
		}
		if byWord || !letterCluster(f) || strings.Trim(f[1:], letters) != "" {
			return false
		}
	}
	return true
}

// matchCommand: a deny rule matches if any command the line runs matches.
// An exact or literal allow rule matches exactly the line it names, as
// written, operators included, since that is what the user approved; a
// prefix allow rule matches only a single plain command.
func (r Rule) matchCommand(cmd string) bool {
	if r.Effect == Deny {
		if r.Literal {
			return exactForm(cmd) == exactForm(r.Command)
		}
		pattern := denyPattern(r.Command)
		commands := simpleCommands(cmd)
		if u := unquotedLine(cmd); u != cmd {
			bare, _, _ := commandsAfter(u, 0, false, true)
			commands = append(commands, bare...)
		}
		return slices.ContainsFunc(commands, func(s string) bool {
			return commandMatches(pattern, s) || flagSetMatches(pattern, s) || floatingFlagsMatch(pattern, s)
		})
	}
	pattern := normalize(r.Command)
	if r.Literal || (pattern != "*" && !strings.HasSuffix(pattern, " *")) {
		return exactForm(cmd) == exactForm(r.Command)
	}
	segs := segments(cmd)
	if len(segs) != 1 || !plain(cmd) {
		return false
	}
	return commandMatches(r.Command, segs[0])
}

func (r Rule) matchPath(root, p string) bool {
	// Both spelled without macOS's data volume name, which is another spelling of the
	// same place (SEC-005).
	p = environment.Unaliased(filepath.Clean(p))
	return slices.ContainsFunc(r.paths(goruntime.GOOS, root), func(pattern string) bool { return r.matchPattern(pattern, root, p) })
}

func (r Rule) matchPattern(pattern, root, p string) bool {
	if r.Literal {
		if filepath.IsAbs(pattern) {
			return environment.FoldPath(filepath.Clean(pattern)) == environment.FoldPath(p)
		}
		for _, rt := range canonical(root) {
			if environment.FoldPath(filepath.Join(rt, filepath.FromSlash(pattern))) == environment.FoldPath(p) {
				return true
			}
		}
		return false
	}
	// Globs ignore case, as macOS volumes do, so SECRETS/key is secrets/key.
	if filepath.IsAbs(pattern) {
		name := environment.FoldPath(strings.TrimPrefix(filepath.ToSlash(p), "/"))
		for _, pat := range absSpellings(pattern) {
			if environment.MatchGlob(environment.FoldPath(strings.TrimPrefix(filepath.ToSlash(pat), "/")), name) {
				return true
			}
		}
		return false
	}
	for _, rt := range canonical(root) {
		if within(p, rt) {
			rel := strings.TrimPrefix(environment.FoldPath(p)[len(environment.FoldPath(rt)):], string(filepath.Separator))
			return environment.MatchGlob(environment.FoldPath(pattern), filepath.ToSlash(rel))
		}
	}
	return false
}

// paths is what r's path names in a session rooted at root, as matching reads it on goos: one
// place, but for a deny rule that starts with a slash on Windows. /Users/me/x was
// Users/me/x in the project there. It stays that, and is also C:/Users/me/x, where a program
// finds it (environment.OnDrive). An allow rule covers no more than it did.
func (r Rule) paths(goos, root string) []string {
	read := func(p string) string { return environment.Unaliased(TrimDotSlash(rulePath(goos, p, r.Literal))) }
	out := []string{read(r.Path)}
	if goos == "windows" && r.Effect == Deny {
		if p := read(environment.OnDrive(root, r.Path)); p != out[0] {
			out = append(out, p)
		}
	}
	return out
}

// rulePath is a rule's path as matching reads it on goos. On Windows a backslash
// is a separator there, as a slash is, so src\** is src/** and matches src\a.go
// (NFR-XPLAT-003); elsewhere a backslash in a glob escapes the next character. A
// literal path is joined to the root as it is, which on Windows reads either.
func rulePath(goos, pattern string, literal bool) string {
	if goos == "windows" && !literal {
		return strings.ReplaceAll(pattern, `\`, "/")
	}
	return pattern
}

// TrimDotSlash drops a leading ./ from a rule's path, as Claude Code's documentation
// writes Read(./.env): compared segment by segment, the . matches no file, and a deny
// rule written so would protect nothing. A path that is only ./ stays as it is, so it
// never turns into a rule for every path.
func TrimDotSlash(p string) string {
	for {
		rest, ok := strings.CutPrefix(p, "./")
		rest = strings.TrimLeft(rest, "/")
		if !ok || rest == "" {
			return p
		}
		p = rest
	}
}

// absSpellings returns an absolute pattern under each spelling of its
// folders without globs, so /tmp/** also matches the resolved
// /private/tmp/... paths reach the broker as.
func absSpellings(pattern string) []string {
	parts := strings.Split(filepath.ToSlash(pattern), "/")
	i := slices.IndexFunc(parts, func(s string) bool { return strings.ContainsAny(s, "*?[") })
	if i < 0 {
		i = len(parts)
	}
	prefix, rest := strings.Join(parts[:i], "/"), strings.Join(parts[i:], "/")
	if prefix == "" {
		return []string{pattern}
	}
	var out []string
	for _, sp := range canonical(filepath.FromSlash(prefix)) {
		out = append(out, path.Join(filepath.ToSlash(sp), rest))
	}
	return append(out, pattern)
}

// PathSpellings are the absolute paths, with slashes and with the rule's wildcards, that its
// path stands for in a session rooted at root: under each spelling of the folders on the way.
func (r Rule) PathSpellings(root string) []string {
	var out []string
	for _, pattern := range r.paths(goruntime.GOOS, root) {
		if filepath.IsAbs(pattern) {
			for _, p := range absSpellings(pattern) {
				out = append(out, filepath.ToSlash(p))
			}
			continue
		}
		for _, rt := range canonical(root) {
			out = append(out, filepath.ToSlash(filepath.Join(rt, filepath.FromSlash(pattern))))
		}
	}
	return out
}

// writeTools are the two ways to write a file, which the model chooses between and an
// external agent's writes are judged as the second of.
var writeTools = map[string]string{"write_file": "edit_file", "edit_file": "write_file"}

// toolMatches reports whether r's tool names tool. A deny rule on a path that names one
// way to write a file holds for the other too: the rule is about the path, and which tool
// the model picks must not decide it. An allow rule stays as narrow as it was written.
func (r Rule) toolMatches(tool string) bool {
	if ok, _ := path.Match(r.Tool, tool); ok {
		return true
	}
	if other, both := writeTools[tool]; both && r.Effect == Deny && r.Path != "" {
		ok, _ := path.Match(r.Tool, other)
		return ok
	}
	return false
}

// Matches reports whether r applies to req in a session rooted at root. An
// allow rule with a path must cover every path the call touches; a deny rule
// with a path matches if any path does. A deny rule holds for an external agent's MCP
// tool by its name too (Request.MCPTool).
func (r Rule) Matches(req Request, root string) bool {
	if !r.toolMatches(req.Tool) && (r.Effect != Deny || !slices.ContainsFunc(req.Names(), r.toolMatches)) {
		return false
	}
	switch {
	case r.Command != "":
		return req.Command != "" && r.matchCommand(req.Command)
	case r.Path != "":
		if len(req.Paths) == 0 {
			return false
		}
		match := func(p string) bool { return r.matchPath(root, p) }
		if r.Effect == Deny {
			return slices.ContainsFunc(req.Paths, match)
		}
		for _, p := range req.Paths {
			if !match(p) {
				return false
			}
		}
		return true
	}
	return true
}

// DeniedPathPatterns turns path deny rules into regular expressions over
// absolute paths, for a sandbox: without an approval to stop a command, a deny
// rule has to hold for the shell as well (ENV-009). read lists what no command
// may touch, and write what it may read but not change.
//
// A pattern matches every path the rule's own matching does (matchPath; SEC-022,
// issue 101): the path a trailing ** follows as well as what is under it, an absolute
// path under each spelling of its folders, and a name whose *, ? or [ is escaped. It
// also matches what is under a match, which the broker does not say of a rule for one
// file: the sandbox is never the weaker of the two. A rule gives one pattern for each
// spelling.
func DeniedPathPatterns(rules []Rule, root string) (read, write []string) {
	for _, r := range rules {
		reads, ok := sandboxRule(r)
		if !ok {
			continue
		}
		for _, sp := range sandboxSpellings(r, root) {
			re := "^" + regexp.QuoteMeta(sp.base) + segmentsRegex(sp.segs, r.Literal) + "(/.*)?$"
			if reads && !slices.Contains(read, re) {
				read = append(read, re)
			}
			if !reads && !slices.Contains(write, re) {
				write = append(write, re)
			}
		}
	}
	return read, write
}

// DeniedPathMoves are regular expressions for the paths a sandboxed command must not
// rename or remove, or a deny rule on a path would hold only until its folder had
// another name: mv conf conf2 && cat conf2/key (SEC-022, issue 101). They are each
// denied path and each folder above it, inside root for a rule relative to it and
// inside one of folders, which commands can write, for an absolute one. The folders
// themselves are left out, and so is what a ** stands for, which is any folder: a
// rule such as **/.env still matches under a folder's new name, as long as that is in
// the place the rule is about.
func DeniedPathMoves(rules []Rule, root string, folders []string) []string {
	var out []string
	for _, r := range rules {
		if _, ok := sandboxRule(r); !ok {
			continue
		}
		for _, sp := range sandboxSpellings(r, root) {
			for i := 1; i <= len(sp.segs); i++ {
				if !r.Literal && sp.segs[i-1] == "**" {
					continue
				}
				if sp.base == "" && !movableIn(sp.segs[:i], r.Literal, folders) {
					continue
				}
				re := "^" + regexp.QuoteMeta(sp.base) + segmentsRegex(sp.segs[:i], r.Literal) + "$"
				if !slices.Contains(out, re) {
					out = append(out, re)
				}
			}
		}
	}
	return out
}

// DeniedPathFinds are regular expressions for the paths a deny rule with a ** names,
// to be found in the folders commands can write at each command's start, so that the
// folders above each one keep their names too (OQ-064, issue 124). DeniedPathMoves
// leaves out what a ** stands for, any folder, so on a Mac, where the sandbox judges a
// path by its name, `mv sub "$TMPDIR/sub"` would take what such a rule closes out of
// the place the rule is about. Linux's sandbox needs none: its mounts move with the
// folders they are in.
func DeniedPathFinds(rules []Rule, root string) []string {
	var out []string
	for _, r := range rules {
		if _, ok := sandboxRule(r); !ok || r.Literal {
			continue
		}
		for _, sp := range sandboxSpellings(r, root) {
			if !slices.Contains(sp.segs, "**") {
				continue
			}
			re := "^" + regexp.QuoteMeta(sp.base) + segmentsRegex(sp.segs, false) + "$"
			if !slices.Contains(out, re) {
				out = append(out, re)
			}
		}
	}
	return out
}

// sandboxRule reports whether r is a deny rule on a path, which a sandbox has to keep,
// and whether it closes reading too or only writing.
func sandboxRule(r Rule) (reads, ok bool) {
	covers := func(tools ...string) bool {
		return slices.ContainsFunc(tools, func(t string) bool {
			ok, _ := path.Match(r.Tool, t)
			return ok
		})
	}
	if r.Effect != Deny || r.Path == "" {
		return false, false
	}
	if covers("read_file", "grep", "glob", "list_dir") {
		return true, true
	}
	return false, covers("write_file", "edit_file")
}

// sandboxSpelling is a rule's path as a sandbox sees it: the folder it is relative to,
// or none for an absolute one, and its segments with the empty ones and a trailing **
// dropped.
type sandboxSpelling struct {
	base string
	segs []string
}

// sandboxSpellings reads r's path as matchPath does, under each spelling of the root
// or, for an absolute path, of its folders: a sandbox judges the resolved path, so a
// rule for /tmp/x has to be written for /private/tmp/x.
func sandboxSpellings(r Rule, root string) []sandboxSpelling {
	pattern := environment.Unaliased(TrimDotSlash(filepath.ToSlash(rulePath(goruntime.GOOS, r.Path, r.Literal))))
	split := func(p string) []string {
		segs := slices.DeleteFunc(strings.Split(p, "/"), func(s string) bool { return s == "" })
		for !r.Literal && len(segs) > 0 && segs[len(segs)-1] == "**" {
			segs = segs[:len(segs)-1]
		}
		return segs
	}
	var out []sandboxSpelling
	if strings.HasPrefix(pattern, "/") || filepath.IsAbs(pattern) {
		spelled := []string{pattern}
		if r.Literal {
			for _, sp := range canonical(filepath.FromSlash(pattern)) {
				spelled = append(spelled, filepath.ToSlash(sp))
			}
		} else {
			spelled = append(spelled, absSpellings(pattern)...)
		}
		for _, sp := range spelled {
			out = append(out, sandboxSpelling{segs: split(sp)})
		}
		return out
	}
	if r.Literal {
		pattern = path.Clean(pattern)
	}
	for _, rt := range append([]string{root}, canonical(root)...) {
		out = append(out, sandboxSpelling{base: strings.TrimSuffix(filepath.ToSlash(rt), "/"), segs: split(pattern)})
	}
	return out
}

// movableIn reports whether the absolute path segs spell is strictly inside one of
// folders, judged by its folders without patterns.
func movableIn(segs []string, literal bool, folders []string) bool {
	plain := "/"
	whole := true
	for _, seg := range segs {
		name, ok := plainSegment(seg, literal)
		if !ok {
			whole = false
			break
		}
		plain = path.Join(plain, name)
	}
	p := filepath.FromSlash(plain)
	return slices.ContainsFunc(folders, func(f string) bool {
		return within(p, f) && !(whole && within(f, p))
	})
}

// plainSegment is the name a segment without a pattern spells, its escapes read.
func plainSegment(seg string, literal bool) (string, bool) {
	if literal || goruntime.GOOS == "windows" {
		return seg, literal || !strings.ContainsAny(seg, "*?[")
	}
	var b strings.Builder
	runes := []rune(seg)
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '*', '?', '[':
			return "", false
		case '\\':
			if i++; i == len(runes) {
				return "", false
			}
		}
		b.WriteRune(runes[i])
	}
	return b.String(), true
}

// segmentsRegex writes segs as a regular expression that ignores case, as path rules
// do, each after a slash; a ** between two of them is any number of folders.
func segmentsRegex(segs []string, literal bool) string {
	var b strings.Builder
	for i, seg := range segs {
		if i == 0 || literal || segs[i-1] != "**" {
			b.WriteString("/")
		}
		if !literal && seg == "**" {
			b.WriteString("(.*/)?")
			continue
		}
		b.WriteString(segmentRegex(seg, literal))
	}
	return b.String()
}

// segmentRegex writes one segment of a path as path.Match reads it: * and ? within
// the segment, a class, and a backslash before a character that is then itself, which
// is how ProtectRule writes a name such as [id] (escapeGlob). On Windows a backslash
// is a separator and never reaches here (rulePath).
func segmentRegex(seg string, literal bool) string {
	var b strings.Builder
	runes := []rune(norm.NFC.String(seg))
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case !literal && c == '\\' && i+1 < len(runes) && goruntime.GOOS != "windows":
			i++
			b.WriteString(runeRegex(runes[i]))
		case !literal && c == '*':
			b.WriteString("[^/]*")
		case !literal && c == '?':
			b.WriteString(oneCharRegex)
		case !literal && c == '[':
			// One left open matches itself.
			class, n := classRegex(runes[i:])
			if n == 0 {
				b.WriteString(`\[`)
				continue
			}
			b.WriteString(class)
			i += n - 1
		default:
			b.WriteString(runeRegex(c))
		}
	}
	return b.String()
}

// oneCharRegex is any one character of a name. Seatbelt reads a pattern byte by
// byte against a path whose accented letters are spelled as a letter and its marks,
// so [^/] is not one character there: s?cret did not match s\u00e9cret (tried on
// the real Seatbelt, 2026-12-06). This is one ASCII character with the marks after
// it, or a run of others; it names no byte above ASCII, so both sandboxes' kinds of
// regular expression read it alike, and for a run of characters outside ASCII it
// says more than ?, which for a deny rule is the safe side.
const oneCharRegex = `([ -.0-~][^ -~]*|[^ -~]+)`

// runeRegex matches c in either case. A quote cannot be written in a Seatbelt
// profile, so it is any character. A letter outside ASCII is never put in a class,
// which Seatbelt reads as single bytes ([\u00e9\u00c9] matched neither): it is
// written out in each case, composed and as a letter with its marks, so a name
// holds however the disk or the rule spells it.
func runeRegex(c rune) string {
	switch {
	case c == '"':
		return "."
	case c < utf8.RuneSelf && unicode.ToLower(c) != unicode.ToUpper(c):
		return "[" + string(unicode.ToLower(c)) + string(unicode.ToUpper(c)) + "]"
	case c < utf8.RuneSelf:
		return regexp.QuoteMeta(string(c))
	}
	var forms []string
	for _, v := range []rune{c, unicode.ToLower(c), unicode.ToUpper(c)} {
		for _, f := range []string{norm.NFC.String(string(v)), norm.NFD.String(string(v))} {
			if f = regexp.QuoteMeta(f); !slices.Contains(forms, f) {
				forms = append(forms, f)
			}
		}
	}
	if len(forms) == 1 {
		return forms[0]
	}
	return "(" + strings.Join(forms, "|") + ")"
}

// classRegex writes path.Match's class at the start of runes, in either case, and
// says how many runes it took, or 0 for one that is not closed. A class that is
// negated, or names a character the sandboxes' two kinds of regular expression write
// differently or a letter outside ASCII, becomes any character of a name
// (oneCharRegex): for a deny rule, more is the safe side.
func classRegex(runes []rune) (string, int) {
	type span struct{ lo, hi rune }
	var spans []span
	i, simple := 1, true
	if i < len(runes) && runes[i] == '^' {
		i, simple = i+1, false
	}
	member := func() (rune, bool) {
		if i < len(runes) && runes[i] == '\\' && goruntime.GOOS != "windows" {
			i, simple = i+1, false
		}
		if i >= len(runes) {
			return 0, false
		}
		c := runes[i]
		if strings.ContainsRune(`]\^-"/[`, c) || c >= utf8.RuneSelf {
			simple = false
		}
		i++
		return c, true
	}
	for {
		if i >= len(runes) {
			return "", 0
		}
		if runes[i] == ']' && len(spans) > 0 {
			i++
			break
		}
		lo, ok := member()
		if !ok {
			return "", 0
		}
		hi := lo
		if i+1 < len(runes) && runes[i] == '-' && runes[i+1] != ']' {
			i++
			if hi, ok = member(); !ok {
				return "", 0
			}
		}
		spans = append(spans, span{lo, hi})
	}
	if !simple {
		return oneCharRegex, i
	}
	var b strings.Builder
	b.WriteString("[")
	seen := map[span]bool{}
	for _, s := range spans {
		for _, v := range []span{s, {unicode.ToLower(s.lo), unicode.ToLower(s.hi)}, {unicode.ToUpper(s.lo), unicode.ToUpper(s.hi)}} {
			if seen[v] || v.lo > v.hi {
				continue
			}
			seen[v] = true
			b.WriteRune(v.lo)
			if v.hi != v.lo {
				b.WriteString("-" + string(v.hi))
			}
		}
	}
	b.WriteString("]")
	return b.String(), i
}

// RuleFor is the rule "Allow always" creates for req: the literal command,
// or the literal path (relative to root when inside it), or the tool alone
// for a tool that names neither. It reports false for a request one rule
// cannot narrow, several paths or a command or file it does not show: a rule
// for the whole tool would allow far more than the user saw. And for a rule
// everywhere on a command that carries a credential (CarriesCredential).
func RuleFor(req Request, root string, scope Scope) (Rule, bool) {
	r := Rule{Effect: Allow, Tool: req.Tool, Scope: scope}
	switch {
	case req.PathUnsaid:
		return r, false
	case req.Command != "":
		// A rule everywhere is written into rules.yaml as the command stands, where a
		// password or a token in it would stay in the clear. A session's rule is kept in
		// its transcript, which holds the command already.
		if scope == ScopeGlobal && CarriesCredential(req.Command) {
			return r, false
		}
		r.Command, r.Literal = exactForm(req.Command), true
	case len(req.Paths) == 1:
		r.Path, r.Literal = req.Paths[0], true
		for _, rt := range canonical(root) {
			if rel, err := filepath.Rel(rt, req.Paths[0]); err == nil && !strings.HasPrefix(rel, "..") {
				r.Path = filepath.ToSlash(rel)
				break
			}
		}
	case len(req.Paths) > 1, req.Kind == KindExecute:
		return r, false
	case strings.HasPrefix(req.Tool, "acp:"), slices.Contains([]string{"edit_file", "read_file", "grep"}, req.Tool):
		// An external agent's tool is known only by its kind: "always" for reading
		// one calendar event would also have allowed deleting every calendar.
		return r, false
	}
	return r, true
}

// ProtectRule is the rule that keeps every tool away from p and what is under it
// (SEC-022): a deny rule, which holds in bypass, in search results and in the sandbox
// (DeniedPathPatterns). Inside root its path is written relative to it, as RuleFor
// writes one; elsewhere it is absolute. A trailing ** also matches p itself, so it
// holds for a file, a folder or what is not there yet. The sandbox's patterns are
// written from this stored form and read it as the broker does (issue 101), so a rule
// already in rules.yaml holds as it is; there p and the folders above it cannot be
// renamed either (DeniedPathMoves).
func ProtectRule(p, root string) Rule {
	p = filepath.Clean(p)
	pattern := escapeGlob(filepath.ToSlash(p))
	for _, rt := range canonical(root) {
		if rel, err := filepath.Rel(rt, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			pattern = escapeGlob(filepath.ToSlash(rel))
			break
		}
	}
	if pattern == "." {
		return Rule{Effect: Deny, Tool: "*", Path: "**"}
	}
	return Rule{Effect: Deny, Tool: "*", Path: pattern + "/**"}
}

// escapeGlob keeps a path's own *, ? and [ from reading as a pattern. On Windows a
// backslash in a glob is a separator (rulePath), so there a name with one of them
// stays as it is.
func escapeGlob(p string) string {
	if goruntime.GOOS == "windows" {
		return p
	}
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(p)
}

// RuleSource supplies the rules in force for a session, every scope
// together. An error means some rules could not be read; the broker then
// fails closed.
type RuleSource interface {
	Rules(sessionID string) ([]Rule, error)
}

// RuleSink stores a rule created by "Allow always".
type RuleSink interface {
	AddRule(sessionID string, r Rule) error
}
