//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package dcmstore

import (
	"errors"
	"os"
	"syscall"
)

// openLockFile opens, or makes, the lock file.
func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
}

// lockFile takes an exclusive flock(2) on file without waiting. The lock
// belongs to the open file, so a second Open in the same process, which
// opens the file again, is refused as one in another process is; and the
// system drops it when the file is closed or the process ends.
func lockFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLockHeld
	}
	return err
}
