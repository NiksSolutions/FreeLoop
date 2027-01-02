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
//
// What the reader makes of a line also says whether a rule can be compared with all it runs: in
// the sandbox and in bypass mode nothing else asks (2027-01-01). So where shells differ, or a
// text is none it knows, it says so (doubt), and the line counts as one that hides what it runs.

// heldAt is where the characters begin that stand for the blanks and operators of a word, in a
// part of Unicode that no command has a use for.
const heldAt = 0xE000

// held is c in a word: a blank or an operator in quotes, behind a backslash or in a substitution
// does not end it, so another character is put in its place, which shown turns back.
func held(c rune) rune {
	switch {
	case c < 0x80 && strings.ContainsRune(" \t\r\n;|&<>", c):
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
	// whole are the segments a shell makes of the line, with inner those of each substitution in
	// it, and cut those of the line cut at every operator and blank, unless they are the same.
	cut, whole []string
	inner      [][]string
	// sh are those that only a plain sh makes of the line and of its substitutions (beyondSh).
	sh []string
	// unsure says that a shell may read some of it in another way.
	unsure bool
}

// beyondSh is what a plain sh such as dash has not and reads in its own way. A container's shell
// and another machine's may be one. To it [[ is a word and (( a group in a group, so that
// [[ a || $x ]] and ((a || $x)) run $x, the & of &>f ends the command, and the text that begins
// with $' ends at the next ', whatever stands before that.
var beyondSh = regexp.MustCompile(`\[\[|\(\(|&>|\$'`)

func read(cmd string) reading {
	line := readShell(cmd)
	r := reading{unsure: line.deep || line.lost || line.doubt}
	joined := joinLines(cmd)
	for _, seg := range segments(joined) {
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
	if r.whole = segments(line.lists[own]); slices.Equal(r.whole, r.cut) {
		r.cut = nil
	}
	if !beyondSh.MatchString(joined) {
		return r
	}
	known := map[string]bool{}
	for _, segs := range slices.Concat(r.inner, [][]string{r.whole}) {
		for _, seg := range segs {
			known[seg] = true
		}
	}
	for _, list := range readAs(cmd, true).lists {
		for _, seg := range segments(list) {
			if !known[seg] {
				known[seg] = true
				r.sh = append(r.sh, seg)
			}
		}
	}
	return r
}

// maxSubstitutions is how deep a shellReader follows one substitution inside another.
const maxSubstitutions = 16

// shellReader reads the lists of commands in a text as a shell does. Their words are whole
// (held), and a command has a line of its own wherever a shell begins one: in a group, after a
// function's () and after a case branch's pattern. Comments, here-documents, those patterns and
// what [[ … ]] and (( … )) say are left out, and a redirection is cut off from the word it is
// written against.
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
	// doubt says that shells read some of it in different ways, or that it is nothing known here.
	doubt bool
	// sh reads the text as a plain sh does, without what only other shells know (beyondSh).
	sh bool
	// lines are where each line of the text begins, by what it says, for the ends of
	// here-documents.
	lines map[string][]int
	// tries is how often (( was read on from and turned out to be one group in another.
	tries int
}

func readShell(text string) shellReader { return readAs(text, false) }

func readAs(text string, sh bool) shellReader {
	r := shellReader{text: []rune(text), sh: sh}
	// To a shell a carriage return is a letter, and no blank, and held has its own use for some.
	r.doubt = strings.ContainsFunc(text, func(c rune) bool { return c == '\r' || c >= heldAt && c < heldAt+0x80 })
	r.list(-1, 0)
	return r
}

var (
	// descriptor is the number or name of what a redirection redirects, which is part of it.
	descriptor = regexp.MustCompile(`^(?:[0-9]+|\{[A-Za-z_][A-Za-z0-9_]*\})$`)
	// operator is a redirection's, as bash reads it. With a | it writes over a file.
	operator = regexp.MustCompile(`^(?:<<<|<<|<>|<&|<|>>?&?\|?)`)
	// zshOperator is what only zsh reads in another way: the pattern <1-9>, and >! before a file.
	zshOperator = regexp.MustCompile(`^(?:<[0-9]*-[0-9]*>|>>?&?!(?:\s|$))`)
	// assignment is what a word that sets a variable begins with, 1=x among them in zsh.
	assignment = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*(?:\[.*?\])?|[0-9]+)\+?=`)
	// subscript is one that a blank, an operator or a # cuts off, which to bash is part of it:
	// a[1 #]=2.
	subscript = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\[[^\]]*$`)
	// hereEnd is the end of a here-document as it is written everywhere: a word, one in quotes,
	// or one behind a backslash.
	hereEnd = regexp.MustCompile(`^(?:\\?[\w.:@%+,/=!-]+|'[^'\\]*'|"[^"\\$\x60]*")$`)
)

// beside are the words that stand next to a command and are none of it: another may begin there.
var beside = []string{"!", "{", "if", "then", "elif", "else", "fi", "do", "while", "until", "done", "time", "coproc"}

// declares are the commands an array may be given to: declare -a files=(a b).
var declares = []string{"declare", "typeset", "local", "export", "readonly"}

// list reads commands up to end, which closes them, or, with -1, to the end of the text.
func (r *shellReader) list(end rune, depth int) {
	if depth > maxSubstitutions {
		r.at, r.deep, r.lost = len(r.text), true, true
		r.lists = append(r.lists, "")
		return
	}
	var out strings.Builder
	word := 0                    // where in out the word begins that is being read
	words, first := 0, ""        // how many words of its command came before it, and the first
	var open []rune              // the groups, (, and the cases, c, that have not ended yet
	var documents []hereDocument // those that begin at the end of this line
	// cut ends a command with c.
	cut := func(c rune) {
		out.WriteRune(c)
		word, words, first = out.Len(), 0, ""
	}
	// keep writes what was read since from as part of the word.
	keep := func(from int) {
		r.doubt = r.doubt || len(documents) > 0 && slices.Contains(r.text[from:r.at], '\n')
		r.copyHeld(&out, from)
	}
	for {
		c := rune(-1)
		if r.at < len(r.text) {
			c = r.text[r.at]
		}
		if w := out.String()[word:]; w != "" && r.ends(w) {
			// zsh ends a group at a } that closes nothing else in its word, too: { a} always { b}.
			r.doubt = r.doubt || subscript.MatchString(w) || len(w) > 1 && strings.HasSuffix(w, "}") && strings.Count(w, "}") > strings.Count(w, "{")
			switch last := len(open) - 1; {
			case w == "}", words == 0 && w == "always":
				// zsh's { a } always { b } needs no ; before the }.
				cut('\n')
				continue
			case words == 0 && slices.Contains(beside, w):
				// A ( written against a ! may be a pattern: !(a|b).
				r.doubt = r.doubt || w == "!" && c == '('
				out.WriteByte(' ')
				word = out.Len()
				continue
			case words == 0 && w == "[[" && !r.sh:
				r.doubt = r.doubt || len(documents) > 0
				cut('\n')
				r.test(depth)
				continue
			case words == 0 && w == "esac":
				if last >= 0 && open[last] == 'c' {
					open = open[:last]
				} else {
					r.doubt = true
				}
				cut('\n')
				continue
			case words == 2 && first == "case":
				// in, for which zsh takes a {, too.
				r.doubt = r.doubt || w != "in" || len(documents) > 0
				open = append(open, 'c')
				cut('\n')
				r.branch(depth)
				continue
			case first == "function" && w == "{", words > 1 && (first == "for" || first == "select") && (w == "do" || w == "{"):
				// function f { …, and for x do …, which goes over the line's own arguments. zsh
				// takes more than one name before the do.
				cut('\n')
				continue
			case words == 0:
				first = w
			}
			words++
		}
		if c < 0 || c == end && !slices.Contains(open, '(') {
			break
		}
		switch {
		case c == '\\' && r.next() == '\n':
			r.doubt = r.doubt || r.split(r.at)
			r.at += 2
		case c == '\n':
			r.at++
			for _, d := range documents {
				r.skipDocument(d, depth)
			}
			if documents = nil; words == 2 && first == "case" {
				out.WriteByte(' ') // the in may be on the next line
				word = out.Len()
			} else {
				cut('\n')
			}
		case c == ';' && len(open) > 0 && open[len(open)-1] == 'c' && strings.ContainsRune(";&|", r.next()):
			// ;; and ;& end a branch, and so do bash's ;;& and zsh's ;|.
			if r.at += 2; r.text[r.at-1] == ';' && r.at < len(r.text) && r.text[r.at] == '&' {
				r.at++
			}
			r.doubt = r.doubt || len(documents) > 0
			cut('\n')
			r.branch(depth)
		case c == '&' && !r.sh && r.char(r.past(r.at+1)) == '>':
			// A redirection to bash and zsh. To a plain sh it ends the command.
			r.at = r.past(r.at + 1)
			out.WriteByte(' ')
			word = out.Len()
		case strings.ContainsRune(";|&", c):
			r.at++
			cut(c)
		case strings.ContainsRune(" \t\r", c):
			r.at++
			out.WriteByte(' ')
			word = out.Len()
		case c == '#' && word == out.Len():
			r.comment()
		case c == ')':
			r.at++
			if last := len(open) - 1; last >= 0 && open[last] == '(' {
				open = open[:last]
			} else {
				r.doubt = true
			}
			cut('\n')
		case c == '(':
			from, w := r.at, out.String()[word:]
			switch {
			case w == "=":
				r.at++ // zsh's =(git push), which runs it
				r.list(')', depth+1)
				keep(from)
			case w != "" && w == assignment.FindString(w):
				// files=(a b) is one word. Where no variable is set it is a pattern of zsh's.
				r.doubt = r.doubt || words > 0 && !slices.Contains(declares, first)
				r.at++
				r.array(depth)
				keep(from)
			case r.pair():
				cut('\n') // f() { … }
			case r.sh && (w != "" || words > 0):
				// A mistake to a plain sh, which runs nothing of this line, nor what follows it.
				r.at, r.lost = len(r.text), true
			case !r.sh && (w == "" && words == 0 || first == "for" && words == 1 && (w == "" || w == first)) && r.arithmetic(depth):
				r.doubt = r.doubt || len(documents) > 0
				cut('\n')
			default:
				// Where no command begins it is a pattern's, and zsh runs what some of them say:
				// *(e:'git push':).
				if r.at++; w != "" || words > 0 {
					r.doubt = true
					if r.at < len(r.text) && r.text[r.at] == '#' {
						r.at++ // no comment, but zsh's (#i)
					}
				}
				open = append(open, '(')
				cut('\n')
			}
		case (c == '<' || c == '>') && r.next() != '(':
			if w := out.String()[word:]; w != "" && !descriptor.MatchString(w) {
				out.WriteByte(' ')
			}
			word = out.Len()
			ahead := string(r.text[r.at:min(r.at+40, len(r.text))])
			r.doubt = r.doubt || zshOperator.MatchString(ahead)
			op := operator.FindString(ahead)
			r.at += len(op)
			out.WriteString(strings.TrimSuffix(op, "|"))
			if op == "<<" {
				documents = append(documents, r.document())
			}
		default:
			from := r.at
			r.piece(depth, false)
			keep(from)
		}
	}
	r.doubt = r.doubt || len(open) > 0 || len(documents) > 0
	if end != -1 {
		r.pass(end)
	}
	r.lists = append(r.lists, out.String())
}

// ends reports that the word w, of which what was read so far is written, goes on no further.
func (r *shellReader) ends(w string) bool {
	if r.at >= len(r.text) {
		return true
	}
	switch c := r.text[r.at]; c {
	case '(':
		return !strings.HasSuffix(w, "=")
	case '<', '>':
		return r.next() != '('
	default:
		return strings.ContainsRune(" \t\r\n;|&)", c)
	}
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
func (r *shellReader) next() rune { return r.char(r.at + 1) }

// char is the character at i, and 0 behind the last one.
func (r *shellReader) char(i int) rune {
	if i < len(r.text) {
		return r.text[i]
	}
	return 0
}

// past is where the text goes on at i or after it, for a shell takes each \ before a line break
// out before it reads on: the & and the > of an &> may have some between them.
func (r *shellReader) past(i int) int {
	for r.char(i) == '\\' && r.char(i+1) == '\n' {
		i += 2
	}
	return i
}

// split reports that the \ at i, before a line break, parts what may be one thing to a shell that
// is two here: a << or a $(.
func (r *shellReader) split(i int) bool { return i > 0 && strings.ContainsRune("<>$", r.text[i-1]) }

// comment goes to the end of the line.
func (r *shellReader) comment() {
	for r.at < len(r.text) && r.text[r.at] != '\n' {
		r.at++
	}
}

// skip goes past blanks, line breaks and comments, from where a word may begin.
func (r *shellReader) skip() {
	for r.at < len(r.text) {
		switch c := r.text[r.at]; {
		case c == '\\' && r.next() == '\n':
			r.at += 2
		case strings.ContainsRune(" \t\n", c):
			r.at++
		case c == '#':
			r.comment()
		default:
			return
		}
	}
}

// pair goes past the () of a function, if that is what stands here.
func (r *shellReader) pair() bool {
	i := r.at + 1
	for i < len(r.text) && (r.text[i] == ' ' || r.text[i] == '\t') {
		i++
	}
	if i == len(r.text) || r.text[i] != ')' {
		return false
	}
	r.at = i + 1
	return true
}

// branch goes past the pattern of a case's next branch, or stops at the esac that ends the case.
func (r *shellReader) branch(depth int) {
	r.skip()
	if end := r.at + len("esac"); end <= len(r.text) && string(r.text[r.at:end]) == "esac" {
		if end == len(r.text) || strings.ContainsRune(" \t\n;|&<>)", r.text[end]) {
			return
		}
		r.doubt = true
	}
	if r.at < len(r.text) && r.text[r.at] == '(' {
		r.at++
	}
	for r.at < len(r.text) && r.text[r.at] != ')' {
		c := r.text[r.at]
		r.doubt = r.doubt || strings.ContainsRune("(;&<>#\n", c) || c == '\\' && r.next() == '\n'
		r.piece(depth, false)
	}
	r.pass(')')
}

// test goes past what stands in [[ … ]], of which only the substitutions run anything.
func (r *shellReader) test(depth int) {
	for begins := true; r.at < len(r.text); {
		c := r.text[r.at]
		if c == '\\' && r.next() == '\n' {
			r.doubt = r.doubt || r.split(r.at)
			r.at += 2
			continue
		}
		if after := r.at + 2; begins && c == ']' && r.next() == ']' && (after == len(r.text) || strings.ContainsRune(" \t\n;|&<>()", r.text[after])) {
			r.at = after
			return
		}
		r.doubt = r.doubt || begins && (c == ']' || c == '#')
		begins = strings.ContainsRune(" \t\n;|&<>()", c)
		r.piece(depth, false)
	}
	r.lost = true
}

// array reads the words of files=(a b), which run nothing but the substitutions in them.
func (r *shellReader) array(depth int) {
	for begins := true; r.at < len(r.text) && r.text[r.at] != ')'; {
		c, next := r.text[r.at], r.next()
		switch {
		case c == '\\' && next == '\n':
			r.doubt = r.doubt || r.split(r.at)
			r.at += 2
		case strings.ContainsRune(" \t\n", c), c == '#' && begins:
			r.skip()
			begins = true
		default:
			// An operator is no part of an array to bash, and may be one of a pattern to zsh.
			r.doubt = r.doubt || strings.ContainsRune(";|&(", c) || (c == '<' || c == '>') && next != '('
			r.piece(depth, false)
			begins = false
		}
	}
	r.pass(')')
}

// arithmetic goes past ((1 + 2)), which runs nothing but the substitutions in it, and reports
// whether that is what stands here: only then do its two parentheses close together.
func (r *shellReader) arithmetic(depth int) bool {
	if r.next() != '(' {
		return false
	}
	if r.tries >= maxSubstitutions {
		r.doubt = true
		return false
	}
	was := *r
	for open := 0; r.at < len(r.text); {
		c := r.text[r.at]
		if c == ')' && open == 2 {
			if r.next() != ')' {
				break
			}
			r.at += 2
			return true
		}
		switch c {
		case '(':
			open++
			r.at++
		case ')':
			open--
			r.at++
		default:
			r.doubt = r.doubt || strings.ContainsRune(`'"\`, c)
			r.piece(depth, true)
		}
	}
	tries := r.tries + 1
	*r = was
	r.tries = tries
	return false
}

// copyHeld writes what was read since from as part of a word, without each \ before a line break,
// which a shell takes out with it but in single quotes.
func (r *shellReader) copyHeld(out *strings.Builder, from int) {
	single := r.text[from] == '\'' || r.text[from] == '$' && from+1 < r.at && r.text[from+1] == '\''
	for i := from; i < r.at; i++ {
		if r.text[i] == '\\' && !single && i+1 < r.at {
			if i++; r.text[i] == '\n' {
				continue
			}
			out.WriteByte('\\')
		}
		out.WriteRune(held(r.text[i]))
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
		r.doubt = r.doubt || next == '\n' && r.split(r.at-1)
		r.at = min(r.at+1, len(r.text))
	case c == '\'' && !quoted:
		for r.at < len(r.text) && r.text[r.at] != '\'' {
			r.at++
		}
		r.pass('\'')
	case c == '$' && next == '\'' && !quoted && !r.sh:
		for r.at++; r.at < len(r.text) && r.text[r.at] != '\''; {
			if r.at++; r.text[r.at-1] == '\\' {
				r.at = min(r.at+1, len(r.text))
			}
		}
		r.pass('\'')
	case c == '"' && !quoted:
		for r.at < len(r.text) && r.text[r.at] != '"' {
			r.piece(depth, true)
		}
		r.pass('"')
	case c == '$' && next == '{':
		r.expansion(depth, quoted)
	case c == '$' && next == '[':
		// The old $[1 + 2], which not every shell knows.
		r.doubt = true
	case c == '`':
		r.backquoted(depth, quoted)
	case next == '(' && (c == '$' || !quoted && (c == '<' || c == '>')):
		// $((1 + 2)) runs nothing.
		if c != '$' || !r.arithmetic(depth) {
			r.at++
			r.list(')', depth+1)
		}
	}
}

// expansion reads on from the { of a ${ to the } that ends it.
func (r *shellReader) expansion(depth int, quoted bool) {
	r.at++
	// bash's ${ git push; } and ${| … } run what they hold, and zsh's ${(e)x} what x does.
	r.doubt = r.doubt || r.at < len(r.text) && strings.ContainsRune(" \t\n|(", r.text[r.at])
	for r.at < len(r.text) && r.text[r.at] != '}' {
		c := r.text[r.at]
		// Shells differ on which } ends it after another {, and on a ' in double quotes.
		r.doubt = r.doubt || c == '{' || quoted && c == '\''
		r.piece(depth, quoted && c != '"')
	}
	// bash's ${x@P} runs the substitutions in what x says.
	r.doubt = r.doubt || string(r.text[r.at-2:r.at]) == "@P"
	r.pass('}')
}

// backquoted reads what stands before the next backtick, of which a shell takes a level of
// backslashes off before it reads it.
func (r *shellReader) backquoted(depth int, quoted bool) {
	var text []rune
	for r.at < len(r.text) && r.text[r.at] != '`' {
		if r.text[r.at] == '\\' && (strings.ContainsRune("$`\\", r.next()) || quoted && r.next() == '"') {
			// Not every shell takes the one before a " off.
			r.doubt = r.doubt || r.next() == '"'
			r.at++
		}
		text = append(text, r.text[r.at])
		r.at++
	}
	r.pass('`')
	in := shellReader{text: text, tries: r.tries, sh: r.sh}
	in.list(-1, depth+1)
	r.lists, r.tries = append(r.lists, in.lists...), in.tries
	r.deep, r.lost, r.doubt = r.deep || in.deep, r.lost || in.lost, r.doubt || in.doubt
}

// hereDocument is what ends a here-document: a line that says end, after tabs if it began <<-.
// In a raw one, whose end was written in quotes, a shell expands nothing.
type hereDocument struct {
	end       string
	tabs, raw bool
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
	for ; i < len(r.text) && r.text[i] != '\n' && (quote != 0 || !strings.ContainsRune(" \t\r;|&<>()", r.text[i])); i++ {
		switch c := r.text[i]; {
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == quote:
			quote = 0
		}
	}
	said := string(r.text[from:i])
	r.doubt = r.doubt || !hereEnd.MatchString(said)
	end := literal(said)
	return hereDocument{end: end, tabs: tabs, raw: end != said}
}

// skipDocument goes past a here-document that begins here, and reads the substitutions in it.
func (r *shellReader) skipDocument(d hereDocument, depth int) {
	if r.lines == nil {
		r.lines = map[string][]int{}
		at := 0
		for line := range strings.SplitSeq(string(r.text), "\n") {
			said := strings.TrimSuffix(strings.TrimLeft(line, "\t"), "\r")
			r.lines[said] = append(r.lines[said], at)
			at += len([]rune(line)) + 1
		}
	}
	// A << with nothing after it ends nowhere.
	if d.end == "" {
		r.lost = true
		return
	}
	ends := r.lines[d.end]
	i, _ := slices.BinarySearch(ends, r.at)
	for i < len(ends) && !d.tabs && r.text[ends[i]] == '\t' {
		i++
	}
	if i >= len(ends) {
		r.lost = true
		return
	}
	end := ends[i]
	for line := r.at; !d.raw && r.at < end; {
		switch c := r.text[r.at]; {
		case c == '\n':
			r.at++
			line = r.at
		case c == '\\' && r.next() == '\n':
			// The next line goes on with this one, and the two may be the end, or may not.
			r.doubt = r.doubt || r.split(r.at) || strings.HasPrefix(d.end, strings.TrimLeft(string(r.text[line:r.at]), "\t")) || r.at+2 == end
			r.at += 2
		case strings.ContainsRune("$`\\", c):
			r.piece(depth, true)
		default:
			r.at++
		}
	}
	// A substitution does not go on past the end.
	r.doubt = r.doubt || r.at > end
	for r.at = end; r.at < len(r.text) && r.text[r.at] != '\n'; {
		r.at++
	}
	r.at = min(r.at+1, len(r.text))
}
