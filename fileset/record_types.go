package fileset

import (
	"strings"

	"github.com/amrshadid/go-dicom/tag"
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
// them (the Note to Table F.4-1). An instance of one is indexed as the
// standard last described it, with the key that edition required.
const (
	recordOverlay     = "OVERLAY"
	recordModalityLUT = "MODALITY LUT"
	recordVOILUT      = "VOI LUT"
	recordCurve       = "CURVE"
	recordStoredPrint = "STORED PRINT"
)

// rootRecordTypes are the types whose records sit in the root directory
// entity (Table F.4-1, first row).
var rootRecordTypes = map[string]bool{
	RecordHangingProtocol: true, RecordPalette: true, RecordImplant: true,
	RecordImplantAssy: true, RecordImplantGroup: true, RecordInventory: true,
}

// dicomRoot is the root of the UIDs the standard defines (PS3.5 9.1); a SOP
// Class under any other root is private.
const dicomRoot = "1.2.840.10008."

// classRecordTypes gives each SOP Class of the UID registry whose name does
// not say it is an image the record type PS3.3 F.5 references it with, and
// the few image classes whose names do not say so. Each F.5 section names
// the IODs its record references; a retired class keeps the type of its
// kind. TestEveryStorageClassInTheRegistryHasAType holds the table to the
// generated registry, so a class a new edition adds is classified here
// before it is indexed.
var classRecordTypes = map[string]string{
	// Image IODs (F.5.4) whose names lack the word.
	"1.2.840.10008.5.1.4.1.1.6.2":      RecordImage, // Enhanced US Volume
	"1.2.840.10008.5.1.4.1.1.30":       RecordImage, // Parametric Map
	"1.2.840.10008.5.1.4.1.1.66.4":     RecordImage, // Segmentation
	"1.2.840.10008.5.1.4.1.1.66.7":     RecordImage, // Label Map Segmentation
	"1.2.840.10008.5.1.4.1.1.66.8":     RecordImage, // Height Map Segmentation
	"1.2.840.10008.5.1.4.1.1.77.1.5.8": RecordImage, // Ophthalmic OCT B-scan Volume Analysis
	"1.2.840.10008.5.1.4.1.1.81.1":     RecordImage, // Ophthalmic Thickness Map
	"1.2.840.10008.5.1.4.1.1.82.1":     RecordImage, // Corneal Topography Map
	"1.2.840.10008.5.1.4.1.1.501.4":    RecordImage, // DICOS 2D AIT
	"1.2.840.10008.5.1.4.1.1.501.5":    RecordImage, // DICOS 3D AIT
	"1.2.840.10008.5.1.4.1.1.481.23":   RecordImage, // Enhanced RT Image (Modality RTIMAGE)
	"1.2.840.10008.5.1.4.1.1.481.24":   RecordImage, // Enhanced Continuous RT Image

	"1.2.840.10008.5.1.4.1.1.4.2":      RecordSpectroscopy,
	"1.2.840.10008.5.1.4.1.1.66":       RecordRawData,
	"1.2.840.10008.5.1.4.1.1.66.1":     RecordRegistration,
	"1.2.840.10008.5.1.4.1.1.66.3":     RecordRegistration, // Deformable
	"1.2.840.10008.5.1.4.1.1.66.2":     RecordFiducial,
	"1.2.840.10008.5.1.4.1.1.66.5":     RecordSurface,
	"1.2.840.10008.5.1.4.1.1.66.6":     RecordTract,
	"1.2.840.10008.5.1.4.1.1.67":       RecordValueMap,
	"1.2.840.10008.5.1.4.1.1.68.1":     RecordSurfaceScan, // Mesh
	"1.2.840.10008.5.1.4.1.1.68.2":     RecordSurfaceScan, // Point Cloud
	"1.2.840.10008.5.1.4.1.1.77.1.5.3": RecordStereometric,
	"1.2.840.10008.5.1.4.1.1.78.1":     RecordMeasurement, // Lensometry
	"1.2.840.10008.5.1.4.1.1.78.2":     RecordMeasurement, // Autorefraction
	"1.2.840.10008.5.1.4.1.1.78.3":     RecordMeasurement, // Keratometry
	"1.2.840.10008.5.1.4.1.1.78.4":     RecordMeasurement, // Subjective Refraction
	"1.2.840.10008.5.1.4.1.1.78.5":     RecordMeasurement, // Visual Acuity
	"1.2.840.10008.5.1.4.1.1.78.7":     RecordMeasurement, // Ophthalmic Axial
	"1.2.840.10008.5.1.4.1.1.78.8":     RecordMeasurement, // Intraocular Lens Calculations (A.60.7)
	"1.2.840.10008.5.1.4.1.1.80.1":     RecordMeasurement, // Visual Field Static Perimetry
	"1.2.840.10008.5.1.4.1.1.78.6":     RecordSRDocument,  // Spectacle Prescription Report, an SR IOD (A.35.9)
	"1.2.840.10008.5.1.4.1.1.79.1":     RecordSRDocument,  // Macular Grid Thickness and Volume Report (A.35.11)
	"1.2.840.10008.5.1.4.1.1.88.59":    RecordKeyObjectDoc,
	"1.2.840.10008.5.1.4.1.1.90.1":     RecordAssessment,
	"1.2.840.10008.5.1.4.1.1.91.1":     RecordAnnotation,
	"1.2.840.10008.5.1.4.1.1.9.100.1":  RecordWFPresentation,
	"1.2.840.10008.5.1.4.1.1.9.100.2":  RecordWFPresentation, // Acquisition
	"1.2.840.10008.5.1.4.1.1.601.5":    RecordWaveform,       // Ultrasound Waveform
	"1.2.840.10008.5.1.4.1.1.131":      RecordPresentation,   // Basic Structured Display (F.5.23)
	"1.2.840.10008.5.1.4.1.1.481.2":    RecordRTDose,
	"1.2.840.10008.5.1.4.1.1.481.3":    RecordRTStructureSet,
	"1.2.840.10008.5.1.4.1.1.481.5":    RecordRTPlan,
	"1.2.840.10008.5.1.4.1.1.481.8":    RecordRTPlan, // Ion
	"1.2.840.10008.5.1.4.1.1.481.4":    RecordRTTreatRecord,
	"1.2.840.10008.5.1.4.1.1.481.6":    RecordRTTreatRecord,
	"1.2.840.10008.5.1.4.1.1.481.7":    RecordRTTreatRecord,
	"1.2.840.10008.5.1.4.1.1.481.9":    RecordRTTreatRecord,

	// The RT Second Generation IODs (F.5.46) by their Modality in A.86.1:
	// RTINTENT, RTSEGANN and RTRAD are RADIOTHERAPY, PLAN is PLAN (F.5.40).
	"1.2.840.10008.5.1.4.1.1.481.10": RecordRadiotherapy, // RT Physician Intent
	"1.2.840.10008.5.1.4.1.1.481.11": RecordRadiotherapy, // RT Segment Annotation
	"1.2.840.10008.5.1.4.1.1.481.12": RecordRadiotherapy, // RT Radiation Set
	"1.2.840.10008.5.1.4.1.1.481.13": RecordRadiotherapy, // C-Arm Photon-Electron Radiation
	"1.2.840.10008.5.1.4.1.1.481.14": RecordRadiotherapy, // Tomotherapeutic Radiation
	"1.2.840.10008.5.1.4.1.1.481.15": RecordRadiotherapy, // Robotic-Arm Radiation
	"1.2.840.10008.5.1.4.1.1.481.16": RecordRadiotherapy, // RT Radiation Record Set
	"1.2.840.10008.5.1.4.1.1.481.17": RecordRadiotherapy, // RT Radiation Salvage Record
	"1.2.840.10008.5.1.4.1.1.481.18": RecordRadiotherapy, // Tomotherapeutic Radiation Record
	"1.2.840.10008.5.1.4.1.1.481.19": RecordRadiotherapy, // C-Arm Photon-Electron Radiation Record
	"1.2.840.10008.5.1.4.1.1.481.20": RecordRadiotherapy, // Robotic Radiation Record
	"1.2.840.10008.5.1.4.1.1.481.21": RecordPlan,         // RT Radiation Set Delivery Instruction
	"1.2.840.10008.5.1.4.1.1.481.22": RecordPlan,         // RT Treatment Preparation
	"1.2.840.10008.5.1.4.1.1.481.25": RecordPlan,         // RT Patient Position Acquisition Instruction
	"1.2.840.10008.5.1.4.34.1":       RecordPlan,         // RT Beams Delivery Instruction - Trial
	"1.2.840.10008.5.1.4.34.7":       RecordPlan,         // RT Beams Delivery Instruction
	"1.2.840.10008.5.1.4.34.10":      RecordPlan,         // RT Brachy Application Setup Delivery Instruction

	"1.2.840.10008.5.1.4.38.1":      RecordHangingProtocol,
	"1.2.840.10008.5.1.4.39.1":      RecordPalette,
	"1.2.840.10008.5.1.4.43.1":      RecordImplant,
	"1.2.840.10008.5.1.4.44.1":      RecordImplantAssy,
	"1.2.840.10008.5.1.4.45.1":      RecordImplantGroup,
	"1.2.840.10008.5.1.4.1.1.201.1": RecordInventory,

	// Standard classes Table F.4-1 gives no record type of their own.
	"1.2.840.10008.5.1.4.1.1.200.1": RecordPrivate, // CT Defined Procedure Protocol
	"1.2.840.10008.5.1.4.1.1.200.2": RecordPrivate, // CT Performed Procedure Protocol
	"1.2.840.10008.5.1.4.1.1.200.3": RecordPrivate, // Protocol Approval
	"1.2.840.10008.5.1.4.1.1.200.7": RecordPrivate, // XA Defined Procedure Protocol
	"1.2.840.10008.5.1.4.1.1.200.8": RecordPrivate, // XA Performed Procedure Protocol
	"1.2.840.10008.5.1.4.1.1.501.3": RecordPrivate, // DICOS Threat Detection Report
	"1.2.840.10008.5.1.4.1.1.501.6": RecordPrivate, // DICOS Quadrupole Resonance

	// Retired standalone classes, with the record types retired with them.
	"1.2.840.10008.5.1.4.1.1.8":   recordOverlay,
	"1.2.840.10008.5.1.4.1.1.9":   recordCurve,
	"1.2.840.10008.5.1.4.1.1.129": recordCurve, // Standalone PET Curve
	"1.2.840.10008.5.1.4.1.1.10":  recordModalityLUT,
	"1.2.840.10008.5.1.4.1.1.11":  recordVOILUT,
	"1.2.840.10008.5.1.1.27":      recordStoredPrint,
}

// classFamilies are the storage arcs whose every class has one record type,
// so a class newer than the registry still finds it: waveforms under 9, the
// softcopy presentation states under 11, SR documents under 88 and
// encapsulated documents under 104 (F.5.32 expects more of those).
var classFamilies = []struct{ prefix, recordType string }{
	{"1.2.840.10008.5.1.4.1.1.9.", RecordWaveform},
	{"1.2.840.10008.5.1.4.1.1.11.", RecordPresentation},
	{"1.2.840.10008.5.1.4.1.1.88.", RecordSRDocument},
	{"1.2.840.10008.5.1.4.1.1.104.", RecordEncapDoc},
}

// leafRecordType returns the record type an instance of sopClass is indexed
// under: its class's in classRecordTypes, then its family's, PRIVATE for a
// class outside the DICOM root (PS3.3 F.6.1), and IMAGE for any other.
func leafRecordType(sopClass string) string {
	if recordType, ok := classRecordTypes[sopClass]; ok {
		return recordType
	}
	if !strings.HasPrefix(sopClass, dicomRoot) {
		return RecordPrivate
	}
	for _, f := range classFamilies {
		if strings.HasPrefix(sopClass, f.prefix) {
			return f.recordType
		}
	}
	return RecordImage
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
