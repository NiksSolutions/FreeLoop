package environment

import (
	"path/filepath"
	"runtime"
	"testing"
)

// Security review, 2026-11-13: on Windows, resolving `\\host\share\x` to judge it
// opened an SMB connection to that host, which sends the user's NTLM hash, before the
// broker saw the call. These spellings name a place on another computer or a device,
// and Resolve leaves them alone; the table runs on every system.
func TestFarPath(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{`\\attacker.example\s\x`, true},
		{`//attacker.example/s/x`, true},
		{`\/attacker.example\s`, true},
		{`\\?\UNC\attacker.example\s\x`, true},
		{`//?/UNC/attacker.example/s/x`, true},
		{`\\.\UNC\attacker.example\s\x`, true},
		{`\\.\pipe\x`, true},
		{`\\?\GLOBALROOT\Device\Mup\attacker.example\s`, true},
		{`\\?\Volume{0b1c}\x`, true},
		{`\\attacker.example`, true},
		{`\\?\C:\Users\me\p`, false},
		{`\\.\D:\x`, false},
		{`C:\Users\me\p`, false},
		{`C:x`, false},
		{`\Users\me`, false},
		{`/Users/me/p`, false},
		{`relative\x`, false},
		{``, false},
	} {
		if got := farPath(c.in); got != c.want {
			t.Errorf("farPath(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// On Windows these names are devices in any folder, so a read of C:\p\CON waits for
// typing and a write of C:\p\COM1 reaches a port; the table runs on every system.
func TestDosDevice(t *testing.T) {
	for in, want := range map[string]bool{
		`C:\p\NUL`: true, `C:\p\nul.txt`: true, `con`: true, `C:/p/Con.tar.gz`: true, `aux`: true, `PRN`: true,
		`COM1`: true, `lpt9.log`: true, `COM¹`: true, `NUL `: true, `NUL .txt`: true, `nul:stream`: true,
		`CONIN$`: true, `conout$`: true, `CLOCK$`: true,
		`C:\NUL\x.txt`: false, `null`: false, `console.go`: false, `COM10`: false, `LPT`: false, `aux_x`: false, `x.nul`: false, ``: false,
	} {
		if got := dosDevice(in); got != want {
			t.Errorf("dosDevice(%q) = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[string]bool{
		".git.": true, ".git::$INDEX_ALLOCATION": true, "GIT~1": true, "git~12": true, ".git ": true, "nul": true, "a:b": true,
		".git": false, "a~b": false, "~": false, "x.txt": false, "ünï": false,
	} {
		if got := dosAlias(in); got != want {
			t.Errorf("dosAlias(%q) = %v, want %v", in, got, want)
		}
	}
}

// Found 2026-12-29: a path with no drive that starts with a slash was taken for one relative to
// the project, where Windows reads it from the top of the drive. An agent's change of
// /Users/me/.ssh/config was judged as one of a file in the project, which edits accepted
// without asking cover. The table runs on every system.
func TestOnDrive(t *testing.T) {
	for _, c := range [][3]string{
		{`C:\Users\me\p`, `/Users/me/.ssh/config`, `C:/Users/me/.ssh/config`},
		{`C:\Users\me\p`, `\Users\me\.ssh\config`, `C:\Users\me\.ssh\config`},
		{`D:\p`, `/etc/hosts`, `D:/etc/hosts`},
		{`\\server\share\p`, `/etc/hosts`, `C:/etc/hosts`},
		// As Git Bash and a container name a drive.
		{`C:\Users\me\p`, `/c/Users/me/p/x.go`, `C:\Users\me\p\x.go`},
		{`D:\p`, `/c/Users/me`, `C:\Users\me`},
		{`D:\p`, `/c`, `C:\`},
		{`D:\p`, `/C/Users/me/.ssh/id_rsa`, `C:\Users\me\.ssh\id_rsa`},
		{`D:\p`, `\c\Users\me`, `C:\Users\me`},
		{`D:\p`, `/./c//Users/x/../me`, `C:\Users\me`},
		{`D:\p`, `/cygdrive/c/Users/me`, `C:\Users\me`},
		{`D:\p`, `/proc/cygdrive/C/Users/me`, `C:\Users\me`},
		{`D:\p`, `/mnt/c/Users/me`, `C:\Users\me`},
		{`D:\p`, `/C:/Users/me`, `C:\Users\me`},
		{`D:\p`, `/mnt/data/x`, `D:/mnt/data/x`},
		{`D:\p`, `/cd/x`, `D:/cd/x`},
		// In the folder a drive is at.
		{`C:\p`, `C:x.go`, `C:\p\x.go`},
		{`C:\p`, `c:x.go`, `C:\p\x.go`},
		{`C:\p`, `D:x.go`, `D:\x.go`},
		{`\\server\share\p`, `C:x.go`, `C:\x.go`},
		// These stay as they are.
		{`C:\p`, `x.go`, `x.go`}, {`C:\p`, `sub/x.go`, `sub/x.go`}, {`C:\p`, `..\x.go`, `..\x.go`}, {`C:\p`, ``, ``},
		{`C:\p`, `D:\x.go`, `D:\x.go`}, {`C:\p`, `d:/x.go`, `d:/x.go`},
		{`C:\p`, `\\server\share\x.go`, `\\server\share\x.go`}, {`C:\p`, `//server/share/x.go`, `//server/share/x.go`}, {`C:\p`, `\\?\C:\x.go`, `\\?\C:\x.go`},
	} {
		if got := OnDrive(c[0], c[1]); got != c[2] {
			t.Errorf("OnDrive(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// And Resolve and Contains go by it on Windows.
func TestResolveReadsAPathFromTheTopOfTheDrive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows' paths")
	}
	root := Canonical(t.TempDir())
	l, err := NewLocal(LocalOptions{Root: root, Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := l.Resolve(`/no-such/x.go`), root[:2]+`\no-such\x.go`; got != want || l.Contains(`/no-such/x.go`) {
		t.Errorf("it is %s, not %s, and in the project: %v", got, want, l.Contains(`/no-such/x.go`))
	}
	if p := containerPath("windows", root) + "/x.go"; l.Resolve(p) != filepath.Join(root, "x.go") || !l.Contains(p) {
		t.Errorf("%s is %s", p, l.Resolve(p))
	}
}
