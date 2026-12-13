//go:build !windows

package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// A new file gets the permission asked for minus the process umask, as
// os.WriteFile gives it, so a user who sets a umask of 077 keeps what they
// write private. The umask is process-wide: this test does not run in
// parallel and puts it back.
func TestANewFileFollowsTheUmask(t *testing.T) {
	for _, c := range []struct {
		umask int
		want  os.FileMode
	}{{0o077, 0o600}, {0o022, 0o644}} {
		old := syscall.Umask(c.umask)
		dir := t.TempDir()
		viaWriteFile := filepath.Join(dir, "a")
		viaCreate := filepath.Join(dir, "b")
		err := WriteFile(viaWriteFile, []byte("x"), 0o644)
		if err == nil {
			var f *File
			if f, err = Create(viaCreate, ".b.*.tmp", 0o644); err == nil {
				err = f.Commit()
			}
		}
		syscall.Umask(old)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{viaWriteFile, viaCreate} {
			if got := modeOf(t, p); got != c.want {
				t.Errorf("with umask %03o, %s is %v, want %v", c.umask, filepath.Base(p), got, c.want)
			}
		}
	}
}

// A file written over keeps its own mode, whatever the umask: the user chose
// it. A mode a caller asks for with Create over an existing file is exact too.
func TestAFileWrittenOverKeepsItsMode(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	path := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(path, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, path); got != 0o640 {
		t.Errorf("the file is %v, want 0640", got)
	}
	f, err := Create(path, ".out.*.tmp", 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, path); got != 0o644 {
		t.Errorf("a file replaced through Create with 0644 is %v", got)
	}
}

// CommitNew puts the file in place only if nothing is there, as O_EXCL did.
func TestCommitNewDoesNotReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	f, err := Create(path, ".out.*.tmp", 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("first")
	if err := f.CommitNew(); err != nil {
		t.Fatal(err)
	}
	g, err := Create(path, ".out.*.tmp", 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Abort()
	_, _ = g.WriteString("second")
	if err := g.CommitNew(); !errors.Is(err, os.ErrExist) {
		t.Fatalf("CommitNew over a file: %v, want ErrExist", err)
	}
	if got := content(t, path); got != "first" {
		t.Errorf("the file holds %q", got)
	}
	if left := leftovers(t, dir, "out"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
