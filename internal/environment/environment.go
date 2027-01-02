// Package environment is where a session's processes run and its files live
// (ENV-001). It is the only engine package allowed to start processes, and
// every file access a harness makes goes through it; internal/archtest
// enforces that. Each FileSystem call passes the Guard first, so protected
// paths hold for every caller, including external agents' fs/* requests.
package environment

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Kind is the kind of environment.
type Kind string

const (
	KindLocal Kind = "local"
)

// Environment is a place to run a session.
type Environment interface {
	Kind() Kind
	// Root is the project root as an absolute path inside the environment.
	Root() string
	// Resolve turns a path relative to Root (or absolute) into a clean
	// absolute path. It does not check policy.
	Resolve(path string) string
	// Contains reports whether path resolves to a location inside Root.
	Contains(path string) bool
	Exec(ctx context.Context, spec ExecSpec) (ExecResult, error)
	FS() FileSystem
}

// Renamer is implemented by an environment in which files of this computer can have other
// names: a container, where on Windows C:\Users\a\p is /c/Users/a/p. Resolve and FS take
// either.
type Renamer interface {
	// Inside is what a program in it calls the file p of this computer.
	Inside(p string) string
	// Outside is the file of this computer that a program in it calls p, or p itself when
	// this computer has no such file.
	Outside(p string) string
	// Opened is Opened for a program in it that works in dir, a folder of this computer.
	Opened(dir, name string) (string, bool)
}

// Has reports whether what runs in env has the file p of this computer, named as Resolve
// does: in a container only the folders it was given are there.
func Has(env Environment, p string) bool {
	c, ok := env.(interface{ Has(p string) bool })
	return !ok || c.Has(p)
}

// Inside is what a program in env calls the file p of this computer.
func Inside(env Environment, p string) string {
	if r, ok := env.(Renamer); ok {
		return r.Inside(p)
	}
	return p
}

// ExecSpec describes one shell command.
type ExecSpec struct {
	Command string
	// Argv, when set, runs a program directly instead of Command through the
	// shell; the app uses it for its own git queries.
	Argv []string
	// LoginShell runs Argv through the environment's shell, which becomes
	// the program, so one the user installed, such as gh, resolves on
	// their login PATH while the arguments stay as given (shellStart).
	LoginShell bool
	// Cwd defaults to Root.
	Cwd string
	// Env adds variables to the environment's own.
	Env map[string]string
	// RequestEnv adds variables a request named, an agent's terminal/create, after
	// Env. Their values were shown in what was approved, so they are no secret, but
	// they are not trusted either: an environment that runs commands through a program
	// on this computer keeps them out of that program's own environment (Docker puts
	// them on the docker command line, where they reach only the container).
	RequestEnv map[string]string
	// Timeout defaults to DefaultTimeout and is capped at MaxTimeout, or at Longest
	// when that is more: a time the user set for a command of their own (a project's
	// check, HRN-024), or the app's for one of its own, never one an agent asks for.
	Timeout time.Duration
	Longest time.Duration
	// Grace, when set, has a command whose time is up, or whose caller gave up, asked to
	// end first, with all it started, and killed only when it still runs after that long.
	// It is for the app's own git where it changes a repository (SES-010): killed at once,
	// git leaves its lock files and half a worktree. Everything else is killed at once.
	// Windows cannot ask (endProcessGroup). Docker and SSH environments leave it out of
	// what they start on this computer, so there it changes nothing.
	Grace time.Duration
	// MaxOutput caps the combined output kept, in bytes. Default 30 KB.
	MaxOutput int
	// Stdin, when set, is the command's standard input.
	Stdin []byte
	// SeparateStderr keeps standard error apart, in ExecResult.Stderr;
	// Output then holds standard output only (hooks, EXT-005).
	SeparateStderr bool
	// Live, when set, also gets what Output gets as the command writes it,
	// uncapped, so a caller can show it before the command ends (an agent's
	// terminal, HRN-005). A failed write would stop the command's output, so
	// it must not fail.
	Live io.Writer
	// In a sandboxed environment (ENV-009): Network replaces its reach for the
	// user's own commands; ReadOnly also keeps the project from being written;
	// OutsideSandbox runs the command unconfined, once the user has approved
	// that, or for the app's own reading of an external agent's settings, which
	// the agent reads outside it too.
	Network        Network
	ReadOnly       bool
	OutsideSandbox bool
	// probe is the sandbox's own test of itself (CheckSandbox).
	probe bool
}

// timeout is how long the command may take.
func (s ExecSpec) timeout() time.Duration {
	if s.Timeout <= 0 {
		return DefaultTimeout
	}
	return min(s.Timeout, max(s.Longest, MaxTimeout))
}

// ExecResult is a finished command.
type ExecResult struct {
	Output   string // stdout and stderr interleaved, unless SeparateStderr
	Stderr   string
	ExitCode int
	// Signal is what ended a command that was killed, such as SIGKILL; its ExitCode is
	// then -1. It is empty on Windows, which has no signals.
	Signal    string
	TimedOut  bool
	Truncated bool
	Duration  time.Duration
}

const (
	DefaultTimeout   = 2 * time.Minute
	MaxTimeout       = 10 * time.Minute
	DefaultMaxOutput = 30 * 1024
)

// SearchOption changes what Glob and Grep show.
type SearchOption func(*searchConfig)

type searchConfig struct {
	secrets *[]string
	hidden  func(path string) bool
}

func searchWith(opts []SearchOption) searchConfig {
	var c searchConfig
	for _, o := range opts {
		o(&c)
	}
	return c
}

// hides reports whether the file at path, as a result names it, is one Hide leaves out.
func (c searchConfig) hides(path string) bool { return c.hidden != nil && c.hidden(path) }

// SkipSecrets has Grep leave out the files whose names say they hold secrets (SecretPath)
// and append their paths, as they are met, to *left, so a search over a folder shows what
// the user's yes to a search covered and says what it did not.
func SkipSecrets(left *[]string) SearchOption {
	return func(c *searchConfig) { c.secrets = left }
}

// Hide leaves out the files hidden says yes to, by their paths as results name them. They
// count neither toward the limit nor among those SkipSecrets left out, so nothing that
// comes back tells that they are there.
func Hide(hidden func(path string) bool) SearchOption {
	return func(c *searchConfig) { c.hidden = hidden }
}

// FileSystem is a session's view of files. Paths may be relative to Root.
type FileSystem interface {
	ReadFile(path string) ([]byte, error)
	// WriteFile creates parent directories as needed.
	WriteFile(path string, data []byte) error
	Stat(path string) (FileInfo, error)
	ReadDir(path string) ([]FileInfo, error)
	// Glob matches pattern (with ** for any depth) under dir and returns
	// paths relative to Root, sorted, at most limit.
	Glob(ctx context.Context, dir, pattern string, limit int, opts ...SearchOption) ([]string, error)
	// Grep searches files under dir whose relative path matches include (all
	// files when empty) for the regular expression and returns at most limit
	// matches.
	Grep(ctx context.Context, dir, expr, include string, ignoreCase bool, limit int, opts ...SearchOption) ([]Match, error)
}

// FileInfo describes one file or directory.
type FileInfo struct {
	Name  string `json:"name"`
	Path  string `json:"path"` // relative to Root when inside it, else absolute
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

// Match is one grep hit.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Guard is the path policy every FileSystem call checks first. Paths are
// absolute and clean.
type Guard interface {
	CheckRead(path string) error
	CheckWrite(path string) error
}

// FolderGuard is a Guard that knows the session's folders, its own and those added to it.
type FolderGuard interface{ Folders() []string }

// Judged is files, as an Environment's FS gives them, for a call the permission broker judged
// by the paths Resolve gave. Where one of those leads somewhere else by now, through a link
// that a process racing the call put there, it is not opened: another rule may hold there.
func Judged(files FileSystem) FileSystem {
	if f, ok := files.(*localFS); ok {
		judged := *f
		judged.judged = true
		return &judged
	}
	return files
}

// ErrProtected wraps a Guard refusal.
var ErrProtected = errors.New("protected path")

// Missing reports an error that says nothing is there: no such file, or a file where a
// folder of its path would be.
func Missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// IsDir reports whether path is an existing directory on this machine.
func IsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// AppDir makes path, a folder of the app's own that nothing in a project writes to,
// and returns it canonical.
func AppDir(path string) (string, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	return Canonical(path), nil
}

// Canonical returns path absolute, clean and with symlinks resolved when it
// exists, the form project roots are stored in.
func Canonical(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return Unaliased(real)
	}
	return Unaliased(filepath.Clean(path))
}

// Within reports whether p is dir or inside it, both resolved like
// Canonical.
func Within(p, dir string) bool {
	rel, err := filepath.Rel(Canonical(dir), Canonical(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Spellings returns the clean form of p and, when it differs, its
// symlink-free form, so a path check holds whichever one a caller resolves
// to (on macOS /var is a link to /private/var, for example).
//
// The existing part of p is resolved, so a protected directory that does
// not exist yet (a ~/.ssh created after the app started) is still covered
// under its resolved spelling.
//
// A share on another computer or a device (farPath) is not looked at: the broker calls
// this before anyone approved the call, and on Windows looking connects there as the
// user. Its other spelling is only the one without the verbatim prefix.
func Spellings(p string) []string {
	p = filepath.Clean(p)
	out := []string{p}
	if farPaths && farPath(p) {
		if u := Unaliased(p); u != p {
			out = append(out, u)
		}
		return out
	}
	if real := realTarget(p); real != p {
		out = append(out, real)
	}
	return out
}
