package permission

import (
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"testing"
)

func TestRuleMatching(t *testing.T) {
	// Paths in the system's spelling: \work\repo\src on Windows.
	root := filepath.FromSlash("/work/repo")
	shell := func(cmd string) Request { return Request{Tool: "shell", Kind: KindExecute, Command: cmd} }
	edit := func(paths ...string) Request {
		for i, p := range paths {
			paths[i] = filepath.FromSlash(p)
		}
		return Request{Tool: "write_file", Kind: KindEdit, Paths: paths}
	}

	for _, c := range []struct {
		name string
		rule Rule
		req  Request
		want bool
	}{
		{"exact command", Rule{Effect: Allow, Tool: "shell", Command: "git status"}, shell("git   status"), true},
		{"exact is not prefix", Rule{Effect: Allow, Tool: "shell", Command: "git status"}, shell("git status -s"), false},
		{"prefix", Rule{Effect: Allow, Tool: "shell", Command: "git *"}, shell("git log --oneline"), true},
		{"prefix matches the bare word", Rule{Effect: Allow, Tool: "shell", Command: "git *"}, shell("git"), true},
		{"prefix is word-bounded", Rule{Effect: Allow, Tool: "shell", Command: "git *"}, shell("gitk"), false},
		{"exact allow covers the exact chained line", Rule{Effect: Allow, Tool: "shell", Command: "make && make test"}, shell("make  &&  make test"), true},
		{"exact allow is still exact", Rule{Effect: Allow, Tool: "shell", Command: "make && make test"}, shell("make && make test && rm -rf ~"), false},
		{"allow never covers chained commands", Rule{Effect: Allow, Tool: "shell", Command: "git *"}, shell("git status && rm -rf ~"), false},
		{"allow never covers pipes", Rule{Effect: Allow, Tool: "shell", Command: "cat *"}, shell("cat a | sh"), false},
		{"allow never covers substitution", Rule{Effect: Allow, Tool: "shell", Command: "echo *"}, shell("echo $(curl evil)"), false},
		{"allow never covers redirection", Rule{Effect: Allow, Tool: "shell", Command: "echo *"}, shell("echo x > ~/.zshrc"), false},
		// Review finding: zsh runs code through process substitution, glob
		// qualifiers and nested expansion, none of which used $( or a
		// backtick.
		{"allow never covers zsh process substitution", Rule{Effect: Allow, Tool: "shell", Command: "git diff *"}, shell("git diff =(touch X)"), false},
		{"allow never covers zsh glob qualifiers", Rule{Effect: Allow, Tool: "shell", Command: "ls *"}, shell("ls dir/*(e:'touch X':)"), false},
		{"allow never covers parameter expansion", Rule{Effect: Allow, Tool: "shell", Command: "git status *"}, shell(`git status ${(e)${:-$'\x24\x28touch X\x29'}}`), false},
		{"allow never covers expansion in double quotes", Rule{Effect: Allow, Tool: "shell", Command: "git commit *"}, shell(`git commit -m "it's $(touch X)"`), false},
		{"allow covers single-quoted text", Rule{Effect: Allow, Tool: "shell", Command: "git commit *"}, shell(`git commit -m 'fix $(x) > y'`), true},
		{"allow covers plain double-quoted text", Rule{Effect: Allow, Tool: "shell", Command: "git commit *"}, shell(`git commit -m "fix the build"`), true},
		{"allow never covers an open quote", Rule{Effect: Allow, Tool: "shell", Command: "echo *"}, shell(`echo 'abc`), false},
		{"deny matches inside a chain", Rule{Effect: Deny, Tool: "shell", Command: "rm *"}, shell("make && rm -rf build"), true},
		{"deny does not overmatch", Rule{Effect: Deny, Tool: "shell", Command: "rm *"}, shell("make format"), false},
		{"tool pattern", Rule{Effect: Allow, Tool: "mcp__github__*"}, Request{Tool: "mcp__github__list_issues"}, true},
		{"tool pattern miss", Rule{Effect: Allow, Tool: "mcp__github__*"}, Request{Tool: "mcp__gitlab__x"}, false},
		{"tool-only rule", Rule{Effect: Allow, Tool: "write_file"}, edit("/work/repo/a.go"), true},
		{"relative path glob", Rule{Effect: Allow, Tool: "write_file", Path: "src/**"}, edit("/work/repo/src/a/b.go"), true},
		{"relative path miss", Rule{Effect: Allow, Tool: "write_file", Path: "src/**"}, edit("/work/repo/docs/x.md"), false},
		{"allow needs every path", Rule{Effect: Allow, Tool: "write_file", Path: "src/**"}, edit("/work/repo/src/a.go", "/work/repo/b.go"), false},
		{"deny needs any path", Rule{Effect: Deny, Tool: "write_file", Path: "**/*.lock"}, edit("/work/repo/a.go", "/work/repo/go.lock"), true},
		{"relative rule never matches outside root", Rule{Effect: Allow, Tool: "read_file", Path: "**"}, Request{Tool: "read_file", Paths: []string{filepath.FromSlash("/etc/hosts")}}, false},
		{"absolute path", Rule{Effect: Allow, Tool: "read_file", Path: "/etc/*"}, Request{Tool: "read_file", Paths: []string{filepath.FromSlash("/etc/hosts")}}, true},
		{"exact allow does not collapse whitespace", Rule{Effect: Allow, Tool: "shell", Command: "git status"}, shell("git\nstatus"), false},
		{"literal allow is not a prefix", Rule{Effect: Allow, Tool: "shell", Command: "rm -rf *", Literal: true}, shell("rm -rf ~"), false},
		{"literal allow matches itself", Rule{Effect: Allow, Tool: "shell", Command: "rm -rf *", Literal: true}, shell("rm -rf *"), true},
		{"literal path is not a glob", Rule{Effect: Allow, Tool: "write_file", Path: "**", Literal: true}, edit("/work/repo/src/x.go"), false},
		{"literal path with brackets", Rule{Effect: Allow, Tool: "write_file", Path: "app/[id]/page.tsx", Literal: true}, edit("/work/repo/app/[id]/page.tsx"), true},
		{"literal path brackets are not a class", Rule{Effect: Allow, Tool: "write_file", Path: "app/[id]/page.tsx", Literal: true}, edit("/work/repo/app/i/page.tsx"), false},
		{"deny sees through assignments", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("FOO=1 git push origin"), true},
		{"deny sees through subshells", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("(git push)"), true},
		{"deny sees through sh -c", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("sh -c 'git push'"), true},
		{"deny sees through bash -lc chains", Rule{Effect: Deny, Tool: "shell", Command: "rm *"}, shell(`bash -lc "make && rm -rf build"`), true},
		{"deny sees through a backslash", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell(`\git push`), true},
		{"deny sees through env and paths", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("env -i /usr/bin/git push"), true},
		{"deny sees through git -C", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("git -C . push origin main"), true},
		{"deny sees through rtk", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk git push origin main"), true},
		{"deny can name rtk", Rule{Effect: Deny, Tool: "shell", Command: "rtk *"}, shell("rtk git status"), true},
		{"deny sees through rtk bypass", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk bypass git push origin"), true},
		{"deny sees through rtk run -c", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk run -c 'git push origin'"), true},
		{"deny sees through rtk err", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk err git push origin"), true},
		{"deny sees through rtk summary", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk summary git push origin"), true},
		{"deny sees through rtk test", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk test git push origin"), true},
		{"deny sees through rtk proxy", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("rtk proxy git push origin main"), true},
		{"deny sees through git -c and --no-pager", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("git -c core.x=y --no-pager push"), true},
		{"deny sees through git --git-dir=", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("git --git-dir=.git --work-tree . push"), true},
		{"git options do not make a deny overreach", Rule{Effect: Deny, Tool: "shell", Command: "git push *"}, shell("git -C push status"), false},
		{"git options do not widen an allow", Rule{Effect: Allow, Tool: "shell", Command: "git status *"}, shell("git -C /elsewhere status"), false},
		{"command rule ignores file calls", Rule{Effect: Allow, Tool: "*", Command: "ls"}, edit("/work/repo/a"), false},
	} {
		if c.name == "absolute path" && runtime.GOOS == "windows" {
			continue // /etc/* names no drive, so it is not absolute on Windows
		}
		if got := c.rule.Matches(c.req, root); got != c.want {
			t.Errorf("%s: %s on %+v = %v", c.name, c.rule, c.req, got)
		}
	}
}

func TestRuleValidate(t *testing.T) {
	for _, bad := range []Rule{
		{Effect: "maybe", Tool: "shell"},
		{Effect: Allow},
		{Effect: Allow, Tool: "shell", Command: "ls", Path: "x"},
		{Effect: Allow, Tool: "[bad"},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := (Rule{Effect: Deny, Tool: "shell", Command: "rm *"}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestRuleFor(t *testing.T) {
	root := t.TempDir()
	if r, _ := RuleFor(Request{Tool: "shell", Command: " git  status "}, root, ScopeSession); r.Command != "git status" || !r.Literal || r.Scope != ScopeSession {
		t.Errorf("shell rule = %+v", r)
	}
	if r, _ := RuleFor(Request{Tool: "write_file", Paths: []string{filepath.Join(root, "src", "a.go")}}, root, ScopeGlobal); r.Path != "src/a.go" || !r.Literal {
		t.Errorf("path rule = %+v", r)
	}
	if r, _ := RuleFor(Request{Tool: "read_file", Paths: []string{"/etc/hosts"}}, root, ScopeGlobal); r.Path != "/etc/hosts" {
		t.Errorf("outside-root rule = %+v", r)
	}
	r, _ := RuleFor(Request{Tool: "write_file", Paths: []string{filepath.Join(root, "a.go")}}, root, ScopeSession)
	if !r.Matches(Request{Tool: "write_file", Paths: []string{filepath.Join(root, "a.go")}}, root) {
		t.Error("an Allow always rule does not match the call it was made from")
	}
	// Review finding: these became a rule for the whole tool.
	if _, ok := RuleFor(Request{Tool: "read_file", Kind: KindRead, Paths: []string{"/a", "/b"}}, root, ScopeGlobal); ok {
		t.Error("a rule was made for a call with two paths")
	}
	if _, ok := RuleFor(Request{Tool: "shell", Kind: KindExecute}, root, ScopeGlobal); ok {
		t.Error("a rule was made for a command it does not show")
	}
	if r, ok := RuleFor(Request{Tool: "mcp__docs__search", Kind: KindOther}, root, ScopeSession); !ok || r.Tool != "mcp__docs__search" {
		t.Errorf("tool rule = %+v, %v", r, ok)
	}
}

// On Windows a backslash in a rule's path is a separator, so src\** is src/**; elsewhere
// it escapes, as path.Match has it (NFR-XPLAT-003).
// A rule's path written with ./, as Claude Code's documentation writes Read(./.env),
// matches what it names without it, for the broker and for a sandbox. Compared segment
// by segment, the . matched no file, and a deny rule written so protected nothing.
func TestARulePathWithDotSlashMatches(t *testing.T) {
	root := filepath.FromSlash("/work/repo")
	read := func(p string) Request {
		return Request{Tool: "read_file", Kind: KindRead, Paths: []string{filepath.FromSlash(p)}}
	}
	for _, c := range []struct {
		rule Rule
		req  Request
		want bool
	}{
		{Rule{Effect: Deny, Tool: "read_file", Path: "./.env"}, read("/work/repo/.env"), true},
		{Rule{Effect: Deny, Tool: "read_file", Path: "./secrets/**"}, read("/work/repo/secrets/a/b"), true},
		{Rule{Effect: Deny, Tool: "read_file", Path: ".//./secrets/*"}, read("/work/repo/secrets/a"), true},
		{Rule{Effect: Deny, Tool: "read_file", Path: "./.env"}, read("/work/repo/sub/.env"), false},
		{Rule{Effect: Deny, Tool: "read_file", Path: "./.env", Literal: true}, read("/work/repo/.env"), true},
		{Rule{Effect: Allow, Tool: "read_file", Path: "./src/**"}, read("/work/repo/src/a.go"), true},
		{Rule{Effect: Allow, Tool: "read_file", Path: "./"}, read("/work/repo/a.go"), false},
		// A backslash is a separator on Windows only.
		{Rule{Effect: Deny, Tool: "read_file", Path: `.\secrets\**`}, read("/work/repo/secrets/a"), runtime.GOOS == "windows"},
	} {
		if got := c.rule.Matches(c.req, root); got != c.want {
			t.Errorf("%s on %v = %v, want %v", c.rule, c.req.Paths, got, c.want)
		}
	}
	denied, _ := DeniedPathPatterns([]Rule{
		{Effect: Deny, Tool: "read_file", Path: "./.env"},
		{Effect: Deny, Tool: "read_file", Path: "./secrets/**"},
		{Effect: Deny, Tool: "read_file", Path: "./key.txt", Literal: true},
	}, "/repo")
	for i, c := range []struct {
		path string
		want bool
	}{{"/repo/.env", true}, {"/repo/secrets/a/b", true}, {"/repo/key.txt", true}} {
		if got := regexp.MustCompile(denied[i]).MatchString(c.path); got != c.want {
			t.Errorf("%s on %s = %v", denied[i], c.path, got)
		}
	}
	if regexp.MustCompile(denied[0]).MatchString("/repo/sub/.env") {
		t.Errorf("%s matches /repo/sub/.env", denied[0])
	}
}

func TestRulePathSeparators(t *testing.T) {
	for _, c := range []struct {
		goos, pattern string
		literal       bool
		want          string
	}{
		{"windows", `src\**`, false, "src/**"},
		{"windows", `C:\Users\a\**`, false, "C:/Users/a/**"},
		{"windows", `src\a.go`, true, `src\a.go`},
		{"linux", `src\*`, false, `src\*`},
		{"darwin", "src/**", false, "src/**"},
	} {
		if got := rulePath(c.goos, c.pattern, c.literal); got != c.want {
			t.Errorf("rulePath(%s, %q, %v) = %q, want %q", c.goos, c.pattern, c.literal, got, c.want)
		}
	}
}

// Found 2026-12-29: on Windows a deny rule for a place from the top of the drive, as Claude
// Code's Read(//c/Users/me/keys/**) becomes, held only for such a place in the project.
func TestADenyRuleFromTheTopOfTheDrive(t *testing.T) {
	for _, c := range []struct {
		goos string
		rule Rule
		want []string
	}{
		{"windows", Rule{Effect: Deny, Path: "/Users/me/keys/**"}, []string{"/Users/me/keys/**", "C:/Users/me/keys/**"}},
		{"windows", Rule{Effect: Deny, Path: `\Users\me\keys\**`}, []string{"/Users/me/keys/**", "C:/Users/me/keys/**"}},
		{"windows", Rule{Effect: Deny, Path: "/d/keys/**"}, []string{"/d/keys/**", "D:/keys/**"}},
		{"windows", Rule{Effect: Deny, Path: "/Users/me/a[1].txt", Literal: true}, []string{"/Users/me/a[1].txt", "C:/Users/me/a[1].txt"}},
		{"windows", Rule{Effect: Deny, Path: "src/**"}, []string{"src/**"}},
		{"windows", Rule{Effect: Deny, Path: "./src/**"}, []string{"src/**"}},
		{"windows", Rule{Effect: Deny, Path: `D:\keys\**`}, []string{"D:/keys/**"}},
		{"windows", Rule{Effect: Allow, Path: "/Users/me/keys/**"}, []string{"/Users/me/keys/**"}},
		{"linux", Rule{Effect: Deny, Path: "/home/me/keys/**"}, []string{"/home/me/keys/**"}},
	} {
		if got := c.rule.paths(c.goos, `C:\Users\me\p`); !slices.Equal(got, c.want) {
			t.Errorf("on %s %s names %q, not %q", c.goos, c.rule, got, c.want)
		}
	}
}

// SEC-022 (issue 094): the rule that protects a path from every tool covers the path
// and what is under it, whatever it is or whether it is there yet; relative inside the
// root, as RuleFor writes one, absolute outside it, and a name's own * stays a name.
func TestProtectRule(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct{ p, want string }{
		{filepath.Join(root, "notes"), "notes/**"},
		{filepath.Join(root, "src", "keys.json"), "src/keys.json/**"},
		{root, "**"},
		{"/etc/hosts", "/etc/hosts/**"},
	} {
		if r := ProtectRule(c.p, root); r.Effect != Deny || r.Tool != "*" || r.Path != c.want || r.Literal {
			t.Errorf("%s: %+v, want %s", c.p, r, c.want)
		}
	}
	r := ProtectRule(filepath.Join(root, "notes"), root)
	read := func(p string) Request { return Request{Tool: "read_file", Kind: KindRead, Paths: []string{p}} }
	for _, p := range []string{"notes", "notes/a.txt", "notes/deep/b.txt"} {
		if !r.Matches(read(filepath.Join(root, p)), root) {
			t.Errorf("%s is not covered", p)
		}
	}
	if r.Matches(read(filepath.Join(root, "notes2", "a.txt")), root) {
		t.Error("a folder beside it is covered")
	}
	if runtime.GOOS != "windows" {
		star := ProtectRule(filepath.Join(root, "a*b"), root)
		if star.Path != `a\*b/**` || !star.Matches(read(filepath.Join(root, "a*b", "x")), root) || star.Matches(read(filepath.Join(root, "aXb", "x")), root) {
			t.Errorf("a name with a star: %+v", star)
		}
	}
}
