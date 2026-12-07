package dataelem

import (
	"bytes"
	"reflect"

	"github.com/amrshadid/go-dicom/internal/original"
)

// originalRecord is how an element was encoded in its file, and what the
// element held when the reader made it, to tell whether it has changed
// since. It is never changed once made. A copy of the element gets a record
// of its own, with Raw bytes of its own, so it shares no mutable state.
type originalRecord struct {
	encoded original.Element
	// vr and value are what the element held when it was read. Value is an
	// exported field, set directly as often as through SetValue, so a change
	// is found by comparing, not by catching every way of making one.
	vr    VR
	value any
	// text is a copy of the value bytes when they are not Raw's own: text
	// the reader decoded into new bytes. A change made in place to those
	// bytes is then seen too. Where the value is Raw, a change in place is
	// a change to Raw as well, and writing Raw writes it.
	text []byte
}

func init() {
	original.Attach = func(elem any, e original.Element) {
		if de, ok := elem.(*DataElement); ok {
			de.attachOriginal(e)
		}
	}
	original.Of = func(elem any) (original.Element, bool) {
		de, ok := elem.(*DataElement)
		if !ok {
			return original.Element{}, false
		}
		return de.original()
	}
	original.Carry = func(from, to any) {
		src, ok1 := from.(*DataElement)
		dst, ok2 := to.(*DataElement)
		if !ok1 || !ok2 {
			return
		}
		e, unchanged := src.original()
		if !unchanged {
			return
		}
		// The copy gets bytes of its own. Raw shared with from would let an
		// edit made in place to from's value, which is Raw when the reader
		// kept the bytes it read, reach the copy's original, and a writer
		// keeping the file as it was would write the edit for the copy.
		// Where from's value is Raw, the copy's value takes Raw's place, as
		// for an element the reader made.
		if e.Raw != nil {
			srcValue, _ := src.GetValue().([]byte)
			dstValue, own := dst.GetValue().([]byte)
			if own && sameBytes(srcValue, e.Raw) && bytes.Equal(dstValue, e.Raw) {
				e.Raw = dstValue
			} else {
				e.Raw = bytes.Clone(e.Raw)
			}
		}
		dst.attachOriginal(e)
	}
}

// attachOriginal records e as how de was read, against what de holds now.
func (de *DataElement) attachOriginal(e original.Element) {
	de.mu.Lock()
	defer de.mu.Unlock()
	record := &originalRecord{encoded: e, vr: de.VR, value: de.Value}
	if b, ok := de.Value.([]byte); ok && !sameBytes(b, e.Raw) {
		record.text = bytes.Clone(b)
	}
	de.orig = record
}

// original is how de was read, and false when it was not read from a file
// or has changed since.
func (de *DataElement) original() (original.Element, bool) {
	de.mu.RLock()
	defer de.mu.RUnlock()
	o := de.orig
	if o == nil || de.VR != o.vr || !sameValue(de.Value, o.value) {
		return original.Element{}, false
	}
	if o.text != nil && !bytes.Equal(de.Value.([]byte), o.text) {
		return original.Element{}, false
	}
	return o.encoded, true
}

// Original reports how the element was encoded in the file it was read
// from: its value bytes as read (raw), before the reader decoded their text
// into UTF-8, the VR the file wrote (empty for an element written
// implicitly; UN for one the reader read as the dictionary's VR, PS3.5
// 6.2.2 Note 2), and whether its length was undefined (a sequence closed by
// a delimiter, PS3.5 7.5). A big endian value's raw bytes are little endian,
// as the reader holds every value.
//
// ok is false for an element that was not read from a file, and for one
// whose value or VR has changed since it was read: an element is unchanged
// while it holds the value it was read with. A writer keeping a file as it
// was (filewriter.WriteOptions.Preserve) writes an unchanged element from
// what this reports, and a changed one from its value. Raw is nil for a
// sequence, whose items are data sets of their own, and for a value left in
// the file.
func (de *DataElement) Original() (raw []byte, vr string, undefinedLength bool, ok bool) {
	e, ok := de.original()
	if !ok || e.Added {
		return nil, "", false, false
	}
	return e.Raw, e.VR, e.UndefinedLength, true
}

// sameBytes reports whether a and b are the same bytes in memory, not merely
// equal ones.
func sameBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	return len(a) == 0 || &a[0] == &b[0]
}

// sameValue reports whether a and b are the same value: the same bytes, the
// same slice or map, the same pointer, or equal values of a comparable type.
// A value replaced by an equal copy is a different value, which a writer
// then writes from the copy, so nothing is lost by calling it changed.
func sameValue(a, b any) bool {
	if ab, ok := a.([]byte); ok {
		bb, ok := b.([]byte)
		return ok && sameBytes(ab, bb)
	}
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	switch va.Kind() {
	case reflect.Slice:
		return va.Len() == vb.Len() && va.Pointer() == vb.Pointer()
	case reflect.Map, reflect.Func, reflect.Chan:
		return va.Pointer() == vb.Pointer()
	}
	if !va.Comparable() {
		return false
	}
	return va.Equal(vb)
}
