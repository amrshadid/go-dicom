package vr

import "testing"

// TestValueSizeIsTheOldFixedSize pins ValueSize to the table resolve.go kept
// before the widths were one fact.
func TestValueSizeIsTheOldFixedSize(t *testing.T) {
	old := map[string]int{
		"AS": 4, "AT": 4, "DA": 8, "FD": 8, "FL": 4, "SL": 4, "SS": 2, "US": 2,
		"SV": 8, "UV": 8, "UL": 4,
	}
	for vr := range all {
		if got := ValueSize(vr); got != old[vr] {
			t.Errorf("ValueSize(%s) = %d, want %d", vr, got, old[vr])
		}
	}
}

// TestBinaryNumberFacts holds the VR categories to PS3.5 Table 6.2-1.
func TestBinaryNumberFacts(t *testing.T) {
	number := map[string]bool{"US": true, "SS": true, "UL": true, "SL": true, "SV": true, "UV": true, "FL": true, "FD": true}
	single := map[string]bool{"LT": true, "ST": true, "UT": true, "UR": true}
	chars := map[string]bool{"LO": true, "LT": true, "PN": true, "SH": true, "ST": true}
	for vr := range all {
		if IsBinaryNumber(vr) != number[vr] {
			t.Errorf("IsBinaryNumber(%s) = %v", vr, !number[vr])
		}
		if IsSingleValued(vr) != single[vr] {
			t.Errorf("IsSingleValued(%s) = %v", vr, !single[vr])
		}
		if LengthInCharacters(vr) != chars[vr] {
			t.Errorf("LengthInCharacters(%s) = %v", vr, !chars[vr])
		}
		if IsBinaryNumber(vr) && ValueSize(vr) != Widths[vr] {
			t.Errorf("%s: ValueSize and Widths disagree", vr)
		}
		if IsFloatingPoint(vr) != (vr == "FL" || vr == "FD") {
			t.Errorf("IsFloatingPoint(%s)", vr)
		}
	}
}
