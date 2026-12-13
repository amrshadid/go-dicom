package values_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/values"
)

// TestDecodeNumbers: the numbers of every numeric VR in the type that holds
// them exactly: text numbers (DS, IS), the binary ones (SS, US, SL, UL, SV, UV,
// FL, FD), and the words OF, OD, OL and OV hold, with the byte order of the
// value.
func TestDecodeNumbers(t *testing.T) {
	le := true
	for _, c := range []struct {
		vr   string
		raw  []byte
		want values.Numbers
	}{
		{"DS", []byte(` 1.5\-2e1 `), values.Numbers{Float: []float64{1.5, -20}}},
		{"IS", []byte(`7\ -8`), values.Numbers{Signed: []int64{7, -8}}},
		{"SS", []byte{0xFE, 0xFF}, values.Numbers{Signed: []int64{-2}}},
		{"US", []byte{0xFF, 0xFF}, values.Numbers{Unsigned: []uint64{65535}}},
		{"SL", []byte{0, 0, 0, 0x80}, values.Numbers{Signed: []int64{math.MinInt32}}},
		{"UL", []byte{0xFF, 0xFF, 0xFF, 0xFF}, values.Numbers{Unsigned: []uint64{math.MaxUint32}}},
		{"SV", []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, values.Numbers{Signed: []int64{-1}}},
		{"UV", []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, values.Numbers{Unsigned: []uint64{math.MaxUint64}}},
		{"FL", []byte{0, 0, 0x80, 0x3F}, values.Numbers{Float: []float64{1}}},
		{"OF", []byte{0, 0, 0x80, 0x3F, 0, 0, 0, 0xC0}, values.Numbers{Float: []float64{1, -2}}},
		{"OD", f64(0.25, true), values.Numbers{Float: []float64{0.25}}},
		{"OL", []byte{1, 0, 0, 0}, values.Numbers{Unsigned: []uint64{1}}},
		{"OV", []byte{1, 0, 0, 0, 0, 0, 0, 0}, values.Numbers{Unsigned: []uint64{1}}},
	} {
		got, err := values.DecodeNumbers(c.vr, c.raw, le)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v, want %+v", c.vr, got, err, c.want)
		}
	}
	if got, _ := values.DecodeNumbers("US", []byte{0x12, 0x34}, false); got.Unsigned[0] != 0x1234 {
		t.Errorf("big endian: %+v", got)
	}
	for _, c := range []struct {
		vr  string
		raw string
	}{{"DS", "1\\x"}, {"IS", "1.5"}, {"DS", "NaN"}, {"US", "\x01"}, {"OB", "ab"}, {"PN", "a"}} {
		if _, err := values.DecodeNumbers(c.vr, []byte(c.raw), le); err == nil {
			t.Errorf("%s %q gave numbers", c.vr, c.raw)
		}
	}
	if n, err := values.DecodeNumbers("DS", nil, le); err != nil || n.Len() != 0 {
		t.Errorf("no value: %+v %v", n, err)
	}
	if got := (values.Numbers{Signed: []int64{-1, 2}}).Floats(); !reflect.DeepEqual(got, []float64{-1, 2}) {
		t.Errorf("Floats of signed: %v", got)
	}
	if got := (values.Numbers{Unsigned: []uint64{3}}).Floats(); !reflect.DeepEqual(got, []float64{3}) {
		t.Errorf("Floats of unsigned: %v", got)
	}
}
