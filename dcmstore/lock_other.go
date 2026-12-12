//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || windows)

package dcmstore

import "os"

// openLockFile opens, or makes, the lock file.
func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
}

// lockFile takes no lock: the standard library gives no file lock on this
// platform (Plan 9, WebAssembly, AIX, Solaris and illumos), so two Stores
// over one directory are not kept apart here, as before.
func lockFile(*os.File) error { return nil }
