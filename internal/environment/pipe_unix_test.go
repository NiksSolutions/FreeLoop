//go:build unix

package environment

import (
	"os"
	"syscall"
)

// pipeAt puts a named pipe in place of the file at p.
func pipeAt(p string) error {
	os.Remove(p)
	return syscall.Mkfifo(p, 0o600)
}
