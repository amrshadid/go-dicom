package dataelem

import "testing"

// PadToEven pads an odd value with the VR's byte from GetVRInfo: NUL for UI and
// the binary VRs, a space for the text VRs (PS3.5 Table 6.2-1, 7.1.1), and
// never writes into the slice it is given.
func TestPadToEven(t *testing.T) {
	for _, c := range []struct {
		vr   VR
		want byte
	}{{UI, 0}, {OB, 0}, {UN, 0}, {LO, ' '}, {CS, ' '}, {UT, ' '}, {VR("ZZ"), 0}} {
		in := make([]byte, 3, 8) // spare capacity: an append in place would show
		copy(in, "abc")
		out := PadToEven(c.vr, in)
		if len(out) != 4 || out[3] != c.want {
			t.Errorf("%s: %q", c.vr, out)
		}
		if in[:4][3] != 0 {
			t.Errorf("%s: the input's spare capacity was written", c.vr)
		}
	}
	even := []byte("ab")
	if out := PadToEven(LO, even); &out[0] != &even[0] || len(out) != 2 {
		t.Errorf("an even value was changed: %q", out)
	}
}
