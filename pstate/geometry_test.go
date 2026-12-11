package pstate_test

import (
	"bytes"
	"image"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// plainState is a state with only a window that shows every stored value of the
// fixture in a distinct, non-zero level (so that "outside the shutter" can be
// told from a pixel that is black anyway).
func plainState(t testing.TB, imgs int) (*pstate.PresentationState, []derive.InstanceRef) {
	t.Helper()
	set := ctImages(t, imgs)
	p := basicGSPS(t, set)
	p.Graphics, p.Texts, p.Layers = nil, nil, nil
	p.VOIs = []pstate.VOI{{Window: &pstate.Window{Center: 1500, Width: 4000}}}
	return p, p.References
}

func renderOf(t testing.TB, p *pstate.PresentationState, opts pstate.RenderOptions) *image.RGBA {
	t.Helper()
	imgs := ctImages(t, 2)
	img, err := pstate.Render(p, imgs[1], 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestBitmapShutterReadsBack: a bitmap shutter written as an overlay plane
// is read back bit for bit, through the data set's overlay reader.
func TestBitmapShutterReadsBack(t *testing.T) {
	p, _ := plainState(t, 2)
	const r, c = 7, 9
	b := &pstate.Bitmap{Rows: r, Columns: c, Bits: make([]bool, r*c)}
	for i := range b.Bits {
		b.Bits[i] = i%5 == 0 || i%7 == 3
	}
	zero := uint16(0)
	p.Shutter = &pstate.Shutter{Bitmap: b, Value: &zero}
	ds, err := p.ToDataset(ctImages(t, 2), equipment())
	if err != nil {
		t.Fatal(err)
	}
	got, err := pstate.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if got.Shutter == nil || !reflect.DeepEqual(got.Shutter.Bitmap, b) {
		t.Fatalf("the bitmap read back is %+v, want %+v", got.Shutter, b)
	}
}

// TestShutters: the pixels inside a shutter are those of the picture and the
// others are the shutter's value; the pixel counted from 1 at column c, row r is
// inside a rectangle when its edges include it, inside a circle when its center
// is no further from the center than the radius, and so on.
func TestShutters(t *testing.T) {
	zero := uint16(0)
	cases := []struct {
		name    string
		shutter pstate.Shutter
		inside  func(c, r int) bool
		count   int // pixels inside, worked out by hand; 0 for not checked
	}{
		{"rectangle", pstate.Shutter{Rect: &[4]int{5, 20, 3, 15}},
			func(c, r int) bool { return c >= 5 && c <= 20 && r >= 3 && r <= 15 }, 16 * 13},
		{"circle", pstate.Shutter{Circle: &pstate.Circle{Center: [2]int{16, 12}, Radius: 9}},
			func(c, r int) bool { return (c-16)*(c-16)+(r-12)*(r-12) <= 81 }, 0},
		{"polygon", pstate.Shutter{Polygon: [][2]int{{4, 3}, {28, 3}, {28, 20}, {4, 20}}},
			func(c, r int) bool { return c >= 4 && c <= 28 && r >= 3 && r <= 20 }, 25 * 18},
		{"rectangle and circle", pstate.Shutter{Rect: &[4]int{3, 28, 3, 20}, Circle: &pstate.Circle{Center: [2]int{10, 10}, Radius: 12}},
			func(c, r int) bool {
				return c >= 3 && c <= 28 && r >= 3 && r <= 20 && (c-10)*(c-10)+(r-10)*(r-10) <= 144
			}, 0},
		{"bitmap", pstate.Shutter{Bitmap: func() *pstate.Bitmap {
			b := &pstate.Bitmap{Rows: rows, Columns: columns, Bits: make([]bool, rows*columns)}
			for r := 4; r <= 16; r++ { // rows 5 to 17 counted from 1
				for c := 8; c <= 23; c++ { // columns 9 to 24
					b.Bits[r*columns+c] = true
				}
			}
			return b
		}()}, func(c, r int) bool { return c >= 9 && c <= 24 && r >= 5 && r <= 17 }, 16 * 13},
	}
	for _, tc := range cases {
		p, _ := plainState(t, 2)
		base := renderOf(t, p, pstate.RenderOptions{WholeImage: true, NoAnnotations: true})
		sh := tc.shutter
		sh.Value = &zero
		p.Shutter = &sh
		got := renderOf(t, p, pstate.RenderOptions{WholeImage: true, NoAnnotations: true})
		n := 0
		for r := 1; r <= rows; r++ {
			for c := 1; c <= columns; c++ {
				g, b := got.RGBAAt(c-1, r-1), base.RGBAAt(c-1, r-1)
				if b.R == 0 {
					t.Fatalf("the fixture has a black pixel at %d,%d", c, r)
				}
				if tc.inside(c, r) {
					n++
					if g != b {
						t.Errorf("%s: pixel %d,%d is %v inside the shutter, the picture has %v", tc.name, c, r, g, b)
					}
				} else if g.R != 0 || g.G != 0 || g.B != 0 {
					t.Errorf("%s: pixel %d,%d is %v outside the shutter", tc.name, c, r, g)
				}
			}
		}
		if tc.count != 0 && n != tc.count {
			t.Errorf("%s: the test counts %d pixels inside, want %d", tc.name, n, tc.count)
		}
	}
	// A shutter with a value shows the outside as that gray.
	p, _ := plainState(t, 2)
	grey := uint16(0x8000)
	p.Shutter = &pstate.Shutter{Rect: &[4]int{1, 2, 1, 2}, Value: &grey}
	got := renderOf(t, p, pstate.RenderOptions{WholeImage: true, NoAnnotations: true})
	if c := got.RGBAAt(10, 10); c.R != 0x80 || c.G != 0x80 || c.B != 0x80 {
		t.Errorf("outside a shutter with value 0x8000: %v", c)
	}
}

// TestDisplayedAreaAndTransforms: the displayed area is cut from the picture
// (its corners are pixel numbers counted from 1, inclusive), and rotation and
// flip are made on what is cut, the rotation first.
func TestDisplayedAreaAndTransforms(t *testing.T) {
	p, _ := plainState(t, 2)
	p.DisplayedAreas[0].TLHC = [2]int{5, 3}
	p.DisplayedAreas[0].BRHC = [2]int{20, 10}
	whole := renderOf(t, p, pstate.RenderOptions{WholeImage: true, NoAnnotations: true})
	area := renderOf(t, p, pstate.RenderOptions{NoAnnotations: true})
	if b := area.Bounds(); b.Dx() != 16 || b.Dy() != 8 {
		t.Fatalf("area is %v, want 16x8", b)
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			if area.RGBAAt(x, y) != whole.RGBAAt(x+4, y+2) {
				t.Fatalf("area pixel %d,%d is not pixel %d,%d of the image", x, y, x+5, y+3)
			}
		}
	}
	// Rotated 90 degrees clockwise the top left pixel of the area is at the top
	// right; flipped as well it is at the top left again.
	p.Rotation = 90
	rot := renderOf(t, p, pstate.RenderOptions{NoAnnotations: true})
	if b := rot.Bounds(); b.Dx() != 8 || b.Dy() != 16 {
		t.Fatalf("rotated area is %v, want 8x16", b)
	}
	if rot.RGBAAt(7, 0) != area.RGBAAt(0, 0) || rot.RGBAAt(0, 0) != area.RGBAAt(0, 7) || rot.RGBAAt(7, 15) != area.RGBAAt(15, 0) {
		t.Errorf("a rotation of 90 degrees does not turn the area clockwise")
	}
	p.Flip = true
	both := renderOf(t, p, pstate.RenderOptions{NoAnnotations: true})
	if both.RGBAAt(0, 0) != area.RGBAAt(0, 0) || both.RGBAAt(7, 0) != area.RGBAAt(0, 7) {
		t.Errorf("rotation then flip is not what DCMTK makes")
	}
}

// TestAnnotationsLandOnThePixelTheyName: a PIXEL point is at a pixel corner of
// the grid counted from 1, so the center of the pixel at column c, row r (from
// 1) is at (c+0.5, r+0.5) in the standard's grid (the first pixel spans
// 1.0 to 2.0); and DISPLAY units are fractions of the area shown.
func TestAnnotationsLandOnThePixelTheyName(t *testing.T) {
	p, refs := plainState(t, 2)
	white := uint16(0xFFFF)
	p.Layers = []pstate.Layer{{Name: "A", Order: 1, Gray: &white}}
	p.Graphics = []pstate.Graphic{
		{Layer: "A", Applies: []derive.InstanceRef{refs[1]}, Units: "PIXEL", Type: "POINT", Points: [][2]float32{{10.5, 7.5}}},
		{Layer: "A", Applies: []derive.InstanceRef{refs[1]}, Units: "DISPLAY", Type: "POINT", Points: [][2]float32{{0.5, 0.5}}},
	}
	plain := *p
	plain.Graphics = nil
	want := renderOf(t, &plain, pstate.RenderOptions{})
	got := renderOf(t, p, pstate.RenderOptions{})
	var diff []image.Point
	for y := 0; y < rows; y++ {
		for x := 0; x < columns; x++ {
			if got.RGBAAt(x, y) != want.RGBAAt(x, y) {
				diff = append(diff, image.Pt(x, y))
			}
		}
	}
	// Pixel (column 10, row 7) counted from 1 is (9, 6) from 0; the display
	// point is the middle of the 32x24 picture, pixel (16, 12) from 0.
	if len(diff) != 2 || diff[0] != image.Pt(16, 12) && diff[1] != image.Pt(16, 12) {
		t.Fatalf("the points are on %v", diff)
	}
	found := false
	for _, d := range diff {
		if d == image.Pt(9, 6) {
			found = true
		}
	}
	if !found {
		t.Errorf("the PIXEL point is not on pixel (9,6): %v", diff)
	}
	// Without the annotations nothing is drawn.
	if renderOf(t, p, pstate.RenderOptions{NoAnnotations: true}).RGBAAt(9, 6) != want.RGBAAt(9, 6) {
		t.Errorf("annotations drawn when asked for none")
	}
}

// TestColorAndPseudoColor: a color state and a pseudo-color state are written,
// read back, and accepted by dciodvfy.
func TestColorAndPseudoColor(t *testing.T) {
	outsidetools.Dciodvfy(t)
	imgs := ctImages(t, 2)
	refs, _ := derive.RefsOf(imgs)
	dir := t.TempDir()
	lab := [3]uint16{0x8000, 0x8080, 0x8000}
	// The ramps reach into the top bit, which dciodvfy wants of a 16-bit LUT.
	ramp := func(from, to int) pstate.LUT {
		d := make([]uint16, 256)
		for i := range d {
			d[i] = uint16(from + (to-from)*i/255)
		}
		return pstate.LUT{FirstMapped: 0, Bits: 16, Data: d}
	}
	cases := map[string]*pstate.PresentationState{
		"color": {Kind: pstate.Color, Label: "COLOR", References: refs,
			Shutter: &pstate.Shutter{Rect: &[4]int{2, 20, 2, 10}, CIELab: &lab},
			Layers:  []pstate.Layer{{Name: "L", Order: 1, CIELab: &lab}},
			Graphics: []pstate.Graphic{{Layer: "L", Units: "PIXEL", Type: "POLYLINE",
				Points: [][2]float32{{3.5, 3.5}, {9.5, 3.5}}}},
			DisplayedAreas: []pstate.DisplayedArea{{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT"}}},
		"pseudo-color": {Kind: pstate.PseudoColor, Label: "PSEUDO", References: refs,
			ModalityLUT:    &pstate.ModalityLUT{Rescale: true, Slope: 1, Intercept: -1024, Type: "HU"},
			VOIs:           []pstate.VOI{{Window: &pstate.Window{Center: 400, Width: 1000}}},
			Palette:        &pstate.Palette{Red: ramp(0, 65535), Green: ramp(0, 40000), Blue: ramp(65535, 40000)},
			DisplayedAreas: []pstate.DisplayedArea{{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT"}}},
	}
	for name, p := range cases {
		ds, err := p.ToDataset(imgs, equipment())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got, err := pstate.Read(ds)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Kind != p.Kind || got.Label != p.Label || len(got.ICCProfile) == 0 {
			t.Errorf("%s: read back as kind %v label %q profile %d bytes", name, got.Kind, got.Label, len(got.ICCProfile))
		}
		if p.Palette != nil && (got.Palette == nil || len(got.Palette.Red.Data) != 256 || got.Palette.Red.Data[255] != 65535) {
			t.Errorf("%s: palette %+v", name, got.Palette)
		}
		if p.Shutter != nil && (got.Shutter == nil || got.Shutter.CIELab == nil || *got.Shutter.CIELab != lab) {
			t.Errorf("%s: shutter %+v", name, got.Shutter)
		}
		path := writeTo(t, dir, name+".dcm", ds)
		r := outsidetools.Verify(t, path)
		if !r.Known {
			t.Errorf("%s: dciodvfy does not know the IOD: %s", name, r.Output)
		}
		for _, e := range r.Errors {
			if strings.Contains(e, "Laterality") && strings.Contains(e, "Type 2C") {
				continue
			}
			t.Errorf("%s: dciodvfy: %s", name, e)
		}
		// A pseudo-color state shown: the palette sets the colors.
		if p.Kind == pstate.PseudoColor {
			img, err := pstate.Render(got, imgs[0], 1, pstate.RenderOptions{WholeImage: true})
			if err != nil {
				t.Errorf("%s: render: %v", name, err)
				continue
			}
			c := img.RGBAAt(10, 10)
			// The pixel stores 1624, 600 HU: 0.7 of the way up the window of
			// -100 to 900, so red is at 0.7, green at 0.7 of 40000 and blue
			// falls from 65535 to 40000.
			if c.R <= c.G || c.G == 0 || c.B <= c.G {
				t.Errorf("%s: pixel color %v does not follow the palette", name, c)
			}
		}
	}
}

// FuzzRead: a data set that is not a presentation state is an error, and a
// presentation state with bad values never panics.
func FuzzRead(f *testing.F) {
	imgs := ctImages(f, 2)
	p := basicGSPS(f, imgs)
	ds, err := p.ToDataset(imgs, equipment())
	if err != nil {
		f.Fatal(err)
	}
	seed, err := os.ReadFile(writeTo(f, f.TempDir(), "ps.dcm", ds))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<20 {
			return
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(b)))
		if err != nil || df == nil {
			return
		}
		ps, err := pstate.Read(df.GetDataset())
		if err != nil {
			return
		}
		img := ctImages(t, 2)[1]
		_, _ = pstate.Render(ps, img, 1, pstate.RenderOptions{})
	})
}

// TestShutterValuesOfEveryKind: PS3.3 Table C.11.12-1 makes the Shutter
// Presentation Value (0018,1622) Type 1C wherever a shutter is, and the Shutter
// Presentation Color CIELab Value (0018,1624) Type 1C there too unless the SOP
// Class is Grayscale Softcopy Presentation State. So a Color or Pseudo-Color
// state holds both, a missing one at its default, and a Grayscale state only
// the gray value. The elements are looked at directly: dciodvfy asks for the
// gray value of a Color state but misses the CIELab one of a Pseudo-Color.
func TestShutterValuesOfEveryKind(t *testing.T) {
	imgs := ctImages(t, 2)
	refs, _ := derive.RefsOf(imgs)
	grey, lab := uint16(0x4000), [3]uint16{0x8000, 0x8100, 0x7f00}
	ramp := pstate.LUT{FirstMapped: 0, Bits: 16, Data: []uint16{0, 40000, 65535, 65535}}
	rect := &[4]int{2, 20, 2, 10}
	kinds := map[string]pstate.Kind{"grayscale": pstate.Grayscale, "color": pstate.Color, "pseudo-color": pstate.PseudoColor}
	given := map[string]struct {
		value *uint16
		lab   *[3]uint16
	}{"neither": {}, "gray only": {value: &grey}, "CIELab only": {lab: &lab}, "both": {&grey, &lab}}
	for kname, kind := range kinds {
		for gname, g := range given {
			if kind == pstate.Grayscale && g.lab != nil {
				continue // refused: a grayscale state has no CIELab shutter value
			}
			p := &pstate.PresentationState{Kind: kind, Label: "SHUTTER", References: refs,
				Shutter:        &pstate.Shutter{Rect: rect, Value: g.value, CIELab: g.lab},
				DisplayedAreas: []pstate.DisplayedArea{{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT"}}}
			if kind == pstate.PseudoColor {
				p.Palette = &pstate.Palette{Red: ramp, Green: ramp, Blue: ramp}
			}
			ds, err := p.ToDataset(imgs, equipment())
			if err != nil {
				t.Errorf("%s with %s: %v", kname, gname, err)
				continue
			}
			wantGray := uint32(0)
			if g.value != nil {
				wantGray = uint32(*g.value)
			}
			if v, ok := ds.Uint(tag.New(0x0018, 0x1622)); !ok || v != wantGray {
				t.Errorf("%s with %s: Shutter Presentation Value %v (present %v), want %d", kname, gname, v, ok, wantGray)
			}
			labElem := ds.Ints(tag.New(0x0018, 0x1624))
			if kind == pstate.Grayscale {
				if len(labElem) != 0 {
					t.Errorf("%s with %s: a CIELab value %v", kname, gname, labElem)
				}
				continue
			}
			wantLab := []int{0, 0x8080, 0x8080}
			if g.lab != nil {
				wantLab = []int{int(lab[0]), int(lab[1]), int(lab[2])}
			}
			if !reflect.DeepEqual(labElem, wantLab) {
				t.Errorf("%s with %s: Shutter Presentation Color CIELab Value %v, want %v", kname, gname, labElem, wantLab)
			}
			back, err := pstate.Read(ds)
			if err != nil {
				t.Errorf("%s with %s: %v", kname, gname, err)
				continue
			}
			if back.Shutter == nil || back.Shutter.Value == nil || uint32(*back.Shutter.Value) != wantGray || back.Shutter.CIELab == nil ||
				!reflect.DeepEqual([]int{int(back.Shutter.CIELab[0]), int(back.Shutter.CIELab[1]), int(back.Shutter.CIELab[2])}, wantLab) {
				t.Errorf("%s with %s: read back as %+v", kname, gname, back.Shutter)
			}
		}
	}
	// A grayscale state still refuses a CIELab value.
	p := &pstate.PresentationState{Kind: pstate.Grayscale, References: refs, Shutter: &pstate.Shutter{Rect: rect, CIELab: &lab}}
	if _, err := p.ToDataset(imgs, equipment()); err == nil {
		t.Errorf("a grayscale state with a CIELab shutter value was written")
	}
}

// TestLayerColorsOfEveryKind: the Recommended Display Grayscale Value
// (0070,0066) and CIELab Value (0070,0401) of a graphic layer are both Type 3
// in Table C.10-7, for any state, so either is written in any kind.
func TestLayerColorsOfEveryKind(t *testing.T) {
	imgs := ctImages(t, 2)
	refs, _ := derive.RefsOf(imgs)
	grey, lab := uint16(0x9000), [3]uint16{0x7000, 0x8001, 0x8002}
	for name, kind := range map[string]pstate.Kind{"grayscale": pstate.Grayscale, "color": pstate.Color} {
		p := &pstate.PresentationState{Kind: kind, Label: "LAYER", References: refs,
			Layers:         []pstate.Layer{{Name: "L", Order: 1, Gray: &grey, CIELab: &lab}},
			DisplayedAreas: []pstate.DisplayedArea{{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT"}}}
		ds, err := p.ToDataset(imgs, equipment())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		back, err := pstate.Read(ds)
		if err != nil || len(back.Layers) != 1 || back.Layers[0].Gray == nil || *back.Layers[0].Gray != grey || back.Layers[0].CIELab == nil || *back.Layers[0].CIELab != lab {
			t.Errorf("%s: layers read back as %+v, %v", name, back, err)
		}
	}
}
