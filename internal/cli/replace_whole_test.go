//go:build !windows

package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A command that writes a result file replaces it whole: the file it
// replaces is not truncated or rewritten, so a reader that has it open sees
// it as it was, an interrupted write leaves it, and no temporary file is
// left beside it. The mode is what the command gave before: a file written
// over keeps its own, and a new one has the command's.

// replacedWhole runs run, which writes the file at path (made first, with
// the mode 0640), and checks it was replaced and not written in place. Names
// in extra are the other files the directory may hold.
func replacedWhole(t *testing.T, path string, run func() error, extra ...string) {
	t.Helper()
	const old = "the file as it was"
	if err := os.WriteFile(path, []byte(old), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	if err := run(); err != nil {
		t.Fatal(err)
	}

	if got, _ := io.ReadAll(held); string(got) != old {
		t.Errorf("a reader that had the file open reads %q: it was written in place", got)
	}
	now, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(now, []byte(old)) || len(now) == 0 {
		t.Errorf("the file was not replaced: it holds %q", now)
	}
	wantMode(t, path, 0o640)

	allowed := map[string]bool{filepath.Base(path): true}
	for _, name := range extra {
		allowed[name] = true
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !allowed[e.Name()] {
			t.Errorf("%s was left beside the output", e.Name())
		}
	}
}

func TestCodifyReplacesItsOutputWhole(t *testing.T) {
	out := filepath.Join(t.TempDir(), "code.go")
	replacedWhole(t, out, func() error {
		return (&CodifyCommand{}).Execute([]string{"-output", out, fixture(t)})
	})
}

func TestConvertReplacesItsOutputWhole(t *testing.T) {
	for _, format := range []string{"json", "csv", "nifti", "dicom-json", "dicom-xml"} {
		t.Run(format, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out."+format)
			replacedWhole(t, out, func() error {
				return runConvert(fixture(t), out, "--format", format)
			})
		})
	}
}

func TestTagDocReplacesItsOutputWhole(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tags.txt")
	replacedWhole(t, out, func() error {
		return NewTagDocCommand().Execute([]string{"-output", out, "-limit", "5"})
	})
}

func TestAnonymizeReplacesItsUIDMapWhole(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.dcm"), filepath.Join(dir, "out.dcm")
	writePatientInstance(t, in, "1.2.826.0.1.3680043.10.511.9.1")
	mapFile := filepath.Join(dir, "uids.json")
	replacedWhole(t, mapFile, func() error {
		return runAnonymize("-uid-map", mapFile, in, out)
	}, "in.dcm", "out.dcm")
}

// A new UID map is readable by its owner alone, a new Codify, convert,
// tag-doc and retrieved file by all, as each was written before.
func TestNewResultFilesHaveTheirModes(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writePatientInstance(t, in, "1.2.826.0.1.3680043.10.511.9.1")
	uids := filepath.Join(dir, "uids.json")
	if err := runAnonymize("-uid-map", uids, in, filepath.Join(dir, "out.dcm")); err != nil {
		t.Fatal(err)
	}
	wantMode(t, uids, 0o600)

	for name, run := range map[string]func(string) error{
		"code.go":   func(p string) error { return (&CodifyCommand{}).Execute([]string{"-output", p, in}) },
		"out.json":  func(p string) error { return runConvert(in, p, "--format", "dicom-json") },
		"out.xml":   func(p string) error { return runConvert(in, p, "--format", "dicom-xml") },
		"out.nii":   func(p string) error { return runConvert(fixture(t), p, "--format", "nifti") },
		"tags.txt":  func(p string) error { return NewTagDocCommand().Execute([]string{"-output", p, "-limit", "3"}) },
		"flat.json": func(p string) error { return runConvert(in, p, "--format", "json") },
	} {
		p := filepath.Join(dir, name)
		if err := run(p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantMode(t, p, 0o644)
	}
}

// A retrieved instance replaces the file of that name whole.
func TestWadoReplacesAnInstanceWhole(t *testing.T) {
	source := t.TempDir()
	first := readFile(t, writeInstance(t, source, "a", webCTClass, "1.2.3.10", webLE, []byte{1, 2, 3, 4}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		multipartOf(w, first)
	}))
	defer server.Close()

	output := filepath.Join(t.TempDir(), "study")
	if err := os.MkdirAll(output, 0o755); err != nil {
		t.Fatal(err)
	}
	replacedWhole(t, filepath.Join(output, "1.2.3.10.dcm"), func() error {
		return (&WadoCommand{out: io.Discard}).Execute([]string{"-study", "1.2.3", server.URL, output})
	})
	// A new one is as before: readable by all.
	fresh := filepath.Join(t.TempDir(), "fresh")
	if err := (&WadoCommand{out: io.Discard}).Execute([]string{"-study", "1.2.3", server.URL, fresh}); err != nil {
		t.Fatal(err)
	}
	wantMode(t, filepath.Join(fresh, "1.2.3.10.dcm"), 0o644)
}
