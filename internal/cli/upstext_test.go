package cli

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
)

// upsText read only a value held as []byte: a Transaction UID built in memory
// as a string or a []string read as absent, so the same step printed a
// different hint depending on how its data set was made.
func TestUPSTextReadsAValueHeldAnyWay(t *testing.T) {
	const uid = "1.2.826.0.1.3680043.2.1"
	for name, held := range map[string]any{
		"bytes":    []byte(uid + "\x00"),
		"string":   uid + " ",
		"[]string": []string{uid},
	} {
		ds := dataset.NewDataset()
		if err := ds.Add(dataelem.NewDataElement(tagTransactionUID, dataelem.UI, held)); err != nil {
			t.Fatal(err)
		}
		if got := upsText(ds, tagTransactionUID); got != uid {
			t.Errorf("%s: upsText = %q, want %q", name, got, uid)
		}
	}
}

// OV is a binary VR (PS3.5 Table 6.2-1). convertToJSON listed OB, OW, OF, OD
// and OL, so an OV value was written out as text.
func TestConvertToJSONSummarisesEveryBinaryVR(t *testing.T) {
	for _, vr := range []string{"OB", "OD", "OF", "OL", "OV", "OW", "UN"} {
		out, err := convertToJSON([]DicomElement{{Tag: "0066,0040", Name: "X", VR: vr, Value: []byte{0, 1, 2, 3, 4, 5, 6, 7}}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), `\u003c8 bytes\u003e`) {
			t.Errorf("%s: %s", vr, out)
		}
	}
}
