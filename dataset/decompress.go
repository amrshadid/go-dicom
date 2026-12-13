package dataset

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/tag"
)

// DecompressInPlace replaces encapsulated Pixel Data with its decoded
// samples and makes the data set describe them.
//
// Decoding changes more than the element. The samples come out one pixel
// after another whatever Planar Configuration said, a 4:2:2 JPEG comes out
// with chroma for every pixel, and a JPEG 2000 color transform is undone. So
// alongside the transfer syntax, which becomes Explicit VR Little Endian:
//
//   - Planar Configuration becomes 0 for a color image;
//   - YBR_FULL_422 becomes YBR_FULL, the same color space at full resolution;
//   - YBR_RCT and YBR_ICT become RGB;
//   - the Extended Offset Table (7FE0,0001) and its lengths (7FE0,0002), which
//     only encapsulated Pixel Data has, are removed.
//
// Left as they were, a reader takes the native bytes for a layout they are
// not in. Lossy Image Compression and its ratio are not touched: decoding
// does not undo a loss, and the image is still one that was lossily
// compressed.
//
// A data set with native pixel data, or none, is left alone. On an error
// nothing is changed.
func (ds *Dataset) DecompressInPlace() error {
	return ds.DecompressInPlaceContext(context.Background())
}

// DecompressInPlaceContext is DecompressInPlace under ctx, which can stop
// it: once ctx is done it returns ctx's error and the data set is as it
// was. ctx is looked at before each frame and given to a decoder that takes
// one (compress.ContextFrameDecompressor, compress.ContextDecompressor); every
// bundled decoder does, and stops a frame of any size within milliseconds. A
// decoder a caller registered without one runs to the end of its frame.
func (ds *Dataset) DecompressInPlaceContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	pixelData := tag.New(0x7FE0, 0x0010)
	elem, ok := ds.Get(pixelData)
	if !ok {
		return nil
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("decompress: %w", err)
	}
	stored, err := extractBytesValue(elem)
	if err != nil {
		return fmt.Errorf("decompress: %w", err)
	}
	if _, encapsulated := ds.pixelCompression(stored, info); !encapsulated {
		return nil
	}
	samples, err := ds.pixelBytesForDecodingContext(ctx, info)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("decompress: %w", err)
	}
	if need := info.BytesPerFrame * info.NumberOfFrames; len(samples) < need {
		return fmt.Errorf("decompress: the frames decode to %d bytes and the image needs %d", len(samples), need)
	}

	// DICOM values are of even length.
	if len(samples)%2 == 1 {
		samples = append(samples, 0x00)
	}
	// Native pixel data is OW when a sample is wider than a byte.
	vr := dataelem.OB
	if info.BitsAllocated > 8 {
		vr = dataelem.OW
	}
	elem.SetVR(vr)
	if err := ds.SetValue(pixelData, samples); err != nil {
		return fmt.Errorf("decompress: %w", err)
	}
	describeDecompressed(ds, info)
	return nil
}

// describeDecompressed makes ds describe the samples DecompressInPlace and
// DecompressRedactingRegions leave in its Pixel Data: the transfer syntax,
// Planar Configuration and the photometric interpretation that decoding
// changes. info is what ds described before.
func describeDecompressed(ds *Dataset, info *PixelDataInfo) {
	toRGB := decodesToRGB(ds.TransferSyntaxUID())
	ds.SetTransferSyntaxUID(compress.ExplicitVRLittleEndian)

	// The Extended Offset Table and its lengths locate frames inside
	// encapsulated Pixel Data. Left beside native samples they point into
	// bytes that are no longer fragments.
	ds.Remove(tag.New(0x7FE0, 0x0001))
	ds.Remove(tag.New(0x7FE0, 0x0002))

	if info.SamplesPerPixel > 1 {
		planar := make([]byte, 2)
		binary.LittleEndian.PutUint16(planar, 0)
		replaceElement(ds, tag.New(0x0028, 0x0006), dataelem.US, planar)
	}
	switch info.PhotometricInterpretation {
	case "YBR_FULL_422", "YBR_FULL":
		if toRGB {
			replaceElement(ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("RGB "))
		} else if info.PhotometricInterpretation == "YBR_FULL_422" {
			replaceElement(ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("YBR_FULL"))
		}
	case "YBR_PARTIAL_420":
		// Only a video is YBR_PARTIAL_420, and its frames are decoded to
		// RGB (DecodeVideo).
		if toRGB {
			replaceElement(ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("RGB "))
		}
	case "YBR_RCT", "YBR_ICT", "XYB":
		// XYB is JPEG XL's (PS3.5 8.2.15); its decoder hands back RGB, as
		// JPEG 2000's undoes the RCT and ICT.
		replaceElement(ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("RGB "))
	}
}

// decodesToRGB reports whether the decoder of syntax hands back RGB for a
// frame the data set describes as YBR_FULL or YBR_FULL_422. JPEG XL JPEG
// Recompression's (1.2.840.10008.1.2.4.111) does: a recompressed JPEG keeps
// the JPEG's YCbCr samples, so its data set says YBR_FULL_422 or YBR_FULL
// as the JPEG's would, and its frames carry the YCbCr transform, which the
// decoder of ISO/IEC 18181-1 undoes to RGB (upsampling subsampled chroma).
// A JPEG XL Lossless frame (.110), as this module's encoder writes one,
// carries no such transform: its three samples come back as they were coded,
// YCbCr when the data set says so.
//
// A video's decoder (DecodeVideo) hands back RGB too, for the
// YBR_PARTIAL_420 its data set says: the data set says RGB once
// decompressed, as PS3.5 8.2.7's note has it for a video's frames.
func decodesToRGB(syntax string) bool {
	return syntax == compress.JPEGXLJPEGRecompression || video.IsSyntax(syntax)
}

// DecodeFrame decodes one compressed frame of this image into its samples:
// codestream is the frame as it is encapsulated, its fragments joined, and
// the data set says the rest, its transfer syntax and the attributes of the
// Image Pixel Module. Pixel Data itself need not be in it, which is what
// lets a frame be decoded from a file read without its bulk data.
//
// The samples come out as DecompressInPlace leaves them, which uses the
// same decoders: pixel after pixel, little endian, chroma for every pixel,
// a JPEG 2000 color transform undone.
func (ds *Dataset) DecodeFrame(codestream []byte) ([]byte, error) {
	return ds.DecodeFrameContext(context.Background(), codestream)
}

// DecodeFrameContext is DecodeFrame under ctx, which can stop it: once ctx
// is done it returns an error that is ctx's to errors.Is, and no samples.
// The frame's decoder is given ctx (compress.ContextFrameDecompressor) and
// looks at it at its own grain, a code-block of JPEG 2000 or a line of
// JPEG-LS; a decoder registered without a context variant runs to the end
// of the frame.
func (ds *Dataset) DecodeFrameContext(ctx context.Context, codestream []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("decode frame: %w", err)
	}
	// A frame of an encapsulated syntax with no decoder here. With no Pixel
	// Data to look at, pixelCompression would take it for native and say
	// the syntax does not compress frames, which is wrong and not typed.
	if uid := ds.TransferSyntaxUID(); compress.IsEncapsulated(uid) {
		if _, err := compress.TransferSyntaxToCompressionType(uid); err != nil {
			return nil, fmt.Errorf("decode frame: %w", ds.undecodedSyntax())
		}
	}
	compression, encapsulated := ds.pixelCompression(nil, info)
	if !encapsulated {
		return nil, fmt.Errorf("decode frame: transfer syntax %q does not compress frames", ds.TransferSyntaxUID())
	}
	samples, err := decompressPixelFrameContext(ctx, compression, codestream, info)
	if err != nil {
		return nil, fmt.Errorf("decode frame: %w", err)
	}
	return samples, nil
}

// replaceElement sets an attribute, whether or not the data set had it.
func replaceElement(ds *Dataset, t tag.Tag, vr dataelem.VR, value []byte) {
	ds.Remove(t)
	_ = ds.Add(dataelem.NewDataElement(t, vr, value))
}
