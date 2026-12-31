package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/netguard"
	"github.com/FinanceNik/Freeloop/internal/session"
	"github.com/FinanceNik/Freeloop/internal/store"
)

// Docker environments (ENV-005, ENV-006, ENV-007): each session of a docker
// environment runs in its own container, created when the session first
// runs from the environment's image or the project's devcontainer.json,
// with the session's folder bind-mounted at the same path. Commands, external
// agents and a worktree's scripts run inside it; files are read and written on
// the host; the app's own git commands stay on the host. What the host acts on is
// read-only in there, and looked after as in the sandbox (environment.DockerOptions.Keep).

// dockerStartTimeout covers pulling or building an image and the setup
// command on a container's first start. The first one also takes the app's own image.
const dockerStartTimeout = 20 * time.Minute

// containerName is a session's container.
func containerName(sid string) string {
	return "freeloop-" + strings.ReplaceAll(sid, "_", "-")
}

// sharedContainer counts what is in a session's container: its agent, the user's
// terminals and a worktree's scripts. It runs for as long as one of them is in it, so a
// terminal opens before the agent, to sign the agent in from (HRN-022), and stays when
// the agent stops or does not start.
type sharedContainer struct {
	mu  sync.Mutex // held while the container starts or stops
	env *environment.Docker
	in  int
	// egress is a box's way out (ENV-012), nil without one, and folders what containerFolders
	// said as it started.
	egress  atomic.Pointer[netguard.Egress]
	folders atomic.Pointer[string]
	// gone says the session is deleted: nothing gets in again.
	gone bool
}

func (e *Engine) sharedContainer(sid string) *sharedContainer {
	c, _ := e.containers.LoadOrStore(sid, &sharedContainer{})
	return c.(*sharedContainer)
}

// enterContainer gets one more into session sid's container, and returns it with what to
// call when that one is done there. start has it running: for the first one in, and for
// the session's agent whoever is there already, as the agent's start looks at the
// container's health (ENV-007) and folders (ENV-011) anew. A box that has ended starts again.
func (e *Engine) enterContainer(ctx context.Context, sid string, agent bool, start func(c *sharedContainer) (*environment.Docker, error)) (*environment.Docker, func(), error) {
	c := e.sharedContainer(sid)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone {
		return nil, nil, store.ErrNotFound
	}
	// Ended while it waited for the one before it (startCtx).
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if c.in == 0 || agent || c.env.Ended() {
		d, err := start(c)
		if err != nil {
			if c.in == 0 {
				c.stop(d)
			}
			return nil, nil, err
		}
		c.env = d
	} else if err := c.env.KeepLogin(ctx, false); err != nil {
		log.Printf("session %s: %v", sid, err)
	}
	c.in++
	return c.env, sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.gone {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := c.env.KeepLogin(ctx, false); err != nil {
				log.Printf("session %s: %v", sid, err)
			}
		}
		if c.in--; c.in == 0 && !c.gone {
			c.stop(c.env)
		}
	}), nil
}

// joinContainer gets a terminal or a script into its session's container, as
// enterContainer does.
func (e *Engine) joinContainer(ctx context.Context, ses session.Session, cfg config.Environment) (d *environment.Docker, leave func(), err error) {
	ctx, ended, err := e.startCtx(ctx, ses.ID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { err = ended(err) }()
	return e.enterContainer(ctx, ses.ID, false, func(c *sharedContainer) (*environment.Docker, error) {
		return e.sessionContainer(ctx, c, ses, cfg)
	})
}

// stop stops d, nil for one that was not made, and a box's way out.
func (c *sharedContainer) stop(d *environment.Docker) {
	if d != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		d.Stop(ctx)
	}
	c.folders.Store(nil)
	if egress := c.egress.Swap(nil); egress != nil {
		egress.Close()
	}
}

// removeContainer deletes a session's container for good, with an image built for it. A
// start of it that is going on ends first.
func (e *Engine) removeContainer(ctx context.Context, sid string) error {
	c := e.sharedContainer(sid)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gone = true
	if c.env != nil { // or its keeper would tell of its end
		c.stop(c.env)
	}
	return environment.RemoveContainer(ctx, containerName(sid))
}

// sessionPlugin writes the skill plugin of a session whose agent takes one
// (SKL-008) and returns it and its folder, both empty otherwise.
func (e *Engine) sessionPlugin(sid string, preset config.HarnessPreset, containerized bool, project session.Project, prof config.Profile) (plugin, dir string) {
	if preset.Skills != config.SkillsClaudePlugin {
		return "", ""
	}
	plugin, err := e.skillPlugin(sid, preset.ID, containerized, project, prof)
	if err != nil {
		log.Printf("engine: the skills of session %s: %v", sid, err)
		plugin = ""
	}
	return plugin, config.SessionPluginDir(e.dataDir, sid)
}

// sessionContainer starts a session's container for work outside a turn, without its
// agent. It is the container the session's runtime uses: same options and mounts, since
// a container keeps those for good. Call it through joinContainer.
func (e *Engine) sessionContainer(ctx context.Context, c *sharedContainer, ses session.Session, cfg config.Environment) (*environment.Docker, error) {
	var preset config.HarnessPreset
	if ses.HarnessID != builtin.ID {
		var err error
		if preset, err = e.runnablePreset(ses.HarnessID); err != nil {
			return nil, err
		}
	}
	vars, err := e.resolveEnv(cfg)
	if err != nil {
		return nil, err
	}
	if ses.PortBase > 0 {
		vars["FREELOOP_PORT"] = strconv.Itoa(ses.PortBase)
	}
	host, err := e.localEnv(ses.WorkRoot(), vars)
	if err != nil {
		return nil, err
	}
	// What is in the folder of its skills is left to the agent's start, which may be
	// writing it.
	pluginDir := ""
	if preset.Skills == config.SkillsClaudePlugin {
		if pluginDir, err = config.MakeSessionPluginDir(e.dataDir, ses.ID); err != nil {
			return nil, err
		}
	}
	return e.dockerEnv(ctx, c, ses, e.sessionProject(ctx, ses), cfg, vars, host, pluginDir)
}

var devcontainerFiles = []string{".devcontainer/devcontainer.json", ".devcontainer.json"}

// envEnded is the env_health of a container whose start was ended early. The window does
// not show it.
const envEnded = "ended"

// dockerEnv builds and starts the container a session of envCfg runs in,
// and records what it did and whether the environment is healthy. One that
// did not start is returned with the error. c is the session's, locked.
func (e *Engine) dockerEnv(ctx context.Context, c *sharedContainer, ses session.Session, project session.Project, envCfg config.Environment, vars map[string]string, host *environment.Local, plugin string) (*environment.Docker, error) {
	if envCfg.Boxed {
		return e.boxEnv(ctx, c, ses, envCfg, vars, host, plugin)
	}
	opts, err := e.dockerOptions(ctx, ses, project, envCfg, vars, host, plugin)
	if err != nil {
		return nil, err
	}
	e.sweepBoxes()
	opts.Keep = &environment.BoxOptions{
		Base: config.SandboxImage, Instance: e.instance(), Aside: e.boxAsideDir(ses.ID), Before: c.env,
		Say:   func(message string) { e.emit(ses.ID, event.Notice, event.NoticeData{Message: message}) },
		Ended: func(why string) { e.boxEnded(ses.ID, "container", why) },
	}
	d, err := environment.NewDocker(opts)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, 2*dockerStartTimeout)
	defer cancel()
	// A container keeps the folders it was made with while it runs. All that can be in
	// this one is the session's terminals, which end with it.
	if have, exists := environment.ContainerFolders(sctx, opts.Container); exists && have != opts.Folders {
		d.Stop(sctx)
	}
	did, err := d.Start(sctx)
	health := map[string]string{"status": "healthy", "container": opts.Container}
	if did != "" {
		health["detail"] = did
	}
	if err != nil {
		health["status"], health["detail"] = "unhealthy", err.Error()
		// Ended with its session (startCtx), it says nothing of the environment.
		if ctx.Err() != nil {
			health["status"], health["detail"] = envEnded, did
		}
		e.emit(ses.ID, event.EnvHealth, health)
		return d, fmt.Errorf("the %s environment cannot start: %w", envCfg.Name, err)
	}
	e.emit(ses.ID, event.EnvHealth, health)
	return d, nil
}

// dockerOptions are the container a session of envCfg runs in: its image, its
// mounts and what stays read-only in them.
func (e *Engine) dockerOptions(ctx context.Context, ses session.Session, project session.Project, envCfg config.Environment, vars map[string]string, host *environment.Local, plugin string) (environment.DockerOptions, error) {
	sid := ses.ID
	opts := environment.DockerOptions{
		Container: containerName(ses.ID), Root: ses.WorkRoot(), Image: envCfg.Image,
		Env: maps.Clone(vars), Setup: envCfg.Setup, Health: envCfg.Health,
		// The folders the user added hold at the next write (ENV-011).
		Guard: e.broker.Policy().GuardFolders(ses.WorkRoot(), func() []string { return e.addedFolders(sid) }),
		// What the app reads from the project and may run on the host
		// stays out of the container's reach.
		ReadOnly: []string{filepath.Join(ses.WorkRoot(), ProjectDir) + "/"},
		// A container created in local-only mode has no network.
		NoNetwork: netguard.LocalOnly(),
	}
	// What the container mounts is all its commands' to read, so none of it may hold a
	// place nothing reads.
	if err := e.mountable(ses.WorkRoot()); err != nil {
		return opts, err
	}
	if envCfg.Devcontainer {
		// A devcontainer.json is project configuration (SEC-006).
		if !project.Trusted {
			return opts, errors.New("trust the project before using its devcontainer.json")
		}
		var dc config.Devcontainer
		found := false
		for _, f := range devcontainerFiles {
			b, err := host.FS().ReadFile(f)
			if err != nil {
				continue
			}
			if dc, err = config.ParseDevcontainer(f, b); err != nil {
				return opts, err
			}
			found = true
			ro := filepath.Join(host.Root(), filepath.FromSlash(f))
			if strings.Contains(f, "/") {
				ro = filepath.Dir(ro)
			}
			opts.ReadOnly = append(opts.ReadOnly, ro)
			break
		}
		if !found {
			return opts, errors.New("the environment uses the project's devcontainer.json, and the project has none")
		}
		opts.Image = dc.Image
		if dc.Dockerfile != "" {
			opts.Image = ""
			opts.Dockerfile = filepath.Join(host.Root(), filepath.FromSlash(dc.Dockerfile))
			opts.BuildContext = filepath.Join(host.Root(), filepath.FromSlash(dc.Context))
		}
		if opts.Setup == "" {
			opts.Setup = dc.PostCreate
		}
		// The project file's variables go on the command line, never into
		// the host docker CLI's environment.
		opts.PlainEnv = dc.Env
	}
	e.gitMounts(ctx, host, &opts)
	// The folders the user added (ENV-011, issue 100), each at its own path, with
	// its .freeloop and git's config and hooks read-only as the session's are. The
	// container keeps its mounts for life, so it is made again for another list.
	folders := e.addedFolders(sid)
	for _, f := range folders {
		folder, err := e.localEnv(f, nil)
		if err != nil {
			continue // gone since it was added
		}
		if err := e.mountable(folder.Root()); err != nil {
			return opts, fmt.Errorf("an added folder cannot be in the container: %w", err)
		}
		opts.Mounts = append(opts.Mounts, folder.Root())
		opts.ReadOnly = append(opts.ReadOnly, filepath.Join(folder.Root(), ProjectDir)+"/")
		e.gitMounts(ctx, folder, &opts)
	}
	opts.Folders = e.containerFolders(ses.HarnessID, folders)
	// The folder of the session's skill plugin (SKL-008), at the same
	// path, read-only; mounted even while empty, since the container
	// outlives the agent and keeps its mounts.
	if plugin != "" {
		opts.ReadOnlyMounts = append(opts.ReadOnlyMounts, plugin)
	}
	// The files the session's agent is started with, likewise.
	if preset, err := e.preset(ses.HarnessID); err == nil {
		files, err := e.agentFiles(preset)
		if err != nil {
			return opts, err
		}
		if files != "" {
			opts.ReadOnlyMounts = append(opts.ReadOnlyMounts, files)
		}
	}
	return opts, nil
}

// containerFolders is the label a session's container carries for the folders it needs
// besides its own, those added to the session and that of its agent's files, "" for
// none: a digest, since the list is the session's to see.
func (e *Engine) containerFolders(harnessID string, added []string) string {
	folders := slices.Clone(added)
	if preset, err := e.preset(harnessID); err == nil && len(preset.Files) > 0 {
		folders = append(folders, config.AgentFilesFolder(e.dataDir, preset))
	}
	if len(folders) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(folders, "\n")))
	return hex.EncodeToString(sum[:8])
}

// gitMounts fits a container to the session's repository. A worktree's
// .git file points into the main checkout's .git, which is mounted too so
// git works inside the container. The repository's config files and hooks
// are read-only there, and what leads to them: a command in the container
// could otherwise plant a hook or a filter that the user's own git on the
// host would run. Of the parts that worktrees have of it the session writes its own.
func (e *Engine) gitMounts(ctx context.Context, host *environment.Local, opts *environment.DockerOptions) {
	common, ok := git(ctx, host, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok {
		return
	}
	common = environment.Canonical(strings.TrimSpace(common))
	own := common
	if dir, ok := git(ctx, host, "rev-parse", "--path-format=absolute", "--git-dir"); ok {
		own = environment.Canonical(strings.TrimSpace(dir))
	}
	// A planted .git must not mount another repository into the container, and is
	// read-only there whole, as the sandbox closes it: the container could otherwise
	// write the repository's own config and hooks, which outlast the planted file
	// (audit #50).
	if movedCommonDir(ctx, host) || plantedGitFile(host, own) {
		opts.ReadOnly = append(opts.ReadOnly, filepath.Join(host.Root(), ".git"))
		return
	}
	if !environment.Within(common, opts.Root) && !slices.ContainsFunc(opts.Mounts, func(m string) bool { return environment.Within(common, m) }) {
		opts.Mounts = append(opts.Mounts, common)
	}
	for _, dir := range slices.Compact([]string{common, own}) {
		for _, name := range gitActive {
			opts.ReadOnly = append(opts.ReadOnly, filepath.Join(dir, name))
		}
	}
	trees := filepath.Join(common, "worktrees")
	opts.ReadOnly = append(opts.ReadOnly, filepath.Join(common, "hooks")+"/", trees+"/")
	if filepath.Dir(own) == trees {
		opts.Mounts = append(opts.Mounts, own)
	}
	opts.Repositories = append(opts.Repositories, common, own)
	if own != common { // its .git is a file that names its part of the repository
		opts.ReadOnly = append(opts.ReadOnly, filepath.Join(host.Root(), ".git"))
	}
}
