package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/acp"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// Node.js for the agents (HRN-022). An agent whose preset starts it with npx, node
// or npm runs on the login PATH's Node.js when that one is new enough for its
// package (HarnessPreset.Node). When there is none, or only an older one, the app
// offers its own: the official build from nodejs.org, pinned by size and checksum,
// downloaded on the user's click into the app's caches. Those agents, and the
// terminal tab an agent signs in in, then get its folder first on their PATH.
// Nothing else does: a terminal tab, a run command and the user's own shell keep
// the Node.js they had. Local-only mode refuses the download.

// NodeStatus says whether the app's own Node.js is there and how a download goes.
type NodeStatus struct {
	// State is missing, downloading, ready, failed, or unsupported where the app
	// knows no build for this system.
	State   string `json:"state"`
	Version string `json:"version"`
	// Size is the download's size in bytes, Received how much of it arrived.
	Size     int64  `json:"size"`
	Received int64  `json:"received"`
	Error    string `json:"error,omitempty"`
	// Folder is where it is unpacked.
	Folder string `json:"folder"`
}

// NodeNeed is an agent's want of a Node.js the app can download.
type NodeNeed struct {
	// Found is the login PATH's Node.js, too old for the agent; empty when there
	// is none.
	Found string `json:"found,omitempty"`
	// Needs is the oldest major version the agent runs on; 0 for any.
	Needs int `json:"needs,omitempty"`
}

type nodeDownload struct {
	pin config.NodeRuntime

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	fetching context.CancelFunc
	received int64
	failed   string
	// login is the login PATH's Node.js, asked about at most once a minute.
	login loginNode
	asked time.Time
}

// loginNode is what the login shell finds of Node.js.
type loginNode struct {
	npx bool
	// version is node --version, such as v18.19.1; empty without node.
	version string
	major   int
}

func newNodeDownload() *nodeDownload {
	ctx, cancel := context.WithCancel(context.Background())
	return &nodeDownload{pin: config.BuiltinNode(), ctx: ctx, cancel: cancel}
}

// close stops a download when the app quits.
func (n *nodeDownload) close() { n.cancel() }

func (e *Engine) nodeFolder() string {
	return e.appCache("tools", "node-"+e.node.pin.Version)
}

// nodeBin is the folder of node and npx in the app's Node.js: bin on a Mac and on
// Linux, the top folder on Windows.
func (e *Engine) nodeBin() string {
	if goruntime.GOOS == "windows" {
		return e.nodeFolder()
	}
	return filepath.Join(e.nodeFolder(), "bin")
}

// nodeReady reports the app's Node.js unpacked.
func (e *Engine) nodeReady() bool {
	return environment.IsFile(filepath.Join(e.nodeBin(), exeName(goruntime.GOOS, "node")))
}

// NodeStatus says whether the app's own Node.js is there, and how a download goes.
func (e *Engine) NodeStatus() NodeStatus {
	n := e.node
	b, known := n.pin.Builds[config.AssetKey()]
	st := NodeStatus{Version: n.pin.Version, Size: b.Size, Folder: e.nodeFolder()}
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.fetching != nil:
		st.State, st.Received = "downloading", n.received
	case !known:
		st.State = "unsupported"
	case e.nodeReady():
		st.State = "ready"
	case n.failed != "":
		st.State, st.Error = "failed", n.failed
	default:
		st.State = "missing"
	}
	return st
}

// InstallNode starts downloading the app's Node.js, in the background; NodeStatus
// tells how it goes.
func (e *Engine) InstallNode() error {
	switch e.NodeStatus().State {
	case "ready", "downloading":
		return nil
	case "unsupported":
		return fmt.Errorf("Freeloop knows no Node.js build for this system (%s); install Node.js yourself", config.AssetKey())
	}
	if netguard.LocalOnly() {
		return errors.New("local-only mode is on, so Freeloop does not download Node.js; turn it off in Settings, Network, to download it, or install Node.js yourself")
	}
	n := e.node
	ctx, cancel := context.WithCancel(n.ctx)
	n.mu.Lock()
	if n.fetching != nil {
		n.mu.Unlock()
		cancel()
		return nil
	}
	n.fetching, n.received, n.failed = cancel, 0, ""
	n.mu.Unlock()
	go e.safely("downloading Node.js", func() {
		defer cancel()
		err := e.fetchNode(ctx)
		n.mu.Lock()
		defer n.mu.Unlock()
		n.fetching = nil
		if err != nil && ctx.Err() == nil {
			n.failed = err.Error()
		}
	})
	return nil
}

func (e *Engine) fetchNode(ctx context.Context) error {
	n := e.node
	b := n.pin.Builds[config.AssetKey()]
	archive := e.appCache("tools", path.Base(b.URL))
	err := saveFrom(ctx, http.DefaultClient, b.URL, archive, b.Size, b.SHA256, "Node.js", func(got int64) {
		n.mu.Lock()
		n.received = got
		n.mu.Unlock()
	})
	if errors.Is(err, environment.ErrNotPinned) {
		return errors.New("the download of Node.js is not the build Freeloop knows, so it was not kept")
	}
	if err != nil {
		return err
	}
	defer environment.RemoveFile(archive)
	if err := environment.UnpackTree(e.nodeFolder(), archive, b.Folder); err != nil {
		return err
	}
	if !checkNodeRuns {
		return nil
	}
	return e.nodeRuns(ctx)
}

// checkNodeRuns is whether a download is run once before it counts as ready: on
// Linux, where Node.js's own builds load libatomic, which Ubuntu's desktop does not
// install (found on Ubuntu 24.04, 2026-12-01). A variable for tests.
var checkNodeRuns = goruntime.GOOS == "linux"

// nodeRuns runs the unpacked node once; one that does not run is removed, and the
// error says why and, for libatomic, what to install.
func (e *Engine) nodeRuns(ctx context.Context) error {
	env, err := e.localEnv(e.nodeFolder(), nil)
	if err != nil {
		return err
	}
	res, err := env.Exec(ctx, environment.ExecSpec{Argv: []string{filepath.Join(e.nodeBin(), "node"), "--version"}, Timeout: 30 * time.Second, MaxOutput: 4 << 10})
	if err == nil && res.ExitCode == 0 {
		return nil
	}
	why := strings.TrimSpace(res.Output)
	if err != nil {
		why = err.Error()
	}
	environment.RemoveCache(e.nodeFolder())
	msg := fmt.Sprintf("Node.js %s was downloaded but does not run on this computer: %s", e.node.pin.Version, why)
	if strings.Contains(why, "libatomic") {
		msg += ". Install the libatomic1 package (sudo apt install libatomic1 on Debian and Ubuntu; libatomic on Fedora), then download it again"
	}
	return errors.New(msg)
}

// CancelNodeInstall stops a download; what arrived is thrown away.
func (e *Engine) CancelNodeInstall() {
	e.node.mu.Lock()
	defer e.node.mu.Unlock()
	if e.node.fetching != nil {
		e.node.fetching()
	}
}

// RemoveNode deletes the app's Node.js. Agents that ran on it need another to
// start again.
func (e *Engine) RemoveNode() error {
	e.CancelNodeInstall()
	// The download's goroutine lets go of its files once cancelled.
	for i := 0; i < 50 && e.NodeStatus().State == "downloading"; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	e.node.mu.Lock()
	e.node.failed = ""
	e.node.mu.Unlock()
	return environment.RemoveCache(e.nodeFolder())
}

// usesNode reports a command that runs on Node.js.
func usesNode(cmd string) bool {
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(cmd)), ".cmd") {
	case "npx", "node", "npm":
		return true
	}
	return false
}

// loginNodeNow asks the login shell for npx and node's version, at most once a
// minute, since asking takes a moment.
func (e *Engine) loginNodeNow() loginNode {
	n := e.node
	n.mu.Lock()
	if !n.asked.IsZero() && time.Since(n.asked) < time.Minute {
		l := n.login
		n.mu.Unlock()
		return l
	}
	n.mu.Unlock()
	var l loginNode
	if env, err := e.localEnv(e.home, nil); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		res, err := env.Exec(ctx, environment.ExecSpec{Command: "command -v npx >/dev/null 2>&1 && echo npx; node --version 2>/dev/null", Timeout: 10 * time.Second})
		cancel()
		if err == nil {
			l = parseLoginNode(res.Output)
		}
	}
	n.mu.Lock()
	n.login, n.asked = l, time.Now()
	n.mu.Unlock()
	return l
}

// parseLoginNode reads loginNodeNow's answer: "npx" on a line when npx starts,
// and node's version.
func parseLoginNode(out string) loginNode {
	var l loginNode
	for _, line := range strings.Fields(out) {
		switch {
		case line == "npx":
			l.npx = true
		case strings.HasPrefix(line, "v") && l.version == "":
			major, _, _ := strings.Cut(line[1:], ".")
			if m, err := strconv.Atoi(major); err == nil {
				l.version, l.major = line, m
			}
		}
	}
	return l
}

// agentNode says what Node.js an agent of preset p runs on: pathFirst is the app's
// own Node.js folder to put first on its PATH, "" for the login PATH's. missing
// says why it cannot start, need what the app's download would fix. A preset whose
// command is not Node.js's has its command looked for instead.
func (e *Engine) agentNode(p config.HarnessPreset) (pathFirst, missing string, need *NodeNeed) {
	if !usesNode(p.Command) {
		return "", e.missingCommand(p.Command), nil
	}
	l := e.loginNodeNow()
	if l.npx && (p.Node == 0 || l.major >= p.Node) {
		return "", "", nil
	}
	// The app's own counts only where it is new enough itself.
	fits := p.Node <= e.node.pin.NodeMajor()
	if fits && e.nodeReady() {
		return e.nodeBin(), "", nil
	}
	needs := max(p.Node, 0)
	if !l.npx {
		missing = "npx is not on your login PATH"
	} else {
		missing = fmt.Sprintf("Node.js %s on your login PATH is too old for %s, which needs %d or later", cmp.Or(l.version, "of an unknown version"), p.Name, p.Node)
	}
	if _, known := e.node.pin.Builds[config.AssetKey()]; known && fits {
		need = &NodeNeed{Needs: needs}
		if l.npx {
			need.Found = l.version
		}
		return "", missing + "; Freeloop can download Node.js " + e.node.pin.Version + " for its agents, or " + nodeHint(goruntime.GOOS, needs), need
	}
	return "", missing + "; " + nodeHint(goruntime.GOOS, needs), nil
}

// agentHarness is the ACP client for preset's agent in env. On this machine an agent
// npx, node or npm starts runs from an empty folder of the app's own, not from the
// project: npx would take a .npmrc or a package in node_modules there (security
// audit, 2026-12-14). In a container the project is all there is to see anyway.
func (e *Engine) agentHarness(p config.HarnessPreset, env environment.Environment) (acp.Harness, error) {
	h := acp.Harness{Preset: p, PathFirst: e.agentPath(p, env)}
	files, err := e.agentFiles(p)
	if err != nil {
		return h, err
	}
	h.FilesDir = filepath.ToSlash(files)
	if d, ok := env.(*environment.Docker); ok {
		h.FilesDir = d.Inside(files)
	}
	if _, local := env.(*environment.Local); local && usesNode(p.Command) {
		dir, err := environment.AppDir(e.appCache("agents", "start"))
		if err != nil {
			return h, fmt.Errorf("make a folder to start %s in: %w", p.Name, err)
		}
		h.StartDir = dir
	}
	return h, nil
}

// agentFiles writes the files an agent of preset p is started with and returns their folder,
// "" for one that has none.
func (e *Engine) agentFiles(p config.HarnessPreset) (string, error) {
	folder, err := config.WriteAgentFiles(e.dataDir, p)
	if err != nil {
		return "", fmt.Errorf("write the files %s is started with: %w", p.Name, err)
	}
	return folder, nil
}

// agentPath is the folder to put first on the PATH of an agent of preset p in env:
// the app's Node.js when the agent runs on it. A container or another computer has
// its own.
func (e *Engine) agentPath(p config.HarnessPreset, env environment.Environment) string {
	if _, local := env.(*environment.Local); !local || !usesNode(p.Command) {
		return ""
	}
	first, _, _ := e.agentNode(p)
	return first
}
