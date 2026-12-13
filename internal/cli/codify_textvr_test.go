package cli

import (
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// codify writes a value as a Go string exactly when its VR is text, which is the
// set dataelem.IsTextVR answers for (PS3.5 Table 6.2-1); every other VR is bytes.
func TestCodifyQuotesTheTextVRsOnly(t *testing.T) {
	cc := &CodifyCommand{}
	letters := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, a := range letters {
		for _, b := range letters {
			vr := string([]rune{a, b})
			if !dataelem.IsValidVR(dataelem.VR(vr)) {
				continue
			}
			got := cc.formatValue(vr, []byte("ABCD"))
			quoted := got == strconv.Quote("ABCD")
			if want := dataelem.IsTextVR(dataelem.VR(vr)); quoted != want {
				t.Errorf("%s: quoted as a string %v, text VR %v (%s)", vr, quoted, want, got)
			}
		}
	}
}
