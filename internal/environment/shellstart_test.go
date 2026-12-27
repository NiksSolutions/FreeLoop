package environment

import (
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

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
