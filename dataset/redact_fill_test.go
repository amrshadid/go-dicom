package dataset_test

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// setRescale gives the image a Rescale Slope and Intercept.
func setRescale(t *testing.T, ds *dataset.Dataset, slope, intercept string) {
	t.Helper()
	for _, e := range []struct {
		element uint16
		value   string
	}{{0x1053, slope}, {0x1052, intercept}} {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, e.element), dataelem.DS, []byte(evenText(e.value)))); err != nil {
			t.Fatal(err)
		}
	}
}

// expectFilled returns px with each sample of a one-sample image for which
// inside(frame, x, y) is true set to value, written in the allocated width.
func expectFilled(px []byte, l layout, value int64, inside func(frame, x, y int) bool) []byte {
	out := append([]byte(nil), px...)
	width := l.allocated / 8
	for f := 0; f < l.frames; f++ {
		for y := 0; y < l.rows; y++ {
			for x := 0; x < l.cols; x++ {
				if !inside(f, x, y) {
					continue
				}
				at := sampleOffset(l, f, x, y, 0)
				switch width {
				case 1:
					out[at] = byte(value)
				case 2:
					binary.LittleEndian.PutUint16(out[at:], uint16(value))
				default:
					binary.LittleEndian.PutUint32(out[at:], uint32(value))
				}
			}
		}
	}
	return out
}

// TestRedactWithFillValueAndMask: a rectangle and runs, in one frame and in
// every frame, are filled with the value asked for and nothing else moves, for
// signed and unsigned samples of 8, 12 and 16 bits stored, in MONOCHROME1 and
// MONOCHROME2. The fill is the value itself: under MONOCHROME1 too, where
// black is the highest.
func TestRedactWithFillValueAndMask(t *testing.T) {
	for _, c := range []struct {
		name  string
		l     layout
		value int64
	}{
		{"8 bit unsigned", layout{6, 8, 3, 1, 8, 8, 0, 0, "MONOCHROME2"}, 200},
		{"12 bit unsigned in 16", layout{6, 8, 3, 1, 16, 12, 0, 0, "MONOCHROME2"}, 24},
		{"12 bit signed in 16", layout{6, 8, 3, 1, 16, 12, 1, 0, "MONOCHROME2"}, -1000},
		{"16 bit signed", layout{6, 8, 3, 1, 16, 16, 1, 0, "MONOCHROME2"}, -1000},
		{"16 bit unsigned", layout{6, 8, 3, 1, 16, 16, 0, 0, "MONOCHROME2"}, 40000},
		{"MONOCHROME1 signed", layout{6, 8, 3, 1, 16, 16, 1, 0, "MONOCHROME1"}, -5},
		{"MONOCHROME1 unsigned 8 bit", layout{6, 8, 3, 1, 8, 8, 0, 0, "MONOCHROME1"}, 3},
	} {
		ds, px := imageOf(c.l)
		value := c.value
		err := ds.RedactPixelRegionsWith(dataset.RedactOptions{
			Fill: &value,
			Masks: []dataset.PixelMask{
				{Frame: 1, Runs: []dataset.PixelRun{{Y: 2, X: 1, Length: 3}, {Y: 3, X: 2, Length: 2}}},
				{Frame: -1, Runs: []dataset.PixelRun{{Y: 5, X: 6, Length: 10}}}, // clipped to the row
			},
		}, dataset.PixelRegion{X: 0, Y: 0, Width: 2, Height: 2})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		want := expectFilled(px, c.l, value, func(f, x, y int) bool {
			switch {
			case x < 2 && y < 2:
				return true
			case f == 1 && y == 2 && x >= 1 && x < 4:
				return true
			case f == 1 && y == 3 && x >= 2 && x < 4:
				return true
			case y == 5 && x >= 6:
				return true
			}
			return false
		})
		if got := pixelBytes(t, ds); string(got) != string(want) {
			t.Errorf("%s: the samples are not the image with the fill where asked", c.name)
		}
	}
}

// TestRedactWithoutOptionsKeepsBlack: the fill is black when none is given,
// as before, through the With variant as through the original.
func TestRedactWithoutOptionsKeepsBlack(t *testing.T) {
	l := layout{4, 4, 2, 1, 16, 12, 1, 0, "MONOCHROME2"}
	a, _ := imageOf(l)
	b, _ := imageOf(l)
	region := dataset.PixelRegion{Width: 2, Height: 2}
	if err := a.RedactPixelRegions(region); err != nil {
		t.Fatal(err)
	}
	if err := b.RedactPixelRegionsWith(dataset.RedactOptions{}, region); err != nil {
		t.Fatal(err)
	}
	if string(pixelBytes(t, a)) != string(pixelBytes(t, b)) {
		t.Error("the With variant with no options is not the original")
	}
}

// TestRedactWithRefusesWhatCannotBeStored: a fill outside what Bits Stored and
// Pixel Representation hold, a color image, a mask for a frame the image does
// not have, an empty mask, and a run off the image are each refused, with the
// data set as it was.
func TestRedactWithRefusesWhatCannotBeStored(t *testing.T) {
	region := dataset.PixelRegion{Width: 1, Height: 1}
	v := func(n int64) *int64 { return &n }
	cases := []struct {
		name    string
		l       layout
		options dataset.RedactOptions
	}{
		{"unsigned 8 bit, 256", layout{4, 4, 1, 1, 8, 8, 0, 0, "MONOCHROME2"}, dataset.RedactOptions{Fill: v(256)}},
		{"unsigned, negative", layout{4, 4, 1, 1, 16, 16, 0, 0, "MONOCHROME2"}, dataset.RedactOptions{Fill: v(-1)}},
		{"12 bit unsigned, 4096", layout{4, 4, 1, 1, 16, 12, 0, 0, "MONOCHROME2"}, dataset.RedactOptions{Fill: v(4096)}},
		{"12 bit signed, 2048", layout{4, 4, 1, 1, 16, 12, 1, 0, "MONOCHROME2"}, dataset.RedactOptions{Fill: v(2048)}},
		{"12 bit signed, -2049", layout{4, 4, 1, 1, 16, 12, 1, 0, "MONOCHROME2"}, dataset.RedactOptions{Fill: v(-2049)}},
		{"MONOCHROME1, out of range", layout{4, 4, 1, 1, 8, 8, 0, 0, "MONOCHROME1"}, dataset.RedactOptions{Fill: v(300)}},
		{"RGB with a fill", layout{4, 4, 1, 3, 8, 8, 0, 0, "RGB"}, dataset.RedactOptions{Fill: v(0)}},
		{"mask for a frame that is not there", layout{4, 4, 2, 1, 8, 8, 0, 0, "MONOCHROME2"},
			dataset.RedactOptions{Masks: []dataset.PixelMask{{Frame: 2, Runs: []dataset.PixelRun{{Y: 0, X: 0, Length: 1}}}}}},
		{"mask with no run", layout{4, 4, 1, 1, 8, 8, 0, 0, "MONOCHROME2"},
			dataset.RedactOptions{Masks: []dataset.PixelMask{{Frame: 0}}}},
		{"run off the image", layout{4, 4, 1, 1, 8, 8, 0, 0, "MONOCHROME2"},
			dataset.RedactOptions{Masks: []dataset.PixelMask{{Frame: 0, Runs: []dataset.PixelRun{{Y: 9, X: 0, Length: 2}}}}}},
	}
	for _, c := range cases {
		ds, px := imageOf(c.l)
		if err := ds.RedactPixelRegionsWith(c.options, region); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
		if string(pixelBytes(t, ds)) != string(px) {
			t.Errorf("%s: a refused redaction changed the pixels", c.name)
		}
	}
	// Masks alone are enough.
	ds, _ := imageOf(layout{4, 4, 1, 1, 8, 8, 0, 0, "MONOCHROME2"})
	if err := ds.RedactPixelRegionsWith(dataset.RedactOptions{
		Masks: []dataset.PixelMask{{Frame: 0, Runs: []dataset.PixelRun{{Y: 0, X: 0, Length: 1}}}}}); err != nil {
		t.Errorf("a mask and no rectangle: %v", err)
	}
	if err := ds.RedactPixelRegionsWith(dataset.RedactOptions{}); err == nil {
		t.Error("no region and no mask was accepted")
	}
}

// TestDecompressRedactingRegionsWith: the fill and the masks are placed in
// the decoded frames, a frame at a time, as they are in native pixels.
func TestDecompressRedactingRegionsWith(t *testing.T) {
	l := layout{16, 16, 3, 1, 8, 8, 0, 0, "MONOCHROME2"}
	ds, px := imageOf(l)
	if err := ds.CompressJPEGLosslessInPlace(); err != nil {
		t.Fatal(err)
	}
	value := int64(7)
	err := ds.DecompressRedactingRegionsWith(dataset.RedactOptions{
		Fill:  &value,
		Masks: []dataset.PixelMask{{Frame: 2, Runs: []dataset.PixelRun{{Y: 10, X: 3, Length: 5}}}},
	}, dataset.PixelRegion{X: 1, Y: 1, Width: 4, Height: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := expectFilled(px, l, value, func(f, x, y int) bool {
		return (x >= 1 && x < 5 && y >= 1 && y < 3) || (f == 2 && y == 10 && x >= 3 && x < 8)
	})
	if got := pixelBytes(t, ds); string(got) != string(want) {
		t.Error("the decompressed samples are not the image with the fill where asked")
	}

	// A fill the samples cannot hold is refused before anything is decoded.
	ds, _ = imageOf(l)
	if err := ds.CompressJPEGLosslessInPlace(); err != nil {
		t.Fatal(err)
	}
	tooBig := int64(256)
	err = ds.DecompressRedactingRegionsWith(dataset.RedactOptions{Fill: &tooBig}, dataset.PixelRegion{Width: 1, Height: 1})
	if err == nil || !strings.Contains(err.Error(), "fill value") {
		t.Errorf("a fill of 256 in 8 bits: %v", err)
	}
}

// TestStoredValue: a physical value through Rescale Slope and Intercept, to
// the nearest stored value, refused when the samples cannot hold it.
func TestStoredValue(t *testing.T) {
	for _, c := range []struct {
		name      string
		info      dataset.PixelDataInfo
		physical  float64
		want      int64
		notStored bool
	}{
		{"CT air, intercept -1024", dataset.PixelDataInfo{BitsStored: 12, BitsAllocated: 16, RescaleSlope: 1, RescaleIntercept: -1024}, -1000, 24, false},
		{"signed 16 bit, no rescale", dataset.PixelDataInfo{BitsStored: 16, BitsAllocated: 16, PixelRepresentation: 1, RescaleSlope: 1}, -1000, -1000, false},
		{"slope 2 rounds away from zero", dataset.PixelDataInfo{BitsStored: 16, BitsAllocated: 16, PixelRepresentation: 1, RescaleSlope: 2}, -1001, -501, false},
		{"slope 0.5", dataset.PixelDataInfo{BitsStored: 12, BitsAllocated: 16, RescaleSlope: 0.5}, 100, 200, false},
		{"slope absent in a hand made info", dataset.PixelDataInfo{BitsStored: 8, BitsAllocated: 8}, 17, 17, false},
		{"top of 12 bits unsigned", dataset.PixelDataInfo{BitsStored: 12, BitsAllocated: 16, RescaleSlope: 1}, 4095, 4095, false},
		{"one past 12 bits unsigned", dataset.PixelDataInfo{BitsStored: 12, BitsAllocated: 16, RescaleSlope: 1}, 4096, 0, true},
		{"negative in unsigned", dataset.PixelDataInfo{BitsStored: 16, BitsAllocated: 16, RescaleSlope: 1}, -1, 0, true},
		{"below 12 bits signed", dataset.PixelDataInfo{BitsStored: 12, BitsAllocated: 16, PixelRepresentation: 1, RescaleSlope: 1}, -2049, 0, true},
		{"rounds into range", dataset.PixelDataInfo{BitsStored: 8, BitsAllocated: 8, RescaleSlope: 1}, 255.4, 255, false},
	} {
		got, err := c.info.StoredValue(c.physical)
		switch {
		case c.notStored && !errors.Is(err, dataset.ErrNotRepresentable):
			t.Errorf("%s: %d, %v; want ErrNotRepresentable", c.name, got, err)
		case !c.notStored && (err != nil || got != c.want):
			t.Errorf("%s: %d, %v; want %d", c.name, got, err, c.want)
		}
	}

	// From a data set: its own rescale.
	ds, _ := imageOf(layout{4, 4, 1, 1, 16, 12, 0, 0, "MONOCHROME2"})
	setRescale(t, ds, "1", "-1024")
	if got, err := ds.StoredValue(-1000); err != nil || got != 24 {
		t.Errorf("Dataset.StoredValue(-1000) = %d, %v; want 24", got, err)
	}
}
