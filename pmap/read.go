package pmap

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// ErrNotParametricMap is returned by Read for a data set of another SOP class.
var ErrNotParametricMap = errors.New("pmap: not a Parametric Map (SOP Class 1.2.840.10008.5.1.4.1.1.30)")

// Frame is one frame of a map as the file describes it.
type Frame struct {
	// Index is the frame's place in the pixel data, counted from 0.
	Index int
	// Geometry is where the frame lies, from its functional groups; nil when
	// it has none (a frame of a slide-coordinate map, or a malformed one: the
	// Map's Issues say).
	Geometry *volume.Plane
	// Mappings are the Real World Value Mapping items that apply to the frame:
	// its own functional group's, else the shared one's. Mappings[0] is the
	// one Real World applies.
	Mappings []RWVM
	// Sources are the images the frame was derived from, with the frames of
	// them it names.
	Sources []derive.InstanceRef
	// FrameType is the Frame Type of the Parametric Map Frame Type group.
	FrameType []string
}

// Map is a Parametric Map read.
type Map struct {
	SOPClassUID string
	// ContentLabel, ContentDescription and ContentCreatorName are the
	// Parametric Map Image Module's.
	ContentLabel, ContentDescription, ContentCreatorName string
	Rows, Columns                                        int
	// Sample is what a pixel is: "float32", "float64", "uint16" or "int16"
	// (the integer maps of 16 bits; other integer widths are read as "uint8"
	// and the like and refused by Stored).
	Sample string
	Frames []Frame
	// Issues are what a lenient reading found wrong and went on from.
	Issues []string

	ds *dataset.Dataset
}

// Read reads the typed model of a Parametric Map: its frames with their
// geometry, mappings and sources, and the kind of pixel data. It is lenient: a
// frame with no geometry or mapping is read and the problem is in Issues. It
// returns an error wrapping ErrNotParametricMap for another SOP class and an
// error for a map with no pixel data of any kind.
func Read(ds *dataset.Dataset) (*Map, error) {
	if ds == nil {
		return nil, errors.New("pmap: no data set")
	}
	if got := ds.TextOrEmpty(tagSOPClass); got != ParametricMapStorage {
		return nil, fmt.Errorf("%w: SOP Class UID is %q", ErrNotParametricMap, got)
	}
	m := &Map{
		SOPClassUID:        ParametricMapStorage,
		ContentLabel:       ds.TextOrEmpty(tagContentLabel),
		ContentDescription: ds.TextOrEmpty(tagContentDescription),
		ContentCreatorName: ds.TextOrEmpty(tagContentCreator),
		ds:                 ds,
	}
	issue := func(format string, args ...any) { m.Issues = append(m.Issues, fmt.Sprintf(format, args...)) }
	rows, _ := ds.Uint(tagRows)
	columns, _ := ds.Uint(tagColumns)
	m.Rows, m.Columns = int(rows), int(columns)
	switch ds.FloatPixelBits() {
	case 32:
		m.Sample = "float32"
	case 64:
		m.Sample = "float64"
	default:
		if !ds.Contains(tagPixelData) {
			return nil, errors.New("pmap: no pixel data: none of Pixel Data, Float Pixel Data and Double Float Pixel Data is present")
		}
		bits, _ := ds.Uint(tagBitsAllocated)
		signed, _ := ds.Uint(tagPixelRepresent)
		m.Sample = fmt.Sprintf("uint%d", bits)
		if signed == 1 {
			m.Sample = fmt.Sprintf("int%d", bits)
		}
	}
	frames := 1
	if n, ok := ds.Uint(tagNumberOfFrames); ok && n > 0 {
		frames = int(n)
	}
	perFrame := ds.Items(tagPerFrameGroups)
	shared := ds.FirstItem(tagSharedGroups)
	if len(perFrame) != 0 && len(perFrame) != frames {
		issue("Number of Frames is %d and the Per-Frame Functional Groups Sequence has %d items; %d frames are read",
			frames, len(perFrame), len(perFrame))
		// PS3.3 C.7.6.16 has an item for every frame; a header's count
		// alone allocates nothing.
		frames = len(perFrame)
	} else if len(perFrame) == 0 && frames > 1 {
		issue("Number of Frames is %d and there is no Per-Frame Functional Groups Sequence; the first frame is read", frames)
		frames = 1
	}
	for i := 0; i < frames; i++ {
		f := Frame{Index: i}
		var item *dataset.Dataset
		if i < len(perFrame) {
			item = perFrame[i]
		}
		if g, err := volume.PlaneOf(ds, i); err == nil {
			f.Geometry = &g
		} else {
			issue("frame %d has no geometry: %v", i+1, err)
		}
		if mappings, err := ds.RealWorldValueMappings(i); err == nil {
			f.Mappings = mappings
		} else {
			issue("frame %d: %v", i+1, err)
		}
		if d := dataset.FrameGroup(item, shared, tagDerivation); d != nil {
			for _, src := range d.Items(tag.New(0x0008, 0x2112)) {
				ref := derive.InstanceRef{
					SOPClassUID:    src.TextOrEmpty(tag.New(0x0008, 0x1150)),
					SOPInstanceUID: src.TextOrEmpty(tag.New(0x0008, 0x1155)),
				}
				ref.Frames = src.Ints(tag.New(0x0008, 0x1160))
				f.Sources = append(f.Sources, ref)
			}
		}
		if t := dataset.FrameGroup(item, shared, tagFrameType); t != nil {
			if v, ok := t.Text(tagFrameTypeValue); ok {
				f.FrameType = splitValues(v)
			}
		}
		m.Frames = append(m.Frames, f)
	}
	return m, nil
}

func splitValues(v string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(v); i++ {
		if i == len(v) || v[i] == '\\' {
			out = append(out, v[start:i])
			start = i + 1
		}
	}
	return out
}

// Stored returns the stored values of frame f, counted from 0: Rows*Columns
// numbers, exact for every kind of pixel (a float32 is widened). They come
// from [dataset.Dataset.StoredValues], the one reader of stored values.
func (m *Map) Stored(f int) ([]float64, error) {
	if f < 0 || f >= len(m.Frames) {
		return nil, fmt.Errorf("pmap: frame %d does not exist; the map has %d", f+1, len(m.Frames))
	}
	return m.ds.StoredValues(f)
}

// RealWorld returns the real world values of frame f by its first mapping:
// NaN where a stored value has none (outside First to Last Value Mapped, or a
// NaN already). A frame with no mapping is an error. It is
// [dataset.Dataset.RealWorldValues] with item 0.
func (m *Map) RealWorld(f int) ([]float64, error) {
	if f < 0 || f >= len(m.Frames) {
		return nil, fmt.Errorf("pmap: frame %d does not exist; the map has %d", f+1, len(m.Frames))
	}
	if len(m.Frames[f].Mappings) == 0 {
		return nil, fmt.Errorf("pmap: frame %d has no Real World Value Mapping", f+1)
	}
	return m.ds.RealWorldValues(f, 0)
}
