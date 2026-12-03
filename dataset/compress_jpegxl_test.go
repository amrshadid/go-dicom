package dataset_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// jpegXLDepth is the bits per sample the first frame's codestream declares.
func jpegXLDepth(t *testing.T, ds *dataset.Dataset) int {
	t.Helper()
	frame, err := ds.GetEncapsulatedFrame(0)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpegxl.DecodeConfig(frame)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.BitDepth
}

// TestCompressJPEGXLDepthKeepsEveryBit: the codestream's depth is Bits
// Stored when every sample fits in it and Bits Allocated when one does not,
// a 16-bit unsigned image is coded at no less than 9 bits, and a signed one
// at Bits Stored, its samples' bit patterns, which decode back to the
// signed values.
func TestCompressJPEGXLDepthKeepsEveryBit(t *testing.T) {
	overlay, original := nativeImage(16, 16, 1, 1, 16, 12, false, "MONOCHROME2", 0)
	original[1] |= 0x80 // bit 15 of the first sample
	if err := overlay.SetValue(tagPixels, original); err != nil {
		t.Fatal(err)
	}
	if err := overlay.CompressJPEGXLLosslessInPlace(); err != nil {
		t.Fatal(err)
	}
	if d := jpegXLDepth(t, overlay); d != 16 {
		t.Errorf("a sample uses bit 15 and the depth is %d", d)
	}
	if err := overlay.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedPixels(t, overlay), original) {
		t.Error("the bits above Bits Stored were lost")
	}

	for _, c := range []struct {
		allocated, stored int
		signed            bool
		depth             int
	}{
		{16, 8, false, 9}, {16, 12, false, 12}, {8, 8, false, 8}, {8, 6, false, 6},
		{16, 12, true, 12}, {16, 16, true, 16}, {8, 8, true, 8}, {16, 7, true, 7},
	} {
		ds, original := nativeImage(16, 16, 1, 1, c.allocated, c.stored, c.signed, "MONOCHROME2", 0)
		if err := ds.CompressJPEGXLLosslessInPlace(); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if d := jpegXLDepth(t, ds); d != c.depth {
			t.Errorf("%+v: coded at %d bits, want %d", c, d, c.depth)
		}
		if err := ds.DecompressInPlace(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(storedPixels(t, ds), original) {
			t.Errorf("%+v: the pixels did not come back as they were", c)
		}
	}
}

// TestCompressJPEGXLRefuses: a signed sample outside Bits Stored, whose
// upper bits a decoder would turn into the sign, three samples that are not
// one or three, and a refusal changes nothing.
func TestCompressJPEGXLRefuses(t *testing.T) {
	ds, original := nativeImage(8, 8, 1, 1, 16, 12, true, "MONOCHROME2", 0)
	binary.LittleEndian.PutUint16(original, 0x7000) // positive, above 12 bits signed
	if err := ds.SetValue(tagPixels, original); err != nil {
		t.Fatal(err)
	}
	if err := ds.CompressJPEGXLLosslessInPlace(); err == nil {
		t.Error("a signed sample outside Bits Stored was coded")
	}
	if ds.TransferSyntaxUID() != "1.2.840.10008.1.2.1" || !bytes.Equal(storedPixels(t, ds), original) {
		t.Error("a refusal changed the data set")
	}
	two, _ := nativeImage(8, 8, 2, 1, 8, 8, false, "MONOCHROME2", 0)
	if err := two.CompressJPEGXLLosslessInPlace(); err == nil {
		t.Error("an image of two samples per pixel was coded")
	}
}

// TestCompressJPEGXLCorpus codes pydicom's CT, MR and RGB images and decodes
// them with this library to the samples they had. compress/jpegxl checks
// the codestreams against libjxl's djxl.
func TestCompressJPEGXLCorpus(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	for _, name := range []string{"CT_small.dcm", "MR_small.dcm", "SC_rgb_small_odd.dcm", "SC_rgb_16bit.dcm",
		"MR2_J2KR.dcm", "emri_small.dcm"} {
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
			info, err := ds.GetPixelDataInfo()
			if err != nil {
				t.Fatal(err)
			}
			// The image without the padding a native element may end with.
			size := info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated / 8 * info.NumberOfFrames
			want, err := ds.DecodedPixelData()
			if err != nil || len(want) < size {
				t.Fatalf("%d bytes: %v", len(want), err)
			}
			want = want[:size]
			if err := ds.CompressJPEGXLLosslessInPlace(); err != nil {
				t.Fatalf("compress: %v", err)
			}
			if ds.TransferSyntaxUID() != compress.JPEGXLLossless {
				t.Fatalf("the syntax is %s", ds.TransferSyntaxUID())
			}
			got, err := ds.DecodedPixelData()
			if err != nil {
				t.Fatal(err)
			}
			if len(got) < size || !bytes.Equal(got[:size], want) {
				t.Error("the pixels did not come back as they were")
			}
		})
	}
}

// TestJPEGXLLosslessKeepsYBRFull: a YBR_FULL image coded as JPEG XL Lossless
// keeps its samples and its photometric interpretation through a decode. The
// encoder codes the three samples as they are, with no YCbCr transform in
// the frame, so the decoder hands back the YCbCr samples, not RGB; only a
// recompressed JPEG (.111), whose frames carry that transform, decodes to
// RGB. The decoded value may end in the pad byte of an odd length.
func TestJPEGXLLosslessKeepsYBRFull(t *testing.T) {
	ds, pixels := nativeImage(5, 3, 3, 1, 8, 8, false, "YBR_FULL", 0)
	if err := ds.CompressJPEGXLLosslessInPlace(); err != nil {
		t.Fatal(err)
	}
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		t.Fatal(err)
	}
	if info.PhotometricInterpretation != "YBR_FULL" {
		t.Errorf("photometric interpretation %q after a decode, want YBR_FULL", info.PhotometricInterpretation)
	}
	if got := storedPixels(t, ds); len(got) < len(pixels) || !bytes.Equal(got[:len(pixels)], pixels) {
		t.Errorf("the samples changed through JPEG XL Lossless:\n got %v\nwant %v", got, pixels)
	}
}
