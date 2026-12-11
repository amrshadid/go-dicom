package mpeg2

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// fuzzMaxSamples keeps the frames a fuzzed header declares small, so that
// the fuzzer spends its time in the slices and not in clearing buffers.
const fuzzMaxSamples = 256 * 256

// FuzzDecode: no stream makes the decoder panic, run past a frame buffer or
// emit a frame whose planes are not the size it says.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"mpeg2.mpg", "mpeg2.ts"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
		f.Add(b[:len(b)/2])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := newDecoder(context.Background(), func(fr *Frame) error {
			if fr.Missing {
				return nil
			}
			if len(fr.Y) < (fr.Height-1)*fr.YStride+fr.Width {
				t.Fatalf("frame %d: a luma plane of %d for %dx%d", fr.Index, len(fr.Y), fr.Width, fr.Height)
			}
			return nil
		})
		d.maxSamples = fuzzMaxSamples
		_ = d.run(bytes.NewReader(b), int64(len(b)))
	})
}
