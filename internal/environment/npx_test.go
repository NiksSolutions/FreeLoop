package environment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// HRN-022: half a package goes, a whole one stays, and so does one that npm is installing.
func TestRemoveNpxHalf(t *testing.T) {
	was := npmLockDead
	npmLockDead = 400 * time.Millisecond
	t.Cleanup(func() { npmLockDead = was })
	ctx := context.Background()
	half := func(t *testing.T, files ...string) string {
		folder := filepath.Join(t.TempDir(), "_npx", "ed5c6b5433faabf7")
		os.MkdirAll(filepath.Join(folder, "node_modules", "agent"), 0o755)
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(folder, filepath.FromSlash(f)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return folder
	}
	lock := func(t *testing.T, folder string, age time.Duration) {
		at := filepath.Join(folder, npmLock)
		os.Mkdir(at, 0o755)
		if err := os.Chtimes(at, time.Now().Add(-age), time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		files []string
		lock  func(*testing.T, string)
		stays bool
	}{
		"half":                      {files: []string{"node_modules/agent/cli.js"}},
		"whole":                     {files: []string{"node_modules/.package-lock.json"}, stays: true},
		"half, its lock left":       {lock: func(t *testing.T, f string) { lock(t, f, time.Hour) }},
		"half, npm stopped now":     {lock: func(t *testing.T, f string) { lock(t, f, 0) }},
		"whole, its lock left":      {files: []string{"node_modules/.package-lock.json"}, lock: func(t *testing.T, f string) { lock(t, f, time.Hour) }, stays: true},
		"another npm is installing": {stays: true, lock: func(t *testing.T, f string) { touching(t, f, func() { lock(t, f, 0) }) }},
	} {
		t.Run(name, func(t *testing.T) {
			folder := half(t, c.files...)
			if c.lock != nil {
				c.lock(t, folder)
			}
			if err := RemoveNpxHalf(ctx, folder); err != nil {
				t.Fatal(err)
			}
			if IsDir(folder) != c.stays {
				t.Errorf("the folder is there: %v", !c.stays)
			}
			if !IsDir(filepath.Dir(folder)) {
				t.Error("the packages beside it are gone")
			}
		})
	}
	if err := RemoveNpxHalf(ctx, filepath.Join(t.TempDir(), "_npx", "none")); err != nil {
		t.Errorf("nothing there: %v", err)
	}
	other := t.TempDir()
	if err := RemoveNpxHalf(ctx, other); err == nil || !IsDir(other) {
		t.Errorf("a folder that is not npx's: %v", err)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	folder := half(t)
	lock(t, folder, 0)
	if err := RemoveNpxHalf(stopped, folder); !errors.Is(err, context.Canceled) || !IsDir(folder) {
		t.Errorf("stopped while it waits: %v", err)
	}
}

// touching has touch run again and again, as npm touches its lock, until the test ends.
func touching(t *testing.T, folder string, touch func()) {
	touch()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(npmLockDead / 10):
				now := time.Now()
				os.Chtimes(filepath.Join(folder, npmLock), now, now)
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
}
