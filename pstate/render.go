package pstate

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

// RenderOptions are what Render can be told.
type RenderOptions struct {
	// NoAnnotations leaves out the graphic and text annotations.
	NoAnnotations bool
	// WholeImage renders the whole image at its own size and applies neither
	// the displayed area nor DISPLAY-unit annotations: the picture DCMTK's
	// dcmp2pgm writes, with the shutter, flip and rotation applied.
	WholeImage bool
}

// Render applies a presentation state to one frame of an image, counted from 1,
// and returns what is to be shown at the image's own resolution:
//
//  1. the Modality LUT, VOI LUT and Presentation LUT of the state replace the
//     image's own, and the image goes through the pipeline of
//     [dataset.Dataset.RenderFrame] (a pseudo-color state then colors the
//     result with its palette);
//  2. the shutter shows only the part of the image inside it and the rest as
//     the shutter's value;
//  3. PIXEL-unit annotations are drawn, in the image's pixel grid;
//  4. the image is cut to the displayed area that applies to it, the area's
//     corners being pixel numbers of the image before the flip and rotation;
//  5. the rotation clockwise, then the flip (the order DCMTK applies them in);
//  6. DISPLAY-unit annotations are drawn, as fractions of the displayed area
//     as it is shown.
//
// The displayed area is not scaled: SCALE TO FIT, TRUE SIZE and MAGNIFY say how
// to fit a screen, and what a screen is is the caller's to say. The text of
// annotations is drawn in a 5x7 font of capital letters and digits; lower case
// is drawn as capitals. INTERPOLATED graphics are drawn as polylines, and
// MATRIX units are not drawn.
//
// The image must be one the state refers to (and the frame one it names, when it
// names frames).
func Render(ps *PresentationState, img *dataset.Dataset, frame int, opts RenderOptions) (*image.RGBA, error) {
	if ps == nil || img == nil {
		return nil, errors.New("pstate: no presentation state or image")
	}
	instance := img.TextOrEmpty(tagSOPInstance)
	if !ps.refers(instance, frame) {
		return nil, fmt.Errorf("pstate: the state does not refer to frame %d of %s", frame, instance)
	}
	gray, err := ps.pipeline(img, instance, frame)
	if err != nil {
		return nil, err
	}
	// The shutter, on the picture as 8-bit samples.
	if ps.Shutter != nil {
		ps.Shutter.apply(gray)
	}
	out := image.NewRGBA(gray.Bounds())
	for y := 0; y < out.Bounds().Dy(); y++ {
		for x := 0; x < out.Bounds().Dx(); x++ {
			out.SetRGBA(x, y, gray.at(x, y))
		}
	}
	layers := ps.layerColors()
	if !opts.NoAnnotations {
		ps.drawAnnotations(out, instance, frame, "PIXEL", layers, 0, 0)
	}
	if !opts.WholeImage {
		if a := ps.areaFor(instance, frame); a != nil {
			out = crop(out, a)
		}
	}
	for i := 0; i < ps.Rotation/90; i++ {
		out = rotate90(out)
	}
	if ps.Flip {
		out = flipHorizontal(out)
	}
	if !opts.NoAnnotations && !opts.WholeImage {
		ps.drawAnnotations(out, instance, frame, "DISPLAY", layers, out.Bounds().Dx(), out.Bounds().Dy())
	}
	return out, nil
}

// refers says whether the state is for the frame of the instance.
func (p *PresentationState) refers(instance string, frame int) bool {
	if len(p.References) == 0 {
		return true
	}
	for _, r := range p.References {
		if r.SOPInstanceUID == instance {
			return len(r.Frames) == 0 || slices.Contains(r.Frames, frame)
		}
	}
	return false
}

// applies says whether an item that names images is for the frame of the
// instance; an item naming none is for every image of the state.
func applies(list []derive.InstanceRef, instance string, frame int) bool {
	if len(list) == 0 {
		return true
	}
	for _, r := range list {
		if r.SOPInstanceUID == instance && (len(r.Frames) == 0 || slices.Contains(r.Frames, frame)) {
			return true
		}
	}
	return false
}

// named says an item names the instance (and frame) itself, and so beats an
// item for all.
func named(list []derive.InstanceRef, instance string, frame int) bool {
	return len(list) > 0 && applies(list, instance, frame)
}

func (p *PresentationState) voiFor(instance string, frame int) *VOI {
	var general *VOI
	for i := range p.VOIs {
		v := &p.VOIs[i]
		if named(v.Applies, instance, frame) {
			return v
		}
		if len(v.Applies) == 0 && general == nil {
			general = v
		}
	}
	return general
}

func (p *PresentationState) areaFor(instance string, frame int) *DisplayedArea {
	var general *DisplayedArea
	for i := range p.DisplayedAreas {
		a := &p.DisplayedAreas[i]
		if named(a.Applies, instance, frame) {
			return a
		}
		if len(a.Applies) == 0 && general == nil {
			general = a
		}
	}
	return general
}

// samples is a rendered picture: the gray or color of each pixel.
type samples struct {
	rect  image.Rectangle
	gray  *image.Gray
	color image.Image
}

func (s *samples) Bounds() image.Rectangle { return s.rect }

func (s *samples) at(x, y int) color.RGBA {
	if s.gray != nil {
		g := s.gray.GrayAt(x, y).Y
		return color.RGBA{g, g, g, 255}
	}
	r, g, b, _ := s.color.At(x, y).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
}

// pipeline renders the frame with the state's LUTs in place of the image's.
func (p *PresentationState) pipeline(img *dataset.Dataset, instance string, frame int) (*samples, error) {
	work := img
	ropts := &dataset.RenderOptions{}
	if p.Kind != Color {
		work = img.Clone()
		if m := p.ModalityLUT; m != nil {
			for _, t := range []tag.Tag{tagModalityLUTSeq, tagRescaleIntercept, tagRescaleSlope, tagRescaleType} {
				work.Remove(t)
			}
			w := &writer{ds: work}
			w.modality(work, m)
			if w.err != nil {
				return nil, w.err
			}
		}
		if v := p.voiFor(instance, frame); v != nil {
			work.Remove(tagVOILUTSeq)
			work.Remove(tagWindowCenter)
			work.Remove(tagWindowWidth)
			work.Remove(tagVOIFunction)
			switch {
			case v.Window != nil:
				ropts.Window = &dataset.Window{Center: v.Window.Center, Width: v.Window.Width, Function: v.Window.Function}
			case v.LUT != nil:
				w := &writer{ds: work}
				w.checkLUT(v.LUT, "VOI LUT")
				w.seq(work, tagVOILUTSeq, lutItems(w, v.LUT, 0))
				if w.err != nil {
					return nil, w.err
				}
			}
		}
		if pl := p.PresentationLUT; pl != nil {
			work.Remove(tagPresLUTSeq)
			work.Remove(tagPresLUTShape)
			w := &writer{ds: work}
			switch {
			case pl.LUT != nil:
				w.checkLUT(pl.LUT, "Presentation LUT")
				w.seq(work, tagPresLUTSeq, lutItems(w, pl.LUT, 0))
			case pl.Shape != "":
				w.set(work, tagPresLUTShape, dataelem.CS, pl.Shape)
			}
			if w.err != nil {
				return nil, w.err
			}
		}
	}
	im, err := work.RenderFrame(frame-1, ropts)
	if err != nil {
		return nil, err
	}
	s := &samples{rect: im.Bounds()}
	switch v := im.(type) {
	case *image.Gray:
		s.gray = v
	default:
		s.color = im
	}
	if p.Kind == PseudoColor && p.Palette != nil && s.gray != nil {
		return p.colorize(s)
	}
	return s, nil
}

// colorize puts the gray of the rendering through the palette: the value 0 to
// 255 is the position along the table.
func (p *PresentationState) colorize(s *samples) (*samples, error) {
	pal := p.Palette
	for _, l := range []*LUT{&pal.Red, &pal.Green, &pal.Blue} {
		if len(l.Data) == 0 {
			return nil, errors.New("pstate: the palette has an empty table")
		}
	}
	look := func(l *LUT, v uint8) uint8 {
		i := int(math.Round(float64(v) / 255 * float64(len(l.Data)-1)))
		e := l.Data[i]
		if l.Bits > 8 {
			return uint8(e >> uint(l.Bits-8))
		}
		return uint8(e)
	}
	out := image.NewRGBA(s.rect)
	for y := s.rect.Min.Y; y < s.rect.Max.Y; y++ {
		for x := s.rect.Min.X; x < s.rect.Max.X; x++ {
			v := s.gray.GrayAt(x, y).Y
			out.SetRGBA(x, y, color.RGBA{look(&pal.Red, v), look(&pal.Green, v), look(&pal.Blue, v), 255})
		}
	}
	return &samples{rect: s.rect, color: out}, nil
}

// apply shows only the part of the picture inside the shutter, and the rest as
// the shutter's value.
func (s *Shutter) apply(pic *samples) {
	outside := color.RGBA{0, 0, 0, 255}
	if s.Value != nil {
		g := uint8(*s.Value >> 8)
		outside = color.RGBA{g, g, g, 255}
	}
	if s.CIELab != nil {
		outside = cielabToRGB(*s.CIELab)
	}
	set := func(x, y int, c color.RGBA) {
		if pic.gray != nil {
			// A gray picture shown through a color shutter becomes color: only
			// for a color state, which has no gray pictures.
			pic.gray.SetGray(x, y, color.Gray{c.R})
			return
		}
		if m, ok := pic.color.(interface{ Set(x, y int, c color.Color) }); ok {
			m.Set(x, y, c)
			return
		}
	}
	if pic.gray == nil {
		// Make a color picture one that can be written.
		rgba := image.NewRGBA(pic.rect)
		for y := pic.rect.Min.Y; y < pic.rect.Max.Y; y++ {
			for x := pic.rect.Min.X; x < pic.rect.Max.X; x++ {
				rgba.SetRGBA(x, y, pic.at(x, y))
			}
		}
		pic.color = rgba
	}
	b := pic.rect
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if !s.inside(x+1, y+1, b.Dx()) {
				set(x, y, outside)
			}
		}
	}
}

// inside says whether the pixel at column c, row r (counted from 1) is in
// every shape of the shutter.
func (s *Shutter) inside(c, r, width int) bool {
	if s.Rect != nil && (c < s.Rect[0] || c > s.Rect[1] || r < s.Rect[2] || r > s.Rect[3]) {
		return false
	}
	if s.Circle != nil {
		dx, dy := c-s.Circle.Center[0], r-s.Circle.Center[1]
		if dx*dx+dy*dy > s.Circle.Radius*s.Circle.Radius {
			return false
		}
	}
	if len(s.Polygon) >= 3 && !inPolygon(float64(c), float64(r), s.Polygon) {
		return false
	}
	if b := s.Bitmap; b != nil {
		if c-1 >= b.Columns || r-1 >= b.Rows || !b.Bits[(r-1)*b.Columns+(c-1)] {
			return false
		}
	}
	return true
}

// inPolygon is the even-odd rule, with the points of the boundary inside.
func inPolygon(x, y float64, poly [][2]int) bool {
	in := false
	n := len(poly)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		xi, yi := float64(poly[i][0]), float64(poly[i][1])
		xj, yj := float64(poly[j][0]), float64(poly[j][1])
		// On an edge.
		if cross := (x-xi)*(yj-yi) - (y-yi)*(xj-xi); cross == 0 &&
			x >= math.Min(xi, xj) && x <= math.Max(xi, xj) && y >= math.Min(yi, yj) && y <= math.Max(yi, yj) {
			return true
		}
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			in = !in
		}
	}
	return in
}

func crop(img *image.RGBA, a *DisplayedArea) *image.RGBA {
	b := img.Bounds()
	x0, y0 := max(a.TLHC[0]-1, 0), max(a.TLHC[1]-1, 0)
	x1, y1 := min(a.BRHC[0], b.Dx()), min(a.BRHC[1], b.Dy())
	if x1 <= x0 || y1 <= y0 {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			out.SetRGBA(x-x0, y-y0, img.RGBAAt(x, y))
		}
	}
	return out
}

func flipHorizontal(img *image.RGBA) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(b)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.SetRGBA(b.Dx()-1-x, y, img.RGBAAt(x, y))
		}
	}
	return out
}

// rotate90 turns the picture a quarter turn clockwise.
func rotate90(img *image.RGBA) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.SetRGBA(h-1-y, x, img.RGBAAt(x, y))
		}
	}
	return out
}

// layerColor is how a layer draws.
type layerColor struct {
	order int
	rgba  color.RGBA
}

func (p *PresentationState) layerColors() map[string]layerColor {
	out := map[string]layerColor{}
	for _, l := range p.Layers {
		c := color.RGBA{255, 255, 255, 255}
		switch {
		case l.CIELab != nil:
			c = cielabToRGB(*l.CIELab)
		case l.Gray != nil:
			g := uint8(*l.Gray >> 8)
			c = color.RGBA{g, g, g, 255}
		}
		out[l.Name] = layerColor{order: l.Order, rgba: c}
	}
	return out
}

// cielabToRGB converts the DICOM CIELab encoding (PS3.3 C.10.7.1.1: 16-bit
// L*, a*, b*) to sRGB under D50, as the standard describes.
func cielabToRGB(v [3]uint16) color.RGBA {
	l := float64(v[0]) * 100 / 65535
	a := float64(v[1])*255/65535 - 128
	b := float64(v[2])*255/65535 - 128
	fy := (l + 16) / 116
	fx, fz := fy+a/500, fy-b/200
	inv := func(t float64) float64 {
		if t*t*t > 0.008856 {
			return t * t * t
		}
		return (t - 16.0/116) / 7.787
	}
	x, y, z := 0.9642*inv(fx), inv(fy), 0.8249*inv(fz)
	// XYZ (D50) to linear sRGB, the Bradford-adapted matrix.
	r := 3.1338561*x - 1.6168667*y - 0.4906146*z
	g := -0.9787684*x + 1.9161415*y + 0.0334540*z
	bl := 0.0719453*x - 0.2289914*y + 1.4052427*z
	enc := func(c float64) uint8 {
		c = math.Min(math.Max(c, 0), 1)
		if c <= 0.0031308 {
			c *= 12.92
		} else {
			c = 1.055*math.Pow(c, 1/2.4) - 0.055
		}
		return uint8(math.Round(c * 255))
	}
	return color.RGBA{enc(r), enc(g), enc(bl), 255}
}

// drawAnnotations draws the graphics and texts whose units are those given, in
// the order of their layers. For DISPLAY units w and h are the size of the
// picture shown.
func (p *PresentationState) drawAnnotations(img *image.RGBA, instance string, frame int, units string, layers map[string]layerColor, w, h int) {
	type item struct {
		order int
		draw  func()
	}
	var todo []item
	// To pixel coordinates of img: PIXEL points are 1-based pixel corners.
	pt := func(x, y float32) (float64, float64) {
		if units == "PIXEL" {
			return float64(x) - 1, float64(y) - 1
		}
		return float64(x) * float64(w), float64(y) * float64(h)
	}
	for _, g := range p.Graphics {
		if g.Units != units || !applies(g.Applies, instance, frame) {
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
		lc := layers[t.Layer]
		if (t.Box != nil && t.BoxUnits == units) || (t.Box == nil && t.Anchor != nil && t.AnchorUnits == units) {
			todo = append(todo, item{lc.order, func() { drawText(img, &t, pt, lc.rgba) }})
		}
	}
	slices.SortStableFunc(todo, func(a, b item) int { return a.order - b.order })
	for _, it := range todo {
		it.draw()
	}
}

func plot(img *image.RGBA, x, y float64, c color.RGBA) {
	px, py := int(math.Floor(x)), int(math.Floor(y))
	if image.Pt(px, py).In(img.Bounds()) {
		img.SetRGBA(px, py, c)
	}
}

func line(img *image.RGBA, x0, y0, x1, y1 float64, c color.RGBA) {
	n := int(math.Ceil(math.Max(math.Abs(x1-x0), math.Abs(y1-y0)) * 2))
	if n == 0 {
		plot(img, x0, y0, c)
		return
	}
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		plot(img, x0+(x1-x0)*t, y0+(y1-y0)*t, c)
	}
}

func drawGraphic(img *image.RGBA, typ string, pts [][2]float64, filled bool, c color.RGBA) {
	switch typ {
	case "POINT":
		if len(pts) == 1 {
			plot(img, pts[0][0], pts[0][1], c)
		}
	case "POLYLINE", "INTERPOLATED":
		for i := 0; i+1 < len(pts); i++ {
			line(img, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], c)
		}
		if filled && len(pts) > 2 && pts[0] == pts[len(pts)-1] {
			fill(img, c, func(x, y float64) bool {
				in := false
				for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
					if (pts[i][1] > y) != (pts[j][1] > y) && x < (pts[j][0]-pts[i][0])*(y-pts[i][1])/(pts[j][1]-pts[i][1])+pts[i][0] {
						in = !in
					}
				}
				return in
			})
		}
	case "CIRCLE":
		if len(pts) == 2 {
			r := math.Hypot(pts[1][0]-pts[0][0], pts[1][1]-pts[0][1])
			ellipse(img, pts[0][0], pts[0][1], r, r, 0, filled, c)
		}
	case "ELLIPSE":
		if len(pts) == 4 {
			cx, cy := (pts[0][0]+pts[1][0])/2, (pts[0][1]+pts[1][1])/2
			a := math.Hypot(pts[1][0]-pts[0][0], pts[1][1]-pts[0][1]) / 2
			b := math.Hypot(pts[3][0]-pts[2][0], pts[3][1]-pts[2][1]) / 2
			ellipse(img, cx, cy, a, b, math.Atan2(pts[1][1]-pts[0][1], pts[1][0]-pts[0][0]), filled, c)
		}
	}
}

func ellipse(img *image.RGBA, cx, cy, a, b, theta float64, filled bool, c color.RGBA) {
	n := int(math.Ceil(2*math.Pi*math.Max(a, b))) * 2
	if n < 16 {
		n = 16
	}
	cos, sin := math.Cos(theta), math.Sin(theta)
	for i := 0; i < n; i++ {
		t := 2 * math.Pi * float64(i) / float64(n)
		x, y := a*math.Cos(t), b*math.Sin(t)
		plot(img, cx+x*cos-y*sin, cy+x*sin+y*cos, c)
	}
	if filled {
		fill(img, c, func(px, py float64) bool {
			dx, dy := px-cx, py-cy
			u, v := dx*cos+dy*sin, -dx*sin+dy*cos
			return (u*u)/(a*a)+(v*v)/(b*b) <= 1
		})
	}
}

// fill colors every pixel whose center the shape holds.
func fill(img *image.RGBA, c color.RGBA, in func(x, y float64) bool) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if in(float64(x)+0.5, float64(y)+0.5) {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

// drawText writes the text in its box, or at its anchor when it has no box, and
// a line from the box to a visible anchor.
func drawText(img *image.RGBA, t *Text, pt func(x, y float32) (float64, float64), c color.RGBA) {
	x, y := 0.0, 0.0
	if t.Box != nil {
		x0, y0 := pt(t.Box[0], t.Box[1])
		x1, y1 := pt(t.Box[2], t.Box[3])
		width := x1 - x0
		textWidth := float64(6 * len([]rune(t.Value)))
		x, y = x0, y0
		switch t.Justify {
		case "RIGHT":
			x = x1 - textWidth
		case "CENTER":
			x = x0 + (width-textWidth)/2
		}
		if t.Anchor != nil && t.AnchorVisible {
			ax, ay := pt(t.Anchor[0], t.Anchor[1])
			line(img, (x0+x1)/2, (y0+y1)/2, ax, ay, c)
		}
	} else {
		x, y = pt(t.Anchor[0], t.Anchor[1])
	}
	for _, line := range strings.Split(t.Value, "\n") {
		cx := x
		for _, r := range line {
			rows := glyphRows(r)
			for dy, row := range rows {
				for dx := 0; dx < 5; dx++ {
					if row>>(4-uint(dx))&1 == 1 {
						plot(img, cx+float64(dx), y+float64(dy), c)
					}
				}
			}
			cx += 6
		}
		y += 8
	}
}
