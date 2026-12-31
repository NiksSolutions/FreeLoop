package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/netguard"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// The sandbox of an agent that runs its commands itself (ENV-012). The system's own sandbox
// (ENV-009) holds the commands FreeLoop runs, and such an agent runs its own. So for a session
// in a sandboxed environment FreeLoop makes a container with the session's folders in it and
// nothing else of this computer, a box (environment.BoxOptions), and starts the agent in there.
// On a system without a sandbox of its own every agent gets one. What a box reaches is decided
// here, by the same settings and rules as sandboxEnv.

// boxed is environment c as a session of harnessID's goes by it: a container where its sandbox
// is a box. outside is Session.Outside.
func (e *Engine) boxed(c config.Environment, harnessID string, outside bool) config.Environment {
	local := c.Kind == "" || c.Kind == string(environment.KindLocal)
	if c.SandboxOn() && local && !outside && (runsOwnCommands(harnessID) || e.confiner == nil) {
		c.Kind, c.Boxed = string(environment.KindDocker), true
	}
	return c
}

// environmentOf is the environment session ses goes by, and usableEnvironmentOf that when its
// settings may apply.
func (e *Engine) environmentOf(ses session.Session) (config.Environment, error) {
	c, err := e.environment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	return e.boxed(c, ses.HarnessID, ses.Outside), err
}

func (e *Engine) usableEnvironmentOf(ses session.Session) (config.Environment, error) {
	c, err := e.usableEnvironment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	return e.boxed(c, ses.HarnessID, ses.Outside), err
}

// settleOutside leaves what earlier builds began as it was. An agent that began its
// conversation outside the sandbox has it there, in its own files. An AFK run goes on there
// with all of its sessions, since nobody is at one to sign its agent in (WFL-005).
func (e *Engine) settleOutside(ctx context.Context) error {
	e.mu.Lock()
	var sandboxed []string
	for _, c := range e.envs {
		if c.SandboxOn() {
			sandboxed = append(sandboxed, c.ID)
		}
	}
	e.mu.Unlock()
	e.afkMu.Lock()
	defer e.afkMu.Unlock()
	all, err := config.LoadAFKRuns(e.dataDir)
	if err != nil {
		log.Printf("engine: AFK runs from before the sandbox had containers: %v", err)
	}
	var unsaid []*config.AFKRun
	var begun []string
	for i := range all.Runs {
		if r := &all.Runs[i]; r.Outside == nil && slices.Contains(sandboxed, r.EnvironmentID) {
			unsaid, begun = append(unsaid, r), append(begun, sessionsOf(*r)...)
		}
	}
	if err := e.store.SettleOutside(ctx, sandboxed, builtin.ID, begun); err != nil || len(unsaid) == 0 {
		return err
	}
	for _, r := range unsaid {
		r.Outside = e.ranOutside(ctx, *r)
	}
	// Not saved, it is settled again at the next start.
	if err := e.saveRuns(all); err != nil {
		log.Printf("engine: AFK runs from before the sandbox had containers: %v", err)
	}
	return nil
}

// ranOutside are the harnesses whose agents stay outside the sandbox in run r, recorded by a
// build that did not say. Once a session of the run is outside, all do. Else it is as in a run
// started now: none in an environment the user chose for the project, elsewhere those that have
// not worked in the sandbox there.
func (e *Engine) ranOutside(ctx context.Context, r config.AFKRun) []string {
	out := []string{}
	var worked map[string]bool
	if !slices.ContainsFunc(sessionsOf(r), func(sid string) bool {
		ses, err := e.store.GetSession(ctx, sid)
		return err == nil && ses.Outside
	}) {
		if project, err := e.store.GetProject(ctx, r.ProjectID); err == nil {
			if own, err := e.environment(e.projectEnvironment(project)); err == nil && own.SandboxOn() {
				return out
			}
		}
		worked = e.workedInBox(ctx, r.ProjectID)
	}
	env, _ := e.environment(r.EnvironmentID)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range append([]config.HarnessPreset{{ID: builtin.ID}}, e.presets...) {
		if e.boxed(env, p.ID, false).Boxed && !worked[p.ID] {
			out = append(out, p.ID)
		}
	}
	slices.Sort(out)
	return out
}

// sessionsOf are the sessions run r made.
func sessionsOf(r config.AFKRun) []string {
	out := []string{r.Anchor}
	for _, s := range r.Steps {
		out = append(out, stepSessions(s)...)
	}
	return slices.DeleteFunc(out, func(sid string) bool { return sid == "" })
}

// instance tells what this data folder has with Docker from what another has.
func (e *Engine) instance() string {
	sum := sha256.Sum256([]byte(environment.Canonical(e.dataDir)))
	return hex.EncodeToString(sum[:6])
}

// boxEnv starts the box of session ses, or takes up the one that runs, and records it. c is the
// session's, locked.
func (e *Engine) boxEnv(ctx context.Context, c *sharedContainer, ses session.Session, cfg config.Environment, vars map[string]string, host *environment.Local, plugin string) (_ *environment.Docker, err error) {
	defer func() {
		if err != nil && ctx.Err() == nil {
			e.emit(ses.ID, event.EnvHealth, map[string]string{"status": "unhealthy", "detail": err.Error()})
		}
	}()
	say := func(message string) { e.emit(ses.ID, event.Notice, event.NoticeData{Message: message}) }
	if err := environment.StartDocker(ctx, say); err != nil {
		return nil, fmt.Errorf("the sandbox is a container here, and needs Docker: %w", err)
	}
	e.sweepBoxes()
	var preset config.HarnessPreset
	if ses.HarnessID != builtin.ID {
		if preset, err = e.preset(ses.HarnessID); err != nil {
			return nil, err
		}
	}
	confinement, missing, err := e.boxConfinement(ctx, ses, cfg, host, preset, plugin)
	if err != nil {
		return nil, err
	}
	hosts := e.boxHosts(ctx, ses, cfg)
	if egress := c.egress.Load(); egress != nil {
		egress.SetHosts(hosts)
	} else {
		c.egress.Store(netguard.NewEgress(hosts, func(r netguard.Refused) {
			if preset.Sandbox == nil || !netguard.HostAllowed(preset.Sandbox.Quiet, r.Host, 443) {
				e.tellRefused(ses.ID, r)
			}
		}))
	}
	egress := c.egress.Load()
	pkg, _ := npxRun(append([]string{preset.Command}, preset.Args...))
	image, _ := boxImage(cfg, host)
	_, gitConfig := e.loginVars(ctx, host)
	box := &environment.BoxOptions{
		Base: config.SandboxImage, Image: image, Package: pkg, Relay: netguard.RelayScript, Serve: egress.ServeRelay,
		Pass: func() (string, func()) {
			user, end := egress.Pass()
			way, _ := url.Parse(environment.BoxProxy)
			way.User = user
			return way.String(), end
		},
		Reach:       "nothing",
		Confinement: confinement, Make: missing, GitConfig: gitConfig,
		Instance: e.instance(), Cache: e.appCache("box"), Aside: e.boxAsideDir(ses.ID), Before: c.env,
		Say: say, Ended: func(why string) { e.boxEnded(ses.ID, "sandbox", why) },
	}
	if len(hosts) > 0 {
		box.Reach = "these hosts, through a proxy the usual tools pick up by themselves: " + strings.Join(hosts, ", ")
	}
	// Something may have made a file of the kind while no box ran, too: the watch tells of it.
	box.Names = goneBy()
	env := maps.Clone(vars)
	if zone := environment.TimeZone(); zone != "" {
		env["TZ"] = zone
	}
	if preset.Sandbox != nil {
		if len(preset.Sandbox.SignIn) > 0 {
			box.Login, box.LoginFiles = e.loginVolume(preset), preset.Sandbox.Login
		}
		maps.Copy(env, preset.Sandbox.Env)
	}
	maps.Copy(env, environment.ProxyEnv(environment.BoxProxy))
	d, err := environment.NewDocker(environment.DockerOptions{
		Container: containerName(ses.ID), Root: ses.WorkRoot(), Env: env, NoNetwork: netguard.LocalOnly(), Box: box,
		Guard: e.broker.Policy().GuardFolders(ses.WorkRoot(), func() []string { return e.addedFolders(ses.ID) }),
	})
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, 2*dockerStartTimeout)
	defer cancel()
	did, err := d.Start(sctx)
	if err == nil && ses.HarnessID != builtin.ID && pkg == "" {
		err = boxHas(sctx, d, preset)
	}
	if err != nil {
		return d, fmt.Errorf("the sandbox cannot start: %w", err)
	}
	folders := e.containerFolders(ses.HarnessID, e.addedFolders(ses.ID))
	c.folders.Store(&folders)
	health := map[string]string{"status": "healthy", "container": containerName(ses.ID)}
	if did != "" {
		health["detail"] = did
	}
	e.emit(ses.ID, event.EnvHealth, health)
	return d, nil
}

// boxImage is the image to make a box in cfg from for the project in host, "" for the app's
// own, and which tools it was chosen for when the environment names none.
func boxImage(cfg config.Environment, host *environment.Local) (image, tools string) {
	if cfg.Sandbox.Image != "" {
		return cfg.Sandbox.Image, ""
	}
	entries, _ := host.FS().ReadDir(".")
	files := make([]string, len(entries))
	for i, f := range entries {
		files[i] = f.Name
	}
	chosen, _ := config.ImageFor(files)
	return chosen.Image, chosen.Tools
}

// SandboxInfo is what a session gets that starts in a sandboxed environment, for the form
// that starts one (ENV-012).
type SandboxInfo struct {
	// Container says the sandbox is a container with the agent in it, and not the system's
	// own, which holds the commands of the app's own agent.
	Container bool `json:"container"`
	// Missing says why such a session cannot start here, "" when it can, and StartsDocker
	// that Docker does not run and the app starts it.
	Missing      string `json:"missing"`
	StartsDocker bool   `json:"startsDocker"`
	// Image is what the container is made from, "" for the app's own, and Tools what the
	// project needs it for, when the environment names none.
	Image string `json:"image"`
	Tools string `json:"tools"`
	// First says that the container's image is still to be made, which takes minutes, and
	// SignIn that the user will sign the agent in there, once for all its containers.
	First  bool `json:"first"`
	SignIn bool `json:"signIn"`
}

// SandboxFor says what a session of harnessID's gets in environment envID and the project at
// root, "" for none chosen yet.
func (e *Engine) SandboxFor(ctx context.Context, envID, harnessID, root string) (SandboxInfo, error) {
	c, err := e.environment(cmp.Or(envID, DefaultEnvironmentID))
	if err != nil {
		return SandboxInfo{}, err
	}
	harnessID = cmp.Or(harnessID, builtin.ID)
	if c = e.boxed(c, harnessID, false); !c.Boxed {
		return SandboxInfo{}, nil
	}
	out := SandboxInfo{Container: true, Image: c.Sandbox.Image}
	if host, err := e.localEnv(root, nil); err == nil && root != "" {
		out.Image, out.Tools = boxImage(c, host)
	}
	pkg := ""
	if harnessID != builtin.ID {
		p, err := e.preset(harnessID)
		if err != nil {
			return SandboxInfo{}, err
		}
		if pkg, _ = npxRun(append([]string{p.Command}, p.Args...)); pkg == "" && c.Sandbox.Image == "" {
			out.Missing = notInBox(p)
			return out, nil
		}
		out.SignIn = p.Sandbox != nil && len(p.Sandbox.SignIn) > 0 && !slices.Contains(environment.Logins(ctx, e.instance()), boxAgent(p))
	}
	installed, running, starts := environment.DockerState(ctx)
	switch {
	case !installed:
		_, err := environment.FindDocker()
		out.Missing = err.Error()
	case !running && !starts:
		out.Missing = "Docker is not running, and FreeLoop does not know how to start yours; start it yourself"
	default:
		out.StartsDocker = !running
		out.First = !environment.BoxMade(ctx, pkg, out.Image)
	}
	return out, nil
}

// notInBox says that the app cannot put preset p's agent in a box, since npm does not have it.
func notInBox(p config.HarnessPreset) string {
	return fmt.Sprintf("FreeLoop installs agents in the sandbox that npm has, and %s is a program of its own: name an image that has it in the environment's settings, or choose another environment", p.Name)
}

// boxHas refuses an agent that FreeLoop cannot put in the box, one npm does not install, and
// that the user's image does not have either.
func boxHas(ctx context.Context, d *environment.Docker, p config.HarnessPreset) error {
	res, err := d.Exec(ctx, environment.ExecSpec{Argv: []string{"sh", "-c", `command -v "$1" >/dev/null`, "sh", p.Command}})
	if err == nil && res.ExitCode != 0 {
		err = errors.New(notInBox(p))
	}
	return err
}

// boxConfinement is what the box of session ses has of this computer, and the folders to make
// first where they are missing, since what is not there cannot be kept read-only.
func (e *Engine) boxConfinement(ctx context.Context, ses session.Session, cfg config.Environment, host *environment.Local, preset config.HarnessPreset, plugin string) (environment.Confinement, []string, error) {
	c := environment.Confinement{Write: []string{host.Root()}, NoAccess: e.broker.Policy().NeverRead()}
	e.sandboxFolders(ctx, cfg, host, &c)
	(&addedSandbox{e: e, sid: ses.ID}).apply(&c)
	folders := []string{}
	for _, dir := range c.Write {
		if !slices.Contains(c.Repositories, dir) {
			folders = append(folders, filepath.Join(dir, ProjectDir))
		}
	}
	for _, own := range slices.Clone(c.Repositories) {
		switch trees := filepath.Dir(own); {
		case environment.IsDir(filepath.Join(own, "objects")):
			folders = append(folders, filepath.Join(own, "hooks"), filepath.Join(own, "modules"), filepath.Join(own, "worktrees"))
		case filepath.Base(trees) == "worktrees" && slices.Contains(c.Repositories, filepath.Dir(trees)):
			// A worktree writes its own part of the repository, not the others'.
			c.Protected, c.Write = append(c.Protected, trees), append(c.Write, own)
		}
	}
	// What is FreeLoop's own, for the agent to read in its closed data folder.
	if plugin != "" {
		c.ReadAlways = append(c.ReadAlways, plugin)
	}
	if ses.HarnessID == builtin.ID {
		c.ReadAlways = append(c.ReadAlways, filepath.Join(environment.Canonical(e.dataDir), config.SkillsDir))
	} else if files, err := e.agentFiles(preset); err != nil {
		return c, nil, err
	} else if files != "" {
		c.ReadAlways = append(c.ReadAlways, files)
	}
	// Commands in here need no approval, so a deny rule on a path has to hold for them.
	if err := e.sandboxDenies(ses.ID, host.Root(), &c); err != nil {
		return c, nil, fmt.Errorf("your rules cannot be read, so the sandbox would not know what to close: %w", err)
	}
	return c, folders, nil
}

// boxHosts are the hosts the box of session ses reaches: those its agent needs, the ones the
// environment lists, and the MCP servers of the user's that the agent connects to itself.
func (e *Engine) boxHosts(ctx context.Context, ses session.Session, cfg config.Environment) []string {
	var hosts []string
	if cfg.Sandbox.Network == "hosts" {
		hosts = append(hosts, cfg.Sandbox.Hosts...)
	}
	if preset, err := e.preset(ses.HarnessID); err == nil {
		if preset.Sandbox != nil {
			hosts = append(hosts, preset.Sandbox.Hosts...)
		}
		if prof, err := e.profileFor(e.sessionProject(ctx, ses), ses.ProfileID); err == nil {
			for _, s := range e.openServers(ses.ID, prof) {
				if u, err := url.Parse(s.URL); err == nil && u.Hostname() != "" {
					hosts = append(hosts, u.Host)
				}
			}
		}
	}
	slices.Sort(hosts)
	return slices.Compact(hosts)
}

// boxAgent names preset p's agent for the volume that keeps its login for all of its boxes,
// so that the user signs it in once. Only the agent reads that (HRN-008).
func boxAgent(p config.HarnessPreset) string {
	agent := p.ID
	if pkg, _ := npxRun(append([]string{p.Command}, p.Args...)); pkg != "" {
		agent = npxSpec.ReplaceAllString(pkg, "$1$2")
	}
	return strings.Trim(slugChars.ReplaceAllString(strings.ToLower(agent), "-"), "-")
}

func (e *Engine) loginVolume(p config.HarnessPreset) string {
	return environment.LoginVolume(boxAgent(p), e.instance())
}

// SandboxLogin is an agent whose login the sandbox keeps for all of its sessions.
type SandboxLogin struct {
	Agent string `json:"agent"`
	// Name is what the user knows it by.
	Name string `json:"name"`
}

// SandboxLogins are the agents with a place for their login in the sandbox. While Docker does
// not run it finds none.
func (e *Engine) SandboxLogins(ctx context.Context) []SandboxLogin {
	names := map[string]string{}
	e.mu.Lock()
	for _, p := range slices.Backward(e.presets) {
		names[boxAgent(p)] = p.Name
	}
	e.mu.Unlock()
	out := []SandboxLogin{}
	for _, agent := range environment.Logins(ctx, e.instance()) {
		out = append(out, SandboxLogin{Agent: agent, Name: cmp.Or(names[agent], agent)})
	}
	return out
}

// ForgetSandboxLogin signs an agent out of the sandbox, in every session. One that runs may
// go on with what it has read until it starts again.
func (e *Engine) ForgetSandboxLogin(ctx context.Context, agent string) error {
	if !slices.Contains(environment.Logins(ctx, e.instance()), agent) {
		return fmt.Errorf("the sandbox keeps no login for %s", agent)
	}
	return environment.ForgetLogin(ctx, agent, e.instance())
}

// boxAsideDir is where what a session's box made and may not have is put. It goes with the
// session.
func (e *Engine) boxAsideDir(sid string) string { return e.appCache("sandbox-aside", sid) }

// boxEnded says why the box of session sid, or its container of the user's, ended by itself, and
// has the next message start it. An agent in it ended with it, which a turn of it finds by itself
// (run). The built-in one goes on, and its commands have nowhere to run.
func (e *Engine) boxEnded(sid, what, why string) {
	e.emit(sid, event.EnvHealth, map[string]string{"status": "unhealthy", "detail": "the " + what + " was stopped: " + why + ". Your next message starts it again."})
	if r := e.live(sid); r != nil {
		e.goSafely("a "+what+" that ended", func() {
			if r.harnessID != builtin.ID {
				e.stopIfIdle(sid)
				return
			}
			e.stopTurn(sid, "The turn was stopped with its "+what+".")
			e.restartWhenIdle(sid, "since its "+what+" was stopped")
		})
	}
}

// sweepBoxes removes, once while the app runs, what is left of the boxes of sessions that are
// gone. It looks for that before the first box starts, so that nothing of a new one is among it.
func (e *Engine) sweepBoxes() {
	e.swept.Do(func() {
		remove := environment.SweepBoxes(e.scheduleCtx, e.instance(), func(container string) bool {
			sid := strings.Replace(strings.TrimPrefix(container, containerName("")), "-", "_", 1)
			_, err := e.store.GetSession(context.Background(), sid)
			return !errors.Is(err, store.ErrNotFound)
		})
		e.goSafely("clearing up sandboxes", remove)
	})
}
