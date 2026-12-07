package filereader

import (
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// TestDeflatedUIDIsTheRegistrys holds the exported constant, which the
// filereader and filewriter packages re-export, to the registry.
func TestDeflatedUIDIsTheRegistrys(t *testing.T) {
	if want := uid.MustTransferSyntaxUID("DeflatedExplicitVRLittleEndian"); DeflatedExplicitVRLittleEndianUID != want {
		t.Errorf("DeflatedExplicitVRLittleEndianUID = %q, the registry has %q", DeflatedExplicitVRLittleEndianUID, want)
	}
}
