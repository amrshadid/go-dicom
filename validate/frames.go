package validate

import (
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagReferencedSOPClass    = tag.New(0x0008, 0x1150)
	tagReferencedFrameNumber = tag.New(0x0008, 0x1160)
	tagReferencedSeriesSeq   = tag.New(0x0008, 0x1115)
	tagReferencedInstanceSeq = tag.New(0x0008, 0x114A)
)

// multiFrameTables are the modules that make an IOD's instances multi-frame
// images: the Multi-frame module (C.7.6.6) and the Multi-frame Functional
// Groups module of the enhanced IODs (C.7.6.16).
var multiFrameTables = map[string]bool{"C.7-14": true, "C.7.6.16-1": true}

// canBeMultiFrame reports whether an instance of a SOP class can be a
// multi-frame image, by the modules of its IOD (PS3.3 Annex A), and
// whether the class is one validate knows the IOD of. An IOD that has
// either module at all, Mandatory, Conditional or User Option, can.
func canBeMultiFrame(sopClassUID string) (can, known bool) {
	iod, ok := IODForSOPClass(sopClassUID)
	if !ok {
		return false, false
	}
	for _, m := range iod.Modules {
		if multiFrameTables[m.Table] {
			return true, true
		}
	}
	return false, true
}

// referencedFrames checks each Referenced Frame Number (0008,1160) of the
// data set, at any depth, against the SOP class of the instance it
// references, Referenced SOP Class UID (0008,1150) of the same item. It is
// Type 1C, "Required if the Referenced SOP Instance is a Multi-frame
// Image" (PS3.3 Table 10-3 and the tables that repeat it), so it is not
// there for an instance of a class whose IOD has no frames (PS3.5 7.4.2).
// A class whose IOD validate does not know is not judged.
func (c *checker) referencedFrames(top *dataset.Dataset) {
	walk(top, "", nil, func(item *dataset.Dataset, t tag.Tag, _ *dataelem.DataElement, where string, _ []*dataset.Dataset) {
		if t != tagReferencedFrameNumber {
			return
		}
		class := strings.TrimRight(text(item, tagReferencedSOPClass), "\x00 ")
		if class == "" {
			return
		}
		if can, known := canBeMultiFrame(class); known && !can {
			iod, _ := IODForSOPClass(class)
			c.add(Finding{Severity: Error, Tag: t.String(), Path: where, Name: tagName(t), Module: "Consistency",
				Reference: "PS3.3 Table 10-3, PS3.5 7.4.2", Rule: RuleConsistency,
				Message: fmt.Sprintf("a frame of an instance of %s, whose IOD, %s (PS3.3 %s), is not multi-frame; "+
					"Referenced Frame Number is Type 1C, present only for a Multi-frame Image", class, iod.Name, iod.Section)})
		}
	})
}

// commonInstanceReferenceTable is the module table of Common Instance
// Reference (PS3.3 C.12.2).
const commonInstanceReferenceTable = "C.12-8"

// referencedSeries checks Referenced Series Sequence (0008,1115) of the
// top level of the data set. It is Type 1C in Common Instance Reference,
// "Required if this Instance references Instances in this Study" (PS3.3
// C.12.2), and a Type 1C attribute is not present when its condition does
// not hold (PS3.5 7.4.2): a Referenced Series Sequence none of whose items
// holds a Referenced Instance Sequence with an item of a Referenced SOP
// Instance UID references no instance, so it has no place there. The Type 1
// rows of the module report each item that lacks the instance sequence or
// the UID; this reports the sequence as a whole.
//
// It is judged only for an IOD that has the module (PS3.3 Annex A), where
// the attribute means this; in the other modules that name a Referenced
// Series Sequence it has meanings of their own.
func (c *checker) referencedSeries(ds *dataset.Dataset) {
	elem, ok := ds.Get(tagReferencedSeriesSeq)
	if !ok {
		return
	}
	iod, known := IODForSOPClass(strings.TrimRight(text(ds, tagSOPClassUID), "\x00 "))
	if !known {
		return
	}
	has := false
	for _, m := range iod.Modules {
		has = has || m.Table == commonInstanceReferenceTable
	}
	seq, isSeq := elem.GetValue().(*sequence.Sequence)
	if !has || !isSeq {
		return
	}
	for _, s := range seq.Items() {
		series, _ := s.(*dataset.Dataset)
		if series == nil {
			continue
		}
		instances, ok := series.Get(tagReferencedInstanceSeq)
		if !ok {
			continue
		}
		list, _ := instances.GetValue().(*sequence.Sequence)
		if list == nil {
			continue
		}
		for _, i := range list.Items() {
			if inst, _ := i.(*dataset.Dataset); inst != nil && strings.TrimRight(text(inst, tagReferencedSOPInstance), "\x00 ") != "" {
				return
			}
		}
	}
	c.add(consistent(tagReferencedSeriesSeq, "PS3.3 C.12.2, PS3.5 7.4.2",
		"present, and no item of it references an instance: none holds a Referenced Instance Sequence "+
			"(0008,114A) with an item that has a Referenced SOP Instance UID (0008,1155)"))
}
