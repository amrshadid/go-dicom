package hevc

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// fuzzMaxSamples keeps the frames a fuzzed parameter set declares small,
// so that the fuzzer spends its time in the slices and not in clearing
// buffers.
const fuzzMaxSamples = 256 * 256

// FuzzDecode: no stream makes the decoder panic, run past a frame buffer or
// give a frame whose planes are not the size it says.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"hevc.265", "hevc.ts", "hevc.mp4", "hevc-inter.265", "hevc-sao-amp.265"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
		f.Add(b[:len(b)/2])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = decode(context.Background(), bytes.NewReader(b), int64(len(b)), options{maxSamples: fuzzMaxSamples},
			func(fr *Frame) error {
				if fr.Inter != nil {
					return nil
				}
				if fr.Width <= 0 || fr.Height <= 0 || len(fr.Y) < (fr.Height-1)*fr.YStride+fr.Width {
					t.Fatalf("frame %d: a luma plane of %d for %dx%d", fr.Index, len(fr.Y), fr.Width, fr.Height)
				}
				cw, ch := (fr.Width+1)/2, (fr.Height+1)/2
				if fr.ChromaFormat == 1 && (len(fr.Cb) < (ch-1)*fr.CStride+cw || len(fr.Cr) < (ch-1)*fr.CStride+cw) {
					t.Fatalf("frame %d: chroma planes of %d and %d for %dx%d", fr.Index, len(fr.Cb), len(fr.Cr), cw, ch)
				}
				top := uint16(1)<<fr.BitDepth - 1
				for _, v := range fr.Y[:fr.Width] {
					if v > top {
						t.Fatalf("frame %d: a luma sample of %d at %d bits", fr.Index, v, fr.BitDepth)
					}
				}
				return nil
			})
	})
}
