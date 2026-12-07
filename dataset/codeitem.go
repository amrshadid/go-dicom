package dataset

import (
	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The attributes of a Code Sequence item (PS3.3 Table 8.8-1).
var (
	tagCodeValue            = tag.New(0x0008, 0x0100)
	tagCodingSchemeDesignat = tag.New(0x0008, 0x0102)
	tagCodingSchemeVersion  = tag.New(0x0008, 0x0103)
	tagCodeMeaning          = tag.New(0x0008, 0x0104)
)

// CodeItem returns the item of a Code Sequence that holds c: Code Value,
// Coding Scheme Designator, Coding Scheme Version when c has one, and Code
// Meaning (PS3.3 Table 8.8-1). It is the one way the library builds a coded
// entry, for the writers of reports, segmentations and presentation states,
// each of which has a dozen Code Sequences.
func CodeItem(c codes.Code) *Dataset {
	item := NewDataset()
	_ = item.Add(dataelem.NewDataElement(tagCodeValue, dataelem.SH, c.Value))
	_ = item.Add(dataelem.NewDataElement(tagCodingSchemeDesignat, dataelem.SH, c.SchemeDesignator))
	if c.SchemeVersion != "" {
		_ = item.Add(dataelem.NewDataElement(tagCodingSchemeVersion, dataelem.SH, c.SchemeVersion))
	}
	_ = item.Add(dataelem.NewDataElement(tagCodeMeaning, dataelem.LO, c.Meaning))
	return item
}

// SetSequence sets the sequence at t to hold items, replacing one already
// there. A nil item is an error, since a sequence cannot hold one; no item
// gives an empty sequence, which is how a Type 2 sequence is written
// without a value.
func (ds *Dataset) SetSequence(t tag.Tag, items ...*Dataset) error {
	seq := sequence.New()
	for _, item := range items {
		if item == nil {
			return &nilItemError{t}
		}
		if err := seq.Append(item); err != nil {
			return err
		}
	}
	ds.Remove(t)
	return ds.AddSequence(t, seq)
}

type nilItemError struct{ t tag.Tag }

func (e *nilItemError) Error() string {
	return "dataset: the sequence at " + e.t.String() + " cannot hold a nil item"
}
