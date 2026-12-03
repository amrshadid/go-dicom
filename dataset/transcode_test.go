package dataset_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// TestTranscodeLosslessRoundTrips proves Transcode moves an image between
// every pair of kinds of syntax, native to native, native to compressed,
// compressed to compressed and compressed to native, each a copy that
// leaves the original as it was and whose pixels decode to the original's.
func TestTranscodeLosslessRoundTrips(t *testing.T) {
	native := []string{compress.ImplicitVRLittleEndian, compress.ExplicitVRLittleEndian,
		compress.ExplicitVRBigEndian, compress.DeflatedExplicitVRLittleEnd}
	compressed := []string{compress.RLELossless, compress.JPEGLSLossless, compress.JPEG2000Lossless,
		compress.JPEGLosslessNonHierarch, compress.DeflatedImageFrameCompression}
	for _, gray := range []bool{true, false} {
		samples, photometric := 1, "MONOCHROME2"
		if !gray {
			samples, photometric = 3, "RGB"
		}
		ds, original := nativeImage(21, 13, samples, 2, 8, 8, false, photometric, 0)
		for _, first := range append(append([]string(nil), native...), compressed...) {
			step, err := ds.Transcode(first, dataset.TranscodeOptions{})
			if err != nil {
				t.Fatalf("%s to %s: %v", photometric, first, err)
			}
			if step.TransferSyntaxUID() != first {
				t.Errorf("to %s: the copy records %s", first, step.TransferSyntaxUID())
			}
			if ds.TransferSyntaxUID() != compress.ExplicitVRLittleEndian || !bytes.Equal(storedPixels(t, ds), original) {
				t.Fatalf("to %s: the original was changed", first)
			}
			for _, second := range append(append([]string(nil), compressed...), native...) {
				back, err := step.Transcode(second, dataset.TranscodeOptions{})
				if err != nil {
					t.Fatalf("%s: %s to %s: %v", photometric, first, second, err)
				}
				decoded, err := back.Transcode(compress.ExplicitVRLittleEndian, dataset.TranscodeOptions{})
				if err != nil {
					t.Fatalf("%s: %s to %s and back: %v", photometric, first, second, err)
				}
				if !bytes.Equal(storedPixels(t, decoded), original) {
					t.Errorf("%s: %s to %s: the pixels decode to something else", photometric, first, second)
				}
			}
		}
	}
}

// TestTranscodeLossyOnlyWhenAllowed: a lossy syntax is refused with
// ErrLossyNotAllowed unless its option is given, and pixel data that has been
// through a lossy coding is never coded lossily again, whatever is given;
// it may be decoded, or coded again losslessly.
func TestTranscodeLossyOnlyWhenAllowed(t *testing.T) {
	ds, _ := nativeImage(32, 32, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	allowed := dataset.TranscodeOptions{JPEGQuality: 90, JPEG2000Rate: compress.JPEG2000Rate{Ratio: 5}, JPEGLSNear: 2}

	for _, syntax := range []string{compress.JPEGBaseline, compress.JPEGExtended, compress.JPEG2000Lossy, compress.HTJ2K} {
		_, err := ds.Transcode(syntax, dataset.TranscodeOptions{})
		if !errors.Is(err, dataset.ErrLossyNotAllowed) || errors.Is(err, dataset.ErrNoEncoder) {
			t.Errorf("%s with nothing allowed: %v, want ErrLossyNotAllowed", syntax, err)
		}
	}
	// JPEG-LS Near-Lossless at NEAR 0 is lossless, and needs nothing.
	if _, err := ds.Transcode(compress.JPEGLSNearLossless, dataset.TranscodeOptions{}); err != nil {
		t.Errorf("JPEG-LS Near-Lossless at NEAR 0: %v", err)
	}

	lossy, err := ds.Transcode(compress.JPEGBaseline, allowed)
	if err != nil {
		t.Fatalf("JPEG Baseline allowed: %v", err)
	}
	if got := textValue(t, lossy, tag.New(0x0028, 0x2110)); got != "01" {
		t.Errorf("the lossy copy's Lossy Image Compression is %q", got)
	}
	if textValue(t, ds, tag.New(0x0028, 0x2110)) != "" {
		t.Error("the original was marked lossy")
	}
	for _, syntax := range []string{compress.JPEGExtended, compress.JPEG2000Lossy, compress.HTJ2K, compress.JPEGLSNearLossless} {
		if _, err := lossy.Transcode(syntax, allowed); !errors.Is(err, dataset.ErrLossyNotAllowed) {
			t.Errorf("lossy pixels to %s: %v, want ErrLossyNotAllowed", syntax, err)
		}
	}
	// Decoded, the pixels are still lossy: (0028,2110) says so.
	decoded, err := lossy.Transcode(compress.ExplicitVRLittleEndian, allowed)
	if err != nil {
		t.Fatalf("decoding lossy pixels: %v", err)
	}
	if _, err := decoded.Transcode(compress.JPEGBaseline, allowed); !errors.Is(err, dataset.ErrLossyNotAllowed) {
		t.Errorf("decoded lossy pixels to JPEG Baseline: %v, want ErrLossyNotAllowed", err)
	}
	for _, syntax := range []string{compress.RLELossless, compress.JPEGLSNearLossless, compress.JPEG2000Lossless} {
		again, err := lossy.Transcode(syntax, dataset.TranscodeOptions{})
		if err != nil {
			t.Errorf("lossy pixels coded again losslessly as %s: %v", syntax, err)
			continue
		}
		if got := textValue(t, again, tag.New(0x0028, 0x2110)); got != "01" {
			t.Errorf("%s: Lossy Image Compression %q, want it kept", syntax, got)
		}
	}
}

// TestTranscodeRefusals: a syntax with no coder is ErrNoEncoder, pixel data
// in a syntax not decoded is ErrUndecodedSyntax, and a data set with no
// pixel data changes only its syntax.
func TestTranscodeRefusals(t *testing.T) {
	ds, _ := nativeImage(8, 8, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	for _, syntax := range []string{"1.2.840.10008.1.2.4.112", "1.2.840.10008.1.2.4.110", "1.2.3.4"} {
		_, err := ds.Transcode(syntax, dataset.TranscodeOptions{})
		if !errors.Is(err, dataset.ErrNoEncoder) || errors.Is(err, dataset.ErrLossyNotAllowed) {
			t.Errorf("to %s: %v, want ErrNoEncoder", syntax, err)
		}
	}
	if _, err := ds.Transcode("", dataset.TranscodeOptions{}); err == nil {
		t.Error("no target syntax was accepted")
	}

	multi := ds.Clone()
	multi.SetTransferSyntaxUID("1.2.840.10008.1.2.4.92")
	_ = multi.SetValue(tagPixels, encapsulatedOne([]byte{0xFF, 0x4F, 0xFF, 0x51}))
	for _, target := range []string{compress.ExplicitVRLittleEndian, compress.RLELossless} {
		if _, err := multi.Transcode(target, dataset.TranscodeOptions{}); !errors.Is(err, dataset.ErrUndecodedSyntax) {
			t.Errorf("JPEG 2000 Part 2 to %s: %v, want ErrUndecodedSyntax", target, err)
		}
	}

	report := dataset.NewDataset()
	report.SetTransferSyntaxUID(compress.ExplicitVRLittleEndian)
	_ = report.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.88.11\x00")))
	for _, target := range []string{compress.RLELossless, compress.ExplicitVRBigEndian} {
		out, err := report.Transcode(target, dataset.TranscodeOptions{})
		if err != nil || out.TransferSyntaxUID() != target || textValue(t, out, tag.New(0x0008, 0x0016)) != textValue(t, report, tag.New(0x0008, 0x0016)) {
			t.Errorf("a data set with no pixel data to %s: %v", target, err)
		}
	}
}

// encapsulatedOne is an encapsulated Pixel Data value of one fragment, with
// an empty Basic Offset Table, as the reader holds it.
func encapsulatedOne(fragment []byte) []byte {
	item := func(value []byte) []byte {
		b := binary.LittleEndian.AppendUint16(nil, 0xFFFE)
		b = binary.LittleEndian.AppendUint16(b, 0xE000)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(value)))
		return append(b, value...)
	}
	return append(item(nil), item(fragment)...)
}

// TestTranscodeAgainstPydicom transcodes pydicom's corpus images into each
// lossless syntax and back, and checks the samples against pydicom's own
// decode of the file (pydicomPixelExpectations), not just against this
// library's.
func TestTranscodeAgainstPydicom(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	expected := map[string]pydicomPixels{}
	for _, e := range pydicomPixelExpectations {
		expected[e.file] = e
	}
	targets := []string{compress.RLELossless, compress.JPEGLSLossless, compress.JPEG2000Lossless,
		compress.HTJ2KLossless, compress.JPEGLosslessNonHierarch, compress.DeflatedImageFrameCompression,
		compress.ExplicitVRBigEndian, compress.ImplicitVRLittleEndian}
	for _, name := range []string{"MR_small.dcm", "MR_small_bigendian.dcm", "MR_small_RLE.dcm",
		"MR_small_jp2klossless.dcm", "MR_small_jpeg_ls_lossless.dcm", "SC_rgb_rle.dcm", "SC_rgb_small_odd.dcm",
		"CT_small.dcm", "rtdose_rle_1frame.dcm"} {
		want, ok := expected[name]
		if !ok || want.digest == "" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join(dir, name))
			if err != nil {
				t.Skipf("%s is not in this corpus", name)
			}
			defer func() { _ = f.Close() }()
			df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
			if err != nil {
				t.Fatal(err)
			}
			ds := df.GetDataset()
			for _, target := range targets {
				if info, _ := ds.GetPixelDataInfo(); info != nil && info.BitsAllocated == 32 &&
					target != compress.RLELossless && target != compress.DeflatedImageFrameCompression &&
					compress.IsEncapsulated(target) {
					// JPEG-LS, JPEG 2000 and lossless JPEG are written for 8
					// and 16 bits allocated only.
					continue
				}
				out, err := ds.Transcode(target, dataset.TranscodeOptions{})
				if err != nil {
					t.Errorf("to %s: %v", target, err)
					continue
				}
				if got := sampleDigest(t, out); got != want.digest {
					t.Errorf("to %s: samples digest %s, pydicom's %s", target, got, want.digest)
				}
			}
		})
	}
}

// sampleDigest is the digest pydicomPixelExpectations holds, of a data set's
// decoded samples.
func sampleDigest(t *testing.T, ds *dataset.Dataset) string {
	t.Helper()
	arr, err := ds.PixelArrayBySample()
	if err != nil {
		t.Fatalf("decoding: %v", err)
	}
	samples, width, _ := flattenSamples(arr)
	buf := make([]byte, 8)
	digest := sha256.New()
	for _, s := range samples {
		binary.LittleEndian.PutUint64(buf, s)
		_, _ = digest.Write(buf[:width])
	}
	return hex.EncodeToString(digest.Sum(nil))[:16]
}
