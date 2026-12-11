package dataset

import (
	"context"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
)

// Which transfer syntax is written by which coder, once for the library.
//
// A send (network), the compress command (cli) and a frame encoded on a
// DICOMweb request (dicomweb) each kept a table of their own mapping a
// syntax to one of the Compress…InPlace methods below, with which of them
// lose detail and what each takes. Three copies of one fact drift: a coder
// added to one of them is missing from the others until someone notices.
// The table is here because the methods are, so every caller can read it
// without an import cycle. What each caller does with a syntax it does not
// find, or with a parameter it was not given, stays its own: a send refuses
// lossy coding nobody configured, the command asks for a flag, and a server
// uses its own defaults.

// EncoderParam is the one parameter a coder takes. Every lossy coder takes
// one, which says how much may be lost; a lossless coder takes none.
type EncoderParam int

const (
	// EncoderParamNone is a lossless coder's: it takes nothing.
	EncoderParamNone EncoderParam = iota
	// EncoderParamJPEGQuality is the quality, 1 to 100, of JPEG Baseline
	// and JPEG Extended: both scale the same tables, so the number means the
	// same in either.
	EncoderParamJPEGQuality
	// EncoderParamJPEGLSNear is NEAR of ITU-T T.87, the error allowed on
	// each sample, 0 to 255. At 0 nothing is lost.
	EncoderParamJPEGLSNear
	// EncoderParamJPEG2000Rate is the compression ratio or the PSNR lossy
	// JPEG 2000 is to meet, one of them; lossy HTJ2K takes it too.
	EncoderParamJPEG2000Rate
	// EncoderParamJPEGXLDistance is the distance of JPEG XL
	// (1.2.840.10008.1.2.4.112), 0 to jpegxl.MaxDistance, which sets the
	// quantization step (CompressJPEGXLInPlace). Below 0.5 nothing is lost.
	EncoderParamJPEGXLDistance
)

// EncoderParams holds what a lossy coder is asked with. A coder reads only
// the field of its own EncoderParam and ignores the others.
type EncoderParams struct {
	// JPEGQuality is for JPEG Baseline and JPEG Extended.
	JPEGQuality int
	// JPEGChroma422 has JPEG Baseline code a color image with its chroma
	// halved horizontally, as YBR_FULL_422 (CompressJPEGBaseline422InPlace),
	// instead of at full resolution as YBR_FULL. It changes nothing else,
	// and JPEG Extended does not read it.
	JPEGChroma422 bool
	// JPEGLSNear is for JPEG-LS Near-Lossless.
	JPEGLSNear int
	// JPEG2000Rate is for lossy JPEG 2000 and lossy HTJ2K.
	JPEG2000Rate compress.JPEG2000Rate
	// JPEGXLDistance is for JPEG XL (1.2.840.10008.1.2.4.112). At 0 the
	// syntax is coded losslessly, which it includes.
	JPEGXLDistance float64
	// AllowFurtherLoss lets a lossy coder code pixel data that has been
	// through a lossy coding already, which EncodeInPlace otherwise refuses
	// with ErrLossyNotAllowed. Set it only when the second loss is meant:
	// pixels decoded, changed (burned-in text blanked, PS3.15 E.1) and coded
	// again in their own syntax. The result keeps Lossy Image Compression
	// (0028,2110) at 01 and adds this coding's ratio and method to Lossy
	// Image Compression Ratio (0028,2112) and Method (0028,2114) after the
	// earlier ones, as PS3.3 C.7.6.1.1.5 requires. Every coder reads it;
	// the Compress…InPlace methods, whose signatures are fixed, always
	// refuse, and so does Transcode.
	AllowFurtherLoss bool
}

// PixelEncoder is one transfer syntax this library writes pixel data in,
// and the Compress…InPlace method of Dataset that writes it.
type PixelEncoder struct {
	// UID is the transfer syntax.
	UID string
	// Name is the syntax's name, short, as the library's messages give it.
	Name string
	// Lossy is set for a syntax that may lose detail. JPEG-LS Near-Lossless
	// is one, though at NEAR 0 it loses nothing; Loses says which.
	Lossy bool
	// Param is the parameter the coder takes, EncoderParamNone for a
	// lossless one.
	Param EncoderParam

	encode func(context.Context, *Dataset, EncoderParams) error
}

// ErrNoEncoder is what EncodeInPlace reports, through errors.Is, when this
// library has no coder for the encoder's transfer syntax: the PixelEncoder
// PixelEncoderFor returns with false, and a zero one. Nothing was changed,
// and the syntax cannot be written here at all, which a caller can tell from
// a coding that failed, as ErrUndecodedSyntax tells a syntax not decoded.
var ErrNoEncoder = errors.New("no coder writes pixel data in this transfer syntax")

// noEncoderError names the syntax in its text and is ErrNoEncoder to
// errors.Is.
type noEncoderError struct{ syntax string }

func (e noEncoderError) Error() string {
	return fmt.Sprintf("compress: this library has no coder for %q", e.syntax)
}

func (e noEncoderError) Is(target error) bool { return target == ErrNoEncoder }

// EncodeInPlace codes ds's pixel data in the encoder's syntax, with the
// field of params its Param names, exactly as calling the Compress…InPlace
// method does. For a syntax with no coder it changes nothing and returns an
// error that is ErrNoEncoder. A lossy coding of pixel data that has been
// through a lossy coding already is refused, as those methods and Transcode
// refuse it, with an error that is ErrLossyNotAllowed, unless
// params.AllowFurtherLoss is set.
func (e PixelEncoder) EncodeInPlace(ds *Dataset, params EncoderParams) error {
	return e.EncodeInPlaceContext(context.Background(), ds, params)
}

// EncodeInPlaceContext is EncodeInPlace under ctx, which can stop it: once
// ctx is done it returns ctx's error and the data set is as it was. Every
// coder looks at ctx before each frame, and as it decodes a compressed
// source, and inside the frame at its codec's grain: RLE once a segment and
// once a megabyte, JPEG-LS and JPEG Lossless once a line, JPEG Baseline and
// Extended once a row of blocks, JPEG 2000 and HTJ2K once a code-block,
// JPEG XL once a group, and deflate once 64 KiB.
func (e PixelEncoder) EncodeInPlaceContext(ctx context.Context, ds *Dataset, params EncoderParams) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if e.encode == nil {
		return noEncoderError{e.UID}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return e.encode(ctx, ds, params)
}

// Loses reports whether coding with params loses anything: every lossy
// coder does, but JPEG-LS Near-Lossless with NEAR 0 and JPEG XL at a
// distance below 0.5 are lossless, a coding the syntax includes.
func (e PixelEncoder) Loses(params EncoderParams) bool {
	switch e.Param {
	case EncoderParamJPEGLSNear:
		return params.JPEGLSNear > 0
	case EncoderParamJPEGXLDistance:
		return jpegXLLoses(params.JPEGXLDistance)
	}
	return e.Lossy
}

// pixelEncoders is the table, lossless syntaxes first and in the order the
// compress command has always listed them. It is filled by init, not by its
// declaration, because the lossy coders ask whether the pixel data has been
// through a lossy coding, which is read from this table.
var pixelEncoders []PixelEncoder

func init() {
	pixelEncoders = []PixelEncoder{
		{rleLosslessSyntax, "RLE Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error { return ds.compressRLELossless(ctx) }},
		{jpeglsLosslessSyntax, "JPEG-LS Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error { return ds.compressJPEGLSLossless(ctx) }},
		{compress.JPEGLSNearLossless, "JPEG-LS Near-Lossless", true, EncoderParamJPEGLSNear,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEGLSNear(ctx, p.JPEGLSNear, p.AllowFurtherLoss)
			}},
		{compress.JPEG2000Lossless, "JPEG 2000 Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressJPEG2000Lossless(ctx, jpeg2000LosslessSyntax)
			}},
		{jpeg2000Syntax, "JPEG 2000", true, EncoderParamJPEG2000Rate,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEG2000Lossy(ctx, jpeg2000Syntax, p.JPEG2000Rate, p.AllowFurtherLoss)
			}},
		{compress.JPEG2000Part2MCLossless, "JPEG 2000 Part 2 Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressJPEG2000Lossless(ctx, compress.JPEG2000Part2MCLossless)
			}},
		{compress.JPEG2000Part2MC, "JPEG 2000 Part 2", true, EncoderParamJPEG2000Rate,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEG2000Lossy(ctx, compress.JPEG2000Part2MC, p.JPEG2000Rate, p.AllowFurtherLoss)
			}},
		{compress.HTJ2KLossless, "HTJ2K Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressJPEG2000Lossless(ctx, compress.HTJ2KLossless)
			}},
		{compress.HTJ2KLosslessRPCL, "HTJ2K Lossless RPCL", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressJPEG2000Lossless(ctx, compress.HTJ2KLosslessRPCL)
			}},
		{compress.HTJ2K, "HTJ2K", true, EncoderParamJPEG2000Rate,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEG2000Lossy(ctx, compress.HTJ2K, p.JPEG2000Rate, p.AllowFurtherLoss)
			}},
		{compress.JPEGLosslessNonHierarch, "JPEG Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressJPEGLossless(ctx, jpegLosslessSyntax, 0)
			}},
		{compress.JPEGLossless, "JPEG Lossless, Selection Value 1", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressJPEGLossless(ctx, jpegLosslessSV1Syntax, 1)
			}},
		{compress.DeflatedImageFrameCompression, "Deflated Image Frame Compression", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error {
				return ds.compressDeflatedImageFrame(ctx)
			}},
		{compress.JPEGXLLossless, "JPEG XL Lossless", false, EncoderParamNone,
			func(ctx context.Context, ds *Dataset, _ EncoderParams) error { return ds.compressJPEGXLLossless(ctx) }},
		{compress.JPEGXL, "JPEG XL", true, EncoderParamJPEGXLDistance,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEGXL(ctx, compress.JPEGXL, "JPEG XL", p.JPEGXLDistance, p.AllowFurtherLoss)
			}},
		{compress.JPEGBaseline, "JPEG Baseline", true, EncoderParamJPEGQuality,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEGBaseline(ctx, p.JPEGQuality, p.JPEGChroma422, p.AllowFurtherLoss)
			}},
		{compress.JPEGExtended, "JPEG Extended", true, EncoderParamJPEGQuality,
			func(ctx context.Context, ds *Dataset, p EncoderParams) error {
				return ds.compressJPEGExtended(ctx, p.JPEGQuality, p.AllowFurtherLoss)
			}},
	}
}

// PixelEncoders returns every transfer syntax this library writes pixel data
// in, with its coder. The slice is a copy: changing it changes nothing here.
func PixelEncoders() []PixelEncoder {
	return append([]PixelEncoder(nil), pixelEncoders...)
}

// PixelEncoderFor returns the encoder of a transfer syntax, and false when
// this library does not write pixel data in it. A native syntax is not
// among them: it needs no coder, and the codec writes it. With false the
// encoder has the syntax as its UID and no coder, so that its EncodeInPlace
// returns ErrNoEncoder naming the syntax.
func PixelEncoderFor(syntax string) (PixelEncoder, bool) {
	for _, e := range pixelEncoders {
		if e.UID == syntax {
			return e, true
		}
	}
	return PixelEncoder{UID: syntax}, false
}
