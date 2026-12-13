package dataset_test

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

func floatImage(rows, columns int) *dataset.Dataset {
	ds := dataset.NewDataset()
	us := func(t tag.Tag, v int) { _ = ds.Add(dataelem.NewDataElement(t, dataelem.US, uint16(v))) }
	us(tag.New(0x0028, 0x0010), rows)
	us(tag.New(0x0028, 0x0011), columns)
	us(tag.New(0x0028, 0x0002), 1)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.30\x00"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.8.498.77\x00"))
	return ds
}

func viaFile(t *testing.T, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

func same(a, b float64) bool {
	return a == b || (math.IsNaN(a) && math.IsNaN(b))
}

// TestFloatPixelDataRoundTrips: Float Pixel Data holds float32 values exactly,
// including NaN, the infinities, a denormal and negative zero, frame by frame,
// and survives a file; Double Float Pixel Data holds float64 the same way.
func TestFloatPixelDataRoundTrips(t *testing.T) {
	f32 := [][]float32{
		{0, 1.5, -2.25, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))},
		{math.SmallestNonzeroFloat32, math.MaxFloat32, float32(math.Copysign(0, -1)), 0.1, 3.4e-39, 7},
	}
	ds := floatImage(2, 3)
	if err := ds.SetFloatPixelData32(f32); err != nil {
		t.Fatal(err)
	}
	if ds.FloatPixelBits() != 32 {
		t.Fatalf("bits %d", ds.FloatPixelBits())
	}
	for name, d := range map[string]*dataset.Dataset{"in memory": ds, "after a file": viaFile(t, ds)} {
		for f, want := range f32 {
			got, err := d.FloatFrame(f)
			if err != nil {
				t.Fatalf("%s: frame %d: %v", name, f, err)
			}
			for i := range want {
				if !same(got[i], float64(want[i])) || math.Signbit(got[i]) != math.Signbit(float64(want[i])) {
					t.Errorf("%s: frame %d value %d: %v, want %v", name, f, i, got[i], want[i])
				}
			}
		}
		if _, err := d.FloatFrame(2); err == nil {
			t.Errorf("%s: a third frame of two was read", name)
		}
	}

	f64 := [][]float64{{math.Pi, -1e300, math.NaN(), math.Inf(1), 5e-324, 0}}
	ds = floatImage(2, 3)
	if err := ds.SetFloatPixelData64(f64); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]*dataset.Dataset{"in memory": ds, "after a file": viaFile(t, ds)} {
		if d.FloatPixelBits() != 64 {
			t.Fatalf("%s: bits %d", name, d.FloatPixelBits())
		}
		got, err := d.FloatFrame(0)
		if err != nil {
			t.Fatal(err)
		}
		for i := range f64[0] {
			if !same(got[i], f64[0][i]) {
				t.Errorf("%s: value %d: %v, want %v", name, i, got[i], f64[0][i])
			}
		}
	}
}

func TestFloatPixelDataRefusesWhatDoesNotFit(t *testing.T) {
	ds := floatImage(2, 3)
	if err := ds.SetFloatPixelData32([][]float32{{1, 2, 3}}); err == nil {
		t.Error("a frame of 3 values for a 2 by 3 image was accepted")
	}
	if err := ds.SetFloatPixelData32(nil); err == nil {
		t.Error("no frame was accepted")
	}
	if _, err := ds.FloatFrame(0); err != dataset.ErrNoFloatPixelData {
		t.Errorf("no float pixel data: %v", err)
	}
	if err := dataset.NewDataset().SetFloatPixelData32([][]float32{{1}}); err == nil {
		t.Error("a data set that does not say Rows and Columns was accepted")
	}
}

// TestRealWorldValueMappingApply: a linear mapping, a lookup table, and the
// stored values that have no real world value.
func TestRealWorldValueMappingApply(t *testing.T) {
	lin := dataset.RealWorldValueMapping{First: 0, Last: 100, Slope: 0.5, Intercept: -10, Units: codes.Code{Value: "mm", SchemeDesignator: "UCUM", Meaning: "mm"}}
	if v, ok := lin.Apply(10); !ok || v != -5 {
		t.Errorf("linear: %v %v", v, ok)
	}
	if _, ok := lin.Apply(101); ok {
		t.Error("a stored value above Last Value Mapped has a real world value")
	}
	if _, ok := lin.Apply(math.NaN()); ok {
		t.Error("NaN has a real world value")
	}
	table := dataset.RealWorldValueMapping{First: 10, Last: 12, LUT: []float64{1, 4, 9}}
	if v, ok := table.Apply(11); !ok || v != 4 {
		t.Errorf("table: %v %v", v, ok)
	}
	if _, ok := table.Apply(9); ok {
		t.Error("below First Value Mapped")
	}
}

// TestMappingItemRoundTrips: a mapping written into a Real World Value Mapping
// Sequence item is read back by the macro's one reader, in both forms.
func TestMappingItemRoundTrips(t *testing.T) {
	m := dataset.RealWorldValueMapping{
		Label: "ADC", Explanation: "apparent diffusion coefficient",
		Units:    codes.Code{Value: "10*-6.mm2/s", SchemeDesignator: "UCUM", Meaning: "10^-6 mm2/s"},
		Quantity: codes.Code{Value: "113041", SchemeDesignator: "DCM", Meaning: "Apparent Diffusion Coefficient"},
		First:    -3.5, Last: 4096.25, Slope: 1, Intercept: 0,
	}
	for _, integer := range []bool{false, true} {
		m := m
		if integer {
			m.First, m.Last, m.Slope, m.Intercept = 0, 4095, 0.25, -10
		}
		item, err := m.MappingItem(integer, false)
		if err != nil {
			t.Fatal(err)
		}
		holder := dataset.NewDataset()
		if err := holder.SetSequence(tag.New(0x0040, 0x9096), item); err != nil {
			t.Fatal(err)
		}
		got, err := holder.RealWorldValueMappings(-1)
		if err != nil || len(got) != 1 {
			t.Fatalf("integer %v: %v %d", integer, err, len(got))
		}
		g := got[0]
		if g.First != m.First || g.Last != m.Last || g.Slope != m.Slope || g.Intercept != m.Intercept ||
			g.Label != m.Label || g.Explanation != m.Explanation || g.Units != m.Units || g.Quantity != m.Quantity {
			t.Errorf("integer %v:\n got %+v\nwant %+v", integer, g, m)
		}
	}
	if _, err := (dataset.RealWorldValueMapping{First: 0.5, Last: 2, Slope: 1}).MappingItem(true, false); err == nil {
		t.Error("a fractional First Value Mapped of integer pixels was accepted")
	}
	if _, err := (dataset.RealWorldValueMapping{First: 0, Last: 1, LUT: []float64{1, 2}}).MappingItem(false, false); err == nil {
		t.Error("a lookup table for floating point pixels was accepted")
	}
}

// TestSettingFloatPixelDataRemovesWhatDescribesPixelData: Bits Stored, High
// Bit and Pixel Representation describe the integers of Pixel Data and are
// required only when it is present (PS3.3 C.8.32.2); a data set that holds them
// does not after, and FloatFrame needs none of them.
func TestSettingFloatPixelDataRemovesWhatDescribesPixelData(t *testing.T) {
	ds := floatImage(2, 3)
	for _, e := range []struct {
		t uint16
		v uint16
	}{{0x0101, 12}, {0x0102, 11}, {0x0103, 1}} {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, e.t), dataelem.US, e.v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.SetFloatPixelData32([][]float32{{1, 2, 3, 4, 5, 6}}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []uint16{0x0101, 0x0102, 0x0103} {
		if ds.Contains(tag.New(0x0028, e)) {
			t.Errorf("(0028,%04X) is still there", e)
		}
	}
	if got, err := ds.FloatFrame(0); err != nil || got[5] != 6 {
		t.Errorf("FloatFrame without them: %v %v", got, err)
	}
}
