package rtstruct

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestTagsAreTheDictionarys: every attribute the package reads or writes has
// the keyword and VR the generated dictionary gives its tag. A tag typed from
// memory that names another attribute writes a file every reader accepts and
// reads wrongly.
func TestTagsAreTheDictionarys(t *testing.T) {
	for _, c := range []struct {
		t       tag.Tag
		keyword string
		vr      string
	}{
		{tagLabel, "StructureSetLabel", "SH"},
		{tagName, "StructureSetName", "LO"},
		{tagDescription, "StructureSetDescription", "ST"},
		{tagDate, "StructureSetDate", "DA"},
		{tagTime, "StructureSetTime", "TM"},
		{tagRefFoRSeq, "ReferencedFrameOfReferenceSequence", "SQ"},
		{tagRefStudySeq, "RTReferencedStudySequence", "SQ"},
		{tagRefSeriesSeq, "RTReferencedSeriesSequence", "SQ"},
		{tagContourImageSeq, "ContourImageSequence", "SQ"},
		{tagROISeq, "StructureSetROISequence", "SQ"},
		{tagROINumber, "ROINumber", "IS"},
		{tagROIFoRUID, "ReferencedFrameOfReferenceUID", "UI"},
		{tagROIName, "ROIName", "LO"},
		{tagROIDescription, "ROIDescription", "ST"},
		{tagROIDisplayColor, "ROIDisplayColor", "IS"},
		{tagROIAlgorithm, "ROIGenerationAlgorithm", "CS"},
		{tagROIAlgoDesc, "ROIGenerationDescription", "LO"},
		{tagROIContourSeq, "ROIContourSequence", "SQ"},
		{tagContourSeq, "ContourSequence", "SQ"},
		{tagGeometricType, "ContourGeometricType", "CS"},
		{tagNumberOfPoints, "NumberOfContourPoints", "IS"},
		{tagContourNumber, "ContourNumber", "IS"},
		{tagContourData, "ContourData", "DS"},
		{tagObservationSeq, "RTROIObservationsSequence", "SQ"},
		{tagObservationNum, "ObservationNumber", "IS"},
		{tagRefROINumber, "ReferencedROINumber", "IS"},
		{tagObservationLbl, "ROIObservationLabel", "SH"},
		{tagInterpretedType, "RTROIInterpretedType", "CS"},
		{tagInterpreter, "ROIInterpreter", "PN"},
		{tagApprovalStatus, "ApprovalStatus", "CS"},
	} {
		if got := c.t.GetKeyword(); got != c.keyword {
			t.Errorf("%s is %q in the dictionary, not %q", c.t, got, c.keyword)
		}
		info := c.t.GetInfo()
		if info == nil || !strings.EqualFold(info.VR, c.vr) {
			t.Errorf("%s (%s): VR %v, want %s", c.t, c.keyword, info, c.vr)
		}
	}
}

// TestTracedRingsFillBackToTheMask: random masks (diagonal contacts, holes
// touching the edge, nested islands) trace into rings that fill back to the
// mask, with holes cut to the region around them or kept as loops.
func TestTracedRingsFillBackToTheMask(t *testing.T) {
	rows, cols := 17, 23
	seed := uint32(1)
	next := func() uint32 { seed = seed*1664525 + 1013904223; return seed >> 8 }
	for trial := 0; trial < 400; trial++ {
		mask := make([]byte, rows*cols)
		density := 30 + next()%50
		for i := range mask {
			if next()%100 < density {
				mask[i] = 1
			}
		}
		for _, keyholes := range []bool{true, false} {
			loops := traceLoops(mask, rows, cols)
			var rings [][]lattice
			if keyholes {
				var err error
				rings, err = keyhole(loops, mask, rows, cols)
				if err != nil {
					t.Fatalf("trial %d: %v", trial, err)
				}
			} else {
				for _, l := range loops {
					rings = append(rings, l.pts)
				}
			}
			got := make([]byte, rows*cols)
			for _, r := range rings {
				r = dropCollinear(r)
				xs, ys := make([]float64, len(r)), make([]float64, len(r))
				for i, p := range r {
					xs[i], ys[i] = float64(p[0])-0.5, float64(p[1])-0.5
				}
				one := make([]byte, rows*cols)
				fillPolygon(one, rows, cols, xs, ys)
				for i := range got {
					got[i] ^= one[i]
				}
			}
			for i := range mask {
				if mask[i] != got[i] {
					t.Fatalf("trial %d (keyhole %v): pixel %d is %d in the mask and %d filled back", trial, keyholes, i, mask[i], got[i])
				}
			}
		}
	}
}
