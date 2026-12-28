package permission

import "testing"

// A * in a command that is not a word of its own at the end stands only for itself, which
// the app says beside such a rule (plainStar in frontend/src/rules.ts reads the same
// commands): git push* looks as if it stopped every push and stops none.
func TestPlainStar(t *testing.T) {
	for _, c := range []struct {
		command, runs string
		plain         bool
	}{
		{"*", "git push origin main", false},
		{"git push *", "git push origin main", false},
		{"git push\t *", "git push origin main", false},
		{"rm -rf *", "rm -rf build", false},
		{"git push*", "git push origin main", true},
		{"git push:*", "git push origin main", true},
		{"git push --force*", "git push --force origin", true},
		{"rm*", "rm -rf build", true},
		{"rm -rf*", "rm -rf build", true},
		{"rm -rf /*", "rm -rf /etc", true},
		{"rm *.log", "rm a.log", true},
		{"git * main", "git push main", true},
		{"git * *", "git push main", true},
		{"*push*", "git push main", true},
	} {
		for _, effect := range []Effect{Deny, Allow} {
			r := Rule{Effect: effect, Tool: "shell", Command: c.command}
			if got := r.PlainStar(); got != c.plain {
				t.Errorf("%s: PlainStar = %v", r, got)
			}
			if got := r.Matches(Request{Tool: "shell", Command: c.runs}, t.TempDir()); got == c.plain {
				t.Errorf("%s matches %q: %v", r, c.runs, got)
			}
			// What it does cover: the command as it is written.
			if c.plain && !r.Matches(Request{Tool: "shell", Command: c.command}, t.TempDir()) {
				t.Errorf("%s does not match itself", r)
			}
		}
	}
	for _, r := range []Rule{
		{Effect: Allow, Tool: "shell", Command: "rm -rf build/*", Literal: true},
		{Effect: Deny, Tool: "shell", Command: "git push"},
		{Effect: Deny, Tool: "edit_file", Path: "src/*.go"},
		{Effect: Deny, Tool: "mcp__github__*"},
	} {
		if r.PlainStar() {
			t.Errorf("%s: PlainStar", r)
		}
	}
}
