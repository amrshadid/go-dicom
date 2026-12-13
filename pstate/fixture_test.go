package pstate_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

const (
	rows, columns = 24, 32
)

// ctImages is a series of CT slices with a gradient for pixels (the stored
// value of (row, column) is 40*row + 20*column) and a rescale of -1024.
func ctImages(t testing.TB, slices int) []*dataset.Dataset {
	t.Helper()
	imgs := testseries.Build(t, testseries.Spec{Modality: "CT", Rows: rows, Columns: columns, Slices: slices, PixelSpacing: 0.7, Gap: 2})
	for _, ds := range imgs {
		px := make([]byte, rows*columns*2)
		for r := 0; r < rows; r++ {
			for c := 0; c < columns; c++ {
				v := 1024 + 40*r + 20*c
				i := 2 * (r*columns + c)
				px[i], px[i+1] = byte(v), byte(v>>8)
			}
		}
		testseries.Set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, px)
		testseries.Set(t, ds, tag.New(0x0028, 0x1052), dataelem.DS, "-1024")
		testseries.Set(t, ds, tag.New(0x0028, 0x1053), dataelem.DS, "1")
	}
	return imgs
}

func equipment() derive.Options {
	return derive.Options{Equipment: derive.Equipment{Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}}
}

// basicGSPS is a state with a window, a rotation, a layer, a polyline and a
// text on the second image.
func basicGSPS(t testing.TB, imgs []*dataset.Dataset) *pstate.PresentationState {
	t.Helper()
	refs, err := derive.RefsOf(imgs)
	if err != nil {
		t.Fatal(err)
	}
	gray := uint16(60000)
	return &pstate.PresentationState{
		Kind: pstate.Grayscale, Label: "TEST_PS", Description: "a state", Creator: "Doe^Jane",
		References:  refs,
		ModalityLUT: &pstate.ModalityLUT{Rescale: true, Slope: 1, Intercept: -1024, Type: "HU"},
		VOIs: []pstate.VOI{
			{Window: &pstate.Window{Center: 400, Width: 600, Explanation: "soft"}},
			{Applies: []derive.InstanceRef{refs[1]}, Window: &pstate.Window{Center: 40, Width: 400, Function: "LINEAR"}},
		},
		PresentationLUT: &pstate.PresentationLUT{Shape: "IDENTITY"},
		DisplayedAreas:  []pstate.DisplayedArea{{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT"}},
		Layers:          []pstate.Layer{{Name: "ANNOT", Order: 1, Gray: &gray, Description: "marks"}},
		Graphics: []pstate.Graphic{{Layer: "ANNOT", Applies: []derive.InstanceRef{refs[1]}, Units: "PIXEL", Type: "POLYLINE",
			Points: [][2]float32{{4.5, 4.5}, {20.5, 4.5}, {20.5, 12.5}}}},
		Texts: []pstate.Text{{Layer: "ANNOT", Applies: []derive.InstanceRef{refs[1]}, BoxUnits: "PIXEL", AnchorUnits: "PIXEL",
			Box: &[4]float32{2, 2, 14, 6}, Anchor: &[2]float32{8, 10}, AnchorVisible: true, Value: "lesion", Justify: "CENTER"}},
	}
}

func writeTo(t testing.TB, dir, name string, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return path
}
