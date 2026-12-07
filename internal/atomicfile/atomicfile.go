// Package atomicfile replaces a file whole: what is written goes to a
// temporary file in the destination's directory, which is renamed onto the
// destination only once it is complete. A reader of the destination sees the
// file that was there or the new one, never part of one, and a write that
// fails leaves the destination as it was and removes the temporary file.
//
// It is the one implementation of that pattern in the module: filewriter's
// WriteFile, the command line's file writers and dcmstore's instances and
// index all go through it.
package atomicfile

import (
	"context"
	"os"
	"path/filepath"
)

// Mode is the permission a file replacing the one at path is given: the
// one already there keeps its own, as os.WriteFile leaves it, and a new file
// gets def.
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
	closed bool
	done   bool
}

// Create makes the temporary file for path in path's directory, named by
// pattern as os.CreateTemp names one ("*" is replaced by a random string).
// The pattern decides what a crash leaves behind: a name a directory scan
// passes over, such as one ending in ".tmp". mode is the permission the
// file is given when it is closed; the file is created readable by its
// owner alone until then.
func Create(path, pattern string, mode os.FileMode) (*File, error) {
	f, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return nil, err
	}
	return &File{File: f, path: path, mode: mode}, nil
}

// Close closes the temporary file and gives it its mode. Calling it again
// does nothing.
func (f *File) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	if err := f.File.Close(); err != nil {
		return err
	}
	return os.Chmod(f.Name(), f.mode)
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
