package dicomjson

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func le(size int, vals ...uint64) []byte {
	var b []byte
	for _, v := range vals {
		switch size {
		case 2:
			b = binary.LittleEndian.AppendUint16(b, uint16(v))
		case 4:
			b = binary.LittleEndian.AppendUint32(b, uint32(v))
		default:
			b = binary.LittleEndian.AppendUint64(b, v)
		}
	}
	return b
}

// TestRenderValuesNumbersArePinned: the model's numbers, with their Go types
// (they are what MarshalJSON prints and what other packages type-switch on),
// the spellings of a non-finite float, and what a text number that is not
// one becomes.
func TestRenderValuesNumbersArePinned(t *testing.T) {
	neg := func(v int64) uint64 { return uint64(v) }
	for _, c := range []struct {
		vr   string
		raw  []byte
		want string
	}{
		{"US", le(2, 1, 65535), "[]interface {}{0x1, 0xffff}"},
		{"SS", le(2, neg(-2), 7), "[]interface {}{-2, 7}"},
		{"UL", le(4, 4294967295), "[]interface {}{0xffffffff}"},
		{"SL", le(4, neg(-70000)&0xffffffff), "[]interface {}{-70000}"},
		{"UV", le(8, math.MaxUint64), "[]interface {}{0xffffffffffffffff}"},
		{"SV", le(8, neg(-5)), "[]interface {}{-5}"},
		{"FL", le(4, uint64(math.Float32bits(1.5)), uint64(math.Float32bits(float32(math.Inf(1)))), uint64(math.Float32bits(float32(math.Inf(-1)))), uint64(math.Float32bits(float32(math.NaN())))), `[]interface {}{1.5, "inf", "-inf", "NaN"}`},
		{"FD", le(8, math.Float64bits(-0.25), math.Float64bits(math.NaN())), `[]interface {}{-0.25, "NaN"}`},
		{"US", nil, "[]interface {}{}"},
		{"DS", []byte("1.5\\ 2 \\\\-3e2 "), "[]interface {}{1.5, 2, interface {}(nil), -300}"},
		{"DS", []byte("inf\\nan\\abc"), `[]interface {}{"inf", "nan", "abc"}`},
		{"IS", []byte(" 12\\-4\\1A\\1.5"), `[]interface {}{12, -4, "1A", "1.5"}`},
		{"IS", []byte("99999999999999999999"), `[]interface {}{"99999999999999999999"}`},
		{"DS", []byte("  "), "[]interface {}(nil)"},
	} {
		got, err := RenderValues(c.vr, c.raw)
		if err != nil {
			t.Fatalf("%s: %v", c.vr, err)
		}
		if s := fmt.Sprintf("%#v", got); s != c.want {
			t.Errorf("%s % x: got %s, want %s", c.vr, c.raw, s, c.want)
		}
	}
	for vr, raw := range map[string][]byte{"US": {1}, "UL": {1, 2, 3, 4, 5}, "FD": make([]byte, 12)} {
		_, err := RenderValues(vr, raw)
		if err == nil {
			t.Errorf("%s of %d bytes accepted", vr, len(raw))
		}
	}
	_, err := RenderValues("UL", []byte{1, 2, 3, 4, 5})
	if want := "a UL value of 5 bytes is not a whole number of 4-byte values"; err == nil || err.Error() != want {
		t.Errorf("error %v, want %q", err, want)
	}
}
