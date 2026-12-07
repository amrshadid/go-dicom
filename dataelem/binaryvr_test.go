package dataelem

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// PS3.5 Table 6.2-1: OB, OD, OF, OL, OV, OW and UN hold bytes; UR is a
// character string. OV was missing from the JSON writer's binary list, and
// convertValueByVR listed UR as binary, so a URI came back as bytes.
func TestIsBinaryVRIsTheStandards(t *testing.T) {
	for _, vr := range []VR{OB, OD, OF, OL, OV, OW, UN} {
		if !IsBinaryVR(vr) {
			t.Errorf("%s is a binary VR", vr)
		}
	}
	for _, vr := range []VR{UR, UT, UC, LT, SV, UV, US, SQ, AT} {
		if IsBinaryVR(vr) {
			t.Errorf("%s is not a binary VR", vr)
		}
	}
}

func TestMarshalJSONWritesOVAsInlineBinary(t *testing.T) {
	raw := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	out, err := NewDataElement(tag.New(0x0066, 0x0040), OV, raw).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]struct {
		VR           string `json:"vr"`
		InlineBinary string `json:"InlineBinary"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	for _, e := range got {
		if e.VR != "OV" || e.InlineBinary != base64.StdEncoding.EncodeToString(raw) {
			t.Errorf("OV written as %s", out)
		}
	}
}

func TestConvertValueByVRReadsURAsText(t *testing.T) {
	got, _, err := convertValueByVR(UR, []byte("http://example.org/a "), true)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := got.(string); !ok || s != "http://example.org/a " {
		t.Errorf("a UR is text, got %T %v", got, got)
	}
	raw := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	got, _, err = convertValueByVR(OV, raw, true)
	if b, ok := got.([]byte); err != nil || !ok || string(b) != string(raw) {
		t.Errorf("an OV is bytes, got %T %v, %v", got, got, err)
	}
}
