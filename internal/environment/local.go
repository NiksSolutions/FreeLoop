package environment

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// LocalOptions configures a local environment.
type LocalOptions struct {
	Root string
	// Shell runs commands as Shell[0] Shell[1:]... <command>. Default
	// LoginShell().Login: zsh -lc on a Mac (OQ-019).
	Shell []string
	Env   map[string]string
	Guard Guard
	// Sandbox, when set, confines every Exec (ENV-009).
	Sandbox *SandboxOptions
	// NoSSHAgent leaves SSH_AUTH_SOCK out of what commands, agents and terminals
	// inherit, so they cannot use the user's SSH keys.
	NoSSHAgent bool
}

// Local is a folder on this machine.
type Local struct {
	// lingering are process groups a finished command left running, by group, with
	// when their first process started; StopLingering ends them (NFR-REL-005).
	lingerMu  sync.Mutex
	lingering map[int]ledgerEntry

	root  string
	shell []string
	env   map[string]string
	fs    *localFS
	// sandbox, when set, confines every Exec, and look looks through what those left.
	sandbox *SandboxOptions
	look    *lookover
	// noSSHAgent leaves SSH_AUTH_SOCK out of what the environment's processes get.
	noSSHAgent bool
}

// NewLocal returns a local environment rooted at opts.Root, which must be an
// existing directory.
func NewLocal(opts LocalOptions) (*Local, error) {
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	root = Unaliased(root)
	fi, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("environment: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("environment: %s is not a directory", root)
	}
	if opts.Guard == nil {
		return nil, errors.New("environment: Guard is required")
	}
	shell := opts.Shell
	if len(shell) == 0 {
		shell = LoginShell().Login
	}
	l := &Local{root: root, shell: shell, env: opts.Env, sandbox: opts.Sandbox, noSSHAgent: opts.NoSSHAgent}
	l.fs = &localFS{env: l, guard: opts.Guard}
	if opts.Sandbox != nil && opts.Sandbox.Say != nil {
		l.look = newLookover(l, opts.Sandbox)
	}
	return l, nil
}

func (l *Local) Kind() Kind     { return KindLocal }
func (l *Local) Root() string   { return l.root }
func (l *Local) FS() FileSystem { return l.fs }

// Resolve returns where p really is: absolute, clean, and with symlinks in
// its existing part resolved, so the permission broker judges the file a
// call lands on and not the link that points there.
func (l *Local) Resolve(p string) string {
	p = l.named(p)
	// A share on another computer is not looked at to judge a call: on Windows that
	// connects, sending the user's NTLM hash, before anyone approved anything. It is
	// outside the project, so the broker asks, and the file system refuses it.
	if untouchable(l.root, p) {
		return Unaliased(p)
	}
	return realTarget(p)
}

// named is p as the caller names it, absolute and clean, with no link resolved:
// Resolve's start.
func (l *Local) named(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return Named(l.root, p)
}

// Named is the file that p names for a program on this computer that works in root: absolute
// and clean, with no link resolved.
func Named(root, p string) string {
	if runtime.GOOS == "windows" {
		p = OnDrive(root, p)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p)
}

// Contains reports whether p resolves to a location inside Root. Like the
// permission policy it ignores case.
func (l *Local) Contains(p string) bool {
	r, root := FoldPath(l.Resolve(p)), FoldPath(l.root)
	return r == root || strings.HasPrefix(r, root+string(filepath.Separator))
}

// rel returns p relative to Root when it is inside Root, else p.
func (l *Local) rel(p string) string {
	r, err := filepath.Rel(l.root, p)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return p
	}
	return filepath.ToSlash(r)
}

func (l *Local) Exec(ctx context.Context, spec ExecSpec) (ExecResult, error) {
	timeout := spec.timeout()
	limit := spec.MaxOutput
	if limit <= 0 {
		limit = DefaultMaxOutput
	}
	cwd := l.root
	if spec.Cwd != "" {
		cwd = l.Resolve(spec.Cwd)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv, script := spec.Argv, ""
	if len(argv) == 0 {
		script = spec.Command
	}
	var shellVars map[string]string
	if len(argv) == 0 || spec.LoginShell || needsShell(argv[0]) {
		var err error
		if argv, shellVars, err = shellStart(runtime.GOOS, l.shell, script, argv, spec.Env, spec.RequestEnv); err != nil {
			return ExecResult{}, err
		}
	}
	// A request's variables are for the command, not the program that sets up its
	// sandbox, whose own loader would take LD_PRELOAD from them before any confinement
	// (security audit, 2026-12-14): inside the sandbox, env sets them.
	requestEnv := spec.RequestEnv
	if l.sandbox != nil && !spec.OutsideSandbox && len(requestEnv) > 0 {
		pairs := []string{"/usr/bin/env", "--"}
		for _, k := range slices.Sorted(maps.Keys(requestEnv)) {
			if k != "" && !strings.Contains(k, "=") {
				pairs = append(pairs, k+"="+requestEnv[k])
			}
		}
		argv, requestEnv = append(pairs, argv...), nil
	}
	argv, sandboxEnv, err := l.confined(spec, argv)
	if err != nil {
		return ExecResult{}, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = l.environ(l.env, sandboxEnv, spec.Env, requestEnv, shellVars)
	out := &capped{limit: limit}
	errOut := out
	if spec.SeparateStderr {
		errOut = &capped{limit: limit}
	}
	cmd.Stdout, cmd.Stderr = out, errOut
	if spec.Live != nil {
		// One writer for both keeps them on one pipe, in the order written.
		live := io.MultiWriter(out, spec.Live)
		cmd.Stdout = live
		if errOut == out {
			cmd.Stderr = live
		}
	}
	if spec.Stdin != nil {
		cmd.Stdin = bytes.NewReader(spec.Stdin)
	}
	setProcessGroup(cmd)
	// A descendant that leaves the process group can keep the output pipe
	// open forever; stop waiting for it shortly after the command exits.
	cmd.WaitDelay = waitDelay

	if l.look != nil && !spec.OutsideSandbox && !spec.ReadOnly && !spec.probe {
		defer l.look.begins()()
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return ExecResult{}, fmt.Errorf("environment: start %s: %w", cmd.Path, startHint(err))
	}
	if err := joinGroup(cmd); err != nil {
		killProcessGroup(cmd)
		cmd.Wait()
		return ExecResult{}, fmt.Errorf("environment: start %s: %w", cmd.Path, err)
	}
	pgid := cmd.Process.Pid
	started := track(pgid, cmd.Path)
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		// What the command put in the background runs on in its group until the
		// session stops (StopLingering): a dev server the agent started is meant to
		// outlive the command, not the session (NFR-REL-005).
		if groupAlive(pgid) {
			linger(pgid, started)
			l.lingerMu.Lock()
			if l.lingering == nil {
				l.lingering = map[int]ledgerEntry{}
			}
			l.lingering[pgid] = ledgerEntry{Pgid: pgid, Started: started, Lingering: time.Now()}
			l.lingerMu.Unlock()
		} else {
			untrack(pgid, started)
		}
		done <- err
	}()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		endProcessGroup(cmd, spec.Grace)
		waitErr = <-done
	}
	res := ExecResult{Output: out.String(), Truncated: out.truncated, Duration: time.Since(start)}
	if errOut != out {
		res.Stderr = errOut.String()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
	}
	var exitErr *exec.ExitError
	switch {
	// The command ended well, and something it left running holds its output open.
	case waitErr == nil, errors.Is(waitErr, exec.ErrWaitDelay):
	case errors.As(waitErr, &exitErr):
		res.ExitCode, res.Signal = exitErr.ExitCode(), signalOf(exitErr.ProcessState)
	default:
		return res, waitErr
	}
	if ctx.Err() != nil && !res.TimedOut {
		return res, ctx.Err() // cancelled by the caller
	}
	return res, nil
}

// needsShell reports a program that is started through the shell even when nobody asked for
// that: a Windows batch file, as npm's npx.cmd and most shims installed by npm are. Windows
// starts a batch file through cmd.exe, which reads the arguments again by rules of its own,
// so an argument with & or | in it would run something else; Git Bash finds the shim's
// shell-script twin instead and passes the arguments as they are.
func needsShell(program string) bool {
	return runtime.GOOS == "windows" && isBatch(program)
}

// isBatch reports a program that is, or is found on PATH as, a .cmd or .bat file.
func isBatch(program string) bool {
	if p, err := exec.LookPath(program); err == nil {
		program = p
	}
	switch strings.ToLower(filepath.Ext(program)) {
	case ".cmd", ".bat":
		return true
	}
	return false
}

// Lingers reports something this environment's finished commands left running that runs on.
func (l *Local) Lingers() bool {
	l.lingerMu.Lock()
	defer l.lingerMu.Unlock()
	for pgid, e := range l.lingering {
		if groupAlive(pgid) && still(e) {
			return true
		}
	}
	return false
}

// still reports that a group left running is the one it was: one that ended by itself may
// have left its number to another since.
func still(e ledgerEntry) bool { return ProcessStarted == nil || leftover(e) }

// StopLingering stops what this environment's finished commands left running in the
// background, such as a dev server an agent started, and looks through what those in a
// sandbox did last. A session calls it when it stops, and so on quitting (NFR-REL-005).
func (l *Local) StopLingering() {
	l.lingerMu.Lock()
	groups := l.lingering
	l.lingering = nil
	l.lingerMu.Unlock()
	for pgid, e := range groups {
		if still(e) {
			stopGroup(pgid)
		}
		untrack(pgid, e.Started)
	}
	if l.look != nil {
		l.look.look()
	}
}

// waitDelay bounds how long Exec waits for output after the command exits.
var waitDelay = 2 * time.Second

// baseVars are the parts of the app's own environment a command inherits;
// everything else, such as keys the app was started with, stays out.
// Configured variables and secrets come on top (ENV-002, ENV-004).
var baseVars = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "TERM", "TZ", "SSH_AUTH_SOCK"}

// windowsVars are what a program on Windows needs besides: without SYSTEMROOT, for
// one, the network does not work. Windows ignores the case of a variable's name.
var windowsVars = []string{
	"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "USERPROFILE", "USERNAME", "USERDOMAIN",
	"HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)",
	"PROGRAMW6432", "COMMONPROGRAMFILES", "COMMONPROGRAMFILES(X86)", "COMMONPROGRAMW6432", "TEMP", "TMP",
	"COMPUTERNAME", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS",
}

func baseEnv() []string {
	return inherited(runtime.GOOS, os.Environ())
}

// inherited picks from environ what a command on goos inherits.
func inherited(goos string, environ []string) []string {
	var env []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case goos == "windows" && k != "" && (slices.Contains(baseVars, strings.ToUpper(k)) || slices.Contains(windowsVars, strings.ToUpper(k))):
			env = append(env, kv)
		case slices.Contains(baseVars, k) || strings.HasPrefix(k, "LC_"):
			env = append(env, kv)
		}
	}
	return env
}

// environ is what a process the environment starts gets: what it inherits from the app,
// without SSH_AUTH_SOCK when the environment keeps the SSH agent from it, and then each of
// vars, of which the last to name a variable wins.
func (l *Local) environ(vars ...map[string]string) []string {
	env := baseEnv()
	if l.noSSHAgent {
		env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "SSH_AUTH_SOCK=") })
	}
	for _, m := range vars {
		for k, v := range m {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// capped keeps the first limit bytes written to it.
type capped struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.limit - c.buf.Len(); room < len(p) {
		c.buf.Write(p[:max(room, 0)])
		c.truncated = true
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

type localFS struct {
	env   *Local
	guard Guard
	// judged is Judged's.
	judged bool
}

// far refuses a share on another computer or a device outside the project, whatever
// was approved: reading or writing one would sign in there as the user, and nothing a
// session does needs to. A project on a share is read and written as any other.
func (f *localFS) far(abs string) error {
	if untouchable(f.env.root, abs) {
		return fmt.Errorf("%s is on another computer or a device, outside the project, which FreeLoop does not open: %w", abs, ErrProtected)
	}
	return nil
}

func (f *localFS) read(p string) (string, error) {
	abs := f.env.Resolve(p)
	if err := f.far(abs); err != nil {
		return "", err
	}
	if err := f.guard.CheckRead(abs); err != nil {
		return "", err
	}
	// A symlink must not lead around the guard, nor out of the project.
	real := abs
	if r, err := filepath.EvalSymlinks(abs); err == nil && r != abs {
		if err := f.guard.CheckRead(r); err != nil {
			return "", err
		}
		real = r
	}
	if err := f.leaves(p, real); err != nil {
		return "", err
	}
	return abs, nil
}

// leaves refuses a read of p, named in one of the session's folders, that leads out of
// them, to real. A link put there since the broker judged p, by a process racing the call,
// would otherwise get a read allowed inside the project a file outside it. A write there is
// refused by the guard as outside the project; a read outside may be allowed, so this
// one is refused, and naming real asks as for any read outside the project. Harnesses
// name what Resolve returned, so a link that was already there is judged where it
// leads, and only one put there since is refused (issue 113), wherever it leads (Judged).
func (f *localFS) leaves(p, real string) error {
	root, named := f.env.root, f.env.named(p)
	if f.judged {
		if FoldPath(real) != FoldPath(named) {
			return fmt.Errorf("%s has come to lead to %s since the call was judged, through a symbolic link, so it was not opened", p, real)
		}
		return nil
	}
	if named == real || LexicallyWithin(root, real) {
		return nil
	}
	folders := []string{root}
	if g, ok := f.guard.(FolderGuard); ok {
		folders = g.Folders()
	}
	in := func(p string) bool {
		return slices.ContainsFunc(folders, func(dir string) bool { return LexicallyWithin(dir, p) })
	}
	if in(named) && !in(real) {
		return fmt.Errorf("%s leads outside the project, to %s, through a symbolic link, so it was not read; name that path to read it as one outside the project", p, real)
	}
	return nil
}

// realTarget resolves symlinks in the longest existing prefix of abs, so a
// write through a symlinked file or directory is checked where it lands. On a Mac the
// data volume's name is dropped too, as it is another spelling of the same place.
func realTarget(abs string) string {
	dir, rest := abs, ""
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return Unaliased(filepath.Join(real, rest))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return Unaliased(abs)
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// MaxReadBytes caps what ReadFile returns.
const MaxReadBytes = 10 << 20

// open opens the file or folder at p for reading, through the guard (openRead).
func (f *localFS) open(p string) (*os.File, error) {
	abs := f.env.Resolve(p)
	if err := f.far(abs); err != nil {
		return nil, err
	}
	if err := f.guard.CheckRead(abs); err != nil {
		return nil, err
	}
	return f.openRead(p, abs)
}

// openRead opens a file for reading exactly where the guard saw it. The path is
// resolved once, the result is checked, and that path is opened with no symbolic
// link followed anywhere in it, so a folder swapped for a link between the check
// and the open, by a process racing the tool call, fails instead of leading
// around the guard. p is the path as the caller named it, abs where it led then: one
// in the project that now leads out of it is refused (leaves). Not blocking keeps a
// FIFO from hanging the open, and a Windows device such as CON is not opened at all.
func (f *localFS) openRead(p, abs string) (*os.File, error) {
	if err := device(abs); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	if real != abs {
		if err := f.guard.CheckRead(real); err != nil {
			return nil, err
		}
		if err := device(real); err != nil {
			return nil, err
		}
	}
	if err := f.leaves(p, real); err != nil {
		return nil, err
	}
	afterCheck()
	return openExact(real)
}

// openExact opens abs for reading with no symbolic link followed anywhere in it, not
// waiting on a FIFO and not opening a Windows device.
func openExact(abs string) (*os.File, error) {
	if err := device(abs); err != nil {
		return nil, err
	}
	return openNoFollow(abs, os.O_RDONLY|syscall.O_NONBLOCK)
}

// renameNoFollow gives the file at from the name to in the same folder. Like createNoFollow it
// goes through no link on the way there, also one put in place since the file was made.
func renameNoFollow(from, to string) error {
	dir, err := openExact(filepath.Dir(to))
	if err != nil {
		return err
	}
	defer dir.Close()
	return renameIn(dir, filepath.Base(from), filepath.Base(to))
}

func (f *localFS) ReadFile(p string) ([]byte, error) {
	file, err := f.open(p)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	if fi.Size() > MaxReadBytes {
		return nil, fmt.Errorf("%s is %d MB; files over %d MB are not read", p, fi.Size()>>20, MaxReadBytes>>20)
	}
	b, err := io.ReadAll(io.LimitReader(file, MaxReadBytes+1))
	if err == nil && len(b) > MaxReadBytes {
		return nil, fmt.Errorf("%s grew past %d MB while reading", p, MaxReadBytes>>20)
	}
	return b, err
}

func (f *localFS) WriteFile(p string, data []byte) error {
	return f.writeMode(p, data, 0o644)
}

// CopyFile copies the file at rel to the same path under dst, through both
// environments' guards, keeping it as private as it is here.
func (l *Local) CopyFile(dst *Local, rel string) error {
	b, err := l.fs.ReadFile(rel)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(l.Resolve(rel)); err == nil {
		mode = fi.Mode().Perm()
	}
	return dst.fs.writeMode(rel, b, mode)
}

// CopyFrom copies the file at srcPath in src to dstPath here, streamed, as a file
// attached to a message can be hundreds of megabytes (SES-019): read through src's
// guards and written through this one's, as ReadFile and WriteFile are, and kept as
// private as it is there. A file over limit bytes is refused before anything is
// written, and one that grows past it while copied is removed. It returns the bytes
// copied; dstPath must be new, since a failed copy is removed.
func (l *Local) CopyFrom(src *Local, srcPath, dstPath string, limit int64) (int64, error) {
	in, err := src.fs.open(srcPath)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return 0, err
	}
	if !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a regular file", srcPath)
	}
	if fi.Size() > limit {
		return 0, fmt.Errorf("%s is %d MB, over %d MB", srcPath, fi.Size()>>20, limit>>20)
	}
	n, err := l.fs.writeFrom(dstPath, io.LimitReader(in, limit+1), fi.Mode().Perm(), true)
	if err == nil && n > limit {
		os.Remove(realTarget(l.Resolve(dstPath)))
		return 0, fmt.Errorf("%s grew past %d MB while it was copied", srcPath, limit>>20)
	}
	return n, err
}

// Hash returns the SHA-256 of the file at p, read streamed through the guard, so
// two copies of a large file can be told apart without holding either.
func (l *Local) Hash(p string) (string, error) {
	f, err := l.fs.open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// WritePrivate writes a file only its owner can read when it is new, for what
// holds a user's work or settings, such as an export.
func (l *Local) WritePrivate(p string, data []byte) error {
	return l.fs.writeMode(p, data, 0o600)
}

// writeMode writes a file, new ones with mode; an existing one keeps its own.
func (f *localFS) writeMode(p string, data []byte, newMode os.FileMode) error {
	_, err := f.writeFrom(p, bytes.NewReader(data), newMode, false)
	return err
}

// writeFrom writes what r holds to a file as writeMode does, streamed, and returns
// how many bytes it wrote. discard removes what it wrote when the copy fails, for a
// new file that a failure would leave half there.
func (f *localFS) writeFrom(p string, r io.Reader, newMode os.FileMode, discard bool) (int64, error) {
	abs := f.env.Resolve(p)
	if err := f.far(abs); err != nil {
		return 0, err
	}
	if err := f.guard.CheckWrite(abs); err != nil {
		return 0, err
	}
	// A symlink is written where it points, checked there. One whose
	// target does not exist is refused: it would be followed to a place
	// realTarget cannot see, such as a file outside the project a cloned
	// repository's link names.
	target := abs
	if fi, err := os.Lstat(abs); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return 0, fmt.Errorf("%s is a symbolic link to a file that does not exist; it is not written through", p)
		}
		target = real
	}
	// Every symlink in the existing part is resolved and the result checked: that
	// is the path written, and missing folders are made along it.
	real := realTarget(target)
	if real != abs {
		if err := f.guard.CheckWrite(real); err != nil {
			return 0, err
		}
	}
	if f.judged {
		if err := f.leaves(p, real); err != nil {
			return 0, err
		}
	}
	// On Windows COM1 or PRN in any folder is a port or a printer, and NUL swallows
	// what an agent believes it saved.
	if err := device(abs); err != nil {
		return 0, err
	}
	if err := device(real); err != nil {
		return 0, err
	}
	// A package manager's hard link into its store is one file with that of every other
	// project, and written here it would change in all of them. The project gets a file of
	// its own in its place (ENV-009).
	to := real
	if fi, err := os.Lstat(real); err == nil && fi.Mode().Perm()&0o200 != 0 && linkedPackage(real) {
		to, newMode, discard = real+"-"+rand.Text(), fi.Mode().Perm(), true
	}
	afterCheck()
	// A link put in place since the check, here or in a folder on the way, is not
	// followed, and no folder is made through one.
	file, err := createNoFollow(to, newMode)
	if err != nil {
		if errors.Is(err, errNotRegular) {
			return 0, fmt.Errorf("%s is not a regular file", p)
		}
		return 0, err
	}
	n, err := io.Copy(file, r)
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err == nil && to != real {
		err = renameNoFollow(to, real)
	}
	if err != nil && discard {
		os.Remove(to)
	}
	return n, err
}

func (f *localFS) Stat(p string) (FileInfo, error) {
	abs, err := f.read(p)
	if err != nil {
		return FileInfo{}, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return FileInfo{}, err
	}
	return FileInfo{Name: fi.Name(), Path: f.env.rel(abs), IsDir: fi.IsDir(), Size: fi.Size()}, nil
}

// ReadDir lists the folder at p, opened as ReadFile opens a file (openRead), so a folder
// swapped for a link since its check is not listed.
func (f *localFS) ReadDir(p string) ([]FileInfo, error) {
	dir, err := f.open(p)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	abs := dir.Name()
	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		fi := FileInfo{Name: e.Name(), Path: f.env.rel(filepath.Join(abs, e.Name())), IsDir: e.IsDir()}
		if info, err := e.Info(); err == nil {
			fi.Size = info.Size()
		}
		out = append(out, fi)
	}
	return out, nil
}

// skipDirs are never descended into by Glob and Grep.
var skipDirs = map[string]bool{".git": true, "node_modules": true}

// walk visits regular files under dir, skipping skipDirs and paths the guard
// refuses, and calls fn with the absolute path and the path relative to dir. It
// follows no link below dir: each folder is opened as it was listed, with no link
// anywhere in its path (exactFS), so one swapped for a link since, by a process racing
// the search, is passed over rather than walked through, out of the project or round
// a loop.
func (f *localFS) walk(ctx context.Context, dir string, fn func(abs, rel string) (stop bool)) error {
	root, err := f.read(dir)
	if err != nil {
		return err
	}
	errStop := errors.New("stop")
	err = fs.WalkDir(exactFS(root), ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		if d.IsDir() {
			if rel != "." && skipDirs[d.Name()] {
				return fs.SkipDir
			}
			if f.guard.CheckRead(p) != nil {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || f.guard.CheckRead(p) != nil {
			return nil
		}
		if fn(p, rel) {
			return errStop
		}
		return nil
	})
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

// exactFS opens the paths below a folder as they are named, following no link
// anywhere in them (openExact), for walk.
type exactFS string

func (root exactFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	file, err := openExact(filepath.Join(string(root), filepath.FromSlash(name)))
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (f *localFS) Glob(ctx context.Context, dir, pattern string, limit int, opts ...SearchOption) ([]string, error) {
	if _, err := path.Match(strings.ReplaceAll(pattern, "**", "*"), ""); err != nil {
		return nil, fmt.Errorf("bad pattern %q: %w", pattern, err)
	}
	cfg := searchWith(opts)
	var out []string
	err := f.walk(ctx, dir, func(abs, rel string) bool {
		if MatchGlob(pattern, rel) {
			if shown := f.env.rel(abs); !cfg.hides(shown) {
				out = append(out, shown)
			}
		}
		return limit > 0 && len(out) >= limit
	})
	sort.Strings(out)
	return out, err
}

func (f *localFS) Grep(ctx context.Context, dir, expr, include string, ignoreCase bool, limit int, opts ...SearchOption) ([]Match, error) {
	cfg := searchWith(opts)
	if ignoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, fmt.Errorf("bad regular expression: %w", err)
	}
	var out []Match
	lines := bufio.NewReaderSize(nil, 1024*1024) // each file's in turn
	err = f.walk(ctx, dir, func(abs, rel string) bool {
		if include != "" && !MatchGlob(include, rel) && !MatchGlob(include, path.Base(rel)) {
			return false
		}
		if cfg.secrets != nil {
			if shown := f.env.rel(abs); SecretPath(filepath.ToSlash(shown)) {
				if !cfg.hides(shown) {
					*cfg.secrets = append(*cfg.secrets, shown)
				}
				return false
			}
		}
		file, err := openExact(abs)
		if err != nil {
			return false
		}
		defer file.Close()
		lines.Reset(file)
		found := false
		for n := 1; ; {
			// One longer than the buffer, as in a minified file, comes in parts.
			line, more, err := lines.ReadLine()
			if err != nil {
				return false
			}
			// A file with Windows line endings keeps its \r out of the match, so foo$
			// finds foo at a line's end, and out of what is shown.
			line = bytes.TrimSuffix(line, []byte("\r"))
			if n == 1 && bytes.IndexByte(line, 0) >= 0 {
				return false // binary
			}
			if re.Match(line) {
				// Asked at a file's first match, not of every file: the answer resolves links.
				if !found && cfg.hides(f.env.rel(abs)) {
					return false
				}
				found = true
				text := string(line)
				if len(text) > 500 {
					text = text[:500] + "…"
				}
				out = append(out, Match{Path: f.env.rel(abs), Line: n, Text: text})
				if limit > 0 && len(out) >= limit {
					return true
				}
			}
			if !more {
				n++
			}
		}
	})
	return out, err
}

// MatchGlob matches a slash-separated relative path against a pattern in
// which ** matches any number of path segments and the other wildcards are
// path.Match's.
func MatchGlob(pattern, name string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(name); i++ {
				if matchSegments(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}
