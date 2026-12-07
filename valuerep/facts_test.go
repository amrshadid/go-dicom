package valuerep_test

import (
	"testing"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/valuerep"
)

// TestVRMetadataMapAgreesWithInternalVR holds the exported table to the facts
// of internal/vr, which are the one place widths and categories live.
func TestVRMetadataMapAgreesWithInternalVR(t *testing.T) {
	for code, m := range valuerep.VRMetadataMap {
		if !vrfacts.IsValid(code) {
			t.Errorf("%s is in VRMetadataMap and is not a standard VR", code)
		}
		if m.Code != code {
			t.Errorf("%s is keyed under %s", m.Code, code)
		}
		if m.IsString != vrfacts.IsText(code) {
			t.Errorf("%s: IsString %v, vr.IsText %v", code, m.IsString, vrfacts.IsText(code))
		}
		if m.IsBinary && m.IsNumeric != vrfacts.IsBinaryNumber(code) {
			t.Errorf("%s: IsNumeric %v, vr.IsBinaryNumber %v", code, m.IsNumeric, vrfacts.IsBinaryNumber(code))
		}
		if vrfacts.IsBinaryNumber(code) || code == "AT" {
			if m.MaxLength != vrfacts.ValueSize(code) || m.MaxLength == 0 {
				t.Errorf("%s: MaxLength %d, vr.ValueSize %d", code, m.MaxLength, vrfacts.ValueSize(code))
			}
		}
	}
}
