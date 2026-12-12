// Package atomicfile replaces a file whole: what is written goes to a
// temporary file in the destination's directory, which is renamed onto the
// destination only once it is complete. A reader of the destination sees the
// file that was there or the new one, never part of one, and a write that
// fails leaves the destination as it was and removes the temporary file. A
// destination that is a symbolic link stays one: the file it points to is
// the one replaced, as os.WriteFile writes through a link.
//
// It is the one implementation of that pattern in the module: filewriter's
// WriteFile, the command line's file writers and dcmstore's instances and
// index all go through it.
package atomicfile

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Mode is the permission a file replacing the one at path is given: the
// one already there keeps its own, as os.WriteFile leaves it, and a new file
// gets def, less the umask (see Create).
func Mode(path string, def os.FileMode) os.FileMode {
	if info, err := os.Stat(path); err == nil {
		return info.Mode().Perm()
	}
	return def
}

// Replace replaces the file at path with what write writes, as Write does,
// for a command that writes a result file: the temporary file is named
// after path and ends in ".tmp", and the file's permission is Mode(path,
// perm). A failure leaves path as it was and no temporary file.
func Replace(path string, perm os.FileMode, write func(*os.File) error) error {
	return Write(context.Background(), path, "."+filepath.Base(path)+".*.tmp", Mode(path, perm), write)
}

// WriteFile is os.WriteFile that replaces the file whole, as Replace does.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return Replace(path, perm, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
}

// File is a temporary file beside the path it will replace. Write to its
// *os.File, then Commit it, or Close it and Rename it later, as a batch of
// files that must appear together does. Abort removes it, and does nothing
// once it is renamed, so a deferred Abort cleans up after any failure.
type File struct {
	*os.File
	path   string
	mode   os.FileMode
	exact  bool
	closed bool
	done   bool
}

// Create makes the temporary file for path in path's directory, named by
// pattern as os.CreateTemp names one ("*" is replaced by a random string).
// The pattern decides what a crash leaves behind: a name a directory scan
// passes over, such as one ending in ".tmp".
//
// mode is the permission of a new file, less the process's umask as for
// os.OpenFile, so a user who sets a umask keeps what they write as private
// as they asked; the file is made with it, so it is never more readable
// than it ends up. When a file is already at path, the file that replaces
// it is given mode exactly when it is closed, the umask not applied: a
// caller that wants the file's own permission passes Mode(path, perm).
func Create(path, pattern string, mode os.FileMode) (*File, error) {
	path = throughLinks(path)
	_, err := os.Stat(path)
	exact := err == nil
	prefix, suffix := pattern, ""
	if i := strings.LastIndex(pattern, "*"); i >= 0 {
		prefix, suffix = pattern[:i], pattern[i+1:]
	}
	for try := 0; ; try++ {
		name := filepath.Join(filepath.Dir(path), prefix+strconv.FormatUint(rand.Uint64(), 10)+suffix)
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, mode)
		if errors.Is(err, os.ErrExist) && try < 10000 {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &File{File: f, path: path, mode: mode, exact: exact}, nil
	}
}

// throughLinks is the file path names: path itself, or when path is a
// symbolic link, the file at the end of its links, which need not exist
// yet. The temporary file is made beside that file and renamed onto it, so
// the link stays and the file it points to is the one replaced, as
// os.WriteFile writes through a link. Renamed onto the link itself, the
// file took the link's place and left the file it pointed to as it was.
// filepath.EvalSymlinks is not enough: it fails for a link to a file not
// made yet, which os.WriteFile makes.
func throughLinks(path string) string {
	// The limit the kernel puts on a chain of links, so a loop ends.
	for range 40 {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return path
		}
		target, err := os.Readlink(path)
		if err != nil {
			return path
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return path
}

// Close closes the temporary file and, if it replaces a file, gives it its
// mode. Calling it again does nothing.
func (f *File) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	if err := f.File.Close(); err != nil {
		return err
	}
	if f.exact {
		return os.Chmod(f.Name(), f.mode)
	}
	return nil
}

// CommitNew is Commit for a file that must not replace one: it fails with
// an error matching os.ErrExist if anything is at the path, as opening it
// with O_EXCL would, and removes the temporary file. The file is hard
// linked into place, which fails if the path exists; on a file system with
// no hard links it is renamed after a check, which a file made in between
// escapes.
func (f *File) CommitNew() error {
	if !f.closed {
		if err := f.Sync(); err != nil {
			f.Abort()
			return err
		}
	}
	if err := f.Close(); err != nil {
		f.Abort()
		return err
	}
	err := os.Link(f.Name(), f.path)
	if err != nil && !errors.Is(err, os.ErrExist) {
		if _, statErr := os.Lstat(f.path); statErr == nil {
			err = os.ErrExist
		} else if err = os.Rename(f.Name(), f.path); err == nil {
			f.done = true
			return nil
		}
	}
	f.Abort()
	if err != nil {
		return &os.PathError{Op: "create", Path: f.path, Err: err}
	}
	return nil
}

// Rename closes the temporary file if it is open and renames it onto the
// path. On failure the temporary file is removed.
func (f *File) Rename() error {
	if err := f.Close(); err != nil {
		f.Abort()
		return err
	}
	if err := os.Rename(f.Name(), f.path); err != nil {
		f.Abort()
		return err
	}
	f.done = true
	return nil
}

// RenameOnto is Rename onto path in place of the path the file was made for,
// for a file whose name is known only once it has been written: a received
// instance is spooled before its header says where it belongs. path must be
// on the same file system as the temporary file. A file already at path is
// replaced and its mode given to the new one, as Create describes.
func (f *File) RenameOnto(path string) error {
	f.path = throughLinks(path)
	_, err := os.Stat(f.path)
	f.exact = err == nil
	return f.Rename()
}

// Commit syncs the temporary file, so that the rename never puts a file in
// place whose contents are not yet on disk, then closes and renames it. On
// failure the temporary file is removed.
func (f *File) Commit() error {
	if !f.closed {
		if err := f.Sync(); err != nil {
			f.Abort()
			return err
		}
	}
	return f.Rename()
}

// Abort closes and removes the temporary file, unless it has been renamed.
func (f *File) Abort() {
	if f.done {
		return
	}
	f.done = true
	if !f.closed {
		f.closed = true
		_ = f.File.Close()
	}
	_ = os.Remove(f.Name())
}

// SyncDir syncs the directory dir, which makes the renames into it durable:
// a file synced and renamed into place can still be lost, or found under its
// old name, after a crash until the directory holding it is synced too. It
// is for Unix; Windows cannot open a directory to sync it, and a caller there
// skips it.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	return err
}

// Write replaces the file at path with what write writes into a temporary
// file beside it, named by pattern and given mode (see Create). The file is
// synced before it is renamed, and ctx is looked at last: once ctx is done,
// the file is not renamed and ctx's error is returned. Any failure removes
// the temporary file and leaves path as it was.
func Write(ctx context.Context, path, pattern string, mode os.FileMode, write func(*os.File) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	f, err := Create(path, pattern, mode)
	if err != nil {
		return err
	}
	defer f.Abort()
	if err := write(f.File); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// The last chance to stop: once renamed, the file is written.
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.Rename()
}
