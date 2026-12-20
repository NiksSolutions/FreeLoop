package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// OQ-043: on a Windows without Git Bash the app installs Git for Windows on the
// user's click: only the pinned installer is kept, it runs once, is deleted, and
// Git Bash is then there; off Windows nothing is offered.
func TestGitForWindowsInstall(t *testing.T) {
	e := openTest(t, t.TempDir())
	defer e.Close()
	defer func(on bool, has func() bool, run func(*Engine, context.Context, string) error) {
		gitOnWindows, hasGitBash, runGitInstaller = on, has, run
	}(gitOnWindows, hasGitBash, runGitInstaller)

	gitOnWindows = false
	if st := e.GitStatus(); st.State != "unneeded" {
		t.Fatalf("off Windows: %+v", st)
	}
	gitOnWindows = true
	installed, ran := false, 0
	hasGitBash = func() bool { return installed }
	var kept bool
	runGitInstaller = func(_ *Engine, _ context.Context, installer string) error {
		ran++
		kept = environment.IsFile(installer)
		installed = true
		return nil
	}

	installer := []byte("MZ a stand-in installer")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(installer) }))
	defer srv.Close()
	sum := sha256.Sum256(installer)
	build := config.GitInstallerBuild{URL: srv.URL + "/Git-9.9.9-test.exe", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(installer))}
	e.git.pin = config.GitForWindows{Version: "9.9.9", Builds: map[string]config.GitInstallerBuild{config.AssetKey(): build}}
	if st := e.GitStatus(); st.State != "missing" || st.Version != "9.9.9" || st.Size != build.Size {
		t.Fatalf("before: %+v", st)
	}

	netguard.SetLocalOnly(true)
	err := e.InstallGit()
	netguard.SetLocalOnly(false)
	if err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Fatalf("local-only: %v", err)
	}

	wrong := build
	wrong.SHA256 = strings.Repeat("0", 64)
	e.git.pin.Builds[config.AssetKey()] = wrong
	if err := e.InstallGit(); err != nil {
		t.Fatal(err)
	}
	if st := waitGit(t, e); st.State != "failed" || !strings.Contains(st.Error, "not the build Freeloop knows") || ran != 0 {
		t.Fatalf("a wrong build: %+v, ran %d", st, ran)
	}

	e.git.pin.Builds[config.AssetKey()] = build
	if err := e.InstallGit(); err != nil {
		t.Fatal(err)
	}
	if st := waitGit(t, e); st.State != "ready" || ran != 1 || !kept {
		t.Fatalf("after: %+v, ran %d, kept %v", st, ran, kept)
	}
	if environment.IsFile(e.appCache("tools", "Git-9.9.9-test.exe")) {
		t.Error("the installer was kept after it ran")
	}
}

// The installer runs silently into the user's own Programs folder, which it would
// not choose by itself when silent.
func TestGitInstallerArgv(t *testing.T) {
	t.Parallel()
	got := gitInstallerArgv(`C:\Users\a\AppData\Local\freeloop\tools\Git.exe`, `C:\Users\a\AppData\Local`)
	for _, want := range []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", `/DIR=C:\Users\a\AppData\Local\Programs\Git`} {
		if !slices.Contains(got, want) {
			t.Errorf("%q lacks %s", got, want)
		}
	}
	if got[0] != `C:\Users\a\AppData\Local\freeloop\tools\Git.exe` {
		t.Errorf("runs %s", got[0])
	}
}

func waitGit(t *testing.T, e *Engine) GitStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := e.GitStatus(); st.State != "downloading" && st.State != "installing" {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the install did not end")
	return GitStatus{}
}
