package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// WriteFile gives a new file the permission asked for and a file it replaces
// keeps its own, as os.WriteFile did, and leaves no temporary file.
func TestWriteFileKeepsTheModeOfTheFileItReplaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	if err := WriteFile(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("a new file: %v %v, want 0600", info, err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 || content(t, path) != "two" {
		t.Errorf("the file is %v holding %q, want 0640 holding two", info.Mode().Perm(), content(t, path))
	}
	if left := leftovers(t, dir, "out"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// A Replace that fails part way leaves the old file and no temporary file.
func TestReplaceThatFailsLeavesTheFileAndNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := Replace(path, 0o644, func(f *os.File) error {
		_, _ = f.WriteString("part")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("error %v", err)
	}
	if got := content(t, path); got != "old" {
		t.Errorf("the file holds %q", got)
	}
	if left := leftovers(t, dir, "out"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
