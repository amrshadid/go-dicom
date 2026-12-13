package gsdf

import (
	"math"
	"testing"
)

// TestJNDSpansTheStandardsRange: PS3.14 defines the function from 0.05 to
// 4000 cd/m², JND indices 1 to 1023; Equation 7-2 fits those ends to about
// a tenth of an index (worked out with numpy's polyval: 1.0304 and
// 1023.1640).
func TestJNDSpansTheStandardsRange(t *testing.T) {
	for _, c := range []struct{ l, j float64 }{{0.05, 1.0304488}, {4000, 1023.1640020}} {
		if got := JND(c.l); math.Abs(got-c.j) > 1e-6 {
			t.Errorf("JND(%v) = %v, want %v", c.l, got, c.j)
		}
	}
}

// TestLinearODRunsFromLightToDark: the least density is the brightest
// P-value and the greatest the darkest, falling all the way.
func TestLinearODRunsFromLightToDark(t *testing.T) {
	table := LinearOD(256, 0.2, 3, 2000, 10)
	if table[0] != 65535 || table[255] != 0 {
		t.Errorf("ends %d and %d", table[0], table[255])
	}
	for k := 1; k < len(table); k++ {
		if table[k] > table[k-1] {
			t.Fatalf("entry %d rises", k)
		}
	}
}
