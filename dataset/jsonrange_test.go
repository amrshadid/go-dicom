package dataset_test

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestDICOMJSONNumbersAreRangeChecked: a DICOM JSON number outside its
// VR's range, or with a fraction for an integer VR, is refused, as the XML
// reader and Add refuse it. US 70000 was stored as 4464, SS 40000 as
// -25536, UL 5e9 as 705032704 and FL 1e39 as +Inf. A whole number written
// as a float is taken.
func TestDICOMJSONNumbersAreRangeChecked(t *testing.T) {
	doc := func(vr, value string) string {
		return fmt.Sprintf(`{"00280010":{"vr":%q,"Value":[%s]}}`, vr, value)
	}
	for _, c := range []struct{ vr, value string }{
		{"US", "70000"}, {"US", "-1"}, {"US", "1.5"}, {"SS", "40000"}, {"SS", "-32769"},
		{"UL", "5000000000"}, {"SL", "3e9"}, {"FL", "1e39"},
	} {
		if err := dataset.NewDataset().FromDICOMJSONString(doc(c.vr, c.value)); err == nil {
			t.Errorf("%s %s was taken", c.vr, c.value)
		}
	}
	for _, c := range []struct {
		vr, value string
		want      []byte
	}{
		{"US", "65535", binary.LittleEndian.AppendUint16(nil, 65535)},
		{"US", "512.0", binary.LittleEndian.AppendUint16(nil, 512)},
		{"SS", "-32768", binary.LittleEndian.AppendUint16(nil, 0x8000)},
		{"UL", "4294967295", binary.LittleEndian.AppendUint32(nil, 4294967295)},
		{"SL", "-2147483648", binary.LittleEndian.AppendUint32(nil, 0x80000000)},
	} {
		ds := dataset.NewDataset()
		if err := ds.FromDICOMJSONString(doc(c.vr, c.value)); err != nil {
			t.Errorf("%s %s: %v", c.vr, c.value, err)
			continue
		}
		elem, _ := ds.Get(tag.New(0x0028, 0x0010))
		if got, _ := elem.Bytes(); string(got) != string(c.want) {
			t.Errorf("%s %s stored as % x, want % x", c.vr, c.value, got, c.want)
		}
	}
}
