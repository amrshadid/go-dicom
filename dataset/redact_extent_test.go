package dataset_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestRedactRefusesPixelDataLongerThanTheImage: native Pixel Data with more
// bytes than Rows, Columns, Samples, Bits Allocated and Number of Frames
// account for holds frames the attributes do not count. A fill would leave
// them as they were while the data set says nothing burned in remains, so
// every entry point refuses it, and leaves the data set as it was. One pad
// byte is the pad of an odd length and is allowed.
func TestRedactRefusesPixelDataLongerThanTheImage(t *testing.T) {
	region := dataset.PixelRegion{X: 0, Y: 0, Width: 2, Height: 2}
	entries := map[string]func(*dataset.Dataset) error{
		"RedactPixelRegions":            func(ds *dataset.Dataset) error { return ds.RedactPixelRegions(region) },
		"RedactFrameRegions":            func(ds *dataset.Dataset) error { return ds.RedactFrameRegions(0, region) },
		"DecompressRedactingRegions":    func(ds *dataset.Dataset) error { return ds.DecompressRedactingRegions(region) },
		"DecompressRedactingRegionsTwo": func(ds *dataset.Dataset) error { return ds.DecompressRedactingRegions(region, region) },
	}
	pixelData := tag.New(0x7FE0, 0x0010)
	for name, redact := range entries {
		// 3 by 3 by one byte is 9 bytes: an odd length, padded to 10.
		odd, _ := imageOf(layout{3, 3, 1, 1, 8, 8, 0, 0, "MONOCHROME2"})
		if err := odd.Add(dataelem.NewDataElement(pixelData, dataelem.OW, make([]byte, 10))); err != nil {
			t.Fatal(err)
		}
		if err := redact(odd); err != nil {
			t.Errorf("%s: a padded odd length was refused: %v", name, err)
		}

		long, _ := imageOf(layout{4, 4, 1, 1, 8, 8, 0, 0, "MONOCHROME2"})
		held := make([]byte, 16+16) // a second frame the attributes do not count
		for i := range held {
			held[i] = 9
		}
		if err := long.Add(dataelem.NewDataElement(pixelData, dataelem.OW, held)); err != nil {
			t.Fatal(err)
		}
		err := redact(long)
		if err == nil || !strings.Contains(err.Error(), "Number of Frames") {
			t.Errorf("%s: pixel data of two frames in an image of one: %v", name, err)
		}
		for _, b := range pixelBytes(t, long) {
			if b != 9 {
				t.Errorf("%s: a refused redaction changed the pixel data", name)
				break
			}
		}
	}
}

// TestDecompressRedactingRegionsDropsTheExtendedOffsetTable: the table and
// its lengths locate frames in encapsulated Pixel Data, and are left behind
// by a decode that makes the Pixel Data native. DecompressInPlace, which
// DecompressRedactingRegions is documented to equal, drops them too.
func TestDecompressRedactingRegionsDropsTheExtendedOffsetTable(t *testing.T) {
	table, lengths := tag.New(0x7FE0, 0x0001), tag.New(0x7FE0, 0x0002)
	build := func() *dataset.Dataset {
		ds, _ := imageOf(layout{8, 8, 1, 1, 8, 8, 0, 0, "MONOCHROME2"})
		if err := ds.CompressJPEGLosslessInPlace(); err != nil {
			t.Fatal(err)
		}
		if err := ds.Add(dataelem.NewDataElement(table, dataelem.OV, make([]byte, 8))); err != nil {
			t.Fatal(err)
		}
		if err := ds.Add(dataelem.NewDataElement(lengths, dataelem.OV, make([]byte, 8))); err != nil {
			t.Fatal(err)
		}
		return ds
	}

	redacted := build()
	if err := redacted.DecompressRedactingRegions(dataset.PixelRegion{Width: 2, Height: 2}); err != nil {
		t.Fatal(err)
	}
	plain := build()
	if err := plain.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	for name, ds := range map[string]*dataset.Dataset{"DecompressRedactingRegions": redacted, "DecompressInPlace": plain} {
		for _, tg := range []tag.Tag{table, lengths} {
			if _, ok := ds.Get(tg); ok {
				t.Errorf("%s left %v beside native Pixel Data", name, tg)
			}
		}
	}
}
