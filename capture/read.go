package capture

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// ErrNotSecondaryCapture is returned by Read for a data set whose SOP class
// is not a Secondary Capture class.
var ErrNotSecondaryCapture = errors.New("capture: not a Secondary Capture image")

// Info is what a Secondary Capture data set says about itself, beyond its
// pixels, which the pixel decoders of the library read for every one of these
// IODs.
type Info struct {
	// SOPClassUID is the SOP class and IOD its name.
	SOPClassUID string
	IOD         string
	// Frames is Number of Frames, 1 when the data set has none.
	Frames int
	// Rows, Columns, SamplesPerPixel and BitsAllocated are those of the Image
	// Pixel module, 0 for one that is absent.
	Rows, Columns, SamplesPerPixel, BitsAllocated int
	Photometric                                   string
	// ConversionType is Conversion Type (0008,0064).
	ConversionType string
	// BurnedInAnnotation is (0028,0301): YES, NO or empty when the data set
	// does not say.
	BurnedInAnnotation string
	// FrameIncrementPointer are the attributes Frame Increment Pointer
	// (0028,0009) names, which hold a value for each frame.
	FrameIncrementPointer []tag.Tag
	// Vector is the values of the first of those that is a vector of one
	// number a frame: Frame Time Vector (0018,1065) or Page Number Vector
	// (0018,2001). Nil when the pointer names neither.
	Vector []float64
	// FrameTime is Frame Time (0018,1063) in milliseconds, 0 when absent.
	FrameTime float64
	// Issues are what is wrong with the data set for its IOD, found while
	// reading: Read is lenient and reports.
	Issues []string
}

// Read reports what ds says about the Secondary Capture it is. It is lenient:
// a data set that breaks its IOD (no Frame Increment Pointer in a multi-frame
// object, a vector of the wrong length) is read as far as it can be and the
// problem is in Info.Issues. It returns ErrNotSecondaryCapture, wrapped, for
// any other SOP class.
func Read(ds *dataset.Dataset) (*Info, error) {
	class := ds.TextOrEmpty(tag.New(0x0008, 0x0016))
	name, ok := IODName(class)
	if !ok {
		return nil, fmt.Errorf("%w: SOP class %q", ErrNotSecondaryCapture, class)
	}
	info := &Info{SOPClassUID: class, IOD: name, Frames: 1}
	issue := func(f string, a ...any) { info.Issues = append(info.Issues, fmt.Sprintf(f, a...)) }
	num := func(t tag.Tag) int {
		if v := ds.Ints(t); len(v) > 0 {
			return v[0]
		}
		return 0
	}
	if ds.Contains(tag.New(0x0028, 0x0008)) {
		n := num(tag.New(0x0028, 0x0008))
		if n < 1 {
			issue("(0028,0008) Number of Frames is not a number from 1")
		} else {
			info.Frames = n
		}
	}
	info.Rows, info.Columns = num(tag.New(0x0028, 0x0010)), num(tag.New(0x0028, 0x0011))
	info.SamplesPerPixel, info.BitsAllocated = num(tag.New(0x0028, 0x0002)), num(tag.New(0x0028, 0x0100))
	info.Photometric = ds.TextOrEmpty(tag.New(0x0028, 0x0004))
	info.ConversionType = ds.TextOrEmpty(tag.New(0x0008, 0x0064))
	info.BurnedInAnnotation = ds.TextOrEmpty(tag.New(0x0028, 0x0301))
	if v := ds.Floats(tag.New(0x0018, 0x1063)); len(v) > 0 {
		info.FrameTime = v[0]
	}

	multi := class != SecondaryCaptureImage
	if elem, ok := ds.Get(tag.New(0x0028, 0x0009)); ok {
		raw, _ := elem.Bytes()
		for i := 0; i+4 <= len(raw); i += 4 {
			info.FrameIncrementPointer = append(info.FrameIncrementPointer,
				tag.New(binary.LittleEndian.Uint16(raw[i:]), binary.LittleEndian.Uint16(raw[i+2:])))
		}
		if len(raw)%4 != 0 {
			issue("(0028,0009) Frame Increment Pointer is %d bytes, not a whole number of tags", len(raw))
		}
	}
	if info.Frames > 1 && len(info.FrameIncrementPointer) == 0 {
		issue("(0028,0009) Frame Increment Pointer is absent from an object of %d frames (PS3.3 C.7.6.6)", info.Frames)
	}
	if multi && info.BurnedInAnnotation == "" {
		issue("(0028,0301) Burned In Annotation is absent from a multi-frame Secondary Capture (PS3.3 C.8.6.3)")
	}
	for _, p := range info.FrameIncrementPointer {
		if p != tag.New(0x0018, 0x1065) && p != tag.New(0x0018, 0x2001) {
			continue
		}
		v := ds.Floats(p)
		if v == nil {
			issue("(%04X,%04X) is the Frame Increment Pointer and has no readable values", p.Group(), p.Element())
			continue
		}
		if len(v) != info.Frames {
			issue("(%04X,%04X) holds %d value(s) for %d frame(s)", p.Group(), p.Element(), len(v), info.Frames)
		}
		if info.Vector == nil {
			info.Vector = v
		}
	}
	return info, nil
}
