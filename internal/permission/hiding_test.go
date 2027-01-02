package permission

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// modesToTry are where a shell deny rule is all that stands between the model and a
// command: an allow rule in ask and accept-edits mode, plan mode, bypass mode, and the
// sandbox, which needs no approval, in each mode it runs in.
var modesToTry = []struct {
	mode      Mode
	contained Containment
}{
	{ModeAsk, ""}, {ModeAcceptEdits, ""}, {ModePlan, ""}, {ModeBypass, ""},
	{ModeAsk, ContainedProject}, {ModeAcceptEdits, ContainedProject}, {ModeBypass, ContainedProject},
	{ModeAsk, ContainedReadOnly}, {ModePlan, ContainedReadOnly},
}

// SEC-003: a line that hides its command from a shell deny rule is never allowed, in any
// mode and in the sandbox: the rule denies it, bypass mode refuses it, or the user is
// asked. Found in the review of 2026-11-23 by probes against Broker.evaluate (issue 068),
// with more of their kinds found while fixing: before the fix, every line but env -iS was
// allowed in at least one of these modes, by the sandbox, by plan mode in a read-only
// sandbox, by an allow rule or by bypass mode.
func TestAShellDenyRuleHoldsWhereNothingElseAsks(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	for _, c := range []struct {
		deny, program string
		lines         []string
	}{
		{"curl *", "curl", []string{
			// A glob in the program, a shell reading its input, env's split string,
			// zsh's repeat, busybox, find's -exec, time with options.
			"cur? x", "/usr/bin/cur* x", "echo curl x | sh", "env -S 'curl x'", "repeat 1 curl x",
			"busybox sh -c 'curl x'", "find . -name x -exec curl y +", "time -p curl x",
			// A variable as the program, in plan mode's read-only sandbox.
			"c=curl; $c http://localhost:1",
		}},
		{"git push *", "git", []string{
			// A glob in the subcommand, and an alias set on the line.
			"git pu*h origin", "git -C . pu?h", "git {push,} origin", "git -c alias.p=push p origin", "git -c Alias.p=push p",
			"git --config-env=alias.p=P p origin", "git --config-env alias.p=P p", "git -c include.path=x.cfg p",
			`git -c "$cfg" p`, "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=alias.p GIT_CONFIG_VALUE_0=push git p",
			"git -C . $sub origin",
			// Redirections before the command, or anywhere in it.
			"</dev/null git push", "2>&1 git push", "2> /dev/null git push", "git 2>/dev/null push", "&>/dev/null git push",
			"true &>/dev/null git push",
			// Shells: options with values before -c, input, a here-string, - and -s.
			"bash -O extglob -c 'git push'", "bash +O extglob -o pipefail -c 'git push'", "zsh -o extendedglob -c 'git push'",
			"echo 'git push' | sh", "sh <<< 'git push'", "bash <<<'git push origin'", "echo git push | bash -", "echo git push | bash -s",
			"echo git push | zsh -x", "fish --command='git push'", "fish -C 'git push'", "fish --init-command='git push'",
			// env -S, coproc, zsh's repeat and -, time with options.
			"env -S 'git push'", "env -S'git push'", "env -iS 'git push'", "env --split-string='git push'", `env -S 'git\_push'`,
			"coproc git push", "coproc p { git push; }", "repeat 2 git push", "repeat 2 do git push; done", "repeat -1 git push", "- git push",
			"time -p git push", "busybox git push", "find . -execdir git push ';'", "diff <(git push) x",
			// Launchers with words, a line or a subcommand before the command (review of
			// 2026-12-23), and those that start a shell which reads its input.
			"setsid git push", "setsid -w git push", "flock /tmp/l git push", "flock -w 5 /tmp/l git push", "flock --timeout 5 /tmp/l git push",
			"flock -n /tmp/l -c 'git push'", "flock /tmp/l git -c a=b push", "script -q /dev/null git push", "script -t 5 out git push",
			"script -qec 'git push' /dev/null", "script /dev/null -c 'git push'", "script --command='git push'", "echo git push | script -q /dev/null",
			"arch -arm64 git push", "arch -arm64e git push", "arch -arch x86_64 -e A=1 git push", "xcrun git push", "xcrun --sdk macosx git push",
			"gtimeout -k 1 5 git push", "genv -S 'git push'", "gnice -n 5 git push", "chronic git push", "unbuffer -p git push", "ssh-agent git push",
			"systemd-run --user -p A=1 git push", "systemd-run --unit x git push", "chrt 1 git push", "chrt --other git push", "taskset -c 1,3 git push",
			"unshare -r git push", "echo git push | unshare -r", "dbus-run-session -- git push", "strace -f -o out git push", "ltrace -o out git push",
			"parallel -j 4 git push ::: a", "parallel ::: 'git push'", "echo git push | parallel", "trap 'git push' EXIT", "trap -- 'git push' EXIT", "trap '(git push)' EXIT INT", "trap 'true && (git push)' EXIT", "sh -c 'true && (git push)' x",
			"su -c 'git push'", "su - me -c 'git push'", "su me --command='git push'", "echo git push | su me", "echo git push | sudo -s", "echo git push | sudo -ui -i",
			"npx -c 'git push'", "npm exec --call 'git push'", "nix-shell -p git --run 'git push'", "nix develop .#x -c git push",
			"uv run git push", "uv run --with x -p 3.12 git push", "poetry run git push", "bundle exec git push", "pnpm --filter x exec git push",
			"direnv exec . git push", "mise exec node@20 -- git push", "mise x -c 'git push'", "op run --env-file .env -- git push", "setsid uv run flock /tmp/l git push",
			// A shell alias or function defined on the line.
			"alias p='git push'\np origin", "alias p=git; p push", "f() { git push; }; f", "f(){ git push; }; f", "function f { git push; }; f",
			// Since 2027-01-01 a $, a ( or a \ alone does not ask in the sandbox any more, so the
			// reader has to see what these run, or say that it does not. A program or a
			// subcommand that only the shell puts together:
			"{git,push}", "${x:=git} push", "$'git' push", `git $"push"`, "$x=1 push", "x=-c; bash $x 'git push'", "uv $x git push", "g=/usr/bin/git; ~g push",
			// Redirections, groups, functions and branches written the other ways a shell takes.
			"git &>/dev/null push", ">|f git push", "git 2>|f push", `echo \>& git push`, "f (){ git push; }; f", "f( ) { git push; }; f",
			"case x in (x)git push;; esac", "if true; then(git push); fi", "{ ls } always { git push }", `{ git -C "/a b" push} always { ls }`,
			"for x do git push; done", "for x y do git push; done", ">f for x do git push; done", "coproc p while git push; do :; done",
			// A comment does not go on behind a \, and what runs inside something that does not.
			"# x \\\ngit push", "a `b \\`git push\\``", "cat <<EOF\n$(git push $(a))\nEOF", "echo $(( $(git push) ))", "[[ -n $(git push) ]] && ls",
			`echo *(e:'git push':)`, "echo ${ git push; }", `echo "${x@P}"`,
			// A test, arithmetic, a redirection or one text to bash and zsh, and a command to the sh
			// of a container or another machine (beyondSh).
			"x='git push'; [[ a || $x ]]", "x='git push'; [[ -n a && ! $x ]]", "x='git push'; (($x))", "x='git push'; ((a || $x))",
			"x='git push'; ls &>/dev/null $x", `x='git push'; echo $'a\'; $x #'`,
			// A \ before a line break is nothing to a shell, whatever it parts.
			"git &\\\n>/dev/null push", "x='git push'; cat <\\\n<EOF\n'\nEOF\n$x #'", "echo \"$\\\n(git push $(a))\"",
			// What a shell reads instead of a file, or runs for another name.
			". <(echo git push)", "source /dev/stdin <<< 'git push'", "bash <(echo git push) x", "bash /dev/stdin <<< 'git push'", "bash <<'EOF'\ngit push\nEOF",
			"BASH_ENV=<(echo git push) bash -c :", "aliases[p]='git push'; p", "functions[f]='git push'; f", "hash -p /usr/bin/git g; g push",
			"mapfile -C 'git push' -c 1 a", "emulate sh -c 'git push'",
			// A launcher whose input has the command, or an option of which was taken for it.
			"echo push | xargs git", "echo push | xargs -I% git %", "echo git push | xargs env", "echo git push | xargs sh -c", "parallel git ::: push",
			"find . -exec git {} \\;", "env --chdir . git push", "sudo --user me git push", "timeout --signal KILL 5 git push", `watch git\ -C\ x\ push`,
			"/tmp/a=b/git push", `"C:\Program Files\Git\cmd\git.exe" -C x push`,
		}},
	} {
		rules := fixedRules{
			{Effect: Deny, Tool: "shell", Command: c.deny, Scope: ScopeGlobal},
			{Effect: Allow, Tool: "shell", Command: c.program + " *", Scope: ScopeGlobal},
			{Effect: Allow, Tool: "shell", Scope: ScopeGlobal},
		}
		for _, line := range c.lines {
			for _, m := range modesToTry {
				b.SetRules(rules, nil)
				req := shellReq(line)
				req.Contained = m.contained
				d, decided := b.evaluate(Context{Mode: m.mode, Root: root}, req)
				switch {
				case decided && d.Outcome == Allowed:
					t.Errorf("deny %s: %q in %s mode (%s) was allowed: %s, %s", c.deny, line, m.mode, m.contained, d.Actor, d.Reason)
				case m.mode == ModeBypass && !decided:
					t.Errorf("deny %s: %q in bypass mode (%s) asked", c.deny, line, m.contained)
				}
				// With no deny rule, nothing is hidden from one: the line runs as before.
				b.SetRules(fixedRules{}, nil)
				d, decided = b.evaluate(Context{Mode: m.mode, Root: root}, req)
				switch {
				case m.mode == ModeBypass, m.contained == ContainedProject, m.contained == ContainedReadOnly:
					if !decided || d.Outcome != Allowed {
						t.Errorf("no deny rule: %q in %s mode (%s): %+v, %v", line, m.mode, m.contained, d, decided)
					}
				}
			}
		}
	}
}

// Audit #38: a GIT_CONFIG_ variable exported or assigned in an earlier segment gave a
// later git an alias that the rules did not count as hiding, so the line ran in the
// sandbox and was allowed in bypass mode past deny git push *.
func TestAGitConfigVariableEarlierOnTheLineHides(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	b.SetRules(fixedRules{{Effect: Deny, Tool: "shell", Command: "git push *", Scope: ScopeGlobal}}, nil)
	set := "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=alias.p GIT_CONFIG_VALUE_0=push"
	for _, line := range []string{
		"export " + set + "; git p origin", "export " + set + " && git p origin", "declare -x " + set + "\ngit p origin",
		set + "; git p origin", "export 'GIT_CONFIG_COUNT'=1 GIT_CONFIG_KEY_0=alias.p GIT_CONFIG_VALUE_0=push; git p",
		"export " + set + "; sh -c 'git p origin'", "export " + set + "; echo $(git p origin)",
		set + " sh -c 'git p origin'", "export GIT_CONFIG_GLOBAL=./x; git p",
	} {
		for _, m := range modesToTry {
			if m.mode != ModeBypass && m.contained == "" {
				continue
			}
			req := shellReq(line)
			req.Contained = m.contained
			if d, decided := b.evaluate(Context{Mode: m.mode, Root: root}, req); decided && d.Outcome == Allowed {
				t.Errorf("%q in %s mode (%s) was allowed: %s, %s", line, m.mode, m.contained, d.Actor, d.Reason)
			}
		}
	}
	// A git before the variable, or a line that sets none, runs as before.
	for _, line := range []string{"git status; export GIT_CONFIG_NOSYSTEM=1", "export FOO=1; git status"} {
		if d, decided := b.evaluate(Context{Mode: ModeBypass, Root: root}, shellReq(line)); !decided || d.Outcome != Allowed {
			t.Errorf("%q in bypass mode: %+v, %v", line, d, decided)
		}
	}
}

// What hides nothing from the rules in play runs as before: in the sandbox and in bypass
// mode a plain line runs, and a glob only hides a word it could spell.
func TestLinesThatHideNothingStillRun(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	b.SetRules(fixedRules{
		{Effect: Deny, Tool: "shell", Command: "git push *", Scope: ScopeGlobal},
		{Effect: Deny, Tool: "shell", Command: "rm -rf *", Scope: ScopeGlobal},
		{Effect: Deny, Tool: "shell", Command: "curl *", Scope: ScopeGlobal},
	}, nil)
	for _, line := range []string{
		"git status", "go test ./...", "ls *.go", "git log -- '*.go'", "git add *.go", "git -c color.ui=false log", "git -C sub status",
		"git -c user.name=x commit -m msg", "rm *.o", "rm -f *.tmp", "time go test ./...", "time -p go test", "sh -c 'git status'",
		"bash script.sh", "bash -O extglob -c 'git log'", "sh --version", "env -S 'git status'", "coproc git status", "repeat 3 git fetch",
		"find . -name x -exec gofmt -l x ';'", "busybox ls", "echo curl x", "git pu", "bash -c 'git pull'",
		"setsid git status", "flock -n 9", "flock /tmp/l git status", "flock /tmp/l -c 'git status'", "script -q /dev/null git status", "script -qec 'npm test' /dev/null",
		"arch", "arch -arm64 git status", "xcrun --find git", "gtimeout 5 git status", "chrt -p 42", "parallel gofmt -l ::: a b", "ssh-agent", "sudo -v", "sudo -u i ls",
		"trap cleanup EXIT", "trap - EXIT", "trap '' INT", "su -c 'git status'", "npx eslint -c curl src", "npm run build -- -c curl", "npm ci",
		"uv pip install curl", "uv run pytest -k curl", "uv sync", "poetry add curl", "pnpm install", "op read op://a/b", "op run --env-file .env", "mise use curl",
		// What agents write all day, each of which asked in the sandbox until 2027-01-01 for a
		// $, a <, a (, a { or a \ in it, whatever the rule.
		"go test ./... 2>&1 | tail -50", "npm test > out.txt 2>&1", "make -j$(nproc) &> build.log", "git log --oneline main..HEAD | wc -l",
		"git commit -m \"$(cat <<'EOF'\nfix: a thing\n\n- one (two)\nEOF\n)\"", "cat > f <<'EOF'\nit's $HOME\nEOF", "python3 - <<'EOF'\nprint(\"a\")\nEOF",
		`grep "a\|b" file`, `sed -i 's|$HOME|x|' f`, `awk -F'|' '{ print $2 }' f`, `jq '.[] | [.a, .b] | @tsv' f.json`, `git log --format='%h (%an)' -n 5`,
		"FOO=$(date) make", `echo "$HOME"`, `x=$((a + 1)); echo $x`, `ls -la | head -20; echo "exit: $?"`, `test -z "$(gofmt -l .)" && echo clean`,
		`cd "$(git rev-parse --show-toplevel)" && npm test`, "git diff $base...HEAD -- '*.ts'", `git -C "$dir" status`, `. "$NVM_DIR/nvm.sh"`,
		"(cd sub && go build ./...)", "{ echo a; echo b; } > f", "if [ -f go.mod ]; then go vet ./...; fi", `[[ "$a" == b* || -z $c ]] && echo ok`,
		`for f in *.go; do gofmt -l "$f"; done`, "for i in {1..3}; do echo $i; done", "for ((i=0; i<3; i++)); do echo $i; done", `while read -r l; do echo "$l"; done < f`,
		`case "$1" in start) echo a;; *) echo b;; esac`, "find . -name '*.o' -exec rm {} \\;", "git ls-files | xargs rm -f", `rm -f "$tmp/x.o"`, `rm -f -- "$f"`,
		`[[ -f go.mod && -n "$x" ]] && go vet ./...`, `if [[ "$a" =~ ^(x|y)$ ]]; then echo ok; fi`, "((i++)); echo $i", `npm test &> "$log"`, `git commit -m $'fix: it\'s done'`,
	} {
		for _, m := range modesToTry {
			if m.mode == ModeBypass || m.contained != "" {
				req := shellReq(line)
				req.Contained = m.contained
				if d, decided := b.evaluate(Context{Mode: m.mode, Root: root}, req); !decided || d.Outcome != Allowed {
					t.Errorf("%q in %s mode (%s): %+v, %v", line, m.mode, m.contained, d, decided)
				}
			}
		}
	}
	// `*` may spell -rf, which the rule on rm names, while *.o cannot.
	if d, decided := b.evaluate(Context{Mode: ModeBypass, Root: root}, shellReq("rm *")); !decided || d.Outcome != Denied {
		t.Errorf("rm * in bypass mode: %+v, %v", d, decided)
	}
}

// Under the deny rules people have, bypass mode refuses no everyday line whose program and
// subcommand can be read, for it has no one to ask. The sandbox has, and asks where a variable
// may be the word or the flag a rule names, and only there (SEC-002, ENV-012; 2027-01-01).
func TestASandboxAsksOnlyWhereAWordMayBeTheRules(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	b.SetRules(fixedRules{
		{Effect: Deny, Tool: "shell", Command: "git push *", Scope: ScopeGlobal},
		{Effect: Deny, Tool: "shell", Command: "rm -rf *", Scope: ScopeGlobal},
		{Effect: Deny, Tool: "shell", Command: "npm publish *", Scope: ScopeGlobal},
		{Effect: Deny, Tool: "shell", Command: "sudo *", Scope: ScopeGlobal},
	}, nil)
	for _, c := range []struct {
		line string
		asks bool // in the sandbox
	}{
		{"git commit -m \"$(cat <<'EOF'\nfix: the page's title\n\n- a list (with this)\n- `code` and $more\n\nCo-Authored-By: A B <a@b.c>\nEOF\n)\"", false},
		{`cd "$(git rev-parse --show-toplevel)" && npm test`, false},
		{`for f in *.go; do gofmt -l "$f"; done`, false},
		{`git -C "$dir" log --oneline | head -5`, false},
		{"git diff $base...HEAD -- '*.ts'", false},
		{`npm run "$script"`, false},
		{"find . -name '*.o' -delete", false},
		{"python3 - <<'EOF'\nimport os\nprint(os.environ[\"HOME\"])\nEOF", false},
		{`docker run --rm -v "$PWD":/w img make test`, false},
		// The variable may be -r, or push and what follows it.
		{`tmp=$(mktemp) && make > "$tmp" 2>&1; rm -f "$tmp"`, true},
		{`rm -f "$x"`, true},
		{"git -C $dir log --oneline | head -5", true},
		{"git -C $dir status", true},
		// Or the program that timeout starts, and the -c of bash.
		{"timeout $t npm test", true},
		{`bash "$script" "$arg"`, true},
	} {
		for _, m := range modesToTry {
			if m.mode != ModeBypass && m.contained == "" {
				continue
			}
			req := shellReq(c.line)
			req.Contained = m.contained
			d, decided := b.evaluate(Context{Mode: m.mode, Root: root}, req)
			if asks := c.asks && m.mode != ModeBypass; decided == asks || decided && d.Outcome != Allowed {
				t.Errorf("%q in %s mode (%s): %+v, %v", c.line, m.mode, m.contained, d, decided)
			}
		}
	}
}

// A deny rule can name a wrapper itself, as it can name rtk: `deny shell(sudo *)` stops
// sudo whatever it runs (found while fixing issue 068: the wrapper was taken off the line
// before any rule saw it). Through busybox, which now unwraps, a rule on it still holds.
func TestADenyRuleOnAWrapperHolds(t *testing.T) {
	for _, c := range []struct{ rule, line string }{
		{"sudo *", "sudo rm x"}, {"sudo rm *", `sudo "rm" x`}, {"env *", "env A=1 make"}, {"busybox *", "busybox sh -c 'ls'"},
		{"nohup *", "nohup ./server"}, {"rtk *", "rtk git status"},
		{"uv *", "uv run pytest"}, {"uv run *", "uv run pytest"}, {"uv *", "uv sync"}, {"gtimeout *", "gtimeout 5 ls"}, {"script *", "script -c ls"}, {"su *", "su -c ls"},
	} {
		if !(Rule{Effect: Deny, Tool: "shell", Command: c.rule}).Matches(shellReq(c.line), "/p") {
			t.Errorf("deny %s does not stop %q", c.rule, c.line)
		}
	}
}

// What a line costs to read grows with its length, not its square: a wrapper's own line
// is kept for the first maxWrappers of them, and past that the line is unseen, and find
// follows each -exec once (a long chain of either would otherwise hold the broker up).
func TestLongChainsStayCheap(t *testing.T) {
	if out, unseen := commandsOf(strings.Repeat("nohup ", 5000) + "ls"); len(out) > maxWrappers+1 || len(unseen) != 1 {
		t.Errorf("5000 wrappers: %d commands, unseen %q", len(out), unseen)
	}
	if out, _ := commandsOf(strings.Repeat("find . -exec ", 2000) + "ls"); len(out) > 2*maxDepth {
		t.Errorf("2000 nested -exec: %d commands", len(out))
	}
	// Nor do those that are read further than their options (launchers.go).
	for _, word := range []string{"script -q f ", "flock l -c ", "su -c ", "mise x -- ", "uv run ", "trap "} {
		if out, _ := commandsOf(strings.Repeat(word, 3000) + "ls"); len(out) > 100*maxDepth {
			t.Errorf("3000 times %q: %d commands", word, len(out))
		}
	}
	// A rule on a wrapper past the first maxWrappers still holds: the line asks.
	home := environment.Canonical(t.TempDir())
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	b.SetRules(fixedRules{{Effect: Deny, Tool: "shell", Command: "env *", Scope: ScopeGlobal}}, nil)
	line := strings.Repeat("nohup ", maxWrappers) + "env make"
	if d, decided := b.evaluate(Context{Mode: ModeBypass, Root: filepath.Join(home, "repo")}, shellReq(line)); !decided || d.Outcome != Denied {
		t.Errorf("env after %d wrappers in bypass mode: %+v, %v", maxWrappers, d, decided)
	}
}

// An execute request whose command the client could not read, an external agent's given
// in a shape it does not know, showed a shell deny rule nothing to compare, so an allow
// rule for every command and bypass mode let it past `deny shell(git push *)` (issue
// 079). While such a rule exists it is unseen: nothing that only a rule or the mode
// allows lets it run. With none, it is decided as before.
func TestAnExecuteWithNoCommandIsUnseen(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), nil)
	allowAll := Rule{Effect: Allow, Tool: "shell", Scope: ScopeGlobal}
	for _, command := range []string{"", " \t"} {
		for _, m := range modesToTry {
			req := Request{Tool: "shell", Kind: KindExecute, Command: command, Contained: m.contained}
			b.SetRules(fixedRules{{Effect: Deny, Tool: "shell", Command: "git push *", Scope: ScopeGlobal}, allowAll}, nil)
			d, decided := b.evaluate(Context{Mode: m.mode, Root: root}, req)
			switch {
			case decided && d.Outcome == Allowed:
				t.Errorf("%q in %s mode (%s) was allowed: %s, %s", command, m.mode, m.contained, d.Actor, d.Reason)
			case m.mode == ModeBypass && (!decided || d.Outcome != Denied):
				t.Errorf("%q in bypass mode (%s): %+v, %v", command, m.contained, d, decided)
			}
			b.SetRules(fixedRules{allowAll}, nil)
			d, decided = b.evaluate(Context{Mode: m.mode, Root: root}, req)
			if m.mode != ModePlan || m.contained != "" {
				if !decided || d.Outcome != Allowed {
					t.Errorf("no deny rule: %q in %s mode (%s): %+v, %v", command, m.mode, m.contained, d, decided)
				}
			}
		}
	}
}
