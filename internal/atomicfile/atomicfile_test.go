package atomicfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// leftovers returns the names in dir other than keep.
func leftovers(t *testing.T, dir string, keep ...string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
next:
	for _, e := range entries {
		for _, k := range keep {
			if e.Name() == k {
				continue next
			}
		}
		out = append(out, e.Name())
	}
	return out
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeString(s string) func(*os.File) error {
	return func(f *os.File) error {
		_, err := f.WriteString(s)
		return err
	}
}

func TestWriteReplacesTheFileWithTheModeGiven(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(context.Background(), path, ".out.*.tmp", 0o600, writeString("new")); err != nil {
		t.Fatal(err)
	}
	if got := content(t, path); got != "new" {
		t.Errorf("the file holds %q", got)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("the file is %v, want 0600", got)
		}
	}
	if left := leftovers(t, dir, "out"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestWriteThatFailsLeavesTheFileAsItWas(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := Write(context.Background(), path, ".out.*.tmp", 0o644, func(f *os.File) error {
		_, _ = f.WriteString("half")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the write's", err)
	}
	if got := content(t, path); got != "old" {
		t.Errorf("the file holds %q", got)
	}
	if left := leftovers(t, dir, "out"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestWriteCanceledBeforeTheRenameWritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	ctx, cancel := context.WithCancel(context.Background())
	err := Write(ctx, path, ".out.*.tmp", 0o644, func(f *os.File) error {
		cancel()
		_, err := f.WriteString("complete")
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if left := leftovers(t, dir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestABatchAppearsOnlyWhenRenamed(t *testing.T) {
	dir := t.TempDir()
	var files []*File
	for _, name := range []string{"a", "b"} {
		f, err := Create(filepath.Join(dir, name), "."+name+".*.partial", 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(name); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); !os.IsNotExist(err) {
		t.Fatalf("a is in place before it is renamed: %v", err)
	}
	for _, f := range files {
		if err := f.Rename(); err != nil {
			t.Fatal(err)
		}
		f.Abort() // does nothing once renamed
	}
	if got := content(t, filepath.Join(dir, "b")); got != "b" {
		t.Errorf("b holds %q", got)
	}
	if left := leftovers(t, dir, "a", "b"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestAbortRemovesTheTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	f, err := Create(filepath.Join(dir, "out"), ".out.*.tmp", 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Abort()
	f.Abort()
	if left := leftovers(t, dir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestARenameThatFailsRemovesTheTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	// A directory with something in it cannot be replaced by a file.
	target := filepath.Join(dir, "out")
	if err := os.MkdirAll(filepath.Join(target, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := Create(target, ".out.*.tmp", 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Commit(); err == nil {
		t.Fatal("renamed a file over a directory")
	}
	if left := leftovers(t, dir, "out"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestRenameOntoPutsTheFileWhereItIsToldLate: a file made for one name is
// renamed onto another, in a directory below, and nothing is left beside the
// name it was made for.
func TestRenameOntoPutsTheFileWhereItIsToldLate(t *testing.T) {
	dir := t.TempDir()
	f, err := Create(filepath.Join(dir, "spool"), ".spool.*.tmp", 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("late"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "a", "out")
	if err := f.RenameOnto(target); err != nil {
		t.Fatal(err)
	}
	f.Abort()
	if got := content(t, target); got != "late" {
		t.Errorf("the file holds %q", got)
	}
	if left := leftovers(t, dir, "a"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
