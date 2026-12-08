package tid1500

import (
	"fmt"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// placer knows, for each instance the report names, which study and series it
// is in, and lists the ones the report used in the order it first named them.
type placer struct {
	known map[string]derive.InstanceRef
	used  map[string]bool
	order []derive.InstanceRef
}

func newPlacer(sources []*dataset.Dataset) (*placer, error) {
	refs, err := derive.RefsOf(sources)
	if err != nil {
		return nil, err
	}
	p := &placer{known: map[string]derive.InstanceRef{}, used: map[string]bool{}}
	for _, r := range refs {
		p.known[r.SOPInstanceUID] = r
	}
	return p, nil
}

// use records that the report names the instance, and returns it with its study
// and series filled in from the sources where the reference lacks them.
func (p *placer) use(ref derive.InstanceRef, what string) (derive.InstanceRef, error) {
	if ref.SOPClassUID == "" || ref.SOPInstanceUID == "" {
		return ref, fmt.Errorf("tid1500: %s has no SOP class or SOP instance UID", what)
	}
	if k, ok := p.known[ref.SOPInstanceUID]; ok {
		if ref.StudyUID == "" {
			ref.StudyUID = k.StudyUID
		}
		if ref.SeriesUID == "" {
			ref.SeriesUID = k.SeriesUID
		}
	}
	if ref.StudyUID == "" || ref.SeriesUID == "" {
		return ref, fmt.Errorf("tid1500: %s (%s) is in no study and series the writer knows: it is not among the sources and its reference gives neither (the evidence is arranged by them, PS3.3 C.17.2.2)", what, ref.SOPInstanceUID)
	}
	if !p.used[ref.SOPInstanceUID] {
		p.used[ref.SOPInstanceUID] = true
		whole := ref
		whole.Frames, whole.Segments = nil, nil
		p.order = append(p.order, whole)
	}
	return ref, nil
}

func (p *placer) evidence() ([]derive.InstanceRef, error) { return p.order, nil }

type builder struct {
	place   *placer
	sources []*dataset.Dataset
	images  []derive.InstanceRef // the images the groups name, for the library
	err     error
}

func (b *builder) fail(err error) {
	if b.err == nil {
		b.err = err
	}
}

func cp(c codes.Code) *codes.Code { return &c }

func codeItem(rel string, concept, value codes.Code) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeCode, RelationshipType: rel, ConceptName: cp(concept), Code: cp(value)}
}

func textItem(rel string, concept codes.Code, text string) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeText, RelationshipType: rel, ConceptName: cp(concept), Text: text}
}

func uidItem(rel string, concept codes.Code, value string) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeUIDRef, RelationshipType: rel, ConceptName: cp(concept), UID: value}
}

func numItem(rel string, concept codes.Code, text string, units codes.Code) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeNum, RelationshipType: rel, ConceptName: cp(concept),
		Measurement: &sr.Measurement{Value: text, Units: cp(units)}}
}

func container(rel string, concept codes.Code) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeContainer, RelationshipType: rel, ConceptName: cp(concept), ContinuityOfContent: "SEPARATE"}
}

// imageItem is an IMAGE item referring to an image or one of its frames, or to a
// frame and segment of a segmentation.
func imageItem(rel string, concept codes.Code, ref derive.InstanceRef) *sr.ContentItem {
	it := &sr.ContentItem{ValueType: sr.ValueTypeImage, RelationshipType: rel, ConceptName: cp(concept),
		Reference: &sr.Reference{SOPClassUID: ref.SOPClassUID, SOPInstanceUID: ref.SOPInstanceUID}}
	if len(ref.Frames) > 0 || len(ref.Segments) > 0 {
		it.ReferenceDetails = &sr.ReferenceDetails{Frames: ref.Frames, Segments: ref.Segments}
	}
	return it
}

// tree is the content tree of the report: the container of TID 1500.
func (b *builder) tree(r *Report) (*sr.ContentItem, error) {
	title := TitleImagingMeasurementReport
	if r.Title != nil {
		title = *r.Title
	}
	root := container("", title)
	root.RelationshipType = ""
	language := DefaultLanguage
	if r.Language != nil {
		language = *r.Language
	}
	add := func(it *sr.ContentItem) { root.Children = append(root.Children, it) }
	add(codeItem(sr.RelationshipHasConceptMod, LanguageOfContent, language))
	switch r.Observer.Kind {
	case PersonObserver:
		add(codeItem(sr.RelationshipHasObsContext, ObserverType, ObserverPerson))
		add(&sr.ContentItem{ValueType: sr.ValueTypePName, RelationshipType: sr.RelationshipHasObsContext, ConceptName: cp(PersonObserverName), PersonName: r.Observer.Name})
	case DeviceObserver:
		add(codeItem(sr.RelationshipHasObsContext, ObserverType, ObserverDevice))
		add(uidItem(sr.RelationshipHasObsContext, DeviceObserverUID, r.Observer.DeviceUID))
		if r.Observer.DeviceName != "" {
			add(textItem(sr.RelationshipHasObsContext, DeviceObserverName, r.Observer.DeviceName))
		}
	}
	for _, p := range r.Procedures {
		add(codeItem(sr.RelationshipHasConceptMod, ProcedureReported, p))
	}

	measurements := container(sr.RelationshipContains, ImagingMeasurements)
	for i := range r.Planar {
		measurements.Children = append(measurements.Children, b.planar(&r.Planar[i]))
	}
	for i := range r.Volumetric {
		measurements.Children = append(measurements.Children, b.volumetric(&r.Volumetric[i]))
	}
	for i := range r.ImageMeasurements {
		measurements.Children = append(measurements.Children, b.group(&r.ImageMeasurements[i]))
	}
	if b.err != nil {
		return nil, b.err
	}
	if library := b.library(); library != nil {
		add(library)
	} else if r.ImageLibraryItem != nil {
		add(r.ImageLibraryItem)
	}
	add(measurements)
	root.Children = append(root.Children, r.Unmodeled...)
	return root, b.err
}

// group is the Measurement Group container of TID 1501 with what every group has.
func (b *builder) group(g *Group) *sr.ContentItem {
	it := container(sr.RelationshipContains, MeasurementGroup)
	add := func(c *sr.ContentItem) { it.Children = append(it.Children, c) }
	trackingUID := g.TrackingUID
	if g.TrackingID != "" {
		add(textItem(sr.RelationshipHasObsContext, TrackingIdentifier, g.TrackingID))
	}
	if trackingUID == "" {
		trackingUID = uid.Generate()
	}
	add(uidItem(sr.RelationshipHasObsContext, TrackingUniqueIdentifier, trackingUID))
	if g.Finding != nil {
		add(codeItem(sr.RelationshipContains, FindingConcept, *g.Finding))
	}
	if g.Method != nil {
		add(codeItem(sr.RelationshipContains, MeasurementMethod, *g.Method))
	}
	for _, s := range g.FindingSites {
		site := codeItem(sr.RelationshipHasConceptMod, FindingSiteConcept, s.Site)
		if s.Laterality != nil {
			site.Children = append(site.Children, codeItem(sr.RelationshipHasConceptMod, LateralityConcept, *s.Laterality))
		}
		if s.Modifier != nil {
			site.Children = append(site.Children, codeItem(sr.RelationshipHasConceptMod, TopographicalModifier, *s.Modifier))
		}
		site.Children = append(site.Children, s.Unmodeled...)
		add(site)
	}
	if a := g.Algorithm; a != nil {
		add(textItem(sr.RelationshipHasConceptMod, AlgorithmName, a.Name))
		add(textItem(sr.RelationshipHasConceptMod, AlgorithmVersion, a.Version))
		if a.Manufacturer != "" {
			add(textItem(sr.RelationshipHasConceptMod, AlgorithmManufacturer, a.Manufacturer))
		}
		for _, p := range a.Parameters {
			add(textItem(sr.RelationshipHasConceptMod, AlgorithmParameters, p))
		}
	}
	return it
}

// finish appends the measurements, the evaluations and what was not modeled,
// which come after the region in the template.
func (b *builder) finish(it *sr.ContentItem, g *Group) *sr.ContentItem {
	for i := range g.Measurements {
		m := &g.Measurements[i]
		n := numItem(sr.RelationshipContains, m.Concept, setFloatKeep(m), m.Units)
		if m.Method != nil {
			n.Children = append(n.Children, codeItem(sr.RelationshipHasConceptMod, MeasurementMethod, *m.Method))
		}
		if m.Derivation != nil {
			n.Children = append(n.Children, codeItem(sr.RelationshipHasConceptMod, Derivation, *m.Derivation))
		}
		for _, mod := range m.Modifiers {
			n.Children = append(n.Children, codeItem(sr.RelationshipHasConceptMod, mod.Concept, mod.Value))
		}
		n.Children = append(n.Children, m.Unmodeled...)
		it.Children = append(it.Children, n)
	}
	for _, q := range g.Qualitative {
		it.Children = append(it.Children, codeItem(sr.RelationshipContains, q.Concept, q.Value))
	}
	it.Children = append(it.Children, g.Unmodeled...)
	return it
}

func (b *builder) planar(p *PlanarROI) *sr.ContentItem {
	it := b.group(&p.Group)
	if p.GeometricPurpose != nil {
		it.Children = append(it.Children, codeItem(sr.RelationshipContains, GeometricPurposeOfRegion, *p.GeometricPurpose))
	}
	switch {
	case p.SCoord != nil:
		img, err := b.place.use(*p.Image, "the image of a planar region")
		b.fail(err)
		b.images = append(b.images, img)
		region := &sr.ContentItem{ValueType: sr.ValueTypeSCoord, RelationshipType: sr.RelationshipContains, ConceptName: cp(ImageRegion), SCoord: p.SCoord}
		region.Children = append(region.Children, imageItem(sr.RelationshipSelectedFrom, SourceConcept, img))
		it.Children = append(it.Children, region)
	case p.SCoord3D != nil:
		it.Children = append(it.Children, &sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, RelationshipType: sr.RelationshipContains, ConceptName: cp(ImageRegion), SCoord3D: p.SCoord3D})
	case p.Segment != nil:
		b.segment(it, p.Segment, true)
	}
	return b.finish(it, &p.Group)
}

func (b *builder) volumetric(v *VolumetricROI) *sr.ContentItem {
	it := b.group(&v.Group)
	if v.GeometricPurpose != nil {
		it.Children = append(it.Children, codeItem(sr.RelationshipContains, GeometricPurposeOfRegion, *v.GeometricPurpose))
	}
	switch {
	case v.Region3D != nil:
		it.Children = append(it.Children, &sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, RelationshipType: sr.RelationshipContains, ConceptName: cp(ImageRegion), SCoord3D: v.Region3D})
	case v.Segment != nil:
		b.segment(it, v.Segment, false)
	}
	return b.finish(it, &v.Group)
}

// segment adds the Referenced Segment (or Referenced Segmentation Frame) and the
// images or series the segmentation was made on.
func (b *builder) segment(it *sr.ContentItem, s *SegmentRef, planar bool) {
	seg, err := b.place.use(s.SEG, "the segmentation")
	b.fail(err)
	// A reference to a frame names the frame alone, and one to a segment the
	// segment alone: dciodvfy and PS3.3 C.18.4 do not allow both.
	name := ReferencedSegment
	seg.Frames, seg.Segments = nil, []int{s.SegmentNumber}
	if planar {
		name = ReferencedSegmentationFrame
		seg.Frames, seg.Segments = []int{s.Frame}, nil
	}
	it.Children = append(it.Children, imageItem(sr.RelationshipContains, name, seg))
	for _, img := range s.SourceImages {
		used, err := b.place.use(img, "a source image of the segmentation")
		b.fail(err)
		b.images = append(b.images, used)
		it.Children = append(it.Children, imageItem(sr.RelationshipContains, SourceImageForSegmentation, used))
	}
	if s.SourceSeries != "" {
		it.Children = append(it.Children, uidItem(sr.RelationshipContains, SourceSeriesForSegmentation, s.SourceSeries))
	}
}

// library is TID 1600 Image Library: a group for each modality and Frame of
// Reference, an entry for each image the groups name that is among the sources,
// with the descriptors of TID 1602 and 1604. nil when the report names none.
func (b *builder) library() *sr.ContentItem {
	bySOP := map[string]*dataset.Dataset{}
	for _, ds := range b.sources {
		bySOP[ds.TextOrEmpty(tag.New(0x0008, 0x0018))] = ds
	}
	type key struct{ modality, frame string }
	groups := map[key]*sr.ContentItem{}
	var order []key
	seen := map[string]bool{}
	for _, img := range b.images {
		ds := bySOP[img.SOPInstanceUID]
		if ds == nil || seen[img.SOPInstanceUID] {
			continue
		}
		seen[img.SOPInstanceUID] = true
		modality := ds.TextOrEmpty(tag.New(0x0008, 0x0060))
		k := key{modality, ds.TextOrEmpty(tag.New(0x0020, 0x0052))}
		g := groups[k]
		if g == nil {
			g = container(sr.RelationshipContains, ImageLibraryGroup)
			if k.frame != "" {
				g.Children = append(g.Children, uidItem(sr.RelationshipHasAcqContext, codes.Code{Value: "112227", SchemeDesignator: "DCM", Meaning: "Frame of Reference UID"}, k.frame))
			}
			groups[k] = g
			order = append(order, k)
		}
		entry := imageItem(sr.RelationshipContains, SourceConcept, derive.InstanceRef{SOPClassUID: img.SOPClassUID, SOPInstanceUID: img.SOPInstanceUID})
		entry.Children = descriptors(ds, modality, k.frame)
		g.Children = append(g.Children, entry)
	}
	if len(order) == 0 {
		return nil
	}
	lib := container(sr.RelationshipContains, ImageLibraryConcept)
	for _, k := range order {
		lib.Children = append(lib.Children, groups[k])
	}
	return lib
}

var modalityMeanings = map[string]string{
	"CT": "Computed Tomography", "MR": "Magnetic Resonance", "PT": "Positron emission tomography",
	"CR": "Computed Radiography", "DX": "Digital Radiography", "MG": "Mammography", "US": "Ultrasound",
	"XA": "X-Ray Angiography", "RF": "Radio Fluoroscopy", "NM": "Nuclear Medicine", "IO": "Intra-oral Radiography", "PX": "Panoramic X-Ray",
}

func descriptors(ds *dataset.Dataset, modality, frame string) []*sr.ContentItem {
	acq := sr.RelationshipHasAcqContext
	meaning := modalityMeanings[modality]
	if meaning == "" {
		meaning = modality
	}
	var out []*sr.ContentItem
	if modality != "" {
		out = append(out, codeItem(acq, codes.Code{Value: "121139", SchemeDesignator: "DCM", Meaning: "Modality"}, codes.Code{Value: modality, SchemeDesignator: "DCM", Meaning: meaning}))
	}
	if frame != "" {
		out = append(out, uidItem(acq, codes.Code{Value: "112227", SchemeDesignator: "DCM", Meaning: "Frame of Reference UID"}, frame))
	}
	pixels := codes.Code{Value: "{pixels}", SchemeDesignator: "UCUM", Meaning: "Pixels"}
	num := func(code, meaning string, v float64, units codes.Code) {
		if text, err := dataelem.FormatDS(v); err == nil {
			out = append(out, numItem(acq, codes.Code{Value: code, SchemeDesignator: "DCM", Meaning: meaning}, text, units))
		}
	}
	if rows, ok := ds.Uint(tag.New(0x0028, 0x0010)); ok {
		num("110910", "Pixel Data Rows", float64(rows), pixels)
	}
	if cols, ok := ds.Uint(tag.New(0x0028, 0x0011)); ok {
		num("110911", "Pixel Data Columns", float64(cols), pixels)
	}
	if modality == "CT" || modality == "MR" || modality == "PT" {
		if ps := ds.Floats(tag.New(0x0028, 0x0030)); len(ps) == 2 {
			num("111026", "Horizontal Pixel Spacing", ps[1], UnitMillimeter)
			num("111066", "Vertical Pixel Spacing", ps[0], UnitMillimeter)
		}
		if t := ds.Floats(tag.New(0x0018, 0x0050)); len(t) == 1 {
			num("112225", "Slice Thickness", t[0], UnitMillimeter)
		}
		if p := ds.Floats(tag.New(0x0020, 0x0032)); len(p) == 3 {
			for i, axis := range []string{"X", "Y", "Z"} {
				num(fmt.Sprint(110901+i), "Image Position (Patient) "+axis, p[i], UnitMillimeter)
			}
		}
		if o := ds.Floats(tag.New(0x0020, 0x0037)); len(o) == 6 {
			units := codes.Code{Value: "{-1:1}", SchemeDesignator: "UCUM", Meaning: "{-1:1}"}
			for i, name := range []string{"Row X", "Row Y", "Row Z", "Column X", "Column Y", "Column Z"} {
				num(fmt.Sprint(110904+i), "Image Orientation (Patient) "+name, o[i], units)
			}
		}
		if s := ds.Floats(tag.New(0x0018, 0x0088)); len(s) == 1 {
			num("112226", "Spacing between slices", s[0], UnitMillimeter)
		}
	}
	return out
}
