package dcmstore

import (
	"errors"
	"fmt"
	"path/filepath"
)

// Two Stores over one directory, in two processes or in one, each kept an
// index of its own and appended to one journal: each saw only the instances
// it stored, and a Rebuild or a compaction by one put the other's changes
// out of the index. Open now takes a lock on the directory, and a second
// Open fails until the first Store is closed or its process ends.

// lockFileName is the file in the store directory Open locks. It holds
// nothing; what it is for is the lock the operating system keeps on it,
// which the system releases when the process ends, so a crash leaves no
// stale lock behind.
const lockFileName = ".lock"

// ErrLocked is matched, with errors.Is, by the error Open returns for a
// directory another Store has open: a *LockedError.
var ErrLocked = errors.New("the store directory is open in another Store")

// ErrClosed is the error of a change asked of a Store after Close.
var ErrClosed = errors.New("the store is closed")

// LockedError is Open's refusal of a directory another Store holds, in this
// process or another. It matches ErrLocked.
type LockedError struct {
	// Dir is the store directory.
	Dir string
}

func (e *LockedError) Error() string {
	return fmt.Sprintf("dcmstore: %s is open in another Store (it holds %s); close it first",
		e.Dir, filepath.Join(e.Dir, lockFileName))
}

// Is reports whether target is ErrLocked.
func (e *LockedError) Is(target error) bool { return target == ErrLocked }

// errLockHeld is lockFile's answer for a file another holder has locked.
var errLockHeld = errors.New("the lock is held")

// lock takes the lock of the store directory, or fails with a *LockedError
// when another Store holds it.
func (s *Store) lock() error {
	path := filepath.Join(s.root, lockFileName)
	file, err := openLockFile(path)
	if err != nil {
		return fmt.Errorf("opening the lock file %s: %w", path, err)
	}
	if err := lockFile(file); err != nil {
		_ = file.Close()
		if errors.Is(err, errLockHeld) {
			return &LockedError{Dir: s.root}
		}
		return fmt.Errorf("locking %s: %w", path, err)
	}
	s.lockFile = file
	return nil
}

// Close releases the store directory, so another Store can open it, and
// refuses any change asked of this Store after it with ErrClosed. Reading
// what it holds still works: the index is in memory. What was stored is on
// disk and indexed already, so Close writes nothing. Calling it again does
// nothing.
func (s *Store) Close() error {
	s.ops.Lock()
	defer s.ops.Unlock()
	if s.closed.Swap(true) || s.lockFile == nil {
		return nil
	}
	// Closing the file releases the lock on every platform that has one.
	err := s.lockFile.Close()
	s.lockFile = nil
	return err
}
