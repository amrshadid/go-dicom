package hevc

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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestConformanceStreams: every picture of every H.265.1 bitstream of
// version 1, intra or inter, decodes to the reference decoder's output,
// sample for sample: the MD5 of all the frames a stream decodes to is the
// one its zip gives for the reference decoder's whole output. No frame may
// be left undecoded.
func TestConformanceStreams(t *testing.T) {
	streams, frames, inter, refused := runConformance(t, conformanceStreams)
	t.Logf("%d streams: %d frames match the reference decoder's, %d of them P or B; %d streams refused",
		streams, frames, inter, refused)
}

// TestConformanceRExtStreams is TestConformanceStreams for the bitstreams
// of the range extensions.
func TestConformanceRExtStreams(t *testing.T) {
	streams, frames, inter, refused := runConformance(t, conformanceRExtStreams)
	t.Logf("%d RExt streams: %d frames match the reference decoder's, %d of them P or B; %d streams refused",
		streams, frames, inter, refused)
}

// runConformance decodes each stream of list from the directory
// conformanceVar names and compares the MD5 of its frames with the
// reference decoder's. It counts the streams that match, their frames,
// how many of those are P or B, and the streams refused as unsupported.
func runConformance(t *testing.T, list []struct{ zip, stream, md5, sha256 string }) (streams, frames, inter, refused int) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.265.1 conformance zips to run this", conformanceVar)
	}
	for _, c := range list {
		name := strings.TrimSuffix(c.zip, ".zip")
		t.Run(name, func(t *testing.T) {
			stream := conformanceStream(t, filepath.Join(dir, c.zip), c.stream, c.sha256)
			whole := md5.New()
			n, m := 0, 0
			err := Decode(context.Background(), bytes.NewReader(stream), int64(len(stream)), func(f *Frame) error {
				if f.Index != n {
					return fmt.Errorf("frame %d came out as frame %d", n, f.Index)
				}
				n++
				if f.Inter != nil {
					return fmt.Errorf("frame %d is not decoded: %w", f.Index, f.Inter)
				}
				if f.Type != 'I' {
					m++
				}
				whole.Write(rawFrame(f))
				return nil
			})
			if errors.Is(err, ErrUnsupported) {
				refused++
				t.Skipf("%v", err)
			}
			if err != nil {
				t.Fatalf("after %d frames: %v", n, err)
			}
			if got := hex.EncodeToString(whole.Sum(nil)); got != c.md5 {
				t.Fatalf("the MD5 of the %d frames is %s, the reference decoder's %s", n, got, c.md5)
			}
			streams++
			frames += n
			inter += m
		})
	}
	return streams, frames, inter, refused
}

// rawFrame is a frame's samples as a decoder writes them to a file: Y,
// then Cb and Cr, a byte a sample when every component has 8 bits and
// two, little endian, otherwise, as the reference decoder writes a file
// of luma and chroma of different bit depths; a monochrome frame has Y
// alone, as the reference decoder writes 4:0:0.
func rawFrame(f *Frame) []byte {
	var out []byte
	wide := f.BitDepth > 8 || f.ChromaFormat != 0 && f.BitDepthChroma > 8
	put := func(plane []uint16, stride, w, h int) {
		for y := range h {
			for _, v := range plane[y*stride : y*stride+w] {
				if wide {
					out = append(out, byte(v), byte(v>>8))
				} else {
					out = append(out, byte(v))
				}
			}
		}
	}
	put(f.Y, f.YStride, f.Width, f.Height)
	cw, ch := f.Width, f.Height
	switch f.ChromaFormat {
	case 0:
		return out
	case 1:
		cw, ch = (f.Width+1)/2, (f.Height+1)/2
	case 2:
		cw = (f.Width + 1) / 2
	}
	put(f.Cb, f.CStride, cw, ch)
	put(f.Cr, f.CStride, cw, ch)
	return out
}

// compareFFmpegFile compares the frames of got, nil for one not decoded,
// with the frames ffmpeg decodes from the stream in a file, in any
// container, after checking ffmpeg's whole output against sum, the
// reference MD5, when there is one.
func compareFFmpegFile(t *testing.T, path string, got [][]byte, sum string) {
	t.Helper()
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	cmd := exec.Command(ffmpeg, "-v", "error", "-i", path, "-map", "0:v:0", "-fps_mode", "passthrough",
		"-f", "rawvideo", "-")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, errs.String())
	}
	ref := out.Bytes()
	if sum != "" {
		if h := md5.Sum(ref); hex.EncodeToString(h[:]) != sum {
			t.Fatalf("ffmpeg's output is not the reference decoder's, so it cannot stand for it")
		}
	}
	size := 0
	for _, f := range got {
		if f != nil {
			size = len(f)
			break
		}
	}
	if len(ref) != size*len(got) {
		t.Fatalf("ffmpeg gives %d bytes, %d frames of %d bytes expected", len(ref), len(got), size)
	}
	bad := 0
	for i, f := range got {
		if f == nil {
			continue
		}
		if want := ref[i*size : (i+1)*size]; !bytes.Equal(f, want) {
			if bad < 5 {
				t.Errorf("frame %d differs from the reference at byte %d", i, firstDiff(f, want))
			}
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%d frames differ", bad)
	}
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// conformanceStream reads the bitstream from a pinned zip.
func conformanceStream(t *testing.T, path, stream, sum string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("not there (%v); fetch it with scripts/tools/fetch-hevc-conformance.sh", err)
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
		t.Fatalf("not the pinned zip")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(stream)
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
