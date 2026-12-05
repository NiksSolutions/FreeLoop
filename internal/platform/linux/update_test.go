package linux

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// mounted makes what an AppImage's runtime mounts, a folder with the program
// in it, and returns the program and the folder.
func mounted(t *testing.T, parent, name string) (exe, appDir string) {
	t.Helper()
	appDir = filepath.Join(parent, name)
	exe = filepath.Join(appDir, "usr", "bin", "freeloop")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, appDir
}

// SET-008: an AppImage is replaced by the release's, whole, and stays a program.
func TestApplyUpdate(t *testing.T) {
	dir := t.TempDir()
	appImage := filepath.Join(dir, "Freeloop-0.1.0-linux-amd64.AppImage")
	os.WriteFile(appImage, []byte("old"), 0o755)
	exe, appDir := mounted(t, t.TempDir(), ".mount_Freelo")
	file := filepath.Join(t.TempDir(), "Freeloop-0.2.0-linux-amd64.AppImage")
	os.WriteFile(file, []byte("new"), 0o600)

	relaunch, err := applyUpdate(exe, appImage, appDir, file)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(appImage); string(b) != "new" {
		t.Errorf("the AppImage holds %q", b)
	}
	// Windows, where these tests run too, has no such bit.
	if fi, _ := os.Stat(appImage); runtime.GOOS != "windows" && fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("the AppImage is not a program: %v", fi.Mode())
	}
	if len(relaunch) != 2 || relaunch[0] != appImage || relaunch[1] != "--after-update" {
		t.Errorf("relaunch = %v", relaunch)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left beside the AppImage: %v", entries)
	}

	// A download that is gone leaves the AppImage as it was.
	if _, err := applyUpdate(exe, appImage, appDir, filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file was installed")
	}
	if b, _ := os.ReadFile(appImage); string(b) != "new" {
		t.Errorf("after a failure the AppImage holds %q", b)
	}
}

func TestUpdateKind(t *testing.T) {
	exe, appDir := mounted(t, t.TempDir(), ".mount_Freelo")
	if _, err := updateKind(exe, "", ""); err == nil || !strings.Contains(err.Error(), ".deb") {
		t.Errorf("a packaged copy: %v", err)
	}
	if kind, err := updateKind(exe, filepath.Join(t.TempDir(), "Freeloop.AppImage"), appDir); err != nil || kind != "appimage" {
		t.Errorf("an AppImage: %q, %v", kind, err)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		locked := filepath.Join(t.TempDir(), "locked")
		os.MkdirAll(locked, 0o500)
		defer os.Chmod(locked, 0o700)
		if _, err := updateKind(exe, filepath.Join(locked, "Freeloop.AppImage"), appDir); err == nil {
			t.Error("an AppImage in a folder that cannot be written can be replaced")
		}
	}
}

// SET-008: APPIMAGE names this copy's file only when the program runs from
// APPDIR, the AppImage's mount. A copy from the .deb started by a program that
// is itself an AppImage inherits both variables, and they are that program's.
func TestUpdateOnlyItsOwnAppImage(t *testing.T) {
	tmp := t.TempDir()
	exe, appDir := mounted(t, tmp, ".mount_abc")
	// A mount whose name this one's begins with, and a program elsewhere.
	shorter := filepath.Join(tmp, ".mount_ab")
	os.MkdirAll(shorter, 0o700)
	installed, _ := mounted(t, t.TempDir(), "opt")

	for _, tc := range []struct {
		name        string
		exe, appDir string
		own         bool
	}{
		{"the program in the mount", exe, appDir, true},
		{"the mount with a slash after it", exe, appDir + string(filepath.Separator), true},
		{"a program outside the mount", installed, appDir, false},
		{"no APPDIR", exe, "", false},
		{"an APPDIR that is not there", exe, filepath.Join(tmp, "gone"), false},
		{"an APPDIR that is not a whole path", exe, ".mount_abc", false},
		{"a mount this one's name begins with", exe, shorter, false},
		{"the mount itself as the program", appDir, appDir, false},
		{"no program", "", appDir, false},
	} {
		dir := t.TempDir()
		theirs := filepath.Join(dir, "Other.AppImage")
		os.WriteFile(theirs, []byte("theirs"), 0o755)
		file := filepath.Join(t.TempDir(), "Freeloop-0.2.0-linux-amd64.AppImage")
		os.WriteFile(file, []byte("new"), 0o600)

		kind, err := updateKind(tc.exe, theirs, tc.appDir)
		relaunch, applyErr := applyUpdate(tc.exe, theirs, tc.appDir, file)
		b, _ := os.ReadFile(theirs)
		if tc.own {
			if err != nil || kind != "appimage" {
				t.Errorf("%s: kind %q, %v", tc.name, kind, err)
			}
			if applyErr != nil || string(b) != "new" {
				t.Errorf("%s: applied with %v, the AppImage holds %q", tc.name, applyErr, b)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), ".deb") {
			t.Errorf("%s: kind %q, %v; want the package's message", tc.name, kind, err)
		}
		if applyErr == nil || !strings.Contains(applyErr.Error(), ".deb") || relaunch != nil {
			t.Errorf("%s: applied: %v, %v", tc.name, relaunch, applyErr)
		}
		if string(b) != "theirs" {
			t.Errorf("%s: the file APPIMAGE names holds %q", tc.name, b)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Errorf("%s: left beside the file APPIMAGE names: %v", tc.name, entries)
		}
	}

	// Links are followed on both sides: a program reached through a link into
	// the mount runs from it, and one the mount only links to does not.
	if runtime.GOOS == "windows" {
		return
	}
	appImage := filepath.Join(t.TempDir(), "Freeloop.AppImage")
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(appDir, link); err != nil {
		t.Fatal(err)
	}
	if kind, err := updateKind(filepath.Join(link, "usr", "bin", "freeloop"), appImage, appDir); err != nil || kind != "appimage" {
		t.Errorf("the program through a link: %q, %v", kind, err)
	}
	if kind, err := updateKind(exe, appImage, link); err != nil || kind != "appimage" {
		t.Errorf("APPDIR through a link: %q, %v", kind, err)
	}
	out := filepath.Join(appDir, "usr", "bin", "elsewhere")
	if err := os.Symlink(installed, out); err != nil {
		t.Fatal(err)
	}
	if _, err := updateKind(out, appImage, appDir); err == nil {
		t.Error("a link out of the mount counts as a program in it")
	}
}
