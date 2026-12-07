package dicomweb

import (
	"encoding/json"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The STOW response reader's text and number helpers read through
// DataElement.Text and Bytes, so a value held as the bytes of a file, as a Go
// string or number, or as a JSON number reads the same.
func TestStowReadersReadAValueHeldAnyWay(t *testing.T) {
	tg := tag.New(0x0008, 0x1197)
	for _, tc := range []struct {
		name  string
		vr    dataelem.VR
		value interface{}
		want  uint16
	}{
		{"bytes", dataelem.US, []byte{0x2C, 0x01}, 300},
		{"uint16", dataelem.US, uint16(300), 300},
		{"int", dataelem.US, 300, 300},
		{"json number", dataelem.US, json.Number("300"), 300},
		{"string", dataelem.US, " 300 ", 300},
		{"none", dataelem.US, []byte{}, 0},
	} {
		ds := dataset.NewDataset()
		if err := ds.Add(dataelem.NewDataElement(tg, tc.vr, tc.value)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := number(ds, tg); got != tc.want {
			t.Errorf("number of %s = %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := number(dataset.NewDataset(), tg); got != 0 {
		t.Errorf("number of an absent element = %d", got)
	}

	ut := tag.New(0x0008, 0x0016)
	for name, value := range map[string]interface{}{
		"bytes":   []byte("1.2.3\x00"),
		"string":  "1.2.3 ",
		"strings": []string{"1.2.3"},
		"padded":  []byte("1.2.3 "),
	} {
		ds := dataset.NewDataset()
		if err := ds.Add(dataelem.NewDataElement(ut, dataelem.UI, value)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := text(ds, ut); got != "1.2.3" {
			t.Errorf("text of %s = %q, want 1.2.3", name, got)
		}
	}
	if got := text(dataset.NewDataset(), ut); got != "" {
		t.Errorf("text of an absent element = %q", got)
	}
}
