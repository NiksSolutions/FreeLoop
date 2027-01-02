package permission

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// A value with a blank or an operator in it, as every path with one is, ended the command for
// the rules: with deny git push *, git -C "/My Projects/app" push ran in bypass mode and in the
// sandbox without a word (SEC-002, SEC-003; review of 2026-12-30). So did a command whose output
// a line keeps, one in a branch of a case, one written against its redirection, and what git
// itself runs in each submodule.
func TestShellDenyRulesSeePastAValue(t *testing.T) {
	stopped := []string{
		// A value before the subcommand or before the program.
		`git -C "/Users/me/My Projects/app" push origin main`, `git -C '/Users/me/My Projects/app' push`, `git -C /Users/me/My\ Projects/app push`,
		`git --git-dir="/My Projects/app/.git" push`, `git -c user.name="Jane Doe" push origin main`, `git -C "C:/Users/Jane Doe/app" push origin main`,
		`"/c/Program Files/Git/cmd/git.exe" push origin main`, `/c/Program\ Files/Git/cmd/git.exe push`, `cd "/a b" && git -C "/c d" push`,
		`GIT_SSH_COMMAND="ssh -i ~/.ssh/deploy" git push origin main`, `A=1 B='c d' git push`, `sudo -u "Jane Doe" git push`, `env -u "A B" git push`,
		`flock "/tmp/a b" git push`, `uv run --with "x y" git push`, `> "/tmp/my log" git push`, `git push > "/tmp/my log"`,
		// With an operator in it.
		`git -C "/Users/me/R&D/app" push`, `git -C '/a;b' push`, `git -C "/a|b" push`, "git -C '/a\nb' push", `git -C /R\&D push`, `X="a && b" git push`,
		// With a substitution in it, or before the command.
		`GITHUB_TOKEN=$(gh auth token) git push origin main`, `T=$(cat f | head -1) git push`, "T=`gh auth token` git push", `git -C "$(git rev-parse --show-toplevel)" push`,
		`git -C "$(dirname "$(pwd)")" push`, `git -C ${A:-b c} push`, `X=$((1 + 2)) git push`, `files=(a b) git push`,
		// In a substitution that has one itself.
		`OUT=$(git push origin $(git branch --show-current) 2>&1); echo "$OUT"`, `echo "$(git push origin "$(git branch --show-current)")"`, `diff <(git push $(a)) b`, `cat =(git push $(a))`,
		// A line of its own, with values of its own, however it is quoted.
		`sh -c 'git -C "/a b" push'`, `bash -c "git -C \"/a b\" push"`, `bash --rcfile "/a b" -c 'git push'`, `bash -c "sh -c 'git -C \"/a b\" push'"`, `su -c 'git -C "/a b" push'`,
		`eval 'git -C "/a b" push'`, `eval "git -C '/a b' push"`, `trap 'git -C "/a b" push' EXIT`, `env -S "git -C '/a b' push"`, `env -u "A B" -S 'git push'`, `watch 'git -C "/a b" push'`,
		`find "/a b" -exec git push ';'`, `find . -exec ls {} \; -exec git push \;`, `find . -name "a b" -exec sh -c 'git push' \;`,
		// A branch of a case, and a redirection without a blank.
		`case "$b" in main) git push origin main;; esac`, "case \"$b\" in\n  a|b) git push ;;\nesac", `case $b in (main) git push;; esac`,
		`x="$(case a in a) git push origin main;; esac)"`, `OUT="$(case "$b" in main|dev) git -C "/a b" push;; *) echo no;; esac)" && echo "$OUT"`,
		`x="$(case a in a) echo esac;; b) git push;; esac)"`, "x=\"$(case $b in\n  a) git push ;;\nesac)\"", `x="$(case a in (a) case b in b) echo;; esac; git push;; esac)"`,
		`x="$(case a in esac; git push)"`, `x="$(case a in a) echo;; esac>f; git push $(b))"`,
		`git push>/dev/null 2>&1`, `git push</dev/null`, `git push>>log`, `git push&>log`, `git push origin main>log 2>&1`,
		// What git runs itself.
		`git submodule foreach 'git push origin main'`, `git submodule --quiet foreach --recursive git push`, `git -C "/a b" submodule foreach 'git push'`,
		`git submodule foreach 'git -C "/a b" push'`, `git bisect run git push`, `git rebase -x 'git push' main`, `git rebase main --exec "git push"`, `git rebase --exec='git push'`,
		// After something the reader has to get past: a here-document, a comment, zsh's glob flags.
		"git commit -m \"$(cat <<'EOF'\nDon't stop\nEOF\n)\" && git -C \"/a b/R&D\" push", "cat > f <<'END OF IT'\nit's\nEND OF IT\ngit -C '/R&D' push",
		"cat > f <<-EOF\n\tit's\n\tEOF\ngit -C '/R&D' push", "cat > f <<EOF\nit's\n\tEOF\nEOF\ngit -C '/R&D' push", "# don't\ngit -C '/R&D' push", "ls # don't\ngit -C '/R&D' push",
		`ls (#i)*.txt; git -C "/a b" push`, `echo it\'s; git -C "/R&D" push`, `echo $'it\'s'; git -C "/R&D" push`,
		// The reader loses its way, and each segment is read on its own.
		`echo it's; git -C "/a b" push`, "cat <<EOF\nit's\ngit -C '/a b' push",
		"echo " + strings.Repeat("$(echo ", 12) + "$(git push $(a))" + strings.Repeat(")", 12),
	}
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	deny := Rule{Effect: Deny, Tool: "shell", Command: "git push *", Scope: ScopeGlobal}
	b.SetRules(fixedRules{deny, {Effect: Allow, Tool: "shell", Scope: ScopeGlobal}}, nil)
	for _, line := range stopped {
		if !deny.Matches(shellReq(line), root) {
			t.Errorf("%q got past the rule", line)
		}
		for _, m := range modesToTry {
			req := shellReq(line)
			req.Contained = m.contained
			if d, decided := b.evaluate(Context{Mode: m.mode, Root: root}, req); !decided || d.Outcome != Denied {
				t.Errorf("%q in %s mode (%s): %+v, %v", line, m.mode, m.contained, d, decided)
			}
		}
	}
	// A line that only speaks of it, or hides nothing, runs as before.
	for _, line := range []string{
		`git -C "/a b" status`, `git commit -m "fix (a b) git push later"`, `git commit -m "tell of git push"`, `echo "a b" git push`, `grep "git push" "a b"`, `X="a b" git status`,
		"git commit -m \"$(cat <<'EOF'\nTell of git push\n\n- a list (with this)\nEOF\n)\"", "cat > a.py <<'EOF'\nprint(f\"--- {a} {b}\")\nEOF", `git log --format="%h %s"`,
		`echo $(($x + 1))`, `echo $(( ($x + 1) * 2 ))`, `files=($x); echo "${files[@]}"`, `files=($(ls)); echo a`, `echo $(dirname $(dirname $(dirname $(which go))))`,
		`awk '{ if ($1 > 3) print $2; }' "a b"`, `awk "{print \$1}" "a b"`, `U=$(python3 -c 'print(Path("a b").resolve().as_uri())'); echo a`, `git submodule foreach 'git status'`,
		`git submodule update --init`, `git bisect start`, `git rebase main`, `trap 'git -C "$w" status || true; git status' EXIT`, `case "$b" in push) git status;; esac`, "echo a # git push\nls",
		`"/Applications/My App.app/Contents/MacOS/my app" "$x"`, `find . -name "a b" -exec grep "c d" {} \;`, `echo "a; b" $x`, `echo "a | b" c`, `git log --grep "push (a)"`,
	} {
		if deny.Matches(shellReq(line), root) {
			t.Errorf("%q matched the rule", line)
		}
		if d, decided := b.evaluate(Context{Mode: ModeBypass, Root: root}, shellReq(line)); !decided || d.Outcome != Allowed {
			t.Errorf("%q in bypass mode: %+v, %v", line, d, decided)
		}
	}
}

// The words of a line are whole in what a shell reads of it, and what a substitution runs is a
// list of its own.
func TestReadShell(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string // each word between brackets, each list on its own
		lost bool
	}{
		{line: `git -C "/a b" push`, want: []string{`[git] [-C] ["/a b"] [push]`}},
		{line: `a\ b 'c d'"e f"$'g\' h' i`, want: []string{`[a\ b] ['c d'"e f"$'g\' h'] [i]`}},
		{line: `echo "a $(b "c d" $(e f)) g" h`, want: []string{`[e] [f]`, `[b] ["c d"] [$(e f)]`, `[echo] ["a $(b "c d" $(e f)) g"] [h]`}},
		{line: "a `b c` ${d:-e f} $((1 + 2)) x=(g h) <(i j)", want: []string{`[b] [c]`, `[i] [j]`, "[a] [`b c`] [${d:-e f}] [$((1 + 2))] [x=(g h)] [<(i j)]"}},
		{line: `a>b 2>c d2>e {f}>g h<<<"i j"`, want: []string{`[a] [>b] [2>c] [d2] [>e] [{f}>g] [h] [<<<"i j"]`}},
		{line: "a <<X b\nit's\nX\nc", want: []string{`[a] [<<X] [b] [c]`}},
		// Arithmetic only when the two parentheses close together.
		{line: `a $((b c) ) $((d); (e)) $(( (f + 1) * (g) ))`, want: []string{`[b] [c]`, `[d] [;] [e]`, `[a] [$((b c) )] [$((d); (e))] [$(( (f + 1) * (g) ))]`}},
		// Between case … in and its esac a ) ends no substitution.
		{line: `a "$(case b in c) d;; (e) f esac;; esac; g)" h`, want: []string{`[case] [b] [in] [d] [f] [esac] [esac] [;] [g]`, `[a] ["$(case b in c) d;; (e) f esac;; esac; g)"] [h]`}},
		// A command begins after a keyword, a function's () and a (, whatever is between them.
		{line: `f (){ a; }; if b; then(c); fi`, want: []string{`[f] [{] [a;] [}] [;] [if] [b;] [then] [c] [;] [fi]`}},
		{line: `a &>f b >&2 c>|d`, want: []string{`[a] [>f] [b] [>&2] [c] [>d]`}},
		{line: "# a \\\nb", want: []string{`[b]`}},
		{line: "a <<\n", want: []string{`[a] [<<]`}, lost: true},
		{line: `a "b`, want: []string{`[a] ["b]`}, lost: true},
		{line: `a $(b c`, want: []string{`[b] [c]`, `[a] [$(b c]`}, lost: true},
		{line: "a <<X\nb", want: []string{`[a] [<<X] [b]`}, lost: true},
		{line: `echo $(`, want: []string{``, `[echo] [$(]`}, lost: true},
		{line: ``, want: []string{``}},
	} {
		r := readShell(c.line)
		var got []string
		for _, list := range r.lists {
			var words []string
			for _, w := range strings.Fields(list) {
				words = append(words, "["+shown(w)+"]")
			}
			got = append(got, strings.Join(words, " "))
		}
		if !slices.Equal(got, c.want) || r.lost != c.lost || r.deep {
			t.Errorf("%q:\n got %q lost %v deep %v\nwant %q lost %v", c.line, got, r.lost, r.deep, c.want, c.lost)
		}
	}
	// Past maxSubstitutions the line counts as hiding what it runs.
	if _, unseen := commandsOf("echo " + strings.Repeat("$(", 40) + "ls" + strings.Repeat(")", 40)); !slices.Contains(unseen, "") {
		t.Errorf("40 substitutions, one in the other: unseen %q", unseen)
	}
}

// Reading a line as a shell does costs what its length does.
func TestReadShellStaysCheap(t *testing.T) {
	for name, line := range map[string]string{
		"here-documents that never end": strings.Repeat("a <<b\n", 20000), "quotes": strings.Repeat(`a "b c" `, 20000), "substitutions": strings.Repeat(`$(a "b") `, 20000),
		"arrays": strings.Repeat(`a=(`, 40000), "opened": strings.Repeat(`$(`, 40000), "parentheses": "$(" + strings.Repeat("(", 40000) + strings.Repeat(")", 40000) + ")", "braces": strings.Repeat(`"${a:-`, 20000),
	} {
		if n := testing.AllocsPerRun(1, func() { readShell(line) }); n > float64(8*len(line)) {
			t.Errorf("%s: %v allocations for %d characters", name, n, len(line))
		}
	}
}
