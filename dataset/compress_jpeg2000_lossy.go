package dataset

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// jpeg2000Syntax is JPEG 2000 Image Compression, lossy or not (PS3.5 A.4.4).
const jpeg2000Syntax = compress.JPEG2000Lossy

// CompressJPEG2000InPlace replaces the Pixel Data with lossy JPEG 2000 frames
// under 1.2.840.10008.1.2.4.91 and makes the data set describe them: the
// irreversible 9/7 wavelet and scalar quantization, at the compression ratio
// or the PSNR rate gives, exactly one of them.
//
// The image is 8 or 16 bits allocated, of any number of samples per pixel,
// signed or unsigned: JPEG 2000 codes signed samples as signed, so a CT keeps
// its negative values. Compressed pixel data is decoded first. A frame is
// coded at Bits Stored, or at Bits Allocated when a sample uses the bits
// above it.
//
// What changes besides the element:
//
//   - the transfer syntax, with one fragment for each frame and a Basic
//     Offset Table;
//   - an RGB image is coded with the irreversible component transform and
//     becomes YBR_ICT, as PS3.5 8.2.4 has it, with Planar Configuration 0;
//     decoding it returns RGB. Three samples that are not red, green and
//     blue are coded component by component and keep their Photometric
//     Interpretation;
//   - Lossy Image Compression (0028,2110) becomes 01, and this compression's
//     ratio and method, ISO_15444_1, are added to any already recorded
//     (PS3.3 C.7.6.1.1.5).
//
// The SOP Instance UID is not changed: a lossy copy is a different instance,
// and whether this is one is for the caller to say. An image already in this
// syntax is left alone, and on an error nothing is changed.
//
// Pixel data that has been through a lossy coding already, which Lossy Image
// Compression (0028,2110) "01" or a lossy transfer syntax says, is not coded
// again: the error is ErrLossyNotAllowed to errors.Is, as Transcode's is.
func (ds *Dataset) CompressJPEG2000InPlace(rate compress.JPEG2000Rate) error {
	return ds.compressJPEG2000Lossy(context.Background(), jpeg2000Syntax, rate, false)
}

// CompressHTJ2KInPlace replaces the Pixel Data with lossy High-Throughput
// JPEG 2000 frames (ITU-T T.814) under transfer syntax
// 1.2.840.10008.1.2.4.203 and makes the data set describe them.
//
// It is CompressJPEG2000InPlace with the HT block coder in place of Part
// 1's: the same images, rates and changes to the data set, the method
// recorded being ISO_15444_15. An HT code-block is coded whole, so the rate
// is met by the quantization step alone, in one quality layer.
func (ds *Dataset) CompressHTJ2KInPlace(rate compress.JPEG2000Rate) error {
	return ds.compressJPEG2000Lossy(context.Background(), compress.HTJ2K, rate, false)
}

// CompressJPEG2000Part2InPlace replaces the Pixel Data with lossy JPEG 2000
// Part 2 frames under transfer syntax 1.2.840.10008.1.2.4.93 and makes the
// data set describe them.
//
// It is CompressJPEG2000InPlace but for the transfer syntax and the
// codestreams' Rsiz, which declares Part 2: the same images, rates and
// changes to the data set, an RGB image becoming YBR_ICT. The coding is
// Part 1's 9/7 wavelet and ICT, which Part 2 includes, so the method
// recorded is ISO_15444_1: PS3.3 C.7.6.1.1.5.1 has no term for Part 2,
// and the loss is Part 1's. As CompressJPEG2000Part2LosslessInPlace has
// it, each frame is a codestream of its own.
func (ds *Dataset) CompressJPEG2000Part2InPlace(rate compress.JPEG2000Rate) error {
	return ds.compressJPEG2000Lossy(context.Background(), compress.JPEG2000Part2MC, rate, false)
}

// compressJPEG2000Lossy is the three lossy JPEG 2000 syntaxes' coding.
func (ds *Dataset) compressJPEG2000Lossy(ctx context.Context, syntax string, rate compress.JPEG2000Rate, allowFurtherLoss bool) error {
	if (rate.Ratio > 0) == (rate.PSNR > 0) || rate.Ratio < 0 || rate.PSNR < 0 {
		return fmt.Errorf("compress: lossy JPEG 2000 takes a ratio or a PSNR, one of them and above zero")
	}
	pixelData := tag.New(0x7FE0, 0x0010)
	elem, ok := ds.Get(pixelData)
	if !ok {
		return fmt.Errorf("compress: the data set has no Pixel Data (7FE0,0010)")
	}
	if ds.TransferSyntaxUID() == syntax {
		return nil
	}
	encoder, _ := PixelEncoderFor(syntax)
	if err := ds.refuseSecondLoss("compress", encoder.Name, allowFurtherLoss); err != nil {
		return err
	}
	ht := syntax == compress.HTJ2K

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
	if info.PhotometricInterpretation == "PALETTE COLOR" {
		// An index a little off is another color altogether.
		return fmt.Errorf("compress: a PALETTE COLOR image's samples are indexes, which a lossy coding would change")
	}

	samples, err := source.pixelBytesForDecoding(info)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	frameLen := info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated / 8
	if len(samples) < frameLen*info.NumberOfFrames {
		return fmt.Errorf("compress: the image needs %d bytes and the pixel data holds %d",
			frameLen*info.NumberOfFrames, len(samples))
	}
	samples = samples[:frameLen*info.NumberOfFrames]

	signed := info.PixelRepresentation == 1
	depth := compress.JPEG2000Depth(samples, info.BitsAllocated, info.BitsStored, signed)
	rgb := info.SamplesPerPixel == 3 && info.PhotometricInterpretation == "RGB"

	frames := make([][]byte, info.NumberOfFrames)
	enc := compress.NewFrameEncapsulator(len(frames), 1, 0)
	compressed := 0
	for f := range frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame := samples[f*frameLen : (f+1)*frameLen]
		switch {
		case ht:
			frames[f], err = compress.EncodeHTJ2KContext(ctx, frame,
				info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated, depth, signed, rgb, rate)
		case syntax == compress.JPEG2000Part2MC:
			frames[f], err = compress.EncodeJPEG2000Part2Context(ctx, frame,
				info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated, depth, signed, rgb, rate)
		default:
			frames[f], err = compress.EncodeJPEG2000Context(ctx, frame,
				info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated, depth, signed, rgb, rate)
		}
		if err != nil {
			return fmt.Errorf("compress: frame %d: %w", f, err)
		}
		compressed += len(frames[f]) + len(frames[f])%2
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
	if source != ds {
		for _, t := range []tag.Tag{tag.New(0x0028, 0x0004), tag.New(0x0028, 0x0006)} {
			if described, ok := source.Get(t); ok {
				ds.Remove(t)
				_ = ds.Add(described)
			}
		}
	}
	elem.SetVR(dataelem.OB) // encapsulated pixel data is OB (PS3.5 A.4)
	if err := ds.setValueOwned(pixelData, encapsulated); err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	ds.SetTransferSyntaxUID(syntax)
	switch {
	case rgb:
		replaceElement(ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("YBR_ICT "))
	case info.PhotometricInterpretation == "YBR_FULL_422":
		// Native 4:2:2 samples came back from pixelBytesForDecoding with
		// chroma for every pixel, and were coded so.
		replaceElement(ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("YBR_FULL"))
	}
	if info.SamplesPerPixel > 1 {
		// The codestream says how its components are arranged (PS3.5 8.2.4).
		planar := make([]byte, 2)
		binary.LittleEndian.PutUint16(planar, 0)
		replaceElement(ds, tag.New(0x0028, 0x0006), dataelem.US, planar)
	}
	replaceElement(ds, tag.New(0x0028, 0x2110), dataelem.CS, []byte("01"))
	ratio := float64(frameLen*info.NumberOfFrames) / float64(max(compressed, 1))
	appendValue(ds, tag.New(0x0028, 0x2112), dataelem.DS, fmt.Sprintf("%.2f", ratio))
	appendValue(ds, tag.New(0x0028, 0x2114), dataelem.CS, lossyMethod(syntax))
	return nil
}
