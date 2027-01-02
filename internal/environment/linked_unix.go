//go:build unix

package environment

import "golang.org/x/sys/unix"

// fileNames is which file is at p and how many names it has (hard links), none for what is not a
// regular file.
func fileNames(p string) (id fileID, names int) {
	var st unix.Stat_t
	if unix.Lstat(p, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return id, 0
	}
	return fileID{uint64(st.Dev), uint64(st.Ino)}, int(st.Nlink)
}
