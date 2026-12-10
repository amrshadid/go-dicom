package validate

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/pixelsize"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/valuerep"
)

var (
	tagSOPInstanceUID      = tag.New(0x0008, 0x0018)
	tagStudyInstanceUID    = tag.New(0x0020, 0x000D)
	tagSeriesInstanceUID   = tag.New(0x0020, 0x000E)
	tagFrameOfReferenceUID = tag.New(0x0020, 0x0052)
	tagSamplesPerPixel     = tag.New(0x0028, 0x0002)
	tagPhotometric         = tag.New(0x0028, 0x0004)
	tagBitsAllocated       = tag.New(0x0028, 0x0100)
	tagBitsStored          = tag.New(0x0028, 0x0101)
	tagHighBit             = tag.New(0x0028, 0x0102)
	tagPixelData           = tag.New(0x7FE0, 0x0010)
	tagMediaSOPClass       = tag.New(0x0002, 0x0002)
	tagMediaSOPInstance    = tag.New(0x0002, 0x0003)
)

// consistency checks the rules between attributes that the module tables
// do not state, each where the standard does. Every one is an Error: each
// is a "shall" of the standard, and an instance that breaks it is read
// wrong by a reader that trusts either attribute.
func (c *checker) consistency(ds *dataset.Dataset) {
	c.pixelCells(ds)
	c.photometricSamples(ds)
	c.pixelDataLength(ds)
	c.fileMeta(ds)
	c.distinctUIDs(ds)
	c.srEvidence(ds)
	c.lookupTables(ds)
	c.referencedFrames(ds)
	c.referencedSeries(ds)
}

// consistent is a Finding of the consistency rules, for an attribute of the
// top level of the data set.
func consistent(t tag.Tag, ref, format string, args ...any) Finding {
	return Finding{Severity: Error, Tag: t.String(), Path: t.String(), Name: tagName(t), Module: "Consistency",
		Reference: ref, Rule: RuleConsistency, Message: fmt.Sprintf(format, args...)}
}

// intValue is the first value of an attribute of the data set as an
// integer, a binary one or an IS.
func intValue(ds *dataset.Dataset, t tag.Tag) (int, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return 0, false
	}
	values := valuesOf(ds, t, elem)
	if len(values) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(values[0]))
	return n, err == nil
}

// pixelCells checks Bits Allocated, Bits Stored and High Bit against each
// other, by PS3.5 8.1.1: "Bits Allocated shall either be 1, or a multiple
// of 8", "Bits Stored (0028,0101) shall never be larger than Bits Allocated"
// and "High Bit (0028,0102) shall be one less than Bits Stored".
func (c *checker) pixelCells(ds *dataset.Dataset) {
	allocated, hasAllocated := intValue(ds, tagBitsAllocated)
	stored, hasStored := intValue(ds, tagBitsStored)
	high, hasHigh := intValue(ds, tagHighBit)
	const ref = "PS3.5 8.1.1"
	if hasAllocated && allocated != 1 && allocated%8 != 0 {
		c.add(consistent(tagBitsAllocated, ref, "Bits Allocated is %d; Bits Allocated is 1 or a multiple of 8", allocated))
	}
	if hasAllocated && hasStored && stored > allocated {
		c.add(consistent(tagBitsStored, ref, "Bits Stored is %d, more than Bits Allocated (0028,0100), %d", stored, allocated))
	}
	if hasStored && hasHigh && high != stored-1 {
		c.add(consistent(tagHighBit, ref, "High Bit is %d and Bits Stored (0028,0101) %d; High Bit is one less than Bits Stored", high, stored))
	}
}

// photometricSamples checks Samples per Pixel against the Photometric
// Interpretation, by the sentence PS3.3 C.7.6.3.1.2 gives each term ("may
// be used only when Samples per Pixel (0028,0002) has a Value of 3"),
// which scripts/gen/iod-tables.py reads into photometricSamples.
func (c *checker) photometricSamples(ds *dataset.Dataset) {
	samples, ok := intValue(ds, tagSamplesPerPixel)
	if !ok {
		return
	}
	pi := strings.TrimSpace(text(ds, tagPhotometric))
	if want, known := photometricSamples[pi]; known && samples != want {
		c.add(consistent(tagSamplesPerPixel, "PS3.3 C.7.6.3.1.2",
			"Samples per Pixel is %d; Photometric Interpretation (0028,0004) %s is used only with %d", samples, pi, want))
	}
}

// valueLength is the length of an element's value, held or left in the file.
func valueLength(elem *dataelem.DataElement) (int64, bool) {
	switch v := elem.GetValue().(type) {
	case dataelem.ValueInFile:
		return v.Length, true
	case *dataelem.StreamedValue:
		return v.Length, true
	}
	raw, ok := elem.Bytes()
	return int64(len(raw)), ok
}

// pixelDataLength checks Pixel Data (7FE0,0010) against the transfer
// syntax and the image it describes. Native Pixel Data "occupies the entire
// Value" (PS3.5 3.10, Native Format) and its pixel cells are packed (PS3.5
// 8.1.1), so its length is what Rows, Columns, Samples per Pixel, Number of
// Frames and Bits Allocated make, padded to even (PS3.5 7.1.1); 8-bit
// YBR_FULL_422 stores two thirds of that (PS3.3 C.7.6.3.1.2). Encapsulated
// Pixel Data has VR OB (PS3.5 8.2: "If sent in an Encapsulated Format ...
// the Value Representation OB is used"), and its Basic Offset Table is empty
// or holds one offset for each frame (PS3.5 A.4).
func (c *checker) pixelDataLength(ds *dataset.Dataset) {
	elem, ok := ds.Get(tagPixelData)
	if !ok {
		return
	}
	ts := ds.TransferSyntaxUID()
	if c.opts.FileMeta != nil && c.opts.FileMeta.TransferSyntaxUID != "" {
		ts = c.opts.FileMeta.TransferSyntaxUID
	}
	facts, known := uid.GetTransferSyntaxFacts(ts)
	if !known {
		return
	}
	if facts.Encapsulated {
		if vr := elem.GetVR(); vr != dataelem.OB && vr != "" {
			c.add(consistent(tagPixelData, "PS3.5 8.2", "VR %s for encapsulated Pixel Data; it is OB", vr))
		}
		c.basicOffsetTable(ds, elem)
		return
	}
	length, ok := valueLength(elem)
	if !ok {
		return
	}
	want, err := dataset.DecodedPixelSize(ds)
	if err != nil {
		return // no image described: the Type checks say what is missing
	}
	samples, _ := intValue(ds, tagSamplesPerPixel)
	allocated, _ := intValue(ds, tagBitsAllocated)
	if pixelsize.NativeSubsampled(strings.TrimSpace(text(ds, tagPhotometric)), samples, allocated) {
		want = want / 3 * 2
	}
	if padded := want + want%2; length != padded {
		c.add(consistent(tagPixelData, "PS3.5 8.1.1, PS3.5 3.10",
			"%d bytes; the image Rows, Columns, Samples per Pixel, Number of Frames and Bits Allocated describe takes %d",
			length, padded))
	}
}

// basicOffsetTable checks that the Basic Offset Table of encapsulated Pixel
// Data is empty or holds one 32-bit offset for each frame (PS3.5 A.4). It
// reads the first item's header from the value, or from Options.Values for
// a value left in the file.
func (c *checker) basicOffsetTable(ds *dataset.Dataset, elem *dataelem.DataElement) {
	head := make([]byte, 8)
	switch v := elem.GetValue().(type) {
	case dataelem.ValueInFile:
		if c.opts.Values == nil || v.Length < 8 {
			return
		}
		if _, err := c.opts.Values.ReadAt(head, v.Offset); err != nil {
			return
		}
	default:
		raw, ok := elem.Bytes()
		if !ok || len(raw) < 8 {
			return
		}
		copy(head, raw)
	}
	if binary.LittleEndian.Uint16(head) != 0xFFFE || binary.LittleEndian.Uint16(head[2:]) != 0xE000 {
		return // not items: what the reader made of it is not this rule's to say
	}
	length := binary.LittleEndian.Uint32(head[4:])
	frames, ok := intValue(ds, tagNumberOfFrames)
	if !ok {
		frames = 1
	}
	if length != 0 && int64(length) != 4*int64(frames) {
		c.add(consistent(tagPixelData, "PS3.5 A.4",
			"a Basic Offset Table of %d bytes; it is empty or holds an offset for each of the %d frame(s), %d bytes",
			length, frames, 4*frames))
	}
}

// fileMeta checks the File Meta Information against the data set: Media
// Storage SOP Class UID and Media Storage SOP Instance UID are the SOP
// Class UID and SOP Instance UID of the data set (PS3.10 7.1).
func (c *checker) fileMeta(ds *dataset.Dataset) {
	m := c.opts.FileMeta
	if m == nil {
		return
	}
	for _, p := range []struct {
		meta, own tag.Tag
		value     string
	}{
		{tagMediaSOPClass, tagSOPClassUID, m.MediaStorageSOPClassUID},
		{tagMediaSOPInstance, tagSOPInstanceUID, m.MediaStorageSOPInstanceUID},
	} {
		meta := strings.TrimRight(p.value, "\x00 ")
		own := strings.TrimRight(text(ds, p.own), "\x00 ")
		if meta == "" || meta == own {
			continue
		}
		f := consistent(p.meta, "PS3.10 7.1", "%s, and %s %s in the data set is %s", meta, tagName(p.own), p.own, own)
		if own == "" {
			f.Message = fmt.Sprintf("%s, and the data set has no %s %s", meta, tagName(p.own), p.own)
		}
		c.add(f)
	}
	c.fileMetaElements(m)
}

// fileMetaType1 are the elements PS3.10 Table 7.1-1 gives Type 1: File Meta
// Information Group Length and Version, Media Storage SOP Class and
// Instance UIDs, Transfer Syntax UID and Implementation Class UID. The
// others are Type 3, but for Private Information (0002,0102), which is 1C
// on Private Information Creator UID (0002,0100).
var fileMetaType1 = []tag.Tag{
	tag.New(0x0002, 0x0000), tag.New(0x0002, 0x0001), tag.New(0x0002, 0x0002),
	tag.New(0x0002, 0x0003), tag.New(0x0002, 0x0010), tag.New(0x0002, 0x0012),
}

var (
	tagMetaGroupLength       = tag.New(0x0002, 0x0000)
	tagTransferSyntaxUID     = tag.New(0x0002, 0x0010)
	tagPrivateInfoCreatorUID = tag.New(0x0002, 0x0100)
	tagPrivateInfo           = tag.New(0x0002, 0x0102)
)

// fileMetaElements checks the elements of the File Meta Information against
// PS3.10 Table 7.1-1: the Type 1 elements are there with a value, Private
// Information is there with Private Information Creator UID, each element
// has the VR PS3.6 gives it and a value in its form (valuerep.CheckValue, as
// for the data set), the Transfer Syntax UID is one PS3.6 lists,
// and File Meta Information Group Length is the length of the elements
// after it (PS3.10 7.1).
func (c *checker) fileMetaElements(m *FileMeta) {
	if m.Elements == nil {
		return
	}
	const ref = "PS3.10 Table 7.1-1"
	meta := func(t tag.Tag, rule, format string, args ...any) Finding {
		return Finding{Severity: Error, Tag: t.String(), Path: t.String(), Name: tagName(t),
			Module: "File Meta Information", Reference: ref, Rule: rule, Message: fmt.Sprintf(format, args...)}
	}
	byTag := map[tag.Tag]FileMetaElement{}
	length := 0
	for _, e := range m.Elements {
		t := tag.Tag(e.Tag)
		byTag[t] = e
		vr, want := e.VR, t.GetVR()
		if want != "" && vr != "" && vr != want {
			c.add(meta(t, RuleVR, "written as %s; PS3.6 gives it the VR %s", vr, want))
		}
		if want != "" {
			vr = want
		}
		for _, v := range valuerep.CheckValue(vr, e.Value) {
			c.add(meta(t, RuleVR, "VR %s: %s", vr, v))
		}
		if t != tagMetaGroupLength {
			// PS3.5 7.1.2: a tag, a VR, a 2-byte length; or for the VRs
			// with a 4-byte length, 2 reserved bytes and the length.
			header := 8
			if vrfacts.HasLongLength(e.VR) {
				header = 12
			}
			length += header + len(e.Value)
		}
	}
	required := append([]tag.Tag(nil), fileMetaType1...)
	if _, ok := byTag[tagPrivateInfoCreatorUID]; ok {
		required = append(required, tagPrivateInfo)
	}
	for _, t := range required {
		e, ok := byTag[t]
		switch {
		case !ok:
			c.add(meta(t, "Type 1", "absent; a Type 1 element of the File Meta Information is required"))
		case len(strings.TrimRight(string(e.Value), "\x00 ")) == 0:
			c.add(meta(t, "Type 1", "present and empty; a Type 1 element of the File Meta Information has a value"))
		}
	}
	if e, ok := byTag[tagMetaGroupLength]; ok && len(e.Value) == 4 {
		if got := binary.LittleEndian.Uint32(e.Value); int(got) != length {
			c.add(meta(tagMetaGroupLength, RuleConsistency,
				"%d; the elements of the File Meta Information after it are %d bytes long (PS3.10 7.1)", got, length))
		}
	}
	if ts := strings.TrimRight(m.TransferSyntaxUID, "\x00 "); ts != "" && !uid.IsTransferSyntax(ts) {
		c.add(meta(tagTransferSyntaxUID, RuleConsistency, "%s is not a Transfer Syntax PS3.6 lists", ts))
	}
}

// distinctUIDs checks that the study, the series, the instance and the
// frame of reference are not identified by one UID. PS3.5 9: "the same UID
// cannot be used to identify both a study instance (Study Instance UID) and a
// series instance (Series Instance UID)", and so for any two different
// things. The finding is for the first of the two, in this order.
func (c *checker) distinctUIDs(ds *dataset.Dataset) {
	order := []tag.Tag{tagStudyInstanceUID, tagSeriesInstanceUID, tagSOPInstanceUID, tagFrameOfReferenceUID}
	values := make([]string, len(order))
	for i, t := range order {
		values[i] = strings.TrimRight(text(ds, t), "\x00 ")
	}
	for i := range order {
		for j := i + 1; j < len(order); j++ {
			if values[i] != "" && values[i] == values[j] {
				c.add(consistent(order[i], "PS3.5 9", "%s is also the %s %s; a UID identifies one thing",
					values[i], tagName(order[j]), order[j]))
			}
		}
	}
}

var (
	tagContentSequence       = tag.New(0x0040, 0xA730)
	tagCurrentEvidence       = tag.New(0x0040, 0xA375)
	tagPertinentEvidence     = tag.New(0x0040, 0xA385)
	tagReferencedSOPSequence = tag.New(0x0008, 0x1199)
	tagReferencedSOPInstance = tag.New(0x0008, 0x1155)
)

// srEvidence checks that each instance the content tree of an SR document
// references is listed in Current Requested Procedure Evidence Sequence
// (0040,A375) or Pertinent Other Evidence Sequence (0040,A385): PS3.3
// C.17.2.3 has the first "include ... all current evidence referenced in
// the Content Tree", and the second "all other evidence considered
// pertinent", so between them they list every reference. It applies to the
// IODs with the SR Document General module.
func (c *checker) srEvidence(ds *dataset.Dataset) {
	iod, ok := IODForSOPClass(c.report.SOPClassUID)
	if !ok {
		return
	}
	general := false
	for _, m := range iod.Modules {
		general = general || m.Module == "SR Document General"
	}
	if !general {
		return
	}
	// A reference is a Referenced SOP Instance UID in an item of a
	// Referenced SOP Sequence, at any depth under a top-level sequence.
	references := func(under tag.Tag, fn func(uid, where string)) {
		walk(ds, "", nil, func(item *dataset.Dataset, t tag.Tag, _ *dataelem.DataElement, where string, enclosing []*dataset.Dataset) {
			if t != tagReferencedSOPInstance || len(enclosing) == 0 || !strings.HasPrefix(where, under.String()) {
				return
			}
			if _, inReference := enclosing[0].Get(tagReferencedSOPSequence); inReference {
				fn(strings.TrimRight(text(item, t), "\x00 "), where)
			}
		})
	}
	listed := map[string]bool{}
	for _, t := range []tag.Tag{tagCurrentEvidence, tagPertinentEvidence} {
		references(t, func(uid, _ string) { listed[uid] = true })
	}
	references(tagContentSequence, func(uid, where string) {
		if uid == "" || listed[uid] {
			return
		}
		c.add(Finding{Severity: Error, Tag: tagReferencedSOPInstance.String(), Path: where,
			Name: tagName(tagReferencedSOPInstance), Module: "Consistency", Reference: "PS3.3 C.17.2.3",
			Rule: RuleConsistency, Message: fmt.Sprintf("the content tree references %s, which neither Current "+
				"Requested Procedure Evidence Sequence (0040,A375) nor Pertinent Other Evidence Sequence "+
				"(0040,A385) lists", uid)})
	})
}
