package pmap

import (
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/planemap"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/volume"
)

// ParametricMapStorage is the SOP Class UID of a Parametric Map (PS3.4 B.5).
const ParametricMapStorage = "1.2.840.10008.5.1.4.1.1.30"

// RWVM is one Real World Value Mapping item: the units and quantity a map's
// stored values stand for, and the equation that gives them. It is
// [dataset.RealWorldValueMapping], the one reading and writing of the macro.
type RWVM = dataset.RealWorldValueMapping

// PurposeSourceImage is the Purpose of Reference of the image a map was made
// from: DCM 121322, "Source image for image processing operation" (CID 7202).
var PurposeSourceImage = codes.Code{Value: "121322", SchemeDesignator: "DCM", Meaning: "Source image for image processing operation"}

var (
	tagImageType          = tag.New(0x0008, 0x0008)
	tagInstanceNumber     = tag.New(0x0020, 0x0013)
	tagContentLabel       = tag.New(0x0070, 0x0080)
	tagContentDescription = tag.New(0x0070, 0x0081)
	tagContentCreator     = tag.New(0x0070, 0x0084)
	tagContentQualifier   = tag.New(0x0018, 0x9004)
	tagBurnedIn           = tag.New(0x0028, 0x0301)
	tagRecognizable       = tag.New(0x0028, 0x0302)
	tagSamples            = tag.New(0x0028, 0x0002)
	tagPhotometric        = tag.New(0x0028, 0x0004)
	tagBitsAllocated      = tag.New(0x0028, 0x0100)
	tagBitsStored         = tag.New(0x0028, 0x0101)
	tagHighBit            = tag.New(0x0028, 0x0102)
	tagPixelRepresent     = tag.New(0x0028, 0x0103)
	tagRows               = tag.New(0x0028, 0x0010)
	tagColumns            = tag.New(0x0028, 0x0011)
	tagNumberOfFrames     = tag.New(0x0028, 0x0008)
	tagLossy              = tag.New(0x0028, 0x2110)
	tagPresentationShape  = tag.New(0x2050, 0x0020)
	tagPixelPresentation  = tag.New(0x0008, 0x9205)
	tagAcquisitionContext = tag.New(0x0040, 0x0555)
	tagPixelData          = tag.New(0x7FE0, 0x0010)

	tagSharedGroups   = tag.New(0x5200, 0x9229)
	tagPerFrameGroups = tag.New(0x5200, 0x9230)
	tagPixelMeasures  = tag.New(0x0028, 0x9110)
	tagPixelSpacing   = tag.New(0x0028, 0x0030)
	tagSliceThickness = tag.New(0x0018, 0x0050)
	tagPlaneOrient    = tag.New(0x0020, 0x9116)
	tagImageOrient    = tag.New(0x0020, 0x0037)
	tagPlanePosition  = tag.New(0x0020, 0x9113)
	tagImagePosition  = tag.New(0x0020, 0x0032)
	tagFrameContent   = tag.New(0x0020, 0x9111)
	tagDimensionIndex = tag.New(0x0020, 0x9157)
	tagDerivation     = tag.New(0x0008, 0x9124)
	tagFrameType      = tag.New(0x0040, 0x9092) // ParametricMapFrameTypeSequence
	tagFrameTypeValue = tag.New(0x0008, 0x9007)
	tagIdentity       = tag.New(0x0028, 0x9145) // PixelValueTransformationSequence
	tagRescaleInter   = tag.New(0x0028, 0x1052)
	tagRescaleSlope   = tag.New(0x0028, 0x1053)
	tagRescaleType    = tag.New(0x0028, 0x1054)
	tagFrameVOI       = tag.New(0x0028, 0x9132) // FrameVOILUTSequence
	tagWindowCenter   = tag.New(0x0028, 0x1050)
	tagWindowWidth    = tag.New(0x0028, 0x1051)
	tagWindowExplain  = tag.New(0x0028, 0x1055)
	tagVOIFunction    = tag.New(0x0028, 0x1056)
	tagSOPClass       = tag.New(0x0008, 0x0016)
	tagSOPInstance    = tag.New(0x0008, 0x0018)
)

// Plane is the values of one frame of a map: Rows*Columns of them, row by row,
// lying on one frame of a source image or at a place given by Geometry. Exactly
// one of Float32, Float64, Uint16 and Int16 is set, and every plane of a map
// sets the same one: that is the pixel data of the map.
type Plane struct {
	// Source is the data set the plane lies on, one of the sources given to
	// New (found by its SOP Instance UID). Nil for a plane given by Geometry.
	Source *dataset.Dataset
	// Frame is the frame of Source the plane lies on, counted from 1; 0 is
	// the only frame of an image of its own and is refused for a source with
	// several.
	Frame int
	// Geometry places a plane that lies on no source image. It is used when
	// Source is nil, and then every plane of the map has one; the sources
	// then only give the patient, the study and the Frame of Reference.
	Geometry *volume.Plane

	Float32 []float32
	Float64 []float64
	Uint16  []uint16
	Int16   []int16

	// Mapping replaces WriteOptions.Mapping for this frame (a map whose
	// frames are different quantities). When any plane has one the maps are
	// written in each frame's functional group instead of the shared one.
	Mapping *RWVM
}

// WriteOptions say what New writes. The identity of the object (patient,
// study, series, equipment, UIDs) is the embedded [derive.Options]; New sets
// its SOPClassUID, asks for the Frame of Reference of the sources, and makes
// Modality "OT" when it is empty (PS3.3 C.8.32.1: the modality of the source
// images when it is one, OT for several).
type WriteOptions struct {
	derive.Options
	// ContentLabel is Content Label (0070,0080): a Code String, so capitals,
	// digits, space and underscore, 16 characters at most. Required.
	ContentLabel       string
	ContentDescription string
	ContentCreatorName string
	// InstanceNumber is Instance Number (0020,0013); 1 when zero.
	InstanceNumber int
	// Derivation is the Derivation Code of frames that lie on a source image
	// (PS3.3 C.7.6.16.2.6, CID 7203): what was done to the source to make the
	// map, such as DCM 129105 "Diffusion image analysis", DCM 129104
	// "Perfusion image analysis" or a pixel by pixel operation. Required
	// when the planes have sources: no one code says "a map", and a wrong one
	// is worse than none.
	Derivation codes.Code
	// Mapping is the Real World Value Mapping of the frames that have none of
	// their own: label, explanation (both required), units (required) and
	// quantity. For floating point pixels the stored value is the real world
	// value, so a zero Slope and Intercept are written as 1 and 0; for
	// integer pixels the Slope must be given (and Intercept) or a LUT. First
	// and Last, when both are zero, are the lowest and highest value
	// written (the finite ones for floats); when given they must cover them.
	Mapping RWVM
	// WindowCenter and WindowWidth are the VOI window written for rendering
	// (PS3.3 A.75: a Parametric Map shall be renderable without special
	// processing), in stored values. A zero width is the range of the
	// finite values written.
	WindowCenter, WindowWidth float64
	// AllowNonFinite accepts NaN and the infinities in floating point pixels,
	// which a viewer cannot window. Without it they are refused; with it the
	// window and the Real World Value First and Last Value Mapped are those
	// of the finite values.
	AllowNonFinite bool
	// ImageFlavor and DerivedPixelContrast are values 3 and 4 of Image Type
	// and of the frames' Frame Type (PS3.3 C.8.32.2): "VOLUME" and "NONE"
	// when empty.
	ImageFlavor, DerivedPixelContrast string
	// ContentQualification is PRODUCT, RESEARCH or SERVICE (0018,9004);
	// RESEARCH when empty. RecognizableVisualFeatures is YES or NO; NO when
	// empty.
	ContentQualification       string
	RecognizableVisualFeatures string
	// TransferSyntax is Explicit VR Little Endian when empty. For floating
	// point pixels it can be nothing else: PS3.5 8.2 holds Float and Double
	// Float Pixel Data to Native format, and the transfer syntaxes of
	// encapsulated pixel data, Deflated Image Frame Compression among them,
	// are not used with them. For integer pixels it can also be Deflated
	// Image Frame Compression, RLE Lossless, JPEG-LS Lossless or JPEG 2000
	// Lossless.
	TransferSyntax string
}

var codeString = regexp.MustCompile(`^[A-Z0-9_ ]{1,16}$`)

// kind is what the pixels hold.
type kind int

const (
	kindFloat32 kind = iota + 1
	kindFloat64
	kindUint16
	kindInt16
)

func (k kind) String() string {
	return [...]string{"", "float32", "float64", "uint16", "int16"}[k]
}

func (k kind) float() bool { return k == kindFloat32 || k == kindFloat64 }

func (p *Plane) kind() (kind, int, error) {
	var found []kind
	n := 0
	if p.Float32 != nil {
		found, n = append(found, kindFloat32), len(p.Float32)
	}
	if p.Float64 != nil {
		found, n = append(found, kindFloat64), len(p.Float64)
	}
	if p.Uint16 != nil {
		found, n = append(found, kindUint16), len(p.Uint16)
	}
	if p.Int16 != nil {
		found, n = append(found, kindInt16), len(p.Int16)
	}
	if len(found) != 1 {
		return 0, 0, fmt.Errorf("a plane has exactly one of Float32, Float64, Uint16 and Int16 set; this has %d", len(found))
	}
	return found[0], n, nil
}

// values returns the plane's values as float64, which holds each kind
// exactly.
func (p *Plane) values() []float64 {
	switch {
	case p.Float32 != nil:
		out := make([]float64, len(p.Float32))
		for i, v := range p.Float32 {
			out[i] = float64(v)
		}
		return out
	case p.Float64 != nil:
		return p.Float64
	case p.Uint16 != nil:
		out := make([]float64, len(p.Uint16))
		for i, v := range p.Uint16 {
			out[i] = float64(v)
		}
		return out
	}
	out := make([]float64, len(p.Int16))
	for i, v := range p.Int16 {
		out[i] = float64(v)
	}
	return out
}

// entry is a plane of the output, as it is sorted and numbered.
type entry struct {
	given    int
	source   int // index in sources; -1 for a plane given by its geometry
	frame    int // counted from 0
	plane    *Plane
	geometry volume.Plane
	distance float64
	position int
	mapping  *RWVM
}

// MappingError is a set of planes New refuses to write, with the plane
// (counted from 0 in the order given, -1 for the object) and the reason.
type MappingError struct {
	Plane  int
	Detail string
	cause  error
}

func (e *MappingError) Error() string {
	if e.Plane < 0 {
		return "pmap: " + e.Detail
	}
	return fmt.Sprintf("pmap: plane %d: %s", e.Plane, e.Detail)
}

func (e *MappingError) Unwrap() error { return e.cause }

func refuse(plane int, format string, args ...any) *MappingError {
	return &MappingError{Plane: plane, Detail: fmt.Sprintf(format, args...)}
}

// New writes a Parametric Map of the planes given, each on a frame of a source
// image or at a place given by its geometry: the objects the planes lie on are
// the sources, and the new object joins their patient, study and Frame of
// Reference (see [derive.New]).
//
// The mapping is explicit and the order of the planes is not used: the frames
// are written sorted by position along the normal of the planes. New refuses,
// with a [*MappingError], what it would otherwise have to guess: no plane; a
// plane with none or several kinds of values, or of another kind than the
// first; a plane whose size is not Rows*Columns of its source; a plane of a
// source that was not given, of a frame it does not have, or two planes of
// one source frame; planes some of which have a source and some a geometry;
// non-finite floats without AllowNonFinite; a mapping without a label, an
// explanation or units; a First and Last that do not cover the values;
// sources of different patients, studies or Frames of Reference.
func New(sources []*dataset.Dataset, planes []Plane, opts WriteOptions) (*dataset.Dataset, error) {
	if !codeString.MatchString(opts.ContentLabel) {
		return nil, refuse(-1, "Content Label %q must be 1 to 16 capitals, digits, spaces or underscores (a Code String)", opts.ContentLabel)
	}
	if opts.Series.Number == 0 {
		return nil, refuse(-1, "Series.Number is required: Series Number is Type 1 in the Parametric Map Series Module (PS3.3 C.8.32.1)")
	}
	if len(sources) == 0 {
		return nil, refuse(-1, "no source: the patient, the study and the Frame of Reference come from the sources")
	}
	if len(planes) == 0 {
		return nil, refuse(-1, "no plane was given")
	}
	if planes[0].Source != nil && (opts.Derivation.Value == "" || opts.Derivation.SchemeDesignator == "") {
		return nil, refuse(-1, "Derivation is required for planes that lie on sources: the code of CID 7203 for what made the map from them, such as DCM 129105 Diffusion image analysis")
	}
	byUID := map[string]int{}
	for i, src := range sources {
		if src == nil {
			return nil, refuse(-1, "source %d is nil", i)
		}
		u := src.TextOrEmpty(tagSOPInstance)
		if u == "" {
			return nil, refuse(-1, "source %d has no SOP Instance UID", i)
		}
		if j, dup := byUID[u]; dup {
			return nil, refuse(-1, "sources %d and %d have the SOP Instance UID %s", j, i, u)
		}
		byUID[u] = i
	}

	var k kind
	entries := make([]entry, len(planes))
	seen := map[[2]int]int{}
	for i := range planes {
		p := &planes[i]
		pk, n, err := p.kind()
		if err != nil {
			return nil, refuse(i, "%v", err)
		}
		if i == 0 {
			k = pk
		} else if pk != k {
			return nil, refuse(i, "the values are %s where plane 0 has %s; a map has one kind of pixel data", pk, k)
		}
		e := entry{given: i, source: -1, frame: 0, plane: p, mapping: p.Mapping}
		what := "the plane's geometry"
		switch {
		case p.Source != nil && p.Geometry != nil:
			return nil, refuse(i, "the plane has a source and a geometry; it has one or the other")
		case p.Source != nil:
			u := p.Source.TextOrEmpty(tagSOPInstance)
			si, ok := byUID[u]
			if !ok {
				return nil, refuse(i, "the plane lies on %q, which is not among the sources", u)
			}
			frame := p.Frame
			if frame == 0 {
				if nf := sources[si].Ints(tagNumberOfFrames); len(nf) == 1 && nf[0] > 1 {
					return nil, refuse(i, "source %s has %d frames and the plane names none: set Frame", u, nf[0])
				}
				frame = 1
			}
			g, err := volume.PlaneOf(sources[si], frame-1)
			if err != nil {
				return nil, refuse(i, "source %s: %v", u, err)
			}
			e.source, e.frame, e.geometry = si, frame-1, g
			what = "source " + u
			key := [2]int{si, frame}
			if first, dup := seen[key]; dup {
				return nil, refuse(i, "plane %d is already on frame %d of %s", first, frame, what)
			}
			seen[key] = i
		case p.Geometry != nil:
			if err := planemap.CheckGeometry(*p.Geometry); err != nil {
				return nil, refuse(i, "%v", err)
			}
			e.geometry = *p.Geometry
		default:
			return nil, refuse(i, "the plane names no source and has no geometry")
		}
		cells := e.geometry.Rows * e.geometry.Columns
		if n != cells {
			return nil, refuse(i, "%d values; %s is %d by %d, which is %d", n, what, e.geometry.Rows, e.geometry.Columns, cells)
		}
		entries[i] = e
	}
	explicit := entries[0].source < 0
	for _, e := range entries {
		if (e.source < 0) != explicit {
			return nil, refuse(e.given, "some planes lie on a source and some are given by their geometry; an object has one kind")
		}
	}

	// The finite range, and the non-finite values.
	low, high, finite := math.Inf(1), math.Inf(-1), 0
	for i := range entries {
		for j, v := range entries[i].plane.values() {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				if !opts.AllowNonFinite {
					return nil, refuse(entries[i].given, "value %d is %v; a viewer cannot window it (set AllowNonFinite to write it)", j, v)
				}
				continue
			}
			finite++
			low, high = math.Min(low, v), math.Max(high, v)
		}
	}
	if finite == 0 {
		return nil, refuse(-1, "no finite value in any plane; the range of a map cannot be found")
	}

	switch opts.TransferSyntax {
	case "", uid.ExplicitVRLittleEndian().String():
	case compress.DeflatedImageFrameCompression, compress.RLELossless, compress.JPEGLSLossless, compress.JPEG2000Lossless:
		if k.float() {
			return nil, refuse(-1, "transfer syntax %s cannot hold floating point pixels: PS3.5 8.2 keeps Float Pixel Data and Double Float Pixel Data in Native format, and the encapsulation syntaxes are not used with them", opts.TransferSyntax)
		}
	default:
		return nil, refuse(-1, "transfer syntax %s is not written; Explicit VR Little Endian is, and for integer pixels Deflated Image Frame Compression, RLE Lossless, JPEG-LS Lossless and JPEG 2000 Lossless", opts.TransferSyntax)
	}

	mapping, err := resolveMapping(opts.Mapping, k, low, high)
	if err != nil {
		return nil, refuse(-1, "Mapping: %v", err)
	}
	perFrame := false
	for i := range entries {
		if entries[i].mapping == nil {
			entries[i].mapping = &mapping
			continue
		}
		perFrame = true
		m, err := resolveMapping(*entries[i].mapping, k, low, high)
		if err != nil {
			return nil, refuse(entries[i].given, "Mapping: %v", err)
		}
		entries[i].mapping = &m
	}

	if _, err := arrange(entries); err != nil {
		return nil, err
	}
	perFrameOrientation, err := arrange(entries)
	if err != nil {
		return nil, err
	}
	if explicit {
		seenAt := map[int]int{}
		for _, e := range entries {
			if first, dup := seenAt[e.position]; dup {
				return nil, refuse(e.given, "plane %d is already at this position", first)
			}
			seenAt[e.position] = e.given
		}
	}

	o := opts.Options
	o.SOPClassUID = ParametricMapStorage
	if o.Modality == "" {
		o.Modality = "OT"
	}
	o.CopyFrameOfReference = true
	ds, err := derive.New(sources, o)
	if err != nil {
		var conflict *derive.ConflictError
		if errors.As(err, &conflict) {
			return nil, &MappingError{Plane: -1, Detail: err.Error(), cause: err}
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
	b := &builder{ds: ds, sources: sources, opts: opts, kind: k, entries: entries, mapping: mapping, perFrameMapping: perFrame,
		low: low, high: high, explicit: explicit}
	if err := b.build(perFrameOrientation); err != nil {
		return nil, err
	}
	switch opts.TransferSyntax {
	case compress.DeflatedImageFrameCompression:
		err = ds.CompressDeflatedImageFrameInPlace()
	case compress.RLELossless:
		err = ds.CompressRLELosslessInPlace()
	case compress.JPEGLSLossless:
		err = ds.CompressJPEGLSLosslessInPlace()
	case compress.JPEG2000Lossless:
		err = ds.CompressJPEG2000LosslessInPlace()
	}
	if err != nil {
		return nil, err
	}
	return ds, nil
}

// resolveMapping fills what a mapping leaves to the data and checks it covers
// the values: First and Last from the range written, Slope and Intercept of a
// floating point map as 1 and 0.
func resolveMapping(m RWVM, k kind, low, high float64) (RWVM, error) {
	if m.Label == "" || m.Explanation == "" {
		return m, errors.New("the label (LUT Label) and explanation (LUT Explanation) are Type 1 and required")
	}
	if m.Units.Value == "" || m.Units.SchemeDesignator == "" {
		return m, errors.New("the units (Measurement Units Code Sequence) is Type 1 and required; a UCUM code such as {ratio} or mm2/s")
	}
	if m.LUT != nil && k.float() {
		return m, errors.New("a lookup table cannot map floating point pixels (PS3.3 C.7.6.16.2.11.1)")
	}
	if m.LUT == nil && m.Slope == 0 && m.Intercept == 0 {
		if !k.float() {
			return m, errors.New("a slope is required for integer pixels (a zero slope maps everything to the intercept); give Slope and Intercept or a LUT")
		}
		m.Slope = 1
	}
	if m.Slope == 0 && m.LUT == nil {
		return m, errors.New("the slope is zero")
	}
	if m.First == 0 && m.Last == 0 {
		m.First, m.Last = low, high
		if m.LUT != nil {
			return m, errors.New("a lookup table needs First and Last Value Mapped: its entries are the values from First to Last")
		}
	} else if m.First > low || m.Last < high {
		return m, fmt.Errorf("the First and Last Value Mapped %v and %v do not cover the values %v to %v: values outside them have no real world value", m.First, m.Last, low, high)
	}
	if !k.float() && (m.First != math.Trunc(m.First) || m.Last != math.Trunc(m.Last)) {
		return m, errors.New("the First and Last Value Mapped of integer pixels are whole numbers")
	}
	return m, nil
}

// arrange puts the entries in position order along the normal and numbers the
// positions, by [planemap.Arrange], and says whether the orientations differ.
func arrange(entries []entry) (bool, error) {
	items := make([]planemap.Item, len(entries))
	for i, e := range entries {
		items[i] = planemap.Item{Geometry: e.geometry}
	}
	layout, err := planemap.Arrange(items)
	if err != nil {
		var pe *planemap.Error
		if errors.As(err, &pe) && pe.Item >= 0 {
			return false, refuse(entries[pe.Item].given, "%s", pe.Detail)
		}
		return false, refuse(-1, "%v", err)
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

// builder makes the attributes of the Parametric Map modules.
type builder struct {
	ds              *dataset.Dataset
	sources         []*dataset.Dataset
	opts            WriteOptions
	kind            kind
	entries         []entry
	mapping         RWVM
	perFrameMapping bool
	low, high       float64
	explicit        bool
}

func (b *builder) set(t tag.Tag, vr dataelem.VR, v any) error {
	b.ds.Remove(t)
	return b.ds.Add(dataelem.NewDataElement(t, vr, v))
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func (b *builder) build(perFrameOrientation bool) error {
	var err error
	step := func(e error) {
		if err == nil {
			err = e
		}
	}
	flavor := orDefault(b.opts.ImageFlavor, "VOLUME")
	contrast := orDefault(b.opts.DerivedPixelContrast, "NONE")
	step(b.set(tagImageType, dataelem.CS, []string{"DERIVED", "PRIMARY", flavor, contrast}))
	n := b.opts.InstanceNumber
	if n == 0 {
		n = 1
	}
	step(b.set(tagInstanceNumber, dataelem.IS, n))
	step(b.set(tagContentLabel, dataelem.CS, b.opts.ContentLabel))
	step(b.set(tagContentDescription, dataelem.LO, b.opts.ContentDescription))
	step(b.set(tagContentCreator, dataelem.PN, b.opts.ContentCreatorName))
	step(b.set(tagContentQualifier, dataelem.CS, orDefault(b.opts.ContentQualification, "RESEARCH")))
	step(b.set(tagBurnedIn, dataelem.CS, "NO"))
	step(b.set(tagRecognizable, dataelem.CS, orDefault(b.opts.RecognizableVisualFeatures, "NO")))
	step(b.set(tagPixelPresentation, dataelem.CS, "MONOCHROME"))
	step(b.set(tagPresentationShape, dataelem.CS, "IDENTITY"))
	step(b.set(tagLossy, dataelem.CS, "00"))
	step(b.set(tagSamples, dataelem.US, uint16(1)))
	step(b.set(tagPhotometric, dataelem.CS, "MONOCHROME2"))
	g := b.entries[0].geometry
	step(b.set(tagRows, dataelem.US, uint16(g.Rows)))
	step(b.set(tagColumns, dataelem.US, uint16(g.Columns)))
	step(b.set(tagNumberOfFrames, dataelem.IS, len(b.entries)))
	// Acquisition Context (PS3.3 C.7.6.14) is mandatory and may be empty.
	step(b.ds.SetSequence(tagAcquisitionContext))
	if err != nil {
		return err
	}

	step(planemap.WriteDimensions(b.ds, b.newUID(),
		planemap.Index{Pointer: tagImagePosition, Group: tagPlanePosition, Label: "Image Position (Patient)"}))
	step(b.setGroups(perFrameOrientation))
	if err != nil {
		return err
	}
	return b.setPixels()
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

// setPixels writes the pixel data: Float Pixel Data or Double Float Pixel Data
// (through the dataset package, which is the one place they are encoded) or
// Pixel Data of 16 bits.
func (b *builder) setPixels() error {
	switch b.kind {
	case kindFloat32:
		frames := make([][]float32, len(b.entries))
		for i, e := range b.entries {
			frames[i] = e.plane.Float32
		}
		return b.ds.SetFloatPixelData32(frames)
	case kindFloat64:
		frames := make([][]float64, len(b.entries))
		for i, e := range b.entries {
			frames[i] = e.plane.Float64
		}
		return b.ds.SetFloatPixelData64(frames)
	}
	g := b.entries[0].geometry
	data := make([]byte, 0, 2*len(b.entries)*g.Rows*g.Columns)
	for _, e := range b.entries {
		if b.kind == kindUint16 {
			for _, v := range e.plane.Uint16 {
				data = append(data, byte(v), byte(v>>8))
			}
		} else {
			for _, v := range e.plane.Int16 {
				data = append(data, byte(uint16(v)), byte(uint16(v)>>8))
			}
		}
	}
	signed := uint16(0)
	if b.kind == kindInt16 {
		signed = 1
	}
	var err error
	step := func(e error) {
		if err == nil {
			err = e
		}
	}
	step(b.set(tagBitsAllocated, dataelem.US, uint16(16)))
	step(b.set(tagBitsStored, dataelem.US, uint16(16)))
	step(b.set(tagHighBit, dataelem.US, uint16(15)))
	step(b.set(tagPixelRepresent, dataelem.US, signed))
	step(b.set(tagPixelData, dataelem.OW, data))
	return err
}

// setGroups writes the Shared and Per-Frame Functional Groups (PS3.3
// C.7.6.16, Table A.75-2): Pixel Measures, the Parametric Map Frame Type, the
// identity Pixel Value Transformation, the Frame VOI LUT, the Real World Value
// Mapping and, when every frame has one, the Plane Orientation in the shared
// groups; the Frame Content, Plane Position, Derivation Image (of a frame that
// lies on a source) and, as needed, Plane Orientation and Real World Value
// Mapping of each frame in its own.
func (b *builder) setGroups(perFrameOrientation bool) error {
	first := b.entries[0].geometry
	measures := dataset.NewDataset()
	if err := measures.Add(dataelem.NewDataElement(tagPixelSpacing, dataelem.DS, first.PixelSpacing[:])); err != nil {
		return err
	}
	if first.SliceThickness > 0 {
		if err := measures.Add(dataelem.NewDataElement(tagSliceThickness, dataelem.DS, first.SliceThickness)); err != nil {
			return err
		}
	}
	orientation := func(o [6]float64) (*dataset.Dataset, error) {
		it := dataset.NewDataset()
		return it, it.Add(dataelem.NewDataElement(tagImageOrient, dataelem.DS, o[:]))
	}
	shared := dataset.NewDataset()
	adds := func(into *dataset.Dataset, t tag.Tag, item *dataset.Dataset) error {
		return into.Add(planemap.SequenceElement(t, item))
	}
	if err := adds(shared, tagPixelMeasures, measures); err != nil {
		return err
	}
	if !perFrameOrientation {
		o, _ := orientation(first.Orientation)
		if err := adds(shared, tagPlaneOrient, o); err != nil {
			return err
		}
	}
	flavor := orDefault(b.opts.ImageFlavor, "VOLUME")
	contrast := orDefault(b.opts.DerivedPixelContrast, "NONE")
	frameType := dataset.NewDataset()
	if err := frameType.Add(dataelem.NewDataElement(tagFrameTypeValue, dataelem.CS, []string{"DERIVED", "PRIMARY", flavor, contrast})); err != nil {
		return err
	}
	if err := adds(shared, tagFrameType, frameType); err != nil {
		return err
	}
	// Identity Pixel Value Transformation (C.7.6.16.2.9.1): the stored values
	// are the values the VOI LUT takes.
	identity := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagRescaleInter, dataelem.DS, "0"),
		dataelem.NewDataElement(tagRescaleSlope, dataelem.DS, "1"),
		dataelem.NewDataElement(tagRescaleType, dataelem.LO, "US"),
	} {
		if err := identity.Add(e); err != nil {
			return err
		}
	}
	if err := adds(shared, tagIdentity, identity); err != nil {
		return err
	}
	voi, err := b.voiItem()
	if err != nil {
		return err
	}
	if err := adds(shared, tagFrameVOI, voi); err != nil {
		return err
	}
	if !b.perFrameMapping {
		item, err := b.mappingItem(&b.mapping)
		if err != nil {
			return err
		}
		if err := shared.SetSequence(tag.New(0x0040, 0x9096), item); err != nil {
			return err
		}
	}
	if err := b.ds.SetSequence(tagSharedGroups, shared); err != nil {
		return err
	}

	items := make([]*dataset.Dataset, len(b.entries))
	for i, e := range b.entries {
		item := dataset.NewDataset()
		content := dataset.NewDataset()
		if err := content.Add(dataelem.NewDataElement(tagDimensionIndex, dataelem.UL, []uint32{uint32(e.position)})); err != nil {
			return err
		}
		position := dataset.NewDataset()
		if err := position.Add(dataelem.NewDataElement(tagImagePosition, dataelem.DS, e.geometry.Position[:])); err != nil {
			return err
		}
		if err := adds(item, tagFrameContent, content); err != nil {
			return err
		}
		if err := adds(item, tagPlanePosition, position); err != nil {
			return err
		}
		if e.source >= 0 {
			src := b.sources[e.source]
			ref := derive.InstanceRef{SOPClassUID: src.TextOrEmpty(tagSOPClass), SOPInstanceUID: src.TextOrEmpty(tagSOPInstance)}
			if len(src.Items(tagPerFrameGroups)) > 0 {
				ref.Frames = []int{e.frame + 1}
			}
			d, err := derive.DerivationItem(ref, PurposeSourceImage, b.opts.Derivation, true)
			if err != nil {
				return err
			}
			if err := adds(item, tagDerivation, d); err != nil {
				return err
			}
		}
		if perFrameOrientation {
			o, err := orientation(e.geometry.Orientation)
			if err != nil {
				return err
			}
			if err := adds(item, tagPlaneOrient, o); err != nil {
				return err
			}
		}
		if b.perFrameMapping {
			m, err := b.mappingItem(e.mapping)
			if err != nil {
				return err
			}
			if err := item.SetSequence(tag.New(0x0040, 0x9096), m); err != nil {
				return err
			}
		}
		items[i] = item
	}
	return b.ds.SetSequence(tagPerFrameGroups, items...)
}

// mappingItem is the Real World Value Mapping Sequence item of a mapping, in the
// form of the pixels: integer First and Last for integer pixels, the double
// float pair for floating point ones.
func (b *builder) mappingItem(m *RWVM) (*dataset.Dataset, error) {
	return m.MappingItem(!b.kind.float(), b.kind == kindInt16)
}

// voiItem is the Frame VOI LUT With LUT item: a window over the stored values.
func (b *builder) voiItem() (*dataset.Dataset, error) {
	center, width := b.opts.WindowCenter, b.opts.WindowWidth
	if width <= 0 {
		center, width = (b.low+b.high)/2, b.high-b.low
		if width <= 0 {
			width = 1
		}
	}
	item := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagWindowCenter, dataelem.DS, center),
		dataelem.NewDataElement(tagWindowWidth, dataelem.DS, width),
		dataelem.NewDataElement(tagWindowExplain, dataelem.LO, "Full range of the map"),
		dataelem.NewDataElement(tagVOIFunction, dataelem.CS, "LINEAR"),
	} {
		if err := item.Add(e); err != nil {
			return nil, err
		}
	}
	return item, nil
}
