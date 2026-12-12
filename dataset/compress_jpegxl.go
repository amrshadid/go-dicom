package dataset

import (
	"context"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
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
	return ds.compressJPEGXL(ctx, compress.JPEGXLLossless, "JPEG XL Lossless", 0, false)
}

// CompressJPEGXLInPlace replaces the Pixel Data with JPEG XL frames under
// transfer syntax 1.2.840.10008.1.2.4.112, which may be lossy, coded at
// distance (compress.EncodeJPEGXL): a gray sample decodes to within half a
// quantization step of its value and a color one to within two steps, the
// step growing with the distance (3 at distance 1 for 8 bits). A distance
// below 0.5 loses nothing; 1 keeps an 8-bit image above 45 dB PSNR. It runs from 0 to jpegxl.MaxDistance, and is not cjxl's perceptual
// distance nor on its scale.
//
// The image is what CompressJPEGXLLosslessInPlace takes, and the same
// things change, with these differences:
//
//   - A signed image is coded only losslessly: JPEG XL codes samples as
//     unsigned numbers, and an error allowed on the two's complement bits
//     would carry a sample at the top of the signed range to the bottom.
//   - When the coding loses, Lossy Image Compression (0028,2110) becomes
//     01, and this compression's ratio and method, ISO_18181_1, are added to
//     any already recorded (PS3.3 C.7.6.1.1.5). A coding that loses nothing
//     does not touch them.
//
// The SOP Instance UID is not changed: a lossy copy is a different instance
// (PS3.3 C.7.6.1.1.5), and whether this is one is for the caller to say. An
// image already in this syntax is left alone, and on an error nothing is
// changed.
//
// With a distance that loses, pixel data that has been through a lossy
// coding already, which Lossy Image Compression (0028,2110) "01" or a lossy
// transfer syntax says, is not coded again: the error is
// ErrLossyNotAllowed to errors.Is, as Transcode's is.
func (ds *Dataset) CompressJPEGXLInPlace(distance float64) error {
	return ds.compressJPEGXL(context.Background(), compress.JPEGXL, "JPEG XL", distance, false)
}

// jpegXLLoses reports whether a distance may lose detail: whether its step
// is above 1 at 8 bits or more. Below 8 bits the step can round to 1 and
// lose nothing, which compressJPEGXL finds out from the image.
func jpegXLLoses(distance float64) bool {
	return jpegxl.LossyOptions{Distance: distance}.Step(8) > 1
}

// compressJPEGXL codes the image as JPEG XL under syntax at distance, the
// work of CompressJPEGXLLosslessInPlace (distance 0) and
// CompressJPEGXLInPlace; allowFurtherLoss is EncoderParams'.
func (ds *Dataset) compressJPEGXL(ctx context.Context, syntax, name string, distance float64,
	allowFurtherLoss bool) error {
	if math.IsNaN(distance) || distance < 0 || distance > jpegxl.MaxDistance {
		return fmt.Errorf("compress: JPEG XL distance %v; it runs from 0 to %d", distance, jpegxl.MaxDistance)
	}
	if jpegXLLoses(distance) && ds.TransferSyntaxUID() != syntax {
		if err := ds.refuseSecondLoss("compress", name, allowFurtherLoss); err != nil {
			return err
		}
	}
	// What the coder saw, for the Lossy Image Compression attributes.
	var (
		lost              bool
		original, written int
	)
	coded := false
	err := ds.compressFramesInPlaceContext(ctx, syntax, name,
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
			lost = jpegxl.LossyOptions{Distance: distance}.Step(depth) > 1
			if signed && lost {
				return nil, fmt.Errorf("a signed image is coded as JPEG XL only losslessly: " +
					"an error on its two's complement bits wraps the top of the range to the bottom")
			}
			original, coded = len(samples), true
			return func(frame []byte) ([]byte, error) {
				var out []byte
				var err error
				if syntax == compress.JPEGXLLossless {
					out, err = compress.EncodeJPEGXLLosslessContext(ctx, frame, info.Columns, info.Rows,
						info.SamplesPerPixel, info.BitsAllocated, depth, signed)
				} else {
					out, err = compress.EncodeJPEGXLContext(ctx, frame, info.Columns, info.Rows,
						info.SamplesPerPixel, info.BitsAllocated, depth, signed, distance)
				}
				written += len(out)
				return out, err
			}, nil
		})
	if err != nil || !coded || !lost {
		return err
	}
	replaceElement(ds, tagLossyImageCompression, dataelem.CS, []byte("01"))
	appendValue(ds, tag.New(0x0028, 0x2112), dataelem.DS, fmt.Sprintf("%.2f", float64(original)/float64(max(written, 1))))
	appendValue(ds, tag.New(0x0028, 0x2114), dataelem.CS, lossyMethod(syntax))
	return nil
}
