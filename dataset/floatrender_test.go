package dataset_test

import (
	"context"
	"encoding/binary"
	"image"
	"math"
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Float Pixel Data and Double Float Pixel Data (PS3.3 C.7.6.24, C.7.6.25)
// were read by FloatFrame and nothing else: PixelArray, RenderFrame and
// every rendered picture answered "pixel data element (7FE0,0010) not
// found", and a Parametric Map could not be looked at.

var nan, inf = math.NaN(), math.Inf(1)

// floatRow is a one-row image of the values given, as Float Pixel Data or
// (double) Double Float Pixel Data, in frames of perFrame values.
func floatRow(t *testing.T, double bool, perFrame int, v ...float64) *dataset.Dataset {
	t.Helper()
	ds := floatImage(1, perFrame)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2 "))
	var frames [][]float64
	for i := 0; i < len(v); i += perFrame {
		frames = append(frames, v[i:i+perFrame])
	}
	var err error
	if double {
		err = ds.SetFloatPixelData64(frames)
	} else {
		var narrow [][]float32
		for _, f := range frames {
			n := make([]float32, len(f))
			for i, x := range f {
				n[i] = float32(x)
			}
			narrow = append(narrow, n)
		}
		err = ds.SetFloatPixelData32(narrow)
	}
	if err != nil {
		t.Fatal(err)
	}
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	return ds
}

// addMapping gives ds a Real World Value Mapping Sequence of the mappings,
// at the top level, where a single frame image holds it.
func addMapping(t *testing.T, ds *dataset.Dataset, integer, signed bool, mappings ...dataset.RealWorldValueMapping) {
	t.Helper()
	var items []*dataset.Dataset
	for _, m := range mappings {
		if m.Units == (codes.Code{}) {
			m.Units = codes.Code{Value: "1", SchemeDesignator: "UCUM", Meaning: "no units"}
		}
		item, err := m.MappingItem(integer, signed)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	if err := ds.SetSequence(tag.New(0x0040, 0x9096), items...); err != nil {
		t.Fatal(err)
	}
}

// TestPixelArrayOfFloatPixelData: both kinds come back typed as they are
// stored, bit for bit, NaN and the infinities in their places, in the shape
// PixelArray and PixelArrayBySample give integers, from memory and from a
// file in each byte order.
func TestPixelArrayOfFloatPixelData(t *testing.T) {
	values := []float64{0, -1.5, nan, inf, -inf, 1e-3, 7, 0.1, 2, 3}
	for _, double := range []bool{false, true} {
		ds := floatRow(t, double, 5, values...)
		big := floatRow(t, double, 5, values...)
		big.SetTransferSyntaxUID("1.2.840.10008.1.2.2")
		for name, d := range map[string]*dataset.Dataset{
			"memory": ds, "little endian file": viaFile(t, ds), "big endian file": viaFile(t, big),
		} {
			array, err := d.PixelArray()
			if err != nil {
				t.Fatalf("double %v %s: %v", double, name, err)
			}
			var got []float64
			switch a := array.(type) {
			case [][][]float32:
				if double {
					t.Fatalf("%s: Double Float Pixel Data came back as %T", name, array)
				}
				for _, f := range a {
					for _, x := range f[0] {
						got = append(got, float64(x))
					}
				}
			case [][][]float64:
				if !double {
					t.Fatalf("%s: Float Pixel Data came back as %T", name, array)
				}
				for _, f := range a {
					got = append(got, f[0]...)
				}
			default:
				t.Fatalf("%s: %T", name, array)
			}
			if len(got) != len(values) {
				t.Fatalf("double %v %s: %d values, want %d", double, name, len(got), len(values))
			}
			for i := range got {
				want := values[i]
				if !double {
					want = float64(float32(want))
				}
				if !same(got[i], want) {
					t.Errorf("double %v %s: value %d is %v, want %v", double, name, i, got[i], want)
				}
			}
			bySample, err := d.PixelArrayBySample()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := bySample.([][][]float32); !ok && !double {
				t.Errorf("%s: PixelArrayBySample gave %T", name, bySample)
			}
		}
	}
}

// TestRenderFloatPixelData: with no window, a float image spans the range
// of its finite values over every frame; NaN, the infinities and a padding
// value are left out of it and drawn at NotANumber, black by default. A
// window applies as to integers, by PS3.3 C.11.2.1.2.
func TestRenderFloatPixelData(t *testing.T) {
	for _, double := range []bool{false, true} {
		// Two frames: the range is -1 to 9 across both.
		ds := floatRow(t, double, 4, nan, inf, -1, 4, -inf, 9, 1.5, -4)
		pad := dataelem.FL
		padValue, padLimit := tag.New(0x0028, 0x0122), tag.New(0x0028, 0x0124)
		if double {
			pad, padValue, padLimit = dataelem.FD, tag.New(0x0028, 0x0123), tag.New(0x0028, 0x0125)
		}
		_ = ds.Add(dataelem.NewDataElement(padValue, pad, -4.0))
		frames, err := ds.RenderFrames(nil)
		if err != nil {
			t.Fatalf("double %v: %v", double, err)
		}
		// (x+1)/10*255: -1 is 0, 4 is 127.5, 9 is 255, 1.5 is 63.75.
		want := [][]uint8{{0, 0, 0, 128}, {0, 255, 64, 0}}
		for f := range frames {
			if got := grayLevels(t, frames[f]); !sameLevels(got, want[f]) {
				t.Errorf("double %v frame %d: %v, want %v", double, f, got, want[f])
			}
		}
		img, err := ds.RenderFrame(0, &dataset.RenderOptions{NotANumber: 7})
		if err != nil {
			t.Fatal(err)
		}
		if got := grayLevels(t, img); !sameLevels(got, []uint8{7, 7, 0, 128}) {
			t.Errorf("double %v NotANumber 7: %v", double, got)
		}
		low, high, err := ds.ValueRange(context.Background(), nil)
		if err != nil || low != -1 || high != 9 {
			t.Errorf("double %v: ValueRange %v to %v, %v; want -1 to 9", double, low, high, err)
		}
		// A Range Limit makes the padding a range: -4 to 0 here, which takes
		// -1 out as well, so 1.5 is the lowest value left.
		_ = ds.Add(dataelem.NewDataElement(padLimit, pad, 0.0))
		if low, high, _ := ds.ValueRange(context.Background(), nil); low != 1.5 || high != 9 {
			t.Errorf("double %v with a padding range: ValueRange %v to %v, want 1.5 to 9", double, low, high)
		}
		// A caller's range, and a caller's window, are applied as given.
		img, err = ds.RenderFrame(1, &dataset.RenderOptions{Range: &[2]float64{1, 3}})
		if err != nil {
			t.Fatal(err)
		}
		if got := grayLevels(t, img); !sameLevels(got, []uint8{0, 255, 64, 0}) {
			t.Errorf("double %v Range 1 to 3: %v", double, got)
		}
		img, err = ds.RenderFrame(1, &dataset.RenderOptions{Window: &dataset.Window{Center: 2, Width: 0.5, Function: "LINEAR_EXACT"}})
		if err != nil {
			t.Fatalf("a LINEAR_EXACT width of 0.5: %v", err)
		}
		if got := grayLevels(t, img); !sameLevels(got, []uint8{0, 255, 0, 0}) {
			t.Errorf("double %v LINEAR_EXACT 2/0.5: %v", double, got)
		}
	}
}

// TestRenderFloatPixelDataOverItsMapping: a float image whose frames share
// one Real World Value Mapping item is drawn over the stored values it maps,
// First to Last Value Mapped (PS3.3 C.7.6.16.2.11.1), the range a Parametric
// Map declares, and not over the values it happens to hold.
func TestRenderFloatPixelDataOverItsMapping(t *testing.T) {
	ds := floatRow(t, false, 3, 0, 5, 10)
	addMapping(t, ds, false, false, dataset.RealWorldValueMapping{First: 0, Last: 20, Slope: 1})
	if got := grays(t, ds, nil); !sameLevels(got, []uint8{0, 64, 128}) {
		t.Errorf("over First 0 to Last 20: %v, want 0, 64, 128", got)
	}
	if low, high, _ := ds.ValueRange(context.Background(), nil); low != 0 || high != 20 {
		t.Errorf("ValueRange %v to %v, want the mapping's 0 to 20", low, high)
	}
	// Two items: which one stands for the image is not known, so the range
	// is the values' own.
	addMapping(t, ds, false, false, dataset.RealWorldValueMapping{First: 0, Last: 20, Slope: 1},
		dataset.RealWorldValueMapping{First: -5, Last: 5, Slope: 2})
	if got := grays(t, ds, nil); !sameLevels(got, []uint8{0, 128, 255}) {
		t.Errorf("with two mappings: %v, want the values' range", got)
	}
}

// TestWindowWidthFollowsItsFunction: PS3.3 C.11.2.1.3 allows a LINEAR_EXACT
// or SIGMOID window any width above 0, which the window of a float image
// often needs; LINEAR keeps its width of at least 1 (C.11.2.1.2.1).
func TestWindowWidthFollowsItsFunction(t *testing.T) {
	ds := floatRow(t, false, 3, 0, 0.5, 1)
	for _, c := range []struct {
		function string
		width    float64
		ok       bool
	}{
		{"LINEAR_EXACT", 0.5, true}, {"SIGMOID", 0.25, true}, {"LINEAR", 0.5, false},
		{"LINEAR_EXACT", 0, false}, {"SIGMOID", -1, false}, {"", 0.9, false},
	} {
		_, err := ds.RenderFrame(0, &dataset.RenderOptions{Window: &dataset.Window{Center: 0.5, Width: c.width, Function: c.function}})
		if (err == nil) != c.ok {
			t.Errorf("%q width %v: %v, want accepted %v", c.function, c.width, err, c.ok)
		}
		withOwn := floatRow(t, false, 3, 0, 0.5, 1)
		text := func(t tag.Tag, vr dataelem.VR, s string) {
			if len(s)%2 == 1 {
				s += " "
			}
			_ = withOwn.Add(dataelem.NewDataElement(t, vr, s))
		}
		text(tag.New(0x0028, 0x1050), dataelem.DS, "0.5")
		text(tag.New(0x0028, 0x1051), dataelem.DS, strconv.FormatFloat(c.width, 'g', -1, 64))
		if c.function != "" {
			text(tag.New(0x0028, 0x1056), dataelem.CS, c.function)
		}
		choices, _ := withOwn.VOIChoices(0)
		if (len(choices) == 1) != c.ok {
			t.Errorf("the image's own %q width %v: %d choices, want usable %v", c.function, c.width, len(choices), c.ok)
		}
	}
}

// grayLevels is the levels of a grayscale picture.
func grayLevels(t *testing.T, img image.Image) []uint8 {
	t.Helper()
	gray, ok := img.(*image.Gray)
	if !ok {
		t.Fatalf("a grayscale image rendered as %T", img)
	}
	return gray.Pix
}

// TestStoredAndRealWorldValues: StoredValues reads integers with Bits
// Stored and their sign, and floats as they are; RealWorldValues maps them
// by the item asked for, linear or by table, NaN where a value has none.
func TestStoredAndRealWorldValues(t *testing.T) {
	// 12 bits stored, signed, in 16: 0xFFF is -1, 0x800 is -2048, and the
	// bits above High Bit are not part of the value.
	px := make([]byte, 0, 8)
	for _, v := range []uint16{0xF005, 0x0FFF, 0x0800, 0x0002} {
		px = binary.LittleEndian.AppendUint16(px, v)
	}
	ds := picture{allocated: 16, stored: 12, signed: true, photometric: "MONOCHROME2", px: px}.dataset()
	stored, err := ds.StoredValues(0)
	if err != nil {
		t.Fatal(err)
	}
	if !sameFloats(stored, []float64{5, -1, -2048, 2}) {
		t.Errorf("StoredValues %v, want 5, -1, -2048, 2", stored)
	}
	addMapping(t, ds, true, true,
		dataset.RealWorldValueMapping{First: -1, Last: 5, Slope: 0.5, Intercept: 10},
		dataset.RealWorldValueMapping{First: 0, Last: 5, LUT: []float64{100, 101, 102, 103, 104, 105}})
	linear, err := ds.RealWorldValues(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !sameFloats(linear, []float64{12.5, 9.5, nan, 11}) {
		t.Errorf("linear item: %v", linear)
	}
	table, err := ds.RealWorldValues(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !sameFloats(table, []float64{105, nan, nan, 102}) {
		t.Errorf("table item: %v", table)
	}
	if _, err := ds.RealWorldValues(0, 2); err == nil {
		t.Error("a third item that does not exist was read")
	}
	floats := floatRow(t, true, 3, 1.25, nan, -3)
	if got, _ := floats.StoredValues(0); !sameFloats(got, []float64{1.25, nan, -3}) {
		t.Errorf("float StoredValues %v", got)
	}
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !same(a[i], b[i]) {
			return false
		}
	}
	return true
}
