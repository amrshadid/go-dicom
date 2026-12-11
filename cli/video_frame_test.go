package cli

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/testvideo"
)

// TestConvertFrameOfMPEG2: convert --frame N writes frame N of an MPEG-2
// video as a picture, its pixels the decoded frame's.
func TestConvertFrameOfMPEG2(t *testing.T) {
	in := videoFile(t, "mpeg2.ts", testvideo.MPEG2MPML)
	ds := testvideo.Instance(t, "1.2.3.71", testvideo.MPEG2MPML, testvideo.Stream(t, "mpeg2.ts"), 3)
	px, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "frame.png")
	if err := NewConvertCommand().Execute([]string{in, out, "--frame", "5"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	frame := px[4*64*48*3:]
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			o := (y*64 + x) * 3
			if byte(r>>8) != frame[o] || byte(g>>8) != frame[o+1] || byte(bl>>8) != frame[o+2] {
				t.Fatalf("pixel %d,%d is %v, want %v", x, y, img.At(x, y), frame[o:o+3])
			}
		}
	}
	if err := NewConvertCommand().Execute([]string{in, filepath.Join(t.TempDir(), "f.png"), "--frame", "7"}); err == nil {
		t.Error("frame 7 of 6: no error")
	}
}
