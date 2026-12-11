package h264

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConformanceStreams: every frame Decode gives of every bitstream is
// the reference decoder's output, sample for sample, intra and inter
// alike; and so is each I field of a frame Decode tells as not decoded
// (most often an IDR field paired with a P field, while field inter
// prediction is not decoded).
func TestConformanceStreams(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.264.1 conformance zips to run this", conformanceVar)
	}
	var streams, intra, predicted, fields, inter, sp int
	for _, c := range conformanceStreams {
		name := strings.TrimSuffix(filepath.Base(c.path), ".zip")
		t.Run(name, func(t *testing.T) {
			stream, yuv := conformanceFiles(t, filepath.Join(dir, c.path), c.stream, c.yuv, c.sha256)
			n, np, nf, m, nsp, out := 0, 0, 0, 0, 0, 0
			err := decode(context.Background(), bytes.NewReader(stream), int64(len(stream)),
				options{intraFields: true, maxSamples: MaxSamples}, func(f *Frame) error {
					if f.Index != out {
						return fmt.Errorf("frame %d came out as frame %d", out, f.Index)
					}
					out++
					rows := uint8(3)
					if f.Inter != nil {
						m++
						if f.Inter.Switching {
							nsp++
						}
						if rows = f.fields; rows == 0 {
							return nil
						}
						nf += bits.OnesCount8(rows)
					} else if f.Type == 'I' {
						n++
					} else {
						np++
					}
					size := f.Width * f.Height * 3 / 2
					at := f.Index * size
					if at+size > len(yuv) {
						return fmt.Errorf("frame %d: past the end of the reference output", f.Index)
					}
					if diff := compareYUV(f, yuv[at:at+size], rows); diff != "" {
						t.Errorf("frame %d (%c, fields %b): %s", f.Index, f.Type, rows, diff)
					}
					return nil
				})
			if errors.Is(err, ErrUnsupported) {
				t.Skipf("%v", err)
			}
			if err != nil {
				t.Fatalf("after %d frames: %v", out, err)
			}
			if n+np+nf == 0 {
				t.Fatalf("no picture decoded among %d frames", out)
			}
			if !t.Failed() {
				streams++
				intra += n
				predicted += np
				fields += nf
				inter += m
				sp += nsp
			}
		})
	}
	t.Logf("%d streams: %d intra frames, %d inter frames and %d I fields match the reference decoder's; "+
		"%d frames told inter, not decoded, %d of them SP", streams, intra, predicted, fields, inter, sp)
}

// conformanceFiles reads the bitstream and the reference output from a
// pinned zip.
func conformanceFiles(t *testing.T, path, stream, yuv, sum string) ([]byte, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("not there (%v); fetch it with scripts/tools/fetch-h264-conformance.sh", err)
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
		t.Fatalf("not the pinned zip")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		f, err := z.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return read(stream), read(yuv)
}

// compareYUV tells how the rows of a frame differs from a 4:2:0 frame of
// the reference output, "" when they do not: the rows of the fields in the
// bits of rows, bit 0 the top field. A monochrome frame's chroma is 128
// there.
func compareYUV(f *Frame, want []byte, rows uint8) string {
	cw, ch := (f.Width+1)/2, (f.Height+1)/2
	type plane struct {
		name         string
		data         []byte
		stride, w, h int
	}
	planes := []plane{{"Y", f.Y, f.YStride, f.Width, f.Height}}
	if f.ChromaFormat == 1 {
		planes = append(planes, plane{"Cb", f.Cb, f.CStride, cw, ch}, plane{"Cr", f.Cr, f.CStride, cw, ch})
	} else {
		gray := bytes.Repeat([]byte{128}, cw*ch)
		planes = append(planes, plane{"Cb", gray, cw, cw, ch}, plane{"Cr", gray, cw, cw, ch})
	}
	at := 0
	for _, p := range planes {
		for y := 0; y < p.h; y++ {
			got, ref := p.data[y*p.stride:y*p.stride+p.w], want[at:at+p.w]
			at += p.w
			if rows>>(y&1)&1 == 0 {
				continue
			}
			for x := range got {
				if got[x] != ref[x] {
					return fmt.Sprintf("%s differs first at (%d, %d): %d, want %d", p.name, x, y, got[x], ref[x])
				}
			}
		}
	}
	return ""
}
