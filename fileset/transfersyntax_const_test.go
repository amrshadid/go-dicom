package fileset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/fileset"
	"github.com/amrshadid/go-dicom/uid"
)

// ExplicitVRLittleEndianUID is an exported untyped constant and stays one, so
// that a caller may use it in a constant expression. This holds it to the uid
// registry, which is where the UID is defined.
func TestExplicitVRLittleEndianUIDIsTheRegistrys(t *testing.T) {
	if fileset.ExplicitVRLittleEndianUID != uid.ExplicitVRLittleEndian().String() {
		t.Errorf("fileset.ExplicitVRLittleEndianUID = %q, the registry has %q",
			fileset.ExplicitVRLittleEndianUID, uid.ExplicitVRLittleEndian().String())
	}
	if info := uid.GetUIDInfo(fileset.ExplicitVRLittleEndianUID); info == nil || info.Keyword != "ExplicitVRLittleEndian" {
		t.Errorf("the registry does not know %q as Explicit VR Little Endian", fileset.ExplicitVRLittleEndianUID)
	}
}
