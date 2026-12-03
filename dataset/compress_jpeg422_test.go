package dataset_test

import (
	"bytes"
	"image"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestCompressJPEGBaseline422Color: a color image is coded with its chroma
// halved horizontally, says YBR_FULL_422 (PS3.5 8.2.1), records the loss,
// renders close to the original, and decompresses to YBR_FULL, chroma for
// every pixel.
func TestCompressJPEGBaseline422Color(t *testing.T) {
	ds, _ := smoothImage(3, 2, "RGB")
	before, err := ds.RenderFrame(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.CompressJPEGBaseline422InPlace(95); err != nil {
		t.Fatalf("CompressJPEGBaseline422InPlace: %v", err)
	}
	if got := ds.TransferSyntaxUID(); got != compress.JPEGBaseline {
		t.Errorf("transfer syntax %s", got)
	}
	if got := textAttr(ds, tag.New(0x0028, 0x0004)); got != "YBR_FULL_422" {
		t.Errorf("Photometric Interpretation is %q, want YBR_FULL_422", got)
	}
	if got := textAttr(ds, tag.New(0x0028, 0x2110)); got != "01" {
		t.Errorf("Lossy Image Compression is %q", got)
	}
	frame, err := ds.GetEncapsulatedFrame(1)
	if err != nil {
		t.Fatal(err)
	}
	if sof := bytes.Index(frame, []byte{0xFF, 0xC0}); sof < 0 || frame[sof+11] != 0x21 {
		t.Error("the frame is not coded 4:2:2")
	}
	after, err := ds.RenderFrame(0, nil)
	if err != nil {
		t.Fatalf("rendering the compressed image: %v", err)
	}
	if w := worst(before.(*image.NRGBA).Pix, after.(*image.NRGBA).Pix); w > 8 {
		t.Errorf("the compressed image renders %d levels away from the original", w)
	}
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if got := textAttr(ds, tag.New(0x0028, 0x0004)); got != "YBR_FULL" {
		t.Errorf("decompressed, Photometric Interpretation is %q", got)
	}
}

// TestCompressJPEGBaseline422LeavesGrayscaleAndDefaultsAlone: a grayscale
// image has no chroma to halve and is coded exactly as the full-resolution
// method codes it, and the table's JPEG Baseline coder writes 4:2:2 only
// when EncoderParams asks for it.
func TestCompressJPEGBaseline422LeavesGrayscaleAndDefaultsAlone(t *testing.T) {
	gray, _ := smoothImage(1, 1, "MONOCHROME2")
	full := gray.Clone()
	if err := gray.CompressJPEGBaseline422InPlace(80); err != nil {
		t.Fatal(err)
	}
	if err := full.CompressJPEGBaselineInPlace(80); err != nil {
		t.Fatal(err)
	}
	a, _ := gray.GetEncapsulatedFrame(0)
	b, _ := full.GetEncapsulatedFrame(0)
	if !bytes.Equal(a, b) || textAttr(gray, tag.New(0x0028, 0x0004)) != "MONOCHROME2" {
		t.Error("grayscale coded for 4:2:2 differs from grayscale coded at full resolution")
	}

	encoder, _ := dataset.PixelEncoderFor(compress.JPEGBaseline)
	for _, c := range []struct {
		params dataset.EncoderParams
		want   string
	}{
		{dataset.EncoderParams{JPEGQuality: 90}, "YBR_FULL"},
		{dataset.EncoderParams{JPEGQuality: 90, JPEGChroma422: true}, "YBR_FULL_422"},
	} {
		ds, _ := smoothImage(3, 1, "RGB")
		if err := encoder.EncodeInPlace(ds, c.params); err != nil {
			t.Fatal(err)
		}
		if got := textAttr(ds, tag.New(0x0028, 0x0004)); got != c.want {
			t.Errorf("%+v: Photometric Interpretation %q, want %q", c.params, got, c.want)
		}
	}
	// JPEG Extended has no 4:2:2 coder here, and the field leaves it alone.
	extended, _ := dataset.PixelEncoderFor(compress.JPEGExtended)
	ds, _ := smoothImage(3, 1, "RGB")
	if err := extended.EncodeInPlace(ds, dataset.EncoderParams{JPEGQuality: 90, JPEGChroma422: true}); err == nil {
		if got := textAttr(ds, tag.New(0x0028, 0x0004)); got == "YBR_FULL_422" {
			t.Error("JPEG Extended wrote 4:2:2")
		}
	}
}
