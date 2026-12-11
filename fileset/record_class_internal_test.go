package fileset

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// TestRecordTypeBySOPClass: each record type of PS3.3 F.5 takes the SOP
// Classes of its IODs, as each F.5 section says ("This Directory Record shall
// be used to reference ..."); a retired class takes the type of its kind, and
// a class outside the DICOM root is PRIVATE (F.6).
func TestRecordTypeBySOPClass(t *testing.T) {
	for class, want := range map[string]string{
		"1.2.840.10008.5.1.4.1.1.2":         RecordImage,
		"1.2.840.10008.5.1.4.1.1.66.4":      RecordImage, // Segmentation: an image IOD
		"1.2.840.10008.5.1.4.1.1.4.2":       RecordSpectroscopy,
		"1.2.840.10008.5.1.4.1.1.9.1.1":     RecordWaveform,
		"1.2.840.10008.5.1.4.1.1.9.100.1":   RecordWFPresentation,
		"1.2.840.10008.5.1.4.1.1.11.1":      RecordPresentation,
		"1.2.840.10008.5.1.4.1.1.11.9":      RecordPresentation, // volumetric
		"1.2.840.10008.5.1.4.1.1.131":       RecordPresentation, // Basic Structured Display
		"1.2.840.10008.5.1.4.1.1.88.33":     RecordSRDocument,
		"1.2.840.10008.5.1.4.1.1.78.6":      RecordSRDocument, // Spectacle Prescription Report, A.35.9
		"1.2.840.10008.5.1.4.1.1.79.1":      RecordSRDocument, // Macular Grid, A.35.11
		"1.2.840.10008.5.1.4.1.1.88.59":     RecordKeyObjectDoc,
		"1.2.840.10008.5.1.4.1.1.104.1":     RecordEncapDoc,
		"1.2.840.10008.5.1.4.1.1.66":        RecordRawData,
		"1.2.840.10008.5.1.4.1.1.66.3":      RecordRegistration,
		"1.2.840.10008.5.1.4.1.1.66.2":      RecordFiducial,
		"1.2.840.10008.5.1.4.1.1.67":        RecordValueMap,
		"1.2.840.10008.5.1.4.1.1.77.1.5.3":  RecordStereometric,
		"1.2.840.10008.5.1.4.1.1.78.1":      RecordMeasurement,
		"1.2.840.10008.5.1.4.1.1.78.8":      RecordMeasurement, // Intraocular Lens Calculations, A.60.7
		"1.2.840.10008.5.1.4.1.1.80.1":      RecordMeasurement,
		"1.2.840.10008.5.1.4.1.1.66.5":      RecordSurface,
		"1.2.840.10008.5.1.4.1.1.68.2":      RecordSurfaceScan,
		"1.2.840.10008.5.1.4.1.1.66.6":      RecordTract,
		"1.2.840.10008.5.1.4.1.1.90.1":      RecordAssessment,
		"1.2.840.10008.5.1.4.1.1.91.1":      RecordAnnotation,
		"1.2.840.10008.5.1.4.1.1.481.2":     RecordRTDose,
		"1.2.840.10008.5.1.4.1.1.481.8":     RecordRTPlan,
		"1.2.840.10008.5.1.4.1.1.481.7":     RecordRTTreatRecord,
		"1.2.840.10008.5.1.4.1.1.481.10":    RecordRadiotherapy, // Modality RTINTENT, A.86.1.2
		"1.2.840.10008.5.1.4.1.1.481.18":    RecordRadiotherapy, // RTRAD
		"1.2.840.10008.5.1.4.1.1.481.21":    RecordPlan,         // Modality PLAN, F.5.40
		"1.2.840.10008.5.1.4.1.1.481.23":    RecordImage,        // Enhanced RT Image, RTIMAGE
		"1.2.840.10008.5.1.4.34.7":          RecordPlan,
		"1.2.840.10008.5.1.4.38.1":          RecordHangingProtocol,
		"1.2.840.10008.5.1.4.39.1":          RecordPalette,
		"1.2.840.10008.5.1.4.43.1":          RecordImplant,
		"1.2.840.10008.5.1.4.44.1":          RecordImplantAssy,
		"1.2.840.10008.5.1.4.45.1":          RecordImplantGroup,
		"1.2.840.10008.5.1.4.1.1.201.1":     RecordInventory,
		"1.2.840.10008.5.1.4.1.1.88.1":      RecordSRDocument, // Text SR - Trial, retired
		"1.2.840.10008.5.1.4.1.1.9.1":       RecordWaveform,   // Waveform - Trial, retired
		"1.2.840.10008.5.1.4.1.1.77.1":      RecordImage,      // VL Image - Trial, retired
		"1.2.840.10008.5.1.4.1.1.6":         RecordImage,      // Ultrasound, retired
		"1.2.840.10008.5.1.4.1.1.8":         recordOverlay,    // Standalone Overlay, retired
		"1.2.840.10008.5.1.4.1.1.9":         recordCurve,      // Standalone Curve, retired
		"1.2.840.10008.5.1.4.1.1.129":       recordCurve,      // Standalone PET Curve, retired
		"1.2.840.10008.5.1.4.1.1.10":        recordModalityLUT,
		"1.2.840.10008.5.1.4.1.1.11":        recordVOILUT,
		"1.2.840.10008.5.1.4.1.1.200.1":     RecordPrivate, // a protocol: no record type in F.4-1
		"1.2.840.10008.5.1.4.1.1.200.8":     RecordPrivate,
		"1.2.840.10008.5.1.4.1.1.481.22":    RecordPlan,        // RT Treatment Preparation, Modality PLAN
		"1.2.840.10008.5.1.4.34.1":          RecordPlan,        // RT Beams Delivery Instruction - Trial, retired: its kin
		"1.2.840.10008.5.1.1.27":            recordStoredPrint, // Stored Print, retired
		"1.3.6.1.4.1.9590.100.1.2.1":        RecordPrivate,
		"1.2.826.0.1.3680043.8.498.1":       RecordPrivate,
		"1.2.840.113619.4.30":               RecordPrivate, // a vendor's class
		"1.2.840.10008.5.1.4.1.1.99999.999": RecordImage,   // a class newer than the registry
	} {
		if got := leafRecordType(class); got != want {
			t.Errorf("%s (%s): %q, want %q", class, className(class), got, want)
		}
	}
}

// TestClassesOutsidePS34TakeTheTypeTheirNameNames: the DICOS and DICONDE
// classes are in the UID registry (PS3.6) but their IODs are defined outside
// PS3.3, so the generated table does not hold them. Each takes the type its
// name names; a name that names no kind falls to its kin under the storage
// arc, IMAGE. A waveform indexed as an IMAGE would be misfiled.
func TestClassesOutsidePS34TakeTheTypeTheirNameNames(t *testing.T) {
	for class, want := range map[string]string{
		// DICONDE (ASTM E2339).
		"1.2.840.10008.5.1.4.1.1.601.1": RecordImage,    // Eddy Current Image
		"1.2.840.10008.5.1.4.1.1.601.2": RecordImage,    // Eddy Current Multi-frame Image
		"1.2.840.10008.5.1.4.1.1.601.3": RecordImage,    // Thermography Image
		"1.2.840.10008.5.1.4.1.1.601.4": RecordImage,    // Thermography Multi-frame Image
		"1.2.840.10008.5.1.4.1.1.601.5": RecordWaveform, // Ultrasound Waveform
		// DICOS (NEMA IIC 1).
		"1.2.840.10008.5.1.4.1.1.501.1":   RecordImage, // DICOS CT Image
		"1.2.840.10008.5.1.4.1.1.501.2.1": RecordImage, // DICOS Digital X-Ray Image - For Presentation
		"1.2.840.10008.5.1.4.1.1.501.2.2": RecordImage, // DICOS Digital X-Ray Image - For Processing
		"1.2.840.10008.5.1.4.1.1.501.3":   RecordImage, // DICOS Threat Detection Report: names no kind, its kin
		"1.2.840.10008.5.1.4.1.1.501.4":   RecordImage, // DICOS 2D AIT: names no kind, its kin
		"1.2.840.10008.5.1.4.1.1.501.5":   RecordImage, // DICOS 3D AIT: names no kind, its kin
		"1.2.840.10008.5.1.4.1.1.501.6":   RecordImage, // DICOS Quadrupole Resonance (QR): names no kind, its kin
	} {
		if _, ok := generatedRecordTypes[class]; ok {
			t.Errorf("%s is in the generated table; this test is for classes outside it", class)
		}
		if got := leafRecordType(class); got != want {
			t.Errorf("%s (%s): %q, want %q", class, className(class), got, want)
		}
	}
	for _, c := range []struct {
		name    string
		retired bool
		want    string
	}{
		{"Ultrasound Waveform Storage", false, RecordWaveform},
		{"Eddy Current Multi-frame Image Storage", false, RecordImage},
		{"Basic Text SR Storage", false, RecordSRDocument},
		{"Encapsulated PDF Storage", false, RecordEncapDoc},
		{"Grayscale Softcopy Presentation State Storage", false, RecordPresentation},
		{"DICOS Threat Detection Report Storage", false, ""},
		{"Hyperspectral Imagery Storage", false, ""}, // words match whole: IMAGERY is not IMAGE
		{"Standalone Overlay Storage", true, recordOverlay},
		{"Standalone Overlay Storage", false, ""}, // a retired type only for a retired class
		{"Standalone PET Curve Storage", true, recordCurve},
		{"Stored Print Storage SOP Class", true, recordStoredPrint},
		{"Text SR Storage - Trial", true, RecordSRDocument},
		{"Ultrasound Image Storage", true, RecordImage},
	} {
		if got := recordTypeByName(c.name, c.retired); got != c.want {
			t.Errorf("recordTypeByName(%q, %v) = %q, want %q", c.name, c.retired, got, c.want)
		}
	}
}

// TestEveryStorageClassInTheRegistryHasAType walks the generated UID
// registry, current and retired classes alike, and holds the record types
// generated from PS3.3 F.5 and PS3.4 to it: each class of the generated table
// is in the registry, each type a class is given is one the package writes
// keys for, and every storage class of the registry, including those PS3.4
// does not list (DICOS, DICONDE, the retired), resolves to one.
func TestEveryStorageClassInTheRegistryHasAType(t *testing.T) {
	if len(generatedRecordTypes) < 170 {
		t.Errorf("only %d classes in the generated record types", len(generatedRecordTypes))
	}
	for class := range generatedRecordTypes {
		if uid.GetUIDInfo(class) == nil {
			t.Errorf("%s has a record type but is not in the registry", class)
		}
	}
	checked := 0
	for _, info := range uid.AllUIDInfos() {
		if info.Type != "SOPClass" || !strings.Contains(info.Name, "Storage") ||
			strings.Contains(info.Name, "Commitment") || info.UID == "1.2.840.10008.1.3.10" {
			continue
		}
		checked++
		got := leafRecordType(info.UID)
		if _, ok := leafRecordKeys[got]; !ok && got != RecordImage {
			t.Errorf("%s %q (retired %v) is a %q, a type with no keys", info.UID, info.Name, info.IsRetired, got)
		}
	}
	if checked < 200 {
		t.Errorf("only %d storage classes in the registry", checked)
	}
}

func className(class string) string {
	if info := uid.GetUIDInfo(class); info != nil {
		return info.Name
	}
	return "unregistered"
}
