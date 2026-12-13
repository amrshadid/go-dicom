package dataset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestDICOMJSONMemberNamesAreCaseSensitive: PS3.18 F.2 names an attribute's
// members "vr", "Value", "InlineBinary" and "BulkDataURI". Go's decoder
// matched them in any case, so {"VR":"LO","value":["x"]} was read as if
// written right, at the top level and inside a sequence item.
func TestDICOMJSONMemberNamesAreCaseSensitive(t *testing.T) {
	for _, doc := range []string{
		`{"00100020":{"VR":"LO","Value":["x"]}}`,
		`{"00100020":{"vr":"LO","value":["x"]}}`,
		`{"00100020":{"vr":"OB","inlinebinary":"AAAA"}}`,
		`{"00081140":{"vr":"SQ","Value":[{"00081150":{"vr":"UI","VALUE":["1.2"]}}]}}`,
	} {
		if err := dataset.NewDataset().FromDICOMJSONString(doc); err == nil {
			t.Errorf("taken: %s", doc)
		}
	}
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONString(`{"00100020":{"vr":"LO","Value":["x"],"other":1}}`); err != nil {
		t.Fatalf("a member of another name is passed over: %v", err)
	}
	if got := ds.GetStringByKeyword("PatientID"); got != "x" {
		t.Errorf("PatientID %q", got)
	}
}
