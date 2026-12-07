package anonymize

import (
	"github.com/amrshadid/go-dicom/dataelem"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
)

// DummyValue returns the value the D code of PS3.15 Table E.1-1 writes for an
// attribute of the value representation: a non-zero length value of the VR
// that holds nothing of the original (PS3.15 Table E.1-1a, "replace with a
// non-zero length value that may be a dummy value and consistent with the
// VR"). The value is padded to an even length as the VR requires (PS3.5
// 7.1.1), and its length is within what the VR allows (PS3.5 Table 6.2-1).
//
//	AE  DEIDENTIFIED          AS  000D
//	CS  UNKNOWN               DA  19000101
//	DS  0                     DT  19000101000000
//	IS  0                     LO, SH, LT, ST, UT, UC  ANONYMIZED
//	PN  ANONYMOUS             TM  000000
//	UR  urn:x:deidentified    OB, UN  two zero bytes
//	US, SS, UL, SL, UV, SV, FL, FD  one value zero, in binary
//	OW, OL, OF, OD, OV  one zero of their unit (2, 4, 4, 8, 8 bytes)
//
// CS is "UNKNOWN" for every attribute: of the rows of Table E.1-1 whose Basic
// Profile code is D, the only one of VR CS, Reason for the Attribute
// Modification (0400,0565), has Defined Terms in PS3.3, not Enumerated Values,
// so a term outside them is allowed. Inside a sequence D applies to, a code
// string whose every value is a term PS3.3 lists for it there is kept instead
// (see the package documentation, Dummy values in sequences).
//
// A number has a dummy because D is a non-zero length value; an empty one is
// Z. No row of the 2026d table whose Basic Profile code is D holds a number:
// the numbers that take it are those inside a sequence D applies to.
//
// A UI has no value that is the same for every file: the D of a UID is a new
// UID that the original maps to, which an [Anonymizer] keeps in the one map
// it uses for the U code. A sequence has no value of its own: its D keeps
// its items and gives every attribute in them its own D. An AT has no dummy:
// the one tag that would do for every file, (0000,0000), is Command Group
// Length, which no data set holds (PS3.7 E.1), and a pointer to it, such as
// a Frame Increment Pointer, would point at nothing. An attribute tag names
// a data element, never a person, so an [Anonymizer] keeps it ("may be a
// dummy value"). For these DummyValue returns nil.
func DummyValue(vr dataelem.VR) []byte {
	var value string
	switch vr {
	case dataelem.AE:
		value = "DEIDENTIFIED"
	case dataelem.AS:
		value = "000D"
	case dataelem.CS:
		value = "UNKNOWN"
	case dataelem.DA:
		value = "19000101"
	case dataelem.DS, dataelem.IS:
		value = "0"
	case dataelem.DT:
		value = "19000101000000"
	case dataelem.LO, dataelem.SH, dataelem.LT, dataelem.ST, dataelem.UT, dataelem.UC:
		value = "ANONYMIZED"
	case dataelem.PN:
		value = "ANONYMOUS"
	case dataelem.TM:
		value = "000000"
	case dataelem.UR:
		value = "urn:x:deidentified"
	case dataelem.OB, dataelem.UN:
		return []byte{0, 0}
	case dataelem.AT:
		return nil
	default:
		// The numbers, and OW, OL, OF, OD and OV: one zero of the width
		// internal/vr gives each.
		if width, ok := vrfacts.Widths[string(vr)]; ok {
			return make([]byte, width)
		}
		return nil
	}
	return dataelem.PadToEven(vr, []byte(value))
}
