package hevc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// decodeRaw decodes a stream and gives each frame in output order as
// rawFrame writes it, nil for a frame that is inter coded.
func decodeRaw(t *testing.T, data []byte) (frames [][]byte, intra int) {
	t.Helper()
	err := Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		if f.Index != len(frames) {
			t.Fatalf("frame %d came out as frame %d", len(frames), f.Index)
		}
		if f.Inter != nil {
			frames = append(frames, nil)
			return nil
		}
		intra++
		frames = append(frames, rawFrame(f))
		return nil
	})
	if err != nil {
		t.Fatalf("after %d frames: %v", len(frames), err)
	}
	return frames, intra
}

// TestDecodeTestdata: the intra frames of the H.265 test streams, in each
// container, decode to what ffmpeg decodes, and the others are told as
// inter frames.
func TestDecodeTestdata(t *testing.T) {
	for _, name := range []string{"hevc.265", "hevc.ts", "hevc.mp4"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "testdata", "video", name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, intra := decodeRaw(t, data)
			if len(got) != 6 || intra != 2 || got[0] == nil || got[3] == nil {
				t.Fatalf("%d frames, %d intra", len(got), intra)
			}
			compareFFmpegFile(t, path, got, "")
		})
	}
}

// TestDecodeX265: streams libx265 writes with every picture intra, in the
// forms the test streams do not cover: 10 bits, monochrome, a size that is
// not a multiple of the coding block, several slices, tiles and wavefront
// parallel processing; each frame is compared with ffmpeg's.
func TestDecodeX265(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	for _, c := range []struct{ name, size, pixFmt, params string }{
		{"8-bit", "176x144", "yuv420p", ""},
		{"10-bit", "176x144", "yuv420p10le", ""},
		{"monochrome", "96x64", "gray", ""},
		{"odd size", "130x70", "yuv420p", ""},
		{"slices", "352x288", "yuv420p", ":slices=4"},
		{"wpp", "352x288", "yuv420p", ":wpp=1"},
		{"no wpp, small CTUs", "200x120", "yuv420p", ":wpp=0:ctu=16:min-cu-size=8"},
		{"sign hiding off, rdoq", "176x144", "yuv420p", ":signhide=0:rdoq-level=2"},
		{"lossless", "64x48", "yuv420p", ":lossless=1"},
		{"no deblocking, no SAO", "176x144", "yuv420p", ":no-deblock=1:no-sao=1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x265.hevc")
			cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi",
				"-i", "testsrc2=size="+c.size+":rate=25", "-frames:v", "4", "-pix_fmt", c.pixFmt,
				"-c:v", "libx265", "-x265-params", "log-level=error:keyint=1"+c.params, "-f", "hevc", path)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("ffmpeg does not make it: %v: %s", err, out)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, intra := decodeRaw(t, data)
			if len(got) != 4 || intra != 4 {
				t.Fatalf("%d frames, %d intra", len(got), intra)
			}
			if c.pixFmt == "gray" {
				// ffmpeg gives a monochrome frame as gray, without chroma.
				for i, f := range got {
					got[i] = f[:len(f)*2/3]
				}
			}
			compareFFmpegFile(t, path, got, "")
		})
	}
}

// TestDecodeRefused: a stream in a coding the decoder does not decode is
// refused from its headers as ErrUnsupported, and a stream bigger than the
// bound before anything is allocated.
func TestDecodeRefused(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "hevc.265"))
	if err != nil {
		t.Fatal(err)
	}
	err = decode(context.Background(), bytes.NewReader(data), int64(len(data)), options{maxSamples: 64 * 47},
		func(*Frame) error { return nil })
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("too big: %v", err)
	}
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	path := filepath.Join(t.TempDir(), "422.hevc")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=64x48:rate=25",
		"-frames:v", "1", "-pix_fmt", "yuv422p", "-c:v", "libx265", "-x265-params", "log-level=error", "-f", "hevc", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg does not make it: %v: %s", err, out)
	}
	if data, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	err = Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(*Frame) error { return nil })
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("4:2:2: %v", err)
	}
}
