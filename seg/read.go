package seg

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// The attributes of a Segmentation (PS3.3 C.8.20, C.7.6.16, C.12.2).
var (
	tagSOPClass            = tag.New(0x0008, 0x0016)
	tagStudyUID            = tag.New(0x0020, 0x000D)
	tagSeriesUID           = tag.New(0x0020, 0x000E)
	tagFrameOfReference    = tag.New(0x0020, 0x0052)
	tagRows                = tag.New(0x0028, 0x0010)
	tagColumns             = tag.New(0x0028, 0x0011)
	tagNumberOfFrames      = tag.New(0x0028, 0x0008)
	tagBitsAllocated       = tag.New(0x0028, 0x0100)
	tagDimensionOrg        = tag.New(0x0020, 0x9311)
	tagSegmentationType    = tag.New(0x0062, 0x0001)
	tagSegmentSequence     = tag.New(0x0062, 0x0002)
	tagSegmentCategory     = tag.New(0x0062, 0x0003)
	tagSegmentNumber       = tag.New(0x0062, 0x0004)
	tagSegmentLabel        = tag.New(0x0062, 0x0005)
	tagSegmentDescription  = tag.New(0x0062, 0x0006)
	tagAlgorithmIDSequence = tag.New(0x0062, 0x0007)
	tagAlgorithmType       = tag.New(0x0062, 0x0008)
	tagAlgorithmName       = tag.New(0x0062, 0x0009)
	tagSegmentIDSequence   = tag.New(0x0062, 0x000A)
	tagReferencedSegment   = tag.New(0x0062, 0x000B)
	tagCIELab              = tag.New(0x0062, 0x000D)
	tagMaxFractional       = tag.New(0x0062, 0x000E)
	tagSegmentType         = tag.New(0x0062, 0x000F)
	tagFractionalType      = tag.New(0x0062, 0x0010)
	tagTypeModifier        = tag.New(0x0062, 0x0011)
	tagSegmentsOverlap     = tag.New(0x0062, 0x0013)
	tagTrackingID          = tag.New(0x0062, 0x0020)
	tagTrackingUID         = tag.New(0x0062, 0x0021)
	tagAnatomicRegion      = tag.New(0x0008, 0x2218)
	tagAnatomicModifier    = tag.New(0x0008, 0x2220)

	tagAlgorithmFamily  = tag.New(0x0066, 0x002F)
	tagAlgorithmNameOf  = tag.New(0x0066, 0x0036)
	tagAlgorithmVersion = tag.New(0x0066, 0x0031)
	tagAlgorithmParams  = tag.New(0x0066, 0x0032)
	tagAlgorithmSource  = tag.New(0x0066, 0x0033)

	tagSharedGroups   = tag.New(0x5200, 0x9229)
	tagPerFrameGroups = tag.New(0x5200, 0x9230)
	tagFrameContent   = tag.New(0x0020, 0x9111)
	tagDimensionIndex = tag.New(0x0020, 0x9157)
	tagPlanePosition  = tag.New(0x0020, 0x9113)
	tagPlaneOrient    = tag.New(0x0020, 0x9116)
	tagPixelMeasures  = tag.New(0x0028, 0x9110)
	tagImagePosition  = tag.New(0x0020, 0x0032)
	tagImageOrient    = tag.New(0x0020, 0x0037)
	tagPixelSpacing   = tag.New(0x0028, 0x0030)
	tagDerivation     = tag.New(0x0008, 0x9124)
	tagSourceImages   = tag.New(0x0008, 0x2112)
	tagRefSOPClass    = tag.New(0x0008, 0x1150)
	tagRefSOPInstance = tag.New(0x0008, 0x1155)
	tagRefFrame       = tag.New(0x0008, 0x1160)
	tagPlaneSlide     = tag.New(0x0048, 0x021A)
	tagTileColumn     = tag.New(0x0048, 0x021E)
	tagTileRow        = tag.New(0x0048, 0x021F)

	tagReferencedSeries    = tag.New(0x0008, 0x1115)
	tagReferencedInstances = tag.New(0x0008, 0x114A)
	tagOtherStudies        = tag.New(0x0008, 0x1200)
)

// Read reads the metadata of a segmentation. It decodes no pixel: see
// [Segmentation.Pixels]. Everything the standard allows is accepted, and what
// could not be interpreted is in [Segmentation.Findings]. The error is for an
// object that is not an image at all (no Rows, Columns or Number of Frames to
// speak of); the Segmentation returned with it holds what could be read.
func Read(ds *dataset.Dataset) (*Segmentation, error) {
	if ds == nil {
		return nil, errors.New("seg: no data set")
	}
	s := &Segmentation{
		SOPClassUID:         ds.TextOrEmpty(tagSOPClass),
		FrameOfReferenceUID: ds.TextOrEmpty(tagFrameOfReference),
		Organization:        ds.TextOrEmpty(tagDimensionOrg),
		SegmentsOverlap:     ds.TextOrEmpty(tagSegmentsOverlap),
	}
	if s.SOPClassUID != SegmentationStorage && s.SOPClassUID != LabelMapSegmentationStorage {
		s.find(0, "SOP Class UID %q is not a segmentation storage class", s.SOPClassUID)
	}
	s.readType(ds)
	var bad error
	if rows, ok := ds.Uint(tagRows); ok {
		s.Rows = int(rows)
	}
	if cols, ok := ds.Uint(tagColumns); ok {
		s.Columns = int(cols)
	}
	if bits, ok := ds.Uint(tagBitsAllocated); ok {
		s.BitsAllocated = int(bits)
	}
	if s.Rows <= 0 || s.Columns <= 0 {
		bad = errors.New("seg: Rows (0028,0010) or Columns (0028,0011) is missing or zero")
	}
	s.readSegments(ds)
	s.readReferences(ds)
	s.readFrames(ds)
	if s.Type == 0 && bad == nil {
		s.find(0, "Segmentation Type is missing or not understood and the SOP class does not say; pixels are not interpreted")
	}
	return s, bad
}

// readType reads Segmentation Type and what goes with it. A label map SOP
// class says LABELMAP by itself.
func (s *Segmentation) readType(ds *dataset.Dataset) {
	switch t := strings.TrimSpace(ds.TextOrEmpty(tagSegmentationType)); t {
	case "BINARY":
		s.Type = Binary
	case "FRACTIONAL":
		s.Type = Fractional
	case "LABELMAP":
		s.Type = LabelMap
	case "":
		if s.SOPClassUID == LabelMapSegmentationStorage {
			s.Type = LabelMap
		}
	default:
		s.find(0, "Segmentation Type %q is not BINARY, FRACTIONAL or LABELMAP", t)
	}
	if s.SOPClassUID == LabelMapSegmentationStorage && s.Type != 0 && s.Type != LabelMap {
		s.find(0, "a Label Map Segmentation Storage object says Segmentation Type %s", s.Type)
	}
	if s.Type != Fractional {
		return
	}
	switch f := strings.TrimSpace(ds.TextOrEmpty(tagFractionalType)); f {
	case "PROBABILITY":
		s.Fractional = Probability
	case "OCCUPANCY":
		s.Fractional = Occupancy
	default:
		s.find(0, "Segmentation Fractional Type %q is not PROBABILITY or OCCUPANCY", f)
	}
	if m, ok := ds.Uint(tagMaxFractional); ok && m > 0 {
		s.MaxFractional = int(m)
	} else {
		s.MaxFractional = 255
		s.find(0, "Maximum Fractional Value is missing; 255, the largest an 8-bit frame holds, is assumed")
	}
}

// readSegments reads the Segment Sequence.
func (s *Segmentation) readSegments(ds *dataset.Dataset) {
	for i, item := range ds.Items(tagSegmentSequence) {
		n, ok := item.Uint(tagSegmentNumber)
		if !ok {
			s.find(0, "segment item %d has no Segment Number", i+1)
			continue
		}
		seg := Segment{
			Number:        int(n),
			Label:         item.TextOrEmpty(tagSegmentLabel),
			Description:   item.TextOrEmpty(tagSegmentDescription),
			Algorithm:     AlgorithmType(strings.TrimSpace(item.TextOrEmpty(tagAlgorithmType))),
			AlgorithmName: item.TextOrEmpty(tagAlgorithmName),
			Category:      dataset.CodeOf(item.FirstItem(tagSegmentCategory)),
			PropertyType:  dataset.CodeOf(item.FirstItem(tagSegmentType)),
			TrackingID:    item.TextOrEmpty(tagTrackingID),
			TrackingUID:   item.TextOrEmpty(tagTrackingUID),
		}
		for _, m := range item.Items(tagTypeModifier) {
			seg.Modifiers = append(seg.Modifiers, dataset.CodeOf(m))
		}
		if region := item.FirstItem(tagAnatomicRegion); region != nil {
			c := dataset.CodeOf(region)
			seg.AnatomicRegion = &c
		}
		for _, m := range item.Items(tagAnatomicModifier) {
			seg.AnatomicModifiers = append(seg.AnatomicModifiers, dataset.CodeOf(m))
		}
		if a := item.FirstItem(tagAlgorithmIDSequence); a != nil {
			seg.AlgorithmID = &Algorithm{
				Family:     dataset.CodeOf(a.FirstItem(tagAlgorithmFamily)),
				Name:       a.TextOrEmpty(tagAlgorithmNameOf),
				Version:    a.TextOrEmpty(tagAlgorithmVersion),
				Parameters: a.TextOrEmpty(tagAlgorithmParams),
				Source:     a.TextOrEmpty(tagAlgorithmSource),
			}
		}
		if lab := item.Ints(tagCIELab); len(lab) == 3 {
			seg.CIELab = &[3]uint16{uint16(lab[0]), uint16(lab[1]), uint16(lab[2])}
		}
		if _, dup := s.Segment(seg.Number); dup {
			s.find(0, "Segment Number %d is used by more than one segment", seg.Number)
		}
		s.Segments = append(s.Segments, seg)
	}
}

// readReferences reads the Referenced Series Sequence and the Studies
// Containing Other Referenced Instances Sequence (PS3.3 C.12.2).
func (s *Segmentation) readReferences(ds *dataset.Dataset) {
	study := ds.TextOrEmpty(tagStudyUID)
	instances := func(studyUID string, series []*dataset.Dataset) {
		for _, ser := range series {
			seriesUID := ser.TextOrEmpty(tagSeriesUID)
			for _, inst := range ser.Items(tagReferencedInstances) {
				s.ReferencedSeries = append(s.ReferencedSeries, derive.InstanceRef{
					StudyUID: studyUID, SeriesUID: seriesUID,
					SOPClassUID:    inst.TextOrEmpty(tagRefSOPClass),
					SOPInstanceUID: inst.TextOrEmpty(tagRefSOPInstance),
				})
			}
		}
	}
	instances(study, ds.Items(tagReferencedSeries))
	for _, other := range ds.Items(tagOtherStudies) {
		instances(other.TextOrEmpty(tagStudyUID), other.Items(tagReferencedSeries))
	}
}

// maxFramesWithoutItems bounds the frames a segmentation is read with that
// have no item of their own in the Per-Frame Functional Groups Sequence.
const maxFramesWithoutItems = 1 << 16

// readFrames reads the functional groups of every frame.
func (s *Segmentation) readFrames(ds *dataset.Dataset) {
	perFrame := ds.Items(tagPerFrameGroups)
	shared := ds.FirstItem(tagSharedGroups)
	n := len(perFrame)
	if declared, ok := ds.Uint(tagNumberOfFrames); ok {
		if int(declared) != n && n > 0 {
			s.find(0, "Number of Frames is %d and the Per-Frame Functional Groups Sequence has %d items; the larger is used", declared, n)
		}
		n = max(n, int(declared))
	} else {
		s.find(0, "Number of Frames is missing; %d frames are taken from the Per-Frame Functional Groups Sequence", max(n, 1))
		n = max(n, 1)
	}
	// Frames beyond the Per-Frame Functional Groups Sequence's items are read
	// only as far as the Pixel Data holds them, and no further than
	// maxFramesWithoutItems: a header's Number of Frames alone allocates
	// nothing. PS3.3 C.7.6.16 has an item for every frame.
	if n > len(perFrame) {
		limit, known := s.framesHeld(ds)
		if !known {
			limit = max(len(perFrame), 1)
		}
		limit = min(limit, len(perFrame)+maxFramesWithoutItems)
		if n > limit {
			s.find(0, "Number of Frames is %d and the Pixel Data and the Per-Frame Functional Groups Sequence describe at most %d; %d are read", n, limit, max(limit, len(perFrame)))
			n = max(limit, len(perFrame))
		}
	}
	for i := 0; i < n; i++ {
		var item *dataset.Dataset
		if i < len(perFrame) {
			item = perFrame[i]
		}
		f := FrameInfo{Number: i + 1}
		group := func(t tag.Tag) *dataset.Dataset { return dataset.FrameGroup(item, shared, t) }
		if id := group(tagSegmentIDSequence); id != nil {
			if seg, ok := id.Uint(tagReferencedSegment); ok {
				f.Segment = int(seg)
			}
		} else if s.Type != LabelMap {
			s.find(f.Number, "the frame has no Segment Identification Sequence, so the segment it belongs to is not known")
		}
		if f.Segment != 0 {
			if _, ok := s.Segment(f.Segment); !ok {
				s.find(f.Number, "the frame refers to segment %d, which the Segment Sequence does not describe", f.Segment)
			}
		}
		if d := group(tagDerivation); d != nil {
			f.Sources = sourcesOf(d)
		}
		if p := group(tagPlanePosition); p != nil {
			if v := p.Floats(tagImagePosition); len(v) == 3 {
				f.Position = &[3]float64{v[0], v[1], v[2]}
			}
		}
		if o := group(tagPlaneOrient); o != nil {
			if v := o.Floats(tagImageOrient); len(v) == 6 {
				f.Orientation = &[6]float64{v[0], v[1], v[2], v[3], v[4], v[5]}
			}
		}
		if m := group(tagPixelMeasures); m != nil {
			if v := m.Floats(tagPixelSpacing); len(v) == 2 {
				f.PixelSpacing = &[2]float64{v[0], v[1]}
			}
		}
		if p := group(tagPlaneSlide); p != nil {
			col, row := p.Ints(tagTileColumn), p.Ints(tagTileRow)
			if len(col) == 1 && len(row) == 1 {
				f.Tile = &[2]int{col[0], row[0]}
			}
		}
		if c := group(tagFrameContent); c != nil {
			f.DimensionIndex = c.Ints(tagDimensionIndex)
		}
		if len(f.Sources) > 0 {
			f.MappedBy = MappedByReference
		}
		if f.Position == nil && f.Tile == nil && strings.HasPrefix(s.Organization, "TILED") {
			s.find(f.Number, "a tiled frame without a Plane Position (Slide): where it lies in the total pixel matrix is not stated")
		}
		s.Frames = append(s.Frames, f)
	}
}

// framesHeld is the most frames the Pixel Data of ds can hold, from its length:
// by the bits of a frame when it is native, and by the 8 bytes of an item and
// one of data at least when it is encapsulated. It is false when ds has no
// Pixel Data in hand (a read that left it in its file) or no frame size.
func (s *Segmentation) framesHeld(ds *dataset.Dataset) (int, bool) {
	raw, err := ds.RawPixelData()
	if err != nil || s.Rows <= 0 || s.Columns <= 0 {
		return 0, false
	}
	if len(raw) >= 4 && raw[0] == 0xFE && raw[1] == 0xFF && raw[2] == 0x00 && raw[3] == 0xE0 {
		return len(raw) / 9, true
	}
	bits := s.Rows * s.Columns * max(s.BitsAllocated, 1)
	return len(raw) * 8 / bits, true
}

// sourcesOf reads the source frames of a Derivation Image item: the Source
// Image Sequence's SOP Instance UIDs, one SourceFrame for each Referenced Frame
// Number it lists.
func sourcesOf(derivation *dataset.Dataset) []SourceFrame {
	var out []SourceFrame
	for _, src := range derivation.Items(tagSourceImages) {
		uid := src.TextOrEmpty(tagRefSOPInstance)
		if uid == "" {
			continue
		}
		frames := src.Ints(tagRefFrame)
		if len(frames) == 0 {
			out = append(out, SourceFrame{SOPInstanceUID: uid})
			continue
		}
		for _, fr := range frames {
			out = append(out, SourceFrame{SOPInstanceUID: uid, Frame: fr})
		}
	}
	return out
}

// sameSource reports whether two references are to one source frame. A source
// that is an image of its own has no frame number, which is its frame 1.
func sameSource(a, b SourceFrame) bool {
	if a.SOPInstanceUID != b.SOPInstanceUID {
		return false
	}
	return a.Frame == b.Frame || (a.Frame <= 1 && b.Frame <= 1)
}

// Tolerance is how close a plane has to be to a source's for geometry to map
// one onto the other. Zero fields are the defaults, which are volume's.
type Tolerance struct {
	// Position is in millimeters between the Image Position (Patient) of the
	// two planes. Default 0.01.
	Position float64
	// Direction is the largest difference of any direction cosine. Default
	// 1e-4.
	Direction float64
}

func (t Tolerance) withDefaults() Tolerance {
	if t.Position <= 0 {
		t.Position = volume.DefaultSpacingTolerance
	}
	if t.Direction <= 0 {
		t.Direction = 1e-4
	}
	return t
}

// MapToSources finds, for each frame, the source frames whose plane it lies on,
// by comparing Image Position (Patient) and Image Orientation (Patient), and
// settles MappedBy against the Derivation Image reference. A frame whose
// reference and geometry agree is MappedByBoth; one with only geometry is
// MappedByGeometry; one whose geometry fits two sources, or whose geometry and
// reference name different ones, is MappedConflict with both listed and a
// Finding. A source with no geometry is skipped; a frame with no geometry maps
// by its reference alone.
func (s *Segmentation) MapToSources(sources []*dataset.Dataset, tol Tolerance) error {
	tol = tol.withDefaults()
	type candidate struct {
		ref   SourceFrame
		plane volume.Plane
	}
	var candidates []candidate
	for i, src := range sources {
		if src == nil {
			return fmt.Errorf("seg: source %d is nil", i)
		}
		uid := src.TextOrEmpty(tagSOPInstance)
		if uid == "" {
			return fmt.Errorf("seg: source %d has no SOP Instance UID", i)
		}
		frames := max(len(src.Items(tagPerFrameGroups)), 1)
		for f := 0; f < frames; f++ {
			p, err := volume.PlaneOf(src, f)
			if err != nil {
				continue
			}
			ref := SourceFrame{SOPInstanceUID: uid}
			if len(src.Items(tagPerFrameGroups)) > 0 {
				ref.Frame = f + 1
			}
			candidates = append(candidates, candidate{ref, p})
		}
	}
	for i := range s.Frames {
		f := &s.Frames[i]
		f.GeometrySources = nil
		if f.Position != nil && f.Orientation != nil {
			for _, c := range candidates {
				if c.plane.Rows == s.Rows && c.plane.Columns == s.Columns && planeFits(f, c.plane, tol) {
					f.GeometrySources = append(f.GeometrySources, c.ref)
				}
			}
		}
		s.settle(f)
	}
	return nil
}

var tagSOPInstance = tag.New(0x0008, 0x0018)

func planeFits(f *FrameInfo, p volume.Plane, tol Tolerance) bool {
	d := [3]float64{f.Position[0] - p.Position[0], f.Position[1] - p.Position[1], f.Position[2] - p.Position[2]}
	if math.Sqrt(d[0]*d[0]+d[1]*d[1]+d[2]*d[2]) > tol.Position {
		return false
	}
	for k := range f.Orientation {
		if math.Abs(f.Orientation[k]-p.Orientation[k]) > tol.Direction {
			return false
		}
	}
	return true
}

// settle sets MappedBy from the reference and the geometry sources of a frame.
func (s *Segmentation) settle(f *FrameInfo) {
	refs, geo := f.Sources, f.GeometrySources
	within := func(a SourceFrame, list []SourceFrame) bool {
		for _, b := range list {
			if sameSource(a, b) {
				return true
			}
		}
		return false
	}
	switch {
	case len(refs) == 0 && len(geo) == 0:
		f.MappedBy = MappedNone
	case len(geo) == 0:
		f.MappedBy = MappedByReference
	case len(refs) == 0 && len(geo) == 1:
		f.MappedBy = MappedByGeometry
	case len(refs) == 0:
		f.MappedBy = MappedConflict
		s.find(f.Number, "the plane lies on %d source frames and the frame does not say which it was made from", len(geo))
	default:
		agree := true
		for _, g := range geo {
			agree = agree && within(g, refs)
		}
		overlap := false
		for _, r := range refs {
			overlap = overlap || within(r, geo)
		}
		if agree && overlap {
			f.MappedBy = MappedByBoth
		} else {
			f.MappedBy = MappedConflict
			s.find(f.Number, "the Derivation Image Sequence names %v and the plane lies on %v", refs, geo)
		}
	}
}
