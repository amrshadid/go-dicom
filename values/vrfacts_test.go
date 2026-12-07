package values_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/values"
)

// EncodeValue takes bytes for every binary VR (PS3.5 Table 6.2-1) and a
// string for every character-string VR, as dataelem.IsBinaryVR and IsTextVR
// say. OV, the 64-bit very long binary, was in neither of the lists this
// package had and was refused as an unsupported VR.
func TestEncodeValueAnswersFromTheSharedVRSets(t *testing.T) {
	for _, v := range dataelem.AllVRs() {
		name := string(v)
		switch {
		case dataelem.IsBinaryVR(v):
			got, err := values.EncodeValue(name, []byte{1, 2, 3, 4, 5, 6, 7, 8}, true)
			if err != nil || !bytes.Equal(got, []byte{1, 2, 3, 4, 5, 6, 7, 8}) {
				t.Errorf("EncodeValue(%s, bytes) = %v, %v", name, got, err)
			}
			if _, err := values.EncodeValue(name, "text", true); err == nil {
				t.Errorf("EncodeValue(%s, string) did not fail", name)
			}
			// The bytes come back as they are.
			back, err := values.ConvertValue(name, []byte{1, 2, 3, 4, 5, 6, 7, 8}, true)
			if b, ok := back.([]byte); err != nil || !ok || len(b) != 8 {
				t.Errorf("ConvertValue(%s) = %v, %v", name, back, err)
			}
		case dataelem.IsTextVR(v) && name != "DS" && name != "IS":
			got, err := values.EncodeValue(name, "AB", true)
			if err != nil || string(got) != "AB" {
				t.Errorf("EncodeValue(%s, string) = %q, %v", name, got, err)
			}
			if _, err := values.EncodeValue(name, 12, true); err == nil {
				t.Errorf("EncodeValue(%s, int) did not fail", name)
			}
			if name != "PN" {
				back, _ := values.ConvertValue(name, []byte(" AB "), true)
				if back != "AB" {
					t.Errorf("ConvertValue(%s) = %q, want a trimmed string", name, back)
				}
			}
		}
	}
	if _, err := values.EncodeValue("XX", []byte{1}, true); err == nil {
		t.Error("EncodeValue of a VR that is not standard did not fail")
	}
}
