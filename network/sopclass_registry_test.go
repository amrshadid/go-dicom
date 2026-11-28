package network

import (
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
