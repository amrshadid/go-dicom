package dataset_test

import (
	"encoding/binary"
	"image"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// rescaledCTRow is one row of signed 16-bit samples with Rescale Intercept -1024,
// so the stored values become -3024, -1024, 40, 476 and 1976 HU.
func rescaledCTRow(photometric string) *dataset.Dataset {
	raw := make([]byte, 0, 10)
	for _, v := range []int16{-2000, 0, 1064, 1500, 3000} {
		raw = binary.LittleEndian.AppendUint16(raw, uint16(v))
	}
	ds := wideImage(16, 16, 15, true, raw)
	ds.Remove(tag.New(0x0028, 0x0004))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, photometric))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1052), dataelem.DS, "-1024"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1053), dataelem.DS, "1"))
	return ds
}

// The older display methods draw what RenderFrame draws: through the
// rescale, signed samples read as signed, and MONOCHROME1 inverted (PS3.3
// C.11.1, C.11.2, C.7.6.3.1.2). Before 1.13 ApplyWindowing(40, 400) gave this
// row as 255 255 255 255 255.
func TestApplyWindowingDrawsWhatRenderFrameDraws(t *testing.T) {
	for _, tc := range []struct {
		photometric string
		low, high   uint8
	}{{"MONOCHROME2", 0, 255}, {"MONOCHROME1", 255, 0}} {
		t.Run(tc.photometric, func(t *testing.T) {
			ds := rescaledCTRow(tc.photometric)
			got, err := ds.ApplyWindowing(40, 400)
			if err != nil {
				t.Fatal(err)
			}
			img, err := ds.RenderFrame(0, &dataset.RenderOptions{Window: &dataset.Window{Center: 40, Width: 400}})
			if err != nil {
				t.Fatal(err)
			}
			want := img.(*image.Gray).Pix
			row := got[0][0]
			if string(row) != string(want[:len(row)]) {
				t.Fatalf("ApplyWindowing gives %v, RenderFrame %v", row, want[:len(row)])
			}
			if row[0] != tc.low || row[1] != tc.low || row[3] != tc.high || row[4] != tc.high || row[2] < 126 || row[2] > 129 {
				t.Errorf("window 40/400 over -3024, -1024, 40, 476, 1976 HU gives %v", row)
			}
			for name, call := range map[string]func() (any, error){
				"ApplyPresentationLUT":   ds.ApplyPresentationLUT,
				"ApplyVOILUT":            ds.ApplyVOILUT,
				"ApplyVOILUTToPixelData": ds.ApplyVOILUTToPixelData,
			} {
				v, err := call()
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if _, ok := v.([][][]uint8); !ok {
					t.Errorf("%s gives %T, want [][][]uint8", name, v)
				}
			}
		})
	}
}

// A color image is drawn by RenderFrame; the gray levels are refused.
func TestApplyWindowingRefusesColor(t *testing.T) {
	ds := retiredImage(1, 2, 3, "RGB", []byte{1, 2, 3, 4, 5, 6})
	if _, err := ds.ApplyWindowing(128, 256); err == nil {
		t.Fatal("ApplyWindowing drew a color image as gray levels")
	}
}

// A leading space in Photometric Interpretation is not significant (PS3.5
// 6.2): " MONOCHROME1" is drawn inverted, as "MONOCHROME1" is.
func TestPhotometricWithALeadingSpaceIsRecognised(t *testing.T) {
	window := &dataset.RenderOptions{Window: &dataset.Window{Center: 40, Width: 400}}
	plain, err := rescaledCTRow("MONOCHROME1").RenderFrame(0, window)
	if err != nil {
		t.Fatal(err)
	}
	spaced, err := rescaledCTRow(" MONOCHROME1").RenderFrame(0, window)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := plain.(*image.Gray).Pix, spaced.(*image.Gray).Pix; string(a) != string(b) {
		t.Fatalf("\" MONOCHROME1\" draws %v, \"MONOCHROME1\" %v", b, a)
	}
}
