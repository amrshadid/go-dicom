package dataset

import (
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

func numberSet(t *testing.T, vr dataelem.VR, value any) *Dataset {
	t.Helper()
	ds := NewDataset()
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x0032), vr, value)); err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestFloatsAndIntsReadAnyNumericVR: the numbers of an element, whether its VR
// holds them as text (DS, IS) or as binary (FL, FD, US, UL, SS, SL), held as the
// bytes of a file or as Go numbers; nil for no value or one that is not a number.
func TestFloatsAndIntsReadAnyNumericVR(t *testing.T) {
	at := tag.New(0x0020, 0x0032)
	for _, c := range []struct {
		vr    dataelem.VR
		value any
		want  []float64
	}{
		{dataelem.DS, []byte(`1.5\-2e1\ 3 `), []float64{1.5, -20, 3}},
		{dataelem.DS, []float64{0.25, 4}, []float64{0.25, 4}},
		{dataelem.IS, []byte(`7\8`), []float64{7, 8}},
		{dataelem.FL, []float32{1.5, 2}, []float64{1.5, 2}},
		{dataelem.FD, []float64{1.25, -3}, []float64{1.25, -3}},
		{dataelem.US, []uint16{3, 65535}, []float64{3, 65535}},
		{dataelem.UL, []uint32{70000}, []float64{70000}},
		{dataelem.SS, []int16{-5, 6}, []float64{-5, 6}},
		{dataelem.SL, []int32{-70000}, []float64{-70000}},
		{dataelem.SV, []int64{-9, 10}, []float64{-9, 10}},
		{dataelem.UV, []uint64{11}, []float64{11}},
		{dataelem.OF, []float32{0.5, -1}, []float64{0.5, -1}},
		{dataelem.OD, []float64{0.125}, []float64{0.125}},
		{dataelem.OL, []uint32{5, 6}, []float64{5, 6}},
		{dataelem.OV, []uint64{7}, []float64{7}},
		{dataelem.LO, []byte(`1.5\2`), []float64{1.5, 2}}, // decimals held under a string VR
	} {
		got := numberSet(t, c.vr, c.value).Floats(at)
		if len(got) != len(c.want) {
			t.Errorf("%s %v: Floats %v, want %v", c.vr, c.value, got, c.want)
			continue
		}
		for i := range got {
			if math.Abs(got[i]-c.want[i]) > 1e-6 {
				t.Errorf("%s %v: Floats %v, want %v", c.vr, c.value, got, c.want)
				break
			}
		}
	}
	if got := numberSet(t, dataelem.UL, []uint32{1, 2, 3}).Ints(at); len(got) != 3 || got[2] != 3 {
		t.Errorf("Ints of UL: %v", got)
	}
	if got := numberSet(t, dataelem.IS, []byte(`4\5 `)).Ints(at); len(got) != 2 || got[1] != 5 {
		t.Errorf("Ints of IS: %v", got)
	}
	if got := numberSet(t, dataelem.SL, []int32{-9}).Ints(at); len(got) != 1 || got[0] != -9 {
		t.Errorf("Ints of SL: %v", got)
	}
	if got := numberSet(t, dataelem.SV, []int64{math.MaxInt}).Ints(at); len(got) != 1 || got[0] != math.MaxInt {
		t.Errorf("Ints of a 64-bit value: %v", got)
	}
	if got := numberSet(t, dataelem.UV, []uint64{1 << 63}).Ints(at); got != nil {
		t.Errorf("Ints of a value that does not fit an int: %v", got)
	}
	for _, vr := range []dataelem.VR{dataelem.DS, dataelem.IS} {
		if numberSet(t, vr, []byte(`1\x`)).Floats(at) != nil {
			t.Errorf("%s: a value with a word in it gave numbers", vr)
		}
		if numberSet(t, vr, []byte(``)).Floats(at) != nil {
			t.Errorf("%s: no value gave numbers", vr)
		}
	}
	if NewDataset().Floats(at) != nil || NewDataset().Ints(at) != nil {
		t.Error("an absent element gave numbers")
	}
}
