package h264

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// benchStream makes a 1280x720 stream of eight frames with libx264.
func benchStream(b *testing.B, params string) []byte {
	b.Helper()
	ffmpeg := outsidetools.FFmpeg(b, "ffmpeg")
	path := filepath.Join(b.TempDir(), "b.264")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25",
		"-frames:v", "8", "-c:v", "libx264", "-x264-params", params, "-f", "h264", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("ffmpeg: %v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	return data
}

func benchDecode(b *testing.B, data []byte) {
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if err := Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(*Frame) error {
			return nil
		}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDecodeCABAC and BenchmarkDecodeCAVLC decode eight 720p intra
// frames, coded with each entropy coder.
func BenchmarkDecodeCABAC(b *testing.B) { benchDecode(b, benchStream(b, "keyint=1:qp=22")) }
func BenchmarkDecodeCAVLC(b *testing.B) { benchDecode(b, benchStream(b, "keyint=1:qp=22:cabac=0")) }

// BenchmarkDecodeInter decodes an I frame and seven P and B frames of
// 720p, CABAC, with B pyramids and weighted prediction.
func BenchmarkDecodeInter(b *testing.B) {
	benchDecode(b, benchStream(b, "keyint=8:qp=22:bframes=3:b-pyramid=normal:weightp=2:ref=3"))
}
