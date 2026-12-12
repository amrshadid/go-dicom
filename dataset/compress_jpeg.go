package dataset

import (
	"context"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/render"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// jpegBaselineSyntax is JPEG Baseline (Process 1).
const jpegBaselineSyntax = compress.JPEGBaseline

// CompressJPEGBaselineInPlace replaces the Pixel Data with JPEG Baseline
// frames and makes the data set describe them.
//
// quality runs from 1 to 100. The coding is lossy at every quality.
//
// Baseline holds 8-bit unsigned samples, so the image has to be 8 bits
// allocated: MONOCHROME1, MONOCHROME2, RGB or YBR_FULL. A deeper image is
// refused, since narrowing it would be a second loss made without being
// asked, and so is PALETTE COLOR, whose samples are indexes. Compressed
// pixel data is decoded first.
//
// What changes besides the element:
//
//   - the transfer syntax becomes JPEG Baseline, with one fragment per frame
//     and a Basic Offset Table;
//   - a color image becomes YBR_FULL, each component coded at full
//     resolution, with Planar Configuration 0;
//   - Lossy Image Compression (0028,2110) becomes 01, and this compression's
//     ratio and method, ISO_10918_1, are added to any already recorded.
//
// The SOP Instance UID is not changed. A lossy copy of an image is a
// different instance and needs its own (PS3.3 C.7.6.1.1.5); whether this is
// such a copy is for the caller to say. An image already in this syntax is
// left alone, and on an error nothing is changed.
//
// Pixel data that has been through a lossy coding already, which Lossy Image
// Compression (0028,2110) "01" or a lossy transfer syntax says, is not coded
// again: the error is ErrLossyNotAllowed to errors.Is, as Transcode's is.
func (ds *Dataset) CompressJPEGBaselineInPlace(quality int) error {
	return ds.compressJPEGBaseline(context.Background(), quality, false, false)
}

// CompressJPEGBaseline422InPlace is CompressJPEGBaselineInPlace with the
// chroma of a color image subsampled 2:1 horizontally, the image then
// described as YBR_FULL_422 (PS3.5 8.2.1) rather than YBR_FULL. The
// stream is smaller for the same quality, and color detail finer than two
// pixels is lost besides what the quality loses; the luminance is coded
// exactly as at full resolution. A grayscale image has no chroma, and is
// coded as CompressJPEGBaselineInPlace codes it. Everything else is as
// there.
//
// It is a method of its own and not an argument of the other because the
// other's signature cannot change; the coders' table reaches it through
// EncoderParams.JPEGChroma422.
func (ds *Dataset) CompressJPEGBaseline422InPlace(quality int) error {
	return ds.compressJPEGBaseline(context.Background(), quality, true, false)
}

// compressJPEGBaseline is both JPEG Baseline methods; subsample halves the
// chroma of a color image, and allowFurtherLoss is EncoderParams'.
func (ds *Dataset) compressJPEGBaseline(ctx context.Context, quality int, subsample, allowFurtherLoss bool) error {
	if quality < 1 || quality > 100 {
		return fmt.Errorf("compress: quality %d; it runs from 1 to 100", quality)
	}
	pixelData := tag.New(0x7FE0, 0x0010)
	elem, ok := ds.Get(pixelData)
	if !ok {
		return fmt.Errorf("compress: the data set has no Pixel Data (7FE0,0010)")
	}
	if ds.TransferSyntaxUID() == jpegBaselineSyntax {
		return nil
	}
	if err := ds.refuseSecondLoss("compress", "JPEG Baseline", allowFurtherLoss); err != nil {
		return err
	}

	// The decoded image, described as decoded, on a copy when decoding is
	// needed so that a refusal below leaves the caller's data set alone.
	source, err := ds.decodedForCompressionContext(ctx, elem)
	if err != nil {
		return err
	}
	info, err := source.GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	if info.BitsAllocated != 8 || info.PixelRepresentation != 0 {
		return fmt.Errorf("compress: JPEG Baseline holds 8-bit unsigned samples, and the image is "+
			"%d bits allocated, pixel representation %d", info.BitsAllocated, info.PixelRepresentation)
	}
	var rgb bool
	switch p := info.PhotometricInterpretation; {
	case info.SamplesPerPixel == 1 && (p == "MONOCHROME1" || p == "MONOCHROME2"):
	case info.SamplesPerPixel == 3 && p == "RGB":
		rgb = true
	case info.SamplesPerPixel == 3 && (p == "YBR_FULL" || p == "YBR_FULL_422"):
		// 4:2:2 native data comes back from pixelBytesForDecoding with
		// chroma for every pixel, which is YBR_FULL.
	default:
		return fmt.Errorf("compress: a %s image of %d samples per pixel cannot be coded as JPEG Baseline",
			p, info.SamplesPerPixel)
	}

	samples, err := source.pixelBytesForDecoding(info)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	frameLen := info.Rows * info.Columns * info.SamplesPerPixel
	if len(samples) < frameLen*info.NumberOfFrames {
		return fmt.Errorf("compress: the image needs %d bytes and the pixel data holds %d",
			frameLen*info.NumberOfFrames, len(samples))
	}

	frames := make([][]byte, info.NumberOfFrames)
	enc := compress.NewFrameEncapsulator(len(frames), 1, 0)
	compressed := 0
	for f := range frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame := samples[f*frameLen : (f+1)*frameLen]
		if rgb {
			frame = rgbToYBR(frame)
		}
		if subsample && info.SamplesPerPixel == 3 {
			frames[f], err = compress.EncodeJPEGBaseline422Context(ctx, frame, info.Columns, info.Rows, quality)
		} else {
			frames[f], err = compress.EncodeJPEGBaselineContext(ctx, frame, info.Columns, info.Rows, info.SamplesPerPixel, quality)
		}
		if err != nil {
			return fmt.Errorf("compress: frame %d: %w", f, err)
		}
		compressed += len(frames[f])
		// Each coded frame goes into the value as it is coded, and only
		// there: the coder's own copy is let go.
		if err := enc.Add(frames[f]); err != nil {
			return fmt.Errorf("compress: %w", err)
		}
		frames[f] = nil
	}

	encapsulated, err := encapsulatedValue(enc)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}

	// Everything that can fail has; from here the data set changes.
	elem.SetVR(dataelem.OB) // encapsulated pixel data is OB (PS3.5 A.4)
	if err := ds.setValueOwned(pixelData, encapsulated); err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	ds.SetTransferSyntaxUID(jpegBaselineSyntax)
	// Color is coded as YBR_FULL, converted from RGB where it was RGB, each
	// component at full resolution, or as YBR_FULL_422 with the chroma
	// halved.
	transform := ""
	if info.SamplesPerPixel == 3 {
		transform = "YBR_FULL"
		if subsample {
			transform = "YBR_FULL_422"
		}
	}
	ds.describeCoded(source, info, transform)
	replaceElement(ds, tag.New(0x0028, 0x2110), dataelem.CS, []byte("01"))
	ratio := float64(frameLen*info.NumberOfFrames) / float64(compressed)
	appendValue(ds, tag.New(0x0028, 0x2112), dataelem.DS, fmt.Sprintf("%.2f", ratio))
	appendValue(ds, tag.New(0x0028, 0x2114), dataelem.CS, lossyMethod(jpegBaselineSyntax))
	return nil
}

// rgbToYBR converts interleaved RGB samples to YBR_FULL by the equations of
// PS3.3 C.7.6.3.1.2.
func rgbToYBR(rgb []byte) []byte {
	out := make([]byte, len(rgb))
	for i := 0; i+2 < len(rgb); i += 3 {
		r, g, b := float64(rgb[i]), float64(rgb[i+1]), float64(rgb[i+2])
		out[i] = render.Clamp8(0.299*r + 0.587*g + 0.114*b)
		out[i+1] = render.Clamp8(-0.168736*r - 0.331264*g + 0.5*b + 128)
		out[i+2] = render.Clamp8(0.5*r - 0.418688*g - 0.081312*b + 128)
	}
	return out
}

// encapsulatedValue is the encapsulated Pixel Data value enc has written
// (PS3.5 A.4), one fragment per frame. Each table entry is where its frame's
// item starts, counted from the first fragment's item tag. A table entry is
// 32 bits: where the frames run past that the table is left empty, which is
// allowed, as a wrong entry is worse than a reader finding the frames itself.
//
// The sequence delimiter that closes the element is not part of the value:
// the file writer and the network encoder each write it, and one here as
// well made a file dcmtk refused for having two.
func encapsulatedValue(enc *compress.FrameEncapsulator) ([]byte, error) {
	return enc.Bytes(enc.Size() <= math.MaxUint32)
}

// lossyMethod is the Lossy Image Compression Method (0028,2114) of a lossy
// syntax, as the registry's facts give it (PS3.3 C.7.6.1.1.5.1).
func lossyMethod(syntax string) string {
	f, _ := uid.GetTransferSyntaxFacts(syntax)
	return f.LossyMethod
}

// appendValue adds a value to a multi-valued text attribute, creating it
// when the data set has none.
func appendValue(ds *Dataset, t tag.Tag, vr dataelem.VR, value string) {
	if elem, ok := ds.Get(t); ok {
		if existing, err := extractStringValue(elem); err == nil && existing != "" {
			value = existing + `\` + value
		}
	}
	if len(value)%2 == 1 {
		value += " "
	}
	replaceElement(ds, t, vr, []byte(value))
}
