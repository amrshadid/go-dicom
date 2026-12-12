package dataset

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/original"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Dataset represents an in-memory DICOM dataset.
// It holds a collection of data elements indexed by tag for fast access.
// All operations are thread-safe using sync.RWMutex.
type Dataset struct {
	mu       sync.RWMutex                     // Protects concurrent access
	elements map[uint32]*dataelem.DataElement // Tag -> DataElement mapping
	order    []uint32                         // Maintains insertion order
	parent   *Dataset                         // Parent dataset (for sequences)

	// transferSyntaxUID records how the data set was encoded, when the caller
	// knows. It is not an element: (0002,0010) lives in the file meta header,
	// which is not part of the data set, so a Dataset built from a file would
	// otherwise have no way to learn how its own pixel data is compressed.
	//
	// Empty means unknown, which is the case for a Dataset assembled by hand.
	// Pixel access falls back to inspecting the data when it is empty.
	transferSyntaxUID string

	// source is how the data set was encoded in the file it was read from,
	// and sourceTags the tags it held then, in ascending order; nil for a
	// data set that was not read. See SourceEncoding and IsModified.
	source     *SourceEncoding
	sourceTags []uint32
}

// NewDataset creates a new empty DICOM dataset.
func NewDataset() *Dataset {
	return &Dataset{
		elements: make(map[uint32]*dataelem.DataElement),
		order:    make([]uint32, 0),
	}
}

// SetTransferSyntaxUID records how this data set was encoded.
//
// Readers set this from the file meta header. It matters for pixel data:
// whether PixelData is raw or encapsulated, and which codec compressed it, are
// properties of the transfer syntax and cannot be derived from the data set's
// own elements.
func (ds *Dataset) SetTransferSyntaxUID(uid string) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	ds.transferSyntaxUID = uid
}

// TransferSyntaxUID returns the transfer syntax this data set was encoded with,
// or an empty string if it is unknown.
func (ds *Dataset) TransferSyntaxUID() string {
	ds.mu.RLock()
	defer ds.mu.RUnlock()
	return ds.transferSyntaxUID
}

// Add adds a data element to the dataset.
// If the tag already exists, it replaces the existing element.
// Elements are validated against the DICOM dictionary for semantic checks.
// Validation is non-fatal; warnings are printed but the element is added.
func (ds *Dataset) Add(elem *dataelem.DataElement) error {
	return ds.AddWithContext(context.Background(), elem)
}

// AddWithContext is Add, logging its validation warnings to the logger ctx
// carries (config.WithLogger) instead of config.Logger. A file read with a
// logger of its own builds its data set this way, so that nothing the read
// does reaches the global logger.
func (ds *Dataset) AddWithContext(ctx context.Context, elem *dataelem.DataElement) error {
	if elem == nil {
		return fmt.Errorf("element is nil")
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()

	// Every form DataElement.Tag reads is a tag: tag.Tag, uint32, an integer
	// that fits, a "(gggg,eeee)" string. Asserting tag.Tag alone refused an
	// element built as NewDataElement(0x00100010, ...), which the element
	// itself reads as Patient Name.
	t, ok := elem.Tag()
	if !ok {
		return fmt.Errorf("invalid tag type %T: %v", elem.GetTag(), elem.GetTag())
	}
	tagVal := uint32(t)

	// Perform semantic validation against DICOM dictionary.
	// Non-fatal; logs through the configurable logger and continues, at the
	// level validateElementSemantics gives.
	if level, err := validateElementSemantics(t, elem); err != nil {
		config.LoggerFromContext(ctx).Log(ctx, level, "dataset: semantic validation",
			"tag", t.String(), "err", err)
	}

	// Add to order if new tag
	if _, exists := ds.elements[tagVal]; !exists {
		ds.order = append(ds.order, tagVal)
	}

	// Store or replace element
	ds.elements[tagVal] = elem
	return nil
}

// Get retrieves a data element by tag.
func (ds *Dataset) Get(t tag.Tag) (*dataelem.DataElement, bool) {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	elem, exists := ds.elements[uint32(t)]
	return elem, exists
}

// Contains checks if a tag exists in the dataset.
func (ds *Dataset) Contains(t tag.Tag) bool {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	_, exists := ds.elements[uint32(t)]
	return exists
}

// Remove removes a data element by tag.
// Returns false if the tag does not exist in the dataset.
func (ds *Dataset) Remove(t tag.Tag) bool {
	ds.mu.Lock()
	defer ds.mu.Unlock()

	tagVal := uint32(t)
	if _, exists := ds.elements[tagVal]; !exists {
		return false
	}

	// Remove from map
	delete(ds.elements, tagVal)

	// Remove from insertion order slice
	for i, v := range ds.order {
		if v == tagVal {
			ds.order = append(ds.order[:i], ds.order[i+1:]...)
			break
		}
	}

	return true
}

// ElementsInTagOrder returns all data elements in ascending tag order, the
// order PS3.5 7.1 requires a data set to be encoded in. Whatever writes or
// sends a data set uses it: GetAll's insertion order put an attribute added
// to a file read from disk after its Pixel Data (#214).
func (ds *Dataset) ElementsInTagOrder() []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	order := make([]uint32, len(ds.order))
	copy(order, ds.order)
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })

	result := make([]*dataelem.DataElement, 0, len(order))
	for _, tagVal := range order {
		result = append(result, ds.elements[tagVal])
	}
	return result
}

// GetAll returns all data elements in insertion order.
func (ds *Dataset) GetAll() []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	result := make([]*dataelem.DataElement, 0, len(ds.order))
	for _, tagVal := range ds.order {
		result = append(result, ds.elements[tagVal])
	}

	return result
}

// Length returns the number of data elements in the dataset.
func (ds *Dataset) Length() int {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	return len(ds.elements)
}

// Clear removes all data elements from the dataset.
func (ds *Dataset) Clear() {
	ds.mu.Lock()
	defer ds.mu.Unlock()

	ds.elements = make(map[uint32]*dataelem.DataElement)
	ds.order = make([]uint32, 0)
}

// Clone creates a deep copy of the dataset.
//
// Nothing is shared with the original: byte values are copied, and sequences
// are rebuilt item by item so that a nested data set in the copy is a distinct
// object. Modifying either data set, at any depth, leaves the other unchanged.
//
// It previously copied only []byte values and shared everything else by
// reference, while documenting itself as a deep copy. A sequence therefore
// pointed at the same nested data sets in both, so editing an item of the
// original silently edited the copy — the exact thing a caller clones to avoid,
// and invisible until the shared item is written to.
func (ds *Dataset) Clone() *Dataset {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	cloned := NewDataset()

	// The transfer syntax is part of what the data set is, not an element of
	// it: it says how the values are encoded. Dropping it left a clone whose
	// pixel data could no longer be decoded from its own metadata, so pixel
	// access fell back to guessing the codec from structure.
	cloned.transferSyntaxUID = ds.transferSyntaxUID
	// How it was read, too: a copy is as unchanged as what it copies, and a
	// writer keeping the file as it was keeps the copy's unchanged elements
	// as it would the original's.
	if ds.source != nil {
		source := *ds.source
		source.CharacterSet = append([]string(nil), source.CharacterSet...)
		cloned.source = &source
		cloned.sourceTags = ds.sourceTags
	}

	for _, tagVal := range ds.order {
		origElem := ds.elements[tagVal]

		clonedElem := dataelem.NewDataElement(
			origElem.GetTag(), origElem.GetVR(), cloneValue(origElem.GetValue()))
		clonedElem.BulkDataURI = origElem.BulkDataURI
		original.Carry(origElem, clonedElem)
		cloned.elements[tagVal] = clonedElem
		cloned.order = append(cloned.order, tagVal)
	}

	return cloned
}

// CloneElement copies an element, its sequence items and all, as Clone copies
// each element of a data set: the copy shares no mutable state with elem, and
// is as unchanged since it was read as elem is. It is for a writer that
// carries attributes from one data set to another (derive, the command line's
// templates). A nil elem gives nil.
func CloneElement(elem *dataelem.DataElement) *dataelem.DataElement {
	if elem == nil {
		return nil
	}
	cloned := dataelem.NewDataElement(elem.GetTag(), elem.GetVR(), cloneValue(elem.GetValue()))
	cloned.BulkDataURI = elem.BulkDataURI
	original.Carry(elem, cloned)
	return cloned
}

// cloneValue copies an element value so the copy shares no mutable state with
// the original.
//
// Anything not listed here is immutable or a scalar, and returning it as-is is
// correct. A new mutable value type added to the data model needs a case here,
// or Clone quietly goes back to being shallow for it.
func cloneValue(value interface{}) interface{} {
	switch v := value.(type) {
	case []byte:
		return copyBytes(v)

	case *sequence.Sequence:
		return cloneSequence(v)

	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out

	default:
		return value
	}
}

// cloneSequence rebuilds a sequence, cloning each item.
//
// Items are data sets, so this recurses through Clone and copies nested
// sequences to any depth.
func cloneSequence(seq *sequence.Sequence) *sequence.Sequence {
	if seq == nil {
		return nil
	}

	out := sequence.New()
	for i := 0; i < seq.Length(); i++ {
		item, err := seq.Get(i)
		if err != nil {
			continue
		}
		if nested, ok := item.(*Dataset); ok {
			_ = out.Append(nested.Clone())
			continue
		}
		// An item that is not a data set is not something this package
		// created; copy the reference rather than guess at its structure.
		_ = out.Append(item)
	}
	return out
}

// ForEach iterates over all elements in insertion order.
func (ds *Dataset) ForEach(fn func(*dataelem.DataElement) error) error {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	for _, tagVal := range ds.order {
		if err := fn(ds.elements[tagVal]); err != nil {
			return err
		}
	}

	return nil
}

// Tags returns all tags in the dataset in insertion order.
func (ds *Dataset) Tags() []tag.Tag {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	result := make([]tag.Tag, 0, len(ds.order))
	for _, tagVal := range ds.order {
		result = append(result, tag.FromInt(tagVal))
	}

	return result
}

// GetByTagRange returns all elements within a tag range.
func (ds *Dataset) GetByTagRange(start, end tag.Tag) []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	startVal := uint32(start)
	endVal := uint32(end)

	result := make([]*dataelem.DataElement, 0)
	for _, tagVal := range ds.order {
		if tagVal >= startVal && tagVal <= endVal {
			result = append(result, ds.elements[tagVal])
		}
	}

	return result
}

// GetByGroup returns all elements in a specific group.
func (ds *Dataset) GetByGroup(group uint16) []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	result := make([]*dataelem.DataElement, 0)
	for _, tagVal := range ds.order {
		t := tag.FromInt(tagVal)
		if t.Group() == group {
			result = append(result, ds.elements[tagVal])
		}
	}

	return result
}

// GetByVR returns all elements with a specific VR.
func (ds *Dataset) GetByVR(vr dataelem.VR) []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	result := make([]*dataelem.DataElement, 0)
	for _, tagVal := range ds.order {
		elem := ds.elements[tagVal]
		if elem.GetVR() == vr {
			result = append(result, elem)
		}
	}

	return result
}

// FilteredElements returns elements that match the filter function.
func (ds *Dataset) FilteredElements(filter func(*dataelem.DataElement) bool) []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	result := make([]*dataelem.DataElement, 0)
	for _, tagVal := range ds.order {
		elem := ds.elements[tagVal]
		if filter(elem) {
			result = append(result, elem)
		}
	}

	return result
}

// Merge merges another dataset into this one.
// Elements from the other dataset override matching elements in this dataset.
// Returns error if other is nil.
func (ds *Dataset) Merge(other *Dataset) error {
	if other == nil {
		return fmt.Errorf("other dataset is nil")
	}

	// Snapshot other dataset's elements to avoid holding locks
	other.mu.RLock()
	otherElems := make([]*dataelem.DataElement, 0, len(other.order))
	for _, tagVal := range other.order {
		otherElems = append(otherElems, other.elements[tagVal])
	}
	other.mu.RUnlock()

	// Add each element from other to this dataset
	for _, elem := range otherElems {
		if err := ds.Add(elem); err != nil {
			return err
		}
	}

	return nil
}

// String returns a string representation of the dataset.
func (ds *Dataset) String() string {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	var result string
	result += fmt.Sprintf("Dataset with %d elements:\n", len(ds.elements))
	for i, tagVal := range ds.order {
		elem := ds.elements[tagVal]
		t := tag.FromInt(tagVal)
		vr := elem.GetVR()
		var valueLen int
		if b, ok := elem.Bytes(); ok {
			valueLen = len(b)
		}
		result += fmt.Sprintf("  [%d] %s (%s): %d bytes\n", i, t.Hex(), vr, valueLen)
	}

	return result
}

// Helper function to copy byte slice
func copyBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	copied := make([]byte, len(b))
	copy(copied, b)
	return copied
}

// validateElementSemantics performs semantic validation of a data element using the DICOM dictionary.
// This is informational and non-fatal; errors are logged, at the level
// returned with them, but do not prevent adding the element.
//
// A retired attribute and one this dictionary does not know are Debug: both
// are legal in a stored object (PS3.5 7.1, PS3.6 retires attributes from new
// use, not from old files), and one newer than the dictionary is simply
// newer. At Warn they were three lines a file across a corpus round trip for
// data nothing was wrong with; validate reports them where they are asked
// for. A VR that contradicts the dictionary stays a warning.
func validateElementSemantics(t tag.Tag, elem *dataelem.DataElement) (slog.Level, error) {
	dict := tag.GlobalDictionary()
	info := dict.Get(t)

	// Check if tag exists in dictionary (private tags are allowed without entry)
	if info == nil {
		if t.IsPrivate() {
			return 0, nil
		}
		// A group length, (gggg,0000), is a standard construct that the dictionary
		// does not enumerate. Reporting one as an unknown tag warned once per group
		// for any file that carries them, which older files do as a matter of course.
		if t.IsGroupLength() {
			return 0, nil
		}
		return slog.LevelDebug, fmt.Errorf("unknown standard tag: %s", t.String())
	}

	// Check for retired tags
	if info.Retired {
		return slog.LevelDebug, fmt.Errorf("tag %s (%s) is retired", t.String(), info.Name)
	}

	// Validate VR if present in element and dictionary
	elemVR := elem.GetVR()
	if elemVR != "" && info.VR != "" {
		if !dataelem.VRMatchesDictionary(string(elemVR), info.VR) {
			return slog.LevelWarn, fmt.Errorf("VR mismatch for %s: expected %s, got %s",
				t.String(), info.VR, elemVR)
		}
	}

	return 0, nil
}

// SortedDataset returns a new dataset with elements sorted by tag value.
// Elements are returned in ascending tag order in the new dataset.
func (ds *Dataset) SortedDataset() *Dataset {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	// Copy and sort the order
	sortedOrder := make([]uint32, len(ds.order))
	copy(sortedOrder, ds.order)
	sort.Slice(sortedOrder, func(i, j int) bool {
		return sortedOrder[i] < sortedOrder[j]
	})

	// Create new dataset with sorted element order
	sorted := NewDataset()
	for _, tagVal := range sortedOrder {
		sorted.elements[tagVal] = ds.elements[tagVal]
		sorted.order = append(sorted.order, tagVal)
	}

	return sorted
}

// GetValue retrieves the raw value bytes for a tag.
func (ds *Dataset) GetValue(t tag.Tag) []byte {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	elem, exists := ds.elements[uint32(t)]
	if !exists {
		return nil
	}

	if b, ok := elem.Bytes(); ok {
		return b
	}
	return nil
}

// SetValue sets the raw value bytes for a tag.
//
// An element that is already there keeps its VR; only its value changes. A
// new element takes the VR the dictionary gives the tag, settled as ResolveVR
// settles it ("US or SS" by Pixel Representation, Pixel Data by Bits
// Allocated). A tag the dictionary does not know is created as OB.
func (ds *Dataset) SetValue(t tag.Tag, value []byte) error {
	return ds.setValueOwned(t, copyBytes(value))
}

// setValueOwned is SetValue for a value the data set may keep as it is: one
// made for it and shared with nothing else, such as a coder's encapsulated
// Pixel Data, which a copy would hold twice for a moment.
func (ds *Dataset) setValueOwned(t tag.Tag, value []byte) error {
	tagVal := uint32(t)
	if ds.setExisting(tagVal, value) {
		return nil
	}

	// The VR is settled before the write lock is taken: ResolveVR reads the
	// data set (Pixel Representation, Bits Allocated) through its own locks.
	vr := dataelem.OB
	if t.GetVR() != "" {
		vr = ds.ResolveVR(t, dataelem.NewDataElement(t, "", nil))
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()
	if elem, exists := ds.elements[tagVal]; exists {
		// Added by someone else since the check above: keep its VR.
		elem.SetValue(value)
		return nil
	}
	ds.order = append(ds.order, tagVal)
	ds.elements[tagVal] = dataelem.NewDataElement(t, vr, value)
	return nil
}

// setExisting sets the value of the element at tagVal when there is one, and
// reports whether there was.
func (ds *Dataset) setExisting(tagVal uint32, value []byte) bool {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	elem, exists := ds.elements[tagVal]
	if exists {
		elem.SetValue(value)
	}
	return exists
}

// UpdateElement updates only the value of an existing element.
func (ds *Dataset) UpdateElement(t tag.Tag, value []byte) error {
	ds.mu.Lock()
	defer ds.mu.Unlock()

	tagVal := uint32(t)
	elem, exists := ds.elements[tagVal]
	if !exists {
		return fmt.Errorf("element with tag %s not found", t.Hex())
	}

	elem.SetValue(copyBytes(value))
	return nil
}

// GetElements returns elements matching multiple tags.
func (ds *Dataset) GetElements(tags ...tag.Tag) []*dataelem.DataElement {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	result := make([]*dataelem.DataElement, 0, len(tags))
	tagMap := make(map[uint32]bool)
	for _, t := range tags {
		tagMap[uint32(t)] = true
	}

	for _, tagVal := range ds.order {
		if tagMap[tagVal] {
			result = append(result, ds.elements[tagVal])
		}
	}

	return result
}

// RemoveElements removes multiple elements by tags.
func (ds *Dataset) RemoveElements(tags ...tag.Tag) int {
	ds.mu.Lock()
	defer ds.mu.Unlock()

	count := 0
	for _, t := range tags {
		tagVal := uint32(t)
		if _, exists := ds.elements[tagVal]; exists {
			delete(ds.elements, tagVal)
			count++

			// Remove from order
			for i, v := range ds.order {
				if v == tagVal {
					ds.order = append(ds.order[:i], ds.order[i+1:]...)
					break
				}
			}
		}
	}

	return count
}

// GetStatistics returns detailed statistics about the dataset.
func (ds *Dataset) GetStatistics() Statistics {
	ds.mu.RLock()
	defer ds.mu.RUnlock()

	stats := Statistics{
		TotalElements: len(ds.elements),
		ByVR:          make(map[string]int),
		ByGroup:       make(map[uint16]int),
	}

	for _, tagVal := range ds.order {
		elem := ds.elements[tagVal]
		vr := elem.GetVR()

		if b, ok := elem.Bytes(); ok {
			stats.TotalBytes += len(b)
		}
		stats.ByVR[string(vr)]++

		t := tag.FromInt(tagVal)
		stats.ByGroup[t.Group()]++
	}

	return stats
}
