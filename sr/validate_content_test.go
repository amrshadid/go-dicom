package sr_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/sr"
)

const (
	basicTextSR       = "1.2.840.10008.5.1.4.1.1.88.11"
	enhancedSR        = "1.2.840.10008.5.1.4.1.1.88.22"
	comprehensiveSR   = "1.2.840.10008.5.1.4.1.1.88.33"
	comprehensive3DSR = "1.2.840.10008.5.1.4.1.1.88.34"
)

func tcode(m string) *codes.Code {
	return &codes.Code{Value: "C1", SchemeDesignator: "99TEST", Meaning: m}
}

func validationTree() *sr.ContentItem {
	region3D := &sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, RelationshipType: sr.RelationshipContains, ConceptName: tcode("3D"),
		SCoord3D: &sr.SpatialCoords3D{GraphicType: "POINT", Points: [][3]float32{{1, 2, 3}}, FrameOfReferenceUID: "1.2"}}
	region := &sr.ContentItem{ValueType: sr.ValueTypeSCoord, RelationshipType: sr.RelationshipContains, ConceptName: tcode("2D"),
		SCoord: &sr.SpatialCoords{GraphicType: "POINT", Points: [][2]float32{{1, 2}}}}
	byRef := &sr.ContentItem{RelationshipType: sr.RelationshipInferredFrom, ReferencedContentItem: []int{1, 2}}
	num := &sr.ContentItem{ValueType: sr.ValueTypeNum, RelationshipType: sr.RelationshipContains, ConceptName: tcode("n"),
		Measurement: &sr.Measurement{Value: "1"}, Children: []*sr.ContentItem{byRef}}
	return &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: tcode("r"), ContinuityOfContent: "SEPARATE",
		Children: []*sr.ContentItem{region3D, region, num}}
}

func messages(issues []sr.Issue) string {
	var b strings.Builder
	for _, i := range issues {
		b.WriteString(i.String() + "\n")
	}
	return b.String()
}

// TestValidateAppliesTheRulesOfTheIOD: SCOORD3D is a value type of Comprehensive
// 3D SR and not of Enhanced SR or Comprehensive SR; a relationship by-reference
// is allowed in the comprehensive ones and forbidden in Enhanced SR and Basic
// Text SR; the same tree has the issues of the IOD it is checked against.
func TestValidateAppliesTheRulesOfTheIOD(t *testing.T) {
	tree := validationTree()
	if got := tree.Validate(comprehensive3DSR); len(got) != 0 {
		t.Errorf("a Comprehensive 3D SR: %s", messages(got))
	}
	got := messages(tree.Validate(comprehensiveSR))
	if !strings.Contains(got, "item 1.1: SCOORD3D is not a value type of Comprehensive SR Storage") || strings.Contains(got, "by-value") {
		t.Errorf("a Comprehensive SR:\n%s", got)
	}
	got = messages(tree.Validate(enhancedSR))
	if !strings.Contains(got, "1.1: SCOORD3D is not a value type") || !strings.Contains(got, "1.3.1: Enhanced SR Storage relationships are by-value only") {
		t.Errorf("an Enhanced SR:\n%s", got)
	}
	// Basic Text SR has no NUM, SCOORD or TCOORD at all.
	got = messages(tree.Validate(basicTextSR))
	if !strings.Contains(got, "1.2: SCOORD is not a value type of Basic Text SR Storage") || !strings.Contains(got, "NUM is not a value type") {
		t.Errorf("a Basic Text SR:\n%s", got)
	}
	// With no IOD only the typed values are checked.
	if got := tree.Validate(""); len(got) != 0 {
		t.Errorf("no IOD: %s", messages(got))
	}
}

// TestValidateFindsWhatBreaksTheRules: a root that is not a container, a
// relationship the table does not allow, a by-reference item that names nothing,
// and typed values that break their rules.
func TestValidateFindsWhatBreaksTheRules(t *testing.T) {
	text := func(rel string) *sr.ContentItem {
		return &sr.ContentItem{ValueType: sr.ValueTypeText, RelationshipType: rel, ConceptName: tcode("t"), Text: "x"}
	}
	// TEXT HAS OBS CONTEXT TEXT is allowed in a Comprehensive SR only from a
	// CONTAINER, TEXT, CODE or NUM source, and CONTAINS only from a CONTAINER.
	inner := text(sr.RelationshipContains)
	inner.Children = []*sr.ContentItem{text(sr.RelationshipContains)}
	dangling := &sr.ContentItem{RelationshipType: sr.RelationshipInferredFrom, ReferencedContentItem: []int{1, 9}}
	bad := &sr.ContentItem{ValueType: sr.ValueTypeSCoord, RelationshipType: sr.RelationshipContains, ConceptName: tcode("c"),
		SCoord:   &sr.SpatialCoords{GraphicType: "CIRCLE", Points: [][2]float32{{1, 2}, {3, 4}, {5, 6}}},
		Children: []*sr.ContentItem{dangling}}
	tc := &sr.ContentItem{ValueType: sr.ValueTypeTCoord, RelationshipType: sr.RelationshipContains, ConceptName: tcode("t"),
		TCoord: &sr.TemporalCoords{RangeType: "SEGMENT", SamplePositions: []uint32{1}}}
	img := &sr.ContentItem{ValueType: sr.ValueTypeImage, RelationshipType: sr.RelationshipContains, ConceptName: tcode("i"),
		Reference:        &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2"},
		ReferenceDetails: &sr.ReferenceDetails{Frames: []int{0}}}
	root := &sr.ContentItem{ValueType: sr.ValueTypeText, ConceptName: tcode("r"), Text: "x",
		Children: []*sr.ContentItem{inner, bad, tc, img}}
	got := messages(root.Validate(comprehensiveSR))
	for _, want := range []string{
		"item 1: the root item is a TEXT",
		"item 1.1.1: TEXT contains TEXT is not a relationship Comprehensive SR Storage allows",
		"item 1.2: (0070,0022) a CIRCLE has 3 point(s)",
		"item 1.2.1: the item refers to 1.9, which is no item of the document",
		"item 1.3: (0040,A130) a SEGMENT has 1 temporal point(s)",
		"item 1.4: (0008,1160) Referenced Frame Number 0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no issue %q in:\n%s", want, got)
		}
	}
}

// TestValidateTheCorpusReports: the reports DCMTK made, in the corpus of
// pydicom, break none of the Comprehensive SR constraints.
func TestValidateTheCorpusReports(t *testing.T) {
	root := readTree(t, "test-SR.dcm")
	if got := root.Validate(comprehensiveSR); len(got) != 0 {
		t.Errorf("test-SR.dcm: %s", messages(got))
	}
}
