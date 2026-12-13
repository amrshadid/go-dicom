package element

import (
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
)

// TestDecodersArePinned: every decoder of a number, in both byte orders, reads
// the first value of longer data and refuses data shorter than one value with
// the message it always gave.
func TestDecodersArePinned(t *testing.T) {
	for _, order := range []filebase.ByteOrder{filebase.LittleEndian, filebase.BigEndian} {
		ve := NewValueEncoder(order)
		u16 := ve.EncodeUint16(0xfffe)
		u32 := ve.EncodeUint32(0xfffeee90)
		f32 := ve.EncodeFloat32(-1.5)
		f64 := ve.EncodeFloat64(0.1)
		tail := []byte{9, 9, 9, 9, 9, 9, 9, 9}

		if v, err := ve.DecodeUint16(append(append([]byte{}, u16...), tail...)); err != nil || v != 0xfffe {
			t.Errorf("%v uint16 %v %v", order, v, err)
		}
		if v, err := ve.DecodeInt16(u16); err != nil || v != -2 {
			t.Errorf("%v int16 %v %v", order, v, err)
		}
		if v, err := ve.DecodeUint32(append(append([]byte{}, u32...), tail...)); err != nil || v != 0xfffeee90 {
			t.Errorf("%v uint32 %v %v", order, v, err)
		}
		if v, err := ve.DecodeInt32(u32); err != nil || v != -70000 {
			t.Errorf("%v int32 %v %v", order, v, err)
		}
		if v, err := ve.DecodeFloat32(f32); err != nil || v != -1.5 {
			t.Errorf("%v float32 %v %v", order, v, err)
		}
		if v, err := ve.DecodeFloat64(append(append([]byte{}, f64...), tail...)); err != nil || v != 0.1 {
			t.Errorf("%v float64 %v %v", order, v, err)
		}
		nan := ve.EncodeFloat64(math.NaN())
		if v, err := ve.DecodeFloat64(nan); err != nil || !math.IsNaN(v) {
			t.Errorf("%v nan %v %v", order, v, err)
		}
		for name, f := range map[string]func([]byte) error{
			"uint16":  func(b []byte) error { _, err := ve.DecodeUint16(b); return err },
			"uint32":  func(b []byte) error { _, err := ve.DecodeUint32(b); return err },
			"float64": func(b []byte) error { _, err := ve.DecodeFloat64(b); return err },
		} {
			size := map[string]int{"uint16": 2, "uint32": 4, "float64": 8}[name]
			err := f(make([]byte, size-1))
			want := "insufficient data for " + name + ": got " + string(rune('0'+size-1)) + " bytes"
			if err == nil || err.Error() != want {
				t.Errorf("%v %s: error %v, want %q", order, name, err, want)
			}
		}
		if _, err := ve.DecodeFloat32(make([]byte, 3)); err == nil || err.Error() != "insufficient data for uint32: got 3 bytes" {
			t.Errorf("%v float32 short: %v", order, err)
		}
		if _, err := ve.DecodeInt16(nil); err == nil || err.Error() != "insufficient data for uint16: got 0 bytes" {
			t.Errorf("%v int16 short: %v", order, err)
		}
	}
}
