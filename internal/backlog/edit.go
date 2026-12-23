package backlog

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Changing an issue's file (GUI-016, WFL-016). Agents and people write these files too,
// so a change touches only the lines it is about: other keys, comments and the order of
// the frontmatter stay as they are. What was written is read back before it is
// returned, and a file it cannot be done to is an error, not a file made anew.

// SentBackHeading starts the section a user's note after QA is written under.
const SentBackHeading = "Sent back"

// errFront is a frontmatter a change cannot be made to line by line.
var errFront = errors.New("its frontmatter cannot be changed here; edit the file")

// SetStatus is an issue's file with its status open or done.
func SetStatus(b []byte, status string) ([]byte, error) {
	return change(b, func(fm []string, body string) ([]string, string) {
		return setKey(fm, "status", status), body
	}, func(is *Issue) { is.Status = status })
}

// SendBack is an issue's file open again, with a note at its end on what is still wrong.
func SendBack(b []byte, note string, at time.Time) ([]byte, error) {
	return change(b, func(fm []string, body string) ([]string, string) {
		return setKey(fm, "status", StatusOpen), fmt.Sprintf("%s\n\n## %s (%s)\n\n%s\n", strings.TrimRight(body, "\n"), SentBackHeading, at.Format(time.DateOnly), strings.TrimSpace(note))
	}, func(is *Issue) { is.Status = StatusOpen })
}

// Edit is an issue's file with another title, type, blockers and text.
func Edit(b []byte, title, typ string, blockedBy []string, body string) ([]byte, error) {
	return change(b, func(fm []string, _ string) ([]string, string) {
		fm = setKey(fm, "title", scalar(title))
		fm = setKey(fm, "type", typ)
		if len(blockedBy) > 0 || slices.ContainsFunc(fm, isKey("blockedBy")) {
			quoted := make([]string, len(blockedBy))
			for i, id := range blockedBy {
				quoted[i] = scalar(id)
			}
			fm = setKey(fm, "blockedBy", "["+strings.Join(quoted, ", ")+"]")
		}
		return fm, "\n" + strings.TrimSpace(body) + "\n"
	}, func(is *Issue) { is.Title, is.Type, is.BlockedBy = title, typ, blockedBy })
}

// change applies fn to a file's frontmatter lines and body, and checks that the issue
// then reads as want makes of the one before. Line endings and a byte order mark stay.
func change(b []byte, fn func(fm []string, body string) ([]string, string), want func(*Issue)) ([]byte, error) {
	fm, body, ok := split(b)
	was := ParseIssue("", b)
	if !ok || was.Problem != "" {
		return nil, errFront
	}
	var lines []string
	if len(fm) > 0 {
		lines = strings.Split(string(fm), "\n")
	}
	lines, text := fn(lines, string(body))
	out := []byte("---\n" + strings.Join(lines, "\n") + "\n---\n" + text)
	want(&was)
	if is := ParseIssue("", out); is.Problem != "" || is.Title != was.Title || is.Status != was.Status || is.Type != was.Type || is.PRD != was.PRD || !slices.Equal(is.BlockedBy, was.BlockedBy) {
		return nil, errFront
	}
	if bytes.Contains(b, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	if bom := []byte("\ufeff"); bytes.HasPrefix(b, bom) {
		out = append(bom, out...)
	}
	return out, nil
}

// isKey matches the line a key of the frontmatter starts on.
func isKey(key string) func(string) bool {
	return func(line string) bool {
		rest, ok := strings.CutPrefix(line, key+":")
		return ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
	}
}

// setKey sets a key to a value written on its line, in place of the lines it had: those
// after it that are indented or list items. A key that is not there is added at the end.
func setKey(fm []string, key, value string) []string {
	i := slices.IndexFunc(fm, isKey(key))
	line := key + ": " + value
	if i < 0 {
		return append(fm, line)
	}
	j := i + 1
	for j < len(fm) && (strings.HasPrefix(fm[j], " ") || strings.HasPrefix(fm[j], "\t") || strings.HasPrefix(fm[j], "-")) {
		j++
	}
	return slices.Replace(fm, i, j, line)
}

// scalar writes s as one line of YAML, quoted when it must be.
func scalar(s string) string {
	n := yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	b, err := yaml.Marshal(&n)
	if out := strings.TrimSpace(string(b)); err == nil && !strings.Contains(out, "\n") && !strings.ContainsAny(out[:1], "|>") && !strings.ContainsAny(out, ",[]{}#") {
		return out
	}
	// Long or awkward text: always one line this way.
	return fmt.Sprintf("%q", s)
}
