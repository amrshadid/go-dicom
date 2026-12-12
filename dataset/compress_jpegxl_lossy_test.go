package dataset_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// CompressJPEGXLInPlace promises a gray sample back within half the
// quantization step of its distance, a color one within two steps, and
// every sample exactly when the step is 1. Each test compresses,
// decompresses and measures; that djxl reads the codestreams is shown in
// package compress/jpegxl.

const syntaxJPEGXL = "1.2.840.10008.1.2.4.112"

// TestCompressJPEGXLIsWithinTheStep covers 8, 12 and 16 bits, gray and RGB,
// several frames and one pixel, at distances 0, 0.4, 1 and 3: every sample
// within its bound, the syntax .112, and the lossy mark, ratio and method
// set exactly when the step is above 1.
func TestCompressJPEGXLIsWithinTheStep(t *testing.T) {
	cases := []struct {
		name                           string
		columns, rows, samples, frames int
		allocated, stored              int
		photometric                    string
	}{
		{"8-bit gray", 33, 17, 1, 1, 8, 8, "MONOCHROME2"},
		{"12-bit gray in 16", 64, 64, 1, 1, 16, 12, "MONOCHROME2"},
		{"16-bit gray", 40, 30, 1, 1, 16, 16, "MONOCHROME1"},
		{"8-bit stored in 16", 21, 19, 1, 1, 16, 8, "MONOCHROME2"},
		{"three frames", 20, 30, 1, 3, 16, 12, "MONOCHROME2"},
		{"8-bit RGB", 31, 29, 3, 1, 8, 8, "RGB"},
		{"one pixel", 1, 1, 1, 1, 16, 16, "MONOCHROME2"},
	}
	for _, distance := range []float64{0, 0.4, 1, 3} {
		for _, c := range cases {
			ds, original := nativeImage(c.columns, c.rows, c.samples, c.frames, c.allocated, c.stored,
				false, c.photometric, 0)
			if err := ds.CompressJPEGXLInPlace(distance); err != nil {
				t.Fatalf("%s, distance %v: %v", c.name, distance, err)
			}
			if got := ds.TransferSyntaxUID(); got != syntaxJPEGXL {
				t.Errorf("%s, distance %v: the syntax is %s", c.name, distance, got)
			}
			// The depth coded: Bits Stored, and no less than 9 in two bytes.
			depth := c.stored
			if c.allocated == 16 {
				depth = max(depth, 9)
			}
			step := jpegxl.LossyOptions{Distance: distance}.Step(depth)
			bound := step / 2
			if c.samples == 3 {
				bound = 2 * step
			}
			lossy := step > 1
			if got := textValue(t, ds, tag.New(0x0028, 0x2110)) == "01"; got != lossy {
				t.Errorf("%s, distance %v: Lossy Image Compression 01 is %v, want %v", c.name, distance, got, lossy)
			}
			if lossy {
				if got := textValue(t, ds, tag.New(0x0028, 0x2114)); got != "ISO_18181_1" {
					t.Errorf("%s, distance %v: the method is %q", c.name, distance, got)
				}
				if got := textValue(t, ds, tag.New(0x0028, 0x2112)); got == "" {
					t.Errorf("%s, distance %v: no ratio recorded", c.name, distance)
				}
			} else if ds.Contains(tag.New(0x0028, 0x2114)) {
				t.Errorf("%s, distance %v: a lossless coding recorded a method", c.name, distance)
			}
			if err := ds.DecompressInPlace(); err != nil {
				t.Fatalf("%s, distance %v: decompress: %v", c.name, distance, err)
			}
			if worst := worstDifference(storedPixels(t, ds), original, c.allocated); worst > bound {
				t.Errorf("%s, distance %v: a sample is off by %d, more than %d (step %d)",
					c.name, distance, worst, bound, step)
			}
		}
	}
}

// TestCompressJPEGXLRefusals: a distance out of range, a signed image coded
// with loss, and a second loss are refused and change nothing; a signed
// image at distance 0, and a second loss with AllowFurtherLoss, are coded.
func TestCompressJPEGXLRefusals(t *testing.T) {
	for _, distance := range []float64{-1, 26, math.NaN(), math.Inf(1)} {
		ds, _ := nativeImage(8, 8, 1, 1, 8, 8, false, "MONOCHROME2", 0)
		if err := ds.CompressJPEGXLInPlace(distance); err == nil || !strings.Contains(err.Error(), "0 to 25") {
			t.Errorf("distance %v: %v, want a refusal naming the range", distance, err)
		}
	}

	signed, original := nativeImage(16, 16, 1, 1, 16, 12, true, "MONOCHROME2", 0)
	if err := signed.CompressJPEGXLInPlace(1); err == nil || !strings.Contains(err.Error(), "only losslessly") {
		t.Errorf("a signed image at distance 1: %v", err)
	}
	if signed.TransferSyntaxUID() != "1.2.840.10008.1.2.1" {
		t.Error("a refused coding changed the syntax")
	}
	if err := signed.CompressJPEGXLInPlace(0); err != nil {
		t.Fatalf("a signed image at distance 0: %v", err)
	}
	if err := signed.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if worst := worstDifference(storedPixels(t, signed), original, 16); worst != 0 {
		t.Errorf("a signed image at distance 0 came back off by %d", worst)
	}

	ds, _ := nativeImage(16, 16, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	if err := ds.CompressJPEGXLInPlace(2); err != nil {
		t.Fatal(err)
	}
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if err := ds.CompressJPEGXLInPlace(2); !errors.Is(err, dataset.ErrLossyNotAllowed) {
		t.Errorf("a second loss: %v, want ErrLossyNotAllowed", err)
	}
	if err := ds.CompressJPEGXLInPlace(0); err != nil {
		t.Errorf("a lossless coding of lossy pixels: %v", err)
	}
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	encoder, _ := dataset.PixelEncoderFor(syntaxJPEGXL)
	if err := encoder.EncodeInPlace(ds, dataset.EncoderParams{JPEGXLDistance: 2, AllowFurtherLoss: true}); err != nil {
		t.Fatalf("a second loss allowed: %v", err)
	}
	if got := textValue(t, ds, tag.New(0x0028, 0x2114)); got != `ISO_18181_1\ISO_18181_1` {
		t.Errorf("the methods are %q, want both losses", got)
	}
}

// TestTranscodeJPEGXL: Transcode codes .112 losslessly when no distance is
// given, as JPEG-LS Near-Lossless at NEAR 0, and with loss when one is.
func TestTranscodeJPEGXL(t *testing.T) {
	ds, original := nativeImage(16, 16, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	out, err := ds.Transcode(syntaxJPEGXL, dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Contains(tag.New(0x0028, 0x2110)) {
		t.Error("a lossless transcode recorded a loss")
	}
	back, err := out.Transcode("1.2.840.10008.1.2.1", dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if worst := worstDifference(storedPixels(t, back), original, 8); worst != 0 {
		t.Errorf("distance 0 came back off by %d", worst)
	}
	lossy, err := ds.Transcode(syntaxJPEGXL, dataset.TranscodeOptions{JPEGXLDistance: 1})
	if err != nil {
		t.Fatal(err)
	}
	if textValue(t, lossy, tag.New(0x0028, 0x2110)) != "01" {
		t.Error("a lossy transcode did not record the loss")
	}
	if _, err := lossy.Transcode(syntaxJPEGXL, dataset.TranscodeOptions{}); err != nil {
		t.Errorf("the same syntax again: %v", err)
	}
	decoded, err := lossy.Transcode("1.2.840.10008.1.2.1", dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decoded.Transcode(syntaxJPEGXL, dataset.TranscodeOptions{JPEGXLDistance: 1}); !errors.Is(err, dataset.ErrLossyNotAllowed) {
		t.Errorf("a second loss by Transcode: %v, want ErrLossyNotAllowed", err)
	}
}
