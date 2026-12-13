package pstate

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/draw"
	"github.com/amrshadid/go-dicom/tag"
)

// view is how the picture of a frame becomes the picture shown (PS3.4
// N.2): the displayed area cut from it, scaled, turned, flipped and cut to
// the box. It maps a point of the image's pixel grid onto the picture
// shown, so annotations are drawn after the scaling, at the display's
// resolution.
type view struct {
	// area is the displayed area in the image's pixels counted from 0; it
	// may reach outside the image.
	area image.Rectangle
	// w and h are the size of the area scaled, before it is turned.
	w, h int
	// turns are quarter turns clockwise, then flip the horizontal flip.
	turns int
	flip  bool
	// cut is the part of the turned and flipped picture shown.
	cut image.Rectangle
}

// viewOf works out the view of the frame from its displayed area and the
// options (PS3.3 C.10.4).
func (p *PresentationState) viewOf(bounds image.Rectangle, instance string, frame int, opts *RenderOptions, warn func(string)) (*view, error) {
	v := &view{area: bounds, turns: p.Rotation / 90 % 4, flip: p.Flip}
	var a *DisplayedArea
	if !opts.WholeImage {
		a = p.areaFor(instance, frame)
	}
	if a != nil && a.TLHC != [2]int{} && a.BRHC != [2]int{} {
		// The corners name the pixels that are top left and bottom right
		// after the turn and flip, in the grid before them: the area is the
		// rectangle between them, whichever is which.
		x0, x1 := min(a.TLHC[0], a.BRHC[0]), max(a.TLHC[0], a.BRHC[0])
		y0, y1 := min(a.TLHC[1], a.BRHC[1]), max(a.TLHC[1], a.BRHC[1])
		v.area = image.Rect(x0-1, y0-1, x1, y1)
	}
	aw, ah := float64(v.area.Dx()), float64(v.area.Dy())
	// ratio is the height of a pixel over its width.
	ratio, mode := 1.0, ""
	if a != nil {
		mode = strings.ToUpper(strings.TrimSpace(a.Mode))
		if s := a.PixelSpacing; s != nil && s[0] > 0 && s[1] > 0 {
			ratio = s[0] / s[1]
		} else if r := a.AspectRatio; r != nil && r[0] > 0 && r[1] > 0 {
			ratio = float64(r[0]) / float64(r[1])
		}
	}
	boxW, boxH := opts.Width, opts.Height
	if boxW < 0 || boxH < 0 {
		return nil, fmt.Errorf("pstate: a box of %dx%d", boxW, boxH)
	}
	box := boxW > 0 && boxH > 0
	// The box in the image's axes, before the turn.
	imgBoxW, imgBoxH := boxW, boxH
	if v.turns%2 == 1 {
		imgBoxW, imgBoxH = boxH, boxW
	}
	sx, sy := 1.0, ratio
	fit := true
	switch mode {
	case "TRUE SIZE":
		d := opts.DisplayPixelSpacing
		switch {
		case a.PixelSpacing == nil || !(a.PixelSpacing[0] > 0 && a.PixelSpacing[1] > 0):
			warn("TRUE SIZE with no Presentation Pixel Spacing; shown as SCALE TO FIT")
		case d == nil || !(d[0] > 0 && d[1] > 0):
			warn("TRUE SIZE needs the size of a display pixel (DisplayPixelSpacing); shown as SCALE TO FIT")
		default:
			// The display's column spacing is along the image's columns,
			// unless a quarter turn puts them along the display's rows.
			dRow, dColumn := d[0], d[1]
			if v.turns%2 == 1 {
				dRow, dColumn = dColumn, dRow
			}
			sx, sy = a.PixelSpacing[1]/dColumn, a.PixelSpacing[0]/dRow
			fit = false
		}
	case "MAGNIFY":
		m := a.Magnification
		if !(m > 0) || math.IsInf(m, 0) {
			warn("MAGNIFY with no Presentation Pixel Magnification Ratio; shown at a ratio of 1")
			m = 1
		}
		sx, sy = m, m*ratio
		fit = false
	case "SCALE TO FIT", "":
	default:
		warn(fmt.Sprintf("Presentation Size Mode %q; shown as SCALE TO FIT", a.Mode))
	}
	if fit && box && aw > 0 && ah > 0 {
		k := math.Min(float64(imgBoxW)/(aw*sx), float64(imgBoxH)/(ah*sy))
		sx, sy = sx*k, sy*k
	}
	w, h := math.Round(aw*sx), math.Round(ah*sy)
	if !(w*h <= maxRenderPixels) {
		return nil, fmt.Errorf("pstate: the displayed area scaled is %.0fx%.0f pixels, more than %d", w, h, maxRenderPixels)
	}
	v.w, v.h = max(int(w), 1), max(int(h), 1)
	rw, rh := v.w, v.h
	if v.turns%2 == 1 {
		rw, rh = rh, rw
	}
	v.cut = image.Rect(0, 0, rw, rh)
	if box && (rw > boxW || rh > boxH) {
		cx, cy := max(0, (rw-boxW)/2), max(0, (rh-boxH)/2)
		v.cut = image.Rect(cx, cy, cx+min(rw, boxW), cy+min(rh, boxH))
	}
	return v, nil
}

// show makes the picture shown from the picture of the frame.
func (v *view) show(pic *image.RGBA) *image.RGBA {
	// The area, black where it is outside the image.
	out := image.NewRGBA(image.Rect(0, 0, v.area.Dx(), v.area.Dy()))
	for i := 3; i < len(out.Pix); i += 4 {
		out.Pix[i] = 255
	}
	inside := v.area.Intersect(pic.Bounds())
	for y := inside.Min.Y; y < inside.Max.Y; y++ {
		copy(out.Pix[out.PixOffset(inside.Min.X-v.area.Min.X, y-v.area.Min.Y):],
			pic.Pix[pic.PixOffset(inside.Min.X, y):pic.PixOffset(inside.Max.X, y)])
	}
	if v.w != out.Rect.Dx() || v.h != out.Rect.Dy() {
		// Every pixel is opaque, so the NRGBA Resize makes is the RGBA.
		scaled := draw.Resize(out, v.w, v.h).(*image.NRGBA)
		out = &image.RGBA{Pix: scaled.Pix, Stride: scaled.Stride, Rect: scaled.Rect}
	}
	for range v.turns {
		out = rotate90(out)
	}
	if v.flip {
		out = flipHorizontal(out)
	}
	if v.cut != out.Bounds() {
		cut := image.NewRGBA(image.Rect(0, 0, v.cut.Dx(), v.cut.Dy()))
		for y := 0; y < v.cut.Dy(); y++ {
			copy(cut.Pix[cut.PixOffset(0, y):], out.Pix[out.PixOffset(v.cut.Min.X, v.cut.Min.Y+y):out.PixOffset(v.cut.Max.X, v.cut.Min.Y+y)])
		}
		out = cut
	}
	return out
}

// pixel maps a point of the image's pixel grid (PIXEL units: 0, 0 the top
// left corner of the top left pixel) onto the picture shown.
func (v *view) pixel(x, y float64) (float64, float64) {
	u := (x - float64(v.area.Min.X)) * float64(v.w) / float64(max(v.area.Dx(), 1))
	t := (y - float64(v.area.Min.Y)) * float64(v.h) / float64(max(v.area.Dy(), 1))
	w, h := float64(v.w), float64(v.h)
	for range v.turns {
		u, t = h-t, u
		w, h = h, w
	}
	if v.flip {
		u = w - u
	}
	return u - float64(v.cut.Min.X), t - float64(v.cut.Min.Y)
}

// display maps a point in DISPLAY units, fractions of the displayed area as
// it is shown, onto the picture shown.
func (v *view) display(x, y float64) (float64, float64) {
	w, h := float64(v.w), float64(v.h)
	if v.turns%2 == 1 {
		w, h = h, w
	}
	return x*w - float64(v.cut.Min.X), y*h - float64(v.cut.Min.Y)
}

var (
	tagPerFrameGroups   = tag.New(0x5200, 0x9230)
	tagSharedGroups     = tag.New(0x5200, 0x9229)
	tagPlanePosSlideSeq = tag.New(0x0048, 0x021A)
	tagMatrixColumn     = tag.New(0x0048, 0x021E)
	tagMatrixRow        = tag.New(0x0048, 0x021F)
)

// matrixOrigin is where frame (from 1) of a tiled image starts in its
// Total Pixel Matrix, as pixel corners from 0 (PS3.3 C.8.12.6.1: Column and
// Row Position In Total Image Pixel Matrix, from 1); 0, 0 for an image that
// is not tiled, whose MATRIX units are its PIXEL units.
func matrixOrigin(img *dataset.Dataset, frame int) (float64, float64) {
	for _, group := range []struct {
		t tag.Tag
		n int
	}{{tagPerFrameGroups, frame - 1}, {tagSharedGroups, 0}} {
		items := img.Items(group.t)
		if group.n < 0 || group.n >= len(items) {
			continue
		}
		pos := items[group.n].Items(tagPlanePosSlideSeq)
		if len(pos) == 0 {
			continue
		}
		c, r := pos[0].Ints(tagMatrixColumn), pos[0].Ints(tagMatrixRow)
		if len(c) == 1 && len(r) == 1 {
			return float64(c[0] - 1), float64(r[0] - 1)
		}
	}
	return 0, 0
}

// drawAnnotations draws the graphics and texts that apply to the frame on
// the picture shown, in the order of their layers.
func (p *PresentationState) drawAnnotations(img *image.RGBA, src *dataset.Dataset, instance string, frame int,
	layers map[string]layerColor, v *view) {
	mx, my := matrixOrigin(src, frame)
	mapper := func(units string) func(x, y float32) (float64, float64) {
		switch units {
		case "PIXEL":
			return func(x, y float32) (float64, float64) { return v.pixel(float64(x), float64(y)) }
		case "MATRIX":
			return func(x, y float32) (float64, float64) { return v.pixel(float64(x)-mx, float64(y)-my) }
		case "DISPLAY":
			return func(x, y float32) (float64, float64) { return v.display(float64(x), float64(y)) }
		}
		return nil
	}
	type item struct {
		order int
		draw  func()
	}
	var todo []item
	for _, g := range p.Graphics {
		pt := mapper(g.Units)
		if pt == nil || !applies(g.Applies, instance, frame) {
			continue
		}
		g := g
		lc := layers[g.Layer]
		todo = append(todo, item{lc.order, func() {
			pts := make([][2]float64, len(g.Points))
			for i, q := range g.Points {
				pts[i][0], pts[i][1] = pt(q[0], q[1])
			}
			drawGraphic(img, g.Type, pts, g.Filled, lc.rgba)
		}})
	}
	for _, t := range p.Texts {
		if !applies(t.Applies, instance, frame) {
			continue
		}
		t := t
		box, anchor := mapper(t.BoxUnits), mapper(t.AnchorUnits)
		if (t.Box != nil && box == nil) || (t.Box == nil && (t.Anchor == nil || anchor == nil)) {
			continue
		}
		lc := layers[t.Layer]
		todo = append(todo, item{lc.order, func() { drawText(img, &t, box, anchor, lc.rgba) }})
	}
	slices.SortStableFunc(todo, func(a, b item) int { return a.order - b.order })
	for _, it := range todo {
		it.draw()
	}
}

// drawOverlays draws the overlays the state activates (C.11.7) on the
// picture of the frame, in their layers' colors and order: a set bit is a
// pixel of the color.
func (p *PresentationState) drawOverlays(pic *image.RGBA, img *dataset.Dataset, frame int, layers map[string]layerColor,
	warn func(string)) error {
	if len(p.Overlays) == 0 {
		return nil
	}
	var own []dataset.Overlay
	list := slices.Clone(p.Overlays)
	slices.SortStableFunc(list, func(a, b OverlayActivation) int { return layers[a.Layer].order - layers[b.Layer].order })
	for _, a := range list {
		c := color.RGBA{255, 255, 255, 255}
		if lc, ok := layers[a.Layer]; ok {
			c = lc.rgba
		}
		set := func(x, y int) {
			if image.Pt(x, y).In(pic.Rect) {
				pic.SetRGBA(x, y, c)
			}
		}
		if b := a.Plane; b != nil {
			for r := 0; r < b.Rows; r++ {
				for k := 0; k < b.Columns; k++ {
					if b.Bits[r*b.Columns+k] {
						set(a.Origin[1]-1+k, a.Origin[0]-1+r)
					}
				}
			}
			continue
		}
		if own == nil {
			var err error
			if own, err = img.Overlays(); err != nil {
				return fmt.Errorf("pstate: the image's overlays: %w", err)
			}
		}
		i := slices.IndexFunc(own, func(o dataset.Overlay) bool { return o.Group == a.Group })
		if i < 0 {
			warn(fmt.Sprintf("the state activates overlay %04X, which neither it nor the image has", a.Group))
			continue
		}
		plane, ok, err := img.OverlayPlane(own[i], frame-1)
		if err != nil {
			return fmt.Errorf("pstate: overlay %04X of the image: %w", a.Group, err)
		}
		if !ok {
			continue
		}
		b := plane.Rect
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if plane.AlphaAt(x, y).A != 0 {
					set(x, y)
				}
			}
		}
	}
	return nil
}
