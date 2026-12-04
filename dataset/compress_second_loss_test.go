package dataset_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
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
