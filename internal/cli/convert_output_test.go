package cli

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// convertTo runs convert and returns what it wrote at the output.
func convertTo(t *testing.T, output string, flags ...string) []byte {
	t.Helper()
	args := append([]string{fixture(t), output}, flags...)
	if err := (&ConvertCommand{}).Execute(args); err != nil {
		t.Fatalf("convert %v: %v", args, err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// gunzip reads a gzip member, failing the test when data is not one.
func gunzip(t *testing.T, data []byte) []byte {
	t.Helper()
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		t.Fatalf("not gzip: the output starts % x", data[:min(len(data), 4)])
	}
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	return plain
}

// TestConvertCompressWritesGzip: --compress writes gzip, so a .nii.gz opens
// in NIfTI tools, and a name ending in .gz is written as gzip.
func TestConvertCompressWritesGzip(t *testing.T) {
	dir := t.TempDir()
	plain := convertTo(t, filepath.Join(dir, "plain.nii"), "--format", "nifti")
	gz := gunzip(t, convertTo(t, filepath.Join(dir, "c.nii.gz"), "--format", "nifti", "--compress"))
	if !bytes.Equal(gz, plain) {
		t.Error("the gzip member does not hold the NIfTI file written without --compress")
	}
	if got := gunzip(t, convertTo(t, filepath.Join(dir, "named.nii.gz"))); !bytes.Equal(got, plain) {
		t.Error("a .nii.gz name with no flags did not write the gzipped NIfTI file")
	}
	gunzip(t, convertTo(t, filepath.Join(dir, "o.json"), "--compress"))
}

// TestConvertFormatFollowsTheExtension: with no --format the output's
// extension chooses the format; --format given wins, and an unknown
// extension is JSON, as before.
func TestConvertFormatFollowsTheExtension(t *testing.T) {
	dir := t.TempDir()
	starts := map[string][]byte{
		"o.png":  []byte("\x89PNG"),
		"o.jpg":  {0xFF, 0xD8},
		"o.jpeg": {0xFF, 0xD8},
		"o.nii":  {0x5C, 0x01, 0x00, 0x00}, // sizeof_hdr 348
		"o.xml":  []byte("<?xml"),
		"o.json": []byte("{"),
		"o.txt":  []byte("{"),
		"o.csv":  []byte("Tag"),
	}
	for name, want := range starts {
		got := convertTo(t, filepath.Join(dir, name))
		if !bytes.HasPrefix(got, want) {
			t.Errorf("%s starts %q, want %q", name, got[:min(len(got), 8)], want)
		}
	}
	if got := convertTo(t, filepath.Join(dir, "forced.png"), "--format", "json"); !bytes.HasPrefix(got, []byte("{")) {
		t.Errorf("--format json into a .png name wrote %q", got[:min(len(got), 8)])
	}
}
