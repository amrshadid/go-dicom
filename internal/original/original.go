// Package original carries how a data element was encoded in the file it was
// read from, from the reader that knows it to the writer that keeps it.
//
// A data element holds what it was read as in unexported fields
// (dataelem.DataElement.Original reads them), so nothing outside the module
// can claim an encoding a file never had. The reader is in another package,
// so it attaches them through the functions here, which package dataelem
// sets when it is loaded. filewriter reads them the same way, to see the one
// thing the exported accessor leaves out: an element the reader added.
package original

// Element is how a data element was encoded in its file.
type Element struct {
	// Raw is the value as read, before its text was decoded: the bytes of
	// the file, little endian where the reader swaps a big endian value.
	// Nil for a sequence and for a value left in the file.
	Raw []byte
	// VR is the VR the file wrote, empty for an element written implicitly.
	VR string
	// UndefinedLength reports that the file gave the element length
	// 0xFFFFFFFF and closed it with a Sequence Delimitation Item.
	UndefinedLength bool
	// Added marks an element the file did not have and the reader made:
	// the Specific Character Set declaration it adds over text it decoded
	// from a guess.
	Added bool
}

// Attach records e as how elem, a *dataelem.DataElement, was read. elem
// already holds what the reader made of the value, so a later change to its
// value or its VR is seen. Set by package dataelem.
var Attach func(elem any, e Element)

// Of returns how elem was read, and false when it was not read from a file
// or has been changed since. Set by package dataelem.
var Of func(elem any) (Element, bool)

// Carry gives to, a copy of from that holds a copy of its value, the
// original from has, when from is unchanged, with Raw bytes of its own so an
// edit made in place to from does not reach it. Set by package dataelem.
var Carry func(from, to any)
