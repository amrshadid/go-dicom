package values_test

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/values"
)

// TestConvertValueMultiValuedBinary checks that a binary number element with
// more than one value gives all of them, as a slice, where it used to give
// only the first. A single value is still the scalar it always was.
func TestConvertValueMultiValuedBinary(t *testing.T) {
	encode := func(order binary.ByteOrder, v any) []byte {
		var buf bytes.Buffer
		if err := binary.Write(&buf, order, v); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	for _, tc := range []struct {
		vr   string
		data any
		want any
	}{
		{"US", []uint16{512, 512}, []uint64{512, 512}},
		{"UL", []uint32{1, 70000, 3}, []uint64{1, 70000, 3}},
		{"SS", []int16{-1, 2}, []int64{-1, 2}},
		{"SL", []int32{-70000, 4}, []int64{-70000, 4}},
		{"FL", []float32{0.5, 1.5}, []float64{0.5, 1.5}},
		{"FD", []float64{0.25, -2}, []float64{0.25, -2}},
		{"US", []uint16{7}, uint64(7)},
		{"FD", []float64{1.5}, 1.5},
	} {
		for _, little := range []bool{true, false} {
			var order binary.ByteOrder = binary.BigEndian
			if little {
				order = binary.LittleEndian
			}
			got, err := values.ConvertValue(tc.vr, encode(order, tc.data), little)
			if err != nil {
				t.Errorf("%s little=%v: %v", tc.vr, little, err)
				continue
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s little=%v: got %#v, want %#v", tc.vr, little, got, tc.want)
			}
		}
	}
}
