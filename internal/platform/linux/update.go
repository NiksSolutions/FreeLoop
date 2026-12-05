package linux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Updating the app in place on Linux (SET-008). An AppImage is one file, so a
// copy run as one is replaced by the release's: the engine has already
// checked that file against the release's signed list (SEC-021). A copy
// installed from the .deb belongs to the package manager and to root; it is
// not replaced, and says where the new package is.
//
// APPIMAGE alone does not say that: a variable is inherited. A copy from the
// .deb, or one built from source, started by a program that is itself an
// AppImage (a terminal, an editor, a launcher) has that program's APPIMAGE,
// and replacing the file it names would put Freeloop over the other program.
// So the variable counts only when this program runs from APPDIR, the folder
// the AppImage's runtime mounted and started it from.
//
// This file has no build constraint, unlike the rest of the package, so that
// its tests run on every system; it uses nothing of Linux but the APPIMAGE
// and APPDIR variables.

// UpdateKind says this copy updates from the AppImage, or why it cannot.
func UpdateKind() (string, error) {
	return updateKind(self(), os.Getenv("APPIMAGE"), os.Getenv("APPDIR"))
}

// self is the running program, or "" when the system does not say.
func self() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

// updateKind decides for the program at exe with the APPIMAGE and APPDIR it
// was started with.
func updateKind(exe, appImage, appDir string) (string, error) {
	// The AppImage runtime sets APPIMAGE to the file it was started from and
	// APPDIR to where it mounted it.
	if appImage == "" || !runsFrom(exe, appDir) {
		return "", errors.New("this copy was installed as a package, which only the package manager replaces; download the new .deb from the release's page")
	}
	probe, err := os.CreateTemp(filepath.Dir(appImage), ".freeloop-update-")
	if err != nil {
		return "", fmt.Errorf("the folder the AppImage is in (%s) cannot be written by you; download the release from its page", filepath.Dir(appImage))
	}
	probe.Close()
	return "appimage", os.Remove(probe.Name())
}

// ApplyUpdate replaces the AppImage this copy runs from with file and returns
// the command that starts it. run and scratch are not needed here.
func ApplyUpdate(_ context.Context, file, _, _ string, _ func(context.Context, []string) (string, error)) ([]string, error) {
	return applyUpdate(self(), os.Getenv("APPIMAGE"), os.Getenv("APPDIR"), file)
}

func applyUpdate(exe, appImage, appDir, file string) ([]string, error) {
	// Asked again here, before anything is written: a file APPIMAGE names that
	// is not this copy's is not touched.
	if _, err := updateKind(exe, appImage, appDir); err != nil {
		return nil, err
	}
	// Beside the old one, so the rename that puts it in place stays on one
	// file system and the AppImage is at every moment whole: the old or the new.
	next := filepath.Join(filepath.Dir(appImage), "."+filepath.Base(appImage)+".update")
	if err := copyFile(file, next, 0o755); err != nil {
		os.Remove(next)
		return nil, err
	}
	// The running copy keeps the old file open; its name now holds the new one.
	if err := os.Rename(next, appImage); err != nil {
		os.Remove(next)
		return nil, fmt.Errorf("put the new AppImage in place: %w", err)
	}
	return []string{appImage, "--after-update"}, nil
}

// runsFrom reports whether the program at exe is inside appDir, links followed
// on both sides. A path that is not whole, or that is not there, is inside
// nothing; and /tmp/.mount_abc is not inside /tmp/.mount_ab.
func runsFrom(exe, appDir string) bool {
	if !filepath.IsAbs(exe) || !filepath.IsAbs(appDir) {
		return false
	}
	exe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return false
	}
	appDir, err = filepath.EvalSymlinks(appDir)
	if err != nil {
		return false
	}
	// EvalSymlinks cleans, so appDir ends in a separator only as a root.
	return strings.HasPrefix(exe, strings.TrimSuffix(appDir, string(filepath.Separator))+string(filepath.Separator))
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// FinishUpdate has nothing to remove: the old AppImage went with the rename.
func FinishUpdate() {}
