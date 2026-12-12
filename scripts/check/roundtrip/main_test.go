package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestOptionsAreNotTakenForDirectories proves roundtrip-check refuses a
// second option instead of reading it as the source directory. "-preserve
// -rle src out" read the directory "-rle", found no file and printed a
// clean run of none, exit 0: -preserve with a re-encoding was ignored
// without a word. A re-encoding decodes the data set and encodes it again,
// so the two cannot be combined; the command says so and exits 2.
func TestOptionsAreNotTakenForDirectories(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "roundtrip-check")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	src, out := t.TempDir(), t.TempDir()
	for _, args := range [][]string{
		{"-preserve", "-rle", src, out},
		{"-rle", "-preserve", src, out},
		{"-preserve", "-jpegls-near", "2", src, out},
		{"-jpegls-near", src, out},
	} {
		cmd := exec.Command(bin, args...)
		got, err := cmd.CombinedOutput()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 2 || !strings.Contains(string(got), "usage:") {
			t.Errorf("%v: %v, want exit 2 with the usage\n%s", args, err, got)
		}
		if strings.Contains(string(got), "wrote 0") {
			t.Errorf("%v reported a run:\n%s", args, got)
		}
	}

	// One option, or none, still runs.
	if got, err := exec.Command(bin, "-preserve", src, out).CombinedOutput(); err != nil ||
		!strings.Contains(string(got), "byte-identical 0 of 0") {
		t.Errorf("-preserve on an empty directory: %v\n%s", err, got)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
}
