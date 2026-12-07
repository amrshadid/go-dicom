package seg

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/planemap"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/volume"
)

// The codes of the derivation of a segmentation (PS3.16 CID 7203 and 7202).
var (
	// DerivationSegmentation is the Derivation Code of a segmentation: DCM
	// 113076, "Segmentation" (CID 7203).
	DerivationSegmentation = codes.Code{Value: "113076", SchemeDesignator: "DCM", Meaning: "Segmentation"}
	// PurposeSourceImage is the Purpose of Reference of the image a
	// segmentation was made from: DCM 121322, "Source image for image
	// processing operation" (CID 7202).
	PurposeSourceImage = codes.Code{Value: "121322", SchemeDesignator: "DCM", Meaning: "Source image for image processing operation"}
)

// Plane is one plane of a mask: Rows*Columns values, row by row, lying on one
// frame of a source image, or at a place given by Geometry.
type Plane struct {
	// Source is the data set the plane lies on, one of the sources given to
	// New (found by its SOP Instance UID). Nil for a plane given by Geometry.
	Source *dataset.Dataset
	// Frame is the frame of Source the plane lies on, counted from 1; 0 is the
	// only frame of an image of its own, and is refused for a source with
	// several frames.
	Frame int
	// Geometry places a plane that lies on no source image: its Image Position
	// (Patient), Image Orientation (Patient), Pixel Spacing and size. It is
	// used when Source is nil, and then every plane of the object has one, and
	// the sources given to New are only the objects that give the patient, the
	// study and the Frame of Reference the geometry is in. Such an object
	// references no image.
	Geometry *volume.Plane
	// Mask is Rows*Columns bytes: 0 or 1 for a BINARY segmentation, and for
	// the segment of a LABELMAP one, which is written as the segment's number.
	// Any other value is refused, not rounded, so that a mask of 0 and 255 is
	// not taken for one of 0 and 1. Nil for a FRACTIONAL segmentation.
	Mask []byte
	// Fractions is Rows*Columns values from 0 to 1 for a FRACTIONAL
	// segmentation; each is written as round(value * MaxFractional). Nil for
	// the other types.
	Fractions []float64
}

// SegmentPlanes are the planes of one segment.
type SegmentPlanes struct {
	// Segment is the Segment Number the planes belong to.
	Segment int
	Planes  []Plane
}

// WriteOptions say what New writes. The identity of the object (patient, study,
// series, equipment, UIDs) is the embedded [derive.Options]; New sets its
// SOPClassUID and Modality, and asks for the Frame of Reference of the sources.
type WriteOptions struct {
	derive.Options
	// Type is what a pixel holds: Binary, Fractional or LabelMap.
	Type Type
	// FractionalType is Probability or Occupancy; required for Fractional.
	FractionalType FractionalType
	// MaxFractional is Maximum Fractional Value (0062,000E), 1 to 255, for
	// Fractional; 255 when zero.
	MaxFractional int
	// Segments describe the segments, in the order they are written. Every
	// plane's Segment must be one of them.
	Segments []Segment
	// KeepEmptyFrames writes the planes whose mask has no pixel set, which are
	// otherwise left out of the object, as the standard allows and as
	// highdicom does.
	KeepEmptyFrames bool
	// TransferSyntax is Explicit VR Little Endian when empty, or Deflated Image
	// Frame Compression ("1.2.840.10008.1.2.1.98"), the syntax meant for the
	// 1-bit frames of a BINARY segmentation.
	TransferSyntax string
	// ContentLabel is Content Label (0070,0080): a Code String, so capitals,
	// digits, space and underscore, 16 characters at most. Required.
	ContentLabel       string
	ContentDescription string
	ContentCreatorName string
	// InstanceNumber is Instance Number (0020,0013); 1 when zero.
	InstanceNumber int
}

var codeString = regexp.MustCompile(`^[A-Z0-9_ ]{1,16}$`)

// entry is a plane of the output, as it is sorted and numbered.
type entry struct {
	given    int // index of the plane in the order the caller gave them
	segment  *Segment
	source   int // index in sources; -1 for a plane given by its geometry
	frame    int // counted from 0
	mask     []byte
	labels   []uint16 // a label map frame: the segment number of each pixel
	geometry volume.Plane
	distance float64 // along the normal
	position int     // 1-based rank of the position among the frames' positions
}

// set tells whether any pixel of the frame is not zero.
func (e *entry) set() bool {
	if e.labels != nil {
		for _, v := range e.labels {
			if v != 0 {
				return true
			}
		}
		return false
	}
	return anySet(e.mask)
}

// New writes a Segmentation of the planes given, each on a frame of a source
// image, or at a place given by its geometry: the objects the planes lie on are
// the sources, and the new object joins their patient, study and frame of
// reference (see [derive.New]). Type says what a pixel holds.
//
// The mapping is explicit. A plane says which source frame it lies on, and the
// order of the sources is not used for anything: the frames are written sorted
// by segment, and within a segment by position along the stack (the normal of
// the sources' orientation), whatever order the planes and sources came in. A
// LABELMAP has one frame for each position, with every segment in it. New
// refuses, with a [*MappingError], what it would otherwise have to guess:
//
//   - no plane with a pixel set, unless KeepEmptyFrames;
//   - a mask whose length is not Rows*Columns of its source, or that holds a
//     value other than 0 and 1 (a fraction outside 0 to 1);
//   - two planes for one source frame and segment;
//   - in a LABELMAP, two segments with a pixel set at one pixel, which the
//     error names;
//   - a plane of a source that was not given, or of a frame it does not have,
//     or no frame for a source with several;
//   - planes some of which have a source and some a geometry;
//   - sources of different patients, studies or frames of reference, of
//     different sizes or pixel spacings, or one without Image Position
//     (Patient), Image Orientation (Patient) or Pixel Spacing;
//   - a segment missing, repeated or without its property codes, or a plane of
//     a segment that is not described.
//
// Sources whose orientations differ give a Plane Orientation (Patient) to each
// frame instead of one to all. A source with several frames (an enhanced
// image) is referenced by the frame the plane lies on.
func New(sources []*dataset.Dataset, planes []SegmentPlanes, opts WriteOptions) (*dataset.Dataset, error) {
	switch opts.Type {
	case Binary, LabelMap:
	case Fractional:
		if opts.FractionalType != Probability && opts.FractionalType != Occupancy {
			return nil, refuse(MapBadValue, -1, "a FRACTIONAL segmentation needs a FractionalType, Probability or Occupancy")
		}
		if opts.MaxFractional < 0 || opts.MaxFractional > 255 {
			return nil, refuse(MapBadValue, -1, "MaxFractional %d is not between 1 and 255", opts.MaxFractional)
		}
	default:
		return nil, refuse(MapUnsupported, -1, "the segmentation type %s is not known", opts.Type)
	}
	switch opts.TransferSyntax {
	case "", uid.ExplicitVRLittleEndian().String(), compress.DeflatedImageFrameCompression:
	default:
		return nil, refuse(MapUnsupported, -1, "transfer syntax %s is not written; Explicit VR Little Endian and Deflated Image Frame Compression are", opts.TransferSyntax)
	}
	if !codeString.MatchString(opts.ContentLabel) {
		return nil, refuse(MapBadValue, -1, "Content Label %q must be 1 to 16 capitals, digits, spaces or underscores (a Code String)", opts.ContentLabel)
	}
	if opts.Series.Number == 0 {
		return nil, refuse(MapBadValue, -1, "Series.Number is required: Series Number is Type 1 in the Segmentation Series Module (PS3.3 C.8.20.1)")
	}
	segments, err := checkSegments(opts.Segments)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, refuse(MapUnknownSource, -1, "no source: the patient, the study and the frame of reference come from the sources")
	}
	byUID := map[string]int{}
	for i, src := range sources {
		if src == nil {
			return nil, refuse(MapUnknownSource, -1, "source %d is nil", i)
		}
		u := src.TextOrEmpty(tagSOPInstance)
		if u == "" {
			return nil, refuse(MapUnknownSource, -1, "source %d has no SOP Instance UID", i)
		}
		if j, dup := byUID[u]; dup {
			return nil, refuse(MapUnknownSource, -1, "sources %d and %d have the SOP Instance UID %s", j, i, u)
		}
		byUID[u] = i
	}

	max := 0
	if opts.Type == Fractional {
		max = opts.MaxFractional
		if max == 0 {
			max = 255
		}
	}
	entries, err := collect(sources, byUID, segments, planes, opts.Type, max)
	if err != nil {
		return nil, err
	}
	explicit := entries[0].source < 0
	for _, e := range entries {
		if (e.source < 0) != explicit {
			return nil, refuse(MapMixedSources, e.given, "some planes lie on a source and some are given by their geometry; an object has one kind")
		}
	}
	if opts.Type == LabelMap {
		entries, err = combineLabels(entries)
		if err != nil {
			return nil, err
		}
	}
	if _, err := arrange(entries); err != nil {
		return nil, err
	}
	if !opts.KeepEmptyFrames {
		kept := entries[:0]
		for _, e := range entries {
			if e.set() {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	if len(entries) == 0 {
		return nil, refuse(MapNoPlanes, -1, "no plane has a pixel set; an object with no frame is not valid (set KeepEmptyFrames to write the empty planes)")
	}
	perFrameOrientation, err := arrange(entries)
	if err != nil {
		return nil, err
	}
	if explicit {
		if err := checkExplicitDuplicates(entries); err != nil {
			return nil, err
		}
	}

	o := opts.Options
	o.SOPClassUID = SegmentationStorage
	if opts.Type == LabelMap {
		o.SOPClassUID = LabelMapSegmentationStorage
	}
	o.Modality = "SEG"
	o.CopyFrameOfReference = true
	ds, err := derive.New(sources, o)
	if err != nil {
		var conflict *derive.ConflictError
		if errors.As(err, &conflict) {
			return nil, &MappingError{Kind: MapMixedSources, Plane: -1, Detail: err.Error(), cause: err}
		}
		return nil, err
	}
	if !explicit {
		refs, err := derive.RefsOf(sources)
		if err != nil {
			return nil, err
		}
		if err := derive.AddCommonInstanceReference(ds, refs); err != nil {
			return nil, err
		}
	}
	rows, columns := entries[0].geometry.Rows, entries[0].geometry.Columns
	b := &builder{ds: ds, sources: sources, opts: opts, rows: rows, columns: columns, entries: entries, segments: segments, max: max, explicit: explicit}
	if err := b.build(perFrameOrientation); err != nil {
		return nil, err
	}
	if opts.TransferSyntax == compress.DeflatedImageFrameCompression {
		if err := ds.CompressDeflatedImageFrameInPlace(); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

// checkSegments checks the descriptions of the segments and returns them by
// number.
func checkSegments(list []Segment) (map[int]*Segment, error) {
	if len(list) == 0 {
		return nil, refuse(MapBadSegment, -1, "no segment is described; a segmentation has at least one (Segment Sequence is Type 1)")
	}
	byNumber := map[int]*Segment{}
	for i := range list {
		s := &list[i]
		if s.Number < 1 || s.Number > 65535 {
			return nil, refuse(MapBadSegment, -1, "Segment Number %d is not between 1 and 65535", s.Number)
		}
		if _, dup := byNumber[s.Number]; dup {
			return nil, refuse(MapBadSegment, -1, "Segment Number %d is used by two segments", s.Number)
		}
		byNumber[s.Number] = s
		if s.Label == "" {
			return nil, refuse(MapBadSegment, -1, "segment %d has no Segment Label (Type 1)", s.Number)
		}
		if s.Category.Value == "" || s.Category.SchemeDesignator == "" || s.PropertyType.Value == "" || s.PropertyType.SchemeDesignator == "" {
			return nil, refuse(MapBadSegment, -1, "segment %d needs a Segmented Property Category and Type, each with a code value and a scheme (Type 1)", s.Number)
		}
		switch s.Algorithm {
		case "", Manual:
		case SemiAutomatic, Automatic:
			if s.AlgorithmName == "" {
				return nil, refuse(MapBadSegment, -1, "segment %d is %s and needs a Segment Algorithm Name", s.Number, s.Algorithm)
			}
		default:
			return nil, refuse(MapBadSegment, -1, "segment %d: Segment Algorithm Type %q is not MANUAL, SEMIAUTOMATIC or AUTOMATIC", s.Number, s.Algorithm)
		}
		if (s.TrackingID == "") != (s.TrackingUID == "") {
			return nil, refuse(MapBadSegment, -1, "segment %d has only one of Tracking ID and Tracking UID; each requires the other", s.Number)
		}
	}
	return byNumber, nil
}

// collect flattens the planes into entries and checks each against its source
// (or its own geometry) and the type. For a FRACTIONAL object the entries hold
// the stored values, round(fraction * max).
func collect(sources []*dataset.Dataset, byUID map[string]int, segments map[int]*Segment, planes []SegmentPlanes, typ Type, max int) ([]entry, error) {
	type key struct {
		segment, source, frame int
	}
	seen := map[key]int{}
	var out []entry
	given := 0
	for _, sp := range planes {
		seg, ok := segments[sp.Segment]
		if !ok {
			return nil, refuse(MapBadSegment, given, "the planes are of segment %d, which is not described", sp.Segment)
		}
		for _, p := range sp.Planes {
			idx := given
			given++
			var geometry volume.Plane
			si, frame := -1, 1
			what := "the plane's geometry"
			switch {
			case p.Source != nil && p.Geometry != nil:
				return nil, refuse(MapBadValue, idx, "the plane has a source and a geometry; it has one or the other")
			case p.Source != nil:
				u := p.Source.TextOrEmpty(tagSOPInstance)
				var ok bool
				si, ok = byUID[u]
				if !ok {
					return nil, refuse(MapUnknownSource, idx, "the plane lies on %q, which is not among the sources", u)
				}
				frame = p.Frame
				if frame == 0 {
					if n := sources[si].Ints(tagNumberOfFrames); len(n) == 1 && n[0] > 1 {
						return nil, refuse(MapUnknownSource, idx, "source %s has %d frames and the plane names none: set Frame", u, n[0])
					}
					frame = 1
				}
				var err error
				geometry, err = volume.PlaneOf(sources[si], frame-1)
				if err != nil {
					var e *volume.Error
					if errors.As(err, &e) && strings.Contains(e.Detail, "does not exist") {
						return nil, refuse(MapUnknownSource, idx, "source %s has no frame %d", u, frame)
					}
					return nil, refuse(MapMissingGeometry, idx, "source %s: %v", u, err)
				}
				what = "source " + u
			case p.Geometry != nil:
				geometry = *p.Geometry
				if err := checkGeometry(geometry); err != nil {
					return nil, refuse(MapMissingGeometry, idx, "%v", err)
				}
			default:
				return nil, refuse(MapUnknownSource, idx, "the plane names no source and has no geometry")
			}
			cells := geometry.Rows * geometry.Columns
			e := entry{given: idx, segment: seg, source: si, frame: frame - 1, geometry: geometry}
			if typ == Fractional {
				if p.Mask != nil {
					return nil, refuse(MapBadValue, idx, "a FRACTIONAL segmentation takes Fractions, not a Mask")
				}
				if len(p.Fractions) != cells {
					return nil, refuse(MapPlaneSize, idx, "the fractions are %d values; %s is %d by %d, which is %d", len(p.Fractions), what, geometry.Rows, geometry.Columns, cells)
				}
				e.mask = make([]byte, cells)
				for k, v := range p.Fractions {
					if !(v >= 0 && v <= 1) {
						return nil, refuse(MapBadValue, idx, "fraction %v at pixel %d (row %d, column %d) is not between 0 and 1", v, k, k/geometry.Columns, k%geometry.Columns)
					}
					e.mask[k] = byte(math.Round(v * float64(max)))
				}
			} else {
				if p.Fractions != nil {
					return nil, refuse(MapBadValue, idx, "a %s segmentation takes a Mask, not Fractions", typ)
				}
				if len(p.Mask) != cells {
					return nil, refuse(MapPlaneSize, idx, "the mask has %d values; %s is %d by %d, which is %d", len(p.Mask), what, geometry.Rows, geometry.Columns, cells)
				}
				for k, v := range p.Mask {
					if v > 1 {
						return nil, refuse(MapBadValue, idx, "the mask of a %s segmentation holds 0 and 1, and value %d is at pixel %d (row %d, column %d)", typ, v, k, k/geometry.Columns, k%geometry.Columns)
					}
				}
				e.mask = p.Mask
			}
			if si >= 0 {
				k := key{sp.Segment, si, frame}
				if first, dup := seen[k]; dup {
					return nil, refuse(MapDuplicate, idx, "segment %d already has plane %d on frame %d of %s", sp.Segment, first, frame, what)
				}
				seen[k] = idx
			}
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, refuse(MapNoPlanes, -1, "no plane was given")
	}
	return out, nil
}

// checkGeometry checks a plane given by its geometry.
func checkGeometry(g volume.Plane) error {
	if g.Rows < 1 || g.Rows > 65535 || g.Columns < 1 || g.Columns > 65535 {
		return fmt.Errorf("the geometry is %d by %d pixels; Rows and Columns are 1 to 65535", g.Rows, g.Columns)
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	for _, v := range g.Position {
		if !finite(v) {
			return errors.New("the Image Position (Patient) is not finite")
		}
	}
	for _, v := range g.Orientation {
		if !finite(v) {
			return errors.New("the Image Orientation (Patient) is not finite")
		}
	}
	if !(g.SliceThickness > 0) || math.IsInf(g.SliceThickness, 0) {
		return errors.New("SliceThickness is required and must be positive: Slice Thickness is Type 1C in the Pixel Measures of a segmentation, and a plane with no source has nowhere to take it from")
	}
	if !(g.PixelSpacing[0] > 0 && g.PixelSpacing[1] > 0 && finite(g.PixelSpacing[0]) && finite(g.PixelSpacing[1])) {
		return errors.New("the Pixel Spacing must be positive")
	}
	return nil
}

// combineLabels makes the frames of a label map: the planes of all segments at
// one place become one frame holding the number of the segment in each pixel.
// Two segments with a pixel set at one pixel are refused, naming the pixel.
func combineLabels(entries []entry) ([]entry, error) {
	type key struct{ source, frame int }
	index := map[key]int{}
	var out []entry
	find := func(e entry) int {
		if e.source >= 0 {
			if i, ok := index[key{e.source, e.frame}]; ok {
				return i
			}
			return -1
		}
		for i := range out {
			if out[i].source < 0 && planemap.Fits(e.geometry.Position, e.geometry.Orientation, out[i].geometry, 0, 0) {
				return i
			}
		}
		return -1
	}
	for _, e := range entries {
		i := find(e)
		if i < 0 {
			i = len(out)
			out = append(out, entry{given: e.given, source: e.source, frame: e.frame, geometry: e.geometry, labels: make([]uint16, len(e.mask))})
			if e.source >= 0 {
				index[key{e.source, e.frame}] = i
			}
		}
		c := &out[i]
		if len(c.labels) != len(e.mask) {
			return nil, refuse(MapPlaneSize, e.given, "the plane has %d pixels where the plane at the same place has %d", len(e.mask), len(c.labels))
		}
		for k, v := range e.mask {
			if v == 0 {
				continue
			}
			if c.labels[k] != 0 {
				cols := c.geometry.Columns
				return nil, refuse(MapBadValue, e.given, "segments %d and %d both have pixel %d (row %d, column %d) set in plane %d; a label map holds one segment in a pixel", c.labels[k], e.segment.Number, k, k/cols, k%cols, c.given)
			}
			c.labels[k] = uint16(e.segment.Number)
		}
	}
	return out, nil
}

// arrange puts the entries in segment order and then position order along the
// normal and numbers the positions, by [planemap.Arrange], and says whether the
// orientations differ, so that each frame has its own.
func arrange(entries []entry) (perFrame bool, err error) {
	items := make([]planemap.Item, len(entries))
	for i, e := range entries {
		group := 0
		if e.segment != nil {
			group = e.segment.Number
		}
		items[i] = planemap.Item{Group: group, Geometry: e.geometry}
	}
	layout, err := planemap.Arrange(items)
	if err != nil {
		var pe *planemap.Error
		if errors.As(err, &pe) {
			switch {
			case pe.Item < 0:
				return false, refuse(MapNoPlanes, -1, "%s", pe.Detail)
			case pe.Item == 0:
				return false, refuse(MapMissingGeometry, entries[0].given, "%s", pe.Detail)
			}
			return false, refuse(MapMixedSources, entries[pe.Item].given, "%s", pe.Detail)
		}
		return false, err
	}
	sorted := make([]entry, len(entries))
	for i, at := range layout.Order {
		e := entries[at]
		e.distance = layout.Distance[at]
		e.position = layout.Position[at]
		sorted[i] = e
	}
	copy(entries, sorted)
	return layout.PerFrameOrientation, nil
}

// checkExplicitDuplicates refuses two planes of one segment at one place: planes
// given by their geometry have no source frame to tell them apart by.
func checkExplicitDuplicates(entries []entry) error {
	type key struct{ segment, position int }
	seen := map[key]int{}
	for _, e := range entries {
		n := 0
		if e.segment != nil {
			n = e.segment.Number
		}
		k := key{n, e.position}
		if first, dup := seen[k]; dup {
			return refuse(MapDuplicate, e.given, "segment %d already has plane %d at this position", n, first)
		}
		seen[k] = e.given
	}
	return nil
}

func anySet(mask []byte) bool {
	for _, v := range mask {
		if v != 0 {
			return true
		}
	}
	return false
}
