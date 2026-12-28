package environment

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The test binary doubles as a program that is not one of Git Bash's own: it says which
// arguments and variables it got. As "agent" it has a shell of its own start that program,
// as an agent does.
func TestMain(m *testing.M) {
	switch os.Getenv("FREELOOP_TEST_PROGRAM") {
	case "":
		os.Exit(m.Run())
	case "agent":
		exe, _ := os.Executable()
		cmd := exec.Command(LoginShell().Path, "-c", runScript)
		cmd.Env = append(os.Environ(), "FREELOOP_TEST_PROGRAM=says", "ME="+exe, scriptVar+`=exec "$ME" /c/Users/me/x.js /other/x`)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
	default:
		vars := map[string]string{}
		for _, kv := range os.Environ() {
			if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIVEN_") {
				vars[k] = v
			}
		}
		json.NewEncoder(os.Stdout).Encode(whatItGot{os.Args[1:], vars})
	}
}

type whatItGot struct {
	Args []string
	Vars map[string]string
}

// hardArguments are what Git Bash changed on its way in, among others: on its command line it
// takes braces, wildcards, quotes, ~ and @file as a shell does, and two backslashes for one.
// Seen in CI on 2026-12-27: --rules={files} reached an agent as --rules=files.
var hardArguments = []string{
	"--rules={files}", "{a,b}", "*", "?", "[a-z]", "(x)", "~", "~/x", "@go.mod", "it's", `C:\Users\O'Brien\x`, `--dir=C:\a(1)\b`,
	`{"a":"b c"}`, `{"a":1}`, `"`, `""`, "", " ", `a\\b`, `\\server\share\a b`, `ends in a \`, `\\\`, "two\nlines", "a\r\nb", "\ttab",
	"$HOME `id` $(id) %PATH% !x ^ & | < > ; #", "naïve 🎉", "a\uf00ab", "-x", "--", "=", strings.Repeat("long ", 2500) + "end",
}

// hardCommands say what they print. The first matters most: with one backslash lost, its
// second line was a command of its own, which no rule had judged (SEC-002).
var hardCommands = []struct {
	command, prints string
	code            int
}{
	{command: "printf '%s\\n' a\\\\\\\necho b", prints: `a\echo` + "\nb"},
	{command: `printf '%s' 'a\\b' "c\\d" e\\f`, prints: `a\\bc\de\f`},
	{command: "echo one\necho two", prints: "one\ntwo"},
	{command: `printf '%s|' "it's" '"' {z} $((1+1))`, prints: `it's|"|{z}|2|`},
	{command: "cat <<'EOF'\n$x `y` \\\\ {z}\nEOF", prints: "$x `y` \\\\ {z}"},
	{command: `echo "$# ${FREELOOP_SCRIPT-none} $(env | grep -c '^FREELOOP')"`, prints: "0 none 0"},
	{command: "# a comment\necho 🎉", prints: "🎉"},
	// Git Bash cut a command off after 8,186 characters, without a word.
	{command: "echo " + strings.Repeat("x", 20_000) + " end", prints: strings.Repeat("x", 20_000) + " end"},
	{command: "exit 3", code: 3},
}

// SEC-002, OQ-043: the command line Git Bash is started with on Windows is the same whatever
// it is to run, which arrives as it was given. Tried here with the shells of a Mac or of
// Linux; the test below has Git Bash itself.
func TestGitBashGetsWhatItIsGiven(t *testing.T) {
	shells := [][]string{{"bash", "-c"}, {"sh", "-c"}, {"dash", "-c"}}
	if runtime.GOOS == "windows" {
		shells = nil
	}
	for _, shell := range shells {
		if _, err := exec.LookPath(shell[0]); err != nil {
			t.Logf("%s is not here", shell[0])
			continue
		}
		run := func(script string, argv []string) (string, int) {
			t.Helper()
			line, vars, err := shellStart("windows", shell, script, argv)
			if err != nil {
				t.Fatal(err)
			}
			if want := append(slices.Clone(shell), `eval "unset -v FREELOOP_SCRIPT; $FREELOOP_SCRIPT"`); !slices.Equal(line, want) {
				t.Fatalf("the command line is %q, want %q whatever it runs", line, want)
			}
			cmd := exec.Command(line[0], line[1:]...)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
			for k, v := range vars {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
			out, err := cmd.Output()
			if _, failed := err.(*exec.ExitError); err != nil && !failed {
				t.Fatal(err)
			}
			return string(out), cmd.ProcessState.ExitCode()
		}
		argv := append([]string{"sh", "-c", `printf '%s|' "$@"; env | grep -c '^FREELOOP'`, "sh"}, hardArguments...)
		if out, _ := run("X=1; ", argv); out != strings.Join(hardArguments, "|")+"|0\n" {
			t.Errorf("%s: a program got %q", shell[0], out)
		}
		for _, c := range hardCommands {
			if out, code := run(c.command, nil); strings.TrimSuffix(out, "\n") != c.prints || code != c.code {
				t.Errorf("%s: %.60q printed %.200q and ended with %d, want %.200q and %d", shell[0], c.command, out, code, c.prints, c.code)
			}
		}
	}

	// Windows hands on no more than so much, and then nothing runs rather than a part.
	if _, _, err := shellStart("windows", []string{"bash", "-c"}, strings.Repeat("🎉", 16_001), nil); err == nil || !strings.Contains(err.Error(), "file") {
		t.Errorf("a command too long for Windows: %v, want what to do instead", err)
	}
	if _, _, err := shellStart("windows", []string{"bash", "-c"}, "", []string{"x", strings.Repeat("x", 32_001)}); err == nil {
		t.Error("an argument too long for Windows was taken")
	}

	// Elsewhere a program gets its arguments one by one, and nothing changes them.
	line, vars, err := shellStart("linux", []string{"sh", "-c"}, "X=1; ", []string{"npx", "{a}"})
	if want := []string{"sh", "-c", `X=1; exec "$0" "$@"`, "npx", "{a}"}; err != nil || len(vars) != 0 || !slices.Equal(line, want) {
		t.Errorf("on Linux: %q %v %v, want %q", line, vars, err, want)
	}
	if line, vars, err := shellStart("darwin", []string{"zsh", "-lc"}, "ls", nil); err != nil || len(vars) != 0 || !slices.Equal(line, []string{"zsh", "-lc", "ls"}) {
		t.Errorf("on a Mac: %q %v %v", line, vars, err)
	}
}

// The same on this computer, through each way there is to start something in its shell: on
// Windows, Git Bash itself.
func TestTheShellGetsWhatItIsGiven(t *testing.T) {
	if runtime.GOOS == "windows" && LoginShell().Path == "bash.exe" {
		t.Skip("no Git Bash on this machine")
	}
	t.Setenv("HOME", t.TempDir())
	l, err := NewLocal(LocalOptions{Root: t.TempDir(), Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	argv := append([]string{"sh", "-c", `printf '%s|' "$@"`, "sh"}, hardArguments...)
	want := strings.Join(hardArguments, "|") + "|"

	res, err := l.Exec(ctx, ExecSpec{Argv: argv, LoginShell: true, MaxOutput: 1 << 20})
	if err != nil || res.Output != want {
		t.Errorf("Exec gave a program %q, %v", res.Output, err)
	}
	p, err := l.Spawn(ctx, SpawnSpec{Argv: argv, Env: map[string]string{"GIVEN": `a\\b {c}`}, LoginShell: true})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(p.Stdout())
	if p.Wait(); string(out) != want {
		t.Errorf("Spawn gave a program %q (%s)", out, p.Stderr())
	}
	for _, c := range hardCommands {
		if res, err := l.Exec(ctx, ExecSpec{Command: c.command, MaxOutput: 1 << 20}); err != nil || strings.TrimSuffix(res.Output, "\n") != c.prints || res.ExitCode != c.code {
			t.Errorf("%.60q printed %.200q and ended with %d (%v), want %.200q and %d", c.command, res.Output, res.ExitCode, err, c.prints, c.code)
		}
	}
	// A request may name any variable, and none that says what runs.
	other := map[string]string{"FREELOOP_SCRIPT": "echo another", "freeloop_script": "echo another", "FREELOOP_ARG_0": "echo", "Freeloop_Arg_1": "another"}
	if res, err := l.Exec(ctx, ExecSpec{Command: "echo mine", RequestEnv: other, Env: other}); err != nil || res.Output != "mine\n" {
		t.Errorf("with a request's own variables a command printed %q, %v", res.Output, err)
	}
	if res, err := l.Exec(ctx, ExecSpec{Argv: []string{"printf", "mine"}, LoginShell: true, RequestEnv: other, Env: other}); err != nil || res.Output != "mine" {
		t.Errorf("with a request's own variables a program printed %q, %v", res.Output, err)
	}

	spec, err := LoginCommand(l, `printf '<%s>' 'a\\b' {c}`)
	if err != nil {
		t.Fatal(err)
	}
	spec.Cols, spec.Rows = 100, 30
	term, err := l.OpenTerminal(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	watch(term).waitFor(t, `<a\\b><{c}>`)
}

// Issue 187: what Git Bash is told to leave alone when it starts a program that is not its
// own, and that it is told no more than that: the program keeps the two variables, and so
// does an agent's own Git Bash. Tried with the shells of a Mac or of Linux, which change
// nothing themselves; the test below has Git Bash itself.
func TestGitBashIsToldWhatToLeaveAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins for Windows' programs are shell scripts")
	}
	bin := t.TempDir()
	for _, name := range []string{"node", "cmd", "Cmd.EXE", `C:\Windows\System32\cmd.exe`, "cmdlet"} {
		says := "#!/bin/sh\nprintf '%s|' \"$@\"\nprintf '\\n%s\\n%s\\n%s' \"${MSYS2_ARG_CONV_EXCL-none}\" \"${MSYS2_ENV_CONV_EXCL-none}\" \"$(env | grep -c '^FREELOOP')\"\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(says), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	long := "--list=/" + strings.Repeat("ä/", 9_000)
	for _, c := range []struct {
		name       string
		argv       []string
		given      map[string]string // the program's variables
		own        []string          // what the user's startup files set
		args       []string          // what the program gets, where that is not what was given
		keep, vars string
	}{
		{name: "nothing Git Bash would change",
			argv:  []string{"node", "-y", "@scope/pkg@1.2", "https://x.example/a?b=/c", "--url=https://x.example/a", "C:/x/y", `--dir=C:\x\y`, "a/b.js", "--in=./a", "read /a and b", `\\server\share\x`, `{"a":1}`},
			given: map[string]string{"SITE": "https://x.example/a:/b", "KEY": "abc/def+g", "MODE": "ask"}},
		{name: "what is written the way Git Bash has it, which it still reads",
			argv:  []string{"node", "/c/Users/me/x.js", "--dir=/c/Users/me", "/c/a:/d/b", "//c", "--path=//api", "--config=/dev/null"},
			given: map[string]string{"DIRS": "/c/a:/c/b", "GIT_CONFIG_GLOBAL": "/dev/null"}},
		{name: "arguments", argv: []string{"node", "-y", "--path=/api", "/api/v1", `src\app:.\dist`, "--mount=/c/Users/me:/data"},
			keep: `--path=/api;/api/v1;src\app:.\dist;--mount=/c/Users/me:/data`},
		{name: "a semicolon ends a name, and what is long is named by how it begins", argv: []string{"node", "/a/b;/c", ";/d", long}, keep: "/a/b;" + string([]rune(long)[:maxKept])},
		{name: "variables", argv: []string{"node", "x"}, given: map[string]string{"TOKEN": "/abc+d==", "BASE_PATH": "/api;/v1", "DATA": "/c/Users/me", "N": "1"}, vars: "BASE_PATH=;TOKEN="},
		{name: "beside what the user has it leave alone", argv: []string{"node", "/api"}, given: map[string]string{"P": "/p"}, own: []string{"MSYS2_ARG_CONV_EXCL=/mine", "MSYS2_ENV_CONV_EXCL=MINE"}, keep: "/mine;/api", vars: "MINE;P="},

		{name: "cmd", argv: []string{"cmd", "/c", "npx", "-y", "pkg", "/c", "--path=/api"}, args: []string{"//c", "npx", "-y", "pkg", "/c", "--path=/api"}, keep: "/c;--path=/api"},
		{name: "cmd by another name", argv: []string{"Cmd.EXE", "/d", "/V:on", "/c", "npx"}, args: []string{"//d", "//V:on", "//c", "npx"}},
		{name: "cmd by its path", argv: []string{`C:\Windows\System32\cmd.exe`, "/C", "npx"}, args: []string{"//C", "npx"}},
		{name: "cmd as Git Bash's users write it", argv: []string{"cmd", "//c", "npx"}},
		{name: "cmd, and nothing is changed", argv: []string{"cmd", "/c", "npx"}, own: []string{"MSYS_NO_PATHCONV=1"}},
		{name: "cmd, and every argument is left alone", argv: []string{"cmd", "/c", "npx"}, own: []string{"MSYS2_ARG_CONV_EXCL=--x;*"}, keep: "--x;*"},
		{name: "cmd, and some are left alone", argv: []string{"cmd", "/c", "npx"}, own: []string{"MSYS2_ARG_CONV_EXCL=/subscriptions"}, args: []string{"//c", "npx"}, keep: "/subscriptions"},
		{name: "cmd, and what is left alone takes in its switch", argv: []string{"cmd", "/c", "server", "/"}, keep: "/"},
		{name: "a program with a name like it", argv: []string{"cmdlet", "/c"}, keep: "/c"},
	} {
		if c.args == nil {
			c.args = c.argv[1:]
		}
		for _, list := range []*string{&c.keep, &c.vars} {
			if *list == "" {
				*list = "none"
			}
		}
		for _, shell := range []string{"bash", "sh", "dash"} {
			if _, err := exec.LookPath(shell); err != nil {
				t.Logf("%s is not here", shell)
				continue
			}
			t.Run(c.name+", "+shell, func(t *testing.T) {
				t.Parallel()
				line, vars, err := shellStart("windows", []string{shell, "-c"}, "", c.argv, c.given)
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(line[0], line[1:]...)
				cmd.Env = append([]string{"PATH=" + bin + ":" + os.Getenv("PATH")}, c.own...)
				for _, m := range []map[string]string{c.given, vars} {
					for k, v := range m {
						cmd.Env = append(cmd.Env, k+"="+v)
					}
				}
				out, err := cmd.CombinedOutput()
				want := strings.Join(c.args, "|") + "|\n" + c.keep + "\n" + c.vars + "\n0"
				if err != nil || string(out) != want {
					t.Errorf("got %q (%v), want %q", out, err, want)
				}
			})
		}
	}
}

// Issue 187: a program that is not one of Git Bash's own gets its arguments and variables as
// they were given, and an agent's own Git Bash still turns its paths into Windows'. On
// Windows this has Git Bash itself start the program; elsewhere nothing would change them.
func TestAProgramGetsPathsAsTheyAreGiven(t *testing.T) {
	windows := runtime.GOOS == "windows"
	if windows && LoginShell().Path == "bash.exe" {
		t.Skip("no Git Bash on this machine")
	}
	t.Setenv("HOME", t.TempDir())
	l, err := NewLocal(LocalOptions{Root: t.TempDir(), Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// start has argv started each way there is, and compares what it got.
	start := func(env map[string]string, want whatItGot, argv ...string) {
		t.Helper()
		check := func(how, out string) {
			t.Helper()
			var got whatItGot
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Errorf("%s %q: %v in %q", how, argv, err, out)
				return
			}
			if !slices.Equal(got.Args, want.Args) {
				t.Errorf("%s %q got\n%q, want\n%q", how, argv, got.Args, want.Args)
			}
			for k, w := range want.Vars {
				if g := got.Vars[k]; g != w {
					t.Errorf("%s %q: %s is %q, want %q", how, argv, k, g, w)
				}
			}
		}
		if res, err := l.Exec(ctx, ExecSpec{Argv: argv, Env: env, LoginShell: true, MaxOutput: 1 << 20}); err != nil {
			t.Error(err)
		} else {
			check("Exec", res.Output)
		}
		p, err := l.Spawn(ctx, SpawnSpec{Argv: argv, Env: env, LoginShell: true})
		if err != nil {
			t.Error(err)
			return
		}
		out, _ := io.ReadAll(p.Stdout())
		p.Wait()
		check("Spawn", string(out))
	}
	vars := map[string]string{"GIVEN_PATH": "/api/v1", "GIVEN_TOKEN": "/abc+d/e==", "GIVEN_LIST": "/a:/b", "GIVEN_CONNECTION": "Server=x;Password=/y;", "GIVEN_SITE": "https://x.example/a"}
	says := maps.Clone(vars)
	says["FREELOOP_TEST_PROGRAM"] = "says"

	for _, args := range [][]string{
		{"--path=/api", "--base=/api/v1", "/v1/items", "-I/usr/include", "/a:/b", "a/b:/c", `src\app:.\dist`, "/D:x", "///x", "+/a==", "x,/y", "--mount=/c/Users/me:/data",
			`{"dir":"/x"}`, "/x y", "/api/../v1", "//server/share/x", "a/b", "@scope/pkg@1.2", "https://x.example/a:/b", `C:\x\y z`, "C:/x/y"},
		{"/c", "/x.js"}, {"/", "/api"}, {"/F", "*"},
	} {
		start(says, whatItGot{args, vars}, append([]string{exe}, args...)...)
	}

	// Written the way Git Bash has it, which no other program knows, beside what is not.
	given := []string{"/c/Users/me/x.js", "--dir=/c/Users/me", "//c", "/dev/null", "--path=/api"}
	want := whatItGot{given, map[string]string{"GIVEN_DIR": "/c/Users/me"}}
	says["GIVEN_DIR"] = "/c/Users/me"
	if windows {
		want = whatItGot{[]string{"C:/Users/me/x.js", "--dir=C:/Users/me", "/c", "nul", "--path=/api"}, map[string]string{"GIVEN_DIR": "C:/Users/me"}}
	}
	start(says, want, append([]string{exe}, given...)...)

	// What such a program runs in a Git Bash of its own is as if the app had not been there.
	agent := map[string]string{"FREELOOP_TEST_PROGRAM": "agent", "GIVEN_PATH": "/api"}
	own := whatItGot{Args: []string{"/c/Users/me/x.js", "/other/x"}}
	if windows {
		root, err := l.Exec(ctx, ExecSpec{Command: "cygpath -m /"})
		if err != nil {
			t.Fatal(err)
		}
		own.Args = []string{"C:/Users/me/x.js", strings.TrimSuffix(strings.TrimSpace(root.Output), "/") + "/other/x"}
	}
	start(agent, own, exe, "--path=/api", "/api/v1")

	if !windows {
		return
	}
	// The way other apps' settings have a server on Windows, since they cannot start npx itself.
	args := []string{"-y", "@scope/pkg", "--path=/api", "/api/v1", "a b"}
	for _, cmd := range [][]string{{"cmd", "/c"}, {"cmd.exe", "/d", "/c"}, {os.Getenv("COMSPEC"), "/C"}, {"cmd", "//c"}} {
		start(says, whatItGot{args, vars}, slices.Concat(cmd, []string{exe}, args)...)
	}
	start(agent, own, "cmd", "/c", exe)
}
