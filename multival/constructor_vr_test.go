package multival_test

import (
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/multival"
)

// TestGetConstructorForVRKeepsItsGroups pins which constructor each VR gets, now
// that the groups come from the shared VR facts: the answers are those of the
// lists the function used to hold, and UR (one value, like ST) is a string as
// it was by default.
func TestGetConstructorForVRKeepsItsGroups(t *testing.T) {
	want := map[string]func(interface{}) interface{}{
		"DS": multival.DSConstructor, "FD": multival.DSConstructor, "FL": multival.DSConstructor,
		"IS": multival.ISConstructor, "US": multival.ISConstructor, "UL": multival.ISConstructor,
		"SL": multival.ISConstructor, "SS": multival.ISConstructor,
		"CS": multival.CSConstructor, "LO": multival.LOConstructor, "SH": multival.SHConstructor,
		"ST": multival.STConstructor, "LT": multival.STConstructor, "UT": multival.STConstructor,
		"PN": multival.STConstructor,
	}
	probes := []interface{}{"12", "12.5", "ab", " x ", 7, 7.9, int64(3), nil}
	for _, vr := range []string{"AE", "AS", "AT", "CS", "DA", "DS", "DT", "FD", "FL", "IS", "LO", "LT", "OB", "OD",
		"OF", "OL", "OV", "OW", "PN", "SH", "SL", "SQ", "SS", "ST", "SV", "TM", "UC", "UI", "UL", "UN", "UR", "US", "UT", "UV"} {
		reference, ok := want[vr]
		if !ok {
			reference = multival.StringConstructor
		}
		got := multival.GetConstructorForVR(vr)
		for _, p := range probes {
			if g, w := got(p), reference(p); !reflect.DeepEqual(g, w) {
				t.Errorf("%s: constructor(%#v) = %#v, want %#v", vr, p, g, w)
			}
		}
	}
}
