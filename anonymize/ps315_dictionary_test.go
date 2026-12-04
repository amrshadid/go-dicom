package anonymize_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
)

// TestEveryProfileAttributeIsInTheDictionary: each attribute Table E.1-1
// names by one tag has an entry in the tag dictionary, with a VR. The table
// grows with the standard, and an attribute the dictionary does not know is
// one a reader cannot name or type.
func TestEveryProfileAttributeIsInTheDictionary(t *testing.T) {
	checked := 0
	for entry := range anonymize.ProfileEntries() {
		if entry.Pattern != "" {
			continue
		}
		checked++
		info := entry.Tag.GetInfo()
		if info == nil || info.VR == "" || info.Name == "" {
			t.Errorf("%v %q has no complete dictionary entry: %+v", entry.Tag, entry.Name, info)
		}
	}
	if checked < 300 {
		t.Errorf("only %d attributes were checked", checked)
	}
}
