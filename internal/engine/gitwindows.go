package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	goruntime "runtime"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// Git for Windows on the user's click (OQ-043): on a Windows without Git Bash no
// command runs, so the first-run guide and the new-session form offer to install
// it. The pinned installer is downloaded from GitHub into the app's caches, kept
// only if it is the build the app knows, run silently for the user's account
// alone, into %LocalAppData%\Programs\Git, and deleted. The app then finds Git Bash
// without a restart. Found missing on a fresh Windows 11, 2026-12-01.

// GitStatus says whether Git for Windows is there and how an install goes.
type GitStatus struct {
	// State is ready, missing, downloading, installing, failed, unsupported where
	// the app knows no installer for this system, or unneeded off Windows.
	State    string `json:"state"`
	Version  string `json:"version"`
	Size     int64  `json:"size"`
	Received int64  `json:"received"`
	Error    string `json:"error,omitempty"`
}

// gitInstall is the app's install of Git for Windows, at most one at a time.
type gitInstall struct {
	background
	pin config.GitForWindows
	// installing says the installer runs, which nothing stops; fetching stays set.
	installing bool
}

func newGitInstall() *gitInstall {
	return &gitInstall{background: newBackground(), pin: config.BuiltinGitForWindows()}
}

// gitOnWindows is whether this system runs commands through Git Bash; a variable
// for tests.
var gitOnWindows = goruntime.GOOS == "windows"

// hasGitBash reports Git Bash found; a variable for tests.
var hasGitBash = func() bool { return environment.LoginShell().Path != "bash.exe" }

// GitStatus says whether Git for Windows is there, and how an install goes.
func (e *Engine) GitStatus() GitStatus {
	g := e.git
	b, known := g.pin.Builds[config.AssetKey()]
	st := GitStatus{Version: g.pin.Version, Size: b.Size}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case !gitOnWindows:
		st.State = "unneeded"
	case g.installing:
		st.State = "installing"
	case g.fetching != nil:
		st.State, st.Received = "downloading", g.received
	case hasGitBash():
		st.State = "ready"
	case !known:
		st.State = "unsupported"
	case g.failed != "":
		st.State, st.Error = "failed", g.failed
	default:
		st.State = "missing"
	}
	return st
}

// InstallGit starts installing Git for Windows, in the background; GitStatus tells
// how it goes.
func (e *Engine) InstallGit() error {
	switch e.GitStatus().State {
	case "ready", "downloading", "installing", "unneeded":
		return nil
	case "unsupported":
		return fmt.Errorf("Freeloop knows no Git for Windows installer for this system (%s); install it from https://git-scm.com/download/win", config.AssetKey())
	}
	if netguard.LocalOnly() {
		return errors.New("local-only mode is on, so Freeloop does not download Git for Windows; turn it off in Settings, Network, to download it, or install it from https://git-scm.com/download/win")
	}
	e.git.start(e, "installing Git for Windows", e.fetchGit)
	return nil
}

func (e *Engine) fetchGit(ctx context.Context) error {
	g := e.git
	b := g.pin.Builds[config.AssetKey()]
	installer := e.appCache("tools", path.Base(b.URL))
	err := saveFrom(ctx, http.DefaultClient, b.URL, installer, b.Size, b.SHA256, "Git for Windows", g.got)
	if errors.Is(err, environment.ErrNotPinned) {
		return errors.New("the download of Git for Windows is not the build Freeloop knows, so it was not kept")
	}
	if err != nil {
		return err
	}
	defer environment.RemoveFile(installer)
	installs := func(on bool) {
		g.mu.Lock()
		g.installing = on
		g.mu.Unlock()
	}
	installs(true)
	defer installs(false)
	if err := runGitInstaller(e, ctx, installer); err != nil {
		return err
	}
	environment.LookForShellAgain()
	if !hasGitBash() {
		return errors.New("Git for Windows was installed, but Freeloop does not find its Git Bash; restart Freeloop, or install Git for Windows from https://git-scm.com/download/win")
	}
	return nil
}

// runGitInstaller runs the installer silently for this account. Without
// administrator rights it would keep Program Files, which it cannot write to (its
// own switch to a folder of the user's happens only on a page a silent install does
// not show), so the folder is given: %LocalAppData%\Programs\Git, where GitBash
// looks. A variable for tests.
var runGitInstaller = func(e *Engine, ctx context.Context, installer string) error {
	local := os.Getenv("LocalAppData")
	if local == "" {
		return errors.New("Windows names no LocalAppData folder to install Git for Windows into")
	}
	env, err := e.localEnv(filepath.Dir(installer), nil)
	if err != nil {
		return err
	}
	res, err := env.Exec(ctx, environment.ExecSpec{Argv: gitInstallerArgv(installer, local), Timeout: 10 * time.Minute, MaxOutput: 4 << 10})
	if err != nil {
		return fmt.Errorf("install Git for Windows: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("the Git for Windows installer stopped with exit code %d", res.ExitCode)
	}
	return nil
}

// gitInstallerArgv runs installer, Git for Windows' Inno Setup installer, with no
// window or question, into local's Programs\Git.
func gitInstallerArgv(installer, local string) []string {
	return []string{installer, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCANCEL", "/SP-", `/DIR=` + local + `\Programs\Git`}
}

// CancelGitInstall stops a download; what arrived is thrown away. An installer
// already running is left to finish.
func (e *Engine) CancelGitInstall() {
	e.git.mu.Lock()
	defer e.git.mu.Unlock()
	if e.git.fetching != nil && !e.git.installing {
		e.git.fetching()
	}
}
