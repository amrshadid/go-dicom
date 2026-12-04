package compress_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// TestEncodeJPEGBaselineOutputIsUnchanged: the full-resolution coding is
// byte for byte what it was before 4:2:2 was added beside it.
func TestEncodeJPEGBaselineOutputIsUnchanged(t *testing.T) {
	for _, c := range []struct {
		width, height, components, quality int
		sha256                             string
	}{
		{19, 30, 3, 75, "d7be0d9ff908bff6356953f4a9977b67876155bdb520ca8e2ee1d6f4f74da5fd"},
		{37, 21, 1, 90, "289a2920e536583f0971a1324d59bebc4a1ddcb1a7b83d81687f9c5fee9bcb65"},
	} {
		stream, err := compress.EncodeJPEGBaseline(gradient(c.width, c.height, c.components), c.width, c.height, c.components, c.quality)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(stream)
		if got := hex.EncodeToString(sum[:]); got != c.sha256 {
			t.Errorf("%dx%d of %d components: sha256 %s, want %s", c.width, c.height, c.components, got, c.sha256)
		}
	}
}

// TestEncodeJPEGBaseline422SubsamplesChromaHorizontally: the stream says Y
// at 2x1 and Cb and Cr at 1x1, which another decoder reads as 4:2:2, at the
// image's size, odd widths and heights included, and the luminance comes
// back as closely as at full resolution while the chroma is averaged over
// each pair of pixels.
func TestEncodeJPEGBaseline422SubsamplesChromaHorizontally(t *testing.T) {
	for _, size := range [][2]int{{32, 16}, {19, 30}, {1, 1}, {17, 9}} {
		width, height := size[0], size[1]
		src := gradient(width, height, 3)
		stream, err := compress.EncodeJPEGBaseline422(src, width, height, 95)
		if err != nil {
			t.Fatalf("%dx%d: %v", width, height, err)
		}
		if len(stream)%2 != 0 {
			t.Errorf("%dx%d: %d bytes; a fragment is of even length", width, height, len(stream))
		}
		sof := bytes.Index(stream, []byte{0xFF, 0xC0})
		if sof < 0 {
			t.Fatalf("%dx%d: no SOF0", width, height)
		}
		if got := []byte{stream[sof+11], stream[sof+14], stream[sof+17]}; !bytes.Equal(got, []byte{0x21, 0x11, 0x11}) {
			t.Errorf("%dx%d: sampling factors % x, want 21 11 11", width, height, got)
		}
		img, err := jpeg.Decode(bytes.NewReader(stream))
		if err != nil {
			t.Fatalf("%dx%d: image/jpeg cannot decode it: %v", width, height, err)
		}
		ycc, ok := img.(*image.YCbCr)
		if !ok || ycc.SubsampleRatio != image.YCbCrSubsampleRatio422 {
			t.Fatalf("%dx%d: decoded as %T, not 4:2:2", width, height, img)
		}
		if b := img.Bounds(); b.Dx() != width || b.Dy() != height {
			t.Fatalf("decoded as %v, encoded %dx%d", b, width, height)
		}
		var luma, wantLuma, chroma, wantChroma []byte
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				luma = append(luma, ycc.Y[ycc.YOffset(x, y)])
				wantLuma = append(wantLuma, src[(y*width+x)*3])
			}
			for x := 0; x < width; x += 2 {
				right := min(x+1, width-1)
				for c := 1; c < 3; c++ {
					sample := ycc.Cb[ycc.COffset(x, y)]
					if c == 2 {
						sample = ycc.Cr[ycc.COffset(x, y)]
					}
					chroma = append(chroma, sample)
					pair := (int(src[(y*width+x)*3+c]) + int(src[(y*width+right)*3+c]) + 1) / 2
					wantChroma = append(wantChroma, byte(pair))
				}
			}
		}
		if p := psnr(wantLuma, luma); p < 38 {
			t.Errorf("%dx%d: luminance at %.1f dB", width, height, p)
		}
		if p := psnr(wantChroma, chroma); p < 30 {
			t.Errorf("%dx%d: chroma at %.1f dB against the average of each pair", width, height, p)
		}
	}
	if _, err := compress.EncodeJPEGBaseline422(gradient(4, 4, 3), 4, 4, 0); err == nil {
		t.Error("quality 0 was accepted")
	}
	if _, err := compress.EncodeJPEGBaseline422(gradient(4, 4, 3)[:40], 4, 4, 90); err == nil {
		t.Error("a short frame was accepted")
	}
}
