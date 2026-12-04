package network

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// TestEveryStorageSOPClassIsInTheUIDRegistry: the registry holds PS3.6
// Annex A, so each SOP class this package offers as storage is in it, as a
// SOP class, and the classes a caller is likely to look up are found.
func TestEveryStorageSOPClassIsInTheUIDRegistry(t *testing.T) {
	for _, sop := range AllStorageSOPClassUIDs() {
		info := uid.GetUIDInfo(sop)
		if info == nil {
			t.Errorf("%s is a storage SOP class here and is not in the UID registry", sop)
			continue
		}
		if info.Type != "SOPClass" || info.Name == "" || info.Keyword == "" {
			t.Errorf("%s: %+v", sop, info)
		}
	}
	for sop, name := range map[string]string{
		"1.2.840.10008.5.1.4.1.1.7":     "Secondary Capture Image Storage",
		"1.2.840.10008.5.1.4.1.1.481.2": "RT Dose Storage",
		"1.2.840.10008.5.1.4.1.1.481.5": "RT Plan Storage",
		"1.2.840.10008.5.1.4.1.1.66.4":  "Segmentation Storage",
	} {
		if info := uid.GetUIDInfo(sop); info == nil || info.Name != name {
			t.Errorf("%s: %+v, want %q", sop, info, name)
		}
	}
	if n := len(uid.AllUIDs()); n < 400 {
		t.Errorf("the registry holds %d UIDs, not the standard's table", n)
	}
}

// TestEveryCurrentStorageClassIsListed: every storage SOP class the UID
// registry holds as current (PS3.6 Annex A) is in AllStorageSOPClassUIDs,
// once. The list was written by hand and had fallen 25 classes behind, among
// them CT For Processing and Ultrasound Waveform, which an SCU then could not
// propose and a default SCP refused.
func TestEveryCurrentStorageClassIsListed(t *testing.T) {
	listed := map[string]int{}
	for _, class := range AllStorageSOPClassUIDs() {
		listed[class]++
	}
	for class, n := range listed {
		if n > 1 {
			t.Errorf("%s is listed %d times", class, n)
		}
	}
	current := 0
	for _, u := range uid.AllUIDs() {
		info := u.Info()
		if info == nil || info.Type != "SOPClass" || info.IsRetired || !isStorageClassName(info.Name) {
			continue
		}
		current++
		if listed[info.UID] == 0 {
			t.Errorf("%s %s is a current storage class and is not listed", info.UID, info.Name)
		}
	}
	if current < 190 {
		t.Errorf("only %d current storage classes found in the registry", current)
	}
}

// isStorageClassName reports whether a SOP class's PS3.6 name is that of a
// storage class: "... Storage", or "... Storage - For Presentation" or
// "- For Processing". Media Storage Directory Storage is the DICOMDIR's class,
// not one sent by C-STORE.
func isStorageClassName(name string) bool {
	if name == "Media Storage Directory Storage" {
		return false
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, " - For Presentation"), " - For Processing")
	return strings.HasSuffix(name, " Storage")
}

// TestADefaultSCPAcceptsEveryStorageClass: with no AbstractSyntaxes, an SCP
// accepts each storage class, PET and a structured report as much as CT. It
// accepted six image classes before.
func TestADefaultSCPAcceptsEveryStorageClass(t *testing.T) {
	supported := defaultSupportedAbstractSyntaxes()
	for _, class := range AllStorageSOPClassUIDs() {
		if !supported[class] {
			t.Errorf("a default SCP refuses %s", class)
		}
	}
}

// TestAllStoragePresentationContextsFitsOneAssociation: at most 128 contexts,
// each with its own odd ID, as PS3.8 allows. Past 128 the IDs wrapped.
func TestAllStoragePresentationContextsFitsOneAssociation(t *testing.T) {
	contexts := AllStoragePresentationContexts()
	if len(contexts) == 0 || len(contexts) > 128 {
		t.Fatalf("%d contexts", len(contexts))
	}
	seen := map[byte]bool{}
	for _, pc := range contexts {
		if pc.ID%2 == 0 || seen[pc.ID] {
			t.Errorf("context ID %d is even or repeated", pc.ID)
		}
		seen[pc.ID] = true
	}
}
