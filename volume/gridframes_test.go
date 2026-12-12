package volume_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/volume"
)

// A multi-frame image with no functional groups, an RT Dose's kind, is
// placed by its Grid Frame Offset Vector (PS3.3 C.8.8.3.2): offsets from the
// first frame along the normal when the first is 0, z coordinates otherwise.
// Before 1.13 such an image assembled without error as one slice.
func TestClassicMultiFrameIsPlacedByGridFrameOffsetVector(t *testing.T) {
	for _, tc := range []struct {
		name, offsets string
		z0            float64
		want          []float64
	}{
		{"relative", `0\5\10`, -20, []float64{-20, -15, -10}},
		{"z coordinates", `-20\-15\-10`, 99, []float64{-20, -15, -10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := image(t, axial().at(tc.z0))
			add(t, ds, 0x0028, 0x0008, dataelem.IS, padded("3"))
			add(t, ds, 0x3004, 0x000C, dataelem.DS, padded(tc.offsets))
			v, err := volume.Assemble([]*dataset.Dataset{ds}, volume.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(v.Frames) != 3 || v.Spacing != 5 {
				t.Fatalf("%d slices %g mm apart, want 3 at 5 mm", len(v.Frames), v.Spacing)
			}
			for k, f := range v.Frames {
				if f.Index != k || f.Position[2] != tc.want[k] {
					t.Errorf("slice %d is frame %d at z %g, want frame %d at %g", k, f.Index, f.Position[2], k, tc.want[k])
				}
			}
		})
	}
}

func TestClassicMultiFrameWithoutPlacesIsRefused(t *testing.T) {
	ds := image(t, axial().at(0))
	add(t, ds, 0x0028, 0x0008, dataelem.IS, padded("3"))
	if _, err := volume.Assemble([]*dataset.Dataset{ds}, volume.Options{}); !volume.IsKind(err, volume.KindMissingGeometry) {
		t.Errorf("no Grid Frame Offset Vector: %v, want KindMissingGeometry", err)
	}
	add(t, ds, 0x3004, 0x000C, dataelem.DS, padded(`0\5`))
	if _, err := volume.Assemble([]*dataset.Dataset{ds}, volume.Options{}); !volume.IsKind(err, volume.KindMissingGeometry) {
		t.Errorf("two offsets for three frames: %v, want KindMissingGeometry", err)
	}
	oblique := image(t, geometry{rows: 4, columns: 5, orientation: `1\0\0\0\0\-1`, spacing: `0.5\0.5`})
	add(t, oblique, 0x0028, 0x0008, dataelem.IS, padded("2"))
	add(t, oblique, 0x3004, 0x000C, dataelem.DS, padded(`3\8`))
	if _, err := volume.Assemble([]*dataset.Dataset{oblique}, volume.Options{}); !volume.IsKind(err, volume.KindMissingGeometry) {
		t.Errorf("z coordinates on a coronal image: %v, want KindMissingGeometry", err)
	}
}

// PlaneOf reads the one frame asked for: its cost does not grow with the
// frames of the image, so a caller reading every frame reads each once.
// Before 1.13 it read every frame each time, and 2000 frames took 6 s.
func TestPlaneOfReadsOneFrame(t *testing.T) {
	allocs := func(frames int) float64 {
		zs := make([]float64, frames)
		for i := range zs {
			zs[i] = float64(i)
		}
		ds := enhanced(t, zs, true, true)
		return testing.AllocsPerRun(20, func() {
			if _, err := volume.PlaneOf(ds, frames-1); err != nil {
				t.Fatal(err)
			}
		})
	}
	if few, many := allocs(10), allocs(1000); many > few+1 {
		t.Errorf("PlaneOf allocates %v times on 10 frames and %v on 1000", few, many)
	}
}
