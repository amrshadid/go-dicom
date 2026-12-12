package dataset_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// TestIntensityLUTSubtractionMatchesNumpy: a frame a Pixel Intensity
// Relationship LUT names is put through the table in place of the Modality
// LUT before the mask is subtracted (PS3.3 C.11.19, PS3.4 N.2.5.1), and a
// frame none names through the Modality LUT; numpy works out the same
// difference from the same stored values and table, then the LINEAR_EXACT
// window (C.11.2.1.3.2).
func TestIntensityLUTSubtractionMatchesNumpy(t *testing.T) {
	python := outsidetools.PythonWith(t, "numpy")
	const frames, columns = 6, 64
	stored := make([]int, frames*columns)
	for i := range stored {
		stored[i] = int((uint32(i)*2654435761 + 12345) % 4096)
	}
	table := make([]uint16, 4096)
	for x := range table {
		table[x] = uint16(math.Round(1000 * math.Log10(float64(x)+1)))
	}
	ds := picture{allocated: 16, stored: 12, photometric: "MONOCHROME2", frames: frames, px: words(stored...),
		text: map[tag.Tag]string{tagSlope: "2", tagIntercept: "-100"}}.dataset()

	dir := t.TempDir()
	px, lutPath := filepath.Join(dir, "px"), filepath.Join(dir, "lut")
	if err := os.WriteFile(px, words(stored...), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := make([]int, len(table))
	for i, v := range table {
		raw[i] = int(v)
	}
	if err := os.WriteFile(lutPath, words(raw...), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `import sys
import numpy as np
frames, columns = int(sys.argv[3]), int(sys.argv[4])
px = np.frombuffer(open(sys.argv[1], "rb").read(), dtype="<u2").reshape(frames, columns).astype(np.float64)
lut = np.frombuffer(open(sys.argv[2], "rb").read(), dtype="<u2").astype(np.float64)
first, last = int(sys.argv[5]), int(sys.argv[6])
def value(n):
    if first <= n <= last:
        return lut[np.clip(px[n - 1].astype(np.int64), 0, len(lut) - 1)]
    return px[n - 1] * 2 - 100
frame = int(sys.argv[7])
masks = [int(v) for v in sys.argv[8].split(",")]
d = value(frame) - sum(value(m) for m in masks) / len(masks)
center, width = float(sys.argv[9]), float(sys.argv[10])
gray = np.clip(((d - center) / width + 0.5) * 255, 0, 255)
sys.stdout.write(" ".join(str(int(np.floor(g + 0.5))) for g in gray))`

	const center, width = 0, 4000
	for _, c := range []struct {
		name  string
		frame int
		masks []int
	}{
		{"contrast and mask in the table's range", 3, []int{1, 2}},
		{"contrast past the table's range, mask in it", 5, []int{1}},
		{"neither in the table's range", 6, []int{5}},
	} {
		var list []string
		for _, m := range c.masks {
			list = append(list, fmt.Sprint(m))
		}
		out := outsidetools.RunPython(t, python, script, px, lutPath, fmt.Sprint(frames), fmt.Sprint(columns), "1", "4",
			fmt.Sprint(c.frame), strings.Join(list, ","), fmt.Sprint(center), fmt.Sprint(width))
		want := strings.Fields(out)
		img, err := ds.RenderFrame(c.frame-1, &dataset.RenderOptions{
			Window: &dataset.Window{Center: center, Width: width, Function: "LINEAR_EXACT"},
			Subtraction: []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: c.masks, FrameRange: []int{c.frame, c.frame},
				IntensityLUTs: []dataset.MaskIntensityLUT{{FrameRange: []int{1, 4}, Data: table}}}},
		})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if len(want) != columns {
			t.Fatalf("%s: numpy gave %d values", c.name, len(want))
		}
		most := 0
		for i, w := range want {
			var n int
			_, _ = fmt.Sscan(w, &n)
			g, _, _, _ := img.At(i, 0).RGBA()
			most = max(most, int(g>>8)-n, n-int(g>>8))
		}
		t.Logf("%s: largest difference from numpy %d", c.name, most)
		if most != 0 {
			t.Errorf("%s: %d levels from numpy", c.name, most)
		}
	}
}
