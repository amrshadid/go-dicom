package dataset_test

import (
	"image"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Pixels a Pixel Padding Value marks are outside the image (PS3.3
// C.7.5.1.1.2), so with no window they count for no part of the range the
// picture is stretched over. The row's stored values -2000, 0, 1064, 1500 and
// 3000 rescale to -3024, -1024, 40, 476 and 1976; with -2000 as padding the
// range is -1024 to 1976. Before 1.13 it was -3024 to 1976, and the row came
// out 0 102 156 178 255.
func TestPaddingIsLeftOutOfTheDisplayRange(t *testing.T) {
	zero := uint16(0)
	for _, tc := range []struct {
		name  string
		limit *uint16
		want  []uint8
	}{
		// 0 at -1024, then (x+1024)/3000*255.
		{"value", nil, []uint8{0, 0, 90, 128, 255}},
		// Stored 0, the limit, is padding too: the range is 40 to 1976.
		{"value and range limit", &zero, []uint8{0, 0, 0, 57, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := rescaledCTRow("MONOCHROME2")
			// US, as an Implicit VR file reads it: the sign comes from Pixel
			// Representation.
			minus2000 := uint16(0xF830)
			_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0120), dataelem.US, minus2000))
			if tc.limit != nil {
				_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0121), dataelem.US, *tc.limit))
			}
			img, err := ds.RenderFrame(0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := img.(*image.Gray).Pix; !slices.Equal(got, tc.want) {
				t.Fatalf("row is %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPixelPaddingIsReadSignedForSignedPixels(t *testing.T) {
	ds := rescaledCTRow("MONOCHROME2")
	if _, _, ok := ds.PixelPadding(); ok {
		t.Fatal("a data set with no Pixel Padding Value reports one")
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0120), dataelem.SS, int16(-2000)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0121), dataelem.US, uint16(0xFC18)))
	v, l, ok := ds.PixelPadding()
	if !ok || v != -2000 || l == nil || *l != -1000 {
		t.Fatalf("got %d, %v, %v; want -2000, -1000, true", v, l, ok)
	}
}

// PixelAspect reads the frame's Pixel Measures before the image's Pixel
// Spacing, and Pixel Aspect Ratio last (PS3.3 C.7.6.3.1.7).
func TestPixelAspect(t *testing.T) {
	ds := rescaledCTRow("MONOCHROME2")
	if got := ds.PixelAspect(0); got != 1 {
		t.Errorf("no spacing: %v, want 1", got)
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0034), dataelem.IS, []string{"4", "3"}))
	if got := ds.PixelAspect(0); got != 4.0/3 {
		t.Errorf("Pixel Aspect Ratio 4\\3: %v", got)
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0018, 0x1164), dataelem.DS, []string{"0.2", "0.1"}))
	if got := ds.PixelAspect(0); got != 2 {
		t.Errorf("Imager Pixel Spacing 0.2\\0.1: %v, want 2", got)
	}
	measures := dataset.NewDataset()
	_ = measures.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0030), dataelem.DS, []string{"0.1", "0.4"}))
	inner := sequence.New()
	_ = inner.Append(measures)
	shared := dataset.NewDataset()
	_ = shared.Add(dataelem.NewDataElement(tag.New(0x0028, 0x9110), dataelem.SQ, inner))
	outer := sequence.New()
	_ = outer.Append(shared)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x5200, 0x9229), dataelem.SQ, outer))
	if got := ds.PixelAspect(0); got != 0.25 {
		t.Errorf("shared Pixel Measures 0.1\\0.4: %v, want 0.25", got)
	}
}
