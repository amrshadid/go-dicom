package seg

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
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

// Plane is one plane of a mask: Rows*Columns values, row by row, for one frame
// of one source image.
type Plane struct {
	// Source is the data set the plane lies on, one of the sources given to
	// New (found by its SOP Instance UID).
	Source *dataset.Dataset
	// Frame is the frame of Source the plane lies on, counted from 1; 0 is the
	// only frame of an image of its own.
	Frame int
	// Mask is Rows*Columns bytes: 0 or 1 for a BINARY segmentation. Any other
	// value is refused, not rounded, so that a mask of 0 and 255 is not taken
	// for one of 0 and 1.
	Mask []byte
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
	// Type is what a pixel holds. Binary is the only type New writes in this
	// version.
	Type Type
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
	source   int // index in sources
	frame    int // counted from 0
	mask     []byte
	geometry volume.Plane
	distance float64 // along the normal
	position int     // 1-based rank of the position among the frames' positions
}

// New writes a BINARY Segmentation of the planes given, each on a frame of a
// source image: the objects the planes lie on are the sources, and the new
// object joins their patient, study and frame of reference (see [derive.New]).
//
// The mapping is explicit. A plane says which source frame it lies on, and the
// order of the sources is not used for anything: the frames are written sorted
// by segment, and within a segment by position along the stack (the normal of
// the sources' orientation), whatever order the planes and sources came in. New
// refuses, with a [*MappingError], what it would otherwise have to guess:
//
//   - no plane with a pixel set, unless KeepEmptyFrames;
//   - a mask whose length is not Rows*Columns of its source, or that holds a
//     value other than 0 and 1;
//   - two planes for one source frame and segment;
//   - a plane of a source that was not given, or of a frame it does not have;
//   - sources of different patients, studies or frames of reference, of
//     different sizes or pixel spacings, or one without Image Position
//     (Patient), Image Orientation (Patient) or Pixel Spacing;
//   - a segment missing, repeated or without its property codes, or a plane of
//     a segment that is not described.
//
// Sources whose orientations differ give a Plane Orientation (Patient) to each
// frame instead of one to all.
func New(sources []*dataset.Dataset, planes []SegmentPlanes, opts WriteOptions) (*dataset.Dataset, error) {
	if opts.Type != Binary {
		return nil, refuse(MapUnsupported, -1, "%s is not written by this version; only BINARY is", opts.Type)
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
		return nil, refuse(MapUnknownSource, -1, "no source image: a plane lies on a source frame")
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

	entries, err := collect(sources, byUID, segments, planes)
	if err != nil {
		return nil, err
	}
	rows, columns := entries[0].geometry.Rows, entries[0].geometry.Columns
	perFrameOrientation, err := sortEntries(entries, sources)
	if err != nil {
		return nil, err
	}
	if !opts.KeepEmptyFrames {
		kept := entries[:0]
		for _, e := range entries {
			if anySet(e.mask) {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	if len(entries) == 0 {
		return nil, refuse(MapNoPlanes, -1, "no plane has a pixel set; an object with no frame is not valid (set KeepEmptyFrames to write the empty planes)")
	}
	rankPositions(entries)

	o := opts.Options
	o.SOPClassUID = SegmentationStorage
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
	refs, err := derive.RefsOf(sources)
	if err != nil {
		return nil, err
	}
	if err := derive.AddCommonInstanceReference(ds, refs); err != nil {
		return nil, err
	}
	b := &builder{ds: ds, sources: sources, opts: opts, rows: rows, columns: columns, entries: entries, segments: segments}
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

// collect flattens the planes into entries and checks each against its source.
func collect(sources []*dataset.Dataset, byUID map[string]int, segments map[int]*Segment, planes []SegmentPlanes) ([]entry, error) {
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
			if p.Source == nil {
				return nil, refuse(MapUnknownSource, idx, "the plane names no source")
			}
			u := p.Source.TextOrEmpty(tagSOPInstance)
			si, ok := byUID[u]
			if !ok {
				return nil, refuse(MapUnknownSource, idx, "the plane lies on %q, which is not among the sources", u)
			}
			frame := p.Frame
			if frame == 0 {
				frame = 1
			}
			plane, err := volume.PlaneOf(sources[si], frame-1)
			if err != nil {
				var e *volume.Error
				if errors.As(err, &e) && strings.Contains(e.Detail, "does not exist") {
					return nil, refuse(MapUnknownSource, idx, "source %s has no frame %d", u, frame)
				}
				return nil, refuse(MapMissingGeometry, idx, "source %s: %v", u, err)
			}
			if len(p.Mask) != plane.Rows*plane.Columns {
				return nil, refuse(MapPlaneSize, idx, "the mask has %d values; source %s is %d by %d, which is %d", len(p.Mask), u, plane.Rows, plane.Columns, plane.Rows*plane.Columns)
			}
			for k, v := range p.Mask {
				if v > 1 {
					return nil, refuse(MapBadValue, idx, "the mask of a BINARY segmentation holds 0 and 1, and value %d is at pixel %d (row %d, column %d)", v, k, k/plane.Columns, k%plane.Columns)
				}
			}
			k := key{sp.Segment, si, frame}
			if first, dup := seen[k]; dup {
				return nil, refuse(MapDuplicate, idx, "segment %d already has plane %d on frame %d of %s", sp.Segment, first, frame, u)
			}
			seen[k] = idx
			out = append(out, entry{given: idx, segment: seg, source: si, frame: frame - 1, mask: p.Mask, geometry: plane})
		}
	}
	if len(out) == 0 {
		return nil, refuse(MapNoPlanes, -1, "no plane was given")
	}
	return out, nil
}

// sortEntries checks that the planes agree in size and spacing, puts them in
// segment order and then position order along the normal, and says whether
// their orientations differ, so that each frame has its own.
func sortEntries(entries []entry, sources []*dataset.Dataset) (perFrame bool, err error) {
	first := entries[0].geometry
	for _, e := range entries[1:] {
		g := e.geometry
		if g.Rows != first.Rows || g.Columns != first.Columns {
			return false, refuse(MapMixedSources, e.given, "the plane is %d by %d where plane %d is %d by %d", g.Rows, g.Columns, entries[0].given, first.Rows, first.Columns)
		}
		for k := range g.PixelSpacing {
			if math.Abs(g.PixelSpacing[k]-first.PixelSpacing[k]) > 1e-6*first.PixelSpacing[k] {
				return false, refuse(MapMixedSources, e.given, "Pixel Spacing %v where plane %d has %v", g.PixelSpacing, entries[0].given, first.PixelSpacing)
			}
		}
		for k := range g.Orientation {
			if math.Abs(g.Orientation[k]-first.Orientation[k]) > 1e-4 {
				perFrame = true
			}
		}
	}
	row := [3]float64{first.Orientation[0], first.Orientation[1], first.Orientation[2]}
	col := [3]float64{first.Orientation[3], first.Orientation[4], first.Orientation[5]}
	normal := [3]float64{row[1]*col[2] - row[2]*col[1], row[2]*col[0] - row[0]*col[2], row[0]*col[1] - row[1]*col[0]}
	if l := math.Sqrt(normal[0]*normal[0] + normal[1]*normal[1] + normal[2]*normal[2]); l < 0.5 {
		return false, refuse(MapMissingGeometry, entries[0].given, "Image Orientation (Patient) %v is not two perpendicular directions", first.Orientation)
	}
	for i := range entries {
		p := entries[i].geometry.Position
		entries[i].distance = p[0]*normal[0] + p[1]*normal[1] + p[2]*normal[2]
	}
	sort.SliceStable(entries, func(a, b int) bool {
		if entries[a].segment.Number != entries[b].segment.Number {
			return entries[a].segment.Number < entries[b].segment.Number
		}
		return entries[a].distance < entries[b].distance
	})
	return perFrame, nil
}

// rankPositions numbers the positions the frames lie at, from 1, by distance
// along the normal: two within a hundredth of a millimeter are one position.
func rankPositions(entries []entry) {
	var distances []float64
	for _, e := range entries {
		distances = append(distances, e.distance)
	}
	sort.Float64s(distances)
	var unique []float64
	for _, d := range distances {
		if len(unique) == 0 || d-unique[len(unique)-1] > 0.01 {
			unique = append(unique, d)
		}
	}
	for i := range entries {
		entries[i].position = sort.Search(len(unique), func(k int) bool { return unique[k] >= entries[i].distance-0.01 }) + 1
	}
}

func anySet(mask []byte) bool {
	for _, v := range mask {
		if v != 0 {
			return true
		}
	}
	return false
}

// builder makes the attributes of the Segmentation modules.
type builder struct {
	ds       *dataset.Dataset
	sources  []*dataset.Dataset
	opts     WriteOptions
	rows     int
	columns  int
	entries  []entry
	segments map[int]*Segment
}

func (b *builder) set(t tag.Tag, vr dataelem.VR, v any) error {
	b.ds.Remove(t)
	return b.ds.Add(dataelem.NewDataElement(t, vr, v))
}

func (b *builder) build(perFrameOrientation bool) error {
	var err error
	step := func(e error) {
		if err == nil {
			err = e
		}
	}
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
	step(b.set(tag.New(0x0028, 0x0100), dataelem.US, uint16(1)))
	step(b.set(tag.New(0x0028, 0x0101), dataelem.US, uint16(1)))
	step(b.set(tag.New(0x0028, 0x0102), dataelem.US, uint16(0)))
	step(b.set(tag.New(0x0028, 0x0103), dataelem.US, uint16(0)))
	step(b.set(tag.New(0x0028, 0x2110), dataelem.CS, "00"))
	step(b.set(tag.New(0x0028, 0x0010), dataelem.US, uint16(b.rows)))
	step(b.set(tag.New(0x0028, 0x0011), dataelem.US, uint16(b.columns)))
	step(b.set(tag.New(0x0028, 0x0008), dataelem.IS, len(b.entries)))
	step(b.set(tagSegmentationType, dataelem.CS, Binary.String()))
	step(b.set(tagSegmentsOverlap, dataelem.CS, b.overlap()))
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

	planes := make([][]uint8, len(b.entries))
	for i, e := range b.entries {
		planes[i] = e.mask
	}
	packed := dataset.PackBits(planes, b.rows, b.columns)
	if packed == nil {
		return refuse(MapPlaneSize, -1, "the planes could not be packed as %d by %d frames", b.rows, b.columns)
	}
	if len(packed)%2 == 1 {
		packed = append(packed, 0)
	}
	step(b.set(tag.New(0x7FE0, 0x0010), dataelem.OB, packed))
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
// same source frame, NO when none do. It is computed from the masks, not
// assumed.
func (b *builder) overlap() string {
	type key struct{ source, frame int }
	bySource := map[key][]*entry{}
	for i := range b.entries {
		e := &b.entries[i]
		k := key{e.source, e.frame}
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
// organization, and two dimensions, the segment and the position.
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
	segment, err := index(tagReferencedSegment, tagSegmentIDSequence, "Segment Number")
	if err != nil {
		return err
	}
	position, err := index(tagImagePosition, tagPlanePosition, "Image Position (Patient)")
	if err != nil {
		return err
	}
	return b.ds.SetSequence(tag.New(0x0020, 0x9222), segment, position)
}

// setGroups writes the Shared and Per-Frame Functional Groups (PS3.3 C.7.6.16):
// the Pixel Measures and, when every frame has one, the Plane Orientation in the
// shared groups; the Frame Content, Plane Position, Derivation Image and Segment
// Identification of each frame in its own.
func (b *builder) setGroups(perFrameOrientation bool) error {
	first := b.entries[0].geometry
	measures := dataset.NewDataset()
	if err := measures.Add(dataelem.NewDataElement(tagPixelSpacing, dataelem.DS, first.PixelSpacing[:])); err != nil {
		return err
	}
	if thickness, ok := b.sources[b.entries[0].source].Text(tag.New(0x0018, 0x0050)); ok && thickness != "" {
		if err := measures.Add(dataelem.NewDataElement(tag.New(0x0018, 0x0050), dataelem.DS, thickness)); err != nil {
			return err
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
		if err := content.Add(dataelem.NewDataElement(tagDimensionIndex, dataelem.UL, []uint32{uint32(e.segment.Number), uint32(e.position)})); err != nil {
			return err
		}
		position := dataset.NewDataset()
		if err := position.Add(dataelem.NewDataElement(tagImagePosition, dataelem.DS, e.geometry.Position[:])); err != nil {
			return err
		}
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
			return err
		}
		if err := derivation.SetSequence(tagSourceImages, sourceItem); err != nil {
			return err
		}
		if err := derivation.SetSequence(tag.New(0x0008, 0x9215), dataset.CodeItem(DerivationSegmentation)); err != nil {
			return err
		}
		id := dataset.NewDataset()
		if err := id.Add(dataelem.NewDataElement(tagReferencedSegment, dataelem.US, uint16(e.segment.Number))); err != nil {
			return err
		}
		for _, add := range []struct {
			t    tag.Tag
			item *dataset.Dataset
		}{{tagFrameContent, content}, {tagPlanePosition, position}, {tagDerivation, derivation}, {tagSegmentIDSequence, id}} {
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

// sequenceElement is a sequence element of one item, to add to the item of a
// functional group sequence.
func sequenceElement(t tag.Tag, item *dataset.Dataset) *dataelem.DataElement {
	holder := dataset.NewDataset()
	_ = holder.SetSequence(t, item)
	e, _ := holder.Get(t)
	return e
}
