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

// TestConformanceStreams: every intra picture of every H.265.1 bitstream
// decodes to the reference decoder's output, sample for sample, and every
// other picture is told as inter coded.
//
// The zips give the MD5 of the reference decoder's whole output, not the
// output itself. A stream whose frames all decode is compared with that
// MD5 alone. The intra frames of the others are compared with ffmpeg's
// frames, once ffmpeg's whole output has been checked against the
// reference MD5: so every frame compared is the reference decoder's.
func TestConformanceStreams(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.265.1 conformance zips to run this", conformanceVar)
	}
	var streams, intra, inter, refused int
	for _, c := range conformanceStreams {
		name := strings.TrimSuffix(c.zip, ".zip")
		t.Run(name, func(t *testing.T) {
			stream := conformanceStream(t, filepath.Join(dir, c.zip), c.stream, c.sha256)
			var frames [][]byte // each intra frame as raw samples, nil for an inter one
			whole := md5.New()
			allIntra := true
			err := Decode(context.Background(), bytes.NewReader(stream), int64(len(stream)), func(f *Frame) error {
				if f.Index != len(frames) {
					return fmt.Errorf("frame %d came out as frame %d", len(frames), f.Index)
				}
				if f.Inter != nil {
					frames = append(frames, nil)
					allIntra = false
					return nil
				}
				raw := rawFrame(f)
				whole.Write(raw)
				frames = append(frames, raw)
				return nil
			})
			if errors.Is(err, ErrUnsupported) {
				refused++
				t.Skipf("%v", err)
			}
			if err != nil {
				t.Fatalf("after %d frames: %v", len(frames), err)
			}
			n, m := 0, 0
			for _, f := range frames {
				if f == nil {
					m++
				} else {
					n++
				}
			}
			switch ref, pinned := referenceFrames[c.zip]; {
			case allIntra:
				if got := hex.EncodeToString(whole.Sum(nil)); got != c.md5 {
					t.Errorf("the MD5 of the %d frames is %s, the reference decoder's %s", n, got, c.md5)
				}
			case pinned:
				for i, f := range frames {
					if f == nil {
						continue
					}
					if got := md5.Sum(f); hex.EncodeToString(got[:]) != ref[i] {
						t.Errorf("frame %d: MD5 %x, the reference decoder's %s", i, got, ref[i])
					}
				}
			case noOracle[c.zip] != "":
				t.Logf("%d intra frames decoded but not compared: %s", n, noOracle[c.zip])
				return
			default:
				compareFFmpeg(t, stream, frames, c.md5)
			}
			if !t.Failed() {
				streams++
				intra += n
				inter += m
			}
		})
	}
	t.Logf("%d streams: %d intra frames match the reference decoder's; %d inter frames told; %d streams refused",
		streams, intra, inter, refused)
}

// referenceFrames are the MD5s of the reference decoder's intra frames of
// the streams that ffmpeg decodes wrongly: its output for SAODBLK_A and
// SAODBLK_B is not the reference MD5 (the SAO and deblocking at the
// corners of slices). They are those of VideoToolbox's frames, whose
// whole output for each stream is the reference MD5.
var referenceFrames = map[string]map[int]string{
	"SAODBLK_A_MainConcept_4.zip": {0: "ab46154f8fe5965216b69ff5329931b9"},
	"SAODBLK_B_MainConcept_4.zip": {0: "d8a232aad7f534d2a79be7745aaf5a9f"},
}

// noOracle are the streams whose intra frames nothing here can check.
var noOracle = map[string]string{
	"TSUNEQBD_A_MAIN10_Technicolor_2.zip": "the zip gives the MD5 of all 8 frames, 7 of them inter, and neither " +
		"ffmpeg nor VideoToolbox decodes a chroma bit depth (9) other than the luma's (10)",
}

// rawFrame is a frame's samples as a decoder writes them to a file: Y,
// then Cb and Cr, a byte a sample at 8 bits and two, little endian, above.
// A monochrome frame is given 4:2:0 chroma at the middle value, as the
// reference decoder writes it.
func rawFrame(f *Frame) []byte {
	var out []byte
	put := func(plane []uint16, stride, w, h, bd int) {
		for y := range h {
			for _, v := range plane[y*stride : y*stride+w] {
				if bd > 8 {
					out = append(out, byte(v), byte(v>>8))
				} else {
					out = append(out, byte(v))
				}
			}
		}
	}
	put(f.Y, f.YStride, f.Width, f.Height, f.BitDepth)
	cw, ch := (f.Width+1)/2, (f.Height+1)/2
	if f.ChromaFormat == 1 {
		put(f.Cb, f.CStride, cw, ch, f.BitDepthChroma)
		put(f.Cr, f.CStride, cw, ch, f.BitDepthChroma)
	} else {
		mid := make([]uint16, cw*ch)
		for i := range mid {
			mid[i] = 1 << (f.BitDepth - 1)
		}
		put(mid, cw, cw, ch, f.BitDepth)
		put(mid, cw, cw, ch, f.BitDepth)
	}
	return out
}

// compareFFmpeg compares the intra frames of got with the frames ffmpeg
// decodes from stream, after checking ffmpeg's whole output against the
// reference MD5 sum when there is one.
func compareFFmpeg(t *testing.T, stream []byte, got [][]byte, sum string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stream.hevc")
	if err := os.WriteFile(path, stream, 0o600); err != nil {
		t.Fatal(err)
	}
	compareFFmpegFile(t, path, got, sum)
}

// compareFFmpegFile is compareFFmpeg on a stream, in any container, in a
// file.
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
