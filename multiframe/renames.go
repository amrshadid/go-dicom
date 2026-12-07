package multiframe

import (
	"github.com/amrshadid/go-dicom/tag"
)

// Where an attribute goes is taken from the IOD tables in package validate: an
// attribute of a Classic image that a macro's table holds under the same tag
// goes into that macro. This file is the other half: the attributes whose tag
// differs between the Classic image and the macro that carries its value, and
// the values the enhanced form requires that a Classic image has no attribute
// for. Each row names the table and section of PS3.3 it is taken from.

// rename is a Classic attribute and the attribute of a Functional Group Macro
// that carries the same value for one frame.
type rename struct {
	classic  tag.Tag
	macro    string // the macro's name in the IOD's Functional Group Macros table
	enhanced tag.Tag
	cite     string
}

// renames is read in both directions. A Classic attribute that is the same for
// every frame is an attribute of the Enhanced image's own modules (the Enhanced
// CT, MR and PET Image Modules hold Acquisition Number, Acquisition DateTime
// and Image Comments under the Classic tags) and goes to the top level; one
// that differs between frames is the frame's value of the macro attribute.
var renames = []rename{
	{tag.New(0x0020, 0x0012), "Frame Content", tag.New(0x0020, 0x9156),
		"Acquisition Number (0020,0012) of Table C.8-114 and C.8-102, Frame Acquisition Number (0020,9156) of Table C.7.6.16-3 (PS3.3 C.7.6.16.2.2)"},
	{tag.New(0x0008, 0x002A), "Frame Content", tag.New(0x0018, 0x9074),
		"Acquisition DateTime (0008,002A) of Table C.8-114 and C.8-102, Frame Acquisition DateTime (0018,9074) of Table C.7.6.16-3 (PS3.3 C.7.6.16.2.2)"},
	{tag.New(0x0020, 0x4000), "Frame Content", tag.New(0x0020, 0x9158),
		"Image Comments (0020,4000) of Table C.8-114 and C.8-102, Frame Comments (0020,9158) of Table C.7.6.16-3 (PS3.3 C.7.6.16.2.2)"},
}

// Values PS3.3 defines for a Legacy Converted Enhanced image whose Classic
// source has no attribute to carry them.
const (
	// presentationLUTShape is the one Enumerated Value of Presentation LUT
	// Shape (2050,0020), a Type 1 attribute of the Enhanced CT, MR and PET
	// Image Modules (PS3.3 C.8.15.2, C.8.13.2): a Classic CT, MR or PET image
	// has no Presentation LUT, and the stored values are P-Values as they are.
	presentationLUTShape = "IDENTITY"

	// pixelPresentationMonochrome is Pixel Presentation (0008,9205) of an image
	// with no Supplemental Palette Color LUT: "Image is intended to be
	// displayed in grayscale only" (PS3.3 C.8.16.2.1.1). A Classic CT, MR or PET
	// image is a MONOCHROME2 image with no such LUT.
	pixelPresentationMonochrome = "MONOCHROME"

	// volumetricVolume is Volumetric Properties (0008,9206) VOLUME, "Image
	// contains pixels that represent the volume specified for the image"
	// (PS3.3 C.8.16.2.1.2), the value of a slice of a volume. A projection
	// (the Classic Image Type value 3 LOCALIZER or PROJECTION IMAGE) is
	// SAMPLED, whose definition names the projection.
	volumetricVolume  = "VOLUME"
	volumetricSampled = "SAMPLED"

	// volumeCalculationNone is Volume Based Calculation Technique (0008,9207)
	// NONE, "Pixels not derived geometrically", which PS3.3 C.8.16.2.1.3
	// requires of an image whose Value 1 of Image Type is ORIGINAL. For a
	// DERIVED image the Classic image does not say how it was derived, and
	// the same section allows MIXED "if creating a Legacy Converted Enhanced
	// image and insufficient information is present to specify a more
	// specific value".
	volumeCalculationNone  = "NONE"
	volumeCalculationMixed = "MIXED"

	// frameTypePrimary is Value 2 of Frame Type (0008,9007) and Image Type, the
	// only Enumerated Value PS3.3 C.8.16.1.2 allows ("PRIMARY"); a Classic
	// SECONDARY has no enhanced equivalent and is kept in the Unassigned
	// Converted Attributes with the rest of the Classic Image Type.
	frameTypePrimary = "PRIMARY"

	// frameTypeDerivedContrastNone is Value 4 of an ORIGINAL image: C.8.16.1.1
	// defines ORIGINAL as having Image Type Value 4 NONE.
	frameTypeDerivedContrastNone = "NONE"

	// frameTypeFlavorDefault is Value 3 of Frame Type for a Classic image whose
	// Image Type has no third value. Value 3 shall not be zero length
	// (PS3.3 C.8.16.1.3); "VOLUME" is the volumetric properties' own term.
	frameTypeFlavorDefault = "VOLUME"

	// laterality values: Frame Laterality (0020,9072) of the Frame Anatomy
	// Macro is Type 1 (Table C.7.6.16-9) with the Enumerated Values R, L, U
	// (unpaired) and B (PS3.3 C.7.6.16.2.8). A Classic image with no Laterality
	// (0020,0060) is U; Laterality R and L are the same values.
	lateralityUnpaired = "U"

	// rescaleTypeUnspecified is Rescale Type (0028,1054) "US", the Enumerated
	// Value PS3.3 C.7.6.16.2.9 gives an MR or PET image ("Unspecified if
	// Modality equals MR or PT"), for an image whose Classic source gives none;
	// a CT image is in Hounsfield Units, "HU" (C.8.15.3.10), except a
	// localizer, whose values are not.
	rescaleTypeUnspecified = "US"
	rescaleTypeHU          = "HU"
)

// localizerFlavors are the Values 3 of Image Type for which the pixels are a
// projection and not a slice, so that Volumetric Properties is SAMPLED
// (PS3.3 C.8.16.2.1.2, C.8.15.2.1.1.3 LOCALIZER).
var localizerFlavors = map[string]bool{"LOCALIZER": true, "PROJECTION IMAGE": true}

// moduleNotCarried are the modules of the Legacy Converted Enhanced IODs whose
// attributes a Classic image does not hold in that form: the multi-frame
// modules, and the ones whose Type 1 attributes (the Cardiac Synchronization
// Technique, the dimension index) a Classic image cannot supply. A Classic
// attribute that only such a module holds, such as Heart Rate (0018,1088),
// goes to the Unassigned Converted Attributes with the rest, and an enhanced
// attribute that only such a module holds has no Classic form.
var moduleNotCarried = map[string]bool{
	"Multi-frame Functional Groups": true,
	"Multi-frame Dimension":         true,
	"Cardiac Synchronization":       true,
	"Respiratory Synchronization":   true,
	"Frame Extraction":              true,
	"Enhanced Contrast/Bolus":       true,
	"Enhanced Patient Orientation":  true,
	"Device":                        true,
	"Specimen":                      true,
}
