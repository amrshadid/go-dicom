package dataset_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestInPlaceCodersRefuseASecondLoss: the Compress…InPlace methods and
// EncodeInPlace refuse to code lossily pixel data that has been through a
// lossy coding already, with the error Transcode gives for it, and leave the
// data set as it was; a lossless coding of the same pixels is allowed.
func TestInPlaceCodersRefuseASecondLoss(t *testing.T) {
	ds, _ := nativeImage(32, 32, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	allowed := dataset.TranscodeOptions{JPEGQuality: 90, JPEG2000Rate: compress.JPEG2000Rate{Ratio: 5}, JPEGLSNear: 2}
	lossyHT, err := ds.Transcode(compress.HTJ2K, allowed)
	if err != nil {
		t.Fatalf("lossy HTJ2K: %v", err)
	}
	decoded, err := lossyHT.Transcode(compress.ExplicitVRLittleEndian, allowed)
	if err != nil {
		t.Fatalf("decoding: %v", err)
	}
	rate := compress.JPEG2000Rate{Ratio: 5}
	methods := map[string]func(*dataset.Dataset) error{
		"CompressJPEGBaselineInPlace":       func(d *dataset.Dataset) error { return d.CompressJPEGBaselineInPlace(90) },
		"CompressJPEGBaseline422InPlace":    func(d *dataset.Dataset) error { return d.CompressJPEGBaseline422InPlace(90) },
		"CompressJPEGExtendedInPlace":       func(d *dataset.Dataset) error { return d.CompressJPEGExtendedInPlace(90) },
		"CompressJPEGLSNearLosslessInPlace": func(d *dataset.Dataset) error { return d.CompressJPEGLSNearLosslessInPlace(2) },
		"CompressJPEG2000InPlace":           func(d *dataset.Dataset) error { return d.CompressJPEG2000InPlace(rate) },
		"CompressJPEG2000Part2InPlace":      func(d *dataset.Dataset) error { return d.CompressJPEG2000Part2InPlace(rate) },
	}
	for name, method := range methods {
		for source, held := range map[string]*dataset.Dataset{"lossy HTJ2K": lossyHT, "decoded lossy": decoded} {
			d := held.Clone()
			before := storedPixels(t, d)
			err := method(d)
			if !errors.Is(err, dataset.ErrLossyNotAllowed) {
				t.Errorf("%s on %s pixels: %v, want ErrLossyNotAllowed", name, source, err)
				continue
			}
			if d.TransferSyntaxUID() != held.TransferSyntaxUID() || !bytes.Equal(storedPixels(t, d), before) {
				t.Errorf("%s on %s pixels: the data set was changed", name, source)
			}
		}
	}
	lossyJ2K, err := ds.Transcode(compress.JPEG2000Lossy, allowed)
	if err != nil {
		t.Fatalf("lossy JPEG 2000: %v", err)
	}
	if err := lossyJ2K.Clone().CompressHTJ2KInPlace(rate); !errors.Is(err, dataset.ErrLossyNotAllowed) {
		t.Errorf("CompressHTJ2KInPlace on lossy JPEG 2000: %v, want ErrLossyNotAllowed", err)
	}

	params := dataset.EncoderParams{JPEGQuality: 90, JPEGLSNear: 2, JPEG2000Rate: rate}
	for _, e := range dataset.PixelEncoders() {
		err := e.EncodeInPlace(decoded.Clone(), params)
		switch {
		case e.Loses(params) && !errors.Is(err, dataset.ErrLossyNotAllowed):
			t.Errorf("EncodeInPlace %s on lossy pixels: %v, want ErrLossyNotAllowed", e.Name, err)
		case !e.Loses(params) && err != nil:
			t.Errorf("EncodeInPlace %s (lossless) on lossy pixels: %v", e.Name, err)
		}
	}
	// NEAR 0 is lossless, and allowed.
	if err := decoded.Clone().CompressJPEGLSNearLosslessInPlace(0); err != nil {
		t.Errorf("JPEG-LS Near-Lossless at NEAR 0 on lossy pixels: %v", err)
	}
}

// TestEncodeInPlaceAllowsAFurtherLossWhenAsked: a lossy image decoded,
// changed and coded again in its own syntax, as blanking burned-in text
// does (PS3.15 E.1), is coded when EncoderParams.AllowFurtherLoss is set.
// The result keeps Lossy Image Compression 01 and lists both codings in
// Lossy Image Compression Ratio and Method, the earlier one first (PS3.3
// C.7.6.1.1.5). Without the field the same call is refused.
func TestEncodeInPlaceAllowsAFurtherLossWhenAsked(t *testing.T) {
	ds, _ := nativeImage(32, 32, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	rate := compress.JPEG2000Rate{Ratio: 5}
	params := dataset.EncoderParams{JPEGQuality: 90, JPEGLSNear: 2, JPEG2000Rate: rate}
	method := map[string]string{
		"1.2.840.10008.1.2.4.50": "ISO_10918_1",
		"1.2.840.10008.1.2.4.51": "ISO_10918_1",
		"1.2.840.10008.1.2.4.81": "ISO_14495_1",
		compress.JPEG2000Lossy:   "ISO_15444_1",
		compress.JPEG2000Part2MC: "ISO_15444_1",
		compress.HTJ2K:           "ISO_15444_15",
	}
	for _, e := range dataset.PixelEncoders() {
		if !e.Loses(params) {
			continue
		}
		want, ok := method[e.UID]
		if !ok {
			t.Errorf("%s: no expected method in this test", e.Name)
			continue
		}
		// The first loss, then decoded as a de-identifier decodes it.
		d := ds.Clone()
		if err := e.EncodeInPlace(d, params); err != nil {
			t.Fatalf("%s, first coding: %v", e.Name, err)
		}
		if err := d.DecompressInPlace(); err != nil {
			t.Fatalf("%s, decoding: %v", e.Name, err)
		}
		if err := e.EncodeInPlace(d.Clone(), params); !errors.Is(err, dataset.ErrLossyNotAllowed) {
			t.Errorf("%s without AllowFurtherLoss: %v, want ErrLossyNotAllowed", e.Name, err)
		}
		allow := params
		allow.AllowFurtherLoss = true
		if err := e.EncodeInPlace(d, allow); err != nil {
			t.Errorf("%s with AllowFurtherLoss: %v", e.Name, err)
			continue
		}
		if d.TransferSyntaxUID() != e.UID {
			t.Errorf("%s: syntax %s after the second coding", e.Name, d.TransferSyntaxUID())
		}
		if got := textValue(t, d, tag.New(0x0028, 0x2110)); got != "01" {
			t.Errorf("%s: Lossy Image Compression %q, want 01", e.Name, got)
		}
		if got := textValue(t, d, tag.New(0x0028, 0x2114)); got != want+`\`+want {
			t.Errorf("%s: Lossy Image Compression Method %q, want both codings", e.Name, got)
		}
		if ratios := strings.Split(textValue(t, d, tag.New(0x0028, 0x2112)), `\`); len(ratios) != 2 {
			t.Errorf("%s: Lossy Image Compression Ratio %v, want two values", e.Name, ratios)
		}
	}
}
