package tag_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
)

// tag cannot import internal/vr (it imports tag), so it keeps its own set of the
// standard VRs. It must be the one internal/vr holds.
func TestDictionaryVRsAreInternalVRs(t *testing.T) {
	letters := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, a := range letters {
		for _, b := range letters {
			code := string([]rune{a, b})
			if want, got := vr.IsValid(code), tag.DictionaryVRs[code]; want != got {
				t.Errorf("%s: internal/vr says %v, the tag package %v", code, want, got)
			}
		}
	}
	for code := range tag.DictionaryVRs {
		if !vr.IsValid(code) {
			t.Errorf("%q is in the tag package's set and not internal/vr's", code)
		}
	}
}
