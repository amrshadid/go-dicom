package dataset

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// Floats is the numbers of the element at t: every value of a DS, an IS or
// another text VR read as a decimal, or of an FL, FD, US, UL, SS or SL as the
// binary numbers they are. It is nil when the element is absent, has no value,
// or has a value that is not a number (a word, NaN or an infinity): one value
// that cannot be read makes the whole list unreadable, since the position of a
// number in the list is what says what it is.
func (ds *Dataset) Floats(t tag.Tag) []float64 {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	b, ok := elem.Bytes()
	if !ok {
		return nil
	}
	var out []float64
	switch elem.GetVR() {
	case dataelem.FL:
		for ; len(b) >= 4; b = b[4:] {
			out = append(out, float64(math.Float32frombits(binary.LittleEndian.Uint32(b))))
		}
	case dataelem.FD:
		for ; len(b) >= 8; b = b[8:] {
			out = append(out, math.Float64frombits(binary.LittleEndian.Uint64(b)))
		}
	case dataelem.US:
		for ; len(b) >= 2; b = b[2:] {
			out = append(out, float64(binary.LittleEndian.Uint16(b)))
		}
	case dataelem.UL:
		for ; len(b) >= 4; b = b[4:] {
			out = append(out, float64(binary.LittleEndian.Uint32(b)))
		}
	case dataelem.SS:
		for ; len(b) >= 2; b = b[2:] {
			out = append(out, float64(int16(binary.LittleEndian.Uint16(b))))
		}
	case dataelem.SL:
		for ; len(b) >= 4; b = b[4:] {
			out = append(out, float64(int32(binary.LittleEndian.Uint32(b))))
		}
	default:
		text := strings.TrimRight(string(b), " \x00")
		if strings.TrimSpace(text) == "" {
			return nil
		}
		for _, part := range strings.Split(text, `\`) {
			f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return nil
			}
			out = append(out, f)
		}
	}
	return out
}

// Ints is the whole numbers of the element at t, as Floats reads them: nil
// when there are none, or when a value is not a whole number that fits an int.
func (ds *Dataset) Ints(t tag.Tag) []int {
	floats := ds.Floats(t)
	if floats == nil {
		return nil
	}
	out := make([]int, len(floats))
	for i, f := range floats {
		if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return nil
		}
		out[i] = int(f)
	}
	return out
}
