package seg

import (
	"fmt"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/derive"
)

// The SOP classes of a segmentation (PS3.4 Table B.5-1).
const (
	SegmentationStorage         = "1.2.840.10008.5.1.4.1.1.66.4"
	LabelMapSegmentationStorage = "1.2.840.10008.5.1.4.1.1.66.7"
)

// Type is the Segmentation Type (0062,0001): what a pixel of a frame holds.
type Type int

// The segmentation types.
const (
	// Binary: a pixel is in the segment (1) or not (0), one bit each.
	Binary Type = iota + 1
	// Fractional: a pixel is the degree to which it belongs to the segment,
	// from 0 to Maximum Fractional Value, as a probability or an occupancy.
	Fractional
	// LabelMap: a pixel is the number of the one segment it belongs to, 0 for
	// none. Segments cannot overlap in a label map.
	LabelMap
)

// String is the Defined Term of the type.
func (t Type) String() string {
	switch t {
	case Binary:
		return "BINARY"
	case Fractional:
		return "FRACTIONAL"
	case LabelMap:
		return "LABELMAP"
	}
	return fmt.Sprintf("Type(%d)", int(t))
}

// FractionalType is the Segmentation Fractional Type (0062,0010).
type FractionalType int

// The fractional types.
const (
	Probability FractionalType = iota + 1
	Occupancy
)

// String is the Enumerated Value of the type.
func (t FractionalType) String() string {
	switch t {
	case Probability:
		return "PROBABILITY"
	case Occupancy:
		return "OCCUPANCY"
	}
	return fmt.Sprintf("FractionalType(%d)", int(t))
}

// AlgorithmType is the Segment Algorithm Type (0062,0008).
type AlgorithmType string

// The algorithm types.
const (
	Manual        AlgorithmType = "MANUAL"
	SemiAutomatic AlgorithmType = "SEMIAUTOMATIC"
	Automatic     AlgorithmType = "AUTOMATIC"
)

// Algorithm identifies the algorithm that made a segment (PS3.3 Table 10-19,
// Algorithm Identification Macro).
type Algorithm struct {
	Family     codes.Code // CID 7162
	Name       string
	Version    string
	Parameters string
	Source     string
}

// Segment describes one segment (PS3.3 C.8.20.4, Segment Description Macro).
// Number is the number the frames refer to.
type Segment struct {
	Number      int
	Label       string
	Description string
	// Algorithm is the type of the algorithm; empty is MANUAL on writing.
	// AlgorithmName is required for any but MANUAL.
	Algorithm     AlgorithmType
	AlgorithmName string
	AlgorithmID   *Algorithm

	// Category and PropertyType are the Segmented Property Category (CID
	// 7150) and Type (CID 7151 or one of its subgroups), Type 1. A code of
	// another scheme is accepted: the groups are extensible.
	Category, PropertyType  codes.Code
	Modifiers               []codes.Code // Segmented Property Type Modifier (CID 244)
	AnatomicRegion          *codes.Code  // CID 4031
	AnatomicModifiers       []codes.Code // CID 2
	TrackingID, TrackingUID string
	// CIELab is the Recommended Display CIELab Value, three unsigned 16-bit
	// numbers (PS3.3 C.10.7.1.1).
	CIELab *[3]uint16
}

// SourceFrame is a frame of a source image: its SOP Instance UID and the
// frame in it, counted from 1. Frame is 0 for a source that is a single image
// and does not give one.
type SourceFrame struct {
	SOPInstanceUID string
	Frame          int
}

// Mapping says how a frame of a segmentation was matched to its source.
type Mapping int

// The ways a frame is matched to a source.
const (
	// MappedNone: no source is known, by reference or by geometry.
	MappedNone Mapping = iota
	// MappedByReference: the Derivation Image Sequence names the source.
	MappedByReference
	// MappedByGeometry: the frame's plane lies on exactly one source frame.
	MappedByGeometry
	// MappedByBoth: the reference and the geometry name the same source.
	MappedByBoth
	// MappedConflict: the reference and the geometry name different sources,
	// or the geometry fits more than one. Both are listed in the FrameInfo.
	MappedConflict
)

// String is a short name for the mapping.
func (m Mapping) String() string {
	switch m {
	case MappedNone:
		return "none"
	case MappedByReference:
		return "reference"
	case MappedByGeometry:
		return "geometry"
	case MappedByBoth:
		return "both"
	case MappedConflict:
		return "conflict"
	}
	return fmt.Sprintf("Mapping(%d)", int(m))
}

// FrameInfo is what a frame of a segmentation says about itself. It is read
// from the functional groups without decoding any pixel.
type FrameInfo struct {
	// Number is the frame, counted from 1.
	Number int
	// Segment is the number of the segment the frame is of
	// (Referenced Segment Number); 0 for a label map, whose frames hold all
	// the segments, and for a frame that does not say.
	Segment int
	// Sources are the source frames the Derivation Image Sequence names.
	Sources []SourceFrame
	// GeometrySources are the source frames whose plane the frame lies on,
	// filled by MapToSources.
	GeometrySources []SourceFrame
	// Position, Orientation and PixelSpacing are Image Position (Patient),
	// Image Orientation (Patient) and Pixel Spacing of the frame, nil when it
	// has none of its own and the shared groups have none.
	Position     *[3]float64
	Orientation  *[6]float64
	PixelSpacing *[2]float64
	// Tile is the position of a TILED_FULL frame in the Total Pixel Matrix, as
	// the column and row of its first pixel counted from 1; nil otherwise.
	Tile *[2]int
	// DimensionIndex is Dimension Index Values (0020,9157).
	DimensionIndex []int
	// MappedBy is how the frame was matched to a source image.
	MappedBy Mapping
}

// Finding is something the reader found and did not interpret, or
// interpreted by a rule the caller should know of. It is data, not an error:
// R1, an archive takes whatever it receives.
type Finding struct {
	// Frame is the frame the finding is about, counted from 1; 0 when it
	// is about the object.
	Frame   int
	Message string
}

func (f Finding) String() string {
	if f.Frame > 0 {
		return fmt.Sprintf("frame %d: %s", f.Frame, f.Message)
	}
	return f.Message
}

// Segmentation is a segmentation as read: its metadata, and no pixels.
type Segmentation struct {
	SOPClassUID string
	Type        Type
	Fractional  FractionalType // for Fractional only
	// MaxFractional is Maximum Fractional Value, for Fractional only.
	MaxFractional int
	Rows, Columns int
	BitsAllocated int
	// Organization is Dimension Organization Type: "3D", "3D_TEMPORAL",
	// "TILED_FULL", "TILED_SPARSE" or empty.
	Organization string
	// SegmentsOverlap is Segments Overlap (0062,0013): "YES", "NO",
	// "UNDEFINED", or empty when absent.
	SegmentsOverlap     string
	Segments            []Segment
	FrameOfReferenceUID string
	// ReferencedSeries are the instances the object refers to, in its Referenced
	// Series Sequence (PS3.3 C.12.2).
	ReferencedSeries []derive.InstanceRef
	Frames           []FrameInfo
	Findings         []Finding
}

// Segment returns the segment with a number.
func (s *Segmentation) Segment(number int) (*Segment, bool) {
	for i := range s.Segments {
		if s.Segments[i].Number == number {
			return &s.Segments[i], true
		}
	}
	return nil, false
}

// maxFindings bounds the findings kept, so that an object with a million frames
// that all lack a segment does not make a million of them.
const maxFindings = 1000

func (s *Segmentation) find(frame int, format string, args ...any) {
	switch {
	case len(s.Findings) < maxFindings:
		s.Findings = append(s.Findings, Finding{Frame: frame, Message: fmt.Sprintf(format, args...)})
	case len(s.Findings) == maxFindings:
		s.Findings = append(s.Findings, Finding{Message: fmt.Sprintf("more than %d findings; the rest are not kept", maxFindings)})
	}
}

// MappingErrorKind is why the writer refused a mapping.
type MappingErrorKind int

// The kinds of refusal.
const (
	// MapNoPlanes: no plane has anything to write.
	MapNoPlanes MappingErrorKind = iota + 1
	// MapPlaneSize: a plane is not Rows by Columns of its source.
	MapPlaneSize
	// MapDuplicate: two planes for one source frame and segment.
	MapDuplicate
	// MapUnknownSource: a plane names a source that was not given.
	MapUnknownSource
	// MapMixedSources: sources of different studies or frames of reference,
	// or of different sizes.
	MapMixedSources
	// MapMissingGeometry: a source without the geometry the frame needs.
	MapMissingGeometry
	// MapBadValue: a mask value or a number the type cannot hold.
	MapBadValue
	// MapBadSegment: a segment that is missing, repeated or incomplete.
	MapBadSegment
	// MapUnsupported: a request this writer does not take.
	MapUnsupported
)

// MappingError is a refusal of the writer. Plane is the index of the plane
// the refusal is about in the order given, or -1.
type MappingError struct {
	Kind   MappingErrorKind
	Plane  int
	Detail string
	cause  error
}

// Unwrap is the error under the refusal, a *derive.ConflictError for sources
// that disagree about the patient, the study or the frame of reference.
func (e *MappingError) Unwrap() error { return e.cause }

func (e *MappingError) Error() string {
	if e.Plane >= 0 {
		return fmt.Sprintf("seg: plane %d: %s", e.Plane, e.Detail)
	}
	return "seg: " + e.Detail
}

func refuse(kind MappingErrorKind, plane int, format string, args ...any) *MappingError {
	return &MappingError{Kind: kind, Plane: plane, Detail: fmt.Sprintf(format, args...)}
}
