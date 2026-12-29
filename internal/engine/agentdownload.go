package engine

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
)

// An agent's download into its session's container (ENV-006, HRN-022). npx downloads an
// agent as it first starts it, and a new container has none. On a slow connection that
// takes longer than a start may, and npx, stopped in the middle, leaves half an agent
// that it takes for a whole one from then on. So the agent is downloaded before it is
// started, in a time of its own and into a folder aside, which is moved to where npx
// looks once it is whole.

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
var npxSpec = regexp.MustCompile(`^(@[a-z0-9~][a-z0-9._~-]*/)?[a-z0-9~][a-z0-9._~-]*(@[A-Za-z0-9._+~^-]+)?$`)

// npxPackage is the package npx starts for argv; "" for another program, or for what the
// app does not download in advance.
func npxPackage(argv []string) string {
	if len(argv) == 0 || argv[0] != "npx" {
		return ""
	}
	for _, a := range argv[1:] {
		switch {
		case a == "-y" || a == "--yes":
		case npxSpec.MatchString(a):
			return a
		default:
			return ""
		}
	}
	return ""
}

// npxFolder is the folder of npm's cache that npx keeps package in.
func npxFolder(pkg string) string {
	sum := sha512.Sum512([]byte(pkg))
	return hex.EncodeToString(sum[:8])
}

// downloadAgent has the agent of preset p in container d before it is started there, when
// npx starts it, and says so in the session when that takes a download.
func (e *Engine) downloadAgent(ctx context.Context, sid string, p config.HarnessPreset, d *environment.Docker) error {
	pkg := npxPackage(append([]string{p.Command}, p.Args...))
	if pkg == "" {
		return nil
	}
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
	e.emit(sid, event.Notice, event.NoticeData{Message: fmt.Sprintf("Downloading %s into this session's container. That happens once in each session and can take a few minutes.", p.Name)})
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
	last := ""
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
