package dataset

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// CompressDeflatedImageFrameInPlace replaces the Pixel Data with frames of
// Deflated Image Frame Compression (PS3.5 8.2.16 and A.4.13) and makes the
// data set describe them.
//
// Each frame's native bytes are deflated by themselves (RFC 1951, no zlib
// wrapper) into one fragment, with a Basic Offset Table. The coding is exact
// and takes any image: the syntax puts no restriction on the Image Pixel
// Module, and is meant above all for what the other lossless syntaxes code
// badly or not at all — Segmentation frames of Bits Allocated 1. Float and
// Double Float Pixel Data have no encapsulated form (PS3.5 8.2) and are not
// taken. A single-bit frame is packed by itself from bit
// 0 of its first byte, so a frame whose bits do not fill its last byte ends
// with padding bits and the next frame starts on a byte of its own.
//
// Compressed pixel data is decoded first. What changes besides the element
// is what CompressRLELosslessInPlace changes: the transfer syntax, Planar
// Configuration 0 for color, and YBR_FULL for a native YBR_FULL_422 image,
// whose chroma is expanded to every pixel before coding. Nothing was lost, so
// Lossy Image Compression and the SOP Instance UID are not touched. An image
// already in this syntax is left alone, and on an error nothing is changed.
func (ds *Dataset) CompressDeflatedImageFrameInPlace() error {
	return ds.compressDeflatedImageFrame(context.Background())
}

// compressDeflatedImageFrame is CompressDeflatedImageFrameInPlace under ctx.
func (ds *Dataset) compressDeflatedImageFrame(ctx context.Context) error {
	const syntax = compress.DeflatedImageFrameCompression
	pixelData := tag.New(0x7FE0, 0x0010)
	elem, ok := ds.Get(pixelData)
	if !ok {
		return fmt.Errorf("compress: the data set has no Pixel Data (7FE0,0010)")
	}
	if ds.TransferSyntaxUID() == syntax {
		return nil
	}
	source, err := ds.decodedForCompressionContext(ctx, elem)
	if err != nil {
		return err
	}
	info, err := source.GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	if info.Rows < 1 || info.Columns < 1 || info.SamplesPerPixel < 1 || info.NumberOfFrames < 1 {
		return fmt.Errorf("compress: an image of %dx%d with %d samples per pixel in %d frames",
			info.Columns, info.Rows, info.SamplesPerPixel, info.NumberOfFrames)
	}
	if info.BitsAllocated != 1 && (info.BitsAllocated < 8 || info.BitsAllocated%8 != 0) {
		return fmt.Errorf("compress: Bits Allocated is %d, which is neither 1 nor a whole number of bytes",
			info.BitsAllocated)
	}
	samples, err := source.pixelBytesForDecoding(info)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	frameBits := info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated
	if need := (frameBits*info.NumberOfFrames + 7) / 8; len(samples) < need {
		return fmt.Errorf("compress: the image needs %d bytes and the pixel data holds %d", need, len(samples))
	}

	frames := make([][]byte, info.NumberOfFrames)
	enc := compress.NewFrameEncapsulator(len(frames), 1, 0)
	for f := range frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		if frames[f], err = compress.DeflateFrameContext(ctx, nativeFrame(samples, f, frameBits)); err != nil {
			return fmt.Errorf("compress: Deflated Image Frame Compression frame %d: %w", f, err)
		}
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
	ds.SetTransferSyntaxUID(syntax)
	ds.describeCoded(source, info, "")
	return nil
}

// nativeFrame is frame f of native samples whose frames are frameBits bits
// each. Frames of whole bytes are sliced; single-bit frames run on from one
// another with no padding (PS3.5 8.2), so one that starts inside a byte is
// copied out to start at bit 0, its last byte padded with zero bits.
func nativeFrame(samples []byte, f, frameBits int) []byte {
	if frameBits%8 == 0 {
		return samples[f*frameBits/8 : (f+1)*frameBits/8]
	}
	out := make([]byte, (frameBits+7)/8)
	copyBits(out, 0, samples, f*frameBits, frameBits)
	return out
}
