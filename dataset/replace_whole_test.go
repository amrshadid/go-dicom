package dataset_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// replacedWhole runs write over a file already at path and checks the file
// was replaced and not written in place: a reader that had it open still
// reads it as it was, and no temporary file is left beside it.
func replacedWhole(t *testing.T, path string, write func() error) {
	t.Helper()
	const old = "the file as it was"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := write(); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(held); string(got) != old {
		t.Errorf("a reader that had the file open reads %q: it was written in place", got)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) == old || len(got) == 0 {
		t.Errorf("the file was not replaced: %q, %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("%d files in the directory, want the one output", len(entries))
	}
}

func TestSaveJSONReplacesItsFileWhole(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte("Doe^Jane")))
	path := filepath.Join(t.TempDir(), "out.json")
	replacedWhole(t, path, func() error { return ds.SaveJSON(path) })
}

func TestSaveAsPNGReplacesItsFileWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.png")
	replacedWhole(t, path, func() error { return ctRow().SaveAsPNG(path) })
}
