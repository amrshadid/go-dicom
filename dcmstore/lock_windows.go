//go:build windows

package dcmstore

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

// LockFileEx (kernel32), which package syscall does not wrap.
var procLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	lockfileFailImmediately = 0x1
	lockfileExclusiveLock   = 0x2
	// errorLockViolation is ERROR_LOCK_VIOLATION, a region another handle
	// has locked.
	errorLockViolation = syscall.Errno(33)
)

// openLockFile opens, or makes, the lock file. It is shared for deletion as
// well as reading and writing, so that a directory holding a Store that
// was never closed can still be removed (a test's temporary directory).
func openLockFile(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// lockFile locks the first byte of file exclusively without waiting. The
// lock belongs to the handle, so a second Open in the same process is
// refused as one in another is, and the system drops it when the handle is
// closed or the process ends.
func lockFile(file *os.File) error {
	var overlapped syscall.Overlapped
	ok, _, err := procLockFileEx.Call(file.Fd(), lockfileExclusiveLock|lockfileFailImmediately,
		0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if ok != 0 {
		return nil
	}
	if errors.Is(err, errorLockViolation) {
		return errLockHeld
	}
	return err
}
