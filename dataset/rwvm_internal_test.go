package dataset

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestRealWorldValueMappingTagsAreTheDictionarys: each attribute of the macro
// has the keyword and VR the generated dictionary gives its tag. The integer
// and double float First and Last Value Mapped pairs are four adjacent
// attributes of two VRs, and a swapped pair writes a file every reader
// accepts and reads wrongly.
func TestRealWorldValueMappingTagsAreTheDictionarys(t *testing.T) {
	for _, c := range []struct {
		t       tag.Tag
		keyword string
		vr      string
	}{
		{tagRWVMSequence, "RealWorldValueMappingSequence", "SQ"},
		{tagRWVMRefImageSeq, "ReferencedImageRealWorldValueMappingSequence", "SQ"},
		{tagRWVMFirst, "RealWorldValueFirstValueMapped", "US or SS"},
		{tagRWVMLast, "RealWorldValueLastValueMapped", "US or SS"},
		{tagRWVMFirstDouble, "DoubleFloatRealWorldValueFirstValueMapped", "FD"},
		{tagRWVMLastDouble, "DoubleFloatRealWorldValueLastValueMapped", "FD"},
		{tagRWVMIntercept, "RealWorldValueIntercept", "FD"},
		{tagRWVMSlope, "RealWorldValueSlope", "FD"},
		{tagRWVMLUTData, "RealWorldValueLUTData", "FD"},
		{tagRWVMLUTLabel, "LUTLabel", "SH"},
		{tagRWVMLUTExplanation, "LUTExplanation", "LO"},
		{tagRWVMUnits, "MeasurementUnitsCodeSequence", "SQ"},
		{tagRWVMQuantitySeq, "QuantityDefinitionSequence", "SQ"},
		{tagQuantityConceptName, "ConceptNameCodeSequence", "SQ"},
		{tagQuantityConceptCode, "ConceptCodeSequence", "SQ"},
		{tagQuantityValueType, "ValueType", "CS"},
		{tagFloatPixelData, "FloatPixelData", "OF"},
		{tagDoublePixelData, "DoubleFloatPixelData", "OD"},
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
