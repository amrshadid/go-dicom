package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/tag"
)

// One transcoder for an instance, in place of one per caller.
//
// A send (network) re-encoded a data set for the context the peer accepted,
// and a retrieval re-encoded stored bytes for it, while a program that
// wanted the same for a file of its own had only the Compress…InPlace
// methods and DecompressInPlace, and the rules of which syntax may be made
// from which to work out again. The rules are here, and a send uses this
// function, so what a send does and what a program does cannot differ.

// TranscodeOptions says what loss Transcode may cause. All zero, which is
// what a caller that says nothing gives, allows none: a lossless syntax is
// coded, and a lossy one is refused with ErrLossyNotAllowed. Each lossy
// syntax is allowed by its own field, which is the amount of loss accepted.
type TranscodeOptions struct {
	// JPEGQuality, 1 to 100, allows JPEG Baseline and JPEG Extended, coded
	// at that quality. Both scale the same tables, so the number means the
	// same in either.
	JPEGQuality int
	// JPEGChroma422 has JPEG Baseline code a color image with its chroma
	// halved horizontally, as YBR_FULL_422. It allows nothing on its own.
	JPEGChroma422 bool
	// JPEGLSNear is NEAR of JPEG-LS Near-Lossless, the error allowed on each
	// sample. At 0 that syntax is coded losslessly, which it includes, and
	// needs nothing allowed.
	JPEGLSNear int
	// JPEG2000Rate allows lossy JPEG 2000 and lossy HTJ2K, coded to that
	// ratio or PSNR.
	JPEG2000Rate compress.JPEG2000Rate
	// JPEGXLDistance is the distance of JPEG XL (1.2.840.10008.1.2.4.112),
	// 0 to jpegxl.MaxDistance (Dataset.CompressJPEGXLInPlace). At 0, or
	// below 0.5, that syntax is coded losslessly, which it includes, and
	// needs nothing allowed.
	JPEGXLDistance float64
}

// encoderParams are the options as a coder takes them. AllowFurtherLoss
// stays false: Transcode never adds a second loss.
func (o TranscodeOptions) encoderParams() EncoderParams {
	return EncoderParams{
		JPEGQuality:    o.JPEGQuality,
		JPEGChroma422:  o.JPEGChroma422,
		JPEGLSNear:     o.JPEGLSNear,
		JPEG2000Rate:   o.JPEG2000Rate,
		JPEGXLDistance: o.JPEGXLDistance,
	}
}

// ErrLossyNotAllowed is what Transcode reports, through errors.Is, when the
// syntax asked for would lose detail and the options do not allow that loss,
// or when the pixel data has been through a lossy coding already, which is
// never followed by another. The lossy Compress…InPlace methods and
// PixelEncoder.EncodeInPlace report it for that second case too. The coder
// exists; the refusal is the caller's
// to lift, where it can be lifted, by setting the option. A syntax with no
// coder at all is ErrNoEncoder instead.
//
// network.ErrLossyNotAllowed is this same error, so a send refused for the
// same reason matches either.
var ErrLossyNotAllowed = errors.New("the transcode would code pixel data lossily, which is not allowed")

// lossyRefusal names the reason in its text and is ErrLossyNotAllowed to
// errors.Is.
type lossyRefusal struct{ reason string }

func (e lossyRefusal) Error() string        { return e.reason }
func (e lossyRefusal) Is(target error) bool { return target == ErrLossyNotAllowed }

// lossyReadSyntaxes are the syntaxes that may hold pixels coded with loss
// and that this library reads but does not write: JPEG XL JPEG
// Recompression (.111), which recompresses a lossy JPEG. The ones it
// writes are known from their coders.
var lossyReadSyntaxes = map[string]bool{
	compress.JPEGXLJPEGRecompression: true,
}

// isLossySyntax reports whether pixel data in syntax may have lost detail.
// JPEG-LS Near-Lossless counts: nothing in the data says NEAR was 0.
func isLossySyntax(syntax string) bool {
	if lossyReadSyntaxes[syntax] {
		return true
	}
	e, ok := PixelEncoderFor(syntax)
	return ok && e.Lossy
}

// tagLossyImageCompression is Lossy Image Compression (0028,2110).
var tagLossyImageCompression = tag.New(0x0028, 0x2110)

// hasBeenLossy reports whether the pixel data has been through a lossy
// coding: Lossy Image Compression (0028,2110) says "01", or the data set is
// held in a syntax that may lose detail.
func (ds *Dataset) hasBeenLossy() bool {
	if elem, ok := ds.Get(tagLossyImageCompression); ok {
		if v, err := extractStringValue(elem); err == nil && strings.TrimSpace(strings.TrimRight(v, "\x00")) == "01" {
			return true
		}
	}
	return isLossySyntax(ds.TransferSyntaxUID())
}

// refuseSecondLoss returns the refusal, ErrLossyNotAllowed to errors.Is,
// when the pixel data has been through a lossy coding already and is about to
// be coded lossily as name; prefix starts its text. Transcode and every lossy
// Compress…InPlace method ask it, so that none of them adds a second loss.
//
// allowed is EncoderParams.AllowFurtherLoss: the caller means the second
// loss, and nothing is refused.
func (ds *Dataset) refuseSecondLoss(prefix, name string, allowed bool) error {
	if allowed || !ds.hasBeenLossy() {
		return nil
	}
	return lossyRefusal{fmt.Sprintf("%s: the pixel data has been through a lossy "+
		"coding already, and is not coded again as %s, which would lose more", prefix, name)}
}

// Transcode returns a copy of the data set in targetSyntax, its pixel data
// decoded or coded as that syntax needs. ds itself is not changed.
//
// Every pair of syntaxes this library reads and writes is handled. Between
// two native syntaxes (Implicit VR Little Endian, Explicit VR Little and
// Big Endian, Deflated Explicit VR Little Endian) nothing in the data set
// changes but the syntax it records: values are held little endian whatever
// they were read from, and the writer, or the network's codec, encodes them
// in the syntax recorded. From an encapsulated syntax to a native one the
// pixel data is decoded. To an encapsulated syntax it is coded with the
// library's coder for it (PixelEncoderFor), decoded first when it is held
// encapsulated in another syntax. A data set with no pixel data only changes
// the syntax it records. A data set that records no syntax is taken to hold
// native pixel data.
//
// Lossy coding happens only when opts allows it (see TranscodeOptions), and
// never to pixel data that has been through a lossy coding already, which
// Lossy Image Compression (0028,2110) "01" or a lossy source syntax says:
// coding it again would add a second loss. Decoding lossy pixel data, or
// coding it again losslessly, is allowed; it keeps (0028,2110) "01", and
// pixel data decoded from a lossy syntax is given it, with the syntax's
// method, when the data set does not say so already
// (MarkLossyCompression).
//
// The errors, through errors.Is: ErrNoEncoder for a target syntax this
// library has no coder for, ErrUndecodedSyntax for pixel data held in a
// syntax it does not decode, and ErrLossyNotAllowed for a lossy coding not
// allowed. Anything else is a coder's or decoder's own failure.
//
// Transcode changes no UID. A lossy copy is a new image, though, and one
// that is to be stored or sent as an instance of its own should be given a
// new SOP Instance UID by the caller (PS3.3 C.7.6.1.1.5); the original's
// identity is kept here because a copy made to travel in another syntax,
// such as one sent over a presentation context, is the same instance.
func (ds *Dataset) Transcode(targetSyntax string, opts TranscodeOptions) (*Dataset, error) {
	return ds.TranscodeContext(context.Background(), targetSyntax, opts)
}

// TranscodeContext is Transcode under ctx, which can stop it: once ctx is
// done it returns ctx's error and no data set, and ds is untouched as it
// always is. The decode looks at ctx as DecompressInPlaceContext does, and
// the coding as PixelEncoder.EncodeInPlaceContext does: within a line, a
// code-block or a group of the frame being coded or decoded, whatever the
// codec.
func (ds *Dataset) TranscodeContext(ctx context.Context, targetSyntax string, opts TranscodeOptions) (*Dataset, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if targetSyntax == "" {
		return nil, fmt.Errorf("transcode: no target transfer syntax")
	}
	source := ds.TransferSyntaxUID()
	if source == targetSyntax {
		return ds.Clone(), nil
	}
	sourceEncapsulated := compress.IsEncapsulated(source)

	if !compress.IsEncapsulated(targetSyntax) {
		out := ds.Clone()
		if sourceEncapsulated {
			// DecompressInPlace, not the bytes alone: decoding changes the
			// layout as well. Samples come out by pixel, a 4:2:2 JPEG comes
			// out with chroma for every pixel, and a JPEG 2000 color
			// transform is undone.
			if err := out.DecompressInPlaceContext(ctx); err != nil {
				return nil, transcodeErr(ctx, fmt.Errorf("transcode: decoding the %s pixel data: %w", source, err))
			}
			ds.markLossySource(out, source)
		}
		out.SetTransferSyntaxUID(targetSyntax)
		return out, nil
	}

	encoder, ok := PixelEncoderFor(targetSyntax)
	if !ok {
		return nil, noEncoderError{targetSyntax}
	}
	params := opts.encoderParams()
	switch encoder.Param {
	case EncoderParamJPEGQuality:
		if params.JPEGQuality <= 0 {
			return nil, lossyRefusal{fmt.Sprintf("transcode: %s is lossy, and no JPEG quality "+
				"was given to allow it", encoder.Name)}
		}
	case EncoderParamJPEG2000Rate:
		if params.JPEG2000Rate == (compress.JPEG2000Rate{}) {
			return nil, lossyRefusal{fmt.Sprintf("transcode: %s loses detail, and no JPEG 2000 "+
				"rate was given to allow it", encoder.Name)}
		}
	}

	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); !ok {
		out := ds.Clone()
		out.SetTransferSyntaxUID(targetSyntax)
		return out, nil
	}
	if encoder.Loses(params) {
		if err := ds.refuseSecondLoss("transcode", encoder.Name, false); err != nil {
			return nil, err
		}
	}

	out := ds.Clone()
	if sourceEncapsulated {
		if err := out.DecompressInPlaceContext(ctx); err != nil {
			return nil, transcodeErr(ctx, fmt.Errorf("transcode: decoding the %s pixel data: %w", source, err))
		}
		ds.markLossySource(out, source)
	}
	if err := encoder.EncodeInPlaceContext(ctx, out, params); err != nil {
		return nil, transcodeErr(ctx, fmt.Errorf("transcode: coding the pixel data as %s: %w", encoder.Name, err))
	}
	return out, nil
}

// transcodeErr is err, or ctx's error when ctx is what ended the work.
func transcodeErr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}
