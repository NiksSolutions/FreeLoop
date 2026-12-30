package engine

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

// An agent's download (ENV-006, HRN-022). npx downloads an agent as it first starts it. On a
// slow connection that takes longer than a start may, and npx, stopped in the middle, leaves
// half an agent that it takes for a whole one from then on. So the agent is downloaded before
// it is started, in a time of its own.
//
// A new container has none, and each has its own. It is downloaded there into a folder aside,
// which is moved to where npx looks once it is whole.
//
// On this computer npx keeps it for all sessions, in npm's cache, where Windows makes no such
// folder aside. So one session downloads it at a time, and half an agent from before goes
// first, whoever left it there.

// downloadTime is how long one download may take; a test shortens it.
var downloadTime = 20 * time.Minute

// The parts of the shell line that has package $1 where npx looks for it, the folder $2 of
// npm's cache.
const (
	// inEmptyFolder starts npx in a new empty folder of the container: in the project it
	// would take a package from node_modules and a registry from .npmrc, so a repository
	// would choose what runs.
	inEmptyFolder = `d=$(mktemp -d) && cd "$d" || exit
`
	// npxKept succeeds when the package is there, whole, as npm writes the lockfile in it
	// last, or installed globally, as in an image made for the agent: npx takes that one.
	// npm does not print a cache whose path looks like a secret to it; that is where the
	// variable says, or the usual place. 127 says there is no npx.
	npxKept = `command -v npx >/dev/null || exit 127
c=$(npm config get cache 2>/dev/null) || c=${npm_config_cache:-$HOME/.npm}
p=$c/_npx/$2
[ -f "$p/node_modules/.package-lock.json" ] || npm ls -g --depth=0 "$1" >/dev/null 2>&1`
	// npxDownload has npx itself install the package, in a cache aside that shares the
	// downloaded files, and moves what it made. Where there can be no such cache the
	// agent's own npx is left to it. Half an agent goes aside too: nothing is deleted.
	npxDownload = `a=$(mkdir -p "$c/_cacache" "$c/_npx" && mktemp -d "$c/freeloop.XXXXXX") && ln -s ../_cacache "$a/_cacache" || exit 0
npx -y --cache="$a" --package="$1" -c true || exit
[ ! -d "$a/_npx/$2" ] || [ -f "$p/node_modules/.package-lock.json" ] || {
	[ ! -e "$p" ] || mv "$p" "$a/half"
	mv "$a/_npx/$2" "$p"
}`
)

// npxSpec is a package of the registry as npx takes one: its name, with or without a
// version.
var npxSpec = regexp.MustCompile(`^(@[a-z0-9~][a-z0-9._~-]*/)?([a-z0-9~][a-z0-9._~-]*)(@[A-Za-z0-9._+~^-]+)?$`)

// npxPackage is the package npx starts for argv; "" for another program, or for what the
// app does not download in advance.
func npxPackage(argv []string) string {
	pkg, _ := npxRun(argv)
	return pkg
}

// npxRun is npxPackage with the arguments the package's program gets.
func npxRun(argv []string) (pkg string, args []string) {
	if len(argv) == 0 || argv[0] != "npx" {
		return "", nil
	}
	for i, a := range argv[1:] {
		switch {
		case a == "-y" || a == "--yes":
		case npxSpec.MatchString(a):
			return a, argv[i+2:]
		default:
			return "", nil
		}
	}
	return "", nil
}

// npxFolder is the folder of npm's cache that npx keeps package in.
func npxFolder(pkg string) string {
	sum := sha512.Sum512([]byte(pkg))
	return hex.EncodeToString(sum[:8])
}

// downloadAgent has the agent of preset p in env before it is started there, when npx starts
// it, and says so when that takes a download.
func (e *Engine) downloadAgent(ctx context.Context, p config.HarnessPreset, env environment.Environment, say func(string)) error {
	pkg := npxPackage(append([]string{p.Command}, p.Args...))
	if pkg == "" {
		return nil
	}
	switch env := env.(type) {
	case *environment.Docker:
		// A box has its agent in its image.
		if environment.Boxed(env) {
			return nil
		}
		return downloadInto(ctx, p, pkg, env, say)
	case *environment.Local:
		return e.downloadHere(ctx, p, pkg, env, say)
	}
	return nil
}

// downloadInto is downloadAgent in container d.
func downloadInto(ctx context.Context, p config.HarnessPreset, pkg string, d *environment.Docker, say func(string)) error {
	run := func(script string, limit time.Duration) (environment.ExecResult, error) {
		return d.Exec(ctx, environment.ExecSpec{
			Argv: []string{"sh", "-lc", inEmptyFolder + script, "sh", pkg, npxFolder(pkg)}, Env: p.Env, Timeout: limit, Longest: limit,
		})
	}
	res, err := run(npxKept, time.Minute)
	switch {
	case err != nil:
		return err
	case res.ExitCode == 0:
		return nil
	case res.ExitCode == 127:
		return fmt.Errorf("%s runs on Node.js, which the image of this session's container does not have: choose one that has it for the environment, such as node:22-bookworm, and start a new session", p.Name)
	}
	say(fmt.Sprintf("Downloading %s into this session's container. That happens once in each session and can take a few minutes.", p.Name))
	res, err = run(npxKept+" || {\n"+npxDownload+"\n}", downloadTime)
	switch {
	case err != nil:
		return err
	case res.TimedOut:
		return fmt.Errorf("%s was not downloaded into the session's container in %.0f minutes; send the message again to go on with the download", p.Name, downloadTime.Minutes())
	case res.ExitCode != 0:
		return fmt.Errorf("%s could not be downloaded into the session's container: %s", p.Name, npmSays(res.Output))
	}
	return nil
}

// downloadLine is the start of a terminal's shell line in a container that downloads what
// npx starts for argv, where the user sees it, as downloadAgent does: closing the tab in
// the middle leaves no half of it either. A download that fails ends the line, and npx
// itself says that it is not there. It is "" when there is nothing to download so.
func downloadLine(argv []string) string {
	pkg := npxPackage(argv)
	if pkg == "" {
		return ""
	}
	return "set -- " + shellQuote(pkg) + " " + npxFolder(pkg) + "\n(" + npxKept + " || {\n" +
		`echo "Downloading $1 into the container, which can take a few minutes."` + "\n" + npxDownload + "\n}) || [ $? = 127 ] || exit\n"
}

// npmSays is what went wrong by npm's own account: the first of its error lines that is
// more than a code, or the last line of out without any.
func npmSays(out string) string {
	last := "npm does not say why"
	for line := range strings.Lines(out) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		last = line
		said, is := strings.CutPrefix(line, "npm error ")
		if !is {
			if said, is = strings.CutPrefix(line, "npm ERR! "); !is {
				continue
			}
		}
		switch what, _, _ := strings.Cut(said, " "); what {
		case "code", "syscall", "errno", "path", "dest", "command":
		default:
			return said
		}
	}
	return last
}

// npxHere is what is known of the packages npx keeps on this computer.
type npxHere struct {
	// at holds the folder npx keeps a package in, by package, or "" for one it has from
	// somewhere else, as one installed for the whole computer: npm is not asked again.
	at sync.Map
	// turns holds a chan struct{} of one by package, for the session that downloads it.
	turns sync.Map

	mu sync.Mutex
	// signIns counts by package the open terminals that sign an agent in with it, as each may
	// be downloading it.
	signIns map[string]int
}

const (
	// npmPlace prints where npm's cache is, and succeeds when package $1 is installed for the
	// whole computer: npx takes that one.
	npmPlace = `npm config get cache 2>/dev/null
npm ls -g --depth=0 "$1" >/dev/null 2>&1`
	// npxFetch has npx download package $1 to where it keeps it, and run nothing of it: exit
	// is a command of Windows' cmd, too.
	npxFetch = `exec npx -y --package="$1" -c exit`
)

// npmCache is where npm keeps its cache on goos unless it is told otherwise.
func npmCache(goos, home, localAppData string) string {
	switch {
	case goos != "windows":
		return filepath.Join(home, ".npm")
	case localAppData != "":
		return filepath.Join(localAppData, "npm-cache")
	}
	return filepath.Join(home, "npm-cache")
}

// npmHere runs a script about package pkg on this computer as the agent of preset p is
// started: through the login shell, on the agent's Node.js, in the app's empty folder and
// outside the sandbox.
func (e *Engine) npmHere(ctx context.Context, p config.HarnessPreset, env *environment.Local, script, pkg string, limit time.Duration) (environment.ExecResult, error) {
	start, err := e.agentStart(p)
	if err != nil {
		return environment.ExecResult{}, err
	}
	if first := e.agentPath(p, env); first != "" {
		script = environment.PathFirst(first) + "\n" + script
	}
	return env.Exec(ctx, environment.ExecSpec{
		Argv: []string{"sh", "-c", script, "sh", pkg}, LoginShell: true, Env: p.Env, Cwd: start, OutsideSandbox: true, Timeout: limit, Longest: limit,
	})
}

// npxKeeps reports whether npx has pkg on this computer, for an agent of preset p in env, and
// the folder it keeps it in, "" when that is another or npm does not say. npm is asked only
// when pkg is not in the usual place, as that takes a second or two.
func (e *Engine) npxKeeps(ctx context.Context, p config.HarnessPreset, env *environment.Local, pkg string) (folder string, kept bool) {
	in := func(cache string) string { return filepath.Join(cache, "_npx", npxFolder(pkg)) }
	folder = in(npmCache(goruntime.GOOS, e.home, os.Getenv("LOCALAPPDATA")))
	if at, seen := e.npx.at.Load(pkg); seen {
		folder = at.(string)
	}
	if folder == "" || environment.NpxWhole(folder) {
		return folder, true
	}
	res, err := e.npmHere(ctx, p, env, npmPlace, pkg, time.Minute)
	// The login shell's startup files may print something before npm does.
	lines := strings.Split(strings.TrimSpace(res.Output), "\n")
	cache := strings.TrimSpace(lines[len(lines)-1])
	switch {
	case err != nil || !filepath.IsAbs(cache):
		return "", false
	case res.ExitCode == 0:
		folder = ""
	default:
		folder = in(cache)
	}
	e.npx.at.Store(pkg, folder)
	return folder, folder == "" || environment.NpxWhole(folder)
}

// downloadHere is downloadAgent on this computer. It goes on to the start, which downloads the
// agent then, when npm does not say where that would be.
func (e *Engine) downloadHere(ctx context.Context, p config.HarnessPreset, pkg string, env *environment.Local, say func(string)) error {
	folder, kept := e.npxKeeps(ctx, p, env, pkg)
	if kept || folder == "" || ctx.Err() != nil {
		return ctx.Err()
	}
	say(fmt.Sprintf("Downloading %s to this computer. That happens once for each version of it and can take a few minutes.", p.Name))
	turn := e.npxTurn(pkg)
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if environment.NpxWhole(folder) {
		return nil
	}
	if err := e.npxMend(ctx, p, pkg, folder); err != nil {
		return err
	}
	res, err := e.npmHere(ctx, p, env, npxFetch, pkg, downloadTime)
	switch {
	case err != nil:
		return err
	case environment.NpxWhole(folder):
	case res.TimedOut:
		return fmt.Errorf("%s was not downloaded in %.0f minutes; try again to go on with the download", p.Name, downloadTime.Minutes())
	case res.ExitCode != 0:
		return fmt.Errorf("%s could not be downloaded: %s", p.Name, npmSays(res.Output))
	default:
		e.npx.at.Store(pkg, "")
	}
	return nil
}

func (e *Engine) npxTurn(pkg string) chan struct{} {
	turn, _ := e.npx.turns.LoadOrStore(pkg, make(chan struct{}, 1))
	return turn.(chan struct{})
}

// npxMend removes the half of pkg that npx left in folder when it was stopped, for whoever has
// the package's turn. An open terminal may be downloading it for a sign-in.
func (e *Engine) npxMend(ctx context.Context, p config.HarnessPreset, pkg, folder string) error {
	e.npx.mu.Lock()
	open := e.npx.signIns[pkg] > 0
	e.npx.mu.Unlock()
	if open {
		return nil
	}
	if err := environment.RemoveNpxHalf(ctx, folder); err != nil {
		return fmt.Errorf("half of %s is on this computer, from a download that was cut off, and could not be removed; delete the folder %s and try again: %w", p.Name, folder, err)
	}
	return nil
}

// npxSignIn readies a terminal in env that signs an agent of preset p in, with a program that
// npx may have to download there: the tab may have been closed in the middle of that before.
// ended is to be called when the terminal has ended.
func (e *Engine) npxSignIn(ctx context.Context, p config.HarnessPreset, env environment.Environment) (ended func(), err error) {
	here, ok := env.(*environment.Local)
	pkg := npxPackage(p.SignIn)
	if !ok || pkg == "" {
		return func() {}, nil
	}
	folder, kept := e.npxKeeps(ctx, p, here, pkg)
	turn := e.npxTurn(pkg)
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
		if !kept && folder != "" {
			if err := e.npxMend(ctx, p, pkg, folder); err != nil {
				return nil, err
			}
		}
	default: // a session is downloading it
	}
	count := func(by int) {
		e.npx.mu.Lock()
		defer e.npx.mu.Unlock()
		if e.npx.signIns == nil {
			e.npx.signIns = map[string]int{}
		}
		e.npx.signIns[pkg] += by
	}
	count(1)
	return func() { count(-1) }, nil
}
