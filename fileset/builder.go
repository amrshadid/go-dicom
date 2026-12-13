package fileset

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// A FileSet keeps every instance it indexes as a parsed data set, which is
// what its searches and statistics need and far more than a DICOMDIR needs.
// A caller that already has the headers — an archive writing media from its
// database, a pipeline that has just stored each file — wants the index
// without holding a few kilobytes of attributes per instance in memory.
//
// Builder takes the header of each instance and keeps only the keys its
// records will carry: the PS3.3 F.5 keys of the Patient, Study and Series
// records and of its leaf record, the SOP Class and Instance UID, the
// Transfer Syntax UID and the File ID — a few hundred bytes. It writes
// through the same code as FileSet.WriteDICOMDIR, so the same instances give
// the same file whichever of the two produced it.

// ErrInvalidFileID is the reason Builder.Add refuses a File ID PS3.10 8.5
// does not allow; see ValidFileID.
var ErrInvalidFileID = errors.New("fileset: not a valid PS3.10 File ID")

// ErrMissingUID is the reason Builder.Add refuses a header without one of
// the identifiers a directory record cannot do without. The error returned
// is a *MissingUIDError naming the attribute; errors.Is matches this.
var ErrMissingUID = errors.New("fileset: an identifier a directory record needs is missing")

// ErrDuplicateFileID is the reason Builder.Add refuses a File ID it already
// holds: two records would point at one file.
var ErrDuplicateFileID = errors.New("fileset: the File ID is already in the file-set")

// ErrDuplicateSOPInstance is the reason Builder.Add refuses a SOP Instance
// UID it already holds: one instance would be indexed under two files.
var ErrDuplicateSOPInstance = errors.New("fileset: the SOP Instance UID is already in the file-set")

// MissingUIDError names the identifier a header lacks.
type MissingUIDError struct {
	// FileID is the File ID the header was added under.
	FileID []string

	// Tag and Name identify the missing attribute: Study Instance UID,
	// Series Instance UID, SOP Class UID, SOP Instance UID or Transfer Syntax
	// UID.
	Tag  tag.Tag
	Name string
}

func (e *MissingUIDError) Error() string {
	return fmt.Sprintf("fileset: %s has no %s %s, which its directory record needs",
		strings.Join(e.FileID, "/"), e.Name, e.Tag)
}

// Is reports a match with ErrMissingUID.
func (e *MissingUIDError) Is(target error) bool { return target == ErrMissingUID }

// Builder collects the record keys of a file-set's instances and writes its
// DICOMDIR. Its methods may be called from several goroutines.
type Builder struct {
	opts DICOMDIROptions

	mu        sync.Mutex
	entries   []builderEntry
	fileIDs   map[string]struct{}
	instances map[string]struct{}
}

// builderEntry is all a Builder keeps of one instance.
type builderEntry struct {
	// path is the File ID joined with "/", which is also how the records are
	// ordered: the order WriteDICOMDIR gives files under one root.
	path string
	keys *compactKeys
}

// NewBuilder starts an empty file-set. FileSetID and SOPInstanceUID are used
// as WriteDICOMDIR uses them, and AllowNonConformantFileIDs lets Add take a
// File ID ValidFileID refuses — though never an empty one, an empty, "." or
// ".." component, or one holding a backslash or slash.
func NewBuilder(opts DICOMDIROptions) *Builder {
	return &Builder{
		opts:      opts,
		fileIDs:   map[string]struct{}{},
		instances: map[string]struct{}{},
	}
}

// Len reports how many instances have been added.
func (b *Builder) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.entries)
}

// Add indexes one instance under fileID, its path from the file-set root as
// PS3.10 components ("DICOM", "P0000001", ...).
//
// header is the instance's data set, and needs no Pixel Data: only the
// record keys are read, and only they are kept. Its Transfer Syntax UID is
// taken from header.TransferSyntaxUID(), or from a (0002,0010) element when
// that is empty.
//
// The record type follows the SOP Class, as PS3.3 F.5 references each IOD:
// SR DOCUMENT, PRESENTATION, WAVEFORM, the RT types and the rest under
// SERIES; HANGING PROTOCOL, PALETTE, the IMPLANT types and INVENTORY in the
// root directory entity; PRIVATE, with the class as its Private Record UID,
// for a class outside 1.2.840.10008.
//
// A File ID ValidFileID refuses returns an error wrapping ErrInvalidFileID; a
// header without a SOP Class, SOP Instance or Transfer Syntax UID, or
// without a Study or Series Instance UID when its record goes under a
// SERIES, returns a *MissingUIDError; a File ID or SOP Instance UID already
// added returns an error wrapping ErrDuplicateFileID or
// ErrDuplicateSOPInstance. A refused instance changes nothing.
func (b *Builder) Add(fileID []string, header *dataset.Dataset) error {
	if !b.fileIDAllowed(fileID) {
		return fmt.Errorf("%w: %q (PS3.10 8.5 allows 1 to 8 components of 1 to 8 "+
			"characters from A-Z, 0-9 and _)", ErrInvalidFileID, fileID)
	}
	if header == nil {
		return fmt.Errorf("fileset: no header to index %s from", strings.Join(fileID, "/"))
	}
	// An instance whose record sits in the root directory entity, or a
	// PRIVATE one, needs no study or series to be placed under.
	leafType := leafRecordType(recordString(header, tag.New(0x0008, 0x0016)))
	outsideHierarchy := rootRecordTypes[leafType] || leafType == RecordPrivate
	for _, need := range []struct {
		t        tag.Tag
		name     string
		optional bool
	}{
		{tag.New(0x0020, 0x000D), "Study Instance UID", outsideHierarchy},
		{tag.New(0x0020, 0x000E), "Series Instance UID", outsideHierarchy},
		{tag.New(0x0008, 0x0016), "SOP Class UID", false},
		{tag.New(0x0008, 0x0018), "SOP Instance UID", false},
	} {
		if !need.optional && recordString(header, need.t) == "" {
			return &MissingUIDError{FileID: append([]string(nil), fileID...), Tag: need.t, Name: need.name}
		}
	}
	transferSyntax := strings.TrimRight(header.TransferSyntaxUID(), " \x00")
	if transferSyntax == "" {
		transferSyntax = recordString(header, tagTransferSyntaxUID)
	}
	if transferSyntax == "" {
		return &MissingUIDError{FileID: append([]string(nil), fileID...),
			Tag: tagTransferSyntaxUID, Name: "Transfer Syntax UID"}
	}

	path := strings.Join(fileID, "/")
	keys := extractRecordKeys(header, path, transferSyntax)
	sopInstance := keyString(keys, tag.New(0x0008, 0x0018))

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, dup := b.fileIDs[keys.path()]; dup {
		return fmt.Errorf("%w: %s", ErrDuplicateFileID, path)
	}
	if _, dup := b.instances[sopInstance]; dup {
		return fmt.Errorf("%w: %s (at %s)", ErrDuplicateSOPInstance, sopInstance, path)
	}
	// Both map keys are substrings of the entry's one buffer, so indexing
	// them costs the map's own overhead and no copy.
	b.fileIDs[keys.path()] = struct{}{}
	b.instances[sopInstance] = struct{}{}
	b.entries = append(b.entries, builderEntry{path: keys.path(), keys: keys})
	return nil
}

func (b *Builder) fileIDAllowed(fileID []string) bool {
	if conformantFileID(fileID) {
		return true
	}
	if !b.opts.AllowNonConformantFileIDs || len(fileID) == 0 {
		return false
	}
	for _, c := range fileID {
		if c == "" || c == "." || c == ".." || strings.ContainsAny(c, "\\/") {
			return false
		}
	}
	return true
}

// Bytes returns the DICOMDIR of the instances added so far.
func (b *Builder) Bytes() ([]byte, error) {
	b.mu.Lock()
	entries := make([]treeEntry, len(b.entries))
	for i, e := range b.entries {
		entries[i] = treeEntry{path: e.path, keys: e.keys, fileID: strings.Split(e.path, "/")}
	}
	opts := b.opts
	b.mu.Unlock()
	return writeDICOMDIR(entries, "", opts)
}

// WriteTo writes the DICOMDIR of the instances added so far to w: the bytes
// that belong at DICOMDIR in the file-set's root directory.
func (b *Builder) WriteTo(w io.Writer) (int64, error) {
	data, err := b.Bytes()
	if err != nil {
		return 0, err
	}
	n, err := w.Write(data)
	return int64(n), err
}

var tagTransferSyntaxUID = tag.New(0x0002, 0x0010)

// recordKeySource is where the record writer reads an instance's keys from:
// the whole data set a FileSet holds, or the few a Builder kept.
type recordKeySource interface {
	// raw returns the encoded value of a key, as dataelem.Bytes gives it.
	raw(t tag.Tag) ([]byte, bool)

	// element returns a key that is copied whole: a sequence, or a Type 1C
	// or 2C key, as conditionalKey gives it, false when its condition does
	// not hold.
	element(t tag.Tag) (*dataelem.DataElement, bool)

	// transferSyntax is the instance's Transfer Syntax UID, or "".
	transferSyntax() string
}

// keyString reads a text key without its padding, as recordString does.
func keyString(src recordKeySource, t tag.Tag) string {
	raw, ok := src.raw(t)
	if !ok {
		return ""
	}
	return strings.TrimRight(string(raw), " \x00")
}

// datasetKeys reads the keys from a whole data set.
type datasetKeys struct{ ds *dataset.Dataset }

func (d datasetKeys) raw(t tag.Tag) ([]byte, bool) {
	elem, ok := d.ds.Get(t)
	if !ok {
		return nil, false
	}
	return elem.Bytes()
}

func (d datasetKeys) element(t tag.Tag) (*dataelem.DataElement, bool) {
	return conditionalKey(d.ds, t)
}

func (d datasetKeys) transferSyntax() string { return d.ds.TransferSyntaxUID() }

// compactKeys holds the keys of one instance in a single string: the File ID,
// the transfer syntax and then each key's encoded value, in tag order. A
// sequence key, or a Type 1C key copied whole, is kept as a cloned element;
// only SR, KOS, encapsulated documents and presentation states have them.
type compactKeys struct {
	buf      string
	pathEnd  uint32
	tsEnd    uint32
	keys     []packedKey
	elements []*dataelem.DataElement
}

// packedKey is one key: its tag and where its value ends in buf. It starts
// where the previous one ended.
type packedKey struct {
	tag uint32
	end uint32
}

func (c *compactKeys) path() string { return c.buf[:c.pathEnd] }

func (c *compactKeys) transferSyntax() string { return c.buf[c.pathEnd:c.tsEnd] }

func (c *compactKeys) raw(t tag.Tag) ([]byte, bool) {
	start := c.tsEnd
	for _, k := range c.keys {
		if k.tag == uint32(t) {
			return []byte(c.buf[start:k.end]), true
		}
		start = k.end
	}
	return nil, false
}

func (c *compactKeys) element(t tag.Tag) (*dataelem.DataElement, bool) {
	for _, e := range c.elements {
		if et, ok := e.Tag(); ok && et == t {
			return e, true
		}
	}
	return nil, false
}

// keySetOf lists, in tag order, every key the records of an instance whose
// leaf record is leafType can read: those newRecord copies for Patient,
// Study, Series and the leaf, and the ones buildRecordTree and
// setReferencedFile read. Taking it from the same tables newRecord uses is
// what keeps a Builder's records identical to WriteDICOMDIR's.
func keySetOf(leafType string) (raw []tag.Tag, whole []tag.Tag) {
	seen := map[tag.Tag]bool{}
	addRaw := func(ts ...tag.Tag) {
		for _, t := range ts {
			if seen[t] {
				continue
			}
			seen[t] = true
			if dataelem.VR(t.GetVR()) == dataelem.SQ {
				whole = append(whole, t)
			} else {
				raw = append(raw, t)
			}
		}
	}
	addRaw(tagSpecificCharacterSet, tag.New(0x0008, 0x0016), tag.New(0x0008, 0x0018))
	recordTypes := []string{RecordPatient, RecordStudy, RecordSeries, leafType}
	// A Type 1C or 2C key is kept as conditionalKey gives it, which for some
	// is made from the instance rather than copied from it.
	for _, recordType := range recordTypes {
		for _, k := range recordKeysOf(recordType) {
			if k.conditional() && !seen[k.tag] {
				seen[k.tag] = true
				whole = append(whole, k.tag)
			}
		}
	}
	for _, recordType := range recordTypes {
		for _, k := range recordKeysOf(recordType) {
			addRaw(k.tag)
		}
	}
	sort.Slice(raw, func(i, j int) bool { return raw[i] < raw[j] })
	return raw, whole
}

// extractRecordKeys copies the keys an instance's records need.
func extractRecordKeys(header *dataset.Dataset, path, transferSyntax string) *compactKeys {
	leafType := leafRecordType(recordString(header, tag.New(0x0008, 0x0016)))
	rawTags, wholeTags := keySetOf(leafType)

	var sb strings.Builder
	sb.WriteString(path)
	c := &compactKeys{}
	c.pathEnd = uint32(sb.Len())
	sb.WriteString(transferSyntax)
	c.tsEnd = uint32(sb.Len())

	src := datasetKeys{header}
	for _, t := range rawTags {
		value, ok := src.raw(t)
		if !ok {
			continue
		}
		sb.Write(value)
		c.keys = append(c.keys, packedKey{tag: uint32(t), end: uint32(sb.Len())})
	}
	for _, t := range wholeTags {
		if elem, ok := src.element(t); ok {
			c.elements = append(c.elements, deepCopyElement(t, elem))
		}
	}
	c.buf = sb.String()
	// The slices are allocated as they grew; trim them to what they hold.
	c.keys = append([]packedKey(nil), c.keys...)
	return c
}

// deepCopyElement copies an element and any sequence below it, so a header
// changed after Add does not change what is written.
func deepCopyElement(t tag.Tag, elem *dataelem.DataElement) *dataelem.DataElement {
	one := dataset.NewDataset()
	if err := one.Add(elem); err != nil {
		return elem.Clone()
	}
	if copied, ok := one.CloneWithSequences().Get(t); ok {
		return copied
	}
	return elem.Clone()
}
