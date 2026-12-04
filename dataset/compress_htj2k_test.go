package dataset_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpeg2000"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The HTJ2K coders through the data set: the lossless ones return every
// sample, through the table as the re-encoding of an archived image would
// call them, and each frame is the codestream its syntax asks for.

// TestCompressHTJ2KLosslessIsLossless: the images of
// TestCompressJPEG2000IsLossless come back exactly under .201 and .202,
// RGB as YBR_RCT, and each frame is an HT codestream, in RPCL order with a
// tile-part for each resolution under .202.
func TestCompressHTJ2KLosslessIsLossless(t *testing.T) {
	cases := []struct {
		name                           string
		columns, rows, samples, frames int
		allocated, stored              int
		signed                         bool
		photometric, compressedAs      string
	}{
		{"8-bit gray", 33, 17, 1, 1, 8, 8, false, "MONOCHROME2", "MONOCHROME2"},
		{"12-bit gray in 16", 64, 64, 1, 1, 16, 12, false, "MONOCHROME2", "MONOCHROME2"},
		{"16-bit signed gray", 50, 70, 1, 1, 16, 16, true, "MONOCHROME2", "MONOCHROME2"},
		{"three frames of 16-bit gray", 20, 30, 1, 3, 16, 16, false, "MONOCHROME2", "MONOCHROME2"},
		{"two frames of 8-bit RGB", 16, 16, 3, 2, 8, 8, false, "RGB", "YBR_RCT"},
		{"palette indexes", 16, 16, 1, 1, 8, 8, false, "PALETTE COLOR", "PALETTE COLOR"},
		{"one pixel", 1, 1, 1, 1, 16, 16, false, "MONOCHROME2", "MONOCHROME2"},
	}
	for _, syntax := range []string{compress.HTJ2KLossless, compress.HTJ2KLosslessRPCL} {
		encoder, ok := dataset.PixelEncoderFor(syntax)
		if !ok {
			t.Fatalf("no encoder for %s", syntax)
		}
		for _, c := range cases {
			t.Run(encoder.Name+"/"+c.name, func(t *testing.T) {
				ds, original := nativeImage(c.columns, c.rows, c.samples, c.frames, c.allocated, c.stored,
					c.signed, c.photometric, 0)
				if err := encoder.EncodeInPlace(ds, dataset.EncoderParams{}); err != nil {
					t.Fatal(err)
				}
				if got := ds.TransferSyntaxUID(); got != syntax {
					t.Errorf("the transfer syntax is %s", got)
				}
				if got := textValue(t, ds, tagPhotometric); got != c.compressedAs {
					t.Errorf("Photometric Interpretation is %q, want %q", got, c.compressedAs)
				}
				if ds.Contains(tagLossy) {
					t.Error("a lossless compression set Lossy Image Compression")
				}
				for f := 0; f < c.frames; f++ {
					frame, err := ds.GetEncapsulatedFrame(f)
					if err != nil {
						t.Fatal(err)
					}
					checkHTFrame(t, frame, syntax == compress.HTJ2KLosslessRPCL)
				}
				if err := ds.DecompressInPlace(); err != nil {
					t.Fatalf("decompress: %v", err)
				}
				got := storedPixels(t, ds)
				if len(got) < len(original) || len(got) > len(original)+1 || !bytes.Equal(got[:len(original)], original) {
					t.Error("the pixels did not come back as they were")
				}
				if got := textValue(t, ds, tagPhotometric); got != c.photometric {
					t.Errorf("decoded, Photometric Interpretation is %q, was %q", got, c.photometric)
				}
			})
		}
	}
}

// checkHTFrame requires a frame to be an HT codestream, reversible, and in
// RPCL order with one tile-part for each resolution when rpcl is set.
func checkHTFrame(t *testing.T, frame []byte, rpcl bool) {
	t.Helper()
	c, err := jpeg2000.ParseCodestream(frame)
	if err != nil {
		t.Fatal(err)
	}
	if c.Coding.BlockStyle&jpeg2000.BlockStyleHT == 0 || !c.HasHTCapabilities {
		t.Errorf("block style 0x%02X, CAP %v: not an HT codestream", c.Coding.BlockStyle, c.HasHTCapabilities)
	}
	if rpcl && (c.Coding.Progression != jpeg2000.ProgressionRPCL || len(c.TileParts) != c.Coding.Levels+1) {
		t.Errorf("progression %d in %d tile-parts for %d levels, want RPCL with one for each resolution",
			c.Coding.Progression, len(c.TileParts), c.Coding.Levels)
	}
}

// TestCompressHTJ2KMeetsTheRate: lossy HTJ2K at a ratio and at a PSNR, the
// data set recording the loss with method ISO_15444_15, and a signed CT
// keeping its sign.
func TestCompressHTJ2KMeetsTheRate(t *testing.T) {
	ds, original := smoothSigned(128, 96)
	if err := ds.CompressHTJ2KInPlace(compress.JPEG2000Rate{Ratio: 12}); err != nil {
		t.Fatal(err)
	}
	if got := ds.TransferSyntaxUID(); got != compress.HTJ2K {
		t.Errorf("the syntax is %s", got)
	}
	if got := textValue(t, ds, tagLossy); got != "01" {
		t.Errorf("Lossy Image Compression is %q", got)
	}
	if got := textValue(t, ds, tag.New(0x0028, 0x2114)); got != "ISO_15444_15" {
		t.Errorf("the method is %q", got)
	}
	frame, err := ds.GetEncapsulatedFrame(0)
	if err != nil {
		t.Fatal(err)
	}
	checkHTFrame(t, frame, false)
	if len(frame) > 128*96*2/12 {
		t.Errorf("a frame of %d bytes at 12:1 of %d", len(frame), 128*96*2)
	}
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if p := signedPSNR(original, storedPixels(t, ds)); p < 55 {
		t.Errorf("a smooth CT at 12:1 came back at %.1f dB", p)
	}

	byPSNR, original := smoothFieldJ2K(96, 80, 3, 8, 8, "RGB", 0)
	if err := byPSNR.CompressHTJ2KInPlace(compress.JPEG2000Rate{PSNR: 44}); err != nil {
		t.Fatal(err)
	}
	if got := textValue(t, byPSNR, tagPhotometric); got != "YBR_ICT" {
		t.Errorf("Photometric Interpretation is %q, want YBR_ICT", got)
	}
	if err := byPSNR.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if p := fieldPSNR(original, storedPixels(t, byPSNR), 8, 8); p < 44 {
		t.Errorf("asked for 44 dB, decoded %.2f dB", p)
	}
}
