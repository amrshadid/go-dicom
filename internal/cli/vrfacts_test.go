package cli

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// show's notion of bulk binary is the shared binary set (OB, OD, OF, OL, OV, OW,
// UN) less UN, which show prints when it reads as text; dcmdump's is the shared
// set plus "??", the VR it prints for one it does not know. This holds both to
// dataelem.IsBinaryVR for every standard VR, OV included.
func TestBulkVRsFollowTheSharedBinarySet(t *testing.T) {
	vrs := []string{"??", "", "XX"}
	for _, v := range dataelem.AllVRs() {
		vrs = append(vrs, string(v))
	}
	for _, v := range vrs {
		shared := dataelem.IsBinaryVR(dataelem.VR(v))
		if got, want := isBulkVR(v), shared && v != "UN"; got != want {
			t.Errorf("isBulkVR(%q) = %v, want %v", v, got, want)
		}
		if got, want := dcmdumpIsBinary(v), shared || v == "??"; got != want {
			t.Errorf("dcmdumpIsBinary(%q) = %v, want %v", v, got, want)
		}
	}
}
