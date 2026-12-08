package compress

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress/jpeg2000"
	"github.com/amrshadid/go-dicom/compress/jpegxl"
)

// FrameDescription is what a compressed frame says of itself, read from its
// headers without decoding it: the image in it, the transfer syntax it is
// in, and the Photometric Interpretation PS3.5 8.2 has a data set holding it
// give. It is what a data set needs to describe a frame that came with no
// description, as a STOW-RS request may send one (PS3.18 10.5.2).
type FrameDescription struct {
	FrameHeader
	// TransferSyntax is the syntax whose rules the stream keeps: for a JPEG,
	// the process its frame header names (Baseline, Extended, or Lossless
	// with first-order prediction or another predictor); for JPEG-LS,
	// lossless unless its scan allows an error (NEAR); for JPEG 2000 and
	// HTJ2K, Part 1 or Part 2 and lossless unless a wavelet is the
	// irreversible one; for JPEG XL, lossless when it decodes here and every
	// frame is coded losslessly, JPEG Recompression when the container holds JPEG reconstruction data,
	// and JPEG XL otherwise.
	TransferSyntax string
	// Photometric is MONOCHROME2 for one component (PS3.18 10.5.2: zero is
	// black when nothing else is said). For three, a lossy JPEG is RGB when
	// its Adobe segment says no transform was applied or its components are
	// named R, G and B, and YBR_FULL_422 or YBR_FULL by its chroma sampling
	// otherwise (PS3.5 8.2.1); a JPEG 2000 or HTJ2K codestream with the
	// multiple component transformation is YBR_RCT when reversible and
	// YBR_ICT when not (8.2.4); every other is RGB.
	Photometric string
	// Signed reports two's complement samples, which only a JPEG 2000
	// codestream says (SIZ Ssiz); every other is read as unsigned.
	Signed bool
}

// DescribeFrame reads a JPEG, JPEG-LS, JPEG 2000, HTJ2K or JPEG XL frame's
// headers and says what a data set holding it gives. A JPEG 2000 frame may
// be a JP2 file; its codestream is what a data set holds (see
// jpeg2000.BareCodestream). A stream of another kind, a JPEG of a process
// no transfer syntax that is not retired carries (progressive, arithmetic,
// hierarchical), or a header that does not give the image's size is
// refused with the reason.
func DescribeFrame(data []byte) (FrameDescription, error) {
	switch {
	case len(data) >= 2 && data[0] == 0xFF && data[1] == markerSOI:
		return describeJPEG(data)
	case jpegxl.IsJPEGXL(data):
		return describeJPEGXL(data)
	}
	if codestream, err := jpeg2000.BareCodestream(data); err == nil && len(codestream) >= 2 &&
		codestream[0] == 0xFF && codestream[1] == 0x4F {
		return describeJPEG2000(codestream)
	}
	return FrameDescription{}, errors.New("not a JPEG, JPEG-LS, JPEG 2000 or JPEG XL stream")
}

// describeJPEG reads a T.81 or T.87 stream's frame header, the scan header
// after it, and the Adobe segment that says whether three components are
// RGB.
func describeJPEG(data []byte) (FrameDescription, error) {
	header, marker, err := jpegFrameHeader(data)
	if err != nil {
		return FrameDescription{}, err
	}
	var scan []byte
	adobeTransform := -1
	var ids, sampling []byte
	err = walkJPEG(data, func(at byte, body []byte) bool {
		switch {
		case at == 0xEE && len(body) >= 12 && string(body[:5]) == "Adobe":
			adobeTransform = int(body[11])
		case at == marker:
			for c := 0; 6+3*c+1 < len(body) && c < int(body[5]); c++ {
				ids = append(ids, body[6+3*c])
				sampling = append(sampling, body[6+3*c+1])
			}
		case at == markerSOS:
			scan = body
			return true
		}
		return false
	})
	if err != nil {
		return FrameDescription{}, err
	}
	if scan == nil {
		return FrameDescription{}, errors.New("the stream has no scan")
	}
	if header.Rows == 0 {
		return FrameDescription{}, errors.New("the frame header leaves the number of lines to a DNL segment, which is not read here")
	}
	// The scan header: Ns, a selector and table pair a component, then Ss,
	// which is the predictor of a lossless JPEG (T.81 H.1.2.1) and NEAR of
	// JPEG-LS (T.87 C.2.3).
	if len(scan) < 1 || 1+2*int(scan[0]) >= len(scan) {
		return FrameDescription{}, errors.New("the scan header is short")
	}
	ss := scan[1+2*int(scan[0])]

	d := FrameDescription{FrameHeader: header, Photometric: "RGB"}
	lossy := false
	switch marker {
	case 0xC0:
		d.TransferSyntax, lossy = JPEGBaseline, true
	case 0xC1:
		d.TransferSyntax, lossy = JPEGExtended, true
	case 0xC3:
		d.TransferSyntax = JPEGLosslessNonHierarch
		if ss == 1 {
			d.TransferSyntax = JPEGLossless
		}
	case markerSOF55:
		d.TransferSyntax = JPEGLSLossless
		if ss != 0 {
			d.TransferSyntax = JPEGLSNearLossless
		}
	default:
		kind := map[byte]string{0xC2: "progressive", 0xC5: "hierarchical", 0xC6: "hierarchical progressive",
			0xC7: "hierarchical lossless"}[marker]
		if kind == "" {
			kind = "arithmetic coded"
		}
		return FrameDescription{}, fmt.Errorf("a %s JPEG (SOF%d), which no transfer syntax that is not retired carries", kind, marker-0xC0)
	}
	switch {
	case header.Components == 1:
		d.Photometric = "MONOCHROME2"
	case header.Components == 3 && lossy:
		d.Photometric = jpegColor(adobeTransform, ids, sampling)
	}
	return d, nil
}

// jpegColor names three components of a lossy JPEG as PS3.5 8.2.1 has JPEG
// Baseline describe them: RGB when the Adobe segment says no transform was
// applied, or the components are named R, G and B; otherwise YCbCr, which
// is YBR_FULL_422 when the chroma is subsampled and YBR_FULL when it is not.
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

// describeJPEG2000 reads a bare codestream's main header.
func describeJPEG2000(data []byte) (FrameDescription, error) {
	header, err := NewJPEG2000Decompressor().FrameHeader(data)
	if err != nil {
		return FrameDescription{}, err
	}
	codestream, err := jpeg2000.ParseCodestream(data)
	if err != nil {
		return FrameDescription{}, err
	}
	irreversible := codestream.Irreversible()
	d := FrameDescription{FrameHeader: header, Photometric: "RGB"}
	switch {
	case codestream.HighThroughput() && irreversible:
		d.TransferSyntax = HTJ2K
	case codestream.HighThroughput():
		d.TransferSyntax = HTJ2KLossless
	case codestream.Part2() && irreversible:
		d.TransferSyntax = JPEG2000Part2MC
	case codestream.Part2():
		d.TransferSyntax = JPEG2000Part2MCLossless
	case irreversible:
		d.TransferSyntax = JPEG2000Lossy
	default:
		d.TransferSyntax = JPEG2000Lossless
	}
	switch {
	case header.Components == 1:
		d.Photometric = "MONOCHROME2"
	case header.Components == 3 && codestream.Coding.MCT && irreversible:
		d.Photometric = "YBR_ICT"
	case header.Components == 3 && codestream.Coding.MCT:
		d.Photometric = "YBR_RCT"
	}
	for _, c := range codestream.ImageComponents() {
		d.Signed = d.Signed || c.Signed
	}
	return d, nil
}

// describeJPEGXL reads a JPEG XL codestream's or container's image header.
func describeJPEGXL(data []byte) (FrameDescription, error) {
	header, err := NewJPEGXLDecompressor().FrameHeader(data)
	if err != nil {
		return FrameDescription{}, err
	}
	d := FrameDescription{FrameHeader: header, Photometric: "RGB", TransferSyntax: JPEGXL}
	if header.Components == 1 {
		d.Photometric = "MONOCHROME2"
	}
	// Only the frames say whether they were coded losslessly, so the image
	// is decoded; one that cannot be is not claimed lossless.
	if img, err := jpegxl.Decode(data); err == nil && img.Lossless {
		d.TransferSyntax = JPEGXLLossless
	}
	// JPEG reconstruction data (ISO/IEC 18181-2 9.1) is what makes the
	// codestream a recompressed JPEG.
	if boxes, err := jpegxl.Boxes(data); err == nil {
		for _, box := range boxes {
			if box.Type == "jbrd" {
				d.TransferSyntax = JPEGXLJPEGRecompression
			}
		}
	}
	return d, nil
}
