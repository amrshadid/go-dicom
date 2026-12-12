package h264

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestConformanceStreams: every frame Decode gives of every bitstream is
// the reference decoder's output, sample for sample, intra and inter
// alike; and so is each I field of a frame Decode tells as not decoded.
// A zip without the reference output (the professional profiles') is
// checked against the MD5 of the whole output, every frame decoded, as
// ffmpeg gives it. A stream no independent decoder here decodes has a
// regression pin instead, the MD5 of this package's own output, counted
// apart: it guards against change, it does not show conformance.
func TestConformanceStreams(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.264.1 conformance zips to run this", conformanceVar)
	}
	var streams, failed, skipped, intra, predicted, fields, inter, sp int
	var regressions, regressionFrames int
	all := slices.Concat(conformanceStreams, conformanceProStreams)
	for _, c := range all {
		name := strings.TrimSuffix(filepath.Base(c.path), filepath.Ext(c.path))
		t.Run(name, func(t *testing.T) {
			defer func() {
				switch {
				case t.Failed():
					failed++
				case t.Skipped():
					skipped++
				}
			}()
			stream, yuv := conformanceFiles(t, filepath.Join(dir, c.path), c.stream, c.yuv, c.sha256)
			sum, pinned, regression := pinOf(c.yuv)
			whole := md5.New()
			n, np, nf, m, nsp, out := 0, 0, 0, 0, 0, 0
			err := decode(context.Background(), bytes.NewReader(stream), int64(len(stream)),
				options{intraFields: true, maxSamples: MaxSamples}, func(f *Frame) error {
					if f.Index != out {
						return fmt.Errorf("frame %d came out as frame %d", out, f.Index)
					}
					out++
					if pinned {
						if f.Inter != nil {
							return fmt.Errorf("frame %d told inter, not decoded: %w", f.Index, f.Inter)
						}
						writeFrame(whole, f)
						if f.Type == 'I' {
							n++
						} else {
							np++
						}
						return nil
					}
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
					size := yuvSize(f)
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
			if got := hex.EncodeToString(whole.Sum(nil)); pinned && got != sum {
				t.Errorf("the MD5 of the output of %d frames is %s, want %s", out, got, sum)
			}
			switch {
			case t.Failed():
			case regression:
				regressions++
				regressionFrames += out
			default:
				streams++
				intra += n
				predicted += np
				fields += nf
				inter += m
				sp += nsp
			}
		})
	}
	// CI checks the counts of failed and skipped streams, so that the
	// workflow need not know how many streams the list holds.
	t.Logf("%d of %d streams, %d failed, %d skipped: %d intra frames, %d inter frames and %d I fields match "+
		"the reference decoder's; %d frames told inter, not decoded, %d of them SP; %d streams of %d frames "+
		"unchanged against a regression pin, no independent oracle",
		streams+regressions, len(all), failed, skipped, intra, predicted, fields, inter, sp,
		regressions, regressionFrames)
}

// regressionPin marks a stream pinned by the MD5 of this package's own
// output: no decoder here but this one decodes it, so the pin guards
// against change and shows no conformance. An independent oracle, when
// one is allowed, replaces it.
const regressionPin = "regression-md5:"

// pinOf reads the yuv field of a stream of the list: the MD5 of the whole
// output when it is pinned so, and whether that is a regression pin.
func pinOf(yuv string) (sum string, pinned, regression bool) {
	if sum, ok := strings.CutPrefix(yuv, regressionPin); ok {
		return sum, true, true
	}
	sum, pinned = strings.CutPrefix(yuv, "md5:")
	return sum, pinned, false
}

// conformanceFiles reads the bitstream and the reference output from a
// pinned zip, or the bitstream alone from a pinned plain file.
func conformanceFiles(t *testing.T, path, stream, yuv, sum string) ([]byte, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("not there (%v); fetch it with scripts/tools/fetch-h264-conformance.sh", err)
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
		t.Fatalf("not the pinned file")
	}
	if !strings.HasSuffix(path, ".zip") {
		return data, nil // a plain bitstream: .bits, or .264 for MVC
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
	if _, pinned, _ := pinOf(yuv); pinned {
		return read(stream), nil
	}
	return read(stream), read(yuv)
}

// compareYUV tells how the rows of a frame differs from a frame of the
// reference output, "" when they do not: the rows of the fields in the
// bits of rows, bit 0 the top field. The reference has a byte a sample at
// 8 bits and two little-endian bytes deeper; a monochrome frame's chroma
// is the middle of the range there.
func compareYUV(f *Frame, want []byte, rows uint8) string {
	cw, ch := chromaSize(f)
	type plane struct {
		name         string
		data         []uint16
		stride, w, h int
	}
	planes := []plane{{"Y", f.Y, f.YStride, f.Width, f.Height}}
	if f.ChromaFormat != 0 {
		planes = append(planes, plane{"Cb", f.Cb, f.CStride, cw, ch}, plane{"Cr", f.Cr, f.CStride, cw, ch})
	} else {
		gray := make([]uint16, cw*ch)
		for i := range gray {
			gray[i] = 1 << (f.BitDepth - 1)
		}
		planes = append(planes, plane{"Cb", gray, cw, cw, ch}, plane{"Cr", gray, cw, cw, ch})
	}
	size := frameBytes(f)
	at := 0
	for _, p := range planes {
		for y := 0; y < p.h; y++ {
			got := p.data[y*p.stride : y*p.stride+p.w]
			for x := range got {
				var ref uint16
				if size == 1 {
					ref = uint16(want[at+x])
				} else {
					ref = uint16(want[at+2*x]) | uint16(want[at+2*x+1])<<8
				}
				if rows>>(y&1)&1 == 1 && got[x] != ref {
					return fmt.Sprintf("%s differs first at (%d, %d): %d, want %d", p.name, x, y, got[x], ref)
				}
			}
			at += p.w * size
		}
	}
	return ""
}

// frameBytes is the bytes a sample of f takes in the reference output.
func frameBytes(f *Frame) int {
	if f.BitDepth > 8 || f.ChromaFormat != 0 && f.BitDepthChroma > 8 {
		return 2
	}
	return 1
}

// yuvSize is the size of a frame of f in the reference output.
func yuvSize(f *Frame) int {
	cw, ch := chromaSize(f)
	return (f.Width*f.Height + 2*cw*ch) * frameBytes(f)
}
