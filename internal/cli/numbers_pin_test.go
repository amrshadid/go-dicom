package cli

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func leNums(size int, vals ...uint64) []byte {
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

// TestFormatNumbersIsPinned: the text show gives a number VR, a float as Go
// prints it for its own width, a tag as (gggg,eeee), and "not a number VR" for
// a length that is not whole or for no bytes.
func TestFormatNumbersIsPinned(t *testing.T) {
	f32 := func(f float32) uint64 { return uint64(math.Float32bits(f)) }
	for _, c := range []struct {
		vr    string
		raw   []byte
		want  string
		count int
		ok    bool
	}{
		{"US", leNums(2, 0, 65535), `0\65535`, 2, true},
		{"SS", leNums(2, 0xfffe), "-2", 1, true},
		{"UL", leNums(4, 4294967295), "4294967295", 1, true},
		{"SL", leNums(4, 0xfffeee90, 5), `-70000\5`, 2, true},
		{"UV", leNums(8, math.MaxUint64), "18446744073709551615", 1, true},
		{"SV", leNums(8, math.MaxUint64, 1<<63), `-1\-9223372036854775808`, 2, true},
		{"FL", leNums(4, f32(0.1), f32(1.5), f32(float32(math.Inf(1))), f32(float32(math.NaN())), f32(1e-30)), `0.1\1.5\+Inf\NaN\1e-30`, 5, true},
		{"FD", leNums(8, math.Float64bits(0.1), math.Float64bits(1.0/3), math.Float64bits(math.Inf(-1))), `0.1\0.3333333333333333\-Inf`, 3, true},
		{"AT", leNums(2, 0x0028, 0x0010, 0x7fe0, 0x0010), `(0028,0010)\(7FE0,0010)`, 2, true},
		{"US", []byte{1}, "", 0, false},
		{"UL", leNums(4, 1, 2)[:7], "", 0, false},
		{"AT", []byte{1, 2, 3}, "", 0, false},
		{"US", nil, "", 0, false},
		{"OW", leNums(2, 1), "", 0, false},
		{"CS", []byte("A"), "", 0, false},
	} {
		text, n, ok := formatNumbers(c.vr, c.raw)
		if text != c.want || n != c.count || ok != c.ok {
			t.Errorf("%s % x: got %q %d %v, want %q %d %v", c.vr, c.raw, text, n, ok, c.want, c.count, c.ok)
		}
	}
}

// TestDcmdumpFloatsAndIntegersArePinned: dcmdump's own %g spelling of a float
// of 4 or 8 bytes (9, 16 or 17 digits), nan and inf, the unsigned words of OL
// and OV, and that bytes after the last whole value are not printed.
func TestDcmdumpFloatsAndIntegersArePinned(t *testing.T) {
	f32 := func(f float32) uint64 { return uint64(math.Float32bits(f)) }
	p := &dcmdumpPrinter{long: true}
	for _, c := range []struct {
		raw  []byte
		size int
		want string
	}{
		{leNums(4, f32(0.1), f32(1.5), f32(float32(math.Inf(-1))), f32(float32(math.NaN()))), 4, `0.100000001\1.5\-inf\nan`},
		{append(leNums(4, f32(2)), 7, 7), 4, `2`},
		{leNums(8, math.Float64bits(0.1), math.Float64bits(1.0/3), math.Float64bits(math.Inf(1)), math.Float64bits(5e-324)), 8, `0.1\0.3333333333333333\inf\4.9406564584124654e-324`},
		{[]byte{1, 2}, 4, ``},
	} {
		if got := p.floats(c.raw, c.size); got != c.want {
			t.Errorf("floats(% x, %d) = %q, want %q", c.raw, c.size, got, c.want)
		}
	}
	for _, c := range []struct {
		raw  []byte
		size int
		want string
	}{
		{leNums(4, 1, 4294967295), 4, `1\4294967295`},
		{leNums(8, math.MaxUint64, 0), 8, `18446744073709551615\0`},
		{[]byte{1, 2}, 4, ``},
	} {
		if got := p.integers(c.raw, c.size); got != c.want {
			t.Errorf("integers(% x, %d) = %q, want %q", c.raw, c.size, got, c.want)
		}
	}
	if got := fmt.Sprint(p.numbers("AT", leNums(2, 0x7fe0, 0x0010))); got != `(7fe0,0010)` {
		t.Errorf("numbers AT = %q", got)
	}
}
