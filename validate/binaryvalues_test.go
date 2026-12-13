package validate

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// binaryValues reads the size of one value from the shared VR facts; each
// binary number VR and AT renders as before, and a length that is not a whole
// number of values gives nothing.
func TestBinaryValuesRendersEveryBinaryNumberVR(t *testing.T) {
	le16 := func(v ...uint16) []byte {
		b := make([]byte, 2*len(v))
		for i, x := range v {
			binary.LittleEndian.PutUint16(b[2*i:], x)
		}
		return b
	}
	le32 := func(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }
	le64 := func(v uint64) []byte { b := make([]byte, 8); binary.LittleEndian.PutUint64(b, v); return b }
	cases := []struct {
		vr   dataelem.VR
		raw  []byte
		want []string
	}{
		{dataelem.US, le16(1, 65535), []string{"1", "65535"}},
		{dataelem.SS, le16(0xFFFF), []string{"-1"}},
		{dataelem.AT, le16(0x0018, 0x1063), []string{"00181063"}},
		{dataelem.UL, le32(4000000000), []string{"4000000000"}},
		{dataelem.SL, le32(0xFFFFFFFE), []string{"-2"}},
		{dataelem.FL, le32(math.Float32bits(1.5)), []string{"1.5"}},
		{dataelem.FD, le64(math.Float64bits(-0.25)), []string{"-0.25"}},
		{dataelem.UV, le64(1 << 63), []string{"9223372036854775808"}},
		{dataelem.SV, le64(math.MaxUint64), []string{"-1"}},
		{dataelem.FL, le32(math.Float32bits(0.1)), []string{"0.1"}},
		{dataelem.FL, append(le32(math.Float32bits(float32(math.Inf(1)))), le32(math.Float32bits(float32(math.NaN())))...), []string{"+Inf", "NaN"}},
		{dataelem.FD, le64(math.Float64bits(math.Inf(-1))), []string{"-Inf"}},
		{dataelem.AT, append(le16(0x0018, 0x1063), le16(0x7FE0, 0x0010)...), []string{"00181063", "7FE00010"}},
		{dataelem.US, []byte{1, 2, 3}, nil},
		{dataelem.OB, []byte{1, 2}, nil},
	}
	for _, c := range cases {
		if got := binaryValues(c.vr, c.raw); !slices.Equal(got, c.want) {
			t.Errorf("binaryValues(%s, % X) = %q, want %q", c.vr, c.raw, got, c.want)
		}
	}
}
