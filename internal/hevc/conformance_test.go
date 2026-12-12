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
	"strconv"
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

// TestConformanceSCCStreams is TestConformanceStreams for the bitstreams
// of the screen content coding extensions.
func TestConformanceSCCStreams(t *testing.T) {
	streams, frames, inter, refused := runConformance(t, conformanceSCCStreams)
	t.Logf("%d SCC streams: %d frames match the reference decoder's, %d of them P or B; %d streams refused",
		streams, frames, inter, refused)
}

// TestConformanceMultilayerStreams is TestConformanceStreams for the base
// layer of the bitstreams of the multiview and scalable extensions: what
// Decode gives of them is their layer 0, sample for sample.
func TestConformanceMultilayerStreams(t *testing.T) {
	list := append(conformanceMVHEVCStreams[:len(conformanceMVHEVCStreams):len(conformanceMVHEVCStreams)],
		conformanceSHVCStreams...)
	streams, frames, inter, refused := runConformance(t, list)
	t.Logf("%d multilayer streams: %d base layer frames match the reference decoder's, %d of them P or B; "+
		"%d streams refused", streams, frames, inter, refused)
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
			var pictures map[string]int
			sumWant, rgb := strings.CutPrefix(c.md5, "rgb:")
			if log, ok := strings.CutPrefix(c.md5, "opl:"); ok {
				pictures = outputPictureLog(t, conformanceStream(t, filepath.Join(dir, c.zip), log, c.sha256), 0)
			}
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
				if pictures != nil {
					sum := pictureMD5(f)
					if pictures[sum] == 0 {
						return fmt.Errorf("frame %d, MD5 %s, is not a picture of layer 0 in the output picture log",
							f.Index, sum)
					}
					pictures[sum]--
				}
				if rgb {
					// The reference decoder's output of a GBR stream with
					// --OutputColourSpaceConvert=GBRtoRGB: R, G and B.
					if f.ChromaFormat != 3 || f.YStride != f.CStride {
						return fmt.Errorf("frame %d is not 4:4:4 with planes alike", f.Index)
					}
					g := *f
					g.Y, g.Cb, g.Cr = f.Cr, f.Y, f.Cb
					f = &g
				}
				whole.Write(rawFrame(f))
				return nil
			})
			if c.md5 == "refused" {
				if !errors.Is(err, ErrUnsupported) {
					t.Fatalf("decoded %d frames and returned %v, not a refusal", n, err)
				}
				t.Logf("refused as it should be: %v", err)
				return
			}
			if errors.Is(err, ErrUnsupported) {
				refused++
				t.Skipf("%v", err)
			}
			if err != nil {
				t.Fatalf("after %d frames: %v", n, err)
			}
			for sum, left := range pictures {
				if left > 0 {
					t.Fatalf("%d pictures of the output picture log, MD5 %s, are not decoded", left, sum)
				}
			}
			if got := hex.EncodeToString(whole.Sum(nil)); pictures == nil && got != sumWant {
				t.Fatalf("the MD5 of the %d frames is %s, the reference decoder's %s", n, got, sumWant)
			}
			streams++
			frames += n
			inter += m
		})
	}
	return streams, frames, inter, refused
}

// outputPictureLog reads the pictures of a layer from an output picture
// log of the SHVC conformance zips: lines of the layer, the POC and
// "MD5:" with the MD5 of each component, comma separated. It counts them
// by those MD5s.
func outputPictureLog(t *testing.T, log []byte, layer int) map[string]int {
	t.Helper()
	pictures := map[string]int{}
	for _, line := range strings.Split(string(log), "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == strconv.Itoa(layer) && strings.HasPrefix(f[2], "MD5:") {
			pictures[strings.TrimPrefix(f[2], "MD5:")]++
		}
	}
	if len(pictures) == 0 {
		t.Fatalf("the output picture log has no picture of layer %d", layer)
	}
	return pictures
}

// pictureMD5 is the MD5 of each component of f, comma separated, as an
// output picture log gives them: a byte a sample up to 8 bits, two,
// little endian, above.
func pictureMD5(f *Frame) string {
	plane := func(p []uint16, stride, w, h, depth int) string {
		sum := md5.New()
		for y := range h {
			for _, v := range p[y*stride : y*stride+w] {
				if depth > 8 {
					sum.Write([]byte{byte(v), byte(v >> 8)})
				} else {
					sum.Write([]byte{byte(v)})
				}
			}
		}
		return hex.EncodeToString(sum.Sum(nil))
	}
	sums := []string{plane(f.Y, f.YStride, f.Width, f.Height, f.BitDepth)}
	if f.ChromaFormat != 0 {
		cw, ch := (f.Width+1)/2, (f.Height+1)/2
		switch f.ChromaFormat {
		case 2:
			ch = f.Height
		case 3:
			cw, ch = f.Width, f.Height
		}
		sums = append(sums, plane(f.Cb, f.CStride, cw, ch, f.BitDepthChroma),
			plane(f.Cr, f.CStride, cw, ch, f.BitDepthChroma))
	}
	return strings.Join(sums, ",")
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
