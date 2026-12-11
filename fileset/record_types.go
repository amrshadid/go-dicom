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

var (
	instanceNumber          = tag.New(0x0020, 0x0013)
	contentDate             = tag.New(0x0008, 0x0023)
	contentTime             = tag.New(0x0008, 0x0033)
	contentLabel            = tag.New(0x0070, 0x0080)
	contentDescription      = tag.New(0x0070, 0x0081)
	contentCreatorName      = tag.New(0x0070, 0x0084)
	conceptNameCodeSequence = tag.New(0x0040, 0xA043)
)

// contentIdentification is the Content Identification Macro that several
// record types carry.
var contentIdentification = []tag.Tag{
	instanceNumber, contentDate, contentTime, contentLabel, contentDescription, contentCreatorName,
}

// leafRecordKeys are the keys each leaf type copies from its instance, written
// empty when the instance lacks them, as requiredRecordKeys are. They follow
// pydicom's DIRECTORY_RECORDERS.
var leafRecordKeys = map[string][]tag.Tag{
	RecordRTDose: {instanceNumber, tag.New(0x3004, 0x000A)}, // Dose Summation Type
	RecordRTStructureSet: {instanceNumber,
		tag.New(0x3006, 0x0002), tag.New(0x3006, 0x0008), tag.New(0x3006, 0x0009)}, // Structure Set Label, Date, Time
	RecordRTPlan: {instanceNumber,
		tag.New(0x300A, 0x0002), tag.New(0x300A, 0x0006), tag.New(0x300A, 0x0007)}, // RT Plan Label, Date, Time
	RecordRTTreatRecord: {instanceNumber, tag.New(0x3008, 0x0250), tag.New(0x3008, 0x0251)}, // Treatment Date, Time
	RecordPresentation: {tag.New(0x0070, 0x0082), tag.New(0x0070, 0x0083), // Presentation Creation Date, Time
		instanceNumber, contentLabel, contentDescription, contentCreatorName},
	RecordWaveform: {instanceNumber, contentDate, contentTime},
	RecordRawData:  {instanceNumber, contentDate, contentTime},
	RecordSRDocument: {instanceNumber, tag.New(0x0040, 0xA491), tag.New(0x0040, 0xA493), // Completion, Verification Flag
		contentDate, contentTime, conceptNameCodeSequence},
	RecordKeyObjectDoc: {contentDate, contentTime, instanceNumber, conceptNameCodeSequence},
	RecordEncapDoc: {contentDate, contentTime, instanceNumber, tag.New(0x0042, 0x0010), // Document Title
		conceptNameCodeSequence, tag.New(0x0042, 0x0012)}, // MIME Type of Encapsulated Document
	RecordRegistration: contentIdentification,
	RecordFiducial:     contentIdentification,
	RecordValueMap:     contentIdentification,
	RecordSurface:      contentIdentification,
	RecordTract:        contentIdentification,
	RecordMeasurement:  contentIdentification,
	RecordAnnotation:   contentIdentification,
	RecordSurfaceScan:  {contentDate, contentTime},
	// The rest follow PS3.3 2026e F.5.27 to F.5.49, Type 1 and 2 keys.
	RecordSpectroscopy: {tag.New(0x0008, 0x0008), contentDate, contentTime, instanceNumber, // Image Type
		tag.New(0x0028, 0x0008), tag.New(0x0028, 0x0010), tag.New(0x0028, 0x0011), // Number of Frames, Rows, Columns
		tag.New(0x0028, 0x9001), tag.New(0x0028, 0x9002)}, // Data Point Rows, Columns
	RecordStereometric: {},
	RecordPlan:         {},
	RecordAssessment: {instanceNumber,
		tag.New(0x0008, 0x0012), tag.New(0x0008, 0x0013)}, // Instance Creation Date, Time
	RecordRadiotherapy: {instanceNumber, contentDescription, contentCreatorName},
	RecordWFPresentation: append([]tag.Tag{tag.New(0x0070, 0x0082), tag.New(0x0070, 0x0083)}, // Presentation Creation Date, Time
		contentIdentification...),
	RecordHangingProtocol: {tag.New(0x0072, 0x0002), tag.New(0x0072, 0x0004), // Name, Description
		tag.New(0x0072, 0x0006), tag.New(0x0072, 0x0008), tag.New(0x0072, 0x000A), // Level, Creator, Creation DateTime
		tag.New(0x0072, 0x000C), tag.New(0x0072, 0x0014), tag.New(0x0072, 0x000E)}, // Definition Sequence, Number of Priors Referenced, User Identification Code Sequence
	RecordPalette: {contentLabel, contentDescription},
	RecordImplant: {tag.New(0x0008, 0x0070), tag.New(0x0022, 0x1095), tag.New(0x0022, 0x1097)}, // Manufacturer, Implant Name, Part Number
	RecordImplantAssy: {tag.New(0x0076, 0x0001), tag.New(0x0008, 0x0070), // Implant Assembly Template Name, Manufacturer
		tag.New(0x0076, 0x0020)}, // Procedure Type Code Sequence
	RecordImplantGroup: {tag.New(0x0078, 0x0001), tag.New(0x0078, 0x0020)}, // Group Name, Issuer
	RecordInventory: {contentDate, contentTime, tag.New(0x0008, 0x0401), tag.New(0x0008, 0x0403), // Inventory Purpose, Level
		tag.New(0x0008, 0x0426), tag.New(0x0008, 0x0428)}, // Inventory Completion Status, Total Number of Study Records
	RecordPrivate:     {},
	recordOverlay:     {tag.New(0x0020, 0x0022)}, // Overlay Number
	recordModalityLUT: {tag.New(0x0020, 0x0026)}, // LUT Number
	recordVOILUT:      {tag.New(0x0020, 0x0026)}, // LUT Number
	recordCurve:       {tag.New(0x0020, 0x0024)}, // Curve Number
	recordStoredPrint: {instanceNumber},
}

// conditionalRecordKeys are copied only when the instance has them: they are
// Type 1C, and an empty one would claim a condition that does not hold.
var conditionalRecordKeys = map[string][]tag.Tag{
	RecordSRDocument: {tag.New(0x0040, 0xA030)}, // Verification DateTime
	RecordPresentation: {tag.New(0x0008, 0x1115), // Referenced Series Sequence
		tag.New(0x0070, 0x0402)}, // Blending Sequence
	RecordEncapDoc:       {tag.New(0x0040, 0xE001)},                          // HL7 Instance Identifier
	RecordSpectroscopy:   {tag.New(0x0008, 0x9092)},                          // Referenced Image Evidence Sequence
	RecordRadiotherapy:   {tag.New(0x3010, 0x0033), tag.New(0x3010, 0x0034)}, // User Content Label, Long Label
	RecordWFPresentation: {tag.New(0x0008, 0x1115)},                          // Referenced Series Sequence
	RecordImplant:        {tag.New(0x0068, 0x6210)},                          // Implant Size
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
