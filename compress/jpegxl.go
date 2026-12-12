package compress

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// JPEG XL (ISO/IEC 18181) decoding, for DICOM's 1.2.840.10008.1.2.4.110
// (JPEG XL Lossless), .111 (JPEG XL JPEG Recompression) and .112 (JPEG XL),
// PS3.5 §8.2.15 and §A.4.12.
//
// The codec is in compress/jpegxl. What lives here is what belongs to DICOM:
// packing the samples at Bits Allocated, leaving out channels a DICOM frame
// cannot hold, and reconciling signedness, which the codestream does not
// carry and the data set does.
//
// PS3.5 §8.2.15 has "the Pixel Data characteristics included in the JPEG XL
// bit stream" control the decoding, so the three syntaxes take the same path:
// a frame decodes or not by what its codestream uses, not by its label.

// errEmptyJPEGXLFrame reports a fragment with nothing in it.
var errEmptyJPEGXLFrame = errors.New("jpegxl: the frame is empty")

// ErrJPEGXLNotDecoded is wrapped by the refusal of a JPEG XL frame coded
// with a part of the standard compress/jpegxl does not decode, which it
// reports as a *jpegxl.UnsupportedError (an XYB image whose ICC profile
// it cannot convert into, and the few others its documentation lists), and of a
// frame of floating point samples, which compress/jpegxl decodes
// (jpegxl.DecodeFloat) but an integer Pixel Data cannot hold (PS3.5
// 8.1.1). Lossless (Modular) and lossy (VarDCT) frames, layered and
// animated images, every color encoding and recompressed JPEG files decode.
// dataset reports it as dataset.ErrUndecodedSyntax, so such a frame is
// carried and served as stored.
var ErrJPEGXLNotDecoded = errors.New("the JPEG XL frame uses coding this package does not decode")

// errJPEGXLFloat refuses a JPEG XL frame of float samples: DICOM's
// encapsulated Pixel Data holds integers only.
var errJPEGXLFloat = fmt.Errorf("%w: float samples in an integer Pixel Data", ErrJPEGXLNotDecoded)

// JPEGXLDecompressor decodes JPEG XL frames. It needs no C library.
type JPEGXLDecompressor struct{}

// NewJPEGXLDecompressor returns a decoder for JPEG XL.
func NewJPEGXLDecompressor() *JPEGXLDecompressor {
	return &JPEGXLDecompressor{}
}

// CanDecompress reports whether data opens as JPEG XL does: a bare
// codestream (0xFF 0x0A) or the container's signature box. PS3.5 does not
// say which of the two a fragment holds, so both are accepted.
func (d *JPEGXLDecompressor) CanDecompress(data []byte) bool {
	return jpegxl.IsJPEGXL(data)
}

// Decompress decodes one frame to pixel-interleaved samples at the
// codestream's own depth: one byte a sample at 8 bits or fewer, two above
// (little endian), four above 16.
func (d *JPEGXLDecompressor) Decompress(data []byte) ([]byte, error) {
	return d.DecompressContext(context.Background(), data)
}

// DecompressContext is Decompress under ctx, which can stop it: once ctx is
// done it returns ctx's error and no samples (ContextDecompressor). The
// decoder looks at it before each group; see jpegxl.DecodeContext.
func (d *JPEGXLDecompressor) DecompressContext(ctx context.Context, data []byte) ([]byte, error) {
	img, err := decodeJPEGXL(ctx, data)
	if err != nil {
		return nil, err
	}
	width := 8
	if img.BitDepth > 16 {
		width = 32
	} else if img.BitDepth > 8 {
		width = 16
	}
	return packJPEGXL(img, width, 0, false), nil
}

// DecompressFrame decodes one frame into the layout a data set describes:
// samples bitsAllocated wide, pixel-interleaved.
//
// A JPEG XL codestream has no notion of signed samples; PS3.5 §8.2.15 allows
// Pixel Representation 1 for monochrome images all the same ("The JPEG XL
// bit stream is capable of encoding both signed and unsigned pixel values").
// When the data set says signed, each sample's Bits Stored bits are read as
// two's complement, as the JPEG 2000 path does when the two headers
// disagree: the bits stay, their meaning changes.
func (d *JPEGXLDecompressor) DecompressFrame(data []byte, bitsAllocated, bitsStored,
	pixelRepresentation int) ([]byte, error) {
	return d.DecompressFrameContext(context.Background(), data, bitsAllocated, bitsStored, pixelRepresentation)
}

// DecompressFrameContext is DecompressFrame under ctx, as DecompressContext
// is Decompress (ContextFrameDecompressor).
func (d *JPEGXLDecompressor) DecompressFrameContext(ctx context.Context, data []byte, bitsAllocated, bitsStored,
	pixelRepresentation int) ([]byte, error) {

	img, err := decodeJPEGXL(ctx, data)
	if err != nil {
		return nil, err
	}
	if bitsAllocated != 1 && bitsAllocated != 8 && bitsAllocated != 16 && bitsAllocated != 32 {
		return nil, fmt.Errorf("jpegxl: Bits Allocated is %d, which is not 1, 8, 16 or 32", bitsAllocated)
	}
	if img.BitDepth > bitsAllocated {
		return nil, fmt.Errorf("jpegxl: the frame is coded at %d bits, more than the %d bits allocated to a sample",
			img.BitDepth, bitsAllocated)
	}
	if bitsStored <= 0 || bitsStored > bitsAllocated {
		bitsStored = bitsAllocated
	}
	return packJPEGXL(img, bitsAllocated, bitsStored, pixelRepresentation == 1), nil
}

// FrameHeader reads the image's size from the codestream's header without
// decoding it. Components counts color channels only: a DICOM frame has no
// place for alpha or other extra channels, and they are left out of the
// decoded samples too.
func (d *JPEGXLDecompressor) FrameHeader(data []byte) (FrameHeader, error) {
	if len(data) == 0 {
		return FrameHeader{}, errEmptyJPEGXLFrame
	}
	cfg, err := jpegxl.DecodeConfig(data)
	if cfg.FloatSamples {
		// Refused here and not by the caller's size check, so it sees
		// the coding it cannot decode rather than a 32-bit frame that
		// does not fit Bits Allocated. The image header's fields are set
		// even when a later frame header fails.
		return FrameHeader{}, errJPEGXLFloat
	}
	if err != nil {
		return FrameHeader{}, err
	}
	return FrameHeader{
		Columns:    cfg.Width,
		Rows:       cfg.Height,
		Components: cfg.ColorChannels,
		Precision:  cfg.BitDepth,
	}, nil
}

// decodeJPEGXL decodes one frame under ctx, reporting coding the codec does
// not implement as ErrJPEGXLNotDecoded.
func decodeJPEGXL(ctx context.Context, data []byte) (*jpegxl.Image, error) {
	if len(data) == 0 {
		return nil, errEmptyJPEGXLFrame
	}
	img, err := jpegxl.DecodeContext(ctx, data)
	if err != nil {
		if done := ctxcheck.Poll(ctx); done != nil {
			return nil, done
		}
		if errors.Is(err, jpegxl.ErrFloatSamples) {
			// Pixel Data holds integers (PS3.5 8.1.1 keeps floating point
			// samples to Float Pixel Data, which is never encapsulated):
			// the data set cannot describe these samples.
			return nil, errJPEGXLFloat
		}
		var unsup *jpegxl.UnsupportedError
		if errors.As(err, &unsup) {
			return nil, fmt.Errorf("%w: %v", ErrJPEGXLNotDecoded, err)
		}
		return nil, err
	}
	return img, nil
}

// packJPEGXL writes the color planes interleaved at the given width. A width
// of 1 packs bits, least significant first, as native Pixel Data of Bits
// Allocated 1 is (PS3.5 §8.1.1).
func packJPEGXL(img *jpegxl.Image, bitsAllocated, bitsStored int, datasetSigned bool) []byte {
	samples := img.Width * img.Height
	comps := img.ColorChannels
	if bitsAllocated == 1 {
		out := make([]byte, (samples*comps+7)/8)
		for i := 0; i < samples*comps; i++ {
			if img.Planes[i%comps][i/comps]&1 != 0 {
				out[i/8] |= 1 << (i % 8)
			}
		}
		return out
	}
	bytesPer := bitsAllocated / 8
	out := make([]byte, samples*comps*bytesPer)
	at := 0
	for pixel := 0; pixel < samples; pixel++ {
		for c := 0; c < comps; c++ {
			v := img.Planes[c][pixel]
			if datasetSigned && bitsStored > 0 && bitsStored < 32 && v >= 1<<uint(bitsStored-1) {
				v -= 1 << uint(bitsStored)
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
