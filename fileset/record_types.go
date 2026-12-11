package fileset

import (
	"strings"

	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The leaf record types of PS3.3 F.5 other than IMAGE. An instance that is not
// an image was indexed as one, and a reader looking for its SR documents or RT
// plans by record type found none (#215).
const (
	RecordRTDose         = "RT DOSE"
	RecordRTStructureSet = "RT STRUCTURE SET"
	RecordRTPlan         = "RT PLAN"
	RecordRTTreatRecord  = "RT TREAT RECORD"
	RecordPresentation   = "PRESENTATION"
	RecordWaveform       = "WAVEFORM"
	RecordSRDocument     = "SR DOCUMENT"
	RecordKeyObjectDoc   = "KEY OBJECT DOC"
	RecordSpectroscopy   = "SPECTROSCOPY"
	RecordRawData        = "RAW DATA"
	RecordRegistration   = "REGISTRATION"
	RecordFiducial       = "FIDUCIAL"
	RecordEncapDoc       = "ENCAP DOC"
	RecordValueMap       = "VALUE MAP"
	RecordStereometric   = "STEREOMETRIC"
	RecordPlan           = "PLAN"
	RecordMeasurement    = "MEASUREMENT"
	RecordSurface        = "SURFACE"
	RecordSurfaceScan    = "SURFACE SCAN"
	RecordTract          = "TRACT"
	RecordAssessment     = "ASSESSMENT"
	RecordRadiotherapy   = "RADIOTHERAPY"
	RecordAnnotation     = "ANNOTATION"
	RecordWFPresentation = "WF PRESENTATION"
)

// The record types PS3.3 Table F.4-1 places in the root directory entity,
// with no PATIENT above them: their IODs have no Patient IE.
const (
	RecordHangingProtocol = "HANGING PROTOCOL"
	RecordPalette         = "PALETTE"
	RecordImplant         = "IMPLANT"
	RecordImplantAssy     = "IMPLANT ASSY"
	RecordImplantGroup    = "IMPLANT GROUP"
	RecordInventory       = "INVENTORY"
)

// RecordPrivate is the record type of PS3.3 F.6.1 for an instance of a SOP
// Class with no record type of its own: a private class, or a standard one
// Table F.4-1 gives none (the procedure protocols). Its Private Record UID
// (0004,1432) is the instance's SOP Class UID, the definition the record
// follows.
const RecordPrivate = "PRIVATE"

// The record types PS3.3-2004 gave the standalone classes it retired with
// them (the Note to Table F.4-1), whose keys that edition required. An
// instance of one is indexed as the standard last described it.
const (
	recordOverlay     = "OVERLAY"
	recordModalityLUT = "MODALITY LUT"
	recordVOILUT      = "VOI LUT"
	recordCurve       = "CURVE"
	recordStoredPrint = "STORED PRINT"
)

// rootRecordTypes are the types whose records sit in the root directory
// entity (Table F.4-1, first row), PATIENT aside.
var rootRecordTypes = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range generatedRootRecordTypes {
		if t != RecordPatient {
			m[t] = true
		}
	}
	return m
}()

// dicomRoot is the root of the UIDs the standard defines (PS3.5 9.1); a SOP
// Class under any other root is private.
const dicomRoot = "1.2.840.10008."

// arcRecordType returns the record type most of the generated classes under
// the nearest arc above class take, so a class newer than the table, or one
// retired before the edition it was generated from, takes its kin's type: a
// waveform trial class (9.1) that of the waveforms under it, an SR trial class
// that of the SR classes beside it. A tie goes to the type first in
// alphabetical order, so the answer does not hang on map order.
func arcRecordType(class string) (string, bool) {
	for arc := class; len(arc) > len(dicomRoot); {
		counts := map[string]int{}
		for c, recordType := range generatedRecordTypes {
			if recordType != "" && strings.HasPrefix(c, arc+".") {
				counts[recordType]++
			}
		}
		best, n := "", 0
		for recordType, c := range counts {
			if c > n || c == n && recordType < best {
				best, n = recordType, c
			}
		}
		if n > 0 {
			return best, true
		}
		i := strings.LastIndexByte(arc, '.')
		if i < 0 {
			break
		}
		arc = arc[:i]
	}
	return "", false
}

// nameKinds are the words of a SOP Class name that name the kind of its
// instances, with the record type F.5 gives that kind: "Ultrasound Waveform
// Storage" is a WAVEFORM, "Eddy Current Multi-frame Image Storage" an IMAGE.
var nameKinds = map[string]string{
	"IMAGE":              RecordImage,
	"WAVEFORM":           RecordWaveform,
	"SR":                 RecordSRDocument,
	"ENCAPSULATED":       RecordEncapDoc,
	"PRESENTATION STATE": RecordPresentation,
}

// recordTypeByName returns the record type a SOP Class name names, or "" when
// it names none: the longest of the words of nameKinds it holds and, for a
// retired class, of the record types the Note to Table F.4-1 retired with
// their classes (Standalone Overlay, Standalone Curve, Stored Print). Words
// are matched whole, so "IMAGE" is not found in "IMAGERY".
func recordTypeByName(name string, retired bool) string {
	words := " " + strings.Join(strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	}), " ") + " "
	best, bestWord := "", ""
	consider := func(word, recordType string) {
		longer := len(word) > len(bestWord) || len(word) == len(bestWord) && word < bestWord
		if longer && strings.Contains(words, " "+word+" ") {
			best, bestWord = recordType, word
		}
	}
	for word, recordType := range nameKinds {
		consider(word, recordType)
	}
	if retired {
		for _, recordType := range generatedRetiredRecordTypes {
			consider(recordType, recordType)
		}
	}
	return best
}

// leafRecordType returns the record type an instance of sopClass is indexed
// under. The types come from the standard, by scripts/gen/directory-records.py:
// a class of PS3.4 takes the type whose PS3.3 F.5 definition references its
// IOD, and PRIVATE (F.6.1) when none does (the procedure protocols). A class
// that is not in that table is PRIVATE outside the DICOM root; one the UID
// registry names takes the type its name names (recordTypeByName): the DICOS
// and DICONDE classes, whose IODs are defined outside PS3.3, and the retired
// classes; any other takes the type of its kin under the nearest arc above it.
func leafRecordType(sopClass string) string {
	if recordType, ok := generatedRecordTypes[sopClass]; ok {
		if recordType == "" {
			return RecordPrivate
		}
		return recordType
	}
	if !strings.HasPrefix(sopClass, dicomRoot) {
		return RecordPrivate
	}
	if info := uid.GetUIDInfo(sopClass); info != nil {
		if recordType := recordTypeByName(info.Name, info.IsRetired); recordType != "" {
			return recordType
		}
	}
	if recordType, ok := arcRecordType(sopClass); ok {
		return recordType
	}
	return RecordPrivate
}

// tagPrivateRecordUID is Private Record UID (0004,1432), Type 1C in a
// PRIVATE record (PS3.3 Table F.3-3).
var tagPrivateRecordUID = tag.New(0x0004, 0x1432)

var tagSpecificCharacterSet = tag.New(0x0008, 0x0005)

// ValidFileID reports whether components form a File ID PS3.10 8.5 allows:
// one to eight components of one to eight characters from A-Z, 0-9 and
// underscore. A caller that is to refuse a set of files can check each one
// and name them all, where WriteDICOMDIR stops at the first.
func ValidFileID(components []string) bool {
	return conformantFileID(components)
}

// conformantFileID reports whether components form a File ID PS3.10 8.5
// allows.
func conformantFileID(components []string) bool {
	if len(components) == 0 || len(components) > 8 {
		return false
	}
	for _, c := range components {
		if c == "" || len(c) > 8 {
			return false
		}
		for _, r := range c {
			if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
				return false
			}
		}
	}
	return true
}
