package permission

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// SEC-022 (issue 101): what the broker's path matching says of a deny rule, the
// pattern written for the sandbox says too, row by row: a protected file itself, a
// folder, a name with a pattern's characters, an absolute rule spelled through a
// link, and nothing beside them.
func TestSandboxPatternsAgreeWithTheBroker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox reads these patterns on Windows (OQ-044)")
	}
	base := environment.Canonical(t.TempDir())
	root := filepath.Join(base, "repo")
	realDir, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	for _, d := range []string{root, filepath.Join(realDir, "x")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	in := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	deny := func(path string) Rule { return Rule{Effect: Deny, Tool: "*", Path: path} }
	type row struct {
		path string
		want bool
	}
	type ruleRows struct {
		name string
		rule Rule
		rows []row
	}
	cases := []ruleRows{
		{"a protected file", ProtectRule(in("secrets.txt"), root), []row{
			{in("secrets.txt"), true}, {in("SECRETS.TXT"), true}, {in("secrets.txt/inner"), true},
			{in("secrets.txt.bak"), false}, {in("secrets.txtx"), false}, {in("xsecrets.txt"), false},
			{in("sub/secrets.txt"), false}, {root, false}, {root + "x/secrets.txt", false},
		}},
		{"a protected folder", ProtectRule(in("conf/keys"), root), []row{
			{in("conf/keys"), true}, {in("conf/keys/a"), true}, {in("conf/keys/a/b"), true}, {in("Conf/Keys/A"), true},
			{in("conf"), false}, {in("conf/keys2"), false}, {in("conf/keys2/a"), false}, {in("conf/other"), false},
		}},
		{"a name with a class in it", ProtectRule(in("app/[id]"), root), []row{
			{in("app/[id]"), true}, {in("app/[id]/page.tsx"), true}, {in("app/[ID]/page.tsx"), true},
			{in("app/i"), false}, {in("app/d/page.tsx"), false}, {in("app/id"), false}, {in(`app/\[id]`), false},
		}},
		{"a name with a star, a question mark and a backslash", ProtectRule(in(`a*b/c?d/e\f`), root), []row{
			{in(`a*b/c?d/e\f`), true}, {in(`a*b/c?d/e\f/g`), true},
			{in(`axb/c?d/e\f`), false}, {in(`a*b/cxd/e\f`), false}, {in(`a*b/c?d/ef`), false}, {in(`a*b/c?d`), false},
		}},
		{"an absolute rule spelled through a link", ProtectRule(filepath.Join(link, "x"), root), []row{
			{filepath.Join(realDir, "x"), true}, {filepath.Join(realDir, "x", "a"), true},
			{filepath.Join(link, "x"), true}, {filepath.Join(link, "x", "a"), true},
			{filepath.Join(realDir, "xy"), false}, {realDir, false}, {filepath.Join(realDir, "y", "x"), false},
		}},
		{"the project itself", ProtectRule(root, root), []row{
			{root, true}, {in("a"), true}, {in("a/b"), true}, {root + "x", false}, {base, false},
		}},
		{"a file type at any depth", deny("**/*.pem"), []row{
			{in("key.pem"), true}, {in("a/b/key.PEM"), true}, {in("key.pemx"), false}, {in("pem"), false},
		}},
		{"any depth in the middle", deny("src/**/gen/*.go"), []row{
			{in("src/gen/a.go"), true}, {in("src/x/y/gen/a.go"), true},
			{in("src/gen"), false}, {in("srcx/gen/a.go"), false}, {in("src/xgen/a.go"), false}, {in("gen/a.go"), false},
		}},
		{"an accented name, however it is spelled", ProtectRule(in("s\u00e9cret.txt"), root), []row{
			{in("s\u00e9cret.txt"), true}, {in("se\u0301cret.txt"), true}, {in("S\u00c9CRET.TXT"), true}, {in("SE\u0301CRET.txt"), true},
			{in("secret.txt"), false}, {in("s\u00e8cret.txt"), false},
		}},
		{"a rule spelled with a letter and its mark", deny("se\u0301cret.txt"), []row{
			{in("s\u00e9cret.txt"), true}, {in("se\u0301cret.txt"), true}, {in("secret.txt"), false},
		}},
		{"one character outside ASCII", deny("s?cret.txt"), []row{
			{in("s\u00e9cret.txt"), true}, {in("se\u0301cret.txt"), true}, {in("s\u65e5cret.txt"), true}, {in("sxcret.txt"), true},
			{in("sxycret.txt"), false}, {in("scret.txt"), false},
		}},
		{"one level", deny("docs/*"), []row{{in("docs/a"), true}, {in("docs"), false}, {in("docsx/a"), false}}},
		{"a class and one character", deny("[ab]?.txt"), []row{
			{in("a1.txt"), true}, {in("B2.txt"), true}, {in("c1.txt"), false}, {in("a.txt"), false}, {in("a12.txt"), false},
		}},
		{"a dot and a slash first", deny("./.env"), []row{{in(".env"), true}, {in("sub/.env"), false}, {in("x.env"), false}}},
		{"a literal path", Rule{Effect: Deny, Tool: "read_file", Path: "notes [1]*.txt", Literal: true}, []row{
			{in("notes [1]*.txt"), true}, {in("NOTES [1]*.TXT"), true}, {in("notes 1.txt"), false}, {in("notes [1]x.txt"), false},
		}},
		{"a write rule", Rule{Effect: Deny, Tool: "write_file", Path: "prod/**"}, []row{
			{in("prod"), true}, {in("prod/a/b"), true}, {in("production"), false},
		}},
	}
	if runtime.GOOS == "darwin" {
		// The Mac's own link: /tmp is /private/tmp, which is how the sandbox sees it.
		cases = append(cases, ruleRows{"/tmp and /private/tmp", deny("/tmp/freeloop-issue-101/**"), []row{
			{"/private/tmp/freeloop-issue-101", true}, {"/private/tmp/freeloop-issue-101/a", true},
			{"/tmp/freeloop-issue-101/a", true}, {"/private/tmp/freeloop-issue-1010", false},
		}})
	}
	for _, c := range cases {
		read, write := DeniedPathPatterns([]Rule{c.rule}, root)
		if c.rule.Tool == "write_file" && (len(read) != 0 || len(write) == 0) {
			t.Errorf("%s: a rule on writing gave read %v, write %v", c.name, read, write)
		}
		if c.rule.Tool != "write_file" && (len(read) == 0 || len(write) != 0) {
			t.Errorf("%s: a rule on reading gave read %v, write %v", c.name, read, write)
		}
		var res []*regexp.Regexp
		for _, re := range append(read, write...) {
			res = append(res, regexp.MustCompile(re))
		}
		for _, r := range c.rows {
			broker := c.rule.matchPath(root, r.path)
			sandbox := slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(r.path) })
			if broker != r.want || sandbox != r.want {
				t.Errorf("%s: %s on %s: the broker says %v, the sandbox %v, want %v", c.name, c.rule.Path, r.path, broker, sandbox, r.want)
			}
		}
	}
}

// SEC-022 (issue 101): a denied path and each folder above it, inside the project,
// cannot be given another name; the project itself, the folders beside them and what a
// ** stands for can.
func TestDeniedPathMoves(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox reads these patterns on Windows (OQ-044)")
	}
	base := environment.Canonical(t.TempDir())
	root, scratch := filepath.Join(base, "repo"), filepath.Join(base, "scratch")
	in := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	for _, c := range []struct {
		name  string
		rule  Rule
		moves map[string]bool
	}{
		{"a protected file", ProtectRule(in("conf/keys/id.pem"), root), map[string]bool{
			in("conf"): true, in("conf/keys"): true, in("CONF/Keys"): true, in("conf/keys/id.pem"): true,
			root: false, in("conf2"): false, in("conf/other"): false, in("conf/keys/other.pem"): false, in("conf/keys/id.pem/x"): false, base: false,
		}},
		{"a name with a class in it", ProtectRule(in("app/[id]/page.tsx"), root), map[string]bool{
			in("app"): true, in("app/[id]"): true, in("app/i"): false,
		}},
		{"a rule on writing", Rule{Effect: Deny, Tool: "write_file", Path: "prod/live/**"}, map[string]bool{
			in("prod"): true, in("prod/live"): true, in("prod/test"): false,
		}},
		{"a wildcard between folders", Rule{Effect: Deny, Tool: "*", Path: "src/*/keys/**"}, map[string]bool{
			in("src"): true, in("src/a"): true, in("src/a/keys"): true, in("src/a/b"): false, in("lib"): false,
		}},
		{"any depth", Rule{Effect: Deny, Tool: "*", Path: "**/.env"}, map[string]bool{
			in("a"): false, in("a/b"): false, in(".env"): true, in("a/b/.env"): true,
		}},
		{"an absolute path the sandbox can write", ProtectRule(filepath.Join(scratch, "a", "b"), root), map[string]bool{
			filepath.Join(scratch, "a"): true, filepath.Join(scratch, "a", "b"): true, scratch: false, base: false, filepath.Dir(base): false,
		}},
		{"an absolute path it cannot", ProtectRule(filepath.Join(base, "elsewhere", "a"), root), map[string]bool{
			filepath.Join(base, "elsewhere"): false, filepath.Join(base, "elsewhere", "a"): false, base: false,
		}},
		{"an allow rule", Rule{Effect: Allow, Tool: "*", Path: "open/dir/**"}, map[string]bool{in("open"): false, in("open/dir"): false}},
		{"a rule on a command", Rule{Effect: Deny, Tool: "shell", Command: "rm *"}, map[string]bool{root: false}},
	} {
		moves := DeniedPathMoves([]Rule{c.rule}, root, []string{root, scratch})
		for p, want := range c.moves {
			got := slices.ContainsFunc(moves, func(re string) bool { return regexp.MustCompile(re).MatchString(p) })
			if got != want {
				t.Errorf("%s: %s kept in place = %v, want %v (%v)", c.name, p, got, want, moves)
			}
		}
	}
}

// Issue 124: the paths a deny rule with a ** before a name names, for the sandbox to
// find at a command's start and keep the folders above in place; a rule whose ** only
// ends it, a literal one and an allow rule give none.
func TestDeniedPathFinds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox reads these patterns on Windows (OQ-044)")
	}
	root := "/h/p"
	rules := []Rule{
		{Effect: Deny, Tool: "read_file", Path: "**/.env"},
		{Effect: Deny, Tool: "*", Path: "src/**/keys/*"},
		{Effect: Deny, Tool: "*", Path: "conf/keys/**"},
		{Effect: Deny, Tool: "*", Path: "lit/**/x", Literal: true},
		{Effect: Allow, Tool: "*", Path: "**/open"},
	}
	finds := DeniedPathFinds(rules, root)
	matches := func(p string) bool {
		return slices.ContainsFunc(finds, func(re string) bool { return regexp.MustCompile(re).MatchString(p) })
	}
	for p, want := range map[string]bool{
		"/h/p/.env": true, "/h/p/deep/sub/.env": true, "/h/p/src/a/b/keys/x": true, "/h/p/src/keys/x": true,
		"/h/p/conf/keys/id": false, "/h/p/lit/a/x": false, "/h/p/a/open": false, "/h/p/src/a/b/keys": false, "/h/other/.env": false,
	} {
		if matches(p) != want {
			t.Errorf("%s: found %v, want %v (%v)", p, !want, want, finds)
		}
	}
}
