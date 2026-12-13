package capture

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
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
	if f, ok := uid.GetTransferSyntaxFacts(jpegBaselineTransferSyntax); ok {
		setText(ds, tag.New(0x0028, 0x2114), dataelem.CS, f.LossyMethod)
	}
	ds.SetTransferSyntaxUID(jpegBaselineTransferSyntax)
	return ds, nil
}

// jpegFrame is what a JPEG's frame header and markers say about the image.
type jpegFrame struct {
	width, height, components int
	photometric               string
}

// scanJPEG reads what a JPEG's headers say of the image, as
// compress.DescribeFrame reads them, and refuses one that is not baseline.
func scanJPEG(data []byte) (jpegFrame, error) {
	d, err := compress.DescribeFrame(data)
	switch {
	case err != nil:
		return jpegFrame{}, err
	case d.TransferSyntax != compress.JPEGBaseline:
		return jpegFrame{}, fmt.Errorf("a JPEG of transfer syntax %s; JPEG Baseline holds a baseline JPEG, so save it as one or as a PNG", d.TransferSyntax)
	case d.Components != 1 && d.Components != 3:
		return jpegFrame{}, fmt.Errorf("a JPEG of %d components; a picture is gray or three-component color", d.Components)
	}
	return jpegFrame{width: d.Columns, height: d.Rows, components: d.Components, photometric: d.Photometric}, nil
}
