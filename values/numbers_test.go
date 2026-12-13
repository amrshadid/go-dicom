package values_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/values"
)

// TestConvertValueOfBinaryNumbersIsPinned: what ConvertValue gives for the
// binary numbers, in both byte orders, as a scalar for one value and a slice for
// several, with the Go type each VR has always had, and an error for too few
// bytes. The decoder of the numbers is shared with other packages; this output
// does not change with it.
func TestConvertValueOfBinaryNumbersIsPinned(t *testing.T) {
	type c struct {
		vr     string
		le     []byte
		be     []byte
		want   any
		wantBE any
	}
	for _, tc := range []c{
		{"US", []byte{0x34, 0x12}, []byte{0x12, 0x34}, uint64(0x1234), uint64(0x1234)},
		{"US", []byte{1, 0, 2, 0}, []byte{0, 1, 0, 2}, []uint64{1, 2}, []uint64{1, 2}},
		{"SS", []byte{0xFE, 0xFF}, []byte{0xFF, 0xFE}, int64(-2), int64(-2)},
		{"UL", []byte{1, 0, 0, 0, 2, 0, 0, 0}, []byte{0, 0, 0, 1, 0, 0, 0, 2}, []uint64{1, 2}, []uint64{1, 2}},
		{"SL", []byte{0xFF, 0xFF, 0xFF, 0xFF}, []byte{0xFF, 0xFF, 0xFF, 0xFF}, int64(-1), int64(-1)},
		{"FL", []byte{0, 0, 0xC0, 0x3F}, []byte{0x3F, 0xC0, 0, 0}, float64(1.5), float64(1.5)},
		{"FD", []byte{0, 0, 0, 0, 0, 0, 0xF8, 0x3F}, []byte{0x3F, 0xF8, 0, 0, 0, 0, 0, 0}, float64(1.5), float64(1.5)},
		{"FD", append(f64(1.5, true), f64(-2, true)...), append(f64(1.5, false), f64(-2, false)...), []float64{1.5, -2}, []float64{1.5, -2}},
		{"US", []byte{1, 0, 9}, []byte{0, 1, 9}, uint64(1), uint64(1)}, // a byte left over is ignored
	} {
		if got, err := values.ConvertValue(tc.vr, tc.le, true); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s little endian % x: %#v %v, want %#v", tc.vr, tc.le, got, err, tc.want)
		}
		if got, err := values.ConvertValue(tc.vr, tc.be, false); err != nil || !reflect.DeepEqual(got, tc.wantBE) {
			t.Errorf("%s big endian % x: %#v %v, want %#v", tc.vr, tc.be, got, err, tc.wantBE)
		}
	}
	for _, vr := range []string{"US", "SS", "UL", "SL", "FL", "FD"} {
		if _, err := values.ConvertValue(vr, []byte{1}, true); err == nil {
			t.Errorf("%s: one byte was accepted", vr)
		}
	}
	// The text numbers keep their rules: the whole value parsed as one number, or
	// the text when it is not one.
	if got, _ := values.ConvertValue("DS", []byte(" 1.5 "), true); got != 1.5 {
		t.Errorf("DS: %#v", got)
	}
	if got, _ := values.ConvertValue("DS", []byte(`1\2`), true); got != `1\2` {
		t.Errorf("multi-valued DS: %#v", got)
	}
	if got, _ := values.ConvertValue("IS", []byte("-7"), true); got != int64(-7) {
		t.Errorf("IS: %#v", got)
	}
}

func f64(v float64, little bool) []byte {
	b := math.Float64bits(v)
	out := make([]byte, 8)
	for i := 0; i < 8; i++ {
		if little {
			out[i] = byte(b >> (8 * i))
		} else {
			out[7-i] = byte(b >> (8 * i))
		}
	}
	return out
}
