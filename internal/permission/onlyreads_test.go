package permission

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// ENV-012: in plan mode an agent in the sandbox's container runs the commands that write
// nothing, and no others.
func TestOnlyReads(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root, p := filepath.Join(home, "repo"), NewPolicy(home, filepath.Join(home, "data"))
	for _, d := range []string{"src", "lib/objects", "lib/src"} {
		os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755)
	}
	os.WriteFile(filepath.Join(root, "lib", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	for line, want := range map[string]bool{
		// Git goes by whatever repository is in the folder it runs in, and the project can bring
		// one (review of 2026-12-30). ROOT stands for the project's folder.
		"cd ROOT && git status": true, "cd ROOT/src && git log -1": true, "cd ROOT; cd src; git status": true, "cd ROOT/src && cd .. && git status": true, "cd src && ls": true,
		"git status; cd ROOT/lib && ls": true, "bash -lc 'cd ROOT && git diff'": true, "cd ROOT/lib && git status": false, "cd ROOT/lib/src && git status": false,
		"cd ROOT && cd lib && git status": false, "cd lib && git status": false, "cd src && git status": false, "cd && git status": false, "cd - && git status": false,
		"cd ~/x && git status": false, "cd /elsewhere && git status": false, "cd ROOT && cd /elsewhere && git status": false, "cd ROOT/.. && git status": false, "bash -lc 'cd ROOT/lib && git diff'": false,
		// printf and test set or look at a variable, and bash runs what is in its name.
		"printf '%s\\n' a b": true, "printf 'a %% %-5s|'": true, "printf --": false, `printf -v 'a[$(rm x)]' x`: false, `printf '%s%n' abc PATH`: false, `printf '%d' 'a[$(rm x)]'`: false,
		"printf %b x": false, "printf": false, "test -d a": true, "test -v a": false, `test -v 'a[$(rm x)]'`: false, `test 'a[$(rm x)]' -eq 1`: false, "test a": false, "test -f a -a -v b": false,

		"ls": true, "ls -la src": true, "cat a.txt b.txt": true, "/usr/bin/bash -lc ls": true, `bash -lc "sed -n '1,200p' internal/a.go"`: true,
		`/usr/bin/bash -lc 'rg -n "func (e \*Engine)" internal | head -50'`: true, `rg -n 'a|b|$c' .`: true, "sed -n 1,40p a.go": true,
		"sed -n '3p;9,$p' a.go": true, "git diff main...HEAD -- a.go": true, "git --no-pager log --oneline -5": true, "git status; git diff --stat": true,
		"grep -rn TODO src 2>/dev/null | sort | uniq -c | sort -rn | head": true, "cd sub && ls || pwd": true, "cat a 2>&1 | wc -l": true, "ls >/dev/null; pwd": true,
		"find . -name '*.go' -not -path './x/*'": true, `find . -name \*.go`: true, "cat src/*.go | wc -l": true, "nl -ba a.go | sed -n '10,20p'": true,
		`rg "end$" a`: true, "cat /etc/os-release": true, "ls\npwd\n": true, "jq .name package.json": true,

		"": false, "rm a": false, "touch a": false, "echo x > a": false, "echo x >> a": false, "cat < a": false, "cat a | tee b": false, "cat a | sh": false,
		"ls &": false, "ls & rm a": false, "ls && rm a": false, "ls; rm a": false, "ls\nrm a": false, "ls || rm a": false, "ls | xargs rm": false,
		"echo $(rm a)": false, "echo `rm a`": false, `echo "$(rm a)"`: false, "echo \"`rm a`\"": false, `echo "$x"`: false, "$x a": false, "(rm a)": false, "{ rm a; }": false,
		"find . -delete": false, "find . -exec rm {} +": false, `find . "-del"ete`: false, `find . -d\elete`: false, "find * -name x": false, "find . {-delete,-x}": false,
		"sed -i s/a/b/ f": false, "sed s/a/b/w f": false, "sed -n '1w out' f": false, "sed -n 1p -i f": false, "sed 1p f": false,
		"sort a -o b": false, "sort -uo b a": false, "sort --out=b a": false, "uniq a b": false, "git push": false, "git": false, "git -c alias.x='!rm a' x": false,
		"git diff --output=x": false, "git branch new": false, "rg --pre ./x a": false, "awk '{print > \"b\"}' a": false, "python3 -c 1": false,
		"FOO=1 ls": false, "./ls": false, "sub/ls": false, "bash -lc 'rm a'": false, "bash -lc ls -x": false, "bash x.sh": false, `bash -lc "bash -lc ls"`: false,
		"cat 'a": false, `cat "a`: false, "ls 2>/dev/nullx": false, "ls 2>a": false, "ls &>/dev/null": false, "ls &>/dev/null rm a": false, "ls;": true, "; ls": false, "ls |": true, "| ls": false,
		"git grep -nO'rm' x": false, "git grep -Orm x": false, "git grep --open-files-in-pager=rm x": false, "git grep -n x": true, "git cat-file --filters a": false,
		"find . -*": false, `find . "-"*`: false, "find . ''*": false, "ls sub/*": true, "find . \"-del\\\nete\"": false, "find . -del\\\nete": false,
		"ls | uniq -- - -out": false, "ls | uniq - -out": false, "file -bC": false, "tail -5f log": false, "/usrls": false, "/usr/bin/ls": true, "/bin/ls": true, "/opt/bin/ls": false,
		`ls "!rm"`: false, "ls !rm": false, "! ls": false, "rg -g '!vendor' x": true, "rg x || true": true, "test -f a && cat a": true,
		"tail -f log": false, "file -C": false, "ls # x": false, `ls \`: false, "time ls": false, "command ls": false, "ls 2>/dev/null rm": true,
	} {
		if got := p.OnlyReads(root, strings.ReplaceAll(line, "ROOT", filepath.ToSlash(root))); got != want {
			t.Errorf("OnlyReads(%q) = %v", line, got)
		}
	}
}
