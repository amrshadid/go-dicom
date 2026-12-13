package filewriter

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/hooks"
	"github.com/amrshadid/go-dicom/internal/ctxcheck"
	fileparse "github.com/amrshadid/go-dicom/internal/filereader"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// FileMetaInfo represents DICOM file meta information for writing.
type FileMetaInfo struct {
	MediaStorageSOPClassUID         string
	MediaStorageSOPInstanceUID      string
	TransferSyntaxUID               string
	ImplementationClassUID          string
	ImplementationVersionName       string
	SourceApplicationEntityTitle    string
	SendingApplicationEntityTitle   string
	ReceivingApplicationEntityTitle string

	// FileMetaInformationVersion is (0002,0001). Defaults to {0x00, 0x01} when
	// empty, which is the only value defined by PS3.10.
	FileMetaInformationVersion []byte

	// OtherElements are group 0002 elements written as given, among the
	// others in tag order: those PS3.10 Table 7.1-1 defines and this type
	// has no field for, such as Private Information Creator UID (0002,0100)
	// and Private Information (0002,0102), and any a later edition adds.
	// One whose tag a field above sets is written only when that field is
	// empty, so a file's empty Media Storage SOP Class UID can be kept as
	// it was. MetaFromFile fills it from a file read.
	OtherElements []*DataElement

	// Preamble is the 128 bytes written before DICM. Nil, or anything not
	// 128 bytes long, writes zeros, as PS3.10 7.1 asks of a preamble no
	// Application Profile uses. MetaFromFile gives the file's own: a TIFF
	// header in a file that is a TIFF image too, for one. No DICOM reader
	// looks at a preamble, and it can make a file something else as well,
	// an executable even, so a program passing on files it does not trust
	// may clear it.
	Preamble []byte
}

// isEncapsulatedSyntax reports whether a transfer syntax carries pixel data as
// fragments rather than as a contiguous value. compress.IsEncapsulated is the
// one answer the file writer and the network encoder share.
func isEncapsulatedSyntax(uid string) bool {
	return compress.IsEncapsulated(uid)
}

// bitsAllocatedTag is (0028,0100).
var bitsAllocatedTag = tag.New(0x0028, 0x0100)

// pixelDataTag is (7FE0,0010).
var pixelDataTag = tag.New(0x7FE0, 0x0010)

// writeSequenceDelimiter closes an undefined-length element with the
// (FFFE,E0DD) item that PS3.5 requires.
func (dfw *DCMFileWriter) writeSequenceDelimiter() error {
	if err := dfw.writer.WriteUint16(0xFFFE); err != nil {
		return fmt.Errorf("failed to write sequence delimiter group: %w", err)
	}
	if err := dfw.writer.WriteUint16(0xE0DD); err != nil {
		return fmt.Errorf("failed to write sequence delimiter element: %w", err)
	}
	if err := dfw.writer.WriteUint32(0); err != nil {
		return fmt.Errorf("failed to write sequence delimiter length: %w", err)
	}
	dfw.position += 8
	return nil
}

// undefinedLength is the DICOM sentinel (0xFFFFFFFF) marking an element whose
// extent is delimited rather than stated. Such elements are written through
// unchanged rather than having their length treated as a byte count.
const undefinedLength uint32 = 0xFFFFFFFF

// padValueForVR pads a value to even length using the VR's designated padding
// character, as required by PS3.5 Section 7.1.1. It is dataelem.PadToEven for a
// VR held as a string, which is how the writer carries it.
func padValueForVR(vr string, value []byte) []byte {
	return dataelem.PadToEven(dataelem.VR(vr), value)
}

// padMetaValue pads a file meta value to even length as DICOM requires:
// UI values pad with NUL, the text VRs pad with a space.
func padMetaValue(vr, value string) []byte {
	return padValueForVR(vr, []byte(value))
}

// DataElement represents a DICOM data element for writing.
type DataElement struct {
	Tag    tag.Tag
	VR     string
	Value  []byte
	Length uint32

	// Items holds the nested items of a Sequence (SQ) element. When set, Value
	// and Length are ignored and the sequence is serialized from these items.
	// With VR UN the element is written as UN and its items in Implicit VR
	// Little Endian, whatever the transfer syntax, which is how a sequence
	// whose VR the sender did not know is encoded (PS3.5 6.2.2 Note 2).
	Items []*SequenceItem

	// UndefinedLength, for a sequence, writes it with length 0xFFFFFFFF and
	// a Sequence Delimitation Item after its items (PS3.5 7.5.1) rather than
	// with the length of its items. A sequence the reader of an Implicit VR
	// file could not otherwise tell for one has undefined length whatever
	// this says.
	UndefinedLength bool

	// InFile, when set, says the value is not in Value but in the writer's
	// value source (SetValueSource), at this offset and length, in the
	// source's byte order. Value and Length are then ignored. It is how a data
	// set read with filereader.ReadOptions.SkipBulkData is written back whole:
	// see filereader.DICOMFile.GetDatasetWithValuesInFile.
	InFile *dataelem.ValueInFile

	// Stream, when set, says the value is made as it is written: the writer
	// calls its WriteValue, with the value source (SetValueSource), and what
	// it writes is the value, as a data set holds it, little endian. Value
	// and Length are then ignored. It is how an image whose pixels are
	// redacted while they are copied from the file is written: see
	// dataset.Dataset.RedactPixelRegions.
	Stream *dataelem.StreamedValue

	// Source, when set, says the value is read from it as the element is
	// written, a megabyte at a time: Source.Len() bytes, as a data set
	// holds them, little endian. Value and Length are then ignored. It is
	// how a value larger than memory is written; ElementsFromDataset puts
	// one here for an element whose value is a dataelem.ValueSource.
	Source dataelem.ValueSource
}

// SequenceItem is one item within a Sequence (SQ) element.
type SequenceItem struct {
	Elements []*DataElement

	// UndefinedLength writes the item with length 0xFFFFFFFF and an Item
	// Delimitation Item after its elements (PS3.5 7.5.2) rather than with
	// their length.
	UndefinedLength bool
}

// DCMFileWriter writes DICOM files.
type DCMFileWriter struct {
	writer filebase.Writer
	// depth is how many items the elements written are inside: 0 for the
	// data set, 1 in an item of one of its sequences.
	depth        int
	position     int64
	explicitVR   bool
	littleEndian bool
	settings     *config.Settings // Configuration settings for writing behavior
	hookChain    *hooks.HookChain // Hook chain for element processing
	elementCount int              // Count of elements written

	// encapsulated records that the target transfer syntax carries pixel data
	// as fragments, which PS3.5 A.4 requires be written with undefined length.
	encapsulated bool

	// item marks the writer of a sequence item's elements.
	item bool

	// bitsAllocated is (0028,0100) as written, for the Pixel Data byte-order
	// swap when the target syntax is big endian.
	bitsAllocated int

	// source is where the values of elements with InFile set are copied
	// from, and sourceLittleEndian the byte order they are in there.
	source             io.ReaderAt
	sourceLittleEndian bool

	// check looks at the context of a Write every 256 elements and every
	// megabyte of value bytes, and is nil for a writer with no context
	// that can be canceled, which writes as it always did.
	check *ctxcheck.Check

	// measuring marks a writer that only counts what a group takes, for its
	// group length: a value not in memory (in the source file, streamed, or
	// from a ValueSource) is not read, and its bytes are added to skipped.
	// A 4 GB Pixel Data is then read once, when it is written, and a source
	// that can be read only once still can be.
	measuring bool
	skipped   int64

	// encodedItems holds the items of a sequence that measuring a group
	// encoded, for the writer of the group to write instead of encoding
	// them again, so the hooks run once for each element in them.
	encodedItems map[*DataElement][]byte
}

// NewDCMFileWriter creates a new DICOM file writer.
func NewDCMFileWriter(writer filebase.Writer) *DCMFileWriter {
	return &DCMFileWriter{
		writer:       writer,
		position:     0,
		explicitVR:   true,
		littleEndian: true,
		settings:     config.Get(),         // Load global configuration settings
		hookChain:    hooks.NewHookChain(), // Initialize empty hook chain
		elementCount: 0,
	}
}

// SetExplicitVR sets whether to use explicit VR.
func (dfw *DCMFileWriter) SetExplicitVR(explicit bool) {
	dfw.explicitVR = explicit
}

// SetEncapsulated records that the target transfer syntax carries pixel data as
// encapsulated fragments, which changes how (7FE0,0010) is written.
func (dfw *DCMFileWriter) SetEncapsulated(encapsulated bool) {
	dfw.encapsulated = encapsulated
}

// SetValueSource names the file the values of elements with InFile set are
// copied from, and the byte order its data set is in: the file the data set
// was read from with filereader.ReadOptions.SkipBulkData. Values are copied as
// the element is written, a chunk at a time, so they are never in memory whole
// except inside a sequence, whose items are encoded in memory to be measured.
//
// The source must not change between reading and writing: the offsets are
// those it had when it was read.
func (dfw *DCMFileWriter) SetValueSource(source io.ReaderAt, littleEndian bool) {
	dfw.source = source
	dfw.sourceLittleEndian = littleEndian
}

// SetLittleEndian sets the byte order (little-endian or big-endian).
func (dfw *DCMFileWriter) SetLittleEndian(littleEndian bool) {
	dfw.littleEndian = littleEndian
	if littleEndian {
		dfw.writer.SetByteOrder(filebase.LittleEndian)
	} else {
		dfw.writer.SetByteOrder(filebase.BigEndian)
	}
}

// WritePreamble writes the 128-byte DICOM preamble, all zeros.
func (dfw *DCMFileWriter) WritePreamble() error {
	return dfw.writePreamble(nil)
}

// writePreamble writes preamble as the 128-byte preamble when it is 128
// bytes long, and zeros otherwise.
func (dfw *DCMFileWriter) writePreamble(preamble []byte) error {
	if len(preamble) != 128 {
		preamble = make([]byte, 128)
	}
	if err := dfw.writer.WriteBytes(preamble); err != nil {
		return fmt.Errorf("failed to write preamble: %w", err)
	}
	dfw.position += 128
	return nil
}

// WriteDICMPrefix writes the "DICM" magic string.
func (dfw *DCMFileWriter) WriteDICMPrefix() error {
	if err := dfw.writer.WriteBytes([]byte("DICM")); err != nil {
		return fmt.Errorf("failed to write DICM prefix: %w", err)
	}
	dfw.position += 4
	return nil
}

// WriteFileMetaInfo writes the DICOM file meta information.
func (dfw *DCMFileWriter) WriteFileMetaInfo(metaInfo *FileMetaInfo) error {
	if metaInfo == nil {
		return fmt.Errorf("file meta info is nil")
	}
	elements := make([]*DataElement, 0)

	// addMeta appends a group-0002 element, padding the value to even length as
	// PS3.5 Section 7.1.1 requires. An odd-length value misaligns every element
	// that follows it, so this is not optional.
	addMeta := func(element uint16, vr, value string) {
		padded := padMetaValue(vr, value)
		elements = append(elements, &DataElement{
			Tag:    tag.New(0x0002, element),
			VR:     vr,
			Value:  padded,
			Length: uint32(len(padded)),
		})
	}

	// File Meta Information Version (0002,0001) is Type 1 — always present,
	// two bytes with the value 0x0001 big-endian per PS3.10 Section 7.1.
	version := metaInfo.FileMetaInformationVersion
	if len(version) == 0 {
		version = []byte{0x00, 0x01}
	}
	elements = append(elements, &DataElement{
		Tag:    tag.New(0x0002, 0x0001),
		VR:     "OB",
		Value:  version,
		Length: uint32(len(version)),
	})

	// Tag assignments follow PS3.6 (the DICOM data dictionary, group 0002).
	if metaInfo.MediaStorageSOPClassUID != "" {
		addMeta(0x0002, "UI", metaInfo.MediaStorageSOPClassUID)
	}
	if metaInfo.MediaStorageSOPInstanceUID != "" {
		addMeta(0x0003, "UI", metaInfo.MediaStorageSOPInstanceUID)
	}
	if metaInfo.TransferSyntaxUID != "" {
		addMeta(0x0010, "UI", metaInfo.TransferSyntaxUID)
	}
	// Implementation Class UID is Type 1 (PS3.10 Table 7.1-1), so a meta
	// that does not name one gets this library's, with its version name.
	classUID, versionName := metaInfo.ImplementationClassUID, metaInfo.ImplementationVersionName
	if classUID == "" {
		classUID, versionName = uid.ImplementationClassUID, uid.ImplementationVersionName
	}
	addMeta(0x0012, "UI", classUID)
	if versionName != "" {
		addMeta(0x0013, "SH", versionName)
	}
	if metaInfo.SourceApplicationEntityTitle != "" {
		addMeta(0x0016, "AE", metaInfo.SourceApplicationEntityTitle)
	}
	if metaInfo.SendingApplicationEntityTitle != "" {
		addMeta(0x0017, "AE", metaInfo.SendingApplicationEntityTitle)
	}
	if metaInfo.ReceivingApplicationEntityTitle != "" {
		addMeta(0x0018, "AE", metaInfo.ReceivingApplicationEntityTitle)
	}
	others, err := otherMetaElements(metaInfo.OtherElements, elements)
	if err != nil {
		return err
	}
	elements = append(elements, others...)
	// In tag order (PS3.5 7.1), the given ones among those from the fields.
	sort.SliceStable(elements, func(i, j int) bool { return elements[i].Tag < elements[j].Tag })

	// Checked before anything is written: a value too long for its 16-bit
	// length field was written with its length truncated while the group
	// length counted it whole, so the header described a different file
	// from the one that followed it.
	for _, elem := range elements {
		if isShortVR(elem.VR) && elem.Length > 0xFFFF {
			return fmt.Errorf("file meta %s is %d bytes; a %s value holds at most 65535",
				elem.Tag, elem.Length, elem.VR)
		}
	}

	// Calculate total group length (all elements after group length tag)
	groupLength := uint32(0)
	for _, elem := range elements {
		// Tag (4) + VR (2) + Length field size + Value
		groupLength += 4 + 2
		if isShortVR(elem.VR) {
			// Short VR: 2-byte length
			groupLength += 2 + elem.Length
		} else {
			// Long VR: 2-byte reserved + 4-byte length
			groupLength += 2 + 4 + elem.Length
		}
	}

	// Write Group Length (0002,0000) - UL is a short VR with 2-byte length
	if err := dfw.WriteTag(tag.New(0x0002, 0x0000)); err != nil {
		return err
	}

	if err := dfw.writer.WriteBytes([]byte("UL")); err != nil {
		return fmt.Errorf("failed to write VR: %w", err)
	}

	// UL is a short VR, so write 2-byte length directly (not reserved + 4-byte)
	if err := dfw.writer.WriteUint16(4); err != nil { // Length of value (always 4 for UL)
		return fmt.Errorf("failed to write value length: %w", err)
	}

	if err := dfw.writer.WriteUint32(groupLength); err != nil {
		return fmt.Errorf("failed to write group length value: %w", err)
	}

	dfw.position += 4 + 2 + 2 + 4 // tag + VR + length + value

	// Write all other meta elements
	for _, elem := range elements {
		if err := dfw.WriteDataElement(elem, true); err != nil {
			return err
		}
	}

	return nil
}

// WriteTag writes a DICOM tag (4 bytes: group + element).
func (dfw *DCMFileWriter) WriteTag(t tag.Tag) error {
	if err := dfw.writer.WriteUint16(t.Group()); err != nil {
		return fmt.Errorf("failed to write tag group: %w", err)
	}

	if err := dfw.writer.WriteUint16(t.Element()); err != nil {
		return fmt.Errorf("failed to write tag element: %w", err)
	}

	dfw.position += 4
	return nil
}

// WriteDataElement writes a single data element.
//
// Values are padded to even length as DICOM requires (PS3.5 Section 7.1.1)
// using the VR's designated padding character. Padding is applied here rather
// than left to callers because an odd-length value misaligns every element
// after it, silently corrupting the file.
//
// Hooks registered with RegisterHook run here, for every element of the data
// set, those in sequence items too (the file meta group 0002 is not passed to
// them): PreSerialization hooks before the element is written, and
// PostSerialization hooks after; see RegisterHook.
func (dfw *DCMFileWriter) WriteDataElement(elem *DataElement, forceExplicitVR bool) error {
	if elem == nil {
		return fmt.Errorf("data element is nil")
	}
	if err := dfw.check.Element(); err != nil {
		return err
	}
	written, dropped, err := dfw.preSerialize(elem)
	if err != nil || dropped {
		return err
	}
	return dfw.writeSerialized(written, forceExplicitVR)
}

// hooked reports whether the hooks are run for elem: there are some, and
// elem is not of the file meta group.
func (dfw *DCMFileWriter) hooked(elem *DataElement) bool {
	return dfw.hookChain != nil && dfw.hookChain.HookCount() > 0 && elem.Tag.Group() != 0x0002
}

// preSerialize runs the PreSerialization hooks for elem, and returns the
// element to write and whether a hook dropped it.
func (dfw *DCMFileWriter) preSerialize(elem *DataElement) (*DataElement, bool, error) {
	if !dfw.hooked(elem) {
		return elem, false, nil
	}
	return dfw.runHooks(elem, hooks.PreSerialization)
}

// writeSerialized writes elem, which the PreSerialization hooks have
// already made, then runs the PostSerialization hooks for it.
func (dfw *DCMFileWriter) writeSerialized(elem *DataElement, forceExplicitVR bool) error {
	if err := dfw.writeDataElement(elem, forceExplicitVR); err != nil {
		return err
	}
	if !dfw.hooked(elem) {
		return nil
	}
	_, _, err := dfw.runHooks(elem, hooks.PostSerialization)
	return err
}

// runHooks passes elem through the hooks at level, as a dataelem.DataElement
// holding its tag, VR and value bytes, and returns the element to write and
// whether a hook dropped it by returning nil. Only an element written from
// its Value can be changed: a sequence, a value in the source file or a
// streamed value is shown to the hooks with no value, and is written as it
// is unless a hook drops it or fails.
func (dfw *DCMFileWriter) runHooks(elem *DataElement, level hooks.HookLevel) (*DataElement, bool, error) {
	if dfw.hookChain.HookCountAtLevel(level) == 0 {
		return elem, false, nil
	}
	plain := elem.VR != "SQ" && elem.Items == nil && elem.InFile == nil && elem.Stream == nil && elem.Source == nil
	var value interface{}
	if plain {
		value = append([]byte(nil), elem.Value...)
	}
	result, err := dfw.hookChain.ExecuteHooks(dataelem.NewDataElement(elem.Tag, dataelem.VR(elem.VR), value), level)
	if err != nil {
		var dropped interface{ ElementDropped() bool }
		if errors.As(err, &dropped) && dropped.ElementDropped() {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("element %s: %w", elem.Tag, err)
	}
	if !plain || level != hooks.PreSerialization {
		return elem, false, nil
	}
	var b []byte
	switch v := result.GetValue().(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	case nil:
	default:
		return nil, false, fmt.Errorf("element %s: a hook returned a value of type %T; the writer takes bytes", elem.Tag, v)
	}
	vr := string(result.GetVR())
	if len(vr) != 2 {
		vr = elem.VR
	}
	return &DataElement{Tag: elem.Tag, VR: vr, Value: b, Length: uint32(len(b))}, false, nil
}

// writeDataElement is WriteDataElement after the hooks.
func (dfw *DCMFileWriter) writeDataElement(elem *DataElement, forceExplicitVR bool) (err error) {

	// A sequence is serialized from its items rather than from a byte value.
	if elem.VR == "SQ" || elem.Items != nil {
		return dfw.writeSequence(elem, forceExplicitVR)
	}
	if elem.InFile != nil {
		return dfw.writeValueInFile(elem, forceExplicitVR)
	}
	if elem.Stream != nil {
		return dfw.writeStreamed(elem, forceExplicitVR)
	}
	if elem.Source != nil {
		return dfw.writeValueSource(elem, forceExplicitVR)
	}

	// Bits Allocated decides the width Pixel Data is byte-swapped in below, and
	// precedes it in tag order. A nested writer has its own, so an icon inside a
	// 32-bit image is not swapped at the parent's width.
	if elem.Tag == bitsAllocatedTag && len(elem.Value) >= 2 {
		dfw.bitsAllocated = int(binary.LittleEndian.Uint16(elem.Value))
	}

	// The VR field holds one of the VRs PS3.5 6.2 defines, and this writes elem.VR
	// into it as given. A VR of any other length — a dictionary's "OB or OW", or
	// none at all — shifts every byte after it, and one of two characters that is
	// not defined ("ZZ") is a name no reader can parse; the file reads as corrupt
	// from that element on. ElementsFromDataset resolves the VR first; this is for a
	// DataElement built by hand, which should produce a readable file whatever it
	// holds. UN is what the standard says an element of unknown VR is.
	if !vrfacts.IsValid(elem.VR) {
		elem = &DataElement{Tag: elem.Tag, VR: "UN", Value: elem.Value, Length: elem.Length}
	}

	// Values are held little endian in memory, so numeric ones must be
	// converted when the target syntax is big endian. Swap a copy: the caller's
	// value must not be mutated by writing.
	if !dfw.littleEndian && dataelem.IsByteOrderSensitive(dataelem.VR(elem.VR)) {
		swapped := make([]byte, len(elem.Value))
		copy(swapped, elem.Value)
		if elem.Tag == pixelDataTag {
			// At the sample width, not the width OW implies: a 32-bit sample
			// reversed in two-byte units keeps its halves transposed (#124).
			dataelem.SwapBytes(swapped, dataelem.PixelDataSwapWidth(dataelem.VR(elem.VR), dfw.bitsAllocated))
		} else {
			dataelem.SwapByteOrder(dataelem.VR(elem.VR), swapped)
		}
		elem = &DataElement{
			Tag: elem.Tag, VR: elem.VR, Value: swapped, Length: uint32(len(swapped)),
		}
	}

	// Encapsulated pixel data is a sequence of fragments, not a value with a
	// byte count. PS3.5 A.4 requires undefined length and a closing sequence
	// delimiter, and dcmtk refuses a file without them:
	//
	//   Found explicit length Pixel Data in top level dataset with transfer
	//   syntax RLE Lossless: Only undefined length permitted
	//
	// The fragments themselves were already correct, so every compressed file
	// this wrote held the right bytes behind a length field that made it
	// unreadable to a strict parser. pydicom accepted them, which is why it went
	// unnoticed.
	//
	// In a sequence item, an icon's above all (PS3.3 F.7), the Pixel Data is
	// fragments only when it holds them: a value that does not begin with an
	// Item tag is native samples, which a delimiter would make unreadable.
	// An element given undefined length is delimited when it holds items
	// (fragments): only a value of items can be read to its delimiter (PS3.5
	// 7.1.2, 7.5). Any other is written with the length of what it holds; a
	// damaged file's element whose value ended with the stream was given
	// undefined length, and written so it made the file unreadable.
	delimited := elem.Length == undefinedLength && beginsWithItem(elem.Value)
	if elem.Length == undefinedLength && !delimited {
		elem = &DataElement{Tag: elem.Tag, VR: elem.VR, Value: elem.Value, Length: uint32(len(elem.Value))}
	}
	if dfw.encapsulated && elem.Tag == pixelDataTag && !delimited &&
		(!dfw.item || beginsWithItem(elem.Value)) {
		elem = &DataElement{
			Tag:    elem.Tag,
			VR:     elem.VR,
			Value:  elem.Value,
			Length: undefinedLength,
		}
		delimited = true
	}
	if delimited {
		defer func() {
			if err == nil {
				err = dfw.writeSequenceDelimiter()
			}
		}()
	}

	// Undefined length (0xFFFFFFFF) marks a delimited element and must be
	// written through as-is rather than treated as a byte count.
	if elem.Length != undefinedLength && int(elem.Length) == len(elem.Value) && len(elem.Value)%2 != 0 {
		padded := padValueForVR(elem.VR, elem.Value)
		elem = &DataElement{
			Tag:    elem.Tag,
			VR:     elem.VR,
			Value:  padded,
			Length: uint32(len(padded)),
		}
	}

	if err := dfw.writeHeader(elem.Tag, elem.VR, elem.Length, dfw.explicitVR || forceExplicitVR); err != nil {
		return err
	}

	// Write value
	if len(elem.Value) > 0 && elem.Length > 0 {
		if err := dfw.writeValue(elem.Value); err != nil {
			return fmt.Errorf("failed to write data element value: %w", err)
		}
		dfw.position += int64(len(elem.Value))
	}

	return nil
}

// writeValue writes a value held in memory: in one write, or under a
// context that can be canceled in pieces of a megabyte with a look at it
// between, so a gigabyte in memory is not one write the context cannot
// interrupt.
func (dfw *DCMFileWriter) writeValue(value []byte) error {
	if dfw.check == nil {
		return dfw.writer.WriteBytes(value)
	}
	for len(value) > 0 {
		n := min(len(value), ctxcheck.Bytes)
		if err := dfw.check.Copied(n); err != nil {
			return err
		}
		if err := dfw.writer.WriteBytes(value[:n]); err != nil {
			return err
		}
		value = value[n:]
	}
	return nil
}

// writeHeader writes an element's tag, its VR when explicit, and its length.
func (dfw *DCMFileWriter) writeHeader(t tag.Tag, vr string, length uint32, explicitVR bool) error {
	// Group FFFE holds the item and delimitation tags, which have a 4-byte
	// length and no VR in every transfer syntax (PS3.5 7.5), and a reader
	// reads any tag of the group so. An element of that group a damaged
	// file held, written with a VR, read back as a length of "UN\0\0".
	if t.Group() == 0xFFFE {
		explicitVR = false
	}
	// A short VR states its length in 16 bits when the VR is explicit, and a
	// longer value cannot be stated in it. PS3.5 6.2.2 writes such a value as
	// UN, whose length has 32 bits: "This VR of UN is also needed ... when
	// the Value Length exceeds 65534 ... and the VR has a 16 bit Value Length
	// Field". A reader takes the VR of a known tag back from the dictionary,
	// as pydicom, DCMTK, dcm4che and fo-dicom write it. It was refused, so an
	// implicit VR file with a long RT Contour Data could not be made explicit.
	// The meta group is not: PS3.10 7.1 fixes the VR of each of its elements,
	// and no value of one is that long, so there it is refused, before the
	// tag is written, leaving nothing of the element behind.
	if explicitVR && isShortVR(vr) && length > 0xFFFF && t.Group() == 0x0002 {
		return fmt.Errorf("%s value of %s is %d bytes; its explicit VR length field holds at most 65535",
			vr, t, length)
	}
	if explicitVR && isShortVR(vr) && length > 0xFFFE && t.Group() != 0x0002 {
		config.GetLogger().Warn("filewriter: a value too long for its VR's 16-bit length is written as UN (PS3.5 6.2.2)",
			"tag", t.String(), "vr", vr, "length", length)
		vr = "UN"
	}

	if err := dfw.WriteTag(t); err != nil {
		return err
	}

	if explicitVR {
		// Write VR (2 bytes)
		if err := dfw.writer.WriteBytes([]byte(vr)); err != nil {
			return fmt.Errorf("failed to write VR: %w", err)
		}
		dfw.position += 2

		// Write length based on VR type
		if isShortVR(vr) {
			// Short VR format: 2-byte length
			if err := dfw.writer.WriteUint16(uint16(length)); err != nil {
				return fmt.Errorf("failed to write value length: %w", err)
			}
			dfw.position += 2
		} else {
			// Long VR format: 2-byte reserved + 4-byte length
			if err := dfw.writer.WriteBytes([]byte{0x00, 0x00}); err != nil {
				return fmt.Errorf("failed to write reserved bytes: %w", err)
			}
			if err := dfw.writer.WriteUint32(length); err != nil {
				return fmt.Errorf("failed to write value length: %w", err)
			}
			dfw.position += 6
		}
	} else {
		// Implicit VR: 4-byte length
		if err := dfw.writer.WriteUint32(length); err != nil {
			return fmt.Errorf("failed to write value length: %w", err)
		}
		dfw.position += 4
	}
	return nil
}

// copyChunk is how much of a value left in the source is held at once. A
// multiple of eight, so a byte-order swap never splits a number across two
// chunks.
const copyChunk = 1 << 20

// writeValueInFile writes an element whose value is copied from the value
// source. It makes the same choices WriteDataElement makes for a value in
// memory, in the same order, so the two write the same bytes: the VR, the
// byte order, undefined length for encapsulated Pixel Data, and padding.
func (dfw *DCMFileWriter) writeValueInFile(elem *DataElement, forceExplicitVR bool) error {
	ref := *elem.InFile
	if dfw.source == nil {
		// Writing nothing in its place would make an image with no pixels
		// that reads as complete.
		return fmt.Errorf("element %s: its value is %s, and the writer has no value source to copy it from",
			elem.Tag.String(), ref)
	}
	if ref.Offset < 0 || ref.Length < 0 || ref.Length >= int64(undefinedLength) {
		return fmt.Errorf("element %s: %s cannot be written as one value", elem.Tag.String(), ref)
	}
	// The source holds the value in its own byte order and memory holds it
	// little endian. A whole read swaps a big endian value into memory, and
	// the writer swaps it out again for a big endian target, both at the
	// same width; with the value never in memory, a swap is needed only when
	// the two orders differ, and then once.
	return dfw.copyValue(elem, forceExplicitVR, ref.Length, dfw.sourceLittleEndian,
		func(chunk []byte, done int64) error {
			if _, err := dfw.source.ReadAt(chunk, ref.Offset+done); err != nil {
				return fmt.Errorf("element %s: copying its value from the source at offset %d: %w",
					elem.Tag.String(), ref.Offset+done, err)
			}
			return nil
		})
}

// elementVR is the VR an element is written under: its own, or UN for one
// that PS3.5 6.2 does not define, whatever its length: "ZZ" fits the VR field,
// and no reader can parse it.
func elementVR(elem *DataElement) string {
	if !vrfacts.IsValid(elem.VR) {
		return "UN"
	}
	return elem.VR
}

// swapWidth is the width at which a value held in a byte order (little
// endian when sourceLittleEndian) is reversed to be written in the
// writer's, or 0 when it is written as it is.
func (dfw *DCMFileWriter) swapWidth(elem *DataElement, vr string, sourceLittleEndian bool) int {
	if sourceLittleEndian == dfw.littleEndian || !dataelem.IsByteOrderSensitive(dataelem.VR(vr)) {
		return 0
	}
	if elem.Tag == pixelDataTag {
		return dataelem.PixelDataSwapWidth(dataelem.VR(vr), dfw.bitsAllocated)
	}
	return dataelem.PixelDataSwapWidth(dataelem.VR(vr), 0)
}

// copyValue writes an element whose size bytes are not in memory but read,
// a megabyte at a time, by read(chunk, done), which fills chunk with the
// bytes from offset done. It is what writeValueInFile and writeValueSource
// share, and makes the choices WriteDataElement makes for a value in
// memory, in the same order: the VR, the byte order (the value is held in
// the order sourceLittleEndian says), undefined length and a closing
// delimiter for encapsulated Pixel Data (PS3.5 A.4), whose items are never
// padded, and the padding of an odd length. The context is looked at
// before each piece.
func (dfw *DCMFileWriter) copyValue(elem *DataElement, forceExplicitVR bool, size int64, sourceLittleEndian bool,
	read func(chunk []byte, done int64) error) (err error) {
	vr := elementVR(elem)
	swap := dfw.swapWidth(elem, vr, sourceLittleEndian)

	length := uint32(size)
	pad := length%2 != 0
	if dfw.encapsulated && elem.Tag == pixelDataTag {
		length, pad = undefinedLength, false
		defer func() {
			if err == nil {
				err = dfw.writeSequenceDelimiter()
			}
		}()
	} else if pad {
		length++
	}

	if err := dfw.writeHeader(elem.Tag, vr, length, dfw.explicitVR || forceExplicitVR); err != nil {
		return err
	}

	if dfw.measuring {
		// Counted, not read: the value is read once, when it is written.
		dfw.skipped += size
		dfw.position += size
		size = 0
	}
	buf := make([]byte, min(int64(copyChunk), size))
	for done := int64(0); done < size; {
		chunk := buf[:min(int64(len(buf)), size-done)]
		if err := dfw.check.Copied(len(chunk)); err != nil {
			return err
		}
		if err := read(chunk, done); err != nil {
			return err
		}
		dataelem.SwapBytes(chunk, swap)
		if err := dfw.writer.WriteBytes(chunk); err != nil {
			return fmt.Errorf("failed to write data element value: %w", err)
		}
		done += int64(len(chunk))
		dfw.position += int64(len(chunk))
	}

	if pad {
		// The VR's padding byte, as padValueForVR gives a value in memory.
		if err := dfw.writer.WriteBytes(padValueForVR(vr, []byte{0})[1:]); err != nil {
			return fmt.Errorf("failed to write data element value: %w", err)
		}
		dfw.position++
	}
	return nil
}

// streamWriter is where a streamed value is written: it reverses what it is
// given to the byte order of the target, in whole numbers, and passes it on.
type streamWriter struct {
	dfw *DCMFileWriter
	// swap is the width numbers are reversed at, or 0 for none; held is the
	// start of a number whose end has not come yet.
	swap    int
	held    []byte
	written int64
	err     error
}

func (s *streamWriter) Write(p []byte) (int, error) {
	n := len(p)
	if s.swap > 1 {
		// Reversed on a copy: the producer may reuse what it passed.
		whole := append(append([]byte(nil), s.held...), p...)
		keep := len(whole) % s.swap
		s.held = append(s.held[:0], whole[len(whole)-keep:]...)
		whole = whole[:len(whole)-keep]
		dataelem.SwapBytes(whole, s.swap)
		p = whole
	}
	return n, s.put(p)
}

// put writes bytes to the output.
func (s *streamWriter) put(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if err := s.dfw.check.Copied(len(p)); err != nil {
		s.err = err
		return err
	}
	if err := s.dfw.writer.WriteBytes(p); err != nil {
		s.err = fmt.Errorf("failed to write data element value: %w", err)
		return s.err
	}
	s.written += int64(len(p))
	s.dfw.position += int64(len(p))
	return nil
}

// writeStreamed writes an element whose value is made as it is written. It
// makes the choices writeValueInFile makes, in the same order: the VR, the
// byte order, and padding.
func (dfw *DCMFileWriter) writeStreamed(elem *DataElement, forceExplicitVR bool) error {
	stream := elem.Stream
	if stream.Encapsulated {
		return dfw.writeStreamedItems(elem, forceExplicitVR)
	}
	if stream.WriteValue == nil || stream.Length < 0 || stream.Length >= int64(undefinedLength) {
		return fmt.Errorf("element %s: %s cannot be written as one value", elem.Tag.String(), stream)
	}
	if dfw.encapsulated && elem.Tag == pixelDataTag {
		// A streamed value is the samples themselves. Written as fragments
		// it would be an image that decodes to nothing.
		return fmt.Errorf("element %s: %s is native samples, and the target transfer syntax encapsulates Pixel Data",
			elem.Tag.String(), stream)
	}

	vr := elementVR(elem)
	// The value arrives little endian, as a data set holds it.
	swapWidth := dfw.swapWidth(elem, vr, true)

	length := uint32(stream.Length)
	pad := length%2 != 0
	if pad {
		length++
	}
	if err := dfw.writeHeader(elem.Tag, vr, length, dfw.explicitVR || forceExplicitVR); err != nil {
		return err
	}

	if dfw.measuring {
		// Counted, not made: the value is made once, when it is written.
		dfw.skipped += int64(length)
		dfw.position += int64(length)
		return nil
	}
	out := &streamWriter{dfw: dfw, swap: swapWidth}
	if err := stream.WriteValue(dfw.source, dfw.sourceLittleEndian, out); err != nil {
		if out.err != nil {
			return out.err
		}
		return fmt.Errorf("element %s: making its value: %w", elem.Tag.String(), err)
	}
	// A number that did not end is written as it is, which is what reversing
	// a value does to bytes short of a whole number.
	if err := out.put(out.held); err != nil {
		return err
	}
	if out.written != stream.Length {
		return fmt.Errorf("element %s: its value is %d bytes and %d were made", elem.Tag.String(), stream.Length, out.written)
	}

	if pad {
		if err := dfw.writer.WriteBytes(padValueForVR(vr, []byte{0})[1:]); err != nil {
			return fmt.Errorf("failed to write data element value: %w", err)
		}
		dfw.position++
	}
	return nil
}

// writeStreamedItems writes encapsulated Pixel Data coded as it is
// written (dataelem.StreamedValue.Encapsulated): undefined length, the
// items as WriteValue makes them, and the Sequence Delimitation Item, as
// copyValue writes encapsulated Pixel Data left in the file. The items are
// little endian whatever the target, as encapsulated Pixel Data is (PS3.5
// A.4). Measuring a group, the items are made and counted, since nothing
// else says how long they are.
func (dfw *DCMFileWriter) writeStreamedItems(elem *DataElement, forceExplicitVR bool) error {
	stream := elem.Stream
	if stream.WriteValue == nil {
		return fmt.Errorf("element %s: %s has nothing to make it", elem.Tag.String(), stream)
	}
	if elem.Tag != pixelDataTag || !dfw.encapsulated {
		return fmt.Errorf("element %s: %s, and the target transfer syntax does not encapsulate Pixel Data",
			elem.Tag.String(), stream)
	}
	if err := dfw.writeHeader(elem.Tag, elementVR(elem), undefinedLength, dfw.explicitVR || forceExplicitVR); err != nil {
		return err
	}
	if dfw.measuring {
		counter := &streamSink{w: io.Discard}
		if err := stream.WriteValue(dfw.source, dfw.sourceLittleEndian, counter); err != nil {
			return fmt.Errorf("element %s: making its value: %w", elem.Tag.String(), err)
		}
		dfw.skipped += counter.n
		dfw.position += counter.n
	} else {
		out := &streamWriter{dfw: dfw}
		if err := stream.WriteValue(dfw.source, dfw.sourceLittleEndian, out); err != nil {
			if out.err != nil {
				return out.err
			}
			return fmt.Errorf("element %s: making its value: %w", elem.Tag.String(), err)
		}
	}
	return dfw.writeSequenceDelimiter()
}

// writeValueSource writes an element whose value is read from a
// dataelem.ValueSource, through copyValue as writeValueInFile does, so the
// two write the same bytes. The source is little endian, as a data set
// holds a value.
func (dfw *DCMFileWriter) writeValueSource(elem *DataElement, forceExplicitVR bool) error {
	size := elem.Source.Len()
	if size < 0 || size >= int64(undefinedLength) {
		return fmt.Errorf("element %s: a value of %d bytes cannot be written as one value", elem.Tag.String(), size)
	}
	if dfw.measuring {
		return dfw.copyValue(elem, forceExplicitVR, size, true, nil)
	}
	// Opened before the header is written, so a source that cannot be
	// opened leaves nothing of the element behind.
	r, err := elem.Source.Open()
	if err != nil {
		return fmt.Errorf("element %s: opening its value: %w", elem.Tag.String(), err)
	}
	defer r.Close()
	if err := dfw.copyValue(elem, forceExplicitVR, size, true, func(chunk []byte, done int64) error {
		if _, err := io.ReadFull(r, chunk); err != nil {
			return fmt.Errorf("element %s: its value is %d bytes and the source gave %d: %w",
				elem.Tag.String(), size, done, err)
		}
		return nil
	}); err != nil {
		return err
	}
	// A source that has more than it said leaves a length field that does
	// not describe what it holds.
	if n, _ := r.Read(make([]byte, 1)); n > 0 {
		return fmt.Errorf("element %s: its value is %d bytes and the source gives more", elem.Tag.String(), size)
	}
	return nil
}

// seekBuffer is an in-memory io.WriteSeeker used to serialize nested sequence
// content so its length can be stated before it is written. Only append-style
// writing is used, so Seek reports the current end.
type seekBuffer struct {
	buf bytes.Buffer
}

func (s *seekBuffer) Write(p []byte) (int, error) { return s.buf.Write(p) }

func (s *seekBuffer) Seek(_ int64, _ int) (int64, error) { return int64(s.buf.Len()), nil }

func (s *seekBuffer) Bytes() []byte { return s.buf.Bytes() }

// EncodeFileHeader returns what comes before the data set in a Part 10 file:
// the 128-byte preamble, "DICM", and the File Meta Information that
// WriteFileMetaInfo writes for meta (PS3.10 7.1). The data set follows it,
// encoded in meta.TransferSyntaxUID.
//
// It is for a writer that has the data set as bytes already encoded, such as
// a C-STORE received over the network, and copies them after the header
// without decoding them.
func EncodeFileHeader(meta *FileMetaInfo) ([]byte, error) {
	buf := &seekBuffer{}
	w := NewDCMFileWriter(filebase.NewFileWriter(buf))
	var preamble []byte
	if meta != nil {
		preamble = meta.Preamble
	}
	if err := w.writePreamble(preamble); err != nil {
		return nil, err
	}
	if err := w.WriteDICMPrefix(); err != nil {
		return nil, err
	}
	if err := w.WriteFileMetaInfo(meta); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeSequence serializes a Sequence (SQ) element and its nested items.
//
// Items are written with explicit lengths rather than delimiters, so the
// encoding is self-describing. Item tags always use the implicit-style header
// — tag then 4-byte length, no VR — even inside an explicit VR transfer
// syntax (PS3.5 Section 7.5).
//
// The sequence itself has an explicit length too, except in Implicit VR when
// the dictionary does not call its tag a sequence: a private sequence above
// all. There nothing but an undefined length tells a reader the element holds
// items (PS3.5 6.2.2 Note 5, CP-246), so it is written with one and closed by
// a Sequence Delimitation Item (PS3.5 7.5.1). With its byte count instead,
// dcmtk and pydicom read the whole sequence as one opaque value, and so did
// this library's own reader: a vendor's private sequence did not survive one
// pass through anonymize or modify as a sequence. The items inside may keep
// their lengths; both readers parse them once they know they are items.
//
// A sequence given VR UN is written as UN with its items in Implicit VR
// Little Endian (PS3.5 6.2.2 Note 2): the form a sequence takes from a
// sender that did not know its tag, kept as it was received.
func (dfw *DCMFileWriter) writeSequence(elem *DataElement, forceExplicitVR bool) error {
	explicitVR := dfw.explicitVR || forceExplicitVR
	vr, implicitItems := "SQ", false
	if elem.VR == "UN" && explicitVR {
		vr, implicitItems = "UN", true
	}

	// Serialize the items first so the sequence length is known up front.
	// Measuring the group for its length may have encoded them already.
	itemBytes, encoded := dfw.encodedItems[elem]
	if encoded && !dfw.measuring {
		delete(dfw.encodedItems, elem)
	}
	if !encoded {
		var err error
		if itemBytes, err = dfw.encodeSequenceItems(elem.Items, forceExplicitVR, implicitItems); err != nil {
			return err
		}
		if dfw.measuring && dfw.encodedItems != nil {
			dfw.encodedItems[elem] = itemBytes
		}
	}

	length := uint32(len(itemBytes))
	if elem.UndefinedLength || elem.Tag.SequenceNeedsUndefinedLength(explicitVR) {
		length = undefinedLength
	}

	if err := dfw.WriteTag(elem.Tag); err != nil {
		return err
	}

	if explicitVR {
		if err := dfw.writer.WriteBytes([]byte(vr)); err != nil {
			return fmt.Errorf("failed to write SQ VR: %w", err)
		}
		if err := dfw.writer.WriteBytes([]byte{0x00, 0x00}); err != nil {
			return fmt.Errorf("failed to write reserved bytes: %w", err)
		}
		dfw.position += 4
	}

	if err := dfw.writer.WriteUint32(length); err != nil {
		return fmt.Errorf("failed to write sequence length: %w", err)
	}
	dfw.position += 4

	if len(itemBytes) > 0 {
		if err := dfw.writeValue(itemBytes); err != nil {
			return fmt.Errorf("failed to write sequence items: %w", err)
		}
		dfw.position += int64(len(itemBytes))
	}

	if length == undefinedLength {
		return dfw.writeSequenceDelimiter()
	}
	return nil
}

// encodeSequenceItems serializes sequence items into a buffer so the enclosing
// sequence can state its length. implicitLE encodes them in Implicit VR
// Little Endian, as the items of a UN sequence are.
func (dfw *DCMFileWriter) encodeSequenceItems(items []*SequenceItem, forceExplicitVR, implicitLE bool) ([]byte, error) {
	// The reader refuses a sequence nested past MaxSequenceDepth; written,
	// it was a file go-dicom could not read back.
	if dfw.depth >= fileparse.MaxSequenceDepth {
		return nil, fmt.Errorf("sequences nested more than %d deep, which filereader refuses to read (MaxSequenceDepth)",
			fileparse.MaxSequenceDepth)
	}
	var out []byte
	littleEndian := dfw.littleEndian || implicitLE

	for _, item := range items {
		if item == nil {
			continue
		}

		body, err := dfw.encodeElements(item.Elements, forceExplicitVR, implicitLE)
		if err != nil {
			return nil, err
		}

		// Item header: (FFFE,E000) then a 4-byte length, no VR.
		length := uint32(len(body))
		if item.UndefinedLength {
			length = undefinedLength
		}
		out = appendItemHeader(out, tag.ItemTag, length, littleEndian)
		out = append(out, body...)
		if item.UndefinedLength {
			out = appendItemHeader(out, tag.ItemDelimiterTag, 0, littleEndian)
		}
	}

	return out, nil
}

// appendItemHeader appends an item tag and its 4-byte length (PS3.5 7.5).
func appendItemHeader(out []byte, t tag.Tag, length uint32, littleEndian bool) []byte {
	out = append(out, t.ToBytes(littleEndian)...)
	if littleEndian {
		return binary.LittleEndian.AppendUint32(out, length)
	}
	return binary.BigEndian.AppendUint32(out, length)
}

// encodeElements serializes a list of elements to bytes using a scratch
// writer, so nested content can be sized before being written. implicitLE
// encodes them in Implicit VR Little Endian whatever the writer's syntax.
func (dfw *DCMFileWriter) encodeElements(elements []*DataElement, forceExplicitVR, implicitLE bool) ([]byte, error) {
	buf := &seekBuffer{}
	littleEndian, explicitVR := dfw.littleEndian, dfw.explicitVR
	if implicitLE {
		littleEndian, explicitVR, forceExplicitVR = true, false, false
	}
	nested := dfw.nested(buf, explicitVR, littleEndian)
	nested.item = true
	nested.depth = dfw.depth + 1
	if err := nested.writeElements(elements, forceExplicitVR); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// nested is a writer onto sink that writes as dfw does, with its hooks,
// value source and context, in the encoding given: the writer of a
// sequence's items, measured before they are written, and of a deflated
// data set.
func (dfw *DCMFileWriter) nested(sink io.WriteSeeker, explicitVR, littleEndian bool) *DCMFileWriter {
	inner := filebase.NewFileWriter(sink)
	if littleEndian {
		inner.SetByteOrder(filebase.LittleEndian)
	} else {
		inner.SetByteOrder(filebase.BigEndian)
	}
	nested := NewDCMFileWriter(inner)
	nested.hookChain = dfw.hookChain
	nested.explicitVR = explicitVR
	nested.littleEndian = littleEndian
	nested.source, nested.sourceLittleEndian = dfw.source, dfw.sourceLittleEndian
	nested.check = dfw.check
	// The syntax is the file's, and so is whether it encapsulates Pixel
	// Data: an icon's in a sequence item is fragments as the image's is.
	// Left unset, it was written as a defined length OB of the fragments.
	nested.encapsulated = dfw.encapsulated
	nested.item = dfw.item
	return nested
}

// writeElements writes the elements of one data set, or of one item, in
// order, each group length among them first set to what follows it.
//
// The PreSerialization hooks run for every element first, so a group length
// counts its group as the hooks have it written: without an element a hook
// drops, and an element a hook changes at its new length.
func (dfw *DCMFileWriter) writeElements(elements []*DataElement, forceExplicitVR bool) error {
	if dfw.hookChain != nil && dfw.hookChain.HookCountAtLevel(hooks.PreSerialization) > 0 {
		serialized := make([]*DataElement, 0, len(elements))
		for _, e := range elements {
			if e == nil {
				continue
			}
			written, dropped, err := dfw.preSerialize(e)
			if err != nil {
				return err
			}
			if !dropped {
				serialized = append(serialized, written)
			}
		}
		elements = serialized
	}
	defer func() { dfw.encodedItems = nil }()
	elements, err := dfw.withGroupLengths(elements, forceExplicitVR)
	if err != nil {
		return err
	}
	for _, e := range elements {
		if e == nil {
			continue
		}
		if err := dfw.check.Element(); err != nil {
			return err
		}
		if err := dfw.writeSerialized(e, forceExplicitVR); err != nil {
			return err
		}
	}
	return nil
}

// withGroupLengths returns elements with the value of each group length
// (gggg,0000) outside the file meta set to the number of bytes the
// elements of its group after it take as this writer writes them, which
// is what PS3.5 7.2 has it say. The value read was written as it was,
// and after an edit to its group, or a write in another encoding, it
// described a group that was no longer there. elements is not changed.
func (dfw *DCMFileWriter) withGroupLengths(elements []*DataElement, forceExplicitVR bool) ([]*DataElement, error) {
	var out []*DataElement
	for i, e := range elements {
		if e == nil || e.Tag.Element() != 0x0000 || e.Tag.Group() == 0x0002 || e.Tag.Group() == 0xFFFE ||
			e.Items != nil || e.InFile != nil || e.Stream != nil || e.Source != nil || len(e.Value) != 4 {
			continue
		}
		// Measured with a writer that writes nowhere. The elements have been
		// through the PreSerialization hooks already, and the measuring
		// writer does not run them again for these; the items of a sequence
		// are encoded through them, once, and kept for the write. A value
		// not in memory is counted from its length, not read.
		counter := &streamSink{w: io.Discard}
		measure := dfw.nested(counter, dfw.explicitVR, dfw.littleEndian)
		measure.measuring = true
		if dfw.encodedItems == nil {
			dfw.encodedItems = map[*DataElement][]byte{}
		}
		measure.encodedItems = dfw.encodedItems
		for _, member := range elements[i+1:] {
			if member == nil {
				continue
			}
			if member.Tag.Group() != e.Tag.Group() {
				break
			}
			if err := measure.writeDataElement(member, forceExplicitVR); err != nil {
				return nil, err
			}
		}
		if counter.n+measure.skipped > int64(^uint32(0)) {
			continue
		}
		if out == nil {
			out = append([]*DataElement(nil), elements...)
		}
		value := binary.LittleEndian.AppendUint32(nil, uint32(counter.n+measure.skipped))
		out[i] = &DataElement{Tag: e.Tag, VR: e.VR, Value: value, Length: 4}
	}
	if out == nil {
		return elements, nil
	}
	return out, nil
}

// WriteDataElements writes multiple data elements.
//
// A group length (gggg,0000) among them is written with the length of the
// elements of its group that follow it, whatever value it holds (PS3.5 7.2).
func (dfw *DCMFileWriter) WriteDataElements(elements []*DataElement) error {
	return dfw.writeElements(elements, false)
}

// GetPosition returns the current position in the file.
func (dfw *DCMFileWriter) GetPosition() int64 {
	return dfw.position
}

// RegisterHook registers a hook function at the specified processing level.
// Hooks allow custom processing of data elements before writing.
// Multiple hooks can be registered at the same level; they execute in order.
//
// The writer runs two levels, for each element WriteDataElement writes:
// PreSerialization before writing it, the element a hook returns being the
// one written (its VR and value bytes; the tag is kept), and none written when
// a hook returns nil, as FilteringHookFunc does for an element it drops; and
// PostSerialization after writing it, for hooks that look, not change. An
// error from a hook stops the write with it. Hooks at the other levels are
// held, and not run by the writer.
func (dfw *DCMFileWriter) RegisterHook(level hooks.HookLevel, fn hooks.AdvancedHookFunc) error {
	if dfw.hookChain == nil {
		dfw.hookChain = hooks.NewHookChain()
	}
	return dfw.hookChain.RegisterHook(level, fn)
}

// GetHookChain returns the hook chain for this writer.
// Allows direct access for advanced hook chain operations.
func (dfw *DCMFileWriter) GetHookChain() *hooks.HookChain {
	if dfw.hookChain == nil {
		dfw.hookChain = hooks.NewHookChain()
	}
	return dfw.hookChain
}

// GetElementCount returns the number of data elements that have been written.
func (dfw *DCMFileWriter) GetElementCount() int {
	return dfw.elementCount
}

// Flush flushes any buffered data.
func (dfw *DCMFileWriter) Flush() error {
	return dfw.writer.Flush()
}

// Close closes the writer.
func (dfw *DCMFileWriter) Close() error {
	if err := dfw.Flush(); err != nil {
		return err
	}
	return dfw.writer.Close()
}

// Helper functions

// ConvertDataElementToRaw converts a DataElement to a RawDataElement for hook processing.
//
// Deprecated: nothing runs the raw element callbacks of package hooks, so
// the result has no use in this library; use RegisterHook to process
// elements as they are written.
func ConvertDataElementToRaw(elem *DataElement) (*hooks.RawDataElement, error) {
	if elem == nil {
		return nil, fmt.Errorf("data element cannot be nil")
	}
	vr := elem.VR
	raw := &hooks.RawDataElement{
		Tag:   elem.Tag.String(),
		VR:    &vr,
		Value: elem.Value,
	}
	return raw, nil
}

// isShortVR reports whether an explicit VR has a 2-byte length (PS3.5 7.1.2);
// internal/vr holds the list of those that have the long form.
func isShortVR(v string) bool { return !vrfacts.HasLongLength(v) }

// WriteDICOMFile writes a complete DICOM file.
type DICOMFileWriter struct {
	writer       *DCMFileWriter
	metaInfo     *FileMetaInfo
	dataElements []*DataElement
}

// NewDICOMFileWriter creates a new DICOM file writer.
func NewDICOMFileWriter(writer filebase.Writer) *DICOMFileWriter {
	return &DICOMFileWriter{
		writer:       NewDCMFileWriter(writer),
		dataElements: make([]*DataElement, 0),
	}
}

// SetFileMetaInfo sets the file meta information.
func (dfw *DICOMFileWriter) SetFileMetaInfo(metaInfo *FileMetaInfo) {
	dfw.metaInfo = metaInfo

	// Set transfer syntax properties
	if metaInfo != nil && metaInfo.TransferSyntaxUID != "" {
		dfw.writer.SetEncapsulated(isEncapsulatedSyntax(metaInfo.TransferSyntaxUID))
		explicitVR, littleEndian := determineTransferSyntax(metaInfo.TransferSyntaxUID)
		dfw.writer.SetExplicitVR(explicitVR)
		dfw.writer.SetLittleEndian(littleEndian)
	}
}

// SetValueSource names the file the values of elements with InFile set are
// copied from, and the byte order of its data set; see
// DCMFileWriter.SetValueSource.
func (dfw *DICOMFileWriter) SetValueSource(source io.ReaderAt, littleEndian bool) {
	dfw.writer.SetValueSource(source, littleEndian)
}

// AddDataElement adds a data element to the dataset.
func (dfw *DICOMFileWriter) AddDataElement(elem *DataElement) error {
	if elem == nil {
		return fmt.Errorf("data element is nil")
	}
	dfw.dataElements = append(dfw.dataElements, elem)
	return nil
}

// AddDataElements adds multiple data elements to the dataset.
func (dfw *DICOMFileWriter) AddDataElements(elements []*DataElement) error {
	for _, elem := range elements {
		if err := dfw.AddDataElement(elem); err != nil {
			return err
		}
	}
	return nil
}

// Write writes the complete DICOM file.
func (dfw *DICOMFileWriter) Write() error {
	return dfw.WriteContext(context.Background())
}

// WriteContext is Write under ctx, which can end it: the writer looks at
// ctx every 256 elements and every megabyte of value bytes, and once it is
// done returns its error (context.Canceled or context.DeadlineExceeded),
// with what was written so far left in the output. A ctx that cannot be
// canceled is not looked at, and the file is written as Write writes it.
func (dfw *DICOMFileWriter) WriteContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	check := ctxcheck.New(ctx)
	if err := check.Now(); err != nil {
		return err
	}
	dfw.writer.check = check
	defer func() { dfw.writer.check = nil }()
	err := dfw.write()
	if canceled := check.Err(); canceled != nil {
		return canceled
	}
	return err
}

// write is Write, under the check WriteContext set.
func (dfw *DICOMFileWriter) write() error {
	// Write preamble
	var preamble []byte
	if dfw.metaInfo != nil {
		preamble = dfw.metaInfo.Preamble
	}
	if err := dfw.writer.writePreamble(preamble); err != nil {
		return fmt.Errorf("failed to write preamble: %w", err)
	}

	// Write DICM magic
	if err := dfw.writer.WriteDICMPrefix(); err != nil {
		return fmt.Errorf("failed to write DICM prefix: %w", err)
	}

	// The file meta header is always Explicit VR Little Endian, whatever the
	// transfer syntax it declares for the data set that follows (PS3.10
	// Section 7.1). Writing it in the data set's byte order produced a header
	// whose very first tag read back as (0200,0000).
	if dfw.metaInfo != nil {
		explicitVR, littleEndian := dfw.writer.explicitVR, dfw.writer.littleEndian
		dfw.writer.SetExplicitVR(true)
		dfw.writer.SetLittleEndian(true)

		err := dfw.writer.WriteFileMetaInfo(dfw.metaInfo)

		// Restore the data set's encoding before writing it.
		dfw.writer.SetExplicitVR(explicitVR)
		dfw.writer.SetLittleEndian(littleEndian)

		if err != nil {
			return fmt.Errorf("failed to write file meta information: %w", err)
		}
	}

	// Under the Deflated syntax the data set that follows the meta header is
	// raw DEFLATE. Without this the writer produced a file declaring
	// 1.2.840.10008.1.2.1.99 whose body was uncompressed, so nothing —
	// including this library's own reader — could read it back.
	if dfw.metaInfo != nil && dfw.metaInfo.TransferSyntaxUID == DeflatedExplicitVRLittleEndianUID {
		return dfw.writeDeflatedDataSet()
	}

	// Write dataset elements
	if err := dfw.writer.WriteDataElements(dfw.dataElements); err != nil {
		return fmt.Errorf("failed to write data elements: %w", err)
	}

	return nil
}

// DeflatedExplicitVRLittleEndianUID is the transfer syntax whose data set is
// DEFLATE-compressed after the file meta header (PS3.5 Annex A.5). It is
// filereader's constant, which TestDeflatedUIDIsTheRegistrys holds to the uid
// registry, so the reader and the writer cannot disagree.
const DeflatedExplicitVRLittleEndianUID = fileparse.DeflatedExplicitVRLittleEndianUID

// writeDeflatedDataSet serializes the elements through a DEFLATE stream onto
// the file, after the meta header.
//
// DEFLATE is a single stream over the body, not a per-element encoding, but it
// does not need the body whole: each element is encoded as it is reached and
// goes through the compressor, so the memory is the compressor's and one
// element's, and a value copied from a value source (SetValueSource) is a
// megabyte at a time. The body was encoded to memory first, which made
// rewriting a deflated file as large as it was inflated.
func (dfw *DICOMFileWriter) writeDeflatedDataSet() error {
	zw, err := flate.NewWriter(dfw.writer.writer, flate.DefaultCompression)
	if err != nil {
		return fmt.Errorf("failed to start the deflate stream: %w", err)
	}

	nested := dfw.writer.nested(&streamSink{w: zw}, dfw.writer.explicitVR, dfw.writer.littleEndian)
	if err := nested.writeElements(dfw.dataElements, false); err != nil {
		_ = zw.Close()
		return fmt.Errorf("failed to encode data set for deflating: %w", err)
	}

	// Close flushes the final block; a stream left unclosed decompresses short.
	if err := zw.Close(); err != nil {
		return fmt.Errorf("failed to finish the deflate stream: %w", err)
	}
	return nil
}

// streamSink is the io.WriteSeeker a scratch writer writes through onto a
// stream. Only append-style writing is used, so Seek reports what has been
// written.
type streamSink struct {
	w io.Writer
	n int64
}

func (s *streamSink) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	s.n += int64(n)
	return n, err
}

func (s *streamSink) Seek(_ int64, _ int) (int64, error) { return s.n, nil }

// Close closes the writer.
func (dfw *DICOMFileWriter) Close() error {
	return dfw.writer.Close()
}

// determineTransferSyntax determines if a transfer syntax uses explicit VR and little-endian.
// Uses the uid module for transfer syntax classification.
func determineTransferSyntax(ts string) (bool, bool) {
	return uid.TransferSyntaxEncoding(ts)
}
