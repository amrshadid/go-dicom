package filewriter

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// padValueForVR and isShortVR are the writer's views of dataelem.PadToEven and
// of internal/vr's long-length list (PS3.5 7.1.1, 7.1.2); they must agree with
// them for every standard VR and for one that is not.
func TestWriterVRHelpersAnswerFromTheSharedFacts(t *testing.T) {
	long := map[string]bool{"OB": true, "OD": true, "OF": true, "OL": true, "OV": true, "OW": true,
		"SQ": true, "SV": true, "UC": true, "UN": true, "UR": true, "UT": true, "UV": true}
	vrs := []string{"", "XX"}
	for _, v := range dataelem.AllVRs() {
		vrs = append(vrs, string(v))
	}
	for _, v := range vrs {
		for _, in := range [][]byte{nil, []byte("A"), []byte("AB"), []byte("ABC")} {
			if got, want := padValueForVR(v, in), dataelem.PadToEven(dataelem.VR(v), in); !bytes.Equal(got, want) {
				t.Errorf("padValueForVR(%q, %q) = %q, want %q", v, in, got, want)
			}
		}
		if got := isShortVR(v); got == long[v] {
			t.Errorf("isShortVR(%q) = %v, but the VR's long form is %v", v, got, long[v])
		}
	}
}
