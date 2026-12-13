package pstate

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/tag"
)

var csPattern = regexp.MustCompile(`^[A-Z0-9_ ]{1,16}$`)

// ToDataset writes the presentation state as a data set of its IOD, for the
// images in sources: the patient, study and (new) series of the state come from
// them by derive.New. Only a grayscale, color or pseudo-color state is written;
// the others are read-only.
//
// The writer is strict about what each IOD allows. A grayscale state has no
// color (no ICC profile, palette or CIELab shutter value) and always has a
// Presentation LUT (IDENTITY if none is given); a color state has no Modality
// LUT, VOI LUT, Presentation LUT or palette and embeds an ICC profile (sRGB if
// none is given); a pseudo-color state has a palette and an ICC profile and no
// Presentation LUT. Every Applies of a VOI, displayed area, text or graphic
// must be among the References (frames included), a graphic or text must name
// a layer that is in Layers, and the points of a graphic must be as many as its
// type needs. References default to one for each source.
//
// Coordinates are written as given: see the package documentation for what a
// PIXEL coordinate means.
func (p *PresentationState) ToDataset(sources []*dataset.Dataset, opts derive.Options) (*dataset.Dataset, error) {
	if p == nil {
		return nil, errors.New("pstate: no presentation state to write")
	}
	if p.Kind != Grayscale && p.Kind != Color && p.Kind != PseudoColor {
		return nil, fmt.Errorf("pstate: a %s is read-only; only grayscale, color and pseudo-color states are written", p.Kind)
	}
	if len(sources) == 0 {
		return nil, errors.New("pstate: the images the state is for are needed as sources")
	}
	refs := p.References
	if len(refs) == 0 {
		var err error
		if refs, err = derive.RefsOf(sources); err != nil {
			return nil, err
		}
	}
	if err := p.check(refs); err != nil {
		return nil, err
	}

	o := opts
	o.SOPClassUID = p.Kind.SOPClassUID()
	o.Modality = "PR"
	if o.Series.Number == 0 {
		o.Series.Number = 1
	}
	ds, err := derive.New(sources, o)
	if err != nil {
		return nil, err
	}
	w := &writer{ds: ds, p: p}
	w.set(ds, tagInstanceNumber, dataelem.IS, 1)
	label := p.Label
	if label == "" {
		label = "PS"
	}
	w.set(ds, tagContentLabel, dataelem.CS, label)
	w.set(ds, tagContentDesc, dataelem.LO, p.Description)
	w.set(ds, tagContentCreator, dataelem.PN, p.Creator)
	date, clock := p.Date, p.Time
	if date == "" {
		date = ds.TextOrEmpty(tag.New(0x0008, 0x0023))
	}
	if clock == "" {
		clock = ds.TextOrEmpty(tag.New(0x0008, 0x0033))
	}
	w.set(ds, tagCreationDate, dataelem.DA, date)
	w.set(ds, tagCreationTime, dataelem.TM, clock)
	// A presentation state has the date and time of its creation, not the
	// Content Date and Time derive gives every object.
	ds.Remove(tag.New(0x0008, 0x0023))
	ds.Remove(tag.New(0x0008, 0x0033))

	w.relationship(ds, refs)
	if p.Shutter != nil {
		w.shutter(ds, p.Shutter, p.Kind)
	}
	w.displayedAreas(sources, refs)
	if p.HasTransform || p.Rotation != 0 || p.Flip {
		w.set(ds, tagRotation, dataelem.US, uint16(p.Rotation))
		flip := "N"
		if p.Flip {
			flip = "Y"
		}
		w.set(ds, tagFlip, dataelem.CS, flip)
	}
	w.layers()
	w.annotations()
	w.overlays()
	if p.Kind != Color {
		w.grayscaleModules()
	}
	if p.Kind == Grayscale && p.PresentationLUT == nil {
		w.set(ds, tagPresLUTShape, dataelem.CS, "IDENTITY")
	}
	if p.Kind != Grayscale {
		profile := p.ICCProfile
		if len(profile) == 0 {
			profile = icc.Builtin(icc.SRGB, false)
		}
		w.set(ds, tagICCProfile, dataelem.OB, profile)
		if len(p.ICCProfile) == 0 {
			w.set(ds, tagColorSpace, dataelem.CS, "SRGB")
		}
	}
	if p.Kind == PseudoColor {
		w.palette()
	}
	if w.err != nil {
		return nil, w.err
	}
	return ds, nil
}

type writer struct {
	ds  *dataset.Dataset
	p   *PresentationState
	err error
}

func (w *writer) set(item *dataset.Dataset, t tag.Tag, vr dataelem.VR, v any) {
	if w.err != nil {
		return
	}
	item.Remove(t)
	if err := item.Add(dataelem.NewDataElement(t, vr, v)); err != nil {
		w.err = err
	}
}

// setDS sets a decimal string element from numbers, written as text: the
// renderer and other readers of a data set in memory take a DS as the text it
// is in a file.
func (w *writer) setDS(item *dataset.Dataset, t tag.Tag, v ...float64) {
	parts := make([]string, len(v))
	for i, x := range v {
		s, err := dataelem.FormatDS(x)
		if err != nil && w.err == nil {
			w.err = fmt.Errorf("pstate: %v cannot be written as a decimal string: %w", x, err)
		}
		parts[i] = s
	}
	w.set(item, t, dataelem.DS, strings.Join(parts, `\`))
}

func (w *writer) seq(item *dataset.Dataset, t tag.Tag, items ...*dataset.Dataset) {
	if w.err != nil {
		return
	}
	if err := item.SetSequence(t, items...); err != nil {
		w.err = err
	}
}

// check refuses what the IOD or the standard forbids.
func (p *PresentationState) check(refs []derive.InstanceRef) error {
	if p.Label != "" && !csPattern.MatchString(p.Label) {
		return fmt.Errorf("pstate: the Content Label %q is not a code string: 1 to 16 of A-Z, 0-9, space and underscore", p.Label)
	}
	switch p.Rotation {
	case 0, 90, 180, 270:
	default:
		return fmt.Errorf("pstate: Rotation %d is not 0, 90, 180 or 270", p.Rotation)
	}
	known := func(a derive.InstanceRef) error {
		for _, r := range refs {
			if r.SOPInstanceUID != a.SOPInstanceUID {
				continue
			}
			for _, f := range a.Frames {
				if len(r.Frames) > 0 && !slices.Contains(r.Frames, f) {
					return fmt.Errorf("pstate: frame %d of %s is not among the frames the state refers to", f, a.SOPInstanceUID)
				}
			}
			return nil
		}
		return fmt.Errorf("pstate: %s is named by an item but is not one of the state's References", a.SOPInstanceUID)
	}
	for i, v := range p.VOIs {
		for _, a := range v.Applies {
			if err := known(a); err != nil {
				return fmt.Errorf("VOI %d: %w", i+1, err)
			}
		}
		if v.Window == nil && v.LUT == nil {
			return fmt.Errorf("pstate: VOI %d has neither a window nor a LUT", i+1)
		}
		if v.Window != nil && v.LUT != nil {
			return fmt.Errorf("pstate: VOI %d has both a window and a LUT; an item holds one", i+1)
		}
		if v.Window != nil && v.Window.Width < 1 {
			return fmt.Errorf("pstate: VOI %d has a window width of %v, below 1", i+1, v.Window.Width)
		}
	}
	for i, a := range p.DisplayedAreas {
		for _, x := range a.Applies {
			if err := known(x); err != nil {
				return fmt.Errorf("displayed area %d: %w", i+1, err)
			}
		}
		if a.TLHC[0] < 1 || a.TLHC[1] < 1 || a.BRHC[0] < a.TLHC[0] || a.BRHC[1] < a.TLHC[1] {
			return fmt.Errorf("pstate: displayed area %d runs from %v to %v; pixel numbers count from 1 and the second corner may not precede the first", i+1, a.TLHC, a.BRHC)
		}
		switch a.Mode {
		case "SCALE TO FIT", "TRUE SIZE", "MAGNIFY":
		default:
			return fmt.Errorf("pstate: displayed area %d has the size mode %q", i+1, a.Mode)
		}
		if a.Mode == "MAGNIFY" && a.Magnification <= 0 {
			return fmt.Errorf("pstate: displayed area %d magnifies by %v", i+1, a.Magnification)
		}
		if a.Mode == "TRUE SIZE" && a.PixelSpacing == nil {
			return fmt.Errorf("pstate: displayed area %d is TRUE SIZE and has no Presentation Pixel Spacing", i+1)
		}
	}
	layer := map[string]bool{}
	for i, l := range p.Layers {
		if !csPattern.MatchString(l.Name) {
			return fmt.Errorf("pstate: layer %d name %q is not a code string", i+1, l.Name)
		}
		if layer[l.Name] {
			return fmt.Errorf("pstate: layer %q is given twice", l.Name)
		}
		layer[l.Name] = true
	}
	for i, t := range p.Texts {
		if !layer[t.Layer] {
			return fmt.Errorf("pstate: text %d names the layer %q, which Layers does not have", i+1, t.Layer)
		}
		for _, a := range t.Applies {
			if err := known(a); err != nil {
				return fmt.Errorf("text %d: %w", i+1, err)
			}
		}
		if t.Box == nil && t.Anchor == nil {
			return fmt.Errorf("pstate: text %d has neither a bounding box nor an anchor point", i+1)
		}
		if (t.Box != nil && t.BoxUnits == "") || (t.Anchor != nil && t.AnchorUnits == "") {
			return fmt.Errorf("pstate: text %d has a box or anchor with no units", i+1)
		}
		if t.Value == "" {
			return fmt.Errorf("pstate: text %d has no text", i+1)
		}
	}
	for i, g := range p.Graphics {
		if !layer[g.Layer] {
			return fmt.Errorf("pstate: graphic %d names the layer %q, which Layers does not have", i+1, g.Layer)
		}
		for _, a := range g.Applies {
			if err := known(a); err != nil {
				return fmt.Errorf("graphic %d: %w", i+1, err)
			}
		}
		if g.Units != "PIXEL" && g.Units != "DISPLAY" {
			return fmt.Errorf("pstate: graphic %d has the units %q, not PIXEL or DISPLAY", i+1, g.Units)
		}
		n := len(g.Points)
		bad := ""
		switch g.Type {
		case "POINT":
			if n != 1 {
				bad = "one point"
			}
		case "CIRCLE":
			if n != 2 {
				bad = "two points (the center and a point on the circle)"
			}
		case "ELLIPSE":
			if n != 4 {
				bad = "four points (the ends of the major and minor axes)"
			}
		case "POLYLINE", "INTERPOLATED":
			if n < 2 {
				bad = "at least two points"
			}
		default:
			return fmt.Errorf("pstate: graphic %d has the type %q", i+1, g.Type)
		}
		if bad != "" {
			return fmt.Errorf("pstate: graphic %d is a %s and needs %s, not %d", i+1, g.Type, bad, n)
		}
	}
	if len(p.Texts)+len(p.Graphics)+len(p.Overlays) > 0 && len(p.Layers) == 0 {
		return errors.New("pstate: annotations and overlays need Layers")
	}
	seen := map[uint16]bool{}
	for _, o := range p.Overlays {
		switch {
		case o.Group < 0x6000 || o.Group > 0x601E || o.Group%2 != 0:
			return fmt.Errorf("pstate: overlay group %04X; it is 6000 to 601E, even", o.Group)
		case seen[o.Group]:
			return fmt.Errorf("pstate: overlay %04X is activated twice", o.Group)
		case !slices.ContainsFunc(p.Layers, func(l Layer) bool { return l.Name == o.Layer }):
			return fmt.Errorf("pstate: overlay %04X names the layer %q, which is not in Layers", o.Group, o.Layer)
		case o.Group == bitmapShutterGroup && p.Shutter != nil && p.Shutter.Bitmap != nil:
			return fmt.Errorf("pstate: overlay %04X is the group the bitmap shutter is written in", o.Group)
		case o.Plane != nil && len(o.Plane.Bits) != o.Plane.Rows*o.Plane.Columns:
			return fmt.Errorf("pstate: overlay %04X has the wrong number of bits for its size", o.Group)
		}
		seen[o.Group] = true
	}
	// What each IOD does not have.
	switch p.Kind {
	case Grayscale:
		if len(p.ICCProfile) > 0 || p.Palette != nil {
			return errors.New("pstate: a grayscale presentation state has no ICC profile or palette")
		}
		if p.Shutter != nil && p.Shutter.CIELab != nil {
			return errors.New("pstate: a grayscale presentation state's shutter has a gray value, not a CIELab color")
		}
	case Color:
		if p.ModalityLUT != nil || len(p.VOIs) > 0 || p.PresentationLUT != nil || p.Palette != nil {
			return errors.New("pstate: a color presentation state has no Modality LUT, VOI LUT, Presentation LUT or palette (PS3.3 A.33.2)")
		}
	case PseudoColor:
		if p.Palette == nil {
			return errors.New("pstate: a pseudo-color presentation state needs a palette")
		}
		if p.PresentationLUT != nil {
			return errors.New("pstate: a pseudo-color presentation state has no Presentation LUT")
		}
	}
	if p.Shutter != nil {
		s := p.Shutter
		if s.Rect == nil && s.Circle == nil && len(s.Polygon) == 0 && s.Bitmap == nil {
			return errors.New("pstate: the shutter has no shape")
		}
		if s.Bitmap != nil && (s.Rect != nil || s.Circle != nil || len(s.Polygon) > 0) {
			return errors.New("pstate: a bitmap shutter cannot be combined with another shape")
		}
		if s.Bitmap != nil && len(s.Bitmap.Bits) != s.Bitmap.Rows*s.Bitmap.Columns {
			return errors.New("pstate: the bitmap shutter has the wrong number of bits for its size")
		}
		if len(s.Polygon) == 1 || (len(s.Polygon) > 0 && len(s.Polygon) < 3) {
			return errors.New("pstate: a polygonal shutter needs at least three vertices")
		}
	}
	return nil
}

// relationship writes the Referenced Series Sequence from the references.
func (w *writer) relationship(ds *dataset.Dataset, refs []derive.InstanceRef) {
	var order []string
	bySeries := map[string][]derive.InstanceRef{}
	for _, r := range refs {
		if _, ok := bySeries[r.SeriesUID]; !ok {
			order = append(order, r.SeriesUID)
		}
		bySeries[r.SeriesUID] = append(bySeries[r.SeriesUID], r)
	}
	var items []*dataset.Dataset
	for _, s := range order {
		item := dataset.NewDataset()
		w.set(item, tagSeriesUID, dataelem.UI, s)
		var imgs []*dataset.Dataset
		for _, r := range bySeries[s] {
			imgs = append(imgs, refItem(r))
		}
		w.seq(item, tagRefImageSeq, imgs...)
		items = append(items, item)
	}
	w.seq(ds, tagRefSeriesSeq, items...)
}

// refItem is an item of a Referenced Image Sequence: class, instance, frames.
func refItem(r derive.InstanceRef) *dataset.Dataset {
	item := dataset.NewDataset()
	_ = item.Add(dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, r.SOPClassUID))
	_ = item.Add(dataelem.NewDataElement(tagRefSOPInstance, dataelem.UI, r.SOPInstanceUID))
	if len(r.Frames) > 0 {
		_ = item.Add(dataelem.NewDataElement(tagRefFrame, dataelem.IS, r.Frames))
	}
	return item
}

// appliesTo writes the Referenced Image Sequence of an item that names images.
func (w *writer) appliesTo(item *dataset.Dataset, applies []derive.InstanceRef) {
	if len(applies) == 0 {
		return
	}
	var imgs []*dataset.Dataset
	for _, a := range applies {
		imgs = append(imgs, refItem(a))
	}
	w.seq(item, tagRefImageSeq, imgs...)
}

func lutItems(w *writer, l *LUT, typeTag tag.Tag) *dataset.Dataset {
	item := dataset.NewDataset()
	entries := len(l.Data)
	if entries == 1<<16 {
		entries = 0
	}
	vr := dataelem.US
	if l.FirstMapped < 0 {
		vr = dataelem.SS
	}
	w.set(item, tagLUTDescriptor, vr, words(entries, l.FirstMapped, l.Bits))
	if l.Explanation != "" {
		w.set(item, tagLUTExplanation, dataelem.LO, l.Explanation)
	}
	if typeTag != 0 {
		w.set(item, typeTag, dataelem.LO, l.Type)
	}
	w.set(item, tagLUTData, dataelem.OW, wordsOf(l.Data))
	return item
}

// words are 16-bit values as little-endian bytes, which every reader of a data
// set in memory takes whatever the VR (a LUT Descriptor is US or SS, its data
// US or OW).
func words(v ...int) []byte {
	out := make([]byte, 2*len(v))
	for i, x := range v {
		out[2*i], out[2*i+1] = byte(x), byte(x>>8)
	}
	return out
}

func wordsOf(v []uint16) []byte {
	out := make([]byte, 2*len(v))
	for i, x := range v {
		out[2*i], out[2*i+1] = byte(x), byte(x>>8)
	}
	return out
}

func (w *writer) checkLUT(l *LUT, what string) {
	if w.err != nil {
		return
	}
	if len(l.Data) == 0 || len(l.Data) > 1<<16 {
		w.err = fmt.Errorf("pstate: the %s has %d entries, not 1 to 65536", what, len(l.Data))
	} else if l.Bits < 1 || l.Bits > 16 {
		w.err = fmt.Errorf("pstate: the %s has %d bits per entry, not 1 to 16", what, l.Bits)
	}
}

// grayscaleModules writes the Modality LUT, Softcopy VOI LUT and Softcopy
// Presentation LUT of a grayscale or pseudo-color state.
func (w *writer) grayscaleModules() {
	p, ds := w.p, w.ds
	if m := p.ModalityLUT; m != nil {
		w.modality(ds, m)
	}
	if len(p.VOIs) > 0 {
		var items []*dataset.Dataset
		for _, v := range p.VOIs {
			item := dataset.NewDataset()
			w.appliesTo(item, v.Applies)
			if v.Window != nil {
				w.setDS(item, tagWindowCenter, v.Window.Center)
				w.setDS(item, tagWindowWidth, v.Window.Width)
				if v.Window.Explanation != "" {
					w.set(item, tagWindowExplain, dataelem.LO, v.Window.Explanation)
				}
				if v.Window.Function != "" {
					w.set(item, tagVOIFunction, dataelem.CS, v.Window.Function)
				}
			} else {
				w.checkLUT(v.LUT, "VOI LUT")
				if w.err == nil {
					w.seq(item, tagVOILUTSeq, lutItems(w, v.LUT, 0))
				}
			}
			items = append(items, item)
		}
		w.seq(ds, tagVOISeq, items...)
	}
	if pl := p.PresentationLUT; pl != nil && p.Kind == Grayscale {
		switch {
		case pl.LUT != nil:
			w.checkLUT(pl.LUT, "Presentation LUT")
			if w.err == nil {
				w.seq(ds, tagPresLUTSeq, lutItems(w, pl.LUT, 0))
			}
		case pl.Shape == "IDENTITY" || pl.Shape == "INVERSE":
			w.set(ds, tagPresLUTShape, dataelem.CS, pl.Shape)
		default:
			w.err = fmt.Errorf("pstate: Presentation LUT Shape %q is not IDENTITY or INVERSE", pl.Shape)
		}
	}
}

func (w *writer) modality(ds *dataset.Dataset, m *ModalityLUT) {
	if m.LUT != nil {
		w.checkLUT(m.LUT, "Modality LUT")
		if w.err == nil {
			w.seq(ds, tagModalityLUTSeq, lutItems(w, m.LUT, tagModalityLUTType))
		}
	}
	if m.Rescale {
		w.setDS(ds, tagRescaleIntercept, m.Intercept)
		w.setDS(ds, tagRescaleSlope, m.Slope)
		typ := m.Type
		if typ == "" {
			typ = "US"
		}
		w.set(ds, tagRescaleType, dataelem.LO, typ)
	}
}

func (w *writer) shutter(ds *dataset.Dataset, s *Shutter, kind Kind) {
	var shapes []string
	if s.Bitmap != nil {
		shapes = []string{"BITMAP"}
		w.set(ds, tagShutterOverlay, dataelem.US, uint16(bitmapShutterGroup))
		w.plane(ds, bitmapShutterGroup, s.Bitmap, [2]int{1, 1})
	}
	if s.Rect != nil {
		shapes = append(shapes, "RECTANGULAR")
		w.set(ds, tagShutterLeft, dataelem.IS, s.Rect[0])
		w.set(ds, tagShutterRight, dataelem.IS, s.Rect[1])
		w.set(ds, tagShutterUpper, dataelem.IS, s.Rect[2])
		w.set(ds, tagShutterLower, dataelem.IS, s.Rect[3])
	}
	if s.Circle != nil {
		shapes = append(shapes, "CIRCULAR")
		w.set(ds, tagShutterCenter, dataelem.IS, []int{s.Circle.Center[1], s.Circle.Center[0]})
		w.set(ds, tagShutterRadius, dataelem.IS, s.Circle.Radius)
	}
	if len(s.Polygon) > 0 {
		shapes = append(shapes, "POLYGONAL")
		flat := make([]int, 0, 2*len(s.Polygon))
		for _, v := range s.Polygon {
			flat = append(flat, v[1], v[0])
		}
		w.set(ds, tagShutterVertices, dataelem.IS, flat)
	}
	w.set(ds, tagShutterShape, dataelem.CS, shapes)
	// PS3.3 Table C.11.12-1: Shutter Presentation Value is Type 1C when a shutter
	// is there, in every presentation state; the Shutter Presentation Color
	// CIELab Value is Type 1C there too when the SOP Class is not Grayscale
	// Softcopy Presentation State. A state that is not grayscale holds both: the
	// gray for a grayscale display, the CIELab for a color one. A missing one is
	// black (0; L* 0 with a* and b* at the middle, 0x8080).
	gray := uint16(0)
	if s.Value != nil {
		gray = *s.Value
	}
	w.set(ds, tagShutterValue, dataelem.US, gray)
	if kind != Grayscale {
		lab := [3]uint16{0, 0x8080, 0x8080}
		if s.CIELab != nil {
			lab = *s.CIELab
		}
		w.set(ds, tagShutterCIELab, dataelem.US, lab[:])
	}
}

// bitmapShutterGroup is the overlay group a bitmap shutter is written in.
const bitmapShutterGroup = 0x6000

// plane writes an overlay plane (C.9.2) of one frame in group g.
func (w *writer) plane(ds *dataset.Dataset, g uint16, b *Bitmap, origin [2]int) {
	bits := make([]byte, (len(b.Bits)+7)/8)
	for i, set := range b.Bits {
		if set {
			bits[i>>3] |= 1 << (uint(i) & 7)
		}
	}
	w.set(ds, tag.New(g, 0x0010), dataelem.US, uint16(b.Rows))
	w.set(ds, tag.New(g, 0x0011), dataelem.US, uint16(b.Columns))
	w.set(ds, tag.New(g, 0x0040), dataelem.CS, "G")
	w.set(ds, tag.New(g, 0x0050), dataelem.SS, []int{origin[0], origin[1]})
	w.set(ds, tag.New(g, 0x0100), dataelem.US, uint16(1))
	w.set(ds, tag.New(g, 0x0102), dataelem.US, uint16(0))
	w.set(ds, tag.New(g, 0x3000), dataelem.OB, bits)
}

// overlays writes the Overlay Activation module (C.11.7), and the planes
// the state holds (C.9.2).
func (w *writer) overlays() {
	for _, o := range w.p.Overlays {
		if o.Plane != nil {
			origin := o.Origin
			if origin == [2]int{} {
				origin = [2]int{1, 1}
			}
			w.plane(w.ds, o.Group, o.Plane, origin)
		}
		w.set(w.ds, tag.New(o.Group, 0x1001), dataelem.CS, o.Layer)
	}
}

// displayedAreas writes the Displayed Area module, which is mandatory. When
// the state gives no area, each image is shown whole: one item for each size
// and pixel shape among the images, naming its images when there is more than
// one (PS3.3 C.10.4: an item without a Referenced Image Sequence applies to
// all of them).
func (w *writer) displayedAreas(sources []*dataset.Dataset, refs []derive.InstanceRef) {
	areas := w.p.DisplayedAreas
	if len(areas) == 0 {
		areas = wholeAreas(sources, refs)
		if areas == nil {
			w.err = errors.New("pstate: no displayed area is given and a source has no Rows and Columns to take one from")
			return
		}
	}
	var items []*dataset.Dataset
	for _, a := range areas {
		item := dataset.NewDataset()
		w.appliesTo(item, a.Applies)
		w.set(item, tagAreaTLHC, dataelem.SL, []int{a.TLHC[0], a.TLHC[1]})
		w.set(item, tagAreaBRHC, dataelem.SL, []int{a.BRHC[0], a.BRHC[1]})
		w.set(item, tagSizeMode, dataelem.CS, a.Mode)
		switch {
		case a.PixelSpacing != nil:
			w.setDS(item, tagPresPixelSpacing, a.PixelSpacing[:]...)
		case a.AspectRatio != nil:
			w.set(item, tagPresPixelAspect, dataelem.IS, a.AspectRatio[:])
		default:
			// DCMTK and dciodvfy both ask for the spacing or the aspect ratio;
			// the shape of the pixels of the first image the area is for says
			// the same as the image does.
			img, frame := areaImage(sources, a.Applies)
			w.set(item, tagPresPixelAspect, dataelem.IS, aspectOf(img, frame))
		}
		if a.Mode == "MAGNIFY" {
			w.set(item, tagPresPixelMagn, dataelem.FL, a.Magnification)
		}
		items = append(items, item)
	}
	w.seq(w.ds, tagDisplayedAreaSeq, items...)
}

// wholeAreas is one SCALE TO FIT area for each size and pixel shape among the
// sources the state refers to (all of them when it refers to none given), nil
// when one has no Rows or Columns. Each area
// names its images only when there is more than one area, and says nothing of
// the pixel shape, which displayedAreas takes from its first image.
func wholeAreas(sources []*dataset.Dataset, refs []derive.InstanceRef) []DisplayedArea {
	referred := map[string]bool{}
	for _, r := range refs {
		referred[r.SOPInstanceUID] = true
	}
	type shape struct {
		rows, cols int
		aspect     [2]int
	}
	shown := sources
	if some := slices.DeleteFunc(slices.Clone(sources), func(s *dataset.Dataset) bool {
		return !referred[s.TextOrEmpty(tag.New(0x0008, 0x0018))]
	}); len(some) > 0 {
		shown = some
	}
	var order []shape
	groups := map[shape][]derive.InstanceRef{}
	for _, s := range shown {
		uid := s.TextOrEmpty(tag.New(0x0008, 0x0018))
		rows, _ := s.Uint(tag.New(0x0028, 0x0010))
		cols, _ := s.Uint(tag.New(0x0028, 0x0011))
		if rows == 0 || cols == 0 {
			return nil
		}
		a := aspectOf(s, 0)
		k := shape{int(rows), int(cols), [2]int{a[0], a[1]}}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], derive.InstanceRef{
			SOPClassUID:    s.TextOrEmpty(tag.New(0x0008, 0x0016)),
			SOPInstanceUID: uid,
		})
	}
	if len(order) == 0 {
		return nil
	}
	areas := make([]DisplayedArea, len(order))
	for i, k := range order {
		areas[i] = DisplayedArea{TLHC: [2]int{1, 1}, BRHC: [2]int{k.cols, k.rows}, Mode: "SCALE TO FIT"}
		if len(order) > 1 {
			areas[i].Applies = groups[k]
		}
	}
	return areas
}

// areaImage is the first source an area applies to and the frame of it,
// counted from 0: the first source when the area applies to all of them or
// names none that is given.
func areaImage(sources []*dataset.Dataset, applies []derive.InstanceRef) (*dataset.Dataset, int) {
	for _, a := range applies {
		for _, s := range sources {
			if s.TextOrEmpty(tag.New(0x0008, 0x0018)) != a.SOPInstanceUID {
				continue
			}
			if len(a.Frames) > 0 && a.Frames[0] > 0 {
				return s, a.Frames[0] - 1
			}
			return s, 0
		}
	}
	return sources[0], 0
}

// aspectOf is the Presentation Pixel Aspect Ratio (row spacing to column
// spacing) of a frame of an image, counted from 0, as two whole numbers: 1\1
// for square pixels or an image that says nothing of their shape. The shape
// is read as Dataset.PixelAspect reads it, from the frame's functional groups,
// the pixel spacings or Pixel Aspect Ratio.
func aspectOf(img *dataset.Dataset, frame int) []int {
	r := img.PixelAspect(frame)
	a, b := int(math.Round(r*1000)), 1000
	if a <= 0 {
		return []int{1, 1}
	}
	g, h := a, b
	for h != 0 {
		g, h = h, g%h
	}
	return []int{a / g, b / g}
}

func (w *writer) layers() {
	if len(w.p.Layers) == 0 {
		return
	}
	var items []*dataset.Dataset
	for _, l := range w.p.Layers {
		item := dataset.NewDataset()
		w.set(item, tagLayerName, dataelem.CS, l.Name)
		w.set(item, tagLayerOrder, dataelem.IS, l.Order)
		if l.Gray != nil {
			w.set(item, tagLayerGray, dataelem.US, *l.Gray)
		}
		if l.CIELab != nil {
			w.set(item, tagLayerCIELab, dataelem.US, l.CIELab[:])
		}
		if l.Description != "" {
			w.set(item, tagLayerDesc, dataelem.LO, l.Description)
		}
		items = append(items, item)
	}
	w.seq(w.ds, tagLayerSeq, items...)
}

func key(layer string, applies []derive.InstanceRef) string {
	var b strings.Builder
	b.WriteString(layer)
	for _, a := range applies {
		b.WriteString("|" + a.SOPInstanceUID)
		for _, f := range a.Frames {
			b.WriteString("," + strconv.Itoa(f))
		}
	}
	return b.String()
}

// annotations writes the Graphic Annotation module: one item for each layer and
// set of images, with the texts and graphics of it in the order given.
func (w *writer) annotations() {
	p := w.p
	type group struct {
		layer   string
		applies []derive.InstanceRef
		texts   []*dataset.Dataset
		graphs  []*dataset.Dataset
	}
	var groups []*group
	find := func(layer string, applies []derive.InstanceRef) *group {
		k := key(layer, applies)
		for _, g := range groups {
			if key(g.layer, g.applies) == k {
				return g
			}
		}
		g := &group{layer: layer, applies: applies}
		groups = append(groups, g)
		return g
	}
	for _, t := range p.Texts {
		g := find(t.Layer, t.Applies)
		item := dataset.NewDataset()
		if t.Box != nil {
			w.set(item, tagBoxUnits, dataelem.CS, t.BoxUnits)
		}
		if t.Anchor != nil {
			w.set(item, tagAnchorUnits, dataelem.CS, t.AnchorUnits)
		}
		w.set(item, tagTextValue, dataelem.ST, t.Value)
		if t.Box != nil {
			w.set(item, tagBoxTLHC, dataelem.FL, []float32{t.Box[0], t.Box[1]})
			w.set(item, tagBoxBRHC, dataelem.FL, []float32{t.Box[2], t.Box[3]})
			j := t.Justify
			if j == "" {
				j = "LEFT"
			}
			w.set(item, tagBoxJustify, dataelem.CS, j)
		}
		if t.Anchor != nil {
			w.set(item, tagAnchorPoint, dataelem.FL, t.Anchor[:])
			vis := "N"
			if t.AnchorVisible {
				vis = "Y"
			}
			w.set(item, tagAnchorVisibility, dataelem.CS, vis)
		}
		g.texts = append(g.texts, item)
	}
	for _, gr := range p.Graphics {
		g := find(gr.Layer, gr.Applies)
		item := dataset.NewDataset()
		w.set(item, tagGraphicUnits, dataelem.CS, gr.Units)
		w.set(item, tagGraphicDimensions, dataelem.US, uint16(2))
		w.set(item, tagNumGraphicPoints, dataelem.US, uint16(len(gr.Points)))
		flat := make([]float32, 0, 2*len(gr.Points))
		for _, pt := range gr.Points {
			flat = append(flat, pt[0], pt[1])
		}
		w.set(item, tagGraphicData, dataelem.FL, flat)
		w.set(item, tagGraphicType, dataelem.CS, gr.Type)
		if gr.Type != "POINT" {
			filled := "N"
			if gr.Filled {
				filled = "Y"
			}
			w.set(item, tagGraphicFilled, dataelem.CS, filled)
		}
		g.graphs = append(g.graphs, item)
	}
	if len(groups) == 0 {
		return
	}
	var items []*dataset.Dataset
	for _, g := range groups {
		item := dataset.NewDataset()
		w.appliesTo(item, g.applies)
		w.set(item, tagLayerName, dataelem.CS, g.layer)
		if len(g.texts) > 0 {
			w.seq(item, tagTextSeq, g.texts...)
		}
		if len(g.graphs) > 0 {
			w.seq(item, tagGraphicSeq, g.graphs...)
		}
		items = append(items, item)
	}
	w.seq(w.ds, tagAnnotationSeq, items...)
}

func (w *writer) palette() {
	pal := w.p.Palette
	for _, c := range []struct {
		name  string
		l     *LUT
		d, dt tag.Tag
	}{{"red", &pal.Red, tagRedDescriptor, tagRedData}, {"green", &pal.Green, tagGreenDescriptor, tagGreenData}, {"blue", &pal.Blue, tagBlueDescriptor, tagBlueData}} {
		w.checkLUT(c.l, c.name+" palette")
		if w.err != nil {
			return
		}
		entries := len(c.l.Data)
		if entries == 1<<16 {
			entries = 0
		}
		vr := dataelem.US
		if c.l.FirstMapped < 0 {
			vr = dataelem.SS
		}
		w.set(w.ds, c.d, vr, words(entries, c.l.FirstMapped, c.l.Bits))
		w.set(w.ds, c.dt, dataelem.OW, wordsOf(c.l.Data))
	}
}
