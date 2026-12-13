package h264

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// jmMD5s are the MD5s of the frames of a testdata stream as JM's decoder
// gives them, from the ldecod-md5 lines of testdata/MANIFEST; name is
// name:view for a view other than the base.
func jmMD5s(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "MANIFEST"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) > 2 && f[0] == "ldecod-md5" && f[1] == name {
			return f[2:]
		}
	}
	t.Fatalf("no ldecod-md5 line for %s in testdata/MANIFEST", name)
	return nil
}

// extendedStreams are the Extended profile streams of testdata (see
// testdata/MANIFEST): data partitioning in frames, fields and MBAFF
// frames, SI pictures with and without constrained intra prediction, and
// switching SP pictures.
var extendedStreams = []string{"extended-dp.264", "extended-dpfield.264", "extended-si.264",
	"extended-sicip.264", "extended-spsw.264"}

// TestDecodeExtended: every frame of the Extended profile streams decodes,
// none told inter, as JM 19.1's decoder gives it.
func TestDecodeExtended(t *testing.T) {
	for _, name := range extendedStreams {
		t.Run(name, func(t *testing.T) {
			want := jmMD5s(t, name)
			data := readTestdata(t, name)
			var got []string
			err := Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
				if f.Inter != nil {
					return f.Inter
				}
				got = append(got, frameMD5(f))
				return nil
			})
			if err != nil {
				t.Fatalf("after %d frames: %v", len(got), err)
			}
			if n := compareMD5s(t, got, want); n != len(want) || len(want) != 16 {
				t.Fatalf("%d of %d frames match JM's", n, len(want))
			}
		})
	}
	if !slices.IsSorted(extendedStreams) {
		t.Error("extendedStreams is not sorted")
	}
}
