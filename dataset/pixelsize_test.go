package dataset_test

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// pixelHeader builds a header without pixel data: rows x cols, samples of
// bits, frames, photometric.
func pixelHeader(rows, cols, samples, bits int, frames string, photometric string) *dataset.Dataset {
	ds := dataset.NewDataset()
	us := func(element uint16, v int) {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, uint16(v))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, b))
	}
	us(0x0010, rows)
	us(0x0011, cols)
	us(0x0002, samples)
	if bits > 0 {
		us(0x0100, bits)
	}
	if frames != "" {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, frames))
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, photometric))
	return ds
}

// TestDecodedPixelSizeRules covers each rule on headers alone.
func TestDecodedPixelSizeRules(t *testing.T) {
	cases := []struct {
		name         string
		ds           func() *dataset.Dataset
		total, frame int64
	}{
		{"8-bit mono", func() *dataset.Dataset { return pixelHeader(512, 512, 1, 8, "", "MONOCHROME2") }, 512 * 512, 512 * 512},
		{"16-bit, 10 frames", func() *dataset.Dataset { return pixelHeader(256, 128, 1, 16, "10", "MONOCHROME2") }, 256 * 128 * 2 * 10, 256 * 128 * 2},
		{"RGB, 3 frames", func() *dataset.Dataset { return pixelHeader(7, 9, 3, 8, "3", "RGB") }, 7 * 9 * 3 * 3, 7 * 9 * 3},
		// Decoders give 4:2:2 every pixel its chroma.
		{"YBR_FULL_422", func() *dataset.Dataset { return pixelHeader(10, 10, 3, 8, "2", "YBR_FULL_422") }, 600, 300},
		{"YBR_PARTIAL_422", func() *dataset.Dataset { return pixelHeader(10, 10, 3, 8, "", "YBR_PARTIAL_422") }, 300, 300},
		// 30 bits a frame: the frames share bytes, packed whole (PS3.5 8.1.1),
		// and a frame alone is rounded up.
		{"1-bit 3x5, 2 frames", func() *dataset.Dataset { return pixelHeader(3, 5, 1, 1, "2", "MONOCHROME2") }, 4, 2},
		{"1-bit 8x8, 3 frames", func() *dataset.Dataset { return pixelHeader(8, 8, 1, 1, "3", "MONOCHROME2") }, 24, 8},
		{"float", func() *dataset.Dataset {
			ds := pixelHeader(4, 4, 1, 32, "2", "MONOCHROME2")
			_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0008), dataelem.OF, []byte{}))
			return ds
		}, 4 * 4 * 4 * 2, 64},
		{"double float, no Bits Allocated", func() *dataset.Dataset {
			ds := pixelHeader(4, 4, 1, 0, "", "MONOCHROME2")
			_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0009), dataelem.OD, []byte{}))
			return ds
		}, 4 * 4 * 8, 128},
		{"largest image of one frame", func() *dataset.Dataset { return pixelHeader(65535, 65535, 3, 64, "", "RGB") }, 65535 * 65535 * 3 * 8, 65535 * 65535 * 3 * 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := tc.ds()
			total, err := dataset.DecodedPixelSize(ds)
			if err != nil || total != tc.total {
				t.Errorf("DecodedPixelSize = %d, %v; want %d", total, err, tc.total)
			}
			frame, err := dataset.DecodedFrameSize(ds)
			if err != nil || frame != tc.frame {
				t.Errorf("DecodedFrameSize = %d, %v; want %d", frame, err, tc.frame)
			}
		})
	}
}

// TestDecodedPixelSizeErrors covers the typed refusals.
func TestDecodedPixelSizeErrors(t *testing.T) {
	overflow := pixelHeader(65535, 65535, 3, 64, "2147483647", "RGB")
	if _, err := dataset.DecodedPixelSize(overflow); !errors.Is(err, dataset.ErrPixelSizeOverflow) {
		t.Errorf("an image larger than an int64: %v, want ErrPixelSizeOverflow", err)
	}
	if _, err := overflow.GetPixelDataInfo(); !errors.Is(err, dataset.ErrPixelSizeOverflow) {
		t.Errorf("GetPixelDataInfo of it: %v, want ErrPixelSizeOverflow", err)
	}

	noRows := pixelHeader(4, 4, 1, 8, "", "MONOCHROME2")
	_ = noRows.Remove(tag.New(0x0028, 0x0010))
	zero := pixelHeader(0, 4, 1, 8, "", "MONOCHROME2")
	noBits := pixelHeader(4, 4, 1, 0, "", "MONOCHROME2")
	floatWrong := pixelHeader(4, 4, 1, 16, "", "MONOCHROME2")
	_ = floatWrong.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0008), dataelem.OF, []byte{}))
	for name, ds := range map[string]*dataset.Dataset{
		"no Rows": noRows, "zero Rows": zero, "no Bits Allocated": noBits,
		"Float Pixel Data of 16 bits": floatWrong, "nil": nil,
	} {
		if _, err := dataset.DecodedPixelSize(ds); !errors.Is(err, dataset.ErrNoPixelDescription) {
			t.Errorf("%s: %v, want ErrNoPixelDescription", name, err)
		}
		if _, err := dataset.DecodedFrameSize(ds); !errors.Is(err, dataset.ErrNoPixelDescription) {
			t.Errorf("%s, frame: %v, want ErrNoPixelDescription", name, err)
		}
	}
}

// TestDecodedPixelSizeMatchesDecoders holds the size worked out from the
// header to what the decoders here produce, on real files: JPEG of 4:2:2
// chroma, RLE of two frames, JPEG 2000, native 4:2:2 and a 1-bit image.
func TestDecodedPixelSizeMatchesDecoders(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	for _, name := range []string{
		"examples_ybr_color.dcm", "SC_rgb_jpeg_dcmtk.dcm", "SC_rgb_rle_2frame.dcm", "MR_small_RLE.dcm",
		"JPEG2000.dcm", "SC_ybr_full_422_uncompressed.dcm", "liver_1frame.dcm", "CT_small.dcm",
		"SC_rgb_rle_16bit_2frame.dcm",
	} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join(dir, name))
			if err != nil {
				t.Skipf("not in the corpus: %v", err)
			}
			defer f.Close()
			df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
			if err != nil {
				t.Fatal(err)
			}
			ds := df.GetDataset()
			want, err := dataset.DecodedPixelSize(ds)
			if err != nil {
				t.Fatalf("DecodedPixelSize: %v", err)
			}
			decoded, err := ds.DecodedPixelData()
			if err != nil {
				t.Fatalf("DecodedPixelData: %v", err)
			}
			// Native values are padded to an even length; the size is not.
			if got := int64(len(decoded)); got != want && got != want+want%2 {
				t.Errorf("the decoders give %d bytes and DecodedPixelSize says %d", got, want)
			}
			if err := ds.DecompressInPlace(); err != nil {
				t.Fatalf("DecompressInPlace: %v", err)
			}
			raw, err := ds.RawPixelData()
			if err != nil {
				t.Fatal(err)
			}
			info, _ := ds.GetPixelDataInfo()
			if info.PhotometricInterpretation == "YBR_FULL_422" {
				// Native 4:2:2 is left as it is, two thirds of the decoded size.
				want = want / 3 * 2
			}
			if got := int64(len(raw)); got != want && got != want+want%2 {
				t.Errorf("DecompressInPlace leaves %d bytes and the size is %d", got, want)
			}
		})
	}
}
