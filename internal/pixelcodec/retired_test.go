package pixelcodec

import (
	"math"
	"testing"
)

// TestYBRPartialRoundTrip: the inverse undoes the 1998 equations, and the
// ends of the range are where PS 3.3-1998 C.7.6.3.1.2 puts them: black at
// Y 16, white at Y 235, gray at CB and CR 128.
func TestYBRPartialRoundTrip(t *testing.T) {
	for _, c := range [][3]float64{{0, 0, 0}, {255, 255, 255}, {255, 0, 0}, {12, 200, 77}, {90, 90, 250}} {
		y, cb, cr := RGBToYBRPartial(c[0], c[1], c[2])
		r, g, b := YBRPartialToRGB(y, cb, cr)
		if math.Abs(r-c[0]) > 1e-9 || math.Abs(g-c[1]) > 1e-9 || math.Abs(b-c[2]) > 1e-9 {
			t.Errorf("%v comes back as %v %v %v", c, r, g, b)
		}
	}
	if y, cb, cr := RGBToYBRPartial(0, 0, 0); y != 16 || cb != 128 || cr != 128 {
		t.Errorf("black is %v %v %v", y, cb, cr)
	}
	if y, cb, cr := RGBToYBRPartial(255, 255, 255); math.Abs(y-235) > 0.05 || math.Abs(cb-128) > 0.05 || math.Abs(cr-128) > 0.05 {
		t.Errorf("white is %v %v %v", y, cb, cr)
	}
}
