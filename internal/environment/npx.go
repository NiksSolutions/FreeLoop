package environment

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// What npx keeps on this computer (HRN-022). npx installs a package as it first runs it, into a
// folder of npm's cache that it runs it from ever after. Stopped in the middle it leaves half of
// one there and takes that for the whole: it looks for the package, not for what that needs.

// npmLock is what newer versions of npm hold in the folder while they are at it. They touch it
// each second, and one that was stopped leaves it behind, for the next to wait a minute for.
const npmLock = "concurrency.lock"

// npmLockDead is how long nobody has touched a lock whose npm was stopped; a test shortens it.
var npmLockDead = 5 * time.Second

// NpxWhole reports that npx has a package in folder with all it needs: npm writes this file last.
func NpxWhole(folder string) bool {
	return IsFile(filepath.Join(folder, "node_modules", ".package-lock.json"))
}

// RemoveNpxHalf deletes folder, one of npx's, when it holds half a package, so that npx installs
// it anew, from what npm has downloaded by then. It leaves a whole one, and one that another npx
// is installing now.
func RemoveNpxHalf(ctx context.Context, folder string) error {
	if filepath.Base(filepath.Dir(folder)) != "_npx" {
		return fmt.Errorf("environment: %s is not a folder of npx's", folder)
	}
	// A lock touched a moment ago is that of an npx at work, or of one stopped just now.
	for began := time.Now(); ; {
		if _, err := os.Lstat(folder); errors.Is(err, os.ErrNotExist) || NpxWhole(folder) {
			return nil
		}
		lock, err := os.Stat(filepath.Join(folder, npmLock))
		if err != nil || time.Since(lock.ModTime()) > npmLockDead {
			break
		}
		if time.Since(began) > npmLockDead+npmLockDead/2 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(npmLockDead / 10):
		}
	}
	// Windows deletes no file that a program has open, and one that was stopped may still.
	var err error
	for range 20 {
		if err = os.RemoveAll(folder); err == nil {
			return nil
		}
		time.Sleep(npmLockDead / 20)
	}
	return fmt.Errorf("environment: %w", err)
}
