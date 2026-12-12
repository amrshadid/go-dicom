package pstate

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/draw"
	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/tag"
)

// RenderOptions are what Render can be told.
type RenderOptions struct {
	// NoAnnotations leaves out what is drawn over the image: the graphic and
	// text annotations and the overlays the state activates.
	NoAnnotations bool
	// WholeImage renders the whole image at its own size and applies neither
	// the displayed area nor DISPLAY-unit annotations: the picture DCMTK's
	// dcmp2pgm writes, with the shutter, flip and rotation applied.
	WholeImage bool
	// Width and Height are the box the picture is shown in, in display
	// pixels: SCALE TO FIT makes the displayed area as large as fits it, and
	// a MAGNIFY or TRUE SIZE picture larger than it is cut to it about its
	// center (PS3.3 C.10.4). 0 and 0 is no box: SCALE TO FIT is then the
	// displayed area at one display pixel an image column, its rows
	// following the pixel aspect ratio.
	Width, Height int
	// DisplayPixelSpacing is the size of a display pixel in millimeters,
	// (row, column), for TRUE SIZE, which shows the image's pixels at their
	// Presentation Pixel Spacing. A library does not know the size of the
	// screen's pixels; without it TRUE SIZE is shown as SCALE TO FIT and
	// Warn is told.
	DisplayPixelSpacing *[2]float64
	// ColorSpace is the color space of the picture: a color state's ICC
	// profile (C.11.15), or a pseudo-color state's, is converted into it,
	// sRGB when it is empty; for a grayscale state it is passed on to
	// [dataset.RenderOptions.ColorSpace], empty converting nothing.
	ColorSpace dataset.RenderColorSpace
	// Warn, when set, is told of what was shown otherwise than the state
	// says, such as TRUE SIZE with no DisplayPixelSpacing.
	Warn func(message string)
	// MaxVoxels is the most voxels RenderBlend reads of a series it puts on
	// the grid of the frame shown: the slices of it the frame passes
	// through, with one more on either side, Rows by Columns each. A series
	// past it, as its attributes describe it, is refused before a pixel is
	// read, as is a frame shown of more pixels. 0 is 1<<26.
	MaxVoxels int64
}

// maxRenderPixels is the most pixels a picture Render makes may have: a
// MAGNIFY or TRUE SIZE area scaled past it is refused rather than drawn.
const maxRenderPixels = 1 << 26

// Render applies a presentation state to one frame of an image, counted from 1,
// in the order of PS3.4 N.2:
//
//  1. the Modality LUT (or the Variable Modality LUT that names the frame),
//     the mask subtraction of an XA/XRF state, the VOI LUT and the
//     Presentation LUT of the state replace the image's own, and the image
//     goes through the pipeline of [dataset.Dataset.RenderFrame]; a
//     pseudo-color state then colors the result with its palette, and a
//     color state's ICC profile is applied (RenderOptions.ColorSpace);
//  2. the shutter shows only the part of the image inside it and the rest as
//     the shutter's value, and an XA/XRF frame shutter that names the frame
//     does the same;
//  3. the overlays the state activates are drawn in their layers' colors;
//  4. the image is cut to the displayed area that applies to it, its corners
//     being pixel numbers of the image before the flip and rotation; what
//     of the area is outside the image is black;
//  5. the area is scaled by its Presentation Size Mode and pixel aspect
//     ratio (RenderOptions.Width, Height and DisplayPixelSpacing): smaller
//     by averaging the pixels each display pixel covers, larger by repeating
//     them;
//  6. the rotation clockwise, then the flip (the order DCMTK applies them in);
//  7. the graphic and text annotations, PIXEL and MATRIX units mapped
//     through the cut, the scale, the rotation and the flip, DISPLAY units
//     as fractions of the displayed area as it is shown, in the order of
//     their layers. Text stays upright (N.2.5).
//
// The text of annotations is drawn in the misc-fixed bitmap font, 15 pixels
// a line, cut to its bounding box; a character the font lacks is drawn as a
// box. INTERPOLATED graphics are drawn as a Catmull-Rom curve through their
// points.
//
// A state Render does not apply in full is refused by name, not shown
// otherwise: a Blending or Advanced Blending state, which RenderBlend draws
// from the series it blends (C.11.14, C.11.33), a Planar MPR state, which
// RenderMPR draws (A.80.1), a rotation that is not a multiple of
// 90 degrees, a Pixel Intensity Relationship LUT item with no table it can
// use, and a Presentation LUT Shape other than IDENTITY, INVERSE or LIN OD.
// LIN OD, a hardcopy shape C.11.6 does not list, is drawn as
// [dataset.Dataset.RenderFrame] draws it, from the image's Min and Max
// Density, and as IDENTITY with Warn told when the image has none.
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
	if err := ps.renderable(instance, frame); err != nil {
		return nil, err
	}
	warn := opts.Warn
	if warn == nil {
		warn = func(string) {}
	}
	gray, err := ps.pipeline(img, instance, frame, &opts)
	if err != nil {
		return nil, err
	}
	// The shutters, on the picture as 8-bit samples.
	if ps.Shutter != nil {
		ps.Shutter.apply(gray)
	}
	for i := range ps.FrameShutters {
		if fs := &ps.FrameShutters[i]; applies(fs.Applies, instance, frame) {
			fs.Shutter.apply(gray)
		}
	}
	pic := image.NewRGBA(gray.Bounds())
	for y := 0; y < pic.Bounds().Dy(); y++ {
		for x := 0; x < pic.Bounds().Dx(); x++ {
			pic.SetRGBA(x, y, gray.at(x, y))
		}
	}
	return ps.present(pic, img, instance, frame, &opts, warn)
}

// present draws the overlays on the picture of the frame, cuts and scales
// it to the displayed area, turns and flips it, and draws the annotations:
// steps 3 to 7 of Render.
func (p *PresentationState) present(pic *image.RGBA, img *dataset.Dataset, instance string, frame int,
	opts *RenderOptions, warn func(string)) (*image.RGBA, error) {
	layers := p.layerColors()
	if !opts.NoAnnotations {
		if err := p.drawOverlays(pic, img, frame, layers, warn); err != nil {
			return nil, err
		}
	}
	v, err := p.viewOf(pic.Bounds(), instance, frame, opts, warn)
	if err != nil {
		return nil, err
	}
	out := v.show(pic)
	if !opts.NoAnnotations {
		p.drawAnnotations(out, img, instance, frame, layers, v)
	}
	return out, nil
}

// renderable refuses, by name, a state Render would not show as it says.
func (p *PresentationState) renderable(instance string, frame int) error {
	if p.Kind == GrayscalePlanarMPR || p.Kind == CompositingPlanarMPR {
		return fmt.Errorf("pstate: a %s is a plane through a volume (PS3.3 A.80.1): RenderMPR draws it, given the series", p.Kind)
	}
	if p.Kind == Blending || p.Kind == AdvancedBlending {
		return fmt.Errorf("pstate: a %s blends series, one registered and resampled onto the other (PS3.3 C.11.14, "+
			"C.11.33): RenderBlend draws it, given the series", p.Kind)
	}
	if err := p.rotationError(); err != nil {
		return err
	}
	for _, m := range p.Masks {
		if !applies(m.Applies, instance, frame) {
			continue
		}
		for _, l := range m.IntensityLUTs {
			if l.LUT == nil || len(l.FrameRange)%2 != 0 {
				return errors.New("pstate: a Pixel Intensity Relationship LUT Sequence item (PS3.3 C.11.19) " +
					"without a LUT Descriptor and LUT Data that agree, or whose LUT Frame Range is not pairs")
			}
		}
	}
	return nil
}

// rotationError refuses an Image Rotation that is not a quarter turn.
func (p *PresentationState) rotationError() error {
	if p.Rotation%90 != 0 || p.Rotation < 0 || p.Rotation >= 360 {
		return fmt.Errorf("pstate: an Image Rotation of %d; it is 0, 90, 180 or 270 (PS3.3 C.10.6)", p.Rotation)
	}
	return nil
}

// Applies says whether the state is for frame (counted from 1) of the image
// whose SOP Instance UID is instance: the image is among its references,
// and the frame among the image's frames when it names frames.
func (p *PresentationState) Applies(instance string, frame int) bool {
	return p.refers(instance, frame)
}

// Find returns the states, of those given, that refer to the image
// (any of its frames), in the order given.
func Find(states []*PresentationState, img *dataset.Dataset) []*PresentationState {
	instance := img.TextOrEmpty(tagSOPInstance)
	var out []*PresentationState
	for _, p := range states {
		if p == nil {
			continue
		}
		for _, r := range p.References {
			if r.SOPInstanceUID == instance {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// Frames returns the frames, counted from 1, of an image of count frames
// that the state is for, in order: those its reference to the instance
// names that lie within 1 to count, each once, or all count of them when
// the reference names none (or the state lists no images at all). It is
// nil for an instance the state does not refer to.
//
// When frames are named the work and the result follow that list, not
// count; when none are, the result has count entries, so a caller that
// takes count from the image's Number of Frames bounds it first.
func (p *PresentationState) Frames(instance string, count int) []int {
	if count < 1 {
		return nil
	}
	all := len(p.References) == 0
	var named []int
	if !all {
		found := false
		for _, r := range p.References {
			if r.SOPInstanceUID == instance {
				found, all, named = true, len(r.Frames) == 0, r.Frames
				break
			}
		}
		if !found {
			return nil
		}
	}
	if all {
		out := make([]int, count)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	var out []int
	for _, f := range named {
		if f >= 1 && f <= count {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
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
	return voiAmong(p.VOIs, instance, frame)
}

// voiAmong is the item of a Softcopy VOI LUT Sequence for the frame: the
// one that names it, or else the first for all, or else nil.
func voiAmong(list []VOI, instance string, frame int) *VOI {
	var general *VOI
	for i := range list {
		v := &list[i]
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

// modalityFor is the Modality LUT of the frame: the Variable Modality LUT
// item that names it, or else the one for all, or else the state's.
func (p *PresentationState) modalityFor(instance string, frame int) *ModalityLUT {
	var general *ModalityLUT
	for i := range p.VariableModality {
		v := &p.VariableModality[i]
		if named(v.Applies, instance, frame) {
			return &v.ModalityLUT
		}
		if len(v.Applies) == 0 && general == nil {
			general = &v.ModalityLUT
		}
	}
	if general != nil {
		return general
	}
	return p.ModalityLUT
}

// subtraction is the state's mask subtraction for the image, as the
// renderer takes it: an item a range of pixel shifts, then the item for
// the frames no shift names.
func (p *PresentationState) subtraction(instance string, frame int) []dataset.MaskSubtraction {
	var out []dataset.MaskSubtraction
	for _, m := range p.Masks {
		if !applies(m.Applies, instance, frame) {
			continue
		}
		item := dataset.MaskSubtraction{Operation: m.Operation, FrameRange: m.FrameRange, MaskFrames: m.MaskFrames,
			ContrastAveraging: m.ContrastAveraging, TIDOffset: m.TIDOffset}
		for _, l := range m.IntensityLUTs {
			if l.LUT != nil {
				item.IntensityLUTs = append(item.IntensityLUTs, dataset.MaskIntensityLUT{
					FrameRange: l.FrameRange, FirstMapped: l.LUT.FirstMapped, Data: l.LUT.Data})
			}
		}
		for _, ps := range m.PixelShifts {
			shifted := item
			shifted.FrameRange = intersectRanges(m.FrameRange, ps.FrameRange)
			if len(shifted.FrameRange) == 0 {
				continue
			}
			shifted.Regions = ps.Regions
			out = append(out, shifted)
		}
		out = append(out, item)
	}
	return out
}

// intersectRanges is the frames in both lists of (first, last) pairs, as
// pairs; nil a is every frame.
func intersectRanges(a, b []int) []int {
	if len(a) == 0 {
		return b
	}
	var out []int
	for i := 0; i+1 < len(a); i += 2 {
		for j := 0; j+1 < len(b); j += 2 {
			if lo, hi := max(a[i], b[j]), min(a[i+1], b[j+1]); lo <= hi {
				out = append(out, lo, hi)
			}
		}
	}
	return out
}

// pipeline renders the frame with the state's LUTs in place of the image's.
func (p *PresentationState) pipeline(img *dataset.Dataset, instance string, frame int, opts *RenderOptions) (*samples, error) {
	work := img
	ropts := &dataset.RenderOptions{ColorSpace: opts.ColorSpace, Warn: opts.Warn}
	if p.Kind == Color && len(p.ICCProfile) > 0 {
		ropts.ICCProfile = p.ICCProfile
		if ropts.ColorSpace == "" {
			ropts.ColorSpace = dataset.RenderSRGB
		}
	}
	if p.Kind == PseudoColor {
		// The palette is in the state's color space, converted after it.
		ropts.ColorSpace = ""
	}
	if p.Kind != Color {
		ropts.Subtraction = p.subtraction(instance, frame)
		var err error
		if work, err = withLUTs(img, p.modalityFor(instance, frame), p.voiFor(instance, frame), ropts); err != nil {
			return nil, err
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
		if s, err = p.colorize(s); err != nil {
			return nil, err
		}
		return s, p.manage(s, opts.ColorSpace)
	}
	return s, nil
}

// withLUTs is a copy of the image whose Modality LUT and VOI LUT are those
// given, nil keeping the image's own; a window is put in ropts.
func withLUTs(img *dataset.Dataset, m *ModalityLUT, v *VOI, ropts *dataset.RenderOptions) (*dataset.Dataset, error) {
	work := img.Clone()
	if m != nil {
		for _, t := range []tag.Tag{tagModalityLUTSeq, tagRescaleIntercept, tagRescaleSlope, tagRescaleType} {
			work.Remove(t)
		}
		w := &writer{ds: work}
		w.modality(work, m)
		if w.err != nil {
			return nil, w.err
		}
	}
	if v != nil {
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
	return work, nil
}

// manage converts a pseudo-color picture from the state's ICC profile into
// the color space, sRGB when it is empty.
func (p *PresentationState) manage(s *samples, space dataset.RenderColorSpace) error {
	if len(p.ICCProfile) == 0 {
		return nil
	}
	if space == "" {
		space = dataset.RenderSRGB
	}
	profile, err := icc.Parse(p.ICCProfile)
	if err != nil {
		return fmt.Errorf("pstate: the state's ICC profile: %w", err)
	}
	t, err := icc.NewTransform(profile, icc.Space(space), false)
	if err != nil {
		return fmt.Errorf("pstate: the state's ICC profile into %s: %w", space, err)
	}
	if t.Identity() {
		return nil
	}
	pic := s.color.(*image.RGBA)
	for i := 0; i+3 < len(pic.Pix); i += 4 {
		t.RGB(pic.Pix[i : i+3])
	}
	return nil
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

// inPolygon is the even-odd rule (draw.EvenOdd), with the points of the
// boundary inside: a shutter's vertices are pixel numbers, and the pixels
// on its edge are shown.
func inPolygon(x, y float64, poly [][2]int) bool {
	pts := make([][2]float64, len(poly))
	for i, q := range poly {
		pts[i] = [2]float64{float64(q[0]), float64(q[1])}
	}
	return draw.Closed(x, y, pts)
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

// srgbProfile is the built-in sRGB profile, the destination of CIELab colors.
var srgbProfile = sync.OnceValue(func() *icc.Profile {
	p, err := icc.Parse(icc.Builtin(icc.SRGB, false))
	if err != nil {
		panic("pstate: the built-in sRGB profile: " + err.Error())
	}
	return p
})

// cielabToRGB converts the DICOM CIELab encoding (PS3.3 C.10.7.1.1: 16-bit
// L*, a*, b*, relative to D50) to sRGB, through PCS XYZ as an ICC color
// management system does: the CIE formulas with their exact constants, then
// the built-in sRGB profile, relative colorimetric.
func cielabToRGB(v [3]uint16) color.RGBA {
	lab := [3]float64{
		float64(v[0]) * 100 / 65535,
		float64(v[1])*255/65535 - 128,
		float64(v[2])*255/65535 - 128,
	}
	d := srgbProfile().FromXYZ(icc.LabToXYZ(lab))
	enc := func(c float64) uint8 { return uint8(math.Round(math.Min(math.Max(c, 0), 1) * 255)) }
	return color.RGBA{enc(d[0]), enc(d[1]), enc(d[2]), 255}
}

// drawGraphic draws one graphic in pixel coordinates of img (PS3.3
// C.10.5.1.2): a POINT, a POLYLINE (filled when closed and asked),
// INTERPOLATED as the curve through its points, a CIRCLE from its center
// and a point on it, or an ELLIPSE from the ends of its two axes.
func drawGraphic(img *image.RGBA, typ string, pts [][2]float64, filled bool, c color.RGBA) {
	style := draw.Style{Color: c}
	closed := len(pts) > 2 && pts[0] == pts[len(pts)-1]
	switch typ {
	case "POINT":
		if len(pts) == 1 {
			draw.Point(img, pts[0][0], pts[0][1], style)
		}
	case "POLYLINE", "INTERPOLATED":
		if typ == "INTERPOLATED" {
			pts = draw.Spline(pts, false)
		}
		if filled && closed {
			draw.Polygon(img, pts[:len(pts)-1], true, style)
			return
		}
		draw.Polyline(img, pts, style)
	case "CIRCLE":
		if len(pts) == 2 {
			r := math.Hypot(pts[1][0]-pts[0][0], pts[1][1]-pts[0][1])
			draw.Ellipse(img, pts[0][0], pts[0][1], r, r, 0, filled, style)
		}
	case "ELLIPSE":
		if len(pts) == 4 {
			cx, cy := (pts[0][0]+pts[1][0])/2, (pts[0][1]+pts[1][1])/2
			a := math.Hypot(pts[1][0]-pts[0][0], pts[1][1]-pts[0][1]) / 2
			b := math.Hypot(pts[3][0]-pts[2][0], pts[3][1]-pts[2][1]) / 2
			draw.Ellipse(img, cx, cy, a, b, math.Atan2(pts[1][1]-pts[0][1], pts[1][0]-pts[0][0]), filled, style)
		}
	}
}

// drawText writes the text in its box, justified and cut to it, or from its
// anchor when it has no box, and a line from the box to a visible anchor.
func drawText(img *image.RGBA, t *Text, box, anchor func(x, y float32) (float64, float64), c color.RGBA) {
	style := draw.TextStyle{Color: c, Justify: t.Justify}
	if t.Box == nil {
		x, y := anchor(t.Anchor[0], t.Anchor[1])
		draw.TextAt(img, int(math.Floor(x)), int(math.Floor(y)), t.Value, style)
		return
	}
	x0, y0 := box(t.Box[0], t.Box[1])
	x1, y1 := box(t.Box[2], t.Box[3])
	if t.Anchor != nil && t.AnchorVisible && anchor != nil {
		ax, ay := anchor(t.Anchor[0], t.Anchor[1])
		draw.Line(img, (x0+x1)/2, (y0+y1)/2, ax, ay, draw.Style{Color: c})
	}
	area := image.Rect(int(math.Floor(math.Min(x0, x1))), int(math.Floor(math.Min(y0, y1))),
		int(math.Ceil(math.Max(x0, x1))), int(math.Ceil(math.Max(y0, y1))))
	draw.Text(img, area, t.Value, style)
}
