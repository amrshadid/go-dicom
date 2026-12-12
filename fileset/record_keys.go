package fileset

import (
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// recordKey is one key of a record type's table in PS3.3 F.5: its tag and
// its Type, "1", "1C", "2" or "2C", or "3" for one of keptType3Keys.
type recordKey struct {
	tag  tag.Tag
	kind string
}

// conditional reports whether the key is written only when its condition
// holds (Type 1C or 2C) or, for a Type 3 key, when the instance has it,
// rather than always, empty when the instance lacks it (Type 1 or 2).
func (k recordKey) conditional() bool {
	return strings.HasSuffix(k.kind, "C") || k.kind == "3"
}

// keptType3Keys are Type 3 keys the writer wrote before its keys were taken
// from the tables of PS3.3 F.5, and still writes, when the instance has
// them. A record may carry keys beyond its table's Type 1 and 2 ones (PS3.3
// F.3.2.2), and a reader of an earlier DICOMDIR may show them: dropping one
// loses what the media said and gains nothing.
//
// Content Creator's Name (0070,0084) was Type 2 in the Content
// Identification Macro the records include, and is Type 3 in the Content
// Creator Macro (Table 10.9.3-1) that macro includes (2026d and 2026e).
var keptType3Keys = func() map[string][]recordKey {
	creator := []recordKey{{tag.New(0x0070, 0x0084), "3"}} // Content Creator's Name
	m := map[string][]recordKey{}
	for _, recordType := range []string{RecordPresentation, RecordWFPresentation, RecordRegistration,
		RecordFiducial, RecordValueMap, RecordSurface, RecordTract, RecordMeasurement, RecordAnnotation} {
		m[recordType] = creator
	}
	return m
}()

// retiredRecordKeys are the keys PS3.3-2004 required of the record types it
// retired with the standalone classes (the Note to Table F.4-1), which the
// current edition no longer defines: an instance of one of those classes is
// indexed as that edition described it.
var retiredRecordKeys = map[string][]recordKey{
	recordOverlay:     {{tag.New(0x0020, 0x0022), "1"}}, // Overlay Number
	recordModalityLUT: {{tag.New(0x0020, 0x0026), "1"}}, // LUT Number
	recordVOILUT:      {{tag.New(0x0020, 0x0026), "1"}}, // LUT Number
	recordCurve:       {{tag.New(0x0020, 0x0024), "1"}}, // Curve Number
	recordStoredPrint: {{tag.New(0x0020, 0x0013), "1"}}, // Instance Number
}

// recordKeysOf returns the keys of a record type: those of its table in
// PS3.3 F.5 (generatedRecordKeys) and the Type 3 ones it keeps
// (keptType3Keys) or, for a retired type, those of PS3.3-2004. A PRIVATE
// record has none beyond the ones every record carries.
func recordKeysOf(recordType string) []recordKey {
	if keys, ok := generatedRecordKeys[recordType]; ok {
		if kept := keptType3Keys[recordType]; len(kept) > 0 {
			return append(append([]recordKey(nil), keys...), kept...)
		}
		return keys
	}
	return retiredRecordKeys[recordType]
}

// knownRecordType reports whether the writer knows the keys of a record
// type.
func knownRecordType(recordType string) bool {
	_, current := generatedRecordKeys[recordType]
	_, retired := retiredRecordKeys[recordType]
	return current || retired || recordType == RecordPrivate
}

var (
	tagVerificationFlag      = tag.New(0x0040, 0xA493)
	tagVerificationDateTime  = tag.New(0x0040, 0xA030)
	tagVerifyingObserverSeq  = tag.New(0x0040, 0xA073)
	tagContentSequence       = tag.New(0x0040, 0xA730)
	tagRelationshipType      = tag.New(0x0040, 0xA010)
	relationshipConceptModif = "HAS CONCEPT MOD"
)

// conditionalKey returns the value a record gives a Type 1C or 2C key of an
// instance, and false when the key's condition does not hold.
//
// For most of them the condition is that the instance has the attribute:
// "Required if present in the referenced Instance" (Implant Size, Referenced
// Image Evidence Sequence, the User Content Labels), or a condition only an
// instance that has it meets (a Blending Sequence, an HL7 Instance
// Identifier, the Referenced Series Sequence of a presentation state whose
// IOD has the module that holds it). Two are not attributes of the instance
// as they stand, and are made from it:
//
//   - Verification DateTime (0040,A030) of an SR DOCUMENT, "Required if
//     Verification Flag (0040,A493) is VERIFIED", is the most recent of the
//     Verification DateTimes in the instance's Verifying Observer Sequence
//     (PS3.3 Table F.5-25).
//   - Content Sequence (0040,A730) of an SR DOCUMENT or KEY OBJECT DOC holds
//     "all, and only" the Content Items with a HAS CONCEPT MOD relationship
//     from the root Content Item, and is required when there is one (Tables
//     F.5-25 and F.5-26). The items keep their own Attributes and lose any
//     Content Sequence below them.
func conditionalKey(ds *dataset.Dataset, t tag.Tag) (*dataelem.DataElement, bool) {
	switch t {
	case tagVerificationDateTime:
		return verificationDateTime(ds)
	case tagContentSequence:
		return conceptModifiers(ds)
	}
	return ds.Get(t)
}

func verificationDateTime(ds *dataset.Dataset) (*dataelem.DataElement, bool) {
	if flag, _ := textOf(ds, tagVerificationFlag); strings.TrimSpace(flag) != "VERIFIED" {
		return nil, false
	}
	// The values are compared as written, which orders them when they have
	// the same precision and offset, as one instance's normally do.
	latest := ""
	for _, item := range itemsOf(ds, tagVerifyingObserverSeq) {
		if v, ok := textOf(item, tagVerificationDateTime); ok && strings.TrimSpace(v) > latest {
			latest = strings.TrimSpace(v)
		}
	}
	if latest == "" {
		// No observer carries one; a value at the top level is the next
		// best source.
		if v, ok := textOf(ds, tagVerificationDateTime); ok {
			latest = strings.TrimSpace(v)
		}
	}
	if latest == "" {
		return nil, false
	}
	return dataelem.NewDataElement(tagVerificationDateTime, dataelem.DT, textValue(dataelem.DT, latest)), true
}

func conceptModifiers(ds *dataset.Dataset) (*dataelem.DataElement, bool) {
	var items []sequence.Item
	for _, item := range itemsOf(ds, tagContentSequence) {
		if rel, _ := textOf(item, tagRelationshipType); strings.TrimSpace(rel) != relationshipConceptModif {
			continue
		}
		copied := item.CloneWithSequences()
		copied.Remove(tagContentSequence)
		items = append(items, copied)
	}
	if len(items) == 0 {
		return nil, false
	}
	return dataelem.NewDataElement(tagContentSequence, dataelem.SQ, sequence.NewFromItems(items...)), true
}

// itemsOf returns the items of a sequence attribute.
func itemsOf(ds *dataset.Dataset, t tag.Tag) []*dataset.Dataset {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var out []*dataset.Dataset
	for _, item := range seq.Items() {
		if inner, ok := item.(*dataset.Dataset); ok && inner != nil {
			out = append(out, inner)
		}
	}
	return out
}

// textOf returns a text attribute's value without its padding.
func textOf(ds *dataset.Dataset, t tag.Tag) (string, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return "", false
	}
	return elem.Text()
}
