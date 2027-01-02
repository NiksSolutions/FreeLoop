package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/netguard"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// The native sandbox (ENV-009, OQ-028): a local environment can confine its
// commands to the project, without Docker. What it reaches is decided here and
// enforced by Options.Confiner. The app's own git commands keep using the plain
// environment, under their own guards.

// SandboxedEnvironmentID is the sandboxed environment every install offers.
const SandboxedEnvironmentID = "sandboxed"

func sandboxedEnvironment() config.Environment {
	return config.Environment{ID: SandboxedEnvironmentID, Name: "Sandbox", Kind: "local", Sandbox: &config.Sandbox{Enabled: true}}
}

// sandboxTools are the folders under home a confined command can read: what a
// login shell and the usual toolchains need. Everything else in home is closed,
// the shell's startup files and git's own config included, since keys and tokens
// are often kept in them. What they set reaches commands through loginVars,
// without what looks like a secret.
var sandboxTools = []string{
	".gitignore_global",
	"go", ".nvm", ".cargo", ".rustup", ".pyenv", ".rbenv", ".asdf", ".volta", ".bun", ".deno", ".local/bin", ".local/share/mise",
	// macOS
	"Library/Developer", "Library/Python", "Library/pnpm",
	// Linux
	".local/share/pnpm", ".local/lib", ".sdkman", ".ghcup", ".opam", ".nix-profile",
}

// appCache is the app's folder in the user's caches, or a folder in it: where a
// sandboxed command, a downloaded optimizer and SSH's sockets go.
func (e *Engine) appCache(parts ...string) string {
	base := appCacheBase(goruntime.GOOS, environment.Canonical(e.home), e.localAppData)
	return filepath.Join(append([]string{base}, parts...)...)
}

// appCacheBase is the app's caches folder on goos for the home folder home:
// ~/Library/Caches/Freeloop on a Mac, %LOCALAPPDATA%\freeloop on Windows
// (localAppData, or AppData\Local in home when it is not set), and
// ~/.cache/freeloop elsewhere.
func appCacheBase(goos, home, localAppData string) string {
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "Caches", "Freeloop")
	case "windows":
		if localAppData == "" {
			localAppData = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(localAppData, "freeloop")
	}
	return filepath.Join(home, ".cache", "freeloop")
}

// noSandboxReason says that goos has no sandbox of its own the app can use, for one whose
// platform layer offers no Confiner (OQ-044). The sandbox is a container for every agent
// there (ENV-012).
func noSandboxReason(goos string) string {
	if goos == "windows" {
		return "Windows has no sandbox of its own that FreeLoop can use"
	}
	return "this system has no sandbox of its own that FreeLoop can use"
}

// sandboxProtected are the project's files that something outside the sandbox
// reads and acts on: the app, git, editors and other agents. A command in the
// sandbox writing one could otherwise run with the user's full rights later.
var sandboxProtected = append([]string{ProjectDir}, permission.ActedOnLater...)

// goneBy are the names of the files that something outside a sandbox goes by: those at the
// top of a project, and those in any folder of it.
func goneBy() (names struct{ Top, Deep []string }) {
	for _, name := range sandboxProtected {
		top, _, _ := strings.Cut(name, "/")
		names.Top = append(names.Top, top)
	}
	names.Deep = append([]string{".git", ProjectDir, "HEAD"}, permission.ReadFromSubfolders...)
	return names
}

// projectCache is the project's folder in the app's caches, where a sandboxed
// command can write.
func (e *Engine) projectCache(projectID string) string {
	return e.appCache("sandbox", cmp.Or(projectID, "default"))
}

// sandboxEnv returns the session's environment confined as its settings say.
func (e *Engine) sandboxEnv(ctx context.Context, ses session.Session, cfg config.Environment, vars map[string]string) (*environment.Local, func(), error) {
	if e.confiner == nil {
		// Said where the sandbox's own check would say it fails (OQ-044).
		why := noSandboxReason(goruntime.GOOS) + "; commands will not run"
		e.emit(ses.ID, event.EnvHealth, map[string]string{"status": "unhealthy", "detail": why})
		return nil, nil, errors.New(why)
	}
	root := ses.WorkRoot()
	host, err := e.localEnv(root, nil)
	if err != nil {
		return nil, nil, err
	}
	root = host.Root()
	home := environment.Canonical(e.home)
	cacheBase := e.appCache()
	cache, tmp, cacheEnv, err := environment.SandboxCaches(e.projectCache(ses.ProjectID))
	if err != nil {
		return nil, nil, err
	}
	c := environment.Confinement{
		Home: home, Write: []string{root}, Scratch: []string{cache, tmp},
		// Removed and replaced by a link, either would be the next session's
		// scratch space wherever the link led.
		NoMove:     []string{cache, tmp},
		NoAccess:   e.broker.Policy().NeverRead(),
		ReadAlways: []string{filepath.Join(environment.Canonical(e.dataDir), config.SkillsDir)},
		Network:    environment.Network(cmp.Or(cfg.Sandbox.Network, string(environment.NetworkLocalhost))),
	}
	// The sandbox still lets commands reach only this computer; the listed hosts are
	// through a proxy here, which refuses the rest (ENV-010).
	closeEgress := func() {}
	var networkEnv map[string]string
	reach := ""
	switch cfg.Sandbox.Network {
	case "none":
		reach = "nothing, not even localhost"
	case "hosts":
		c.Network, c.Certificates = environment.NetworkLocalhost, true
		egress, err := netguard.StartEgress(cfg.Sandbox.Hosts, func(r netguard.Refused) { e.tellRefused(ses.ID, r) })
		if err != nil {
			return nil, nil, err
		}
		e.remember(egress.Token())
		e.egresses.Store(ses.ID, egress)
		closeEgress = func() {
			e.egresses.CompareAndDelete(ses.ID, egress)
			egress.Close()
		}
		// bubblewrap's commands may not reach this loopback; a socket mounted in
		// does (OQ-037).
		if goruntime.GOOS == "linux" {
			dir := e.appCache("egress")
			sock := filepath.Join(dir, egress.Token()[:16]+".sock")
			err := environment.PrivateCache(dir)
			if err == nil {
				err = egress.ServeUnix(sock)
			}
			if err != nil {
				closeEgress()
				return nil, nil, err
			}
			c.ProxySocket, c.ProxyPort = sock, egress.Port()
		}
		networkEnv = environment.ProxyEnv(egress.URL())
		// Fetching means writing where a package manager keeps its downloads,
		// which the user's own builds read, so this project gets its own. Go can
		// still take what the user already has, without the network.
		networkEnv["GOMODCACHE"] = filepath.Join(cache, "go-mod")
		networkEnv["GOPROXY"] = "file://" + filepath.Join(home, "go", "pkg", "mod", "cache", "download") + ",https://proxy.golang.org"
		networkEnv["GOFLAGS"] = "-modcacherw"
		networkEnv["CARGO_HOME"] = filepath.Join(cache, "cargo")
		reach = "localhost and these hosts, through a proxy the usual tools pick up by themselves: " + strings.Join(cfg.Sandbox.Hosts, ", ")
	}
	for _, p := range sandboxTools {
		c.Read = append(c.Read, filepath.Join(home, filepath.FromSlash(p)))
	}
	// What the app downloaded for token optimizers, to run and not to change.
	c.Read = append(c.Read, e.toolsDir())
	e.sandboxFolders(ctx, cfg, host, &c)
	sid := ses.ID
	allVars, loginGitConfig := e.loginVars(ctx, host)
	// Git's own config is closed to confined commands, so they get only the user's
	// name, as a global config of its own: a variable would beat what the
	// repository says. A command can change this copy, so only confined commands
	// are pointed at it. The terminal, agents and MCP servers run unconfined and
	// keep the user's own config, or a command could write core.fsmonitor here and
	// have them run it (security review, 2026-11-13).
	cacheEnv["GIT_CONFIG_GLOBAL"] = "/dev/null"
	if loginGitConfig != "" {
		own := filepath.Join(cache, "gitconfig")
		if err := environment.WriteCacheFile(own, []byte(loginGitConfig)); err != nil {
			return nil, nil, err
		}
		cacheEnv["GIT_CONFIG_GLOBAL"] = own
	}
	maps.Copy(allVars, vars)
	added := &addedSandbox{e: e, sid: sid}
	env, err := environment.NewLocal(environment.LocalOptions{
		Root: root, Env: allVars, NoSSHAgent: !cfg.ShareSSHAgent(),
		// The folders the user added hold at the next write (ENV-011).
		Guard: e.broker.Policy().GuardFolders(root, func() []string { return e.addedFolders(sid) }),
		// No startup files: they may hold keys, so they are closed, and what they
		// set came through loginVars.
		Shell: environment.LoginShell().NoStartup,
		Sandbox: &environment.SandboxOptions{
			Confiner: e.confiner, Base: c, Env: cacheEnv, NetworkEnv: networkEnv, Reach: reach,
			Probe: filepath.Join(cacheBase, ".sandbox-probe"),
			Names: goneBy(), Aside: e.boxAsideDir(sid),
			Say: func(message string) { e.emit(sid, event.Notice, event.NoticeData{Message: message}) },
			Live: func(c *environment.Confinement) {
				// The folders the user added, from the next command on (issue 096), and linked
				// packages.
				added.apply(c)
				// A phone, or a model server, may have been set up since the last command.
				c.NoListen = e.keptPorts()
				// Of rules that cannot be read the broker asks about every command.
				e.sandboxDenies(sid, root, c)
			},
		},
	})
	if err != nil {
		closeEgress()
		return nil, nil, err
	}
	return env, closeEgress, nil
}

// sandboxFolders adds to c what a session in cfg has besides its own folder, host, and what
// stays read-only in them all, whichever kind of sandbox it is.
func (e *Engine) sandboxFolders(ctx context.Context, cfg config.Environment, host *environment.Local, c *environment.Confinement) {
	home := environment.Canonical(e.home)
	for _, p := range cfg.Sandbox.Read {
		c.Read = append(c.Read, expandHome(home, p))
	}
	e.protectFolder(ctx, host, c, false)
	// The folders the environment lets commands write besides the session's keep
	// what it keeps (issue 092).
	for _, p := range cfg.Sandbox.Write {
		dir := expandHome(home, p)
		extra, err := e.localEnv(dir, nil)
		if err != nil {
			// Not there yet: a command may make it, so what it would hold is closed
			// as it would be, its .git entirely.
			dir = environment.Canonical(dir)
			c.Write = append(c.Write, dir)
			c.Protected = append(c.Protected, filepath.Join(dir, ".git"))
			folderPatterns(dir, c, true)
			continue
		}
		c.Write = append(c.Write, extra.Root())
		e.protectFolder(ctx, extra, c, true)
	}
	// A harness of the user's runs from its folder on this computer, outside any
	// sandbox, and starts again when the folder changes: a command that could write
	// it would have its code run unconfined (audit #54).
	c.Protected = append(c.Protected, e.harnessFolders()...)
	// What is read in any folder, there too, but not in installed code (OQ-060).
	c.ProtectedNames, c.Installed = permission.ReadFromSubfolders, environment.InstalledDirs
}

// sandboxDenies adds to c what the deny rules on paths of session sid, in root, close.
func (e *Engine) sandboxDenies(sid, root string, c *environment.Confinement) error {
	rules, err := e.rules.Rules(sid)
	if err != nil {
		return err
	}
	read, write := permission.DeniedPathPatterns(rules, root)
	c.NoAccessPatterns = append(c.NoAccessPatterns, read...)
	c.ProtectedPatterns = append(c.ProtectedPatterns, write...)
	// A denied path and the folders above it keep their names, or the
	// rule would hold only until one was renamed (SEC-022, issue 101).
	c.NoMovePatterns = append(c.NoMovePatterns, permission.DeniedPathMoves(rules, root, append(append([]string{}, c.Write...), c.Scratch...))...)
	// A ** stands for any folder: the folders above what such a rule names keep
	// their names where it is found (OQ-064, issue 124).
	c.NoMoveFinds = append(c.NoMoveFinds, permission.DeniedPathFinds(rules, root)...)
	return nil
}

// tellRefused says in session sid which host its sandbox kept a program from, and that the
// user may allow it (AllowHost) where the environment has a list for it.
func (e *Engine) tellRefused(sid string, r netguard.Refused) {
	var n event.NoticeData
	switch _, err := e.hostList(context.Background(), sid); {
	case r.Private:
		n.Message = fmt.Sprintf("The sandbox kept a program from reaching %s, which leads to an address on this computer or its network. The sandbox reaches public addresses only.", r.Listed())
	case r.Hidden:
		n.Message = fmt.Sprintf("The sandbox ended a program's connection to %s, as the program hid which site it wants there: one server can have many. A browser hides it with ECH, which can be turned off in it.", r.Listed())
	default:
		n.Message = fmt.Sprintf("The sandbox kept a program from reaching %s, which is not on its list of hosts.", r.Listed())
		if err == nil && config.ValidHost(r.Listed()) {
			n.Host = r.Listed()
		}
	}
	if r.Last {
		n.Message += " There have been many by now, so FreeLoop says nothing of more until the list changes."
	}
	e.emit(sid, event.Notice, n)
}

// hostList is session sid's environment, when the user may add to its list of hosts.
func (e *Engine) hostList(ctx context.Context, sid string) (config.Environment, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return config.Environment{}, err
	}
	c, err := e.environment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	switch {
	case err != nil:
	case !c.SandboxOn() || c.Sandbox.Network == "none":
		err = fmt.Errorf("%s has no list of hosts; change what its sandbox reaches in Settings, Environments", c.Name)
	case !e.environmentApproved(c):
		err = fmt.Errorf("%s was changed in its file and waits for your approval in Settings, Environments", c.Name)
	}
	return c, err
}

// AllowHost puts host on the list of session sid's environment, as the user chose where the
// sandbox kept a program from it. That holds for every session in the environment, and at
// once for those that run.
func (e *Engine) AllowHost(ctx context.Context, sid, host string) error {
	next, err := e.hostList(ctx, sid)
	if err != nil {
		return err
	}
	if !slices.Contains(next.Sandbox.Hosts, host) {
		sandbox := *next.Sandbox
		sandbox.Network, sandbox.Hosts = "hosts", append(slices.Clone(sandbox.Hosts), host)
		next.Sandbox = &sandbox
		if err := next.Validate(); err != nil {
			return err
		}
		if err := e.writeEnvironment(next, true); err != nil {
			return err
		}
	}
	e.emit(sid, event.Notice, event.NoticeData{Message: fmt.Sprintf("You allowed %s for every session in the environment %s.", host, next.Name), Host: host, Allowed: true})
	return nil
}

// hostsChanged has the sandboxes that run reach the hosts their environments list now.
// Nothing has to start again for that.
func (e *Engine) hostsChanged() {
	environmentFor := func(sid any) (ses session.Session, cfg config.Environment, ok bool) {
		ses, err := e.store.GetSession(context.Background(), sid.(string))
		if err == nil {
			cfg, err = e.usableEnvironmentOf(ses)
		}
		return ses, cfg, err == nil
	}
	e.containers.Range(func(sid, c any) bool {
		if egress := c.(*sharedContainer).egress.Load(); egress != nil {
			if ses, cfg, ok := environmentFor(sid); ok && cfg.Boxed {
				egress.SetHosts(e.boxHosts(context.Background(), ses, cfg))
			}
		}
		return true
	})
	e.egresses.Range(func(sid, egress any) bool {
		if _, cfg, ok := environmentFor(sid); ok && cfg.SandboxOn() {
			hosts := cfg.Sandbox.Hosts
			if cfg.Sandbox.Network != "hosts" {
				hosts = nil
			}
			egress.(*netguard.Egress).SetHosts(hosts)
		}
		return true
	})
}

// addedSandbox gives a sandboxed session's commands the folders the user added to it
// (ENV-011, issue 096): each written as the session's own, keeping what protectFolder
// keeps there, as a sandbox.write folder does. What that is gets worked out again when
// the list changes, not for every command, since it asks git, as the session's own
// folder's is worked out when its environment starts.
type addedSandbox struct {
	e   *Engine
	sid string

	mu      sync.Mutex
	folders []string
	add     environment.Confinement
	// linked are the packages that other projects have too, in all folders the commands
	// write, once looked says that they were looked for.
	linked []environment.LinkedPackages
	looked bool
}

// apply adds to c what the session's added folders give, as they are now, and the linked
// packages in them and in those c has already, as they were when the sandbox was set up.
func (a *addedSandbox) apply(c *environment.Confinement) {
	folders := a.e.addedFolders(a.sid)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Equal(folders, a.folders) {
		var add environment.Confinement
		for _, f := range folders {
			host, err := a.e.localEnv(f, nil)
			if err != nil {
				continue // gone since it was added: nothing of it is written
			}
			add.Write = append(add.Write, host.Root())
			a.e.protectFolder(context.Background(), host, &add, true)
		}
		a.folders, a.add, a.looked = slices.Clone(folders), add, false
	}
	c.Write = append(c.Write, a.add.Write...)
	c.Protected = append(c.Protected, a.add.Protected...)
	c.ProtectedPatterns = append(c.ProtectedPatterns, a.add.ProtectedPatterns...)
	c.FolderPatterns = append(c.FolderPatterns, a.add.FolderPatterns...)
	c.Repositories = append(c.Repositories, a.add.Repositories...)
	c.NoMove = append(c.NoMove, a.add.NoMove...)
	c.NoMovePatterns = append(c.NoMovePatterns, a.add.NoMovePatterns...)
	// A look through all folders at every command would take too long.
	if !a.looked {
		var all bool
		a.linked, all = c.FindLinked()
		a.looked = true
		if len(a.linked) > 0 {
			a.e.tellLinked(a.sid, c.Write[0], a.linked, all)
		}
	}
	c.Linked = a.linked
}

// tellLinked says in session sid, once, which installed packages its sandbox has read-only as
// other projects have their files too, and how to have them written there. root is the
// session's folder, and all says that the look for them got everywhere.
func (e *Engine) tellLinked(sid, root string, linked []environment.LinkedPackages, all bool) {
	named := func(p string) string {
		if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
			return rel
		}
		return p
	}
	var which []string
	whole := false
	for _, l := range linked {
		switch {
		case l.Whole:
			which, whole = append(which, "all of "+named(l.In)), true
		case len(l.ReadOnly) > 2:
			which = append(which, "packages in "+named(l.In))
		default:
			for _, p := range l.ReadOnly {
				which = append(which, named(p))
			}
		}
	}
	if n := len(which); n > 5 {
		which = append(which[:4], fmt.Sprintf("%d more", n-4))
	}
	message := "Some installed packages are read-only in the sandbox: " + strings.Join(which, ", ") + ". Their files are hard links into a store that your other projects share, so a change here would be one there too. The agent can use these packages, and not update or remove them."
	if whole {
		message += " There are so many that a whole folder is read-only. Tools can still write the caches they keep in a node_modules, such as .cache and .vite."
	}
	if !all {
		message += " FreeLoop did not get through all folders, so others may not be read-only."
	}
	message += " To change that, delete the folder with the packages in a terminal outside the sandbox and install them once as copies: pnpm install --package-import-method copy, bun install --backend copyfile, or uv sync --link-mode copy. It counts from the agent's next start."
	// Each start of the agent sets the sandbox up again. A transcript that cannot be read has
	// it said twice, which is better than not at all.
	said := false
	e.store.ScanBack(context.Background(), sid, func(ev event.Event) bool {
		var n event.NoticeData
		said = ev.Type == event.Notice && json.Unmarshal(ev.Data, &n) == nil && n.Message == message
		return said
	})
	if !said {
		e.emit(sid, event.Notice, event.NoticeData{Message: message})
	}
}

// protectFolder keeps from confined commands, in a folder they may write, what
// something outside the sandbox reads and acts on: the project's settings, the files
// acted on later, git's config and hooks, and nested and bare repositories. The
// session's folder has it, and so has every folder the environment lets commands
// write besides (issue 092). For those, wide, the nested repositories' patterns
// spare the git directories of the folders with rules of their own, as a wide folder
// can hold the session's: closing its .git whole would stop its commits.
func (e *Engine) protectFolder(ctx context.Context, host *environment.Local, c *environment.Confinement, wide bool) {
	c.Protected = append(c.Protected, e.gitProtected(ctx, host, c)...)
	folderPatterns(host.Root(), c, wide)
}

// folderPatterns are protectFolder's paths and patterns for the folder root, for
// the folder its .git aside.
func folderPatterns(root string, c *environment.Confinement, wide bool) {
	quoted := regexp.QuoteMeta(filepath.ToSlash(root))
	for _, p := range sandboxProtected {
		// A name by its start, such as .huskyrc.*, is a pattern.
		if strings.Contains(p, "*") {
			c.ProtectedPatterns = append(c.ProtectedPatterns, "^"+quoted+"/"+strings.ReplaceAll(regexp.QuoteMeta(p), `\*`, "[^/]*")+"(/.*)?$")
			continue
		}
		c.Protected = append(c.Protected, filepath.Join(root, p))
	}
	// At any depth: git runs what a nested repository's config names when it
	// starts there, and a nested project's settings become active when opened.
	c.ProtectedPatterns = append(c.ProtectedPatterns, "^"+quoted+"/.+/\\."+regexp.QuoteMeta(strings.TrimPrefix(ProjectDir, "."))+"(/.*)?$")
	nested := append([]string{"^" + quoted + "/.+/\\.git(/.*)?$"}, bareRepositoryPatterns(quoted)...)
	if wide {
		c.FolderPatterns = append(c.FolderPatterns, nested...)
	} else {
		c.ProtectedPatterns = append(c.ProtectedPatterns, nested...)
	}
}

// bareRepositoryPatterns close a file named HEAD anywhere in the project except
// inside .git. A folder with HEAD, objects and refs is a repository to git, whose
// config it obeys. So a command could move .git/HEAD aside, which git itself has
// to be able to replace, build one in the project, and have the user's own git
// run what its config names, unconfined. HEAD is the rarest of the three names.
// The case varies because APFS opens head as HEAD.
func bareRepositoryPatterns(quotedRoot string) []string {
	const head = "[Hh][Ee][Aa][Dd]"
	// A first folder that is not .git. One character per bracket: the sandbox's
	// regular expressions do not read [^./] as the two characters it says.
	const first = `([^.][^/]*|\.[^g][^/]*|\.g[^i][^/]*|\.gi[^t][^/]*|\.git[^/]+|\.|\.g|\.gi)`
	return []string{"^" + quotedRoot + "/" + head + "$", "^" + quotedRoot + "/" + first + "/(.*/)?" + head + "$"}
}

// gitProtected keeps a repository's config and hooks out of reach, as gitMounts
// does for a container, and stops the folders that hold them being moved aside,
// edited and moved back. Git needs the rest of its directory to commit, which
// for a worktree is outside the project. With no repository, or one whose common
// directory is not where it belongs, .git is closed entirely: one made by a
// command would be what the app's and the user's git then trust, and a planted
// .git/commondir must not choose what the sandbox can write.
func (e *Engine) gitProtected(ctx context.Context, host *environment.Local, c *environment.Confinement) []string {
	root := host.Root()
	common, ok := git(ctx, host, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok || movedCommonDir(ctx, host) {
		return []string{filepath.Join(root, ".git")}
	}
	common = environment.Canonical(strings.TrimSpace(common))
	own, _ := git(ctx, host, "rev-parse", "--path-format=absolute", "--git-dir")
	own = environment.Canonical(strings.TrimSpace(own))
	if plantedGitFile(host, own) {
		return []string{filepath.Join(root, ".git")}
	}
	if !environment.Within(common, root) {
		c.Write = append(c.Write, common)
	}
	// Its own rules follow; a wider folder's patterns spare it.
	c.Repositories = append(c.Repositories, common, own)
	out := []string{filepath.Join(common, "modules")}
	worktrees := filepath.Join(common, "worktrees")
	c.NoMove = append(c.NoMove, common, own, worktrees)
	for _, d := range []string{common, own} {
		for _, name := range gitActive {
			out = append(out, filepath.Join(d, name))
		}
	}
	// Git runs the hooks it names, wherever that is, and reads the files its config
	// includes, which can name programs too. Both as git reads them: through includes,
	// and in a worktree's own config, which --local alone misses (security audit,
	// 2026-12-14). A relative name is the checkout's, as git takes it there.
	inRoot := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		return filepath.Clean(p)
	}
	scopes := []string{"--local"}
	if on, _ := git(ctx, host, "config", "--local", "--type=bool", "--get", "extensions.worktreeConfig"); strings.TrimSpace(on) == "true" {
		scopes = append(scopes, "--worktree")
	}
	for _, scope := range scopes {
		list, _ := git(ctx, host, "config", scope, "--includes", "--show-origin", "--list")
		for line := range strings.SplitSeq(list, "\n") {
			origin, entry, ok := strings.Cut(line, "\t")
			file, isFile := strings.CutPrefix(origin, "file:")
			if !ok || !isFile {
				continue
			}
			out = append(out, inRoot(file))
			if key, value, _ := strings.Cut(entry, "="); key == "core.hookspath" && value != "" {
				out = append(out, inRoot(value))
			}
		}
	}
	if own == common {
		// The main checkout has no business in its linked worktrees' folders.
		out = append(out, worktrees)
	} else {
		// A worktree session writes its own folder, not the others'.
		siblings := "^" + regexp.QuoteMeta(filepath.ToSlash(worktrees)) + "/[^/]+"
		c.ProtectedPatterns = append(c.ProtectedPatterns, siblings+"/("+strings.Join(gitActive, "|")+")(/.*)?$")
		c.NoMovePatterns = append(c.NoMovePatterns, siblings+"$")
	}
	// A worktree's .git is a file naming its directory.
	if own != filepath.Join(root, ".git") {
		out = append(out, filepath.Join(root, ".git"))
	}
	return out
}

// keptPorts are the ports of this computer that no sandboxed command may listen on: the
// model servers', and, once the user set up a phone, the one the app answers phones on
// (GUI-052). Tailscale passes their requests, each with the phone's key, on to that port
// whoever listens there, and the app itself does not while it is turned off for phones, in
// local-only mode, or waiting for the user's approval.
func (e *Engine) keptPorts() []int {
	ports := e.localModelPorts()
	remote := e.Config().Remote
	// A list of phones that cannot be read may have one.
	phones, err := config.LoadDevices(e.dataDir)
	if !remote.Enabled && remote.Host == "" && len(phones) == 0 && err == nil {
		return ports
	}
	if port := remote.RemotePort(); !slices.Contains(ports, port) {
		ports = append(ports, port)
	}
	return ports
}

// localModelPorts are the ports of the model servers on this computer that the user's
// providers send prompts to, which no sandboxed command may listen on.
func (e *Engine) localModelPorts() []int {
	e.mu.Lock()
	cfgs := slices.Clone(e.providers.configs)
	e.mu.Unlock()
	var ports []int
	for _, c := range cfgs {
		origin := providerAddress(c)
		u, err := url.Parse(origin)
		if err != nil || !localAddress(origin) {
			continue
		}
		port, err := strconv.Atoi(cmp.Or(u.Port(), map[string]string{"http": "80", "https": "443"}[u.Scheme]))
		if err == nil && !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	return ports
}

// gitActive are the names in a git directory that decide what git runs.
var gitActive = []string{"config", "config.worktree", "hooks", "commondir", "gitdir"}

// loginVars are what the user's shell startup files set, for commands in a
// sandbox, which cannot read those files, and the user's name for git. A login shell
// outside the sandbox reads them, with everything else the app runs that way, and what
// looks like a secret stays out: such a command needs no approval, so a
// prompt-injected printenv would otherwise hand it to the model. Git's own config is
// closed too; the git config kept holds only the user's name from it. What was read is
// kept; a read that failed, a slow shell at a cold start or one the caller gave up on,
// is logged and tried again by a later caller, at most every loginRetry, rather than
// leaving every sandboxed command without PATH until the app restarts.
func (e *Engine) loginVars(ctx context.Context, host *environment.Local) (map[string]string, string) {
	e.loginMu.Lock()
	defer e.loginMu.Unlock()
	if !e.loginRead && (e.loginFailed.IsZero() || loginRetryDue(e.loginFailed)) {
		// Shared by every session after, so not cut short by this caller's request.
		env, gitConfig, err := readLoginShell(e, context.WithoutCancel(ctx), host)
		if err != nil {
			e.loginFailed = time.Now()
			log.Printf("engine: the login shell could not be read, so sandboxed commands go without what it sets (PATH, git's user name) until a later try: %v", err)
		} else {
			e.loginEnv, e.loginGitConfig, e.loginRead = env, gitConfig, true
		}
	}
	return maps.Clone(e.loginEnv), e.loginGitConfig
}

// loginRetry is how long a failed read of the login shell waits before the next try,
// so a shell that keeps failing does not hold up every sandboxed command.
const loginRetry = 30 * time.Second

// loginRetryDue says whether the read that failed at failed may be tried again; tests
// replace it.
var loginRetryDue = func(failed time.Time) bool { return time.Since(failed) >= loginRetry }

// readLoginShell is (*Engine).readLogin; tests replace it.
var readLoginShell = (*Engine).readLogin

// readLogin runs a login shell outside the sandbox and returns the variables it sets
// that a sandboxed command may have, and the user's git name and email as config text.
func (e *Engine) readLogin(ctx context.Context, host *environment.Local) (map[string]string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	const marker = "__FREELOOP_ENV__"
	res, err := host.Exec(ctx, environment.ExecSpec{
		Command: "printf '%s\\n' " + marker + "; /usr/bin/env",
		Env:     map[string]string{"HOME": e.home},
	})
	if err != nil {
		return nil, "", err
	}
	if res.ExitCode != 0 {
		return nil, "", fmt.Errorf("it exited with %d", res.ExitCode)
	}
	_, out, ok := strings.Cut(res.Output, marker+"\n")
	if !ok {
		return nil, "", errors.New("its output did not hold the variables")
	}
	env := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		name, value, ok := strings.Cut(line, "=")
		if ok && envName.MatchString(name) && keepLoginVar(name, value) {
			env[name] = value
		}
	}
	gitConfig := ""
	for _, key := range []string{"name", "email"} {
		if v, ok := git(ctx, host, "config", "--global", "--get", "user."+key); ok && strings.TrimSpace(v) != "" {
			gitConfig += "\t" + key + " = " + strconv.Quote(strings.TrimSpace(v)) + "\n"
		}
	}
	if gitConfig != "" {
		gitConfig = "[user]\n" + gitConfig
	}
	return env, gitConfig, nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// keepLoginVar reports a variable a sandboxed command may have. The ones the
// app sets itself, the ones that change what programs load, and secrets stay out.
func keepLoginVar(name, value string) bool {
	switch name {
	case "HOME", "PWD", "OLDPWD", "SHLVL", "_", "TMPDIR", "USER", "LOGNAME", "SHELL", "SSH_AUTH_SOCK", "ZDOTDIR", "BASH_ENV", "ENV",
		"NODE_OPTIONS", "PYTHONSTARTUP", "RUBYOPT", "PERL5OPT", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_ASKPASS", "GIT_EXTERNAL_DIFF", "GIT_PAGER", "PAGER", "EDITOR", "VISUAL":
		return false
	}
	if strings.HasPrefix(name, "DYLD_") || strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "FREELOOP_") {
		return false
	}
	return !secretValue(name, value) && !secretShaped.MatchString(value) && !longToken(value)
}

// longToken reports an unbroken run of key characters, with both letters and
// digits, long enough to be a key.
func longToken(value string) bool {
	if len(value) < 32 || strings.ContainsAny(value, "/:. ") {
		return false
	}
	return strings.IndexFunc(value, unicode.IsDigit) >= 0 && strings.IndexFunc(value, unicode.IsLetter) >= 0
}

// secretShaped is a value that looks like a key whatever its variable is called:
// the prefixes of the common services, and a long run of letters and digits (see
// longToken), which a path or a setting is not.
var secretShaped = regexp.MustCompile(`^(sk|pk|rk)[-_]|^(sk_live|sk_test|xox[a-z]|ghp|gho|ghu|ghs|ghr|github_pat|glpat|hf|npm|pypi|AKIA|ASIA|AIza|ya29|dop_v1|shpat|SG)[-_.A-Za-z0-9]{10,}|^eyJ[-_A-Za-z0-9]{10,}\.`)

func expandHome(home, p string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return environment.Canonical(p)
}

// startSandbox checks the sandbox holds before anything runs in it, and says so
// in the transcript. There is no running without it (ENV-009).
func (e *Engine) startSandbox(ctx context.Context, sid, harnessID string, env *environment.Local) error {
	if err := env.CheckSandbox(ctx); err != nil {
		e.emit(sid, event.EnvHealth, map[string]string{"status": "unhealthy", "detail": err.Error()})
		return err
	}
	detail := "commands run in a sandbox, inside the project"
	if runsOwnCommands(harnessID) {
		detail = "the sandbox holds only commands FreeLoop runs; the agent runs its own outside it, with your full access"
	}
	e.emit(sid, event.EnvHealth, map[string]string{"status": "healthy", "detail": detail})
	return nil
}
