package permission

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// How a shell takes a line apart (SEC-002, SEC-003). segments and strings.Fields cut it at every
// operator and blank, which shows a line of its own in quotes, as in sh -c 'git push', but takes
// git -C "/My Projects/app" push for git Projects/app": every command after a value with a blank
// or an operator in it ran past the rules (review of 2026-12-30). So a deny rule is compared with
// what a shell makes of the line as well (read). It can only stop more that way.

// heldAt is where the characters begin that stand for the blanks and operators of a word, in a
// part of Unicode that no command has a use for.
const heldAt = 0xE000

// held is c in a word: a blank or an operator in quotes, behind a backslash or in a substitution
// does not end it, so another character is put in its place, which shown turns back.
func held(c rune) rune {
	switch {
	case c < 0x80 && strings.ContainsRune(" \t\r\n;|&", c):
		return heldAt + c
	case unicode.IsSpace(c):
		return heldAt + ' '
	}
	return c
}

// shown is s with the characters of held as they were.
func shown(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= heldAt && c < heldAt+0x80 {
			return c - heldAt
		}
		return c
	}, s)
}

func shownWords(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = shown(w)
	}
	return out
}

// literal is what a word says once a shell has taken its quotes and escapes off, each only once:
// the line in sh -c "git -C \"/a b\" push" keeps its own.
func literal(word string) string {
	var out strings.Builder
	var quote rune
	text := []rune(shown(word))
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\\' && quote != '\'' && i+1 < len(text):
			if i++; quote == '"' && !strings.ContainsRune("$`\"\\", text[i]) {
				out.WriteRune(c)
			}
			out.WriteRune(text[i])
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == quote:
			quote = 0
		default:
			out.WriteRune(c)
		}
	}
	return out.String()
}

// reading is what a deny rule is compared with.
type reading struct {
	// cut are the segments of the line cut at every operator and blank, and whole those a
	// shell makes of it, unless they are the same, with inner those of each substitution in it.
	cut, whole []string
	inner      [][]string
	// deep says that some of it is in too many substitutions to read.
	deep bool
}

func read(cmd string) reading {
	line := readShell(cmd)
	r := reading{deep: line.deep}
	for _, seg := range segments(cmd) {
		r.cut = append(r.cut, seg)
		if !line.lost {
			continue
		}
		// Each on its own, then, but for one cut inside quotes, which says nothing whole.
		if one := readShell(seg); !one.lost {
			for _, list := range one.lists {
				r.cut = append(r.cut, segments(list)...)
			}
		}
	}
	own := len(line.lists) - 1
	for _, list := range line.lists[:own] {
		r.inner = append(r.inner, segments(list))
	}
	if whole := segments(line.lists[own]); !slices.Equal(whole, r.cut) {
		r.whole = whole
	}
	return r
}

// maxSubstitutions is how deep a shellReader follows one substitution inside another.
const maxSubstitutions = 16

// shellReader reads the lists of commands in a text as a shell does. Their words are whole
// (held), comments and here-documents are left out, a case branch's pattern is cut off from its
// commands, and a redirection from the word it is written against.
type shellReader struct {
	text []rune
	at   int
	// lists are what each substitution runs, however deep, from the inside out, and last the
	// text itself.
	lists []string
	// deep says that a substitution was in more than maxSubstitutions others, and lost that the
	// text ends inside a quote, a substitution or a here-document: it is no whole line, or was
	// not read as a shell would.
	deep, lost bool
	// lines are where each line of the text begins, by what it says, for the ends of
	// here-documents.
	lines map[string][]int
}

func readShell(text string) shellReader {
	r := shellReader{text: []rune(text)}
	r.list(-1, 0)
	return r
}

// descriptor is the number or name of what a redirection redirects, which is part of it.
var descriptor = regexp.MustCompile(`^(?:[0-9]+|\{[A-Za-z_][A-Za-z0-9_]*\})$`)

// list reads commands up to end, which closes them, or, with -1, to the end of the text.
func (r *shellReader) list(end rune, depth int) {
	if depth > maxSubstitutions {
		r.at, r.deep, r.lost = len(r.text), true, true
		r.lists = append(r.lists, "")
		return
	}
	var out strings.Builder
	word := 0         // where in out the word begins that is being read
	var groups []bool // for each ( that is open, whether a word began with it
	var documents []hereDocument
	var before [2]string // the last two words
	cases := 0           // the case … in that no esac has ended yet
	for r.at < len(r.text) {
		c := r.text[r.at]
		if w := out.String()[word:]; w != "" && (strings.ContainsRune(" \t\r\n;|&()", c) || (c == '<' || c == '>') && r.next() != '(') {
			switch {
			case w == "in" && before[0] == "case":
				cases++
			case w == "esac" && cases > 0 && (before[1] == "in" || beginsCommand(out.String()[:word])):
				cases--
			}
			before = [2]string{before[1], w}
		}
		// In a case a ) ends a pattern, and not the substitution.
		if c == end && len(groups) == 0 && (cases == 0 || c != ')') {
			break
		}
		switch {
		case c == '\n':
			r.at++
			for _, d := range documents {
				r.skipDocument(d)
			}
			documents = nil
			out.WriteRune(c)
			word = out.Len()
		case c == ')':
			// The pattern of a case branch ends here when nothing opened it, or when a word
			// began with it and another comes after: main) git push, (main) git push.
			r.at++
			pattern := len(groups) == 0
			if !pattern {
				out.WriteRune(c)
				last := len(groups) - 1
				pattern = groups[last] && r.at < len(r.text) && r.text[r.at] == ' '
				groups = groups[:last]
			}
			if pattern {
				out.WriteByte('\n')
			}
			word = out.Len()
		case c == '(' && strings.HasSuffix(out.String()[word:], "="):
			// files=(a b) is one word, and runs nothing; zsh's =(git push) does.
			from, runs := r.at, out.String()[word:] == "="
			r.at++
			r.list(')', depth+1)
			if !runs {
				r.lists = r.lists[:len(r.lists)-1]
			}
			r.copyHeld(&out, from)
		case strings.ContainsRune(" \t\r;|&(", c):
			r.at++
			if c == '(' {
				groups = append(groups, word == out.Len())
			}
			out.WriteRune(c)
			word = out.Len()
		case c == '#' && word == out.Len() && !strings.HasSuffix(out.String(), "("):
			// A comment, but for zsh's (#i), which a pattern begins with.
			for r.at < len(r.text) && r.text[r.at] != '\n' && (end != '`' || r.text[r.at] != end) {
				r.at++
			}
		case (c == '<' || c == '>') && r.next() != '(':
			if w := out.String()[word:]; w != "" && !descriptor.MatchString(w) {
				out.WriteByte(' ')
			}
			word = out.Len()
			for r.at < len(r.text) && (r.text[r.at] == '<' || r.text[r.at] == '>') {
				out.WriteRune(r.text[r.at])
				r.at++
			}
			if out.String()[word:] == "<<" {
				documents = append(documents, r.document())
			}
		default:
			from := r.at
			r.piece(depth, false)
			r.copyHeld(&out, from)
		}
	}
	if end != -1 {
		r.pass(end)
	}
	r.lists = append(r.lists, out.String())
}

// beginsCommand reports that the word after before, in a list, is the first of a command.
func beginsCommand(before string) bool {
	before = strings.TrimRight(before, " \t\r")
	return before == "" || strings.ContainsRune("\n;|&(", rune(before[len(before)-1]))
}

// pass goes past end, which closes what was read, if it is there.
func (r *shellReader) pass(end rune) {
	if r.at < len(r.text) && r.text[r.at] == end {
		r.at++
	} else {
		r.lost = true
	}
}

// next is the character after the one being read.
func (r *shellReader) next() rune {
	if r.at+1 < len(r.text) {
		return r.text[r.at+1]
	}
	return 0
}

// copyHeld writes what was read since from as part of a word.
func (r *shellReader) copyHeld(out *strings.Builder, from int) {
	for _, c := range r.text[from:r.at] {
		out.WriteRune(held(c))
	}
}

// piece reads one piece of a word: a character, an escaped one, a quoted text, or a substitution,
// whose commands are a list of their own. In double quotes (quoted) only some of them are more
// than what they say.
func (r *shellReader) piece(depth int, quoted bool) {
	c, next := r.text[r.at], r.next()
	r.at++
	switch {
	case c == '\\':
		r.at = min(r.at+1, len(r.text))
	case c == '\'' && !quoted:
		for r.at < len(r.text) && r.text[r.at] != '\'' {
			r.at++
		}
		r.pass('\'')
	case c == '$' && next == '\'' && !quoted:
		for r.at++; r.at < len(r.text) && r.text[r.at] != '\''; {
			if r.at++; r.text[r.at-1] == '\\' {
				r.at = min(r.at+1, len(r.text))
			}
		}
		r.pass('\'')
	case c == '"' && !quoted:
		r.pieces('"', depth, true)
	case c == '$' && next == '{':
		r.at++
		r.pieces('}', depth, quoted)
	case c == '`':
		r.list('`', depth+1)
	case next == '(' && (c == '$' || !quoted && (c == '<' || c == '>')):
		r.at++
		from := r.at
		r.list(')', depth+1)
		// $((1 + 2)) runs nothing.
		if c == '$' && grouped(r.text[from:max(from, r.at-1)]) {
			r.lists = r.lists[:len(r.lists)-1]
		}
	}
}

// pieces reads up to end, which closes them.
func (r *shellReader) pieces(end rune, depth int, quoted bool) {
	for r.at < len(r.text) && r.text[r.at] != end {
		r.piece(depth, quoted)
	}
	r.pass(end)
}

// grouped reports a text whose first character opens the parenthesis that its last one closes.
func grouped(text []rune) bool {
	open := 0
	for i, c := range text {
		if c == '(' {
			open++
		} else if c == ')' {
			open--
		}
		if open == 0 {
			return i > 0 && i == len(text)-1
		}
	}
	return false
}

// hereDocument is what ends a here-document: a line that says end, after tabs if it began <<-.
type hereDocument struct {
	end  string
	tabs bool
}

// document reads on, without going there, what ends the here-document whose << was just read.
func (r *shellReader) document() hereDocument {
	i := r.at
	tabs := i < len(r.text) && r.text[i] == '-'
	if tabs {
		i++
	}
	for i < len(r.text) && (r.text[i] == ' ' || r.text[i] == '\t') {
		i++
	}
	from, quote := i, rune(0)
	for ; i < len(r.text) && r.text[i] != '\n'; i++ {
		switch c := r.text[i]; {
		case quote == 0 && (unicode.IsSpace(c) || strings.ContainsRune(";|&<>()", c)):
			return hereDocument{literal(string(r.text[from:i])), tabs}
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == quote:
			quote = 0
		}
	}
	return hereDocument{literal(string(r.text[from:i])), tabs}
}

// skipDocument goes past a here-document that begins here.
func (r *shellReader) skipDocument(d hereDocument) {
	if r.lines == nil {
		r.lines = map[string][]int{}
		at := 0
		for line := range strings.SplitSeq(string(r.text), "\n") {
			said := strings.TrimSuffix(strings.TrimLeft(line, "\t"), "\r")
			r.lines[said] = append(r.lines[said], at)
			at += len([]rune(line)) + 1
		}
	}
	ends := r.lines[d.end]
	i, _ := slices.BinarySearch(ends, r.at)
	for i < len(ends) && !d.tabs && r.text[ends[i]] == '\t' {
		i++
	}
	if i >= len(ends) || d.end == "" {
		r.lost = true
		return
	}
	for r.at = ends[i]; r.at < len(r.text) && r.text[r.at] != '\n'; {
		r.at++
	}
	r.at = min(r.at+1, len(r.text))
}
