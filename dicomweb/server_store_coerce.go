package dicomweb

import (
	"time"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Reasons for the Attribute Modification (0400,0565), Defined Terms of PS3.3
// C.12.1.1.9 (the Original Attributes Macro).
const (
	// reasonCoerce is "Replace, add or remove values of Attributes ... for
	// example, during import": what the server does to make the instance it
	// was sent into the one it keeps (a palette made RGB, 10.5.2).
	reasonCoerce = "COERCE"
	// reasonCorrect is "Replace or remove incorrect values, or add correct
	// values": a value the instance contradicts (Lossy Image Compression of
	// "00" on pixel data in a lossy syntax).
	reasonCorrect = "CORRECT"
)

// The attributes of an item of the Original Attributes Sequence (PS3.3
// C.12.1.1.9).
var (
	tagOriginalAttributesSequence = tag.New(0x0400, 0x0561)
	tagModifiedAttributesSequence = tag.New(0x0400, 0x0550)
	tagAttributeModificationTime  = tag.New(0x0400, 0x0562)
	tagModifyingSystem            = tag.New(0x0400, 0x0563)
	tagSourceOfPreviousValues     = tag.New(0x0400, 0x0564)
	tagReasonForModification      = tag.New(0x0400, 0x0565)
)

// paletteTags are the attributes of the Palette Color Lookup Table Macro
// (PS3.3 Table C.7-22a): the descriptors, the UID, the tables and the
// segmented tables.
var paletteTags = []tag.Tag{
	tag.New(0x0028, 0x1101), tag.New(0x0028, 0x1102), tag.New(0x0028, 0x1103),
	tag.New(0x0028, 0x1199),
	tag.New(0x0028, 0x1201), tag.New(0x0028, 0x1202), tag.New(0x0028, 0x1203),
	tag.New(0x0028, 0x1221), tag.New(0x0028, 0x1222), tag.New(0x0028, 0x1223),
}

// The padding of an image (PS3.3 C.7.5.1.1.2) and the lossy compression it
// has undergone (C.7.6.1.1.5).
var (
	tagPixelPaddingValue      = tag.New(0x0028, 0x0120)
	tagPixelPaddingRangeLimit = tag.New(0x0028, 0x0121)
	tagLossyCompression       = tag.New(0x0028, 0x2110)
	tagLossyMethod            = tag.New(0x0028, 0x2114)
)

// markLossy records that pixel data kept in a lossy syntax has lost
// information, as PS3.3 C.7.6.1.1.5 has an image say once it has been
// lossily compressed: Lossy Image Compression (0028,2110) "01", and Lossy
// Image Compression Method (0028,2114), when the metadata gives none, the
// Defined Term of the syntax (C.7.6.1.1.5.1, uid.TransferSyntaxFacts). A
// value other than "01" is corrected, and recorded as corrected; "Once this
// Attribute has been set to a Value of "01" it shall not be reset", so one
// of "01" is kept. No ratio is written: the server does not know what the
// stream was compressed from.
//
// A syntax that may be lossless (JPEG 2000 .91, HTJ2K .203, JPEG-LS
// near-lossless at NEAR 0) holding a stream that says it is lossless
// (stream, the syntax its first frame keeps) is not marked.
func markLossy(ds *dataset.Dataset, syntax, stream string, changed *coercions) {
	f, _ := uid.GetTransferSyntaxFacts(syntax)
	if f.LossyMethod == "" {
		return
	}
	if s, ok := uid.GetTransferSyntaxFacts(stream); ok && s.Lossless {
		return
	}
	if text(ds, tagLossyCompression) == "01" {
		return
	}
	before := snapshot(ds, tagLossyCompression)
	ds.Remove(tagLossyCompression)
	_ = ds.Add(dataelem.NewDataElement(tagLossyCompression, dataelem.CS, []byte("01")))
	if !present(ds, tagLossyMethod) {
		_ = ds.Add(dataelem.NewDataElement(tagLossyMethod, dataelem.CS, compress.PadToEven([]byte(f.LossyMethod))))
	}
	changed.since(reasonCorrect, ds, before)
}

// coercions are the attributes the server replaced or removed in an
// instance read from metadata, with the values the metadata gave them, by
// reason. PS3.18 10.5.2: "If any Attribute is coerced or corrected, the
// Original Attribute Sequence (0400,0561) shall be included in the DICOM
// Object that is stored". An attribute the server only adds, one the
// metadata left out, has no previous value and is not kept.
type coercions struct {
	reasons []string
	given   map[string]*dataset.Dataset
}

// snapshot is the elements of ds with the tags, as they are before the server
// changes them, for comparing with what it writes (see since).
func snapshot(ds *dataset.Dataset, tags ...tag.Tag) map[tag.Tag]*dataelem.DataElement {
	before := map[tag.Tag]*dataelem.DataElement{}
	for _, at := range tags {
		if elem, ok := ds.Get(at); ok {
			before[at] = elem
		}
	}
	return before
}

// since keeps, for the reason, each element of before that ds no longer
// holds or now holds with another value.
func (c *coercions) since(reason string, ds *dataset.Dataset, before map[tag.Tag]*dataelem.DataElement) {
	for at, old := range before {
		if now, ok := ds.Get(at); !ok || !old.Equals(now) {
			c.keep(reason, old)
		}
	}
}

// keep records one element the metadata gave, which the server replaced or
// removed for the reason.
func (c *coercions) keep(reason string, old *dataelem.DataElement) {
	if c.given == nil {
		c.given = map[string]*dataset.Dataset{}
	}
	item, ok := c.given[reason]
	if !ok {
		item = dataset.NewDataset()
		c.given[reason] = item
		c.reasons = append(c.reasons, reason)
	}
	_ = item.Add(old.Clone())
}

// record adds an item to the Original Attributes Sequence of ds for each
// reason something was kept, after any item already there ("Any existing
// Items in the Original Attributes Sequence shall be preserved", C.12.1.1.9).
// Source of Previous Values is Type 2 and left empty: the server knows only
// the connection the request came over, which is not the source C.12.1.1.9
// means (the institution the instance came from).
func (c *coercions) record(ds *dataset.Dataset, now time.Time) error {
	for _, reason := range c.reasons {
		item := dataset.NewDataset()
		for _, elem := range []*dataelem.DataElement{
			dataelem.NewDataElement(tagSourceOfPreviousValues, dataelem.LO, []byte{}),
			dataelem.NewDataElement(tagAttributeModificationTime, dataelem.DT,
				compress.PadToEven([]byte(now.UTC().Format("20060102150405.000000-0700")))),
			dataelem.NewDataElement(tagModifyingSystem, dataelem.LO, compress.PadToEven([]byte(uid.ImplementationVersionName))),
			dataelem.NewDataElement(tagReasonForModification, dataelem.CS, compress.PadToEven([]byte(reason))),
			// "Only a single Item shall be included in this Sequence."
			dataelem.NewDataElement(tagModifiedAttributesSequence, dataelem.SQ, sequence.NewFromItems(c.given[reason])),
		} {
			if err := item.Add(elem); err != nil {
				return err
			}
		}
		if seq, err := ds.GetSequence(tagOriginalAttributesSequence); err == nil {
			if err := seq.Append(item); err != nil {
				return err
			}
			continue
		}
		if err := ds.Add(dataelem.NewDataElement(tagOriginalAttributesSequence, dataelem.SQ, sequence.NewFromItems(item))); err != nil {
			return err
		}
	}
	return nil
}
