package valuerep

import (
	"testing"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
)

// TestIsValidVRAgreesWithTheVRFacts proves that IsValidVR answers as
// internal/vr does, the one list of the VRs PS3.5 6.2 defines, for every
// string of two letters (and digits) and for a few that are not VRs at all.
// The strings the metadata table held, and that the old IsValidVR accepted,
// are all accepted.
func TestIsValidVRAgreesWithTheVRFacts(t *testing.T) {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	for _, a := range chars {
		for _, b := range chars {
			vr := string([]rune{a, b})
			if got, want := IsValidVR(vr), vrfacts.IsValid(vr); got != want {
				t.Errorf("IsValidVR(%q) is %v, internal/vr says %v", vr, got, want)
			}
		}
	}
	for code := range VRMetadataMap {
		if !IsValidVR(code) {
			t.Errorf("IsValidVR rejects %q, which the metadata table holds", code)
		}
	}
	for _, vr := range []string{"", "ZZ", "0", "O", "OB or OW", "ob", "OBX", " U", "UN "} {
		if IsValidVR(vr) {
			t.Errorf("IsValidVR accepts %q", vr)
		}
	}
}
