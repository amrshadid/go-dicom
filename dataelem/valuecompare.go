package dataelem

import (
	"bytes"
	"fmt"
)

// CompareValues reports whether the values of two elements differ, and for
// values that both hold as bytes the offset of the first byte that does. It is
// -1 when the values are equal, or when one of them is not bytes, as a
// sequence or a value left in a file is not.
//
// Values are compared as what they mean and not as the Go type they are held
// in: a uint16 and an int that hold the same number are equal, and so are two
// texts that differ only by the space or NUL that pads them to an even length
// (PS3.5 6.2). Anything else is compared byte for byte, the bytes being those
// the file writer would write (Bytes).
//
// DataElement.Equals and dataset.Diff both compare by this.
func CompareValues(a, b *DataElement) (differs bool, first int64) {
	ba, okA := a.Bytes()
	bb, okB := b.Bytes()
	if !okA || !okB {
		// Not bytes either side can be asked for: the Go values.
		if fmt.Sprint(a.GetValue()) == fmt.Sprint(b.GetValue()) {
			return false, -1
		}
		return true, -1
	}
	if a.isText() && b.isText() {
		ba, bb = bytes.TrimRight(ba, " \x00"), bytes.TrimRight(bb, " \x00")
	}
	if bytes.Equal(ba, bb) {
		return false, -1
	}
	n := min(len(ba), len(bb))
	for i := 0; i < n; i++ {
		if ba[i] != bb[i] {
			return true, int64(i)
		}
	}
	return true, int64(n)
}

// isText reports whether the element's VR holds text.
func (de *DataElement) isText() bool {
	info := GetVRInfo(de.GetVR())
	return info != nil && info.IsText
}
