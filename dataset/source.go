package dataset

import (
	"slices"

	"github.com/amrshadid/go-dicom/tag"
)

// SourceEncoding is how a data set was encoded in the file it was read
// from, as far as it is the data set's and not one element's: what an
// element was written as is its own (dataelem.DataElement.Original).
type SourceEncoding struct {
	// TransferSyntaxUID is the syntax the data set was read in: the one
	// its file meta named, or for a file without one the encoding the
	// reader found.
	TransferSyntaxUID string
	// Encoding is the uncompressed transfer syntax whose encoding the
	// reader read the data set in: Implicit VR Little Endian, Explicit VR
	// Little Endian or Explicit VR Big Endian. For a syntax PS3.6 defines
	// it is the encoding that syntax names; for one it does not, such as a
	// private syntax or a Transfer Syntax UID that is not a UID, it is the
	// encoding the reader found the data set in, which a writer that does
	// not know the syntax writes it in again. Empty when not known.
	Encoding string
	// CharacterSet is the Specific Character Set (0008,0005) the data set
	// declared, its values as written and trimmed of padding, nil when it
	// declared none. The reader decodes text to UTF-8 and the data set
	// then says ISO_IR 192 (PS3.5 6.1.2.5); this is what the file said.
	CharacterSet []string
	// UndefinedLength reports, for an item of a sequence, that the item
	// was closed by an Item Delimitation Item rather than given a length
	// (PS3.5 7.5.2).
	UndefinedLength bool
}

// SetSourceEncoding records how the data set was encoded in the file it
// was read from, and takes the elements it holds now as the ones read: a
// reader calls it once the data set is built. IsModified then reports an
// element added, changed or removed since.
func (ds *Dataset) SetSourceEncoding(e SourceEncoding) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	e.CharacterSet = slices.Clone(e.CharacterSet)
	ds.source = &e
	tags := slices.Clone(ds.order)
	slices.Sort(tags)
	ds.sourceTags = tags
}

// SourceEncoding returns how the data set was encoded in the file it was
// read from, and false for a data set that was not read from one.
func (ds *Dataset) SourceEncoding() (SourceEncoding, bool) {
	ds.mu.RLock()
	defer ds.mu.RUnlock()
	if ds.source == nil {
		return SourceEncoding{}, false
	}
	e := *ds.source
	e.CharacterSet = slices.Clone(e.CharacterSet)
	return e, true
}

// IsModified reports whether the element at t is not as it was read: added
// since, removed since, or holding another value or VR than the one it was
// read with (dataelem.DataElement.Original). Every element of a data set
// that was not read from a file is modified, and so is the Specific
// Character Set a reader adds over text it decoded from a guess, which the
// file did not have. A sequence that holds the items it was read with is
// not modified by a change inside an item; ask the item.
func (ds *Dataset) IsModified(t tag.Tag) bool {
	ds.mu.RLock()
	elem, present := ds.elements[uint32(t)]
	_, wasRead := slices.BinarySearch(ds.sourceTags, uint32(t))
	readFromFile := ds.source != nil
	ds.mu.RUnlock()
	if !readFromFile {
		return present
	}
	if !present {
		return wasRead
	}
	if !wasRead {
		return true
	}
	_, _, _, unchanged := elem.Original()
	return !unchanged
}
