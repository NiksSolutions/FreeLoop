package permission

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// safeLine is what a command that only reads may be spelled with: no expansion,
// substitution, redirection or operator but &&, and no glob.
var safeLine = regexp.MustCompile(`^[A-Za-z0-9_./:=,@%+ '"-]+( && [A-Za-z0-9_./:=,@%+ '"-]+)*$`)

// readOnlyGit are git's commands that only read, without options that write.
var readOnlyGit = []string{"status", "diff", "log", "show", "rev-parse", "ls-files", "blame"}

// neverReadOnly are options that make these programs write or run something.
var neverReadOnly = map[string][]string{
	"git":  {"--output", "--ext-diff", "--textconv", "-c", "--exec-path", "--open-files-in-pager", "-O"},
	"find": {"-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls"},
	"rg":   {"--pre", "--hostname-bin"},
	"grep": {"--devices"},
	"diff": {"--output"},
	"tail": {"-f", "-F"},
	"ls":   {},
	"cat":  {},
	"head": {},
	"wc":   {},
}

// ReadOnlyCommand reports a command that certainly only reads inside the project:
// listed programs, without options that write or run, naming no path above or
// outside it. It is for a token optimizer's rewrite in an agent that asks about
// anything it does not recognize: the agent runs git status without asking, and
// would ask about the same command with a program in front of it (HRN-019). What
// it does not recognize is not read-only: the broker then asks.
func ReadOnlyCommand(line string) bool {
	if !safeLine.MatchString(line) {
		return false
	}
	commands, ok := shellWords(line)
	if !ok {
		return false
	}
	for _, fields := range commands {
		if len(fields) == 0 {
			return false
		}
		bad, known := neverReadOnly[fields[0]]
		if !known {
			return false
		}
		args := fields[1:]
		if fields[0] == "git" && (len(args) == 0 || !slices.Contains(readOnlyGit, args[0])) {
			return false
		}
		for _, word := range args {
			if leavesProject(word) || forbiddenOption(word, bad) {
				return false
			}
		}
	}
	return true
}

// shellWords reads a line safeLine let through as the shell will: quotes end up
// joined to what touches them, so `--pr"e=x"` is --pre=x, and only a && outside
// them separates commands. Judging the line as written would judge something
// else than what runs. It reports an unterminated quote.
func shellWords(line string) (commands [][]string, ok bool) {
	var words []string
	var word strings.Builder
	var quote rune
	started, quoted := false, false
	end := func() {
		switch {
		case !started:
		case word.String() == "&&" && !quoted:
			commands = append(commands, words)
			words = nil
		default:
			words = append(words, word.String())
		}
		word.Reset()
		started, quoted = false, false
	}
	for _, c := range line {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, started, quoted = c, true, true
		case c == ' ':
			end()
		default:
			word.WriteRune(c)
			started = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	end()
	return append(commands, words), true
}

// leavesProject reports a word that names, or may name, a path above or outside
// the project: alone, or as an option's value in --file=/x, -f/x or -rf/x.
func leavesProject(word string) bool {
	if strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") {
		// Which letters of a short option take a value differs by program.
		return strings.Contains(word, "/") || strings.Contains(word, "..")
	}
	if strings.HasPrefix(word, "/") {
		return true
	}
	// A drive on Windows, C:x as well as C:/x, which is C:'s current folder there.
	if len(word) >= 2 && word[1] == ':' && (word[0]|0x20 >= 'a' && word[0]|0x20 <= 'z') {
		return true
	}
	for _, sep := range []string{"=/", ":/", ",/", "@/", "%/", "+/"} {
		if strings.Contains(word, sep) {
			return true
		}
	}
	isSep := func(c rune) bool { return c == '/' || c == '=' || c == ':' || c == ',' }
	return slices.Contains(strings.FieldsFunc(word, isSep), "..")
}

// forbiddenOption reports one of bad, however it is spelled: with a value after =,
// a short one with its value attached, and a long one cut short, which git accepts.
func forbiddenOption(word string, bad []string) bool {
	name, _, _ := strings.Cut(word, "=")
	if name == "--" {
		return false
	}
	for _, b := range bad {
		switch {
		case name == b:
			return true
		case strings.HasPrefix(name, "--") && strings.HasPrefix(b, name):
			return true
		case len(b) == 2 && b != "--" && strings.HasPrefix(word, b):
			return true
		}
	}
	return false
}

// followsLinks are options with which a program reads through symbolic links it
// meets, to wherever they lead; a link in the project could lead it anywhere.
var followsLinks = map[string][]string{
	"grep": {"-R", "--dereference-recursive"},
	"rg":   {"-L", "--follow"},
	"find": {"-L", "-H", "-follow"},
}

// ReadOnlyCommand is ReadOnlyCommand, also judged against the project's files, for a
// command run in dir, the folder the agent says it runs it in: every path the command
// may name (namedPaths) is followed from dir through symbolic links, and the command is
// not read-only when one leads out of the project, into a protected location, or to a
// file whose name says it holds secrets, which reading asks about (SEC-005, SEC-017);
// nor when it reads through the links it meets, nor when dir is not known or is not
// such a folder itself, nor when git would go by a repository there that is no .git
// (gitMayRun). What is not read-only is asked about.
func (p *Policy) ReadOnlyCommand(root, dir, line string) bool {
	if !ReadOnlyCommand(line) || !filepath.IsAbs(dir) {
		return false
	}
	// Through its links first, so that a name which does not exist is judged where it
	// would be, under the project's own spelling.
	dir = environment.Canonical(dir)
	if !p.readsSafely(root, dir) {
		return false
	}
	commands, _ := shellWords(line)
	for _, fields := range commands {
		if fields[0] == "git" && !p.gitMayRun(root, dir) {
			return false
		}
		for _, word := range fields[1:] {
			if followingLinks(fields[0], word) {
				return false
			}
			for _, name := range namedPaths(word) {
				if !p.readsSafely(root, filepath.Join(dir, name)) {
					return false
				}
			}
		}
	}
	return true
}

// gitMayRun reports that git, run in dir, a folder of the project's, goes by no repository
// that the project may have brought as plain files, whose settings name programs that git
// status and git diff start: neither dir nor a folder it is in looks like one. Claude Code asks
// before it runs git in such a folder.
func (p *Policy) gitMayRun(root, dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	dir = environment.Canonical(dir)
	own := []string{root}
	if !p.inside(own, dir) {
		return false
	}
	for ; p.inside(own, dir); dir = filepath.Dir(dir) {
		if environment.LooksBare(dir) {
			return false
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return true
}

// namedPaths are the paths a word may name: the word itself, which after -- is a file
// whatever it looks like; a short option's value attached after any of its letters,
// -f.env as much as -rf.env, since which letters take one differs by program; and what
// follows an =, a colon or a comma, as --file=.env names .env, and git's HEAD:.env and
// :.env name it as committed and as staged.
func namedPaths(word string) []string {
	names := []string{word}
	if strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") {
		for i := 2; i < len(word); i++ {
			names = append(names, word[i:])
		}
	}
	for i := range len(word) {
		if strings.IndexByte("=:,", word[i]) >= 0 {
			names = append(names, word[i+1:])
		}
	}
	return names
}

// followingLinks reports one of prog's options that follow links, a short one also
// among others in one word (-Rn).
func followingLinks(prog, word string) bool {
	for _, opt := range followsLinks[prog] {
		if word == opt || strings.HasPrefix(word, opt+"=") {
			return true
		}
		if len(opt) == 2 && !strings.HasPrefix(word, "--") && strings.HasPrefix(word, "-") && strings.ContainsRune(word[1:], rune(opt[1])) {
			return true
		}
	}
	return false
}

// readsSafely reports a path that leads to something in the project that is neither
// protected nor secret, after following links. The session's own folder only, not one
// added to it (ENV-011): what is let through unasked stays as narrow as it was.
func (p *Policy) readsSafely(root, path string) bool {
	real := environment.Canonical(path)
	own := []string{root}
	return p.inside(own, real) && p.readRefusal(real) == "" && !p.secret(own, []string{real})
}
