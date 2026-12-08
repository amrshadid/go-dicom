package dataset

import (
	"math"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/values"
)

// numbersOf reads the numbers of the element at t by values.DecodeNumbers, the
// one decoder of them. A VR that holds no numbers of a type of its own (a
// string VR, UN, as an element read without its VR is) is read as decimal text,
// since that is what a number held there is.
func (ds *Dataset) numbersOf(t tag.Tag) (values.Numbers, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return values.Numbers{}, false
	}
	b, ok := elem.Bytes()
	if !ok {
		return values.Numbers{}, false
	}
	vr := string(elem.GetVR())
	if vr != "IS" && !vrfacts.HasNumberType(vr) {
		vr = "DS"
	}
	n, err := values.DecodeNumbers(vr, b, true)
	if err != nil || n.Len() == 0 {
		return values.Numbers{}, false
	}
	return n, true
}

// Floats is the numbers of the element at t: every value of a DS or an IS (or a
// string VR holding decimals) read as a decimal, or of an FL, FD, US, UL, SS,
// SL, SV, UV or of the words OF, OD, OL and OV as the binary numbers they are,
// by [values.DecodeNumbers]. It is nil when the element is absent, has no value,
// or has a value that is not a number (a word, NaN or an infinity): one value
// that cannot be read makes the whole list unreadable, since the position of a
// number in the list is what says what it is.
func (ds *Dataset) Floats(t tag.Tag) []float64 {
	n, ok := ds.numbersOf(t)
	if !ok {
		return nil
	}
	return n.Floats()
}

// Ints is the whole numbers of the element at t, as Floats reads them but
// without the loss a float makes of a 64-bit value: nil when there are none,
// or when a value is not a whole number or does not fit an int.
func (ds *Dataset) Ints(t tag.Tag) []int {
	n, ok := ds.numbersOf(t)
	if !ok {
		return nil
	}
	out := make([]int, 0, n.Len())
	for _, v := range n.Signed {
		if int64(int(v)) != v {
			return nil
		}
		out = append(out, int(v))
	}
	for _, v := range n.Unsigned {
		if v > math.MaxInt {
			return nil
		}
		out = append(out, int(v))
	}
	for _, f := range n.Float {
		if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return nil
		}
		out = append(out, int(f))
	}
	return out
}
