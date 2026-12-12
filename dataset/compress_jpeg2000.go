package dataset

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// jpeg2000LosslessSyntax is JPEG 2000 Image Compression (Lossless Only).
const jpeg2000LosslessSyntax = compress.JPEG2000Lossless

// CompressJPEG2000LosslessInPlace replaces the Pixel Data with lossless JPEG
// 2000 frames and makes the data set describe them.
//
// The coding is exact: decoding returns every sample as it was. The image is
// 8 or 16 bits allocated, of any number of samples per pixel, signed or
// unsigned. Compressed pixel data is decoded first, so an image can be moved
// from another syntax to this one.
//
// What changes besides the element:
//
//   - the transfer syntax becomes 1.2.840.10008.1.2.4.90, with one fragment
//     for each frame and a Basic Offset Table;
//   - an RGB image is coded with the reversible component transform and
//     becomes YBR_RCT, which is how PS3.5 8.2.4 has it described, with Planar
//     Configuration 0. Decoding it returns RGB. An image of three samples
//     that are not red, green and blue is coded component by component and
//     keeps its Photometric Interpretation, except that a native
//     YBR_FULL_422 image, whose chroma is expanded for every pixel before
//     coding, becomes YBR_FULL.
//
// Each frame is coded at Bits Stored, or at Bits Allocated when a sample
// uses the bits above Bits Stored: they are meant to be empty and in old
// files are not always, and a lossless coding returns what it was given.
//
// Lossy Image Compression is not touched: nothing was lost here, and an
// image that was lossily compressed before is still one that was. An image
// already in this syntax is left alone, and on an error nothing is changed.
func (ds *Dataset) CompressJPEG2000LosslessInPlace() error {
	return ds.compressJPEG2000Lossless(context.Background(), jpeg2000LosslessSyntax)
}

// CompressHTJ2KLosslessInPlace replaces the Pixel Data with lossless
// High-Throughput JPEG 2000 frames (ITU-T T.814) under transfer syntax
// 1.2.840.10008.1.2.4.201 and makes the data set describe them.
//
// It is CompressJPEG2000LosslessInPlace with the HT block coder in place of
// Part 1's: the same images, the same exact coding, and the same changes to
// the data set but for the transfer syntax. A decoder reads an HT frame
// several times faster, and it takes a decoder of Part 15 to read it at all.
func (ds *Dataset) CompressHTJ2KLosslessInPlace() error {
	return ds.compressJPEG2000Lossless(context.Background(), compress.HTJ2KLossless)
}

// CompressHTJ2KLosslessRPCLInPlace is CompressHTJ2KLosslessInPlace under
// transfer syntax 1.2.840.10008.1.2.4.202, which asks for a codestream a
// viewer can show at a lower resolution before it has all of it: each frame
// is written in RPCL order, each resolution in a tile-part of its own, and
// the tile-parts' lengths in a TLM marker.
func (ds *Dataset) CompressHTJ2KLosslessRPCLInPlace() error {
	return ds.compressJPEG2000Lossless(context.Background(), compress.HTJ2KLosslessRPCL)
}

// CompressJPEG2000Part2LosslessInPlace replaces the Pixel Data with lossless
// JPEG 2000 Part 2 frames under transfer syntax 1.2.840.10008.1.2.4.92 and
// makes the data set describe them.
//
// It is CompressJPEG2000LosslessInPlace but for the transfer syntax and the
// codestreams' Rsiz, which declares Part 2: the frames are coded with Part
// 1's tools, which Part 2 includes, one frame to a codestream and a
// fragment, and an RGB image becomes YBR_RCT as there. PS3.5 A.4.4 lets
// this syntax also hold several frames as the components of one codestream
// with a multiple component transformation across them; that is decoded,
// and not written, since a frame by itself is what every reader here and
// elsewhere takes from a fragment.
func (ds *Dataset) CompressJPEG2000Part2LosslessInPlace() error {
	return ds.compressJPEG2000Lossless(context.Background(), compress.JPEG2000Part2MCLossless)
}

// compressJPEG2000Lossless is the four lossless JPEG 2000 syntaxes' coding,
// the block coder, the progression and the Rsiz being the syntax's.
func (ds *Dataset) compressJPEG2000Lossless(ctx context.Context, syntax string) error {
	pixelData := tag.New(0x7FE0, 0x0010)
	elem, ok := ds.Get(pixelData)
	if !ok {
		return fmt.Errorf("compress: the data set has no Pixel Data (7FE0,0010)")
	}
	if ds.TransferSyntaxUID() == syntax {
		return nil
	}
	ht := syntax == compress.HTJ2KLossless || syntax == compress.HTJ2KLosslessRPCL
	rpcl, part2 := syntax == compress.HTJ2KLosslessRPCL, syntax == compress.JPEG2000Part2MCLossless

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
	if info.BitsAllocated != 8 && info.BitsAllocated != 16 {
		return fmt.Errorf("compress: JPEG 2000 is written for 8 and 16 bits allocated, and the image is %d",
			info.BitsAllocated)
	}
	if info.Rows < 1 || info.Columns < 1 || info.SamplesPerPixel < 1 || info.NumberOfFrames < 1 {
		return fmt.Errorf("compress: an image of %dx%d with %d samples per pixel in %d frames",
			info.Columns, info.Rows, info.SamplesPerPixel, info.NumberOfFrames)
	}

	// Pixel by pixel and little endian, whatever the element holds.
	samples, err := source.pixelBytesForDecoding(info)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	frameLen := info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated / 8
	if len(samples) < frameLen*info.NumberOfFrames {
		return fmt.Errorf("compress: the image needs %d bytes and the pixel data holds %d",
			frameLen*info.NumberOfFrames, len(samples))
	}
	// Past the last frame is padding, which is not coded.
	samples = samples[:frameLen*info.NumberOfFrames]

	signed := info.PixelRepresentation == 1
	// One depth for the image, so every frame is the same kind of codestream.
	depth := compress.JPEG2000Depth(samples, info.BitsAllocated, info.BitsStored, signed)
	rgb := info.SamplesPerPixel == 3 && info.PhotometricInterpretation == "RGB"

	frames := make([][]byte, info.NumberOfFrames)
	enc := compress.NewFrameEncapsulator(len(frames), 1, 0)
	for f := range frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame := samples[f*frameLen : (f+1)*frameLen]
		switch {
		case ht:
			frames[f], err = compress.EncodeHTJ2KLosslessContext(ctx, frame,
				info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated, depth, signed, rgb, rpcl)
		case part2:
			frames[f], err = compress.EncodeJPEG2000Part2LosslessContext(ctx, frame,
				info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated, depth, signed, rgb)
		default:
			frames[f], err = compress.EncodeJPEG2000LosslessContext(ctx, frame,
				info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated, depth, signed, rgb)
		}
		if err != nil {
			return fmt.Errorf("compress: frame %d: %w", f, err)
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
	transform := ""
	if rgb {
		transform = "YBR_RCT"
	}
	ds.describeCoded(source, info, transform)
	return nil
}
