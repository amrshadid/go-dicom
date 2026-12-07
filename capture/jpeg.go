package capture

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// FromJPEG makes a Secondary Capture of baseline JPEG files, one frame each,
// that go into the object as they are. A JPEG Baseline file is a baseline JPEG
// bitstream in a fragment, so the picture is not decoded and loses nothing
// more; dcmtk's img2dcm does the same. The frames must have the same size,
// components and color, which are read from their frame headers (and an Adobe
// segment, for three components). A JPEG that is not baseline (extended,
// progressive, lossless, arithmetic) is refused with its kind.
//
// The object is in the JPEG Baseline transfer syntax and says it was lossily
// compressed (Lossy Image Compression, PS3.3 C.7.6.1.1.5): the picture was
// before it got here. A gray JPEG is MONOCHROME2; three components are RGB
// when the Adobe segment says no transform was applied or the components are
// named R, G and B, and YBR_FULL_422 or YBR_FULL (by the chroma sampling)
// otherwise (PS3.5 8.2.1). Options are as for FromSamples; one file is a
// Secondary Capture Image and several are the Grayscale Byte or True Color
// multi-frame class.
func FromJPEG(jpegs [][]byte, sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	if len(jpegs) == 0 {
		return nil, errors.New("capture: no JPEG")
	}
	var first jpegFrame
	for i, data := range jpegs {
		frame, err := scanJPEG(data)
		if err != nil {
			if len(jpegs) > 1 {
				return nil, fmt.Errorf("capture: JPEG %d: %w", i+1, err)
			}
			return nil, err
		}
		if i == 0 {
			first = frame
		} else if frame != first {
			return nil, fmt.Errorf("capture: JPEG %d is %dx%d with %d component(s) (%s), the first is %dx%d with %d (%s); the frames of an object are of one size and kind",
				i+1, frame.width, frame.height, frame.components, frame.photometric,
				first.width, first.height, first.components, first.photometric)
		}
	}
	n := len(jpegs)
	s := Samples{Rows: first.height, Columns: first.width, SamplesPerPixel: first.components, BitsAllocated: 8, Photometric: first.photometric}
	class := SecondaryCaptureImage
	if n > 1 || opts.MultiFrame {
		var err error
		if class, err = classFor(s, n, true); err != nil {
			return nil, err
		}
		if class == MultiFrameSingleBitSC {
			return nil, errors.New("capture: a JPEG is not 1-bit")
		}
	}
	ds, err := base(class, sources, opts)
	if err != nil {
		return nil, err
	}
	describeImage(ds, first.width, first.height, first.components, 8, first.photometric)
	if n > 1 || opts.MultiFrame {
		// The multi-frame modules want the Rescale of gray stated in a plain
		// way; the color class carries none.
		s.Frames = make([][]byte, n)
		if err := multiFrame(ds, s, n, class, opts); err != nil {
			return nil, err
		}
	} else if opts.BurnedInAnnotation != "" {
		if err := burnedIn(ds, opts.BurnedInAnnotation); err != nil {
			return nil, err
		}
	}
	encapsulated, err := compress.EncapsulateFrames(jpegs, 1, true)
	if err != nil {
		return nil, err
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, encapsulated))
	// A JPEG picture was lossily compressed before it got here, and once an
	// image has been it says so (PS3.3 C.7.6.1.1.5).
	setText(ds, tag.New(0x0028, 0x2110), dataelem.CS, "01")
	setText(ds, tag.New(0x0028, 0x2114), dataelem.CS, "ISO_10918_1")
	ds.SetTransferSyntaxUID(jpegBaselineTransferSyntax)
	return ds, nil
}

// jpegFrame is what a JPEG's frame header and markers say about the image.
type jpegFrame struct {
	width, height, components int
	photometric               string
}

// scanJPEG reads the markers before the first scan: the frame header, and
// the Adobe segment that says whether three components are RGB.
func scanJPEG(data []byte) (jpegFrame, error) {
	var frame jpegFrame
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return frame, errors.New("not a JPEG: it does not begin with FFD8")
	}
	adobeTransform := -1
	sampling := []byte{}
	ids := []byte{}
	for at := 2; at+4 <= len(data); {
		if data[at] != 0xFF {
			return frame, fmt.Errorf("not a JPEG marker at byte %d", at)
		}
		marker := data[at+1]
		if marker == 0xFF { // fill byte
			at++
			continue
		}
		length := int(binary.BigEndian.Uint16(data[at+2:]))
		if length < 2 || at+2+length > len(data) {
			return frame, fmt.Errorf("a marker segment at byte %d runs past the end", at)
		}
		segment := data[at+4 : at+2+length]
		switch {
		case marker == 0xEE && len(segment) >= 12 && string(segment[:5]) == "Adobe":
			adobeTransform = int(segment[11])
		case marker == 0xC0:
			if len(segment) < 6 || segment[0] != 8 {
				return frame, errors.New("a baseline JPEG has 8-bit samples, and this one does not")
			}
			frame.height = int(binary.BigEndian.Uint16(segment[1:]))
			frame.width = int(binary.BigEndian.Uint16(segment[3:]))
			frame.components = int(segment[5])
			for c := 0; c < frame.components && 6+3*c+2 < len(segment); c++ {
				ids = append(ids, segment[6+3*c])
				sampling = append(sampling, segment[6+3*c+1])
			}
		case marker >= 0xC1 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC:
			kind := map[byte]string{0xC1: "extended sequential", 0xC2: "progressive", 0xC3: "lossless"}[marker]
			if kind == "" {
				kind = "arithmetic or hierarchical"
			}
			return frame, fmt.Errorf("a %s JPEG (SOF%d); JPEG Baseline holds a baseline JPEG, so save it as one or as a PNG", kind, marker-0xC0)
		case marker == 0xDA:
			if frame.components == 0 {
				return frame, errors.New("the JPEG has no frame header before its scan")
			}
			if frame.width == 0 || frame.height == 0 {
				return frame, errors.New("the JPEG gives its height in a DNL marker, which is not read here")
			}
			switch frame.components {
			case 1:
				frame.photometric = "MONOCHROME2"
			case 3:
				frame.photometric = jpegColor(adobeTransform, ids, sampling)
			default:
				return frame, fmt.Errorf("a JPEG of %d components; a picture is gray or three-component color", frame.components)
			}
			return frame, nil
		}
		at += 2 + length
	}
	return frame, errors.New("the JPEG has no scan")
}

// jpegColor names three components as PS3.5 8.2.1 has JPEG Baseline describe
// them: RGB when the Adobe segment says no transform was applied, or the
// components are named R, G and B; otherwise YCbCr, which is YBR_FULL_422
// when the chroma is subsampled and YBR_FULL when it is not.
func jpegColor(adobeTransform int, ids, sampling []byte) string {
	if adobeTransform == 0 || string(ids) == "RGB" {
		return "RGB"
	}
	for _, hv := range sampling {
		if hv != sampling[0] {
			return "YBR_FULL_422"
		}
	}
	return "YBR_FULL"
}
