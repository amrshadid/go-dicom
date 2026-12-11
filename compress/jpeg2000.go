package compress

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress/jpeg2000"
)

// JPEG 2000 (ISO/IEC 15444-1) decoding, for DICOM's 1.2.840.10008.1.2.4.90
// (lossless) and .91 (lossy), and JPEG 2000 Part 2 Multi-component
// (ISO/IEC 15444-2) decoding, for .92 (lossless) and .93 (lossy).
//
// The codec itself is in compress/jpeg2000. What lives here is the part that
// belongs to DICOM rather than to the standard: packing samples at Bits
// Allocated, and reconciling the codestream's idea of signedness with the data
// set's, which are allowed to disagree and sometimes do.
//
// The three High-Throughput JPEG 2000 syntaxes (.201, .202, .203) decode
// through it too: their codestreams are JPEG 2000 ones whose code-blocks are
// coded by the HT block coder, which compress/jpeg2000 decodes and encodes.
//
// Both transfer syntaxes decode through the same path. The difference between
// them is which wavelet the encoder chose, and the codestream says so itself —
// the transfer syntax is not consulted, so a file labeled lossy that holds a
// reversible codestream decodes losslessly, which is what it is.

// errEmptyJPEG2000Frame reports a fragment with nothing in it.
var errEmptyJPEG2000Frame = errors.New("jpeg2000: the frame is empty")

// errSubsampledJPEG2000 reports a frame with a subsampled component.
func errSubsampledJPEG2000(component, dx, dy int) error {
	return &jpeg2000.ErrUnsupported{Feature: fmt.Sprintf(
		"component %d subsampled %dx%d in a DICOM frame (PS3.5 8.2.4 allows no Photometric Interpretation for components of different sizes)",
		component, dx, dy)}
}

// JPEG2000Decompressor decodes JPEG 2000 frames.
//
// It satisfies Decompressor, so it is what GetExternalRegistry returns for
// JPEG_2000. It needs no C library.
type JPEG2000Decompressor struct{}

// NewJPEG2000Decompressor returns a decoder for JPEG 2000.
func NewJPEG2000Decompressor() *JPEG2000Decompressor {
	return &JPEG2000Decompressor{}
}

// CanDecompress reports whether the data looks like a JPEG 2000 frame: either a
// raw codestream, which opens with SOC immediately followed by SIZ, or a JP2
// file, which opens with the signature box.
//
// DICOM asks for the bare codestream (PS3.5 A.4.4), but files carrying the JP2
// wrapper exist and are readable, so both are accepted.
func (d *JPEG2000Decompressor) CanDecompress(data []byte) bool {
	if len(data) >= 4 && data[0] == 0xFF && data[1] == 0x4F &&
		data[2] == 0xFF && data[3] == 0x51 {
		return true
	}
	return len(data) >= 12 &&
		binary.BigEndian.Uint32(data[4:]) == 0x6A502020 && // 'jP  '
		binary.BigEndian.Uint32(data[8:]) == 0x0D0A870A
}

// Decompress decodes one JPEG 2000 frame to raw pixel bytes, laid out the way
// the codestream itself describes: samples at the component's own depth, and
// for several components, interleaved.
//
// A data set's Bits Allocated may be wider than the codestream's depth, and its
// Pixel Representation may disagree with the codestream's; neither is visible
// from here. DecompressFrame takes both and is what the pixel path calls.
func (d *JPEG2000Decompressor) Decompress(data []byte) ([]byte, error) {
	return d.DecompressContext(context.Background(), data)
}

// DecompressContext is Decompress under ctx, which can stop it: once ctx is
// done it returns ctx's error and no samples (ContextDecompressor). The
// decoder looks at it before each packet and code-block and every 64 lines
// of the inverse wavelet transform; see jpeg2000.DecodeContext.
func (d *JPEG2000Decompressor) DecompressContext(ctx context.Context, data []byte) ([]byte, error) {
	img, err := decodeJPEG2000(ctx, data)
	if err != nil {
		return nil, err
	}
	width := 1
	for _, depth := range img.Depths {
		if depth > 8 {
			width = 2
		}
	}
	return packJPEG2000(img, width*8, 0, false), nil
}

// DecompressFrame decodes one frame into the layout a data set describes.
//
// bitsAllocated is the width each sample occupies in the result, which DICOM
// fixes independently of the codestream: a 13-bit image in a data set with Bits
// Allocated 16 is written two bytes to the sample.
//
// pixelRepresentation is where the two standards can contradict each other. A
// codestream states whether its samples are signed, and so does the data set,
// and PS3.5 A.4.4 makes the data set the authority. When the data set says
// signed and the codestream said unsigned, an unsigned sample is read back as
// two's complement of Bits Stored: J2K_pixelrep_mismatch.dcm is a real file
// that does this, and without the conversion its background reads as 6192
// rather than -2000 — a wrong window on a real image, not a rounding error.
func (d *JPEG2000Decompressor) DecompressFrame(data []byte, bitsAllocated, bitsStored,
	pixelRepresentation int) ([]byte, error) {
	return d.DecompressFrameContext(context.Background(), data, bitsAllocated, bitsStored, pixelRepresentation)
}

// DecompressFrameContext is DecompressFrame under ctx, as DecompressContext
// is Decompress (ContextFrameDecompressor).
func (d *JPEG2000Decompressor) DecompressFrameContext(ctx context.Context, data []byte, bitsAllocated, bitsStored,
	pixelRepresentation int) ([]byte, error) {

	img, err := decodeJPEG2000(ctx, data)
	if err != nil {
		return nil, err
	}
	return packJPEG2000Checked(img, bitsAllocated, bitsStored, pixelRepresentation)
}

// DecompressVolume decodes a JPEG 2000 Part 2 codestream that holds several
// frames, as 1.2.840.10008.1.2.4.92 and .93 allow (PS3.5 A.4.4): "the
// frames are treated as components" of one codestream, so that a multiple
// component transformation can run across them. The codestream's image
// components, samplesPerPixel to a frame and in frame order, are written out
// a frame at a time, each in the layout DecompressFrame writes. A codestream
// whose components are not a whole number of frames is refused.
func (d *JPEG2000Decompressor) DecompressVolume(data []byte, samplesPerPixel, bitsAllocated, bitsStored,
	pixelRepresentation int) ([][]byte, error) {
	return d.DecompressVolumeContext(context.Background(), data, samplesPerPixel, bitsAllocated, bitsStored,
		pixelRepresentation)
}

// DecompressVolumeContext is DecompressVolume under ctx, as
// DecompressContext is Decompress.
func (d *JPEG2000Decompressor) DecompressVolumeContext(ctx context.Context, data []byte, samplesPerPixel,
	bitsAllocated, bitsStored, pixelRepresentation int) ([][]byte, error) {

	if samplesPerPixel < 1 {
		return nil, fmt.Errorf("jpeg2000: %d samples per pixel", samplesPerPixel)
	}
	img, err := decodeJPEG2000(ctx, data)
	if err != nil {
		return nil, err
	}
	if len(img.Components)%samplesPerPixel != 0 {
		return nil, fmt.Errorf("jpeg2000: the codestream's %d components are not frames of %d samples",
			len(img.Components), samplesPerPixel)
	}
	frames := make([][]byte, 0, len(img.Components)/samplesPerPixel)
	for at := 0; at < len(img.Components); at += samplesPerPixel {
		frame := *img
		frame.Components = img.Components[at : at+samplesPerPixel]
		frame.Depths = img.Depths[at : at+samplesPerPixel]
		frame.Signed = img.Signed[at : at+samplesPerPixel]
		packed, err := packJPEG2000Checked(&frame, bitsAllocated, bitsStored, pixelRepresentation)
		if err != nil {
			return nil, err
		}
		frames = append(frames, packed)
	}
	return frames, nil
}

// packJPEG2000Checked is packJPEG2000 into a data set's sample layout, after
// refusing a layout the decoded image does not fit.
func packJPEG2000Checked(img *jpeg2000.Image, bitsAllocated, bitsStored, pixelRepresentation int) ([]byte, error) {
	if bitsAllocated != 8 && bitsAllocated != 16 && bitsAllocated != 32 {
		return nil, fmt.Errorf("jpeg2000: Bits Allocated is %d, which is not 8, 16 or 32",
			bitsAllocated)
	}
	// A component deeper than the sample it is written into would keep only
	// its low bits: a picture, and the wrong one.
	for c, depth := range img.Depths {
		if depth > bitsAllocated {
			return nil, fmt.Errorf("jpeg2000: component %d is coded at %d bits, more than the %d bits allocated to a sample",
				c, depth, bitsAllocated)
		}
	}
	if bitsStored <= 0 || bitsStored > bitsAllocated {
		bitsStored = bitsAllocated
	}
	return packJPEG2000(img, bitsAllocated, bitsStored, pixelRepresentation == 1), nil
}

// FrameHeader reads the image's size from the codestream's SIZ (T.800 A.5.1)
// without decoding it: the reference grid less its origin, the number of
// components, and the deepest of them. See FrameHeaderReader.
//
// It is the parse the decode itself starts with. A JPEG 2000 codestream can
// describe a large image in a few hundred bytes honestly, so nothing in the
// codestream alone tells such a frame from a real one; the data set can.
func (d *JPEG2000Decompressor) FrameHeader(data []byte) (FrameHeader, error) {
	if len(data) == 0 {
		return FrameHeader{}, errEmptyJPEG2000Frame
	}
	codestream, err := jpeg2000.ParseCodestream(data)
	if err != nil {
		return FrameHeader{}, err
	}
	header := FrameHeader{
		Columns: int(codestream.Width - codestream.XOffset),
		Rows:    int(codestream.Height - codestream.YOffset),
		// The image's components, which in a Part 2 codestream are the
		// output components of its CBD (T.801 A.2), not the coded ones.
		Components: len(codestream.ImageComponents()),
	}
	for _, c := range codestream.ImageComponents() {
		header.Precision = max(header.Precision, c.Depth)
	}
	return header, nil
}

// decodeJPEG2000 parses and decodes one frame under ctx.
func decodeJPEG2000(ctx context.Context, data []byte) (*jpeg2000.Image, error) {
	if len(data) == 0 {
		return nil, errEmptyJPEG2000Frame
	}
	codestream, err := jpeg2000.ParseCodestream(data)
	if err != nil {
		return nil, err
	}
	// The codec decodes a subsampled component to its own, smaller plane.
	// A DICOM frame cannot be one: PS3.5 8.2.4 allows JPEG 2000 only with
	// the Photometric Interpretations of its table (MONOCHROME1 and 2,
	// PALETTE COLOR, YBR_RCT, YBR_ICT, RGB, YBR_FULL), "No other Standard
	// Photometric Interpretation Values shall be used", and every one of
	// them has each sample of a pixel at every pixel; the data set's
	// attributes "shall contain Values that are consistent with the
	// characteristics of the compressed data stream". So a frame whose
	// components are of different sizes is refused by name here rather
	// than resampled into a picture the file does not describe.
	for i, comp := range codestream.Components {
		if comp.DX != 1 || comp.DY != 1 {
			return nil, errSubsampledJPEG2000(i, comp.DX, comp.DY)
		}
	}
	img, err := jpeg2000.DecodeContext(ctx, codestream)
	return img, stopped(ctx, err)
}

// packJPEG2000 writes the decoded planes out interleaved, at the given width.
//
// datasetSigned says the data set calls these samples signed. Where the
// codestream disagreed, the sample is reinterpreted rather than rescaled: the
// bits stay as they are and their meaning changes, which is what a mismatch
// between the two headers amounts to.
func packJPEG2000(img *jpeg2000.Image, bitsAllocated, bitsStored int, datasetSigned bool) []byte {
	samples := img.Width * img.Height
	components := len(img.Components)
	bytesPer := bitsAllocated / 8
	out := make([]byte, samples*components*bytesPer)

	at := 0
	for pixel := 0; pixel < samples; pixel++ {
		for comp := 0; comp < components; comp++ {
			v := img.Components[comp][pixel]
			if datasetSigned && !img.Signed[comp] && bitsStored > 0 && bitsStored < 32 {
				if v >= 1<<uint(bitsStored-1) {
					v -= 1 << uint(bitsStored)
				}
			}
			switch bytesPer {
			case 1:
				out[at] = byte(v)
			case 2:
				binary.LittleEndian.PutUint16(out[at:], uint16(v))
			default:
				binary.LittleEndian.PutUint32(out[at:], uint32(v))
			}
			at += bytesPer
		}
	}
	return out
}
