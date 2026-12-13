package validate_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// TestGBKTrailBackslashIsNotADelimiter: under GBK, 誠 is D5 5C, and its second
// byte is no delimiter (PS3.5 6.1.3), so a one-valued Institution Name and
// Patient's Name are one value to Dataset.Values and to the validator.
func TestGBKTrailBackslashIsNotADelimiter(t *testing.T) {
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0005), dataelem.CS, []byte("GBK ")),
		dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"),
		dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4.5"),
		dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte{0xD5, 0x5C, '^', 'A'}),
		dataelem.NewDataElement(tag.New(0x0008, 0x0080), dataelem.LO, []byte{0xD5, 0x5C, 'A', ' '}),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if got := ds.Values(tag.New(0x0008, 0x0080)); len(got) != 1 || got[0] != "\xd5\x5cA" {
		t.Errorf("Values(0008,0080) = %q, want one value", got)
	}
	r, err := validate.Dataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Findings {
		s := fmt.Sprintf("%+v", f)
		if (strings.Contains(s, "0010,0010") || strings.Contains(s, "0008,0080")) && strings.Contains(s, "value(s)") {
			t.Errorf("a one-valued element is counted as several: %s", s)
		}
	}
}
