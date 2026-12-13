package dicomxml

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func words(size int, vals ...uint64) []byte {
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

// TestBinaryNumbersAreWrittenAsPinned: the text of each number VR, a float
// with the digits it takes to read back (32 or 64 bits), the names of a
// non-finite float, and the error of a length that is not whole.
func TestBinaryNumbersAreWrittenAsPinned(t *testing.T) {
	f32 := func(f float32) uint64 { return uint64(math.Float32bits(f)) }
	for _, c := range []struct {
		vr   string
		raw  []byte
		want string
	}{
		{"US", words(2, 0, 65535), `[]string{"0", "65535"}`},
		{"SS", words(2, 0xfffe, 7), `[]string{"-2", "7"}`},
		{"UL", words(4, 4294967295), `[]string{"4294967295"}`},
		{"SL", words(4, 0xfffeee90), `[]string{"-70000"}`},
		{"UV", words(8, math.MaxUint64), `[]string{"18446744073709551615"}`},
		{"SV", words(8, math.MaxUint64, 1<<63), `[]string{"-1", "-9223372036854775808"}`},
		{"FL", words(4, f32(0.1), f32(1.5), f32(float32(math.Inf(1))), f32(float32(math.Inf(-1))), f32(float32(math.NaN())), f32(1e-30)),
			`[]string{"0.1", "1.5", "inf", "-inf", "NaN", "1e-30"}`},
		{"FD", words(8, math.Float64bits(0.1), math.Float64bits(1.0/3), math.Float64bits(math.Copysign(0, -1)), math.Float64bits(math.NaN()), math.Float64bits(1e300)),
			`[]string{"0.1", "0.3333333333333333", "-0", "NaN", "1e+300"}`},
		{"US", nil, `[]string{}`},
	} {
		got, err := binaryNumbers(c.vr, c.raw)
		if err != nil {
			t.Fatalf("%s: %v", c.vr, err)
		}
		if s := fmt.Sprintf("%#v", got); s != c.want {
			t.Errorf("%s: got %s, want %s", c.vr, s, c.want)
		}
	}
	_, err := binaryNumbers("FD", make([]byte, 12))
	if want := "a FD value of 12 bytes is not a whole number of 8-byte values"; err == nil || err.Error() != want {
		t.Errorf("error %v, want %q", err, want)
	}
}
