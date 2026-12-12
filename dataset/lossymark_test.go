package dataset_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// tagLossyMethod is Lossy Image Compression Method (0028,2114).
var tagLossyMethod = tag.New(0x0028, 0x2114)

// TestMarkLossyCompression: a lossy syntax marks (0028,2110) "01" and adds
// its method when none is there; a lossless syntax, a stream that says it is
// lossless, and a data set marked already are left alone.
func TestMarkLossyCompression(t *testing.T) {
	for _, c := range []struct {
		name, syntax, stream string
		before, method       string
		changed              bool
		wantLossy, wantMeth  string
	}{
		{"JPEG Baseline", compress.JPEGBaseline, "", "", "", true, "01", "ISO_10918_1"},
		{"JPEG-LS near", compress.JPEGLSNearLossless, compress.JPEGLSNearLossless, "", "", true, "01", "ISO_14495_1"},
		{"HTJ2K", compress.HTJ2K, "", "00", "", true, "01", "ISO_15444_15"},
		{"method kept", compress.JPEG2000Lossy, "", "", "ISO_10918_1", true, "01", "ISO_10918_1"},
		{"lossless syntax", compress.RLELossless, "", "", "", false, "", ""},
		{"lossless stream", compress.JPEG2000Lossy, compress.JPEG2000Lossless, "", "", false, "", ""},
		{"marked already", compress.JPEGBaseline, "", "01", "", false, "01", ""},
		{"native", "1.2.840.10008.1.2.1", "", "", "", false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ds := dataset.NewDataset()
			if c.before != "" {
				_ = ds.Add(dataelem.NewDataElement(tagLossy, dataelem.CS, []byte(c.before)))
			}
			if c.method != "" {
				_ = ds.Add(dataelem.NewDataElement(tagLossyMethod, dataelem.CS, []byte(c.method+" ")))
			}
			if got := ds.MarkLossyCompression(c.syntax, c.stream); got != c.changed {
				t.Errorf("changed %v, want %v", got, c.changed)
			}
			if got := textValue(t, ds, tagLossy); got != c.wantLossy {
				t.Errorf("(0028,2110) %q, want %q", got, c.wantLossy)
			}
			if got := textValue(t, ds, tagLossyMethod); got != c.wantMeth {
				t.Errorf("(0028,2114) %q, want %q", got, c.wantMeth)
			}
			// The value as written: a CS is padded with a space, not a NUL
			// (PS3.5 6.2); ISO_10918_1 is odd in length.
			if e, ok := ds.Get(tagLossyMethod); ok {
				if raw, _ := e.GetValue().([]byte); bytes.IndexByte(raw, 0) >= 0 {
					t.Errorf("(0028,2114) %q is padded with a NUL", raw)
				}
			}
		})
	}
}

// TestTranscodeFromLossyMarksTheLoss: an image held in JPEG Baseline with no
// (0028,2110), decoded to a native syntax or coded again losslessly, says it
// has been lossy compressed (PS3.3 C.7.6.1.1.5); one held lossless does not.
func TestTranscodeFromLossyMarksTheLoss(t *testing.T) {
	ds, _ := nativeImage(16, 16, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	if err := ds.CompressJPEGBaselineInPlace(90); err != nil {
		t.Fatal(err)
	}
	ds.Remove(tagLossy)
	ds.Remove(tagLossyMethod)
	ds.Remove(tag.New(0x0028, 0x2112))
	for _, target := range []string{"1.2.840.10008.1.2.1", "1.2.840.10008.1.2", compress.RLELossless} {
		out, err := ds.Transcode(target, dataset.TranscodeOptions{})
		if err != nil {
			t.Fatalf("to %s: %v", target, err)
		}
		if textValue(t, out, tagLossy) != "01" || textValue(t, out, tagLossyMethod) != "ISO_10918_1" {
			t.Errorf("to %s: (0028,2110) %q, (0028,2114) %q; want 01, ISO_10918_1", target,
				textValue(t, out, tagLossy), textValue(t, out, tagLossyMethod))
		}
	}
	if ds.Contains(tagLossy) {
		t.Error("Transcode changed the data set it was given")
	}

	// A JPEG 2000 syntax that may be lossy, holding a reversible stream.
	reversible, _ := nativeImage(16, 16, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	if err := reversible.CompressJPEG2000LosslessInPlace(); err != nil {
		t.Fatal(err)
	}
	reversible.SetTransferSyntaxUID(compress.JPEG2000Lossy)
	out, err := reversible.Transcode("1.2.840.10008.1.2.1", dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Contains(tagLossy) {
		t.Errorf("a reversible stream in .91 was marked %q", textValue(t, out, tagLossy))
	}
}
