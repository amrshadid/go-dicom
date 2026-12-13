package mpeg2

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// BenchmarkDecode decodes 25 frames of a 720p MPEG-2 stream, I, P and B,
// made with ffmpeg.
func BenchmarkDecode(b *testing.B) {
	ffmpeg := outsidetools.FFmpeg(b, "ffmpeg")
	path := filepath.Join(b.TempDir(), "b.m2v")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25",
		"-frames:v", "25", "-c:v", "mpeg2video", "-q:v", "3", "-bf", "2", "-g", "12", "-f", "mpeg2video", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("ffmpeg: %v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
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
