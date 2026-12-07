package validate

import (
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagReferencedSOPClass    = tag.New(0x0008, 0x1150)
	tagReferencedFrameNumber = tag.New(0x0008, 0x1160)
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
// there for an instance of a class whose IOD has no frames (PS3.5 7.4.4).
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
				Reference: "PS3.3 Table 10-3, PS3.5 7.4.4", Rule: RuleConsistency,
				Message: fmt.Sprintf("a frame of an instance of %s, whose IOD, %s (PS3.3 %s), is not multi-frame; "+
					"Referenced Frame Number is Type 1C, present only for a Multi-frame Image", class, iod.Name, iod.Section)})
		}
	})
}
