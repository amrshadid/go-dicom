package h264

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/video"
)

// TestSupported: the parameter sets this package does not decode are
// refused by name, as ErrUnsupported, before any slice is read.
func TestSupported(t *testing.T) {
	ok := video.AVCSPS{ProfileIDC: 100, ChromaFormatIDC: 1, BitDepthLuma: 8, BitDepthChroma: 8,
		CodedWidth: 1920, CodedHeight: 1088}
	if err := supported(&ok, MaxSamples); err != nil {
		t.Fatalf("High profile 4:2:0 8-bit: %v", err)
	}
	gray := ok
	gray.ChromaFormatIDC, gray.BitDepthChroma = 0, 9
	if err := supported(&gray, MaxSamples); err != nil {
		t.Errorf("monochrome, whatever its chroma bit depth: %v", err)
	}
	for _, c := range []struct {
		name string
		edit func(*video.AVCSPS)
	}{
		{"an unknown profile", func(s *video.AVCSPS) { s.ProfileIDC = 99 }},
		{"4:2:2", func(s *video.AVCSPS) { s.ChromaFormatIDC = 2 }},
		{"4:4:4", func(s *video.AVCSPS) { s.ChromaFormatIDC = 3 }},
		{"separate color planes", func(s *video.AVCSPS) { s.ChromaFormatIDC, s.SeparateColorPlane = 3, true }},
		{"10-bit luma", func(s *video.AVCSPS) { s.BitDepthLuma = 10 }},
		{"10-bit chroma", func(s *video.AVCSPS) { s.BitDepthChroma = 10 }},
		{"transform bypass", func(s *video.AVCSPS) { s.TransformBypass = true }},
		{"a frame too large", func(s *video.AVCSPS) { s.CodedWidth, s.CodedHeight = 16384, 16384 }},
	} {
		s := ok
		c.edit(&s)
		if err := supported(&s, MaxSamples); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// TestRefusedStreams: streams of a format this package does not decode
// are refused as ErrUnsupported, and no frame is given.
func TestRefusedStreams(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	for _, c := range []struct{ name, pixFmt, profile string }{
		{"high10", "yuv420p10le", "high10"},
		{"high422", "yuv422p", "high422"},
		{"high444", "yuv444p", "high444"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), c.name+".264")
			cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=25",
				"-frames:v", "2", "-c:v", "libx264", "-pix_fmt", c.pixFmt, "-profile:v", c.profile,
				"-x264-params", "keyint=1", "-f", "h264", path)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("ffmpeg does not make it: %v: %s", err, out)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			err = Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(*Frame) error {
				t.Fatal("a frame was given")
				return nil
			})
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("%v", err)
			}
		})
	}
}

// TestInterFramesTold: the frames of the test stream, I B P I B P in
// output order, that are inter coded come with an error naming the intra
// frames nearest them, and no planes.
func TestInterFramesTold(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "avc.264"))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		typ            byte
		previous, next int
	}{{'I', 0, 0}, {'B', 0, 3}, {'P', 0, 3}, {'I', 0, 0}, {'B', 3, -1}, {'P', 3, -1}}
	n := 0
	err = Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		w := want[f.Index]
		n++
		if w.typ == 'I' {
			if f.Inter != nil || f.Y == nil {
				t.Errorf("frame %d: not decoded (%v)", f.Index, f.Inter)
			}
			return nil
		}
		e := f.Inter
		switch {
		case e == nil:
			t.Errorf("frame %d: decoded", f.Index)
		case f.Y != nil:
			t.Errorf("frame %d: planes with the error", f.Index)
		case e.Type != w.typ || e.Previous != w.previous || e.Next != w.next || e.Frame != f.Index:
			t.Errorf("frame %d: %+v", f.Index, *e)
		case !errors.Is(e, video.ErrInterFrame):
			t.Errorf("frame %d: not ErrInterFrame", f.Index)
		}
		return nil
	})
	if err != nil || n != len(want) {
		t.Fatalf("%d frames: %v", n, err)
	}
}
