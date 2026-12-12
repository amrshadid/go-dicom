package pstate_test

import (
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// samePixels checks got(x, y) against want(x, y) over got's whole picture,
// of the size given.
func samePixels(t *testing.T, name string, got *image.RGBA, w, h int, want func(x, y int) color.RGBA) {
	t.Helper()
	if b := got.Bounds(); b.Dx() != w || b.Dy() != h {
		t.Fatalf("%s: %dx%d, want %dx%d", name, b.Dx(), b.Dy(), w, h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if g, e := got.RGBAAt(x, y), want(x, y); g != e {
				t.Fatalf("%s: pixel %d,%d is %v, want %v", name, x, y, g, e)
			}
		}
	}
}

// TestDisplayedAreaScaled: the displayed area is scaled by its mode (PS3.3
// C.10.4), larger by repeating pixels and smaller by averaging them, each
// expected picture worked from the picture at the image's size.
func TestDisplayedAreaScaled(t *testing.T) {
	p, _ := plainState(t, 2)
	whole := renderOf(t, p, pstate.RenderOptions{WholeImage: true, NoAnnotations: true})
	at := func(x, y int) color.RGBA { return whole.RGBAAt(x, y) }
	black := color.RGBA{0, 0, 0, 255}
	area := &p.DisplayedAreas[0]

	samePixels(t, "scale to fit, larger", renderOf(t, p, pstate.RenderOptions{Width: 64, Height: 64, NoAnnotations: true}),
		64, 48, func(x, y int) color.RGBA { return at(x/2, y/2) })

	samePixels(t, "scale to fit, smaller", renderOf(t, p, pstate.RenderOptions{Width: 16, Height: 16, NoAnnotations: true}),
		16, 12, func(x, y int) color.RGBA {
			var sum [3]int
			for _, q := range []color.RGBA{at(2*x, 2*y), at(2*x+1, 2*y), at(2*x, 2*y+1), at(2*x+1, 2*y+1)} {
				sum[0], sum[1], sum[2] = sum[0]+int(q.R), sum[1]+int(q.G), sum[2]+int(q.B)
			}
			return color.RGBA{uint8((sum[0] + 2) / 4), uint8((sum[1] + 2) / 4), uint8((sum[2] + 2) / 4), 255}
		})

	area.Mode, area.Magnification = "MAGNIFY", 3
	samePixels(t, "magnify, cut to the box", renderOf(t, p, pstate.RenderOptions{Width: 40, Height: 30, NoAnnotations: true}),
		40, 30, func(x, y int) color.RGBA { return at((x+28)/3, (y+21)/3) })
	samePixels(t, "magnify, no box", renderOf(t, p, pstate.RenderOptions{NoAnnotations: true}),
		96, 72, func(x, y int) color.RGBA { return at(x/3, y/3) })

	area.Mode, area.PixelSpacing = "TRUE SIZE", &[2]float64{0.7, 0.7}
	samePixels(t, "true size", renderOf(t, p, pstate.RenderOptions{DisplayPixelSpacing: &[2]float64{0.35, 0.35}, NoAnnotations: true}),
		64, 48, func(x, y int) color.RGBA { return at(x/2, y/2) })
	var warned []string
	samePixels(t, "true size with no display pitch", renderOf(t, p, pstate.RenderOptions{NoAnnotations: true,
		Warn: func(m string) { warned = append(warned, m) }}), 32, 24, at)
	if len(warned) != 1 || !strings.Contains(warned[0], "SCALE TO FIT") {
		t.Errorf("TRUE SIZE with no display pitch warned %q", warned)
	}

	area.Mode, area.PixelSpacing, area.AspectRatio = "SCALE TO FIT", nil, &[2]int{2, 1}
	samePixels(t, "pixels twice as tall as wide", renderOf(t, p, pstate.RenderOptions{NoAnnotations: true}),
		32, 48, func(x, y int) color.RGBA { return at(x, y/2) })
	p.Rotation = 90
	if b := renderOf(t, p, pstate.RenderOptions{NoAnnotations: true}).Bounds(); b.Dx() != 48 || b.Dy() != 32 {
		t.Errorf("turned, the tall pixels are %v, want 48x32", b)
	}
	p.Rotation, area.AspectRatio = 0, nil

	// An area larger than the image: what is outside is black.
	area.TLHC, area.BRHC = [2]int{-3, -1}, [2]int{36, 26}
	samePixels(t, "outside the image", renderOf(t, p, pstate.RenderOptions{NoAnnotations: true}),
		40, 28, func(x, y int) color.RGBA {
			if x < 4 || y < 2 || x >= 36 || y >= 26 {
				return black
			}
			return at(x-4, y-2)
		})
	// The corners after a turn are the other two of the rectangle.
	area.TLHC, area.BRHC = [2]int{5, 10}, [2]int{20, 3}
	samePixels(t, "corners of a turned area", renderOf(t, p, pstate.RenderOptions{NoAnnotations: true}),
		16, 8, func(x, y int) color.RGBA { return at(x+4, y+2) })
}

// TestAnnotationsFollowTheView is the geometric oracle: a point is mapped by
// hand through the scale, the turn and the flip, and drawn on that pixel
// alone.
func TestAnnotationsFollowTheView(t *testing.T) {
	p, refs := plainState(t, 2)
	white := uint16(0xFFFF)
	p.Layers = []pstate.Layer{{Name: "A", Order: 1, Gray: &white}}
	p.DisplayedAreas[0].Mode, p.DisplayedAreas[0].Magnification = "MAGNIFY", 2
	p.Rotation, p.Flip = 90, true
	plain := *p
	p.Graphics = []pstate.Graphic{
		{Layer: "A", Applies: []derive.InstanceRef{refs[1]}, Units: "PIXEL", Type: "POINT", Points: [][2]float32{{10.25, 7.25}}},
		{Layer: "A", Applies: []derive.InstanceRef{refs[1]}, Units: "DISPLAY", Type: "POINT", Points: [][2]float32{{0.25, 0.75}}},
	}
	want := renderOf(t, &plain, pstate.RenderOptions{})
	got := renderOf(t, p, pstate.RenderOptions{})
	// (10.25, 7.25) magnified 2 is (20.5, 14.5) in the 64x48 picture; turned a
	// quarter clockwise (48 - 14.5, 20.5) = (33.5, 20.5) in a 48x64 one;
	// flipped (48 - 33.5, 20.5) = (14.5, 20.5): pixel (14, 20). DISPLAY (0.25,
	// 0.75) of 48x64 is (12, 48).
	var diff []image.Point
	b := got.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			if got.RGBAAt(x, y) != want.RGBAAt(x, y) {
				diff = append(diff, image.Pt(x, y))
			}
		}
	}
	if len(diff) != 2 || diff[0] != image.Pt(14, 20) || diff[1] != image.Pt(12, 48) {
		t.Errorf("the points are drawn on %v, want (14,20) and (12,48)", diff)
	}
}

// overlayImage adds overlay planes to an image: group 6000 with a cross
// and 6002 with its top left pixel.
func overlayImage(t *testing.T, img *dataset.Dataset) {
	t.Helper()
	for _, g := range []uint16{0x6000, 0x6002} {
		bits := make([]byte, rows*columns/8)
		for r := 0; r < rows; r++ {
			for c := 0; c < columns; c++ {
				if (g == 0x6000 && (r == 10 || c == 12)) || (g == 0x6002 && r == 0 && c == 0) {
					i := r*columns + c
					bits[i/8] |= 1 << (i % 8)
				}
			}
		}
		testseries.Set(t, img, tag.New(g, 0x0010), dataelem.US, uint16(rows))
		testseries.Set(t, img, tag.New(g, 0x0011), dataelem.US, uint16(columns))
		testseries.Set(t, img, tag.New(g, 0x0040), dataelem.CS, "G")
		testseries.Set(t, img, tag.New(g, 0x0050), dataelem.SS, []int{1, 1})
		testseries.Set(t, img, tag.New(g, 0x0100), dataelem.US, uint16(1))
		testseries.Set(t, img, tag.New(g, 0x0102), dataelem.US, uint16(0))
		testseries.Set(t, img, tag.New(g, 0x3000), dataelem.OW, bits)
	}
}

// TestOverlayActivation: the overlays a state activates are drawn in their
// layer's color, those it does not are not (PS3.3 C.11.7), and an overlay
// the state holds is drawn from the state; written and read back, the
// activation is the same.
func TestOverlayActivation(t *testing.T) {
	imgs := ctImages(t, 2)
	overlayImage(t, imgs[1])
	p := basicGSPS(t, imgs)
	p.Graphics, p.Texts = nil, nil
	white := uint16(0xFFFF)
	p.Layers = []pstate.Layer{{Name: "OVL", Order: 1, Gray: &white}}
	plain := *p
	p.Overlays = []pstate.OverlayActivation{{Group: 0x6000, Layer: "OVL"}}
	base, err := pstate.Render(&plain, imgs[1], 1, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := pstate.Render(p, imgs[1], 1, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	for r := 0; r < rows; r++ {
		for c := 0; c < columns; c++ {
			want := base.RGBAAt(c, r)
			if r == 10 || c == 12 {
				want = color.RGBA{255, 255, 255, 255}
			}
			if g := got.RGBAAt(c, r); g != want {
				t.Fatalf("pixel %d,%d is %v, want %v", c, r, g, want)
			}
		}
	}

	// Held by the state: a plane of 2x2 at row 3, column 5.
	p.Overlays = []pstate.OverlayActivation{{Group: 0x6004, Layer: "OVL", Origin: [2]int{3, 5},
		Plane: &pstate.Bitmap{Rows: 2, Columns: 2, Bits: []bool{true, false, false, true}}}}
	ds, err := p.ToDataset(imgs, equipment())
	if err != nil {
		t.Fatal(err)
	}
	read, err := pstate.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Overlays) != 1 || read.Overlays[0].Group != 0x6004 || read.Overlays[0].Layer != "OVL" ||
		read.Overlays[0].Origin != [2]int{3, 5} || read.Overlays[0].Plane == nil || len(read.Overlays[0].Plane.Bits) != 4 {
		t.Fatalf("read back: %+v", read.Overlays)
	}
	for _, tg := range read.Unmodeled {
		if tg.Group() == 0x6004 {
			t.Errorf("%v is left unmodeled", tg)
		}
	}
	got, err = pstate.Render(read, imgs[1], 1, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []image.Point{{4, 2}, {5, 3}} {
		if c := got.RGBAAt(q.X, q.Y); c != (color.RGBA{255, 255, 255, 255}) {
			t.Errorf("the state's overlay is not at %v: %v", q, c)
		}
	}
	if got.RGBAAt(5, 2) != base.RGBAAt(5, 2) || got.RGBAAt(12, 0) != base.RGBAAt(12, 0) {
		t.Errorf("drawn where the state's overlay has no bit, or the image's unactivated one")
	}

	// An activation of a layer the state has not, or of the bitmap
	// shutter's group, is not written.
	bad := *p
	bad.Overlays = []pstate.OverlayActivation{{Group: 0x6000, Layer: "NONE"}}
	if _, err := bad.ToDataset(imgs, equipment()); err == nil {
		t.Error("an overlay on a layer the state has not was written")
	}
	bad.Overlays = []pstate.OverlayActivation{{Group: 0x6000, Layer: "OVL"}}
	bad.Shutter = &pstate.Shutter{Bitmap: &pstate.Bitmap{Rows: 1, Columns: 1, Bits: []bool{true}}}
	if _, err := bad.ToDataset(imgs, equipment()); err == nil {
		t.Error("an overlay in the bitmap shutter's group was written")
	}
}

// multiFrame is a CT image made into one of frames frames, frame k (from
// 1) holding 100k + 10 row + column.
func multiFrame(t *testing.T, frames int) *dataset.Dataset {
	t.Helper()
	img := ctImages(t, 1)[0]
	px := make([]byte, 0, frames*rows*columns*2)
	for k := 1; k <= frames; k++ {
		for r := 0; r < rows; r++ {
			for c := 0; c < columns; c++ {
				v := 100*k + 10*r + c
				px = append(px, byte(v), byte(v>>8))
			}
		}
	}
	testseries.Set(t, img, tag.New(0x7FE0, 0x0010), dataelem.OW, px)
	testseries.Set(t, img, tag.New(0x0028, 0x0008), dataelem.IS, frames)
	testseries.Set(t, img, tag.New(0x0028, 0x1052), dataelem.DS, "0")
	return img
}

// TestXAStateAndVariableModality: an XA/XRF state subtracts its mask and
// shows each frame through its frame shutter; a Variable Modality LUT
// state's item for the image replaces the Modality LUT. Each is checked
// against the picture the dataset renderer makes of the same values.
func TestXAStateAndVariableModality(t *testing.T) {
	img := multiFrame(t, 4)
	refs, err := derive.RefsOf([]*dataset.Dataset{img})
	if err != nil {
		t.Fatal(err)
	}
	zero := uint16(0)
	p := &pstate.PresentationState{Kind: pstate.XAXRF, References: refs,
		VOIs:  []pstate.VOI{{Window: &pstate.Window{Center: 300, Width: 600}}},
		Masks: []pstate.Mask{{Operation: "AVG_SUB", MaskFrames: []int{1}, FrameRange: []int{2, 4}, TIDOffset: 1}},
		FrameShutters: []pstate.FrameShutter{{Applies: []derive.InstanceRef{{SOPInstanceUID: refs[0].SOPInstanceUID, Frames: []int{3}}},
			Shutter: pstate.Shutter{Rect: &[4]int{2, 10, 2, 10}, Value: &zero}}},
	}
	for frame := 1; frame <= 4; frame++ {
		got, err := pstate.Render(p, img, frame, pstate.RenderOptions{WholeImage: true})
		if err != nil {
			t.Fatal(err)
		}
		opts := &dataset.RenderOptions{Window: &dataset.Window{Center: 300, Width: 600}}
		if frame > 1 {
			opts.Subtraction = []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}}}
		}
		want, err := img.RenderFrame(frame-1, opts)
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, "xa frame", got, columns, rows, func(x, y int) color.RGBA {
			if frame == 3 && (x < 1 || x > 9 || y < 1 || y > 9) {
				return color.RGBA{0, 0, 0, 255}
			}
			g := want.(*image.Gray).GrayAt(x, y).Y
			return color.RGBA{g, g, g, 255}
		})
	}

	// A Pixel Intensity Relationship LUT of 2x + 7 in place of the image's
	// rescale of slope 1: the difference is the one a slope of 2 makes.
	table := make([]uint16, 4096)
	for x := range table {
		table[x] = uint16(2*x + 7)
	}
	p.Masks[0].IntensityLUTs = []pstate.IntensityLUT{{FrameRange: []int{1, 4}, Function: "TO_LOG", LUT: &pstate.LUT{Bits: 16, Data: table}}}
	p.FrameShutters = nil
	doubled := img.Clone()
	testseries.Set(t, doubled, tag.New(0x0028, 0x1053), dataelem.DS, "2")
	for frame := 2; frame <= 4; frame++ {
		got, err := pstate.Render(p, img, frame, pstate.RenderOptions{WholeImage: true})
		if err != nil {
			t.Fatal(err)
		}
		want, err := doubled.RenderFrame(frame-1, &dataset.RenderOptions{Window: &dataset.Window{Center: 300, Width: 600},
			Subtraction: []dataset.MaskSubtraction{{Operation: "AVG_SUB", MaskFrames: []int{1}}}})
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, "intensity LUT", got, columns, rows, func(x, y int) color.RGBA {
			g := want.(*image.Gray).GrayAt(x, y).Y
			return color.RGBA{g, g, g, 255}
		})
	}

	v := &pstate.PresentationState{Kind: pstate.VariableModalityLUT, References: refs,
		VOIs: []pstate.VOI{{Window: &pstate.Window{Center: 0, Width: 600}}},
		VariableModality: []pstate.VariableModality{
			{Applies: []derive.InstanceRef{{SOPInstanceUID: refs[0].SOPInstanceUID, Frames: []int{2}}},
				ModalityLUT: pstate.ModalityLUT{Rescale: true, Slope: 1, Intercept: -300}},
			{ModalityLUT: pstate.ModalityLUT{Rescale: true, Slope: 1, Intercept: -100}},
		}}
	for frame, intercept := range map[int]string{1: "-100", 2: "-300"} {
		got, err := pstate.Render(v, img, frame, pstate.RenderOptions{WholeImage: true})
		if err != nil {
			t.Fatal(err)
		}
		ref := img.Clone()
		testseries.Set(t, ref, tag.New(0x0028, 0x1052), dataelem.DS, intercept)
		want, err := ref.RenderFrame(frame-1, &dataset.RenderOptions{Window: &dataset.Window{Center: 0, Width: 600}})
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, "variable modality", got, columns, rows, func(x, y int) color.RGBA {
			g := want.(*image.Gray).GrayAt(x, y).Y
			return color.RGBA{g, g, g, 255}
		})
	}
}

// TestRenderRefusesByName: what Render does not apply is refused, named.
func TestRenderRefusesByName(t *testing.T) {
	p, _ := plainState(t, 2)
	imgs := ctImages(t, 2)
	for name, c := range map[string]struct {
		mutate func(p *pstate.PresentationState)
		says   string
	}{
		"blending": {func(p *pstate.PresentationState) { p.Kind = pstate.Blending }, "C.11.14"},
		"rotation": {func(p *pstate.PresentationState) { p.Rotation = 45 }, "Image Rotation"},
		"intensity LUT with no table": {func(p *pstate.PresentationState) {
			p.Masks = []pstate.Mask{{Operation: "TID", IntensityLUTs: []pstate.IntensityLUT{{FrameRange: []int{1, 1}, Function: "TO_LOG"}}}}
		}, "Pixel Intensity"},
		"a shape of no edition": {func(p *pstate.PresentationState) { p.PresentationLUT = &pstate.PresentationLUT{Shape: "LOG OD"} }, "LOG OD"},
		"a magnified 4G": {func(p *pstate.PresentationState) {
			p.DisplayedAreas[0].Mode = "MAGNIFY"
			p.DisplayedAreas[0].Magnification = 1e4
		}, "more than"},
	} {
		q := *p
		q.DisplayedAreas = append([]pstate.DisplayedArea(nil), p.DisplayedAreas...)
		c.mutate(&q)
		_, err := pstate.Render(&q, imgs[1], 1, pstate.RenderOptions{})
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// LIN OD on an image without densities is drawn as IDENTITY, and Warn
	// is told.
	q := *p
	q.PresentationLUT = &pstate.PresentationLUT{Shape: "LIN OD"}
	var warned []string
	got, err := pstate.Render(&q, imgs[1], 1, pstate.RenderOptions{WholeImage: true, Warn: func(m string) { warned = append(warned, m) }})
	if err != nil {
		t.Fatal(err)
	}
	q.PresentationLUT = &pstate.PresentationLUT{Shape: "IDENTITY"}
	want, err := pstate.Render(&q, imgs[1], 1, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "LIN OD") || !reflect.DeepEqual(got, want) {
		t.Errorf("LIN OD with no densities: warned %q, same picture as IDENTITY %v", warned, reflect.DeepEqual(got, want))
	}
}

// TestFindAndApplies: the states that refer to an image are found, and a
// state that names frames applies to those alone.
func TestFindAndApplies(t *testing.T) {
	imgs := ctImages(t, 3)
	refs, _ := derive.RefsOf(imgs)
	a := &pstate.PresentationState{References: refs[:1]}
	b := &pstate.PresentationState{References: []derive.InstanceRef{{SOPInstanceUID: refs[1].SOPInstanceUID, Frames: []int{2}}}}
	if got := pstate.Find([]*pstate.PresentationState{a, b, nil}, imgs[1]); len(got) != 1 || got[0] != b {
		t.Errorf("Find: %v", got)
	}
	if got := pstate.Find([]*pstate.PresentationState{a, b}, imgs[2]); len(got) != 0 {
		t.Errorf("Find of an image no state names: %v", got)
	}
	if b.Applies(refs[1].SOPInstanceUID, 1) || !b.Applies(refs[1].SOPInstanceUID, 2) {
		t.Error("Applies does not follow the frames named")
	}
	if got := b.Frames(refs[1].SOPInstanceUID, 3); len(got) != 1 || got[0] != 2 {
		t.Errorf("Frames: %v", got)
	}
}

// rgbImage is a CT image made into an 8-bit RGB one of colored ramps.
func rgbImage(t *testing.T) *dataset.Dataset {
	t.Helper()
	img := ctImages(t, 1)[0]
	px := make([]byte, 0, rows*columns*3)
	for r := 0; r < rows; r++ {
		for c := 0; c < columns; c++ {
			px = append(px, byte(8*c), byte(10*r), byte(200-5*c))
		}
	}
	for el, v := range map[uint16]uint16{0x0002: 3, 0x0006: 0, 0x0100: 8, 0x0101: 8, 0x0102: 7, 0x0103: 0} {
		testseries.Set(t, img, tag.New(0x0028, el), dataelem.US, v)
	}
	testseries.Set(t, img, tag.New(0x0028, 0x0004), dataelem.CS, "RGB")
	img.Remove(tag.New(0x0028, 0x1052))
	img.Remove(tag.New(0x0028, 0x1053))
	testseries.Set(t, img, tag.New(0x7FE0, 0x0010), dataelem.OB, px)
	return img
}

// TestColorStateAppliesItsProfile: a color state's ICC profile (PS3.3
// C.11.15) is the image's color space, converted into the one asked for, as
// RenderFrame converts it with the same profile; a pseudo-color state's
// palette is converted from its profile.
func TestColorStateAppliesItsProfile(t *testing.T) {
	img := rgbImage(t)
	refs, err := derive.RefsOf([]*dataset.Dataset{img})
	if err != nil {
		t.Fatal(err)
	}
	adobe := icc.Builtin(icc.AdobeRGB, false)
	p := &pstate.PresentationState{Kind: pstate.Color, References: refs, ICCProfile: adobe}
	for _, space := range []dataset.RenderColorSpace{"", dataset.RenderDisplayP3} {
		got, err := pstate.Render(p, img, 1, pstate.RenderOptions{WholeImage: true, ColorSpace: space})
		if err != nil {
			t.Fatal(err)
		}
		into := space
		if into == "" {
			into = dataset.RenderSRGB
		}
		want, err := img.RenderFrame(0, &dataset.RenderOptions{ColorSpace: into, ICCProfile: adobe})
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, "color state into "+string(into), got, columns, rows, func(x, y int) color.RGBA {
			c := want.(*image.NRGBA).NRGBAAt(x, y)
			return color.RGBA{c.R, c.G, c.B, 255}
		})
		if got.RGBAAt(5, 5) == (color.RGBA{40, 50, 175, 255}) {
			t.Errorf("into %s the Adobe RGB colors are left as they are", into)
		}
	}

	ramp := pstate.LUT{Bits: 16, Data: make([]uint16, 256)}
	for i := range ramp.Data {
		ramp.Data[i] = uint16(i * 257)
	}
	gray := ctImages(t, 2)
	grefs, _ := derive.RefsOf(gray)
	pc := &pstate.PresentationState{Kind: pstate.PseudoColor, References: grefs,
		VOIs:    []pstate.VOI{{Window: &pstate.Window{Center: 400, Width: 1000}}},
		Palette: &pstate.Palette{Red: ramp, Green: pstate.LUT{Bits: 16, Data: make([]uint16, 256)}, Blue: ramp}}
	asIs, err := pstate.Render(pc, gray[0], 1, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	pc.ICCProfile = adobe
	managed, err := pstate.Render(pc, gray[0], 1, pstate.RenderOptions{WholeImage: true})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := icc.Parse(adobe)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := icc.NewTransform(profile, icc.SRGB, false)
	if err != nil {
		t.Fatal(err)
	}
	samePixels(t, "pseudo-color from Adobe RGB", managed, columns, rows, func(x, y int) color.RGBA {
		c := asIs.RGBAAt(x, y)
		px := []byte{c.R, c.G, c.B}
		tr.RGB(px)
		return color.RGBA{px[0], px[1], px[2], 255}
	})
}
