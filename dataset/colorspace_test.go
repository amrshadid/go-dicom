package dataset_test

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// colorImage is an 8-bit image of three interleaved samples, rows by cols.
func colorImage(rows, cols int, photometric string, px []byte) *dataset.Dataset {
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	us := func(element uint16, v int) {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US,
			binary.LittleEndian.AppendUint16(nil, uint16(v))))
	}
	us(0x0002, 3)
	us(0x0006, 0)
	us(0x0010, rows)
	us(0x0011, cols)
	us(0x0100, 8)
	us(0x0101, 8)
	us(0x0102, 7)
	us(0x0103, 0)
	if len(photometric)%2 == 1 {
		photometric += " "
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, []byte(photometric)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, px))
	return ds
}

// converted runs ConvertColorSpace and joins the rows of its one frame.
func converted(t *testing.T, ds *dataset.Dataset, from, to dataset.ColorSpace) []byte {
	t.Helper()
	out, err := ds.ConvertColorSpace(from, to)
	if err != nil {
		t.Fatalf("%s to %s: %v", from, to, err)
	}
	frames, ok := out.([][][]uint8)
	if !ok || len(frames) != 1 {
		t.Fatalf("%s to %s gave %T with %d frames", from, to, out, len(frames))
	}
	return slices.Concat(frames[0]...)
}

// Two rows of three pixels, an odd width: the primaries, a grey and two
// mixed colors.
var colorPixels = []byte{
	255, 0, 0, 0, 255, 0, 0, 0, 255,
	77, 77, 77, 12, 200, 99, 250, 128, 3,
}

// The expected values were computed with Python: the T.871 equations
// rounded to the nearest level for YCbCr, and colorsys for HSV with hue
// scaled from 0..1 to 256 steps (round(h × 256) mod 256, and h = hue / 256
// back) and saturation and value to 0..255.
var (
	colorAsYBR = []byte{76, 85, 255, 150, 44, 21, 29, 255, 107, 77, 128, 128, 132, 109, 42, 150, 45, 199}
	colorAsHSV = []byte{0, 255, 255, 85, 255, 255, 171, 255, 255, 0, 0, 77, 105, 240, 200, 22, 252, 250}
	ybrAsRGB   = []byte{254, 0, 0, 0, 255, 1, 0, 0, 254, 77, 77, 77, 11, 200, 98, 250, 128, 3}
	hsvAsRGB   = []byte{255, 0, 0, 2, 255, 0, 2, 0, 255, 77, 77, 77, 12, 200, 99, 250, 130, 3}
)

func TestConvertColorSpaceRGBToYCbCr(t *testing.T) {
	got := converted(t, colorImage(2, 3, "RGB", colorPixels), dataset.ColorSpaceRGB, dataset.ColorSpaceYCbCr)
	if !slices.Equal(got, colorAsYBR) {
		t.Errorf("RGB to YCbCr is %v; want %v", got, colorAsYBR)
	}
}

func TestConvertColorSpaceYCbCrToRGB(t *testing.T) {
	got := converted(t, colorImage(2, 3, "YBR_FULL", colorAsYBR), dataset.ColorSpaceYCbCr, dataset.ColorSpaceRGB)
	if !slices.Equal(got, ybrAsRGB) {
		t.Errorf("YCbCr to RGB is %v; want %v", got, ybrAsRGB)
	}
}

func TestConvertColorSpaceRGBToHSV(t *testing.T) {
	got := converted(t, colorImage(2, 3, "RGB", colorPixels), dataset.ColorSpaceRGB, dataset.ColorSpaceHSV)
	if !slices.Equal(got, colorAsHSV) {
		t.Errorf("RGB to HSV is %v; want %v", got, colorAsHSV)
	}
}

func TestConvertColorSpaceHSVToRGB(t *testing.T) {
	got := converted(t, colorImage(2, 3, "RGB", colorAsHSV), dataset.ColorSpaceHSV, dataset.ColorSpaceRGB)
	if !slices.Equal(got, hsvAsRGB) {
		t.Errorf("HSV to RGB is %v; want %v", got, hsvAsRGB)
	}
}

// TestHSVHueIsA256thOfATurn: every hue, at full saturation and value,
// converts to RGB as RenderFrame draws an HSV image (the one hue scale of
// the library, DCMTK's); hue 255 is not red again; and a red just short of
// a full turn comes back as hue 0, the hue modulo 256.
func TestHSVHueIsA256thOfATurn(t *testing.T) {
	var px []byte
	for h := range 256 {
		px = append(px, byte(h), 255, 255)
	}
	got := converted(t, colorImage(16, 16, "RGB", px), dataset.ColorSpaceHSV, dataset.ColorSpaceRGB)
	img, err := colorImage(16, 16, "HSV", px).RenderFrame(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 256 {
		r, g, b, _ := img.At(i%16, i/16).RGBA()
		if want := []byte{byte(r >> 8), byte(g >> 8), byte(b >> 8)}; !slices.Equal(got[3*i:3*i+3], want) {
			t.Errorf("hue %d: ConvertColorSpace %v, RenderFrame %v", i, got[3*i:3*i+3], want)
		}
	}
	if last := got[3*255 : 3*255+3]; slices.Equal(last, []byte{255, 0, 0}) {
		t.Errorf("hue 255 is red, the color of hue 0")
	}
	if hsv := converted(t, colorImage(1, 1, "RGB", []byte{255, 0, 1}), dataset.ColorSpaceRGB, dataset.ColorSpaceHSV); hsv[0] != 0 {
		t.Errorf("a red just short of a turn has hue %d, want 0", hsv[0])
	}
}

// A grid of colors goes there and back. Through YCbCr each comes back
// within a level. Through HSV within three: hue is held in 256 steps of a
// turn, about 1.4 degrees, and half a step at full chroma is three levels.
func TestConvertColorSpaceRoundTrips(t *testing.T) {
	var grid []byte
	for r := 0; r < 256; r += 15 {
		for g := 0; g < 256; g += 15 {
			for b := 0; b < 256; b += 15 {
				grid = append(grid, byte(r), byte(g), byte(b))
			}
		}
	}
	pixels := len(grid) / 3 // 18^3, so 324 rows of 18
	cols := 18
	rows := pixels / cols
	for _, c := range []struct {
		via       dataset.ColorSpace
		photo     string
		tolerance int
	}{
		{dataset.ColorSpaceYCbCr, "YBR_FULL", 1},
		{dataset.ColorSpaceHSV, "RGB", 3},
	} {
		there := converted(t, colorImage(rows, cols, "RGB", grid), dataset.ColorSpaceRGB, c.via)
		back := converted(t, colorImage(rows, cols, c.photo, there), c.via, dataset.ColorSpaceRGB)
		for i := range grid {
			if d := int(back[i]) - int(grid[i]); d > c.tolerance || d < -c.tolerance {
				p := i / 3 * 3
				t.Errorf("through %s, %v came back as %v", c.via, grid[p:p+3], back[p:p+3])
				break
			}
		}
	}
}
