package permission

import "testing"

// ENV-012: in plan mode an agent in the sandbox's container runs the commands that write
// nothing, and no others.
func TestOnlyReads(t *testing.T) {
	for line, want := range map[string]bool{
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
		if got := OnlyReads(line); got != want {
			t.Errorf("OnlyReads(%q) = %v", line, got)
		}
	}
}
