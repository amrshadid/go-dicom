package fileutil_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/fileutil"
	"github.com/amrshadid/go-dicom/uid"
)

// TestDetectFromTransferSyntaxRefusesWhatIsNotOne: the UID registry holds every
// UID of PS3.6 Annex A, and a SOP class, which it knows, is not a transfer
// syntax, with no byte order to give.
func TestDetectFromTransferSyntaxRefusesWhatIsNotOne(t *testing.T) {
	for _, notOne := range []string{
		"1.2.840.10008.5.1.4.1.1.2", // CT Image Storage
		"1.2.840.10008.5.1.4.1.1.7", // Secondary Capture Image Storage
		"1.2.840.10008.1.1",         // Verification
		"1.2.3.4.5",                 // not registered at all
	} {
		if _, err := fileutil.DetectFromTransferSyntax(uid.New(notOne)); err == nil {
			t.Errorf("%s was taken for a transfer syntax", notOne)
		}
	}
	if order, err := fileutil.DetectFromTransferSyntax(uid.New("1.2.840.10008.1.2.2")); err != nil || order == 0 {
		t.Errorf("Explicit VR Big Endian: %v, %v", order, err)
	}
	if _, err := fileutil.DetectFromTransferSyntax(uid.New("1.2.840.10008.1.2.4.50")); err != nil {
		t.Errorf("JPEG Baseline: %v", err)
	}
}
