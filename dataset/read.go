package dataset

import (
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The readers below take a value of an attribute through dataelem.DataElement's
// Text and Bytes, so that the result is the same whether the value is held as
// the bytes of a file, a string, a list of strings or a Go number. They do not
// decode a character set; GetTextValue does, for the attributes that need it.

// Text is the value of the element at t as text with its padding removed, and
// whether the data set has the element and a text for it.
func (ds *Dataset) Text(t tag.Tag) (string, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return "", false
	}
	return elem.Text()
}

// TextOrEmpty is Text without the second result: "" for an element the data set
// does not have.
func (ds *Dataset) TextOrEmpty(t tag.Tag) string {
	s, _ := ds.Text(t)
	return s
}

// Values is the values of the element at t, split at the backslash and trimmed
// of spaces: nil when the element is absent or has no value. Under GBK or
// GB18030 a backslash byte that is the second byte of a character does not
// split (charset.SplitValues).
func (ds *Dataset) Values(t tag.Tag) []string {
	s, _ := ds.Text(t)
	if s == "" {
		return nil
	}
	var encodings []string
	if cs := ds.GetCharacterSet(); cs != nil {
		encodings = cs.Encodings
	}
	parts := charset.SplitValues([]byte(s), encodings)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// Uint is the unsigned number the element at t holds: the first two bytes of a
// US, the first four of a UL, and for any other VR the number its text gives
// (an IS). The second result is false when there is no such number.
func (ds *Dataset) Uint(t tag.Tag) (uint32, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return 0, false
	}
	b, ok := elem.Bytes()
	if !ok {
		return 0, false
	}
	switch elem.GetVR() {
	case dataelem.US:
		if len(b) >= 2 {
			return uint32(b[0]) | uint32(b[1])<<8, true
		}
	case dataelem.UL:
		if len(b) >= 4 {
			return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, true
		}
	default:
		n, err := strconv.ParseUint(strings.TrimSpace(strings.TrimRight(string(b), " \x00")), 10, 32)
		return uint32(n), err == nil
	}
	return 0, false
}

// Items is the items of the sequence at t: nil when the data set has no such
// sequence, and an empty list for a sequence with no items.
func (ds *Dataset) Items(t tag.Tag) []*Dataset {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	out := make([]*Dataset, 0, seq.Length())
	for i := 0; i < seq.Length(); i++ {
		item, err := seq.Get(i)
		if err != nil {
			return nil
		}
		inner, _ := item.(*Dataset)
		if inner == nil {
			return nil
		}
		out = append(out, inner)
	}
	return out
}

// FirstItem is the first item of the sequence at t, nil when there is none.
func (ds *Dataset) FirstItem(t tag.Tag) *Dataset { return ds.Item(t, 0) }

// Item is item n, counted from 0, of the sequence at t, nil when the data set
// has no such sequence or the sequence has no item n. It reads that item
// alone, so a loop over a frame's functional groups costs the same at any
// number of frames.
func (ds *Dataset) Item(t tag.Tag, n int) *Dataset {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok || n < 0 || n >= seq.Length() {
		return nil
	}
	item, err := seq.Get(n)
	if err != nil {
		return nil
	}
	inner, _ := item.(*Dataset)
	return inner
}

// FrameGroup is the first item of the functional group sequence at t for a
// frame: the one in the frame's Per-Frame Functional Groups item if it has one,
// else the one in the Shared Functional Groups item (PS3.3 C.7.6.16). shared may
// be nil.
func FrameGroup(frame, shared *Dataset, t tag.Tag) *Dataset {
	if frame != nil {
		if item := frame.FirstItem(t); item != nil {
			return item
		}
	}
	if shared != nil {
		return shared.FirstItem(t)
	}
	return nil
}
