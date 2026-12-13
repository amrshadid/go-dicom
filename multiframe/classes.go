// Package multiframe converts between Classic single-frame images and the
// enhanced multi-frame form of the same data: a series of CT, MR or PET images
// becomes one Legacy Converted Enhanced image (PS3.3 A.70, A.71, A.72), and an
// enhanced or legacy-converted multi-frame instance becomes one Classic image
// per frame. It also presents a stored set in either form, as the Query/Retrieve
// View of PS3.4 C.4.1.2.2.2 asks of an archive, and makes the new instance of
// some of the frames of a multi-frame image that a FRAME level Composite
// Instance Root Retrieve sends (PS3.4 Y.3.2, Y.3.3: ExtractFrames).
//
// Where an attribute goes is not decided here. The IOD module tables and the
// Functional Group Macro tables of PS3.3 are in package validate, generated
// from the standard: a Classic attribute goes to the module that holds it, or
// to the macro of the IOD's Functional Group Macros table whose attribute table
// holds it, and what is in neither goes to the Unassigned Converted Attributes
// macros (PS3.3 C.7.6.16.2.25). Only the attributes whose tag differs between
// the two forms, and the values the enhanced form requires and the Classic form
// does not carry, are written in this package, each with the section that
// defines it (renames.go).
package multiframe

import (
	"fmt"

	"github.com/amrshadid/go-dicom/uid"
)

// Kind is a modality the conversion covers.
type Kind int

const (
	// CT is the family of CT Image Storage, Enhanced CT Image Storage and
	// Legacy Converted Enhanced CT Image Storage.
	CT Kind = iota + 1
	// MR is the family of MR Image Storage, Enhanced MR Image Storage and
	// Legacy Converted Enhanced MR Image Storage.
	MR
	// PET is the family of Positron Emission Tomography Image Storage,
	// Enhanced PET Image Storage and Legacy Converted Enhanced PET Image
	// Storage.
	PET
)

// String is the modality's name.
func (k Kind) String() string {
	switch k {
	case CT:
		return "CT"
	case MR:
		return "MR"
	case PET:
		return "PET"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// family is one row of PS3.4 Table C.3.5-1: the Classic, true Enhanced and
// Legacy Converted Enhanced SOP Classes of a modality. The classes are named as
// the UID registry names them, and their UIDs come from it.
type family struct {
	kind                  Kind
	classic, enhanced, lc string // SOP Class UIDs
}

// families is PS3.4 Table C.3.5-1, "Classic, True Enhanced and Legacy Converted
// Enhanced SOP Classes".
var families = func() []family {
	row := func(k Kind, classic, enhanced, legacy string) family {
		f := family{kind: k}
		for dst, name := range map[*string]string{&f.classic: classic, &f.enhanced: enhanced, &f.lc: legacy} {
			u := uid.GetByName(name)
			if u == nil {
				panic("multiframe: the UID registry has no SOP Class named " + name)
			}
			*dst = u.String()
		}
		return f
	}
	return []family{
		row(CT, "CT Image Storage", "Enhanced CT Image Storage", "Legacy Converted Enhanced CT Image Storage"),
		row(MR, "MR Image Storage", "Enhanced MR Image Storage", "Legacy Converted Enhanced MR Image Storage"),
		row(PET, "Positron Emission Tomography Image Storage", "Enhanced PET Image Storage", "Legacy Converted Enhanced PET Image Storage"),
	}
}()

// ClassicSOPClass is the Classic image SOP Class of the modality.
func (k Kind) ClassicSOPClass() string { return k.family().classic }

// EnhancedSOPClass is the true Enhanced image SOP Class of the modality, the
// one an acquisition or post-processing device creates.
func (k Kind) EnhancedSOPClass() string { return k.family().enhanced }

// LegacyConvertedSOPClass is the Legacy Converted Enhanced image SOP Class of
// the modality, which ToEnhanced writes: a converter cannot supply what the
// true Enhanced class requires of an acquisition (PS3.4 C.3.5).
func (k Kind) LegacyConvertedSOPClass() string { return k.family().lc }

func (k Kind) family() family {
	for _, f := range families {
		if f.kind == k {
			return f
		}
	}
	return family{}
}

// ClassicKind is the modality of a Classic single-frame SOP Class, and false
// for any other class.
func ClassicKind(sopClass string) (Kind, bool) {
	for _, f := range families {
		if f.classic == sopClass {
			return f.kind, true
		}
	}
	return 0, false
}

// EnhancedKind is the modality of a true Enhanced or Legacy Converted Enhanced
// SOP Class, and false for any other class.
func EnhancedKind(sopClass string) (Kind, bool) {
	for _, f := range families {
		if f.enhanced == sopClass || f.lc == sopClass {
			return f.kind, true
		}
	}
	return 0, false
}
