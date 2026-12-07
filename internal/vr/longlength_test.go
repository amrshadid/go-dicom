package vr

import "testing"

// TestHasLongLengthIsTable71 holds HasLongLength to PS3.5 Table 7.1-1: the
// thirteen VRs with a reserved field and a 4-byte length, and no other
// standard VR, and not a VR that is not standard.
func TestHasLongLengthIsTable71(t *testing.T) {
	long := map[string]bool{"OB": true, "OD": true, "OF": true, "OL": true, "OV": true, "OW": true,
		"SQ": true, "SV": true, "UC": true, "UN": true, "UR": true, "UT": true, "UV": true}
	for v := range all {
		if got := HasLongLength(v); got != long[v] {
			t.Errorf("HasLongLength(%q) = %v, want %v", v, got, long[v])
		}
	}
	for _, v := range []string{"", "XX", "ob"} {
		if HasLongLength(v) {
			t.Errorf("HasLongLength(%q) = true for a VR that is not standard", v)
		}
	}
}
