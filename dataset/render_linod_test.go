package dataset_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// TestLinearODMatchesNumpy: a Presentation LUT Shape of LIN OD (PS3.3
// C.11.4) takes the VOI output, linear in optical density from Min Density
// to Max Density, to luminance on a light box (C.13.3) and on to P-values
// by the Grayscale Standard Display Function (PS3.14 Equation 7-2); numpy
// works the same pixels out with its own polynomial. Without Illumination
// and Reflected Ambient Light the recommended 2000 and 10 cd/m² of PS3.4
// H.4.2.2.1.1 are used.
func TestLinearODMatchesNumpy(t *testing.T) {
	python := outsidetools.PythonWith(t, "numpy")
	script := `import sys
import numpy as np
dmin, dmax, l0, la, columns = (float(v) for v in sys.argv[1:6])
coef = [71.498068, 94.593053, 41.912053, 9.8247004, 0.28175407, -1.1878455, -0.18014349, 0.14710899, -0.017046845]
def jnd(l):
    return np.polynomial.polynomial.polyval(np.log10(l), coef)
lum = lambda d: la + l0 * 10.0 ** (-d)
k = np.arange(4096)
d = dmin + (dmax - dmin) * k / 4095
p = (jnd(lum(d)) - jnd(lum(dmax))) / (jnd(lum(dmin)) - jnd(lum(dmax)))
table = np.round(np.clip(p, 0, 1) * 65535)
x = np.arange(int(columns)) * 4095 // (int(columns) - 1)
y = np.clip((x / 4096 + 0.5 - 2048 / 4096) * 255, 0, 255)
idx = np.floor(y * 4095 / 255).astype(int)
gray = np.floor(table[idx] / 65535 * 255 + 0.5)
sys.stdout.write(" ".join(str(int(g)) for g in gray))`
	const columns = 256
	var px []int
	for i := 0; i < columns; i++ {
		px = append(px, i*4095/(columns-1))
	}
	for _, c := range []struct {
		name               string
		dmin, dmax, l0, la string
		wantL0, wantLa     string
	}{
		{"densities only", "20", "300", "", "", "2000", "10"},
		{"a light box and a room of its own", "15", "250", "1500", "5", "1500", "5"},
	} {
		ds := picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", px: words(px...)}.dataset()
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x2010, 0x0120), dataelem.US, uint16(atoi(c.dmin))))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x2010, 0x0130), dataelem.US, uint16(atoi(c.dmax))))
		if c.l0 != "" {
			_ = ds.Add(dataelem.NewDataElement(tag.New(0x2010, 0x015E), dataelem.US, uint16(atoi(c.l0))))
			_ = ds.Add(dataelem.NewDataElement(tag.New(0x2010, 0x0160), dataelem.US, uint16(atoi(c.la))))
		}
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x2050, 0x0020), dataelem.CS, []byte("LIN OD")))
		out := outsidetools.RunPython(t, python, script, fmt.Sprint(float64(atoi(c.dmin))/100), fmt.Sprint(float64(atoi(c.dmax))/100),
			c.wantL0, c.wantLa, fmt.Sprint(columns))
		want := strings.Fields(out)
		var warned []string
		got := grays(t, ds, &dataset.RenderOptions{Window: &dataset.Window{Center: 2048, Width: 4096, Function: "LINEAR_EXACT"},
			Warn: func(m string) { warned = append(warned, m) }})
		if len(want) != columns || len(got) != columns {
			t.Fatalf("%s: numpy gave %d values, the renderer %d", c.name, len(want), len(got))
		}
		most := 0
		for i, w := range want {
			var n int
			_, _ = fmt.Sscan(w, &n)
			most = max(most, int(got[i])-n, n-int(got[i]))
		}
		t.Logf("%s: largest difference from numpy %d, from %d (light) to %d (dark)", c.name, most, got[0], got[columns-1])
		if most != 0 || len(warned) != 0 {
			t.Errorf("%s: %d levels from numpy, warned %q", c.name, most, warned)
		}
	}

	// Without densities, which the standard gives no default for, LIN OD
	// is IDENTITY, and Warn is told once.
	ds := picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", px: words(px...)}.dataset()
	plain := grays(t, ds, &dataset.RenderOptions{Window: &dataset.Window{Center: 2048, Width: 4096}})
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x2050, 0x0020), dataelem.CS, []byte("LIN OD")))
	var warned []string
	got := grays(t, ds, &dataset.RenderOptions{Window: &dataset.Window{Center: 2048, Width: 4096},
		Warn: func(m string) { warned = append(warned, m) }})
	if !sameLevels(got, plain) || len(warned) != 1 || !strings.Contains(warned[0], "IDENTITY") {
		t.Errorf("LIN OD with no densities: same as IDENTITY %v, warned %q", sameLevels(got, plain), warned)
	}
}

func atoi(s string) int {
	var n int
	_, _ = fmt.Sscan(s, &n)
	return n
}
