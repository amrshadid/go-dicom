package validate

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

func TestLookupAttributeType(t *testing.T) {
	const (
		ct         = "1.2.840.10008.5.1.4.1.1.2"
		enhancedCT = "1.2.840.10008.5.1.4.1.1.2.1"
		sc         = "1.2.840.10008.5.1.4.1.1.7"
	)
	for _, c := range []struct {
		name string
		sop  string
		path []tag.Tag
		want AttributeType
		ok   bool
	}{
		// PS3.3 Table C.7-1 (Patient): Patient ID is Type 2.
		{"top level", ct, []tag.Tag{0x00100020}, Type2, true},
		// Table C.12-1 (SOP Common): Instance Creation Date is Type 3.
		{"type 3", ct, []tag.Tag{0x00080012}, Type3, true},
		// Table C.7-3 (General Series): Modality is Type 1 in a CT Image;
		// the SC Equipment module's Type 3 overrides it in a secondary
		// capture (C.8.6.1).
		{"modality", ct, []tag.Tag{0x00080060}, Type1, true},
		{"modality overridden", sc, []tag.Tag{0x00080060}, Type3, true},
		// Table C.7-1: Patient ID in an item of Other Patient IDs Sequence
		// is Type 1.
		{"in an item", ct, []tag.Tag{0x00101002, 0x00100020}, Type1, true},
		// A repeating group: Overlay Rows (60xx,0010), Type 1.
		{"group 6004", ct, []tag.Tag{0x60040010}, Type1, true},
		// An Enhanced CT's Pixel Measures item, from the Functional Group
		// Macros table: Pixel Spacing is Type 1C.
		{"shared functional group", enhancedCT, []tag.Tag{0x52009229, 0x00289110, 0x00280030}, Type1C, true},
		{"per-frame functional group", enhancedCT, []tag.Tag{0x52009230, 0x00289110, 0x00280030}, Type1C, true},
		{"not in the IOD", ct, []tag.Tag{0x00091001}, 0, false},
		{"not in the item", ct, []tag.Tag{0x00101002, 0x00080012}, 0, false},
		{"unknown class", "1.2.3.4", []tag.Tag{0x00100020}, 0, false},
		{"empty path", ct, nil, 0, false},
	} {
		got, ok := LookupAttributeType(c.sop, c.path)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: Type %v, %v; want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// TestLookupAttributeTerms: the terms PS3.3 lists for an attribute at a
// place in an IOD, through the same tree LookupAttributeType reads.
func TestLookupAttributeTerms(t *testing.T) {
	const (
		ct      = "1.2.840.10008.5.1.4.1.1.2"
		basicSR = "1.2.840.10008.5.1.4.1.1.88.11"
	)
	for _, c := range []struct {
		name  string
		sop   string
		path  []tag.Tag
		has   []string
		lacks []string
		ok    bool
	}{
		// PS3.3 C.17.3 (Document Content Macro): Value Type, and Relationship
		// Type of the Document Relationship Macro, in a content item.
		{"value type", basicSR, []tag.Tag{0x0040A730, 0x0040A040}, []string{"TEXT", "CONTAINER", "CODE"}, []string{"UNKNOWN"}, true},
		{"relationship type", basicSR, []tag.Tag{0x0040A730, 0x0040A010}, []string{"CONTAINS", "HAS OBS CONTEXT"}, []string{"UNKNOWN"}, true},
		{"nested", basicSR, []tag.Tag{0x0040A730, 0x0040A730, 0x0040A040}, []string{"TEXT"}, nil, true},
		// Table C.7-1: Patient's Sex, Enumerated Values M, F, O.
		{"patient sex", ct, []tag.Tag{0x00100040}, []string{"M", "F", "O"}, []string{"X"}, true},
		// Patient ID is LO with no list.
		{"no terms", ct, []tag.Tag{0x00100020}, nil, nil, false},
		{"unknown class", "1.2.3.4", []tag.Tag{0x00100040}, nil, nil, false},
		{"empty path", ct, nil, nil, nil, false},
	} {
		got, ok := LookupAttributeTerms(c.sop, c.path)
		if ok != c.ok {
			t.Errorf("%s: listed %v, want %v (%v)", c.name, ok, c.ok, got)
			continue
		}
		for _, v := range c.has {
			if !got.Contains(v) {
				t.Errorf("%s: %q not among %v", c.name, v, got)
			}
		}
		for _, v := range c.lacks {
			if got.Contains(v) {
				t.Errorf("%s: %q is among the terms", c.name, v)
			}
		}
	}
}
