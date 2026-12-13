package dataset_test

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// OV (PS3.5 Table 6.2-1) holds bytes like OB and OW. ToJSON wrote its bytes
// as text, trimmed of NUL and space, and FromJSON did not decode its base64.
// UN is the same: PS3.18 F.2.7 carries it as InlineBinary.
func TestJSONCarriesOVAndUNAsBase64(t *testing.T) {
	raw := []byte{0, 0, 0, 0, 0, 0, 0, 1, 0x20, 0x20, 0, 0}
	for _, vr := range []dataelem.VR{dataelem.OV, dataelem.UN} {
		ds := dataset.NewDataset()
		at := tag.New(0x0066, 0x0040)
		if err := ds.Add(dataelem.NewDataElement(at, vr, raw)); err != nil {
			t.Fatal(err)
		}
		j := ds.ToJSON()
		got := j.Elements[at.String()].Value
		if got != base64.StdEncoding.EncodeToString(raw) {
			t.Errorf("%s written as %q, want base64 of its bytes", vr, got)
			continue
		}
		back := dataset.NewDataset()
		if err := back.FromJSON(j); err != nil {
			t.Fatal(err)
		}
		elem, ok := back.Get(at)
		if !ok {
			t.Fatalf("%s lost", vr)
		}
		if b, _ := elem.Bytes(); !bytes.Equal(b, raw) {
			t.Errorf("%s read back as % x, want % x", vr, b, raw)
		}
	}
}
