package dataelem_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// TestSupportsVMIsPS35: PS3.5 6.4 gives every VR a value multiplicity but
// LT, ST, UT and UR, which hold one value, and SQ, OB, OD, OF, OL, OV, OW and
// UN, whose value is one. AE, AS, AT, LO, SH and UC hold several (Retrieve AE
// Title, Other Patient IDs).
func TestSupportsVMIsPS35(t *testing.T) {
	one := map[dataelem.VR]bool{
		dataelem.LT: true, dataelem.ST: true, dataelem.UT: true, dataelem.UR: true, dataelem.SQ: true,
		dataelem.OB: true, dataelem.OD: true, dataelem.OF: true, dataelem.OL: true, dataelem.OV: true,
		dataelem.OW: true, dataelem.UN: true,
	}
	for _, vr := range []dataelem.VR{
		dataelem.AE, dataelem.AS, dataelem.AT, dataelem.CS, dataelem.DA, dataelem.DS, dataelem.DT, dataelem.FD,
		dataelem.FL, dataelem.IS, dataelem.LO, dataelem.LT, dataelem.OB, dataelem.OD, dataelem.OF, dataelem.OL,
		dataelem.OV, dataelem.OW, dataelem.PN, dataelem.SH, dataelem.SL, dataelem.SQ, dataelem.SS, dataelem.ST,
		dataelem.SV, dataelem.TM, dataelem.UC, dataelem.UI, dataelem.UL, dataelem.UN, dataelem.UR, dataelem.US,
		dataelem.UT, dataelem.UV,
	} {
		info := dataelem.GetVRInfo(vr)
		if info == nil {
			t.Fatalf("%s: no info", vr)
		}
		if info.SupportsVM == one[vr] {
			t.Errorf("%s: SupportsVM %v", vr, info.SupportsVM)
		}
	}
}
