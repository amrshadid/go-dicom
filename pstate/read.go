package pstate

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

// ErrNotPresentationState is wrapped by the error Read returns for a data set
// of another SOP class.
var ErrNotPresentationState = errors.New("pstate: not a presentation state")

// reader holds what reading needs while it goes: the series of each instance
// the Presentation State Relationship names, and the tags it has used.
type reader struct {
	ds       *dataset.Dataset
	study    string
	seriesOf map[string]string
	used     map[tag.Tag]bool
}

// Read reads a presentation state of any of the IODs of PS3.3 A.33. Anything
// the typed model does not cover is in Unmodeled; the error is for a data set
// that is no presentation state or has no references to read.
func Read(ds *dataset.Dataset) (*PresentationState, error) {
	if ds == nil {
		return nil, errors.New("pstate: no data set")
	}
	class := ds.TextOrEmpty(tagSOPClass)
	kind := kindOf(class)
	if kind == 0 {
		return nil, fmt.Errorf("%w: SOP Class UID %q", ErrNotPresentationState, class)
	}
	r := &reader{ds: ds, study: ds.TextOrEmpty(tagStudyUID), seriesOf: map[string]string{}, used: map[tag.Tag]bool{}}
	for _, t := range []tag.Tag{tagSOPClass, tagSOPInstance} {
		r.used[t] = true
	}
	p := &PresentationState{
		Kind:        kind,
		SOPClassUID: class, SOPInstanceUID: ds.TextOrEmpty(tagSOPInstance),
		Label:       ds.TextOrEmpty(tagContentLabel),
		Description: ds.TextOrEmpty(tagContentDesc),
		Creator:     ds.TextOrEmpty(tagContentCreator),
		Date:        ds.TextOrEmpty(tagCreationDate),
		Time:        ds.TextOrEmpty(tagCreationTime),
	}
	r.use(tagContentLabel, tagContentDesc, tagContentCreator, tagCreationDate, tagCreationTime, tagInstanceNumber)

	p.References = r.relationship(ds, true)
	if kind != Blending && kind != AdvancedBlending && kind != GrayscalePlanarMPR && kind != CompositingPlanarMPR {
		p.ModalityLUT = r.modalityLUT(ds)
		p.VOIs = r.vois(ds)
		p.PresentationLUT = r.presentationLUT(ds)
	}
	p.Shutter = r.shutter(ds)
	p.DisplayedAreas = r.displayedAreas(ds)
	if ds.Contains(tagRotation) || ds.Contains(tagFlip) {
		p.HasTransform = true
		if n, ok := ds.Uint(tagRotation); ok {
			p.Rotation = int(n)
		}
		p.Flip = strings.TrimSpace(ds.TextOrEmpty(tagFlip)) == "Y"
		r.use(tagRotation, tagFlip)
	}
	p.Layers = r.layers(ds)
	p.Texts, p.Graphics = r.annotations(ds)
	p.Overlays = r.overlays(ds)
	if b, ok := ds.Get(tagICCProfile); ok {
		if raw, ok := b.Bytes(); ok {
			p.ICCProfile = append([]byte(nil), raw...)
		}
		r.use(tagICCProfile, tagColorSpace)
	}
	if kind == PseudoColor || ds.Contains(tagRedDescriptor) {
		p.Palette = r.palette(ds)
	}
	switch kind {
	case Blending:
		p.Blending = r.blending(ds)
	case AdvancedBlending:
		p.AdvancedBlending = r.advancedBlending(ds)
	case GrayscalePlanarMPR, CompositingPlanarMPR:
		p.PlanarMPR = r.planarMPR(ds)
	case XAXRF:
		p.FrameShutters = r.frameShutters(ds)
		p.Masks = r.masks(ds)
	case VariableModalityLUT:
		p.VariableModality = r.variableModality(ds)
	}
	p.Unmodeled = r.unmodeled()
	return p, nil
}

func (r *reader) use(ts ...tag.Tag) {
	for _, t := range ts {
		r.used[t] = true
	}
}

// relationship reads a Presentation State Relationship (Referenced Series
// Sequence). It records the series of each instance when asked.
func (r *reader) relationship(item *dataset.Dataset, record bool) []derive.InstanceRef {
	r.use(tagRefSeriesSeq)
	var out []derive.InstanceRef
	for _, s := range item.Items(tagRefSeriesSeq) {
		series := s.TextOrEmpty(tagSeriesUID)
		for _, img := range s.Items(tagRefImageSeq) {
			ref := derive.InstanceRef{
				StudyUID:       r.study,
				SeriesUID:      series,
				SOPClassUID:    img.TextOrEmpty(tagRefSOPClass),
				SOPInstanceUID: img.TextOrEmpty(tagRefSOPInstance),
				Frames:         img.Ints(tagRefFrame),
			}
			if record {
				r.seriesOf[ref.SOPInstanceUID] = series
			}
			out = append(out, ref)
		}
	}
	return out
}

// applies reads the Referenced Image Sequence of an item: the images it is for.
func (r *reader) applies(item *dataset.Dataset) []derive.InstanceRef {
	var out []derive.InstanceRef
	for _, img := range item.Items(tagRefImageSeq) {
		inst := img.TextOrEmpty(tagRefSOPInstance)
		out = append(out, derive.InstanceRef{
			StudyUID:       r.study,
			SeriesUID:      r.seriesOf[inst],
			SOPClassUID:    img.TextOrEmpty(tagRefSOPClass),
			SOPInstanceUID: inst,
			Frames:         img.Ints(tagRefFrame),
		})
	}
	return out
}

// lutOf reads a LUT Descriptor, LUT Data and Explanation of an item.
func lutOf(item *dataset.Dataset, typeTag tag.Tag) *LUT {
	desc := item.Ints(tagLUTDescriptor)
	elem, ok := item.Get(tagLUTData)
	if len(desc) != 3 || !ok {
		return nil
	}
	n := desc[0]
	if n <= 0 {
		n = 1 << 16
	}
	l := &LUT{FirstMapped: desc[1], Bits: desc[2], Explanation: item.TextOrEmpty(tagLUTExplanation)}
	if typeTag != 0 {
		l.Type = item.TextOrEmpty(typeTag)
	}
	raw, _ := elem.Bytes()
	switch {
	case len(raw) >= 2*n:
		l.Data = make([]uint16, n)
		for i := range l.Data {
			l.Data[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
		}
	case l.Bits <= 8 && len(raw) >= n:
		l.Data = make([]uint16, n)
		for i := range l.Data {
			l.Data[i] = uint16(raw[i])
		}
	default:
		return nil
	}
	return l
}

func (r *reader) modalityLUT(item *dataset.Dataset) *ModalityLUT {
	m := &ModalityLUT{}
	found := false
	if v := item.Floats(tagRescaleSlope); len(v) == 1 {
		m.Slope, found = v[0], true
		m.Rescale = true
	}
	if v := item.Floats(tagRescaleIntercept); len(v) == 1 {
		m.Intercept, found = v[0], true
		m.Rescale = true
	}
	m.Type = item.TextOrEmpty(tagRescaleType)
	if t := item.FirstItem(tagModalityLUTSeq); t != nil {
		m.LUT = lutOf(t, tagModalityLUTType)
		found = found || m.LUT != nil
	}
	r.use(tagRescaleSlope, tagRescaleIntercept, tagRescaleType, tagModalityLUTSeq)
	if !found {
		return nil
	}
	return m
}

func (r *reader) voiItem(it *dataset.Dataset) VOI {
	v := VOI{Applies: r.applies(it)}
	c, w := it.Floats(tagWindowCenter), it.Floats(tagWindowWidth)
	if len(c) > 0 && len(w) > 0 {
		v.Window = &Window{Center: c[0], Width: w[0], Function: strings.TrimSpace(it.TextOrEmpty(tagVOIFunction))}
		if e := it.Values(tagWindowExplain); len(e) > 0 {
			v.Window.Explanation = e[0]
		}
	}
	if t := it.FirstItem(tagVOILUTSeq); t != nil {
		v.LUT = lutOf(t, 0)
	}
	return v
}

func (r *reader) vois(ds *dataset.Dataset) []VOI {
	r.use(tagVOISeq)
	var out []VOI
	for _, it := range ds.Items(tagVOISeq) {
		out = append(out, r.voiItem(it))
	}
	return out
}

func (r *reader) presentationLUT(ds *dataset.Dataset) *PresentationLUT {
	r.use(tagPresLUTSeq, tagPresLUTShape)
	if t := ds.FirstItem(tagPresLUTSeq); t != nil {
		if l := lutOf(t, 0); l != nil {
			return &PresentationLUT{LUT: l}
		}
	}
	if s := strings.TrimSpace(ds.TextOrEmpty(tagPresLUTShape)); s != "" {
		return &PresentationLUT{Shape: s}
	}
	return nil
}

// shutter reads the shutter attributes of an item (the data set or an item of
// the Frame Display Shutter Sequence), nil when it has none.
func (r *reader) shutter(item *dataset.Dataset) *Shutter {
	shape := item.Values(tagShutterShape)
	if len(shape) == 0 {
		return nil
	}
	r.use(tagShutterShape, tagShutterLeft, tagShutterRight, tagShutterUpper, tagShutterLower, tagShutterCenter,
		tagShutterRadius, tagShutterVertices, tagShutterValue, tagShutterOverlay, tagShutterCIELab)
	s := &Shutter{}
	for _, kind := range shape {
		switch kind {
		case "RECTANGULAR":
			l, rt, u, lo := item.Ints(tagShutterLeft), item.Ints(tagShutterRight), item.Ints(tagShutterUpper), item.Ints(tagShutterLower)
			if len(l) == 1 && len(rt) == 1 && len(u) == 1 && len(lo) == 1 {
				s.Rect = &[4]int{l[0], rt[0], u[0], lo[0]}
			}
		case "CIRCULAR":
			c, rad := item.Ints(tagShutterCenter), item.Ints(tagShutterRadius)
			if len(c) == 2 && len(rad) == 1 {
				// The standard gives (row, column).
				s.Circle = &Circle{Center: [2]int{c[1], c[0]}, Radius: rad[0]}
			}
		case "POLYGONAL":
			v := item.Ints(tagShutterVertices)
			for i := 0; i+1 < len(v); i += 2 {
				s.Polygon = append(s.Polygon, [2]int{v[i+1], v[i]})
			}
		case "BITMAP":
			if g := item.Ints(tagShutterOverlay); len(g) == 1 {
				s.Bitmap = r.bitmap(g[0])
			}
		}
	}
	if v, ok := item.Uint(tagShutterValue); ok {
		x := uint16(v)
		s.Value = &x
	}
	if c := item.Ints(tagShutterCIELab); len(c) == 3 {
		s.CIELab = &[3]uint16{uint16(c[0]), uint16(c[1]), uint16(c[2])}
	}
	return s
}

// bitmap reads the overlay of the group the Shutter Overlay Group names. The
// shutter overlay's group number is 0x6000 + n for the group the value gives
// (0x6000 to 0x601E).
func (r *reader) bitmap(group int) *Bitmap {
	b, _ := r.plane(uint16(group))
	return b
}

// plane reads the first plane of overlay group g of the state and its
// Overlay Origin (row, column), nil when the state holds none, and marks
// the group's attributes used.
func (r *reader) plane(g uint16) (*Bitmap, [2]int) {
	for _, e := range []uint16{0x0010, 0x0011, 0x0040, 0x0045, 0x0050, 0x0051, 0x0100, 0x0102, 0x3000, 0x1001,
		0x0015, 0x0022, 0x1500} {
		r.used[tag.New(g, e)] = true
	}
	// The plane is read as every overlay is (Dataset.Overlays and
	// OverlayPlane); one that cannot be read is no bitmap.
	list, err := r.ds.Overlays()
	if err != nil {
		return nil, [2]int{}
	}
	for _, o := range list {
		if o.Group != g || o.Embedded || uint64(o.Rows)*uint64(o.Columns) > 1<<28 {
			continue
		}
		plane, ok, err := r.ds.OverlayPlane(o, o.FirstFrame-1)
		if err != nil || !ok {
			return nil, [2]int{}
		}
		b := &Bitmap{Rows: o.Rows, Columns: o.Columns, Bits: make([]bool, len(plane.Pix))}
		for i, a := range plane.Pix {
			b.Bits[i] = a != 0
		}
		return b, o.Origin
	}
	return nil, [2]int{}
}

// overlays reads the Overlay Activation module (C.11.7): each group that
// names a layer, with its plane when the state holds one.
func (r *reader) overlays(ds *dataset.Dataset) []OverlayActivation {
	var out []OverlayActivation
	for g := uint16(0x6000); g <= 0x601E; g += 2 {
		if !ds.Contains(tag.New(g, 0x1001)) {
			continue
		}
		a := OverlayActivation{Group: g, Layer: strings.TrimSpace(ds.TextOrEmpty(tag.New(g, 0x1001)))}
		if ds.Contains(tag.New(g, 0x3000)) {
			a.Plane, a.Origin = r.plane(g)
		}
		r.used[tag.New(g, 0x1001)] = true
		out = append(out, a)
	}
	return out
}

func (r *reader) displayedAreas(ds *dataset.Dataset) []DisplayedArea {
	r.use(tagDisplayedAreaSeq)
	var out []DisplayedArea
	for _, it := range ds.Items(tagDisplayedAreaSeq) {
		a := DisplayedArea{Applies: r.applies(it), Mode: strings.TrimSpace(it.TextOrEmpty(tagSizeMode))}
		if v := it.Ints(tagAreaTLHC); len(v) == 2 {
			a.TLHC = [2]int{v[0], v[1]}
		}
		if v := it.Ints(tagAreaBRHC); len(v) == 2 {
			a.BRHC = [2]int{v[0], v[1]}
		}
		if v := it.Floats(tagPresPixelSpacing); len(v) == 2 {
			a.PixelSpacing = &[2]float64{v[0], v[1]}
		}
		if v := it.Ints(tagPresPixelAspect); len(v) == 2 {
			a.AspectRatio = &[2]int{v[0], v[1]}
		}
		if v := it.Floats(tagPresPixelMagn); len(v) == 1 {
			a.Magnification = v[0]
		}
		out = append(out, a)
	}
	return out
}

func (r *reader) layers(ds *dataset.Dataset) []Layer {
	r.use(tagLayerSeq)
	var out []Layer
	for _, it := range ds.Items(tagLayerSeq) {
		l := Layer{Name: it.TextOrEmpty(tagLayerName), Description: it.TextOrEmpty(tagLayerDesc)}
		if v := it.Ints(tagLayerOrder); len(v) == 1 {
			l.Order = v[0]
		}
		if v := it.Ints(tagLayerGray); len(v) == 1 {
			g := uint16(v[0])
			l.Gray = &g
		}
		if v := it.Ints(tagLayerCIELab); len(v) == 3 {
			l.CIELab = &[3]uint16{uint16(v[0]), uint16(v[1]), uint16(v[2])}
		}
		out = append(out, l)
	}
	return out
}

func (r *reader) annotations(ds *dataset.Dataset) ([]Text, []Graphic) {
	r.use(tagAnnotationSeq)
	var texts []Text
	var graphics []Graphic
	for _, an := range ds.Items(tagAnnotationSeq) {
		layer := an.TextOrEmpty(tagLayerName)
		applies := r.applies(an)
		for _, t := range an.Items(tagTextSeq) {
			x := Text{
				Layer: layer, Applies: applies,
				BoxUnits:      strings.TrimSpace(t.TextOrEmpty(tagBoxUnits)),
				AnchorUnits:   strings.TrimSpace(t.TextOrEmpty(tagAnchorUnits)),
				Value:         t.TextOrEmpty(tagTextValue),
				Justify:       strings.TrimSpace(t.TextOrEmpty(tagBoxJustify)),
				AnchorVisible: strings.TrimSpace(t.TextOrEmpty(tagAnchorVisibility)) == "Y",
			}
			tl, br := t.Floats(tagBoxTLHC), t.Floats(tagBoxBRHC)
			if len(tl) == 2 && len(br) == 2 {
				x.Box = &[4]float32{float32(tl[0]), float32(tl[1]), float32(br[0]), float32(br[1])}
			}
			if a := t.Floats(tagAnchorPoint); len(a) == 2 {
				x.Anchor = &[2]float32{float32(a[0]), float32(a[1])}
			}
			texts = append(texts, x)
		}
		for _, g := range an.Items(tagGraphicSeq) {
			x := Graphic{
				Layer: layer, Applies: applies,
				Units:  strings.TrimSpace(g.TextOrEmpty(tagGraphicUnits)),
				Type:   strings.TrimSpace(g.TextOrEmpty(tagGraphicType)),
				Filled: strings.TrimSpace(g.TextOrEmpty(tagGraphicFilled)) == "Y",
			}
			flat := g.Floats(tagGraphicData)
			for i := 0; i+1 < len(flat); i += 2 {
				x.Points = append(x.Points, [2]float32{float32(flat[i]), float32(flat[i+1])})
			}
			graphics = append(graphics, x)
		}
	}
	return texts, graphics
}

func (r *reader) palette(ds *dataset.Dataset) *Palette {
	r.use(tagRedDescriptor, tagGreenDescriptor, tagBlueDescriptor, tagRedData, tagGreenData, tagBlueData)
	read := func(desc, data tag.Tag) LUT {
		d := ds.Ints(desc)
		elem, ok := ds.Get(data)
		l := LUT{}
		if len(d) != 3 || !ok {
			return l
		}
		n := d[0]
		if n <= 0 {
			n = 1 << 16
		}
		l.FirstMapped, l.Bits = d[1], d[2]
		raw, _ := elem.Bytes()
		if len(raw) >= 2*n {
			l.Data = make([]uint16, n)
			for i := range l.Data {
				l.Data[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
			}
		}
		return l
	}
	return &Palette{Red: read(tagRedDescriptor, tagRedData), Green: read(tagGreenDescriptor, tagGreenData), Blue: read(tagBlueDescriptor, tagBlueData)}
}

func (r *reader) blending(ds *dataset.Dataset) *BlendingDetails {
	r.use(tagBlendingSeq, tagRelativeOpacity, tagRefRegistration)
	b := &BlendingDetails{}
	if v := ds.Floats(tagRelativeOpacity); len(v) == 1 {
		b.RelativeOpacity = v[0]
	}
	for _, reg := range ds.Items(tagRefRegistration) {
		b.Registrations = append(b.Registrations, derive.InstanceRef{
			SOPClassUID: reg.TextOrEmpty(tagRefSOPClass), SOPInstanceUID: reg.TextOrEmpty(tagRefSOPInstance),
		})
	}
	for _, it := range ds.Items(tagBlendingSeq) {
		in := BlendInput{Position: strings.TrimSpace(it.TextOrEmpty(tagBlendingPosition)), StudyUID: it.TextOrEmpty(tagStudyUID)}
		sub := &reader{ds: ds, study: in.StudyUID, seriesOf: r.seriesOf, used: map[tag.Tag]bool{}}
		in.References = sub.relationship(it, true)
		in.ModalityLUT = sub.modalityLUT(it)
		in.VOIs = sub.vois(it)
		b.Inputs = append(b.Inputs, in)
	}
	return b
}

// advancedBlending reads the Advanced Blending Presentation State and
// Display modules (PS3.3 C.11.33, C.11.34).
func (r *reader) advancedBlending(ds *dataset.Dataset) *AdvancedBlendingDetails {
	r.use(tagAdvancedBlendSeq, tagBlendDisplaySeq, tagPixelPresentation, tagFrameOfReference)
	b := &AdvancedBlendingDetails{FrameOfReferenceUID: ds.TextOrEmpty(tagFrameOfReference)}
	for _, it := range ds.Items(tagAdvancedBlendSeq) {
		in := AdvancedInput{StudyUID: it.TextOrEmpty(tagStudyUID), SeriesUID: it.TextOrEmpty(tagSeriesUID)}
		if n, ok := it.Uint(tagBlendInputNumber); ok {
			in.Number = int(n)
		}
		sub := &reader{ds: ds, study: in.StudyUID, seriesOf: map[string]string{}, used: map[tag.Tag]bool{}}
		for _, img := range it.Items(tagRefImageSeq) {
			uid := img.TextOrEmpty(tagRefSOPInstance)
			sub.seriesOf[uid] = in.SeriesUID
			in.References = append(in.References, derive.InstanceRef{
				StudyUID: in.StudyUID, SeriesUID: in.SeriesUID,
				SOPClassUID: img.TextOrEmpty(tagRefSOPClass), SOPInstanceUID: uid, Frames: img.Ints(tagRefFrame),
			})
		}
		if reg := it.FirstItem(tagRefRegistration); reg != nil {
			in.Registration = &derive.InstanceRef{
				SOPClassUID: reg.TextOrEmpty(tagRefSOPClass), SOPInstanceUID: reg.TextOrEmpty(tagRefSOPInstance),
			}
		}
		in.VOIs = sub.vois(it)
		if pal := it.FirstItem(tagPaletteSeq); pal != nil {
			in.Palette = sub.palette(pal)
		}
		for _, th := range it.Items(tagThresholdSeq) {
			t := Threshold{Type: strings.TrimSpace(th.TextOrEmpty(tagThresholdType))}
			for _, v := range th.Items(tagThresholdValueSeq) {
				t.Values = append(t.Values, v.Floats(tagThresholdValue)...)
			}
			in.Thresholds = append(in.Thresholds, t)
		}
		in.TimeSeries = strings.TrimSpace(it.TextOrEmpty(tagTimeSeriesBlend)) == "TRUE"
		in.GeometryForDisplay = strings.TrimSpace(it.TextOrEmpty(tagGeometryDisplay)) == "TRUE"
		b.Inputs = append(b.Inputs, in)
	}
	for _, it := range ds.Items(tagBlendDisplaySeq) {
		step := BlendStep{Mode: strings.TrimSpace(it.TextOrEmpty(tagBlendingMode))}
		for _, in := range it.Items(tagBlendDisplayInput) {
			if n, ok := in.Uint(tagBlendInputNumber); ok {
				step.Inputs = append(step.Inputs, int(n))
			}
		}
		if v := it.Floats(tagRelativeOpacity); len(v) == 1 {
			step.RelativeOpacity = v[0]
		}
		if n, ok := it.Uint(tagBlendInputNumber); ok {
			step.Output = int(n)
		}
		b.Steps = append(b.Steps, step)
	}
	return b
}

// planarMPR reads the modules of a Planar MPR Volumetric Presentation
// State (PS3.3 A.80.1) that say what is drawn: the inputs (C.11.23), the
// plane (C.11.26) and the display (C.11.27).
func (r *reader) planarMPR(ds *dataset.Dataset) *PlanarMPRDetails {
	r.use(tagVolInputSetSeq, tagVolInputSeq, tagGlobalCrop, tagGlobalCropIndex, tagMPRStyle, tagMPRThicknessType,
		tagMPRSlabThickness, tagMPRTopLeft, tagMPRWidthDirection, tagMPRWidth, tagMPRHeightDir, tagMPRHeight,
		tagPixelPresentation, tagPresLUTShape, tagFrameOfReference, tagRefSeriesSeq, tagOtherStudiesSeq)
	m := &PlanarMPRDetails{
		FrameOfReferenceUID:  ds.TextOrEmpty(tagFrameOfReference),
		GlobalCrop:           strings.TrimSpace(ds.TextOrEmpty(tagGlobalCrop)) == "YES",
		Style:                strings.TrimSpace(ds.TextOrEmpty(tagMPRStyle)),
		ThicknessType:        strings.TrimSpace(ds.TextOrEmpty(tagMPRThicknessType)),
		PixelPresentation:    strings.TrimSpace(ds.TextOrEmpty(tagPixelPresentation)),
		PresentationLUTShape: strings.TrimSpace(ds.TextOrEmpty(tagPresLUTShape)),
	}
	if v := ds.Floats(tagMPRSlabThickness); len(v) == 1 {
		m.SlabThickness = v[0]
	}
	for _, f := range []struct {
		t   tag.Tag
		out *[3]float64
	}{{tagMPRTopLeft, &m.TopLeft}, {tagMPRWidthDirection, &m.WidthDirection}, {tagMPRHeightDir, &m.HeightDirection}} {
		if v := ds.Floats(f.t); len(v) == 3 {
			copy(f.out[:], v)
		}
	}
	if v := ds.Floats(tagMPRWidth); len(v) == 1 {
		m.Width = v[0]
	}
	if v := ds.Floats(tagMPRHeight); len(v) == 1 {
		m.Height = v[0]
	}
	// The study and series of each instance, from the Common Instance
	// Reference module (C.12.2).
	type place struct{ study, series string }
	where := map[string]place{}
	note := func(study string, item *dataset.Dataset) {
		for _, s := range item.Items(tagRefSeriesSeq) {
			series := s.TextOrEmpty(tagSeriesUID)
			for _, inst := range s.Items(tagRefInstanceSeq) {
				where[inst.TextOrEmpty(tagRefSOPInstance)] = place{study, series}
			}
		}
	}
	note(r.study, ds)
	for _, st := range ds.Items(tagOtherStudiesSeq) {
		note(st.TextOrEmpty(tagStudyUID), st)
	}
	sets := map[string]*dataset.Dataset{}
	for _, set := range ds.Items(tagVolInputSetSeq) {
		sets[set.TextOrEmpty(tagVolInputSetUID)] = set
	}
	for _, it := range ds.Items(tagVolInputSeq) {
		in := VolumeInput{
			Crop:            strings.TrimSpace(it.TextOrEmpty(tagCrop)) == "YES",
			RenderingMethod: strings.TrimSpace(it.TextOrEmpty(tagRenderingMethod)),
		}
		if n, ok := it.Uint(tagVolInputNumber); ok {
			in.Number = int(n)
		}
		if set := sets[it.TextOrEmpty(tagVolInputSetUID)]; set != nil {
			in.InputType = strings.TrimSpace(set.TextOrEmpty(tagVolInputType))
			for _, img := range set.Items(tagRefImageSeq) {
				uid := img.TextOrEmpty(tagRefSOPInstance)
				at := where[uid]
				if in.SeriesUID == "" {
					in.StudyUID, in.SeriesUID = at.study, at.series
				}
				in.References = append(in.References, derive.InstanceRef{StudyUID: at.study, SeriesUID: at.series,
					SOPClassUID: img.TextOrEmpty(tagRefSOPClass), SOPInstanceUID: uid, Frames: img.Ints(tagRefFrame)})
			}
			if reg := set.FirstItem(tagRefRegistration); reg != nil {
				in.Registration = &derive.InstanceRef{SOPClassUID: reg.TextOrEmpty(tagRefSOPClass),
					SOPInstanceUID: reg.TextOrEmpty(tagRefSOPInstance)}
			}
		}
		if v := r.voiItem(it); v.Window != nil || v.LUT != nil {
			v.Applies = nil
			in.VOI = &v
		}
		m.Inputs = append(m.Inputs, in)
	}
	return m
}

func (r *reader) frameShutters(ds *dataset.Dataset) []FrameShutter {
	r.use(tagFrameShutterSeq)
	var out []FrameShutter
	for _, it := range ds.Items(tagFrameShutterSeq) {
		fs := FrameShutter{Applies: r.applies(it)}
		sub := &reader{ds: ds, study: r.study, seriesOf: r.seriesOf, used: map[tag.Tag]bool{}}
		if s := sub.shutter(it); s != nil {
			fs.Shutter = *s
		}
		out = append(out, fs)
	}
	return out
}

func (r *reader) masks(ds *dataset.Dataset) []Mask {
	r.use(tagMaskSeq)
	var out []Mask
	for _, it := range ds.Items(tagMaskSeq) {
		m := Mask{
			Applies:    r.applies(it),
			Operation:  strings.TrimSpace(it.TextOrEmpty(tagMaskOperation)),
			FrameRange: it.Ints(tagMaskFrameRange),
			MaskFrames: it.Ints(tagMaskFrames),
			TIDOffset:  1,
		}
		for _, item := range it.Items(tagIntensityLUTSeq) {
			m.IntensityLUTs = append(m.IntensityLUTs, IntensityLUT{
				FrameRange: item.Ints(tagLUTFrameRange),
				Function:   strings.TrimSpace(item.TextOrEmpty(tagLUTFunction)),
				LUT:        lutOf(item, 0),
			})
		}
		if v := it.Ints(tagContrastAveraging); len(v) == 1 {
			m.ContrastAveraging = v[0]
		}
		if v := it.Ints(tagTIDOffset); len(v) == 1 {
			m.TIDOffset = v[0]
		}
		for _, shift := range it.Items(tagPixelShiftSeq) {
			ps := PixelShift{FrameRange: shift.Ints(tagPixelShiftRange)}
			for _, region := range shift.Items(tagRegionShiftSeq) {
				var g dataset.MaskShiftRegion
				if v := region.Floats(tagMaskShift); len(v) == 2 {
					g.Shift = [2]float64{v[0], v[1]}
				}
				v := region.Floats(tagRegionVertices)
				for i := 0; i+1 < len(v); i += 2 {
					g.Vertices = append(g.Vertices, [2]float64{v[i], v[i+1]})
				}
				ps.Regions = append(ps.Regions, g)
			}
			m.PixelShifts = append(m.PixelShifts, ps)
		}
		out = append(out, m)
	}
	return out
}

func (r *reader) variableModality(ds *dataset.Dataset) []VariableModality {
	r.use(tagVariableModSeq)
	var out []VariableModality
	for _, it := range ds.Items(tagVariableModSeq) {
		v := VariableModality{Applies: r.applies(it)}
		if m := r.modalityLUT(it); m != nil {
			v.ModalityLUT = *m
		}
		out = append(out, v)
	}
	return out
}

// unmodeled is the top-level tags the reading did not use, leaving out the
// patient, study, series, equipment and SOP common attributes every object has.
func (r *reader) unmodeled() []tag.Tag {
	var out []tag.Tag
	for _, e := range r.ds.ElementsInTagOrder() {
		t, ok := e.Tag()
		if !ok || r.used[t] {
			continue
		}
		switch g := t.Group(); g {
		case 0x0002, 0x0008, 0x0010, 0x0012, 0x0013, 0x0018, 0x0020, 0x0032, 0x0038, 0x0040, 0x0400, 0xFFFC:
			continue
		}
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}
