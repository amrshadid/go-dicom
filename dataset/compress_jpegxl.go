package dataset

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
)

// CompressJPEGXLLosslessInPlace replaces the Pixel Data with JPEG XL
// Lossless frames (ISO/IEC 18181-1, Modular mode) under transfer syntax
// 1.2.840.10008.1.2.4.110 and makes the data set describe them.
//
// The coding is exact. The image is 8 or 16 bits allocated, grayscale or of
// three samples per pixel, each frame a bare codestream (no container) in a
// fragment of its own. Compressed pixel data is decoded first, so an image
// can be moved from another syntax to this one.
//
// The codestream's depth is Bits Stored when every sample fits in it, and
// Bits Allocated when one does not, as for JPEG-LS: the bits above Bits
// Stored are meant to be empty and in old files are not always, and a
// lossless coding returns what it was given. A 16-bit unsigned image is
// coded at no less than 9 bits, so that a decoder returns two bytes a
// sample, as the data set describes.
//
// A JPEG XL sample is unsigned, and PS3.5 8.2.15 allows Pixel
// Representation 1 all the same. A signed image is coded as its samples' Bits
// Stored bit patterns, which a decoder told the image is signed reads back
// as the signed values, as this library's does. A signed sample that does not
// fit in Bits Stored is refused: its bits above Bits Stored would come back
// as the sign of the rest.
//
// What changes besides the element is what CompressRLELosslessInPlace
// changes: the transfer syntax, one fragment per frame with a Basic Offset
// Table, Planar Configuration 0 for color, and YBR_FULL for a native
// YBR_FULL_422 image. An RGB image stays RGB: the codestream's color
// transform is its own, undone by every decoder. Lossy Image Compression and
// the SOP Instance UID are not touched. An image already in this syntax is
// left alone, and on an error nothing is changed.
func (ds *Dataset) CompressJPEGXLLosslessInPlace() error {
	return ds.compressJPEGXLLossless(context.Background())
}

// compressJPEGXLLossless is CompressJPEGXLLosslessInPlace under ctx.
func (ds *Dataset) compressJPEGXLLossless(ctx context.Context) error {
	return ds.compressFramesInPlaceContext(ctx, compress.JPEGXLLossless, "JPEG XL Lossless",
		func(info *PixelDataInfo, samples []byte) (frameCoder, error) {
			if info.BitsAllocated != 8 && info.BitsAllocated != 16 {
				return nil, fmt.Errorf("JPEG XL is written for 8 and 16 bits allocated, and the image is %d",
					info.BitsAllocated)
			}
			if info.SamplesPerPixel != 1 && info.SamplesPerPixel != 3 {
				return nil, fmt.Errorf("JPEG XL is written for 1 and 3 samples per pixel, and the image has %d",
					info.SamplesPerPixel)
			}
			signed := info.PixelRepresentation == 1
			depth := compress.JPEG2000Depth(samples, info.BitsAllocated, info.BitsStored, signed)
			if signed && info.BitsStored > 0 && info.BitsStored < info.BitsAllocated && depth != info.BitsStored {
				return nil, fmt.Errorf("a signed sample does not fit in Bits Stored %d, and JPEG XL codes no sign",
					info.BitsStored)
			}
			if !signed && info.BitsAllocated == 16 && depth < 9 {
				depth = 9
			}
			return func(frame []byte) ([]byte, error) {
				return compress.EncodeJPEGXLLosslessContext(ctx, frame, info.Columns, info.Rows, info.SamplesPerPixel,
					info.BitsAllocated, depth, signed)
			}, nil
		})
}
