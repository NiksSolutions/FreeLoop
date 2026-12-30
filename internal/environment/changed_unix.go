//go:build unix

package environment

import (
	"os"

	"golang.org/x/sys/unix"
)

// asIs is how the file at p is. A program can set back when a file was modified, but not
// when it was last changed in any way.
func asIs(p string) stamp {
	var st unix.Stat_t
	if unix.Lstat(p, &st) != nil {
		return stamp{}
	}
	return stamp{mode: uint64(st.Mode), size: st.Size, modified: st.Mtim.Nano(), changed: st.Ctim.Nano()}
}

// mine reports a file of the user's, as those are that a box makes.
func mine(p string) bool {
	var st unix.Stat_t
	return unix.Lstat(p, &st) == nil && int(st.Uid) == os.Getuid()
}
