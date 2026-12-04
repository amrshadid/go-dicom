package dataset_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// part2Frames is the codestreams a coded data set holds, each checked to
// declare Part 2 and nothing else in Rsiz.
func part2Frames(t *testing.T, ds *dataset.Dataset, frames int) {
	t.Helper()
	enc, err := ds.ExtractEncapsulatedFrames()
	if err != nil {
		t.Fatal(err)
	}
	if len(enc.Fragments) != frames {
		t.Fatalf("%d fragments for %d frames", len(enc.Fragments), frames)
	}
	for i, f := range enc.Fragments {
		if len(f) < 8 || binary.BigEndian.Uint16(f[6:]) != 0x8000 {
			t.Errorf("fragment %d does not declare Part 2 in Rsiz", i)
		}
	}
}

// TestCompressJPEG2000Part2IsLossless proves
// CompressJPEG2000Part2LosslessInPlace writes 1.2.840.10008.1.2.4.92 that
// decodes to the samples it was given, gray and RGB, one frame and several,
// each frame a Part 2 codestream of its own, an RGB image becoming YBR_RCT
// and nothing marked lossy.
func TestCompressJPEG2000Part2IsLossless(t *testing.T) {
	for _, c := range []struct {
		name                    string
		samples, frames, alloc  int
		stored                  int
		signed                  bool
		photometric, compressed string
	}{
		{"16-bit signed gray, three frames", 1, 3, 16, 12, true, "MONOCHROME2", "MONOCHROME2"},
		{"8-bit RGB", 3, 1, 8, 8, false, "RGB", "YBR_RCT"},
	} {
		ds, original := nativeImage(29, 23, c.samples, c.frames, c.alloc, c.stored, c.signed, c.photometric, 0)
		if err := ds.CompressJPEG2000Part2LosslessInPlace(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := ds.TransferSyntaxUID(); got != compress.JPEG2000Part2MCLossless {
			t.Errorf("%s: the transfer syntax is %s", c.name, got)
		}
		if got := textValue(t, ds, tagPhotometric); got != c.compressed {
			t.Errorf("%s: Photometric Interpretation %q, want %q", c.name, got, c.compressed)
		}
		if got := textValue(t, ds, tagLossy); got == "01" {
			t.Errorf("%s: marked lossy", c.name)
		}
		part2Frames(t, ds, c.frames)
		if err := ds.DecompressInPlace(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !bytes.Equal(storedPixels(t, ds)[:len(original)], original) {
			t.Errorf("%s: the samples changed", c.name)
		}
	}
}

// TestCompressJPEG2000Part2Lossy proves CompressJPEG2000Part2InPlace writes
// 1.2.840.10008.1.2.4.93 at the ratio asked, an RGB image becoming YBR_ICT,
// marked lossy with method ISO_15444_1, and that the transcode rule holds
// for it: Transcode codes into it only with a rate given, and not at all
// from pixels that were coded lossily before.
func TestCompressJPEG2000Part2Lossy(t *testing.T) {
	ds, _ := nativeImage(40, 36, 3, 2, 8, 8, false, "RGB", 0)
	if err := ds.CompressJPEG2000Part2InPlace(compress.JPEG2000Rate{Ratio: 8}); err != nil {
		t.Fatal(err)
	}
	if got := ds.TransferSyntaxUID(); got != compress.JPEG2000Part2MC {
		t.Errorf("the transfer syntax is %s", got)
	}
	if got := textValue(t, ds, tagPhotometric); got != "YBR_ICT" {
		t.Errorf("Photometric Interpretation %q, want YBR_ICT", got)
	}
	if got := textValue(t, ds, tagLossy); got != "01" {
		t.Errorf("Lossy Image Compression %q, want 01", got)
	}
	if got := textValue(t, ds, tag.New(0x0028, 0x2114)); got != "ISO_15444_1" {
		t.Errorf("Lossy Image Compression Method %q, want ISO_15444_1", got)
	}
	part2Frames(t, ds, 2)
	enc, _ := ds.ExtractEncapsulatedFrames()
	for i, f := range enc.Fragments {
		if len(f) > 40*36*3/8 {
			t.Errorf("frame %d is %d bytes, over the ratio of 8", i, len(f))
		}
	}
	if _, err := ds.DecodedPixelData(); err != nil {
		t.Fatal(err)
	}

	native, _ := nativeImage(64, 64, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	if _, err := native.Transcode(compress.JPEG2000Part2MC, dataset.TranscodeOptions{}); !errors.Is(err, dataset.ErrLossyNotAllowed) {
		t.Errorf("to .93 with nothing allowed: %v, want ErrLossyNotAllowed", err)
	}
	allowed := dataset.TranscodeOptions{JPEG2000Rate: compress.JPEG2000Rate{Ratio: 5}}
	if _, err := native.Transcode(compress.JPEG2000Part2MC, allowed); err != nil {
		t.Errorf("to .93 with a rate: %v", err)
	}
	for _, lossy := range []string{compress.JPEG2000Lossy, compress.JPEG2000Part2MC} {
		held := native.Clone()
		if err := held.CompressJPEG2000InPlace(compress.JPEG2000Rate{Ratio: 5}); err != nil {
			t.Fatal(err)
		}
		if lossy == compress.JPEG2000Part2MC {
			held = native.Clone()
			if err := held.CompressJPEG2000Part2InPlace(compress.JPEG2000Rate{Ratio: 5}); err != nil {
				t.Fatal(err)
			}
		}
		for _, target := range []string{compress.JPEG2000Part2MC, compress.JPEG2000Lossy} {
			if target == held.TransferSyntaxUID() {
				continue
			}
			if _, err := held.Transcode(target, allowed); !errors.Is(err, dataset.ErrLossyNotAllowed) {
				t.Errorf("%s pixels to %s: %v, want ErrLossyNotAllowed", lossy, target, err)
			}
		}
		if _, err := held.Transcode(compress.JPEG2000Part2MCLossless, dataset.TranscodeOptions{}); err != nil {
			t.Errorf("%s pixels to .92: %v", lossy, err)
		}
	}
}
