//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// The permission each command gives what it writes, which writing through
// internal/atomicfile kept: a picture, a DICOMDIR and a new DICOM file are
// readable by all (0644); a file written over keeps its own.

func wantMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s is %v, want %v", filepath.Base(path), got, want)
	}
}

func TestPicturesAreWrittenReadableByAll(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeTwoFrameImage(t, in)
	if err := runConvert(in, filepath.Join(dir, "one.png"), "--format", "png"); err != nil {
		t.Fatal(err)
	}
	wantMode(t, filepath.Join(dir, "one.png"), 0o644)
	if err := runConvert(in, filepath.Join(dir, "cine.png"), "--format", "png", "--frame", "all"); err != nil {
		t.Fatal(err)
	}
	wantMode(t, filepath.Join(dir, "cine-0001.png"), 0o644)
	wantMode(t, filepath.Join(dir, "cine-0002.png"), 0o644)
}

func TestDICOMDIRIsWrittenReadableByAll(t *testing.T) {
	dir := t.TempDir()
	writeInstances(t, dir, map[string]string{"CT000001": "1.2.826.0.1.3680043.10.511.9.300"})
	if _, _, err := runDICOMDIR(t, dir); err != nil {
		t.Fatal(err)
	}
	wantMode(t, filepath.Join(dir, "DICOMDIR"), 0o644)
	// Replaced, it is 0644 again whatever the one it replaces was.
	if err := os.Chmod(filepath.Join(dir, "DICOMDIR"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runDICOMDIR(t, "--force", dir); err != nil {
		t.Fatal(err)
	}
	wantMode(t, filepath.Join(dir, "DICOMDIR"), 0o644)
}

func TestARewrittenDICOMFileKeepsItsMode(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeTwoFrameImage(t, in)

	// A new output is readable by all.
	out := filepath.Join(dir, "new", "out.dcm")
	if err := runModify("-set", "(0010,0010)=Roe^Jane", in, out); err != nil {
		t.Fatal(err)
	}
	wantMode(t, out, 0o644)

	// An output written over keeps its mode.
	if err := os.Chmod(out, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runModify("-set", "(0010,0010)=Poe^Jim", in, out); err != nil {
		t.Fatal(err)
	}
	wantMode(t, out, 0o600)

	// And so does a file changed in place.
	if err := os.Chmod(in, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := runModify("-in-place", "-set", "(0010,0010)=Roe^Jane", in); err != nil {
		t.Fatal(err)
	}
	wantMode(t, in, 0o640)

	// The de-identified copy, as before.
	anon := filepath.Join(dir, "anon.dcm")
	if err := runAnonymize("-allow-burned-in", in, anon); err != nil {
		t.Fatal(err)
	}
	wantMode(t, anon, 0o644)

	// None of them left a temporary file behind.
	for _, d := range []string{dir, filepath.Join(dir, "new")} {
		entries, err := os.ReadDir(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if filepath.Ext(e.Name()) == ".tmp" {
				t.Errorf("%s was left in %s", e.Name(), d)
			}
		}
	}
}
