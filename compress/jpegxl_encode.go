package compress

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/compress/jpegxl"
)

// EncodeJPEGXLLossless encodes one frame as a lossless JPEG XL codestream,
// which is what goes in an encapsulated pixel data fragment under transfer
// syntax 1.2.840.10008.1.2.4.110 (PS3.5 8.2.15). The codec is
// jpegxl.EncodeLossless: Modular mode, a bare codestream, no container.
//
// samples holds the components interleaved by pixel, width*height pixels in
// raster order, each sample one byte when bitsAllocated is 8 and two, little
// endian, when it is 16: the layout native pixel data has. components is 1,
// or 3 for red, green and blue, which the codestream codes with its own
// reversible color transform and a decoder returns as red, green and blue.
// depth, 1 to 16, is the bits per sample the codestream declares.
//
// A JPEG XL sample is unsigned. With signed set, each sample is read as two's
// complement at bitsAllocated, must fit in depth bits as a signed value, and
// is coded as its low depth bits: the bit pattern JPEGXLDecompressor's
// DecompressFrame, told Pixel Representation 1 and Bits Stored depth, turns
// back into the signed sample. Without it, a sample of depth bits or more is
// an error, as it would be for any lossless coder.
func EncodeJPEGXLLossless(samples []byte, width, height, components, bitsAllocated, depth int,
	signed bool) ([]byte, error) {
	return EncodeJPEGXLLosslessContext(context.Background(), samples, width, height, components, bitsAllocated, depth, signed)
}

// EncodeJPEGXLLosslessContext is EncodeJPEGXLLossless under ctx, which can stop it: once ctx is
// done it returns ctx's error and no codestream. It looks before each
// group of 256 by 256 samples (jpegxl.EncodeLosslessContext).
func EncodeJPEGXLLosslessContext(ctx context.Context, samples []byte, width, height, components, bitsAllocated, depth int,
	signed bool) ([]byte, error) {
	coded, err := jpegXLSamples(samples, width, height, components, bitsAllocated, depth, signed)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := jpegxl.EncodeLosslessContext(ctx, &out, width, height, components, depth, coded); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// EncodeJPEGXL encodes one frame as a JPEG XL codestream for transfer
// syntax 1.2.840.10008.1.2.4.112 (PS3.5 8.2.15), which may be lossy. The
// codec is jpegxl.EncodeLossy at distance (jpegxl.LossyOptions): Modular
// mode, a gray sample coded to within half a quantization step of its value
// and a red, green or blue one to within two steps (the color transform adds
// up its channels' errors), and losslessly when the step is 1, as it is at
// a distance below 0.5. The other arguments are EncodeJPEGXLLossless's.
//
// A signed image is coded only losslessly: an error on its two's
// complement bits would wrap the top of the range to the bottom, so a
// distance that loses is refused for it.
func EncodeJPEGXL(samples []byte, width, height, components, bitsAllocated, depth int,
	signed bool, distance float64) ([]byte, error) {
	return EncodeJPEGXLContext(context.Background(), samples, width, height, components, bitsAllocated, depth,
		signed, distance)
}

// EncodeJPEGXLContext is EncodeJPEGXL under ctx, as
// EncodeJPEGXLLosslessContext is EncodeJPEGXLLossless.
func EncodeJPEGXLContext(ctx context.Context, samples []byte, width, height, components, bitsAllocated, depth int,
	signed bool, distance float64) ([]byte, error) {
	if math.IsNaN(distance) || distance < 0 || distance > jpegxl.MaxDistance {
		return nil, fmt.Errorf("jpegxl: distance %v is outside 0 to %d", distance, jpegxl.MaxDistance)
	}
	opts := jpegxl.LossyOptions{Distance: distance}
	if signed && depth >= 1 && opts.Step(depth) > 1 {
		return nil, fmt.Errorf("jpegxl: a signed image is coded only losslessly: an error on its " +
			"two's complement bits wraps the top of the range to the bottom")
	}
	coded, err := jpegXLSamples(samples, width, height, components, bitsAllocated, depth, signed)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := jpegxl.EncodeLossyContext(ctx, &out, width, height, components, depth, coded, opts); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// jpegXLSamples checks a frame's samples and returns them as the
// codestream codes them: unsigned, a signed sample as its low depth bits.
func jpegXLSamples(samples []byte, width, height, components, bitsAllocated, depth int,
	signed bool) ([]uint16, error) {
	if bitsAllocated != 8 && bitsAllocated != 16 {
		return nil, fmt.Errorf("jpegxl: Bits Allocated is %d; samples of 8 and 16 bits are encoded", bitsAllocated)
	}
	if depth < 1 || depth > bitsAllocated {
		return nil, fmt.Errorf("jpegxl: a depth of %d bits in samples of %d", depth, bitsAllocated)
	}
	if width < 1 || height < 1 || (components != 1 && components != 3) {
		return nil, fmt.Errorf("jpegxl: an image of %dx%d with %d components; 1 and 3 are encoded",
			width, height, components)
	}
	bytesPer := bitsAllocated / 8
	n := int64(width) * int64(height) * int64(components)
	if want := n * int64(bytesPer); int64(len(samples)) != want {
		return nil, fmt.Errorf("jpegxl: %d bytes of samples, want %d for %dx%d with %d component(s) at %d bits",
			len(samples), want, width, height, components, bitsAllocated)
	}
	lo, hi := int32(0), int32(1)<<uint(depth)-1
	if signed {
		lo, hi = -(int32(1) << uint(depth-1)), int32(1)<<uint(depth-1)-1
	}
	mask := int32(1)<<uint(depth) - 1
	coded := make([]uint16, n)
	for i := range coded {
		var v int32
		switch {
		case bytesPer == 1 && signed:
			v = int32(int8(samples[i]))
		case bytesPer == 1:
			v = int32(samples[i])
		case signed:
			v = int32(int16(binary.LittleEndian.Uint16(samples[2*i:])))
		default:
			v = int32(binary.LittleEndian.Uint16(samples[2*i:]))
		}
		if v < lo || v > hi {
			return nil, fmt.Errorf("jpegxl: sample %d is %d, outside the %d bits coded", i, v, depth)
		}
		coded[i] = uint16(v & mask)
	}
	return coded, nil
}
