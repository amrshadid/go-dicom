package jsonrep_test

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/amrshadid/go-dicom/jsonrep"
)

// A bulk data file is replaced whole, not written in place: one a crash left
// part written would otherwise be read back as the data it was named for.
func TestBulkDataFileReplacesTheFileWhole(t *testing.T) {
	dir := t.TempDir()
	bdh, err := jsonrep.NewBulkDataHandler(dir, jsonrep.StorageFile)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("file test data")
	ref, err := bdh.CreateReference(data, "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bulk_data", filepath.Base(ref.URI))

	// A new handler for the same directory, over a file that is not whole.
	if err := os.WriteFile(path, []byte("part"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Holding the old file open shows it was replaced, not written in place.
	// Windows refuses to rename over a file another handle holds open, so
	// there the check is that the file is replaced whole when nobody holds it.
	var held *os.File
	if runtime.GOOS != "windows" {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		held = f
	}
	again, err := jsonrep.NewBulkDataHandler(dir, jsonrep.StorageFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.CreateReference(data, "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	if held != nil {
		if got, _ := io.ReadAll(held); string(got) != "part" {
			t.Errorf("a reader that had the file open reads %q: it was written in place", got)
		}
	}
	if got, _ := os.ReadFile(path); string(got) != string(data) {
		t.Errorf("the file holds %q", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("%d files in the bulk data directory, want 1", len(entries))
	}
}
