package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWriteFileWritesThroughASymbolicLink: a path that is a symbolic link
// keeps the link, and the file it points to is the one replaced, as
// os.WriteFile writes through it. Renaming onto the link put a regular file
// in its place and left the file it pointed to as it was. A link to a file
// that does not exist yet makes that file, as os.WriteFile does.
func TestWriteFileWritesThroughASymbolicLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege on Windows")
	}
	dir := t.TempDir()
	targets := filepath.Join(dir, "targets")
	if err := os.Mkdir(targets, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targets, "real.json")
	if err := os.WriteFile(target, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(filepath.Join("targets", "real.json"), link); err != nil {
		t.Fatal(err)
	}
	// A link to a link resolves to the end of the chain.
	chain := filepath.Join(dir, "chain.json")
	if err := os.Symlink("link.json", chain); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, chain} {
		if err := WriteFile(path, []byte("new "+path), 0o600); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is no longer a symbolic link: %v %v", path, info, err)
		}
		if got, _ := os.ReadFile(target); string(got) != "new "+path {
			t.Errorf("the file the link points to holds %q", got)
		}
		if info, _ := os.Stat(target); info.Mode().Perm() != 0o640 {
			t.Errorf("the file the link points to is %v, want its own 0640", info.Mode().Perm())
		}
	}

	dangling := filepath.Join(dir, "dangling.json")
	if err := os.Symlink(filepath.Join("targets", "later.json"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(dangling, []byte("made"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(dangling); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the dangling link was replaced: %v %v", info, err)
	}
	if got, _ := os.ReadFile(filepath.Join(targets, "later.json")); string(got) != "made" {
		t.Errorf("the file the dangling link names holds %q", got)
	}
	entries, _ := os.ReadDir(targets)
	if len(entries) != 2 {
		t.Errorf("the target directory holds %d entries, want 2 (no temporary file left)", len(entries))
	}
}
