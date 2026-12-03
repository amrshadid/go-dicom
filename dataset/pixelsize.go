package dataset

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/pixelsize"
	"github.com/amrshadid/go-dicom/tag"
)

// ErrPixelSizeOverflow is what DecodedPixelSize, DecodedFrameSize and
// GetPixelDataInfo report, through errors.Is, when the image a header
// describes is larger than can be counted: more bytes than an int64 holds,
// or, for GetPixelDataInfo, more than this platform can address.
var ErrPixelSizeOverflow = errors.New("the pixel data described is larger than can be counted")

// ErrNoPixelDescription is what DecodedPixelSize and DecodedFrameSize
// report, through errors.Is, when the header does not describe an image:
// no Rows or Columns, a dimension of zero, or Bits Allocated that does not
// match Float or Double Float Pixel Data.
var ErrNoPixelDescription = errors.New("the data set does not describe its pixel data")

// pixelSizeOverflowError keeps GetPixelDataInfo's message and is
// ErrPixelSizeOverflow to errors.Is.
type pixelSizeOverflowError struct{ text string }

func (e pixelSizeOverflowError) Error() string        { return e.text }
func (e pixelSizeOverflowError) Is(target error) bool { return target == ErrPixelSizeOverflow }

// DecodedPixelSize is how many bytes the pixel data of ds takes decoded, all
// frames: what DecompressInPlace leaves in Pixel Data and what the pixel
// accessors read, worked out from the header alone. ds needs Rows,
// Columns, Bits Allocated and, when not 1, Samples per Pixel and Number of
// Frames; Pixel Data itself need not be there, so a header read without
// its bulk data can be sized before anything is decoded.
//
//   - A 1-bit image is packed whole, frame after frame with no padding
//     between them (PS3.5 8.1.1): Rows x Columns x Samples x Frames bits,
//     rounded up to a byte. This is less than DecodedFrameSize times the
//     frames when a frame is not a whole number of bytes.
//   - YBR_FULL_422 and YBR_PARTIAL_422 count three samples for every pixel,
//     because the decoders here give every pixel its chroma, as DecodeFrame
//     and DecompressInPlace do. Native 8-bit YBR_FULL_422 Pixel Data stores
//     two thirds of that; this is the size after decoding, not the size of
//     what the file holds.
//   - Float Pixel Data (7FE0,0008) is 32 bits a sample and Double Float
//     Pixel Data (7FE0,0009) 64, as PS3.3 C.7.6.24 requires; a Bits
//     Allocated in ds that says otherwise is refused.
//
// The value is not padded to an even length. A header describing more than
// an int64 counts returns an error wrapping ErrPixelSizeOverflow, and one
// describing no image an error wrapping ErrNoPixelDescription.
func DecodedPixelSize(ds *Dataset) (int64, error) {
	frameBits, frames, err := decodedFrameBits(ds)
	if err != nil {
		return 0, err
	}
	total, ok := pixelsize.Mul(frameBits, frames)
	if !ok {
		return 0, fmt.Errorf("decoded pixel size: %d frames of %d bits: %w", frames, frameBits, ErrPixelSizeOverflow)
	}
	return pixelsize.Bytes(total), nil
}

// DecodedFrameSize is how many bytes one frame of ds takes decoded: what
// DecodeFrame returns, and what one frame of DecompressInPlace's result
// takes, under the rules of DecodedPixelSize. A frame of a 1-bit image is
// packed by itself from bit 0 and rounded up to a byte, as DecodeFrame and
// filereader's FrameReader give it.
func DecodedFrameSize(ds *Dataset) (int64, error) {
	frameBits, _, err := decodedFrameBits(ds)
	if err != nil {
		return 0, err
	}
	return pixelsize.Bytes(frameBits), nil
}

// decodedFrameBits reads the header and returns the bits of one decoded
// frame and the number of frames.
func decodedFrameBits(ds *Dataset) (int64, int64, error) {
	if ds == nil {
		return 0, 0, fmt.Errorf("decoded pixel size: no data set: %w", ErrNoPixelDescription)
	}
	if _, ok := ds.Get(tag.New(0x0028, 0x0010)); !ok {
		return 0, 0, fmt.Errorf("decoded pixel size: no Rows (0028,0010): %w", ErrNoPixelDescription)
	}
	if _, ok := ds.Get(tag.New(0x0028, 0x0011)); !ok {
		return 0, 0, fmt.Errorf("decoded pixel size: no Columns (0028,0011): %w", ErrNoPixelDescription)
	}
	_, hasBitsAllocated := ds.Get(tag.New(0x0028, 0x0100))

	info, err := ds.GetPixelDataInfo()
	if err != nil {
		if errors.Is(err, ErrPixelSizeOverflow) {
			return 0, 0, fmt.Errorf("decoded pixel size: %w", err)
		}
		return 0, 0, fmt.Errorf("decoded pixel size: %v: %w", err, ErrNoPixelDescription)
	}

	bitsAllocated, isFloat := info.BitsAllocated, false
	for _, float := range []struct {
		t    tag.Tag
		bits int
		name string
	}{
		{tag.New(0x7FE0, 0x0008), 32, "Float Pixel Data"},
		{tag.New(0x7FE0, 0x0009), 64, "Double Float Pixel Data"},
	} {
		if _, ok := ds.Get(float.t); !ok {
			continue
		}
		if hasBitsAllocated && info.BitsAllocated != float.bits {
			return 0, 0, fmt.Errorf("decoded pixel size: %s with Bits Allocated %d, not %d: %w",
				float.name, info.BitsAllocated, float.bits, ErrNoPixelDescription)
		}
		bitsAllocated, isFloat = float.bits, true
	}
	if !hasBitsAllocated && !isFloat {
		return 0, 0, fmt.Errorf("decoded pixel size: no Bits Allocated (0028,0100): %w", ErrNoPixelDescription)
	}

	bits, ok := pixelsize.FrameBits(info.Rows, info.Columns, info.SamplesPerPixel, bitsAllocated)
	if !ok {
		if info.Rows <= 0 || info.Columns <= 0 || info.SamplesPerPixel <= 0 || bitsAllocated <= 0 {
			return 0, 0, fmt.Errorf("decoded pixel size: %dx%d, %d sample(s) of %d bits: %w",
				info.Rows, info.Columns, info.SamplesPerPixel, bitsAllocated, ErrNoPixelDescription)
		}
		return 0, 0, fmt.Errorf("decoded pixel size: %dx%d, %d sample(s) of %d bits: %w",
			info.Rows, info.Columns, info.SamplesPerPixel, bitsAllocated, ErrPixelSizeOverflow)
	}
	return bits, int64(info.NumberOfFrames), nil
}
