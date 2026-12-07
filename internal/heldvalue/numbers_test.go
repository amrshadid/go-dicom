package heldvalue_test

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/heldvalue"
	"github.com/amrshadid/go-dicom/tag"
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

// TestNumbersAreHeldAsTheTypeOfTheirVR pins the Go type and value of each
// number VR, one or several, and that a length that is not a whole number of
// values stays bytes.
func TestNumbersAreHeldAsTheTypeOfTheirVR(t *testing.T) {
	neg := func(v int64) uint64 { return uint64(v) }
	for _, c := range []struct {
		vr   dataelem.VR
		raw  []byte
		want string
	}{
		{dataelem.US, words(2, 65535), "uint16 65535"},
		{dataelem.US, words(2, 1, 2, 3), "[]uint16 [1 2 3]"},
		{dataelem.SS, words(2, neg(-2)), "int16 -2"},
		{dataelem.SS, words(2, neg(-2), 9), "[]int16 [-2 9]"},
		{dataelem.UL, words(4, 4000000000), "uint32 4000000000"},
		{dataelem.UL, words(4, 1, 2), "[]uint32 [1 2]"},
		{dataelem.SL, words(4, neg(-70000)&0xffffffff), "int32 -70000"},
		{dataelem.SL, words(4, neg(-1)&0xffffffff, 5), "[]int32 [-1 5]"},
		{dataelem.FL, words(4, uint64(math.Float32bits(1.5))), "float32 1.5"},
		{dataelem.FL, words(4, uint64(math.Float32bits(1.5)), uint64(math.Float32bits(-2))), "[]float32 [1.5 -2]"},
		{dataelem.FD, words(8, math.Float64bits(0.1)), "float64 0.1"},
		{dataelem.FD, words(8, math.Float64bits(0.1), math.Float64bits(3)), "[]float64 [0.1 3]"},
		{dataelem.AT, words(2, 0x0028, 0x0010), "tag.Tag (0028,0010)"},
		{dataelem.AT, words(2, 0x0028, 0x0010, 0x7fe0, 0x0010), "[]tag.Tag [(0028,0010) (7FE0,0010)]"},
		{dataelem.US, []byte{1, 2, 3}, "[]uint8 [1 2 3]"},
		{dataelem.FL, []byte{1, 2, 3, 4, 5}, "[]uint8 [1 2 3 4 5]"},
		{dataelem.AT, []byte{1, 2, 3}, "[]uint8 [1 2 3]"},
		{dataelem.US, nil, "[]uint8 []"},
	} {
		ds := dataset.NewDataset()
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0009, 0x1001), c.vr, c.raw))
		out := heldvalue.AsGoValues(ds)
		elem, ok := out.Get(tag.New(0x0009, 0x1001))
		if !ok {
			t.Fatalf("%s: element lost", c.vr)
		}
		v := elem.GetValue()
		got := fmt.Sprintf("%T %v", v, v)
		if got != c.want {
			t.Errorf("%s % x: got %q, want %q", c.vr, c.raw, got, c.want)
		}
	}
}
