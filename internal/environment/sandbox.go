package environment

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp/syntax"
	"runtime"
	"slices"
	"strings"
)

// The native sandbox (ENV-009). A local environment can run its commands under
// an operating-system confinement, so they reach the project and little else.
// The rules are the Confiner's to enforce, which lives with the platform's code
// (NFR-XPLAT-002). Agents and MCP servers the environment spawns stay outside
// it: only Exec is confined.

// InstalledDirs are the folders package managers unpack other people's code into.
// Packages ship their own AGENTS.md and CLAUDE.md (next and effect do), so a sandbox
// leaves such files in them alone, as npm ci needs, and the built-in agent takes no
// instructions from them (OQ-060). Matched by name in any case, as macOS's sandbox
// compares paths.
var InstalledDirs = []string{"node_modules", "bower_components", ".venv", "venv", "site-packages", "vendor", "Pods"}

// Network says how far a confined command can connect.
type Network string

const (
	// NetworkLocalhost is this computer's loopback only (OQ-028): tests and dev
	// servers work, and so does anything else listening here.
	NetworkLocalhost Network = "localhost"
	NetworkNone      Network = "none"
	// NetworkAll is for the user's own commands: setup, archive, run, hooks.
	NetworkAll Network = "all"
)

// Confinement is what a confined command may reach. Paths are absolute.
type Confinement struct {
	// Home is unreadable except for what is listed here.
	Home string
	// Write is the project: readable, and writable unless ReadOnly.
	Write []string
	// Scratch is always writable: temp files and the project's caches.
	Scratch []string
	// Protected are paths under Write that are never written, whether or not
	// they exist yet.
	Protected []string
	// Read are more readable places under Home, such as toolchains.
	Read []string
	// ProtectedPatterns are the same as regular expressions over absolute paths,
	// for deny rules with wildcards.
	ProtectedPatterns []string
	// FolderPatterns are never written either, except inside one of Repositories:
	// the nested repositories of a folder that may hold another folder with finer
	// rules, as a wide folder the sandbox may write can hold the session's own
	// (issue 092).
	FolderPatterns []string
	// Repositories are the git directories of the folders under Write, whose config
	// and hooks Protected keeps and whose commits git makes: FolderPatterns do not
	// close them.
	Repositories []string
	// ProtectedNames are file names never created or changed anywhere under Write,
	// in any spelling the file system opens as the same, except inside a folder
	// named in Installed. Removing one stays allowed where the system tells removing
	// from changing (Seatbelt); bubblewrap keeps those that exist read-only.
	ProtectedNames []string
	// Installed are the names of the folders package managers unpack other people's
	// code into, which ships files with those names (InstalledDirs).
	Installed []string
	// Linked are the installed packages under Write whose files every other project that
	// uses them has too (FindLinked), and are never written for that. The folders above
	// them keep their place (AboveLinked). They are not among Protected, as nothing looks
	// after them: no program goes by them, and one can hold 100,000 files.
	Linked []LinkedPackages
	// NoMove are folders whose contents can change but which cannot themselves be
	// renamed or removed: protecting .git/config means nothing if .git can be moved
	// aside, edited and moved back. NoMovePatterns are the same as regular
	// expressions.
	NoMove         []string
	NoMovePatterns []string
	// NoMoveFinds are regular expressions for paths whose folders, from each one found
	// at a command's start in the folders it can write up to that folder, keep their
	// names too: what a deny rule with a ** names, which could otherwise be moved out of
	// the place the rule is about (issue 124). A sandbox whose rules move with a folder,
	// as Linux's mounts do, needs none.
	NoMoveFinds []string
	// NoAccess is neither readable nor writable, and wins over the above.
	NoAccess []string
	// NoAccessPatterns are regular expressions over absolute paths, for deny
	// rules with wildcards.
	NoAccessPatterns []string
	// ReadAlways stays readable even inside NoAccess: the app's skill store,
	// whose scripts the agent runs, in its otherwise closed data folder.
	ReadAlways []string
	Network    Network
	// NoListen are ports no command may listen on: those of the model servers on this
	// computer that sessions send prompts to, whose place a command could take while
	// the server is down, reading other sessions' prompts and answering them (security
	// audit, 2026-12-14), and the one phones reach the app on, whose requests bring their
	// key (2027-01-01). Seatbelt holds commands to it. Bubblewrap's listen in a network of
	// their own, which offers this computer nothing but with NetworkAll (pastaArgs).
	NoListen []int
	ReadOnly bool
	// Certificates lets commands ask the system to verify TLS certificates, as
	// Go does, for an environment that can reach listed hosts (ENV-010).
	Certificates bool
	// ProxySocket is the egress proxy's Unix socket and ProxyPort the loopback
	// port its variables name (ENV-010). A sandbox whose commands cannot reach
	// this computer's loopback, bubblewrap's without pasta (OQ-037), mounts the
	// socket in and has a bridge inside listen on the port. Seatbelt reaches the
	// proxy on loopback and ignores both.
	ProxySocket string
	ProxyPort   int
}

// SandboxBridgeArg is the hidden first argument that makes the app's own binary
// the bridge inside a sandbox (RunSandboxBridge): the binary is the one helper
// sure to be there, since nothing else may need installing.
const SandboxBridgeArg = "sandbox-bridge"

// Confiner wraps a command line so that it runs confined. An error means it
// must not run at all: there is no unconfined fallback.
type Confiner interface {
	Confine(c Confinement, argv []string) ([]string, error)
}

// SandboxOptions turns a local environment's Exec into confined commands.
type SandboxOptions struct {
	Confiner Confiner
	Base     Confinement
	// Env replaces, for confined commands only, the variables that name caches
	// and temp files, so nothing is written where the user's own tools read.
	// Whatever names a file such commands can change belongs here, never in
	// LocalOptions.Env, which the unconfined terminal and Spawn also get.
	Env map[string]string
	// NetworkEnv goes only with commands that have the sandbox's own network,
	// not those given NetworkAll: the variables of an egress proxy (ENV-010).
	NetworkEnv map[string]string
	// Reach says in words where commands can connect, for the agent.
	Reach string
	// Live adds what can change during a session: the deny rules, the folders the user
	// added with the linked packages in all of them, and the ports no command may listen on.
	Live func(*Confinement)
	// Probe is a path a confined command must not be able to create.
	Probe string
	// Names are those of files that other programs go by, at the top of the folders the
	// commands write and at any depth of them, for a look at what the commands left there
	// (lookover). Aside is a folder for what is taken out of the project then, and Say tells the
	// user of it, nil for no such look.
	Names struct{ Top, Deep []string }
	Aside string
	Say   func(string)
}

// Sandboxed reports whether this environment confines its commands.
func (l *Local) Sandboxed() bool { return l.sandbox != nil }

// IsSandboxed reports whether env confines its commands: with the system's sandbox, which a
// command can be let out of, or as a box (Boxed), which none is.
func IsSandboxed(env Environment) bool {
	l, ok := env.(*Local)
	return ok && l.Sandboxed() || Boxed(env)
}

// confined wraps argv for spec, and says which variables go with it.
func (l *Local) confined(spec ExecSpec, argv []string) ([]string, map[string]string, error) {
	if l.sandbox == nil || spec.OutsideSandbox {
		return argv, nil, nil
	}
	if l.sandbox.Confiner == nil {
		return nil, nil, errors.New("this environment is sandboxed, and this system has no sandbox; the command did not run")
	}
	c := l.sandbox.Base
	if l.sandbox.Live != nil {
		// What Live may add to, copied, so that one command's additions never reach
		// the base another command starts from.
		c.Write = slices.Clone(c.Write)
		c.Protected = slices.Clone(c.Protected)
		c.FolderPatterns = slices.Clone(c.FolderPatterns)
		c.Repositories = slices.Clone(c.Repositories)
		c.NoMove = slices.Clone(c.NoMove)
		c.NoAccessPatterns = slices.Clone(c.NoAccessPatterns)
		c.ProtectedPatterns = slices.Clone(c.ProtectedPatterns)
		c.NoMovePatterns = slices.Clone(c.NoMovePatterns)
		c.NoMoveFinds = slices.Clone(c.NoMoveFinds)
		l.sandbox.Live(&c)
	}
	if spec.Network != "" {
		c.Network = spec.Network
	}
	c.ReadOnly = spec.ReadOnly
	switch {
	case l.look == nil || c.ReadOnly:
	case spec.probe:
		go l.look.learns(c) // for the first command, which waits for it
	default:
		c.NoMove = append(slices.Clip(c.NoMove), l.look.learns(c)...)
	}
	out, err := l.sandbox.Confiner.Confine(c, argv)
	if err != nil {
		return nil, nil, fmt.Errorf("the sandbox cannot run this command, so it did not run: %w", err)
	}
	env := maps.Clone(l.sandbox.Env)
	if c.Network != NetworkAll && len(l.sandbox.NetworkEnv) > 0 {
		if env == nil {
			env = map[string]string{}
		}
		maps.Copy(env, l.sandbox.NetworkEnv)
	}
	return out, env, nil
}

// SandboxReach says where this environment's commands can connect.
func SandboxReach(env Environment) string {
	if l, ok := env.(*Local); ok && l.sandbox != nil && l.sandbox.Reach != "" {
		return l.sandbox.Reach
	}
	if d, ok := env.(*Docker); ok && d.opts.Box != nil && d.opts.Box.Reach != "" {
		return d.opts.Box.Reach
	}
	return "only this computer's localhost"
}

// ProxyEnv is what points the usual tools at an egress proxy. Node needs asking,
// and npm has its own names. A tool that ignores all of these gets no connection.
func ProxyEnv(proxy string) map[string]string {
	env := map[string]string{"NODE_USE_ENV_PROXY": "1", "npm_config_proxy": proxy, "npm_config_https_proxy": proxy, "PIP_PROXY": proxy, "NO_PROXY": "localhost,127.0.0.1,::1", "no_proxy": "localhost,127.0.0.1,::1"}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		env[k] = proxy
	}
	return env
}

// ConfineTerminal confines a terminal that runs one command; outside a sandbox it stays as
// it is.
func (l *Local) ConfineTerminal(spec *TerminalSpec, network Network) error {
	argv, vars, err := l.confined(ExecSpec{Network: network}, spec.Argv)
	if err != nil {
		return err
	}
	env := maps.Clone(spec.Env)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, vars)
	spec.Argv, spec.Env, spec.confined = argv, env, l.sandbox != nil
	return nil
}

// CheckSandbox refuses a sandbox that does not hold: one the system will not
// apply, or that lets a write through. Nothing then runs (ENV-009).
func (l *Local) CheckSandbox(ctx context.Context) error {
	if l.sandbox == nil {
		return nil
	}
	if l.sandbox.Probe == "" {
		return errors.New("the sandbox has nowhere to test itself")
	}
	res, err := l.Exec(ctx, ExecSpec{Argv: []string{"/bin/sh", "-c", probeScript, "probe", l.sandbox.Probe}, MaxOutput: 4 << 10, probe: true})
	if err != nil {
		return err
	}
	switch res.ExitCode {
	case 0:
		return nil
	case 9:
		os.Remove(l.sandbox.Probe)
		return errors.New("the sandbox let a write through that it must refuse, so commands will not run; the session needs another environment")
	}
	return fmt.Errorf("the sandbox would not start (exit %d): %s; commands will not run; the session needs another environment.%s", res.ExitCode, res.Output, sandboxStartHint(res.Output))
}

// probeScript exits 9 when it can create the file its argument names, and 0 when
// it cannot. "true", not ":": a redirection that fails on a special built-in
// such as ":" ends a POSIX shell, dash and bash as sh alike, with its own status,
// so on Linux the probe never reached "exit 0" (found on Ubuntu, 2026-12-01).
const probeScript = `true 2>/dev/null >"$1" && exit 9; exit 0`

// sandboxStartHint says why the sandbox may not start on this system, when out,
// what it printed, is about user namespaces and the system says why (OQ-037):
// bubblewrap and pasta both need unprivileged ones.
func sandboxStartHint(out string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if o := strings.ToLower(out); !strings.Contains(o, "namespace") && !strings.Contains(o, "uid map") {
		return ""
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }
	switch {
	case read("/proc/sys/kernel/apparmor_restrict_unprivileged_userns") == "1":
		return " This system's AppArmor withholds user namespaces from programs without a profile of their own (Ubuntu 24.04 and later), and bubblewrap and pasta need them: Help, Troubleshooting says how to give them one."
	case read("/proc/sys/kernel/unprivileged_userns_clone") == "0", read("/proc/sys/user/max_user_namespaces") == "0":
		return " This system has unprivileged user namespaces turned off, and bubblewrap needs them."
	}
	return ""
}

// PrivateCache makes a folder under the app's caches that only the user reads.
func PrivateCache(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

// WriteCacheFile writes a file under the app's caches that only the user reads.
// The folder may be one confined commands write, so whatever stands at path, a
// link to one of the user's files included, is replaced and never written
// through: a new file is made beside it and renamed over it.
func WriteCacheFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
		if err != nil {
			// A folder planted at path: rename cannot replace it.
			if rerr := os.RemoveAll(path); rerr == nil {
				err = os.Rename(tmp, path)
			}
		}
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

// InstallTool writes a program the app downloaded, whole or not at all.
func InstallTool(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o700); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

// Exists reports that something is at path, a link that leads nowhere too.
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// LooksBare reports a folder that git takes for a repository without a .git, and goes by the
// settings of: a HEAD with its objects, or with a commondir that says where they are. A project
// can bring one as plain files.
func LooksBare(dir string) bool {
	return Exists(filepath.Join(dir, "HEAD")) && (Exists(filepath.Join(dir, "objects")) || Exists(filepath.Join(dir, "commondir")))
}

// IsFile reports a regular file at path.
func IsFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// RemoveCache deletes a folder made under the app's caches.
func RemoveCache(dir string) error {
	return os.RemoveAll(dir)
}

// RemoveOwned deletes dir, a folder the app made for itself, and refuses any path
// that is not inside root (the app's data folder) or is root itself.
func RemoveOwned(root, dir string) error {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	if root == "" || dir == "" || Canonical(root) == Canonical(dir) || !Within(dir, root) {
		return fmt.Errorf("environment: %s is not a folder the app made under %s", dir, root)
	}
	return os.RemoveAll(dir)
}

// SandboxCaches makes the folders a project's confined commands keep caches and
// temp files in, and returns the variables that send them there. They are used
// only inside the sandbox: a command in it could poison a cache the user's own
// builds read, which would be a way out.
func SandboxCaches(dir string) (cache, tmp string, env map[string]string, err error) {
	cache, tmp = filepath.Join(dir, "cache"), filepath.Join(dir, "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", nil, fmt.Errorf("environment: %w", err)
	}
	for _, d := range []string{cache, tmp} {
		// A command could have put a link here, to a folder it would then
		// be given to write; whatever is not a folder of its own goes.
		if fi, err := os.Lstat(d); err == nil && !fi.IsDir() {
			if err := os.Remove(d); err != nil {
				return "", "", nil, fmt.Errorf("environment: %w", err)
			}
		}
		if err := os.Mkdir(d, 0o700); err != nil && !os.IsExist(err) {
			return "", "", nil, fmt.Errorf("environment: %w", err)
		}
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			return "", "", nil, fmt.Errorf("environment: %s is not a folder", d)
		}
	}
	cache, tmp = Canonical(cache), Canonical(tmp)
	return cache, tmp, map[string]string{
		"TMPDIR":                  tmp,
		"XDG_CACHE_HOME":          cache,
		"GOCACHE":                 filepath.Join(cache, "go-build"),
		"npm_config_cache":        filepath.Join(cache, "npm"),
		"PIP_CACHE_DIR":           filepath.Join(cache, "pip"),
		"YARN_CACHE_FOLDER":       filepath.Join(cache, "yarn"),
		"HOMEBREW_CACHE":          filepath.Join(cache, "homebrew"),
		"CLANG_MODULE_CACHE_PATH": filepath.Join(cache, "clang"),
		"SWIFTPM_CACHE_DIR":       filepath.Join(cache, "swiftpm"),
	}, nil
}

// WalkStarts are the folders to look through for what patterns match under roots: for
// each pattern, the folder its matches all lie in (literalStart) where that is inside
// one of roots, or the root that folder holds; every root for a pattern that can match
// anywhere. A pattern for the project never makes a toolchain's files be looked through.
func WalkStarts(patterns, roots []string) []string {
	var starts []string
	for _, re := range patterns {
		dir := literalStart(re)
		for _, root := range roots {
			switch {
			case dir == "" || below(root, dir):
				starts = append(starts, root)
			case below(dir, root):
				starts = append(starts, dir)
			}
		}
	}
	return Outermost(starts)
}

// Outermost drops the folders inside another of folders, which is looked through
// with it.
func Outermost(folders []string) []string {
	folders = slices.Clone(folders)
	slices.Sort(folders)
	var out []string
	for _, f := range slices.Compact(folders) {
		if !slices.ContainsFunc(out, func(o string) bool { return below(f, o) }) {
			out = append(out, f)
		}
	}
	return out
}

// below reports whether p is dir or inside it, both as they are written.
func below(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// literalStart is the folder every match of re lies in: the plain text after its
// leading ^ up to the last slash in it, or "" for a pattern that can match anywhere,
// or whose start is not plain text.
func literalStart(re string) string {
	t, err := syntax.Parse(re, syntax.Perl)
	if err != nil {
		return ""
	}
	t = t.Simplify()
	if t.Op != syntax.OpConcat || len(t.Sub) == 0 || t.Sub[0].Op != syntax.OpBeginText {
		return ""
	}
	var lit strings.Builder
	for _, s := range t.Sub[1:] {
		if s.Op != syntax.OpLiteral || s.Flags&syntax.FoldCase != 0 {
			break
		}
		lit.WriteString(string(s.Rune))
	}
	text := lit.String()
	if i := strings.LastIndex(text, "/"); i > 0 {
		return text[:i]
	}
	return ""
}
