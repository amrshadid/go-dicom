package sr_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/sr"
)

// TestValidateRenditionSelectionDocument: PS3.3 A.35.21 has a table of its own
// (TEXT, IMAGE, WAVEFORM and COMPOSITE under CONTAINS; no NUM, no relationship
// by-reference), and its SOP class is the DICOM-RTV one of PS3.6.
func TestValidateRenditionSelectionDocument(t *testing.T) {
	const rendition = "1.2.840.10008.10.4"
	text := &sr.ContentItem{ValueType: sr.ValueTypeText, RelationshipType: sr.RelationshipContains, ConceptName: tcode("t"), Text: "x"}
	ok := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: tcode("r"), ContinuityOfContent: "SEPARATE",
		Children: []*sr.ContentItem{text}}
	if got := ok.Validate(rendition); len(got) != 0 {
		t.Errorf("a valid Rendition Selection Document: %s", messages(got))
	}
	num := &sr.ContentItem{ValueType: sr.ValueTypeNum, RelationshipType: sr.RelationshipContains, ConceptName: tcode("n"),
		Measurement: &sr.Measurement{Value: "1"}}
	bad := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: tcode("r"), ContinuityOfContent: "SEPARATE",
		Children: []*sr.ContentItem{num}}
	if got := messages(bad.Validate(rendition)); !strings.Contains(got, "NUM is not a value type of Rendition Selection Document") {
		t.Errorf("a NUM item in a Rendition Selection Document:\n%s", got)
	}
}
