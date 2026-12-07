package seg

import (
	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// builder makes the attributes of the Segmentation modules.
type builder struct {
	ds       *dataset.Dataset
	sources  []*dataset.Dataset
	opts     WriteOptions
	rows     int
	columns  int
	entries  []entry
	segments map[int]*Segment
	max      int  // Maximum Fractional Value, for Fractional
	explicit bool // the planes are given by their geometry, not by a source
}

func (b *builder) set(t tag.Tag, vr dataelem.VR, v any) error {
	b.ds.Remove(t)
	return b.ds.Add(dataelem.NewDataElement(t, vr, v))
}

// bits is Bits Allocated: 1 for BINARY, 8 for FRACTIONAL, 8 or 16 for a
// LABELMAP, by the largest segment number.
func (b *builder) bits() int {
	switch b.opts.Type {
	case Binary:
		return 1
	case LabelMap:
		for n := range b.segments {
			if n > 255 {
				return 16
			}
		}
	}
	return 8
}

func (b *builder) build(perFrameOrientation bool) error {
	var err error
	step := func(e error) {
		if err == nil {
			err = e
		}
	}
	bits := b.bits()
	step(b.set(tag.New(0x0008, 0x0008), dataelem.CS, []string{"DERIVED", "PRIMARY"}))
	n := b.opts.InstanceNumber
	if n == 0 {
		n = 1
	}
	step(b.set(tag.New(0x0020, 0x0013), dataelem.IS, n))
	step(b.set(tag.New(0x0070, 0x0080), dataelem.CS, b.opts.ContentLabel))
	step(b.set(tag.New(0x0070, 0x0081), dataelem.LO, b.opts.ContentDescription))
	step(b.set(tag.New(0x0070, 0x0084), dataelem.PN, b.opts.ContentCreatorName))
	step(b.set(tag.New(0x0028, 0x0002), dataelem.US, uint16(1)))
	step(b.set(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"))
	step(b.set(tag.New(0x0028, 0x0100), dataelem.US, uint16(bits)))
	step(b.set(tag.New(0x0028, 0x0101), dataelem.US, uint16(bits)))
	step(b.set(tag.New(0x0028, 0x0102), dataelem.US, uint16(bits-1)))
	step(b.set(tag.New(0x0028, 0x0103), dataelem.US, uint16(0)))
	step(b.set(tag.New(0x0028, 0x2110), dataelem.CS, "00"))
	step(b.set(tag.New(0x0028, 0x0010), dataelem.US, uint16(b.rows)))
	step(b.set(tag.New(0x0028, 0x0011), dataelem.US, uint16(b.columns)))
	step(b.set(tag.New(0x0028, 0x0008), dataelem.IS, len(b.entries)))
	step(b.set(tagSegmentationType, dataelem.CS, b.opts.Type.String()))
	step(b.set(tagSegmentsOverlap, dataelem.CS, b.overlap()))
	switch b.opts.Type {
	case Fractional:
		step(b.set(tagFractionalType, dataelem.CS, b.opts.FractionalType.String()))
		step(b.set(tagMaxFractional, dataelem.US, uint16(b.max)))
	case LabelMap:
		// Zero is the background: pixels of no segment (PS3.3 C.8.20.2).
		step(b.set(tag.New(0x0028, 0x0120), dataelem.US, uint16(0)))
	}
	if err != nil {
		return err
	}
	items := make([]*dataset.Dataset, 0, len(b.opts.Segments))
	for i := range b.opts.Segments {
		item, e := segmentItem(&b.opts.Segments[i])
		if e != nil {
			return e
		}
		items = append(items, item)
	}
	step(b.ds.SetSequence(tagSegmentSequence, items...))

	orgUID := b.newUID()
	step(b.setDimensions(orgUID))
	step(b.setGroups(perFrameOrientation))
	if err != nil {
		return err
	}

	var packed []byte
	switch {
	case b.opts.Type == Binary:
		planes := make([][]uint8, len(b.entries))
		for i, e := range b.entries {
			planes[i] = e.mask
		}
		packed = dataset.PackBits(planes, b.rows, b.columns)
		if packed == nil {
			return refuse(MapPlaneSize, -1, "the planes could not be packed as %d by %d frames", b.rows, b.columns)
		}
	case b.opts.Type == LabelMap && bits == 16:
		packed = make([]byte, 0, len(b.entries)*b.rows*b.columns*2)
		for _, e := range b.entries {
			for _, v := range e.labels {
				packed = append(packed, byte(v), byte(v>>8))
			}
		}
	case b.opts.Type == LabelMap:
		packed = make([]byte, 0, len(b.entries)*b.rows*b.columns)
		for _, e := range b.entries {
			for _, v := range e.labels {
				packed = append(packed, byte(v))
			}
		}
	default:
		packed = make([]byte, 0, len(b.entries)*b.rows*b.columns)
		for _, e := range b.entries {
			packed = append(packed, e.mask...)
		}
	}
	if len(packed)%2 == 1 {
		packed = append(packed, 0)
	}
	vr := dataelem.OB
	if bits == 16 {
		vr = dataelem.OW
	}
	step(b.set(tag.New(0x7FE0, 0x0010), vr, packed))
	return err
}

func (b *builder) newUID() string {
	if b.opts.UIDRoot == "" {
		return uid.Generate()
	}
	u, err := uid.GenerateUnder(b.opts.UIDRoot)
	if err != nil {
		return uid.Generate()
	}
	return u
}

// overlap is Segments Overlap: YES when two segments have a pixel set on the
// same frame of the stack, NO when none do. It is computed from the masks, not
// assumed; a label map cannot overlap.
func (b *builder) overlap() string {
	if b.opts.Type == LabelMap {
		return "NO"
	}
	type key struct{ source, frame, position int }
	bySource := map[key][]*entry{}
	for i := range b.entries {
		e := &b.entries[i]
		k := key{e.source, e.frame, 0}
		if e.source < 0 {
			k = key{-1, 0, e.position}
		}
		bySource[k] = append(bySource[k], e)
	}
	for _, list := range bySource {
		for i := 0; i < len(list); i++ {
			for j := i + 1; j < len(list); j++ {
				if list[i].segment.Number == list[j].segment.Number {
					continue
				}
				for k := range list[i].mask {
					if list[i].mask[k] != 0 && list[j].mask[k] != 0 {
						return "YES"
					}
				}
			}
		}
	}
	return "NO"
}

// segmentItem is an item of the Segment Sequence (PS3.3 C.8.20.2, C.8.20.4).
func segmentItem(s *Segment) (*dataset.Dataset, error) {
	item := dataset.NewDataset()
	add := func(t tag.Tag, vr dataelem.VR, v any) error { return item.Add(dataelem.NewDataElement(t, vr, v)) }
	algorithm := s.Algorithm
	if algorithm == "" {
		algorithm = Manual
	}
	var err error
	step := func(e error) {
		if err == nil {
			err = e
		}
	}
	step(add(tagSegmentNumber, dataelem.US, uint16(s.Number)))
	step(add(tagSegmentLabel, dataelem.LO, s.Label))
	if s.Description != "" {
		step(add(tagSegmentDescription, dataelem.ST, s.Description))
	}
	step(add(tagAlgorithmType, dataelem.CS, string(algorithm)))
	if algorithm != Manual {
		step(add(tagAlgorithmName, dataelem.LO, s.AlgorithmName))
	}
	step(item.SetSequence(tagSegmentCategory, dataset.CodeItem(s.Category)))
	step(item.SetSequence(tagSegmentType, dataset.CodeItem(s.PropertyType)))
	if len(s.Modifiers) > 0 {
		step(item.SetSequence(tagTypeModifier, codeItems(s.Modifiers)...))
	}
	if s.AnatomicRegion != nil {
		step(item.SetSequence(tagAnatomicRegion, dataset.CodeItem(*s.AnatomicRegion)))
		if len(s.AnatomicModifiers) > 0 {
			step(item.SetSequence(tagAnatomicModifier, codeItems(s.AnatomicModifiers)...))
		}
	}
	if s.TrackingID != "" {
		step(add(tagTrackingID, dataelem.UT, s.TrackingID))
		step(add(tagTrackingUID, dataelem.UI, s.TrackingUID))
	}
	if s.AlgorithmID != nil {
		a := dataset.NewDataset()
		step(a.SetSequence(tagAlgorithmFamily, dataset.CodeItem(s.AlgorithmID.Family)))
		step(a.Add(dataelem.NewDataElement(tagAlgorithmNameOf, dataelem.LO, s.AlgorithmID.Name)))
		step(a.Add(dataelem.NewDataElement(tagAlgorithmVersion, dataelem.LO, s.AlgorithmID.Version)))
		if s.AlgorithmID.Parameters != "" {
			step(a.Add(dataelem.NewDataElement(tagAlgorithmParams, dataelem.LT, s.AlgorithmID.Parameters)))
		}
		if s.AlgorithmID.Source != "" {
			step(a.Add(dataelem.NewDataElement(tagAlgorithmSource, dataelem.LO, s.AlgorithmID.Source)))
		}
		step(item.SetSequence(tagAlgorithmIDSequence, a))
	}
	if s.CIELab != nil {
		step(add(tagCIELab, dataelem.US, s.CIELab[:]))
	}
	return item, err
}

func codeItems(list []codes.Code) []*dataset.Dataset {
	out := make([]*dataset.Dataset, len(list))
	for i, c := range list {
		out[i] = dataset.CodeItem(c)
	}
	return out
}

// setDimensions writes the Multi-frame Dimension Module (PS3.3 C.7.6.17): the
// organization, and the dimensions: the segment and the position, or the
// position alone for a label map, whose frames hold every segment.
func (b *builder) setDimensions(orgUID string) error {
	org := dataset.NewDataset()
	if err := org.Add(dataelem.NewDataElement(tag.New(0x0020, 0x9164), dataelem.UI, orgUID)); err != nil {
		return err
	}
	if err := b.ds.SetSequence(tag.New(0x0020, 0x9221), org); err != nil {
		return err
	}
	if err := b.set(tagDimensionOrg, dataelem.CS, "3D"); err != nil {
		return err
	}
	index := func(pointer, group tag.Tag, label string) (*dataset.Dataset, error) {
		it := dataset.NewDataset()
		for _, e := range []*dataelem.DataElement{
			dataelem.NewDataElement(tag.New(0x0020, 0x9165), dataelem.AT, pointer),
			dataelem.NewDataElement(tag.New(0x0020, 0x9167), dataelem.AT, group),
			dataelem.NewDataElement(tag.New(0x0020, 0x9164), dataelem.UI, orgUID),
			dataelem.NewDataElement(tag.New(0x0020, 0x9421), dataelem.LO, label),
		} {
			if err := it.Add(e); err != nil {
				return nil, err
			}
		}
		return it, nil
	}
	position, err := index(tagImagePosition, tagPlanePosition, "Image Position (Patient)")
	if err != nil {
		return err
	}
	if b.opts.Type == LabelMap {
		return b.ds.SetSequence(tag.New(0x0020, 0x9222), position)
	}
	segment, err := index(tagReferencedSegment, tagSegmentIDSequence, "Segment Number")
	if err != nil {
		return err
	}
	return b.ds.SetSequence(tag.New(0x0020, 0x9222), segment, position)
}

// setGroups writes the Shared and Per-Frame Functional Groups (PS3.3 C.7.6.16):
// the Pixel Measures and, when every frame has one, the Plane Orientation in the
// shared groups; the Frame Content, Plane Position, Derivation Image (of a frame
// that lies on a source) and Segment Identification (not in a label map) of each
// frame in its own.
func (b *builder) setGroups(perFrameOrientation bool) error {
	first := b.entries[0].geometry
	measures := dataset.NewDataset()
	if err := measures.Add(dataelem.NewDataElement(tagPixelSpacing, dataelem.DS, first.PixelSpacing[:])); err != nil {
		return err
	}
	if b.entries[0].source >= 0 {
		if thickness, ok := b.sources[b.entries[0].source].Text(tag.New(0x0018, 0x0050)); ok && thickness != "" {
			if err := measures.Add(dataelem.NewDataElement(tag.New(0x0018, 0x0050), dataelem.DS, thickness)); err != nil {
				return err
			}
		}
	}
	orientation := func(o [6]float64) (*dataset.Dataset, error) {
		it := dataset.NewDataset()
		return it, it.Add(dataelem.NewDataElement(tagImageOrient, dataelem.DS, o[:]))
	}
	sharedItem := dataset.NewDataset()
	if err := sharedItem.Add(sequenceElement(tagPixelMeasures, measures)); err != nil {
		return err
	}
	if !perFrameOrientation {
		o, _ := orientation(first.Orientation)
		if err := sharedItem.Add(sequenceElement(tagPlaneOrient, o)); err != nil {
			return err
		}
	}
	if err := b.ds.SetSequence(tagSharedGroups, sharedItem); err != nil {
		return err
	}

	items := make([]*dataset.Dataset, len(b.entries))
	for i, e := range b.entries {
		item := dataset.NewDataset()
		content := dataset.NewDataset()
		index := []uint32{uint32(e.position)}
		if b.opts.Type != LabelMap {
			index = []uint32{uint32(e.segment.Number), uint32(e.position)}
		}
		if err := content.Add(dataelem.NewDataElement(tagDimensionIndex, dataelem.UL, index)); err != nil {
			return err
		}
		position := dataset.NewDataset()
		if err := position.Add(dataelem.NewDataElement(tagImagePosition, dataelem.DS, e.geometry.Position[:])); err != nil {
			return err
		}
		adds := []struct {
			t    tag.Tag
			item *dataset.Dataset
		}{{tagFrameContent, content}, {tagPlanePosition, position}}
		if e.source >= 0 {
			derivation, err := b.derivation(e)
			if err != nil {
				return err
			}
			adds = append(adds, struct {
				t    tag.Tag
				item *dataset.Dataset
			}{tagDerivation, derivation})
		}
		if b.opts.Type != LabelMap {
			id := dataset.NewDataset()
			if err := id.Add(dataelem.NewDataElement(tagReferencedSegment, dataelem.US, uint16(e.segment.Number))); err != nil {
				return err
			}
			adds = append(adds, struct {
				t    tag.Tag
				item *dataset.Dataset
			}{tagSegmentIDSequence, id})
		}
		for _, add := range adds {
			if err := item.Add(sequenceElement(add.t, add.item)); err != nil {
				return err
			}
		}
		if perFrameOrientation {
			o, err := orientation(e.geometry.Orientation)
			if err != nil {
				return err
			}
			if err := item.Add(sequenceElement(tagPlaneOrient, o)); err != nil {
				return err
			}
		}
		items[i] = item
	}
	return b.ds.SetSequence(tagPerFrameGroups, items...)
}

// derivation is the Derivation Image item of a frame: the source frame it lies
// on, by its SOP Instance UID and, for a source with several frames, the number
// of the frame.
func (b *builder) derivation(e entry) (*dataset.Dataset, error) {
	src := b.sources[e.source]
	ref := derive.InstanceRef{SOPClassUID: src.TextOrEmpty(tagSOPClass), SOPInstanceUID: src.TextOrEmpty(tagSOPInstance)}
	if len(src.Items(tagPerFrameGroups)) > 0 {
		ref.Frames = []int{e.frame + 1}
	}
	derivation := dataset.NewDataset()
	sourceItem := derive.SourceImageItem(ref, PurposeSourceImage)
	// The frame lies on the source's plane, pixel for pixel (PS3.3
	// C.7.6.16.2.6): readers index by source frame only when this says so.
	if err := sourceItem.Add(dataelem.NewDataElement(tagSpatialLocations, dataelem.CS, "YES")); err != nil {
		return nil, err
	}
	if err := derivation.SetSequence(tagSourceImages, sourceItem); err != nil {
		return nil, err
	}
	if err := derivation.SetSequence(tag.New(0x0008, 0x9215), dataset.CodeItem(DerivationSegmentation)); err != nil {
		return nil, err
	}
	return derivation, nil
}

// sequenceElement is a sequence element of one item, to add to the item of a
// functional group sequence.
func sequenceElement(t tag.Tag, item *dataset.Dataset) *dataelem.DataElement {
	holder := dataset.NewDataset()
	_ = holder.SetSequence(t, item)
	e, _ := holder.Get(t)
	return e
}
