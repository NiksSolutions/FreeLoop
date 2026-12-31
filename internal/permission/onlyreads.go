package permission

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// OnlyReads reports a command line that writes nothing: listed programs, without options
// that write or run another, alone, in pipes and one after another. It is for plan mode in
// a sandbox that holds an agent and its commands to the project but none of them to reading
// (ENV-012). What a command reads it does not judge, since such a sandbox has nothing else
// of the computer's. A line it does not recognize is taken to write, and so is one that runs git
// in a folder it goes to, unless that is in the project in root and git may run there.
func (p *Policy) OnlyReads(root, line string) bool {
	return onlyReads(line, true, func(dir string) bool { return p.gitMayRun(root, dir) })
}

// readers are the programs that only read, each with the options that make it do more, and
// the letters that do so among others in one word, as in sort -uo.
var readers = map[string]struct {
	bad     []string
	letters string
}{
	"basename": {}, "cat": {}, "cd": {}, "cut": {}, "diff": {bad: neverReadOnly["diff"]}, "dirname": {}, "du": {}, "echo": {},
	"file": {bad: []string{"--compile"}, letters: "C"}, "find": {bad: neverReadOnly["find"]},
	"git":  {bad: append([]string{"--filters"}, neverReadOnly["git"]...), letters: "O"},
	"grep": {}, "head": {}, "jq": {}, "ls": {}, "nl": {}, "printf": {}, "pwd": {}, "realpath": {}, "rg": {bad: neverReadOnly["rg"]}, "sed": {},
	"sort": {bad: []string{"--output", "--compress-program"}, letters: "o"}, "stat": {}, "tail": {bad: []string{"--follow", "--retry"}, letters: "fF"},
	"test": {}, "tr": {}, "true": {}, "uniq": {}, "wc": {}, "which": {},
}

// gitReaders are git's commands that only read, besides readOnlyGit.
var gitReaders = []string{"cat-file", "describe", "for-each-ref", "grep", "ls-tree", "merge-base", "name-rev", "rev-list", "shortlog"}

var (
	// quietly is a redirection that writes no file. &> is none in sh, which runs what comes
	// after it as a command of its own.
	quietly = regexp.MustCompile(`^(?:[12]?> ?/dev/null|[12]>&[12])(?:[\s;|&]|$)`)
	// sedPrints is a script of sed's that prints lines by their numbers.
	sedPrints = regexp.MustCompile(`^(?:\d+|\$)(?:,(?:\d+|\$))?p(?:;(?:\d+|\$)(?:,(?:\d+|\$))?p)*$`)
	// printsText is a printf format that only prints. %n sets a variable, as -v does, whose name
	// bash runs what is in, a[$(rm x)], and some shells reckon the value of a %d.
	printsText = regexp.MustCompile(`^(?:[^%-]|%%|%-?[0-9]*s)(?:[^%]|%%|%-?[0-9]*s)*$`)
	// looksAtFile is what test asks about a file; of a variable it runs what is in the name.
	looksAtFile = regexp.MustCompile(`^-[defhLrswx]$`)
	// installed is a program by its name, or by its path where a system keeps it.
	installed = regexp.MustCompile(`^(?:(?:/usr)?/bin/)?([a-z]+)$`)
)

// program is the name of the one a command's first word starts, "" for one elsewhere.
func program(word string) string {
	if m := installed.FindStringSubmatch(word); m != nil {
		return m[1]
	}
	return ""
}

func onlyReads(line string, unwrap bool, gitMayRun func(dir string) bool) bool {
	commands, ok := plainCommands(line)
	if !ok || len(commands) == 0 {
		return false
	}
	// As Codex hands over every command: bash -lc 'rg foo'.
	if c := commands[0]; unwrap && len(commands) == 1 && len(c) == 3 && slices.Contains([]string{"bash", "sh", "zsh"}, program(c[0])) && (c[1] == "-c" || c[1] == "-lc") {
		return onlyReads(c[2], false, gitMayRun)
	}
	in, moved := "", false // the folder, once a cd said one
	for _, c := range commands {
		switch name, args := program(c[0]), c[1:]; {
		case !reader(c), name == "git" && moved && !gitMayRun(in):
			return false
		case name != "cd":
		case len(args) != 1 || strings.HasPrefix(args[0], "-") || strings.HasPrefix(args[0], "~"):
			in, moved = "", true
		case filepath.IsAbs(args[0]), strings.HasPrefix(args[0], "/"): // on Windows IsAbs is false for /x
			in, moved = args[0], true
		default:
			if moved = true; in != "" {
				in = filepath.Join(in, args[0])
			}
		}
	}
	return true
}

// reader reports a command, in the words the shell makes of it, that only reads.
func reader(words []string) bool {
	name, args := program(words[0]), words[1:]
	is, known := readers[name]
	if !known {
		return false
	}
	option := func(w string) bool { return strings.HasPrefix(w, "-") }
	switch name {
	case "git":
		if len(args) > 0 && args[0] == "--no-pager" {
			args = args[1:]
		}
		if len(args) == 0 || !slices.Contains(readOnlyGit, args[0]) && !slices.Contains(gitReaders, args[0]) {
			return false
		}
	case "sed":
		return len(args) > 1 && args[0] == "-n" && sedPrints.MatchString(args[1]) && !slices.ContainsFunc(args[2:], option)
	case "printf":
		return len(args) > 0 && printsText.MatchString(args[0])
	case "test":
		return len(args) == 2 && looksAtFile.MatchString(args[0])
	case "uniq":
		// The second file it names is one to write, also after -- or a - for its input.
		if slices.ContainsFunc(args, func(w string) bool { return !option(w) || w == "-" || w == "--" }) {
			return false
		}
	}
	return !slices.ContainsFunc(args, func(w string) bool {
		return forbiddenOption(w, is.bad) || option(w) && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, is.letters)
	})
}

// plainCommands are the commands of a line in the words the shell makes of them. ok is false
// for a line with more than words in it: an expansion, a redirection to a file, a group, a
// job in the background, or a pattern whose matches could be read as options.
func plainCommands(line string) (commands [][]string, ok bool) {
	var words []string
	var word strings.Builder
	started := false
	endWord := func() {
		if started {
			words = append(words, word.String())
		}
		word.Reset()
		started = false
	}
	for i := 0; i < len(line); i++ {
		if !started {
			if m := quietly.FindString(line[i:]); m != "" {
				// The match takes one more, which is read next.
				i += strings.LastIndexAny(m, "l12")
				continue
			}
		}
		switch c := line[i]; c {
		case ' ', '\t':
			endWord()
		case ';', '\n', '|', '&':
			twice := i+1 < len(line) && line[i+1] == c && (c == '|' || c == '&')
			if c == '&' && !twice {
				return nil, false
			}
			if twice {
				i++
			}
			endWord()
			switch {
			case len(words) > 0:
				commands = append(commands, words)
			case c != '\n':
				return nil, false
			}
			words = nil
		case '\'':
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			word.WriteString(line[i+1 : i+1+end])
			i, started = i+1+end, true
		case '"':
			for i++; i < len(line) && line[i] != '"'; i++ {
				switch line[i] {
				case '`', '!':
					return nil, false
				case '$':
					// Alone it stands for itself, as at the end of a pattern.
					if i+1 < len(line) && !strings.ContainsRune(`" |)/`, rune(line[i+1])) {
						return nil, false
					}
				case '\\':
					// Before the end of a line it joins the next one to it.
					if i+1 < len(line) && line[i+1] == '\n' {
						return nil, false
					}
					if i+1 < len(line) && strings.IndexByte("\\\"$`", line[i+1]) >= 0 {
						i++
					}
				}
				word.WriteByte(line[i])
			}
			if i >= len(line) {
				return nil, false
			}
			started = true
		case '\\':
			if i++; i >= len(line) || line[i] == '\n' {
				return nil, false
			}
			word.WriteByte(line[i])
			started = true
		case '$', '`', '<', '>', '(', ')', '{', '}', '!':
			return nil, false
		case '#', '*', '?', '[':
			// A comment, or a pattern that a file named -delete may match.
			if word.Len() == 0 || strings.HasPrefix(word.String(), "-") {
				return nil, false
			}
			word.WriteByte(c)
		default:
			word.WriteByte(c)
			started = true
		}
	}
	endWord()
	if len(words) > 0 {
		commands = append(commands, words)
	}
	return commands, true
}
