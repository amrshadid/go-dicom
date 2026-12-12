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
	sep := ok
	sep.ChromaFormatIDC, sep.SeparateColorPlane, sep.ChromaArrayType = 3, true, 0
	if err := supported(&sep, MaxSamples); err != nil {
		t.Errorf("separate color planes: %v", err)
	}
	for _, f := range []int{2, 3} {
		deep := ok
		deep.ChromaFormatIDC, deep.BitDepthLuma, deep.BitDepthChroma = f, 14, 10
		deep.TransformBypass = f == 3
		if err := supported(&deep, MaxSamples); err != nil {
			t.Errorf("chroma_format_idc %d, 14-bit luma, 10-bit chroma: %v", f, err)
		}
	}
	for _, c := range []struct {
		name string
		edit func(*video.AVCSPS)
	}{
		{"an unknown profile", func(s *video.AVCSPS) { s.ProfileIDC = 99 }},
		{"a frame too large", func(s *video.AVCSPS) { s.CodedWidth, s.CodedHeight = 16384, 16384 }},
	} {
		s := ok
		c.edit(&s)
		if err := supported(&s, MaxSamples); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// TestRefusedStreams: streams of a profile this package does not decode
// are refused as ErrUnsupported, and no frame is given: libx264's High
// and High 4:4:4 streams with profile_idc 138 and 139 (the Multiview
// Depth profiles), whose sequence parameter sets read as High's.
func TestRefusedStreams(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	for _, c := range []struct {
		name, pixFmt, profile string
		idc                   byte
	}{
		{"high", "yuv420p", "high", 138},
		{"high444", "yuv444p", "high444", 139},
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
			at := bytes.Index(data, []byte{0, 0, 1, 0x67})
			if at < 0 {
				t.Fatal("no sequence parameter set")
			}
			data[at+4] = c.idc // profile_idc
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

// TestInterFramesTold: a frame predicted from a picture the stream does
// not hold is not decoded but told, with an error naming the intra frames
// nearest it and no planes, and so is a frame predicted from it; the
// frames after the next IDR picture decode. The stream is the test
// stream, I P B I P B in decoding order, without its first IDR picture.
func TestInterFramesTold(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", "avc.264"))
	if err != nil {
		t.Fatal(err)
	}
	// The first IDR slice is the NAL unit of type 5 after the SEI.
	at := bytes.Index(data, []byte{0, 0, 1, 0x65})
	end := bytes.Index(data[at+4:], []byte{0, 0, 1}) + at + 4
	if at < 0 || end < at+4 {
		t.Fatal("no IDR slice")
	}
	data = append(append([]byte(nil), data[:at]...), data[end:]...)
	want := []struct {
		typ            byte
		previous, next int
	}{{'B', -1, 2}, {'P', -1, 2}, {'I', 0, 0}, {'B', 2, -1}, {'P', 2, -1}}
	n := 0
	err = Decode(context.Background(), bytes.NewReader(data), int64(len(data)), func(f *Frame) error {
		w := want[f.Index]
		n++
		if f.Index >= 2 {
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
