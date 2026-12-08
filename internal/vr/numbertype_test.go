package vr

import "testing"

// TestNumberTypeFacts: which VRs hold numbers of a type of their own, and which
// of those are signed or floating point (PS3.5 Table 6.2-1).
func TestNumberTypeFacts(t *testing.T) {
	for vr, want := range map[string]struct{ typed, signed, float bool }{
		"SS": {true, true, false}, "SL": {true, true, false}, "SV": {true, true, false},
		"US": {true, false, false}, "UL": {true, false, false}, "UV": {true, false, false},
		"FL": {true, false, true}, "FD": {true, false, true},
		"OF": {true, false, true}, "OD": {true, false, true},
		"OL": {true, false, false}, "OV": {true, false, false},
		"OW": {false, false, false}, "OB": {false, false, false}, "UN": {false, false, false},
		"DS": {false, false, false}, "IS": {false, false, false}, "AT": {false, false, false},
	} {
		if HasNumberType(vr) != want.typed || IsSigned(vr) != want.signed || IsFloatingValue(vr) != want.float {
			t.Errorf("%s: typed %v signed %v float %v, want %+v", vr, HasNumberType(vr), IsSigned(vr), IsFloatingValue(vr), want)
		}
		if want.typed && Widths[vr] == 0 {
			t.Errorf("%s has a number type and no width", vr)
		}
	}
}
