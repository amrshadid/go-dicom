package network

import (
	"context"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
)

// transcodeOptions are what a sender has said of the loss it accepts, as
// dataset.Transcode takes them.
func (c NetworkConfig) transcodeOptions() dataset.TranscodeOptions {
	return dataset.TranscodeOptions{
		JPEGQuality: c.JPEGQuality, JPEGChroma422: c.JPEGChroma422, JPEGLSNear: c.JPEGLSNear,
		JPEG2000Rate: c.JPEG2000Rate, JPEGXLDistance: c.JPEGXLDistance,
	}
}

// transcodePixelData prepares a data set to be sent on a presentation context
// that negotiated targetSyntax, decompressing its pixel data if it has to.
//
// The problem it solves is quiet and serious. A data set read from a
// JPEG-compressed file carries encapsulated fragments in (7FE0,0010). Sent over
// a context that negotiated an uncompressed syntax, those bytes arrive labeled
// as pixels, and the receiver has no way to know they are not — it renders
// whatever they happen to look like. Nothing on either side reports a problem.
//
// So the rule is: never send compressed bytes described as uncompressed. Either
// they are decoded first, or the send fails. Failing is not the worse outcome
// here, because the alternative is an image that is wrong without looking wrong.
//
// What is decoded and coded, and what loss is allowed, is
// dataset.Dataset.Transcode's, the transcoder a program has for its own data
// sets, so a send and a program cannot come to differ. A send keeps the SOP
// Instance UID, lossy or not: the instance travels in another syntax and is
// still the one the caller holds. What is decided here is only when nothing
// needs doing, and how a refusal is worded for a sender.
//
// Returns the data set to encode, which is the original when nothing is
// needed and otherwise a copy: sending must not change the caller's data set,
// which would matter to a C-MOVE sending one instance to more than one
// destination.
func transcodePixelData(ctx context.Context, ds *dataset.Dataset, targetSyntax string, config NetworkConfig) (*dataset.Dataset, error) {
	if ds == nil {
		return ds, nil
	}

	source := ds.TransferSyntaxUID()
	if source == "" || source == targetSyntax {
		// Nothing recorded, or nothing to change. A data set assembled in memory
		// has no syntax of its own and is encoded in whatever was negotiated.
		return ds, nil
	}

	// Encapsulated, not compressed: Deflated compresses the data set and leaves
	// Pixel Data native, so it needs no pixel encoder or decoder (#132).
	if !compress.IsEncapsulated(source) && !compress.IsEncapsulated(targetSyntax) {
		// Both native: the codec handles byte order and deflating on its own, so
		// the data set travels as it is.
		return ds, nil
	}

	out, err := ds.TranscodeContext(ctx, targetSyntax, config.transcodeOptions())
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, dataset.ErrNoEncoder):
		// A send that cannot be satisfied fails rather than putting bytes on
		// the wire described as something they are not, which the receiver
		// could not detect.
		return nil, &sendRefusal{kind: dataset.ErrNoEncoder, reason: fmt.Sprintf("cannot encode pixel data as %s: this library writes "+
			"RLE Lossless (%s), JPEG-LS Lossless (%s), JPEG-LS Near-Lossless (%s), "+
			"JPEG 2000 Lossless (%s), HTJ2K Lossless (%s, %s), JPEG Lossless (%s, %s), JPEG XL Lossless (%s), JPEG XL (%s) and "+
			"Deflated Image Frame Compression (%s), and "+
			"JPEG Baseline (%s) and JPEG Extended (%s) when NetworkConfig.JPEGQuality is set, and "+
			"JPEG 2000 (%s) and HTJ2K (%s) when NetworkConfig.JPEG2000Rate is",
			targetSyntax, RLELosslessUID, JPEGLSLosslessUID, JPEGLSNearLosslessUID,
			JPEG2000LosslessUID, HTJ2KLosslessUID, HTJ2KLosslessRPCLUID, JPEGLosslessProcess14UID,
			JPEGLosslessSV1UID, JPEGXLLosslessUID, JPEGXLUID, DeflatedImageFrameCompressionUID, JPEGBaselineUID, JPEGExtendedUID,
			JPEG2000UID, HTJ2KUID)}
	case errors.Is(err, ErrLossyNotAllowed):
		// Lossy, so only for a sender that has said how much loss it accepts:
		// that decision is not one to make while transcoding. ErrLossyNotAllowed
		// is dataset.ErrLossyNotAllowed, so the error matches as it is.
		return nil, fmt.Errorf("cannot encode pixel data as %s: %w; nothing is sent lossy unasked: "+
			"NetworkConfig.JPEGQuality allows JPEG Baseline and JPEG Extended, NetworkConfig.JPEG2000Rate "+
			"lossy JPEG 2000 and HTJ2K, NetworkConfig.JPEGXLDistance lossy JPEG XL, and pixel data coded lossily once is never coded so again",
			targetSyntax, err)
	case compress.IsEncapsulated(targetSyntax):
		return nil, fmt.Errorf("cannot encode a %s instance as %s: %w", source, targetSyntax, err)
	default:
		// Transcode decodes with DecompressInPlace, not the bytes alone:
		// decoding changes the layout as well. Sent still described as
		// stored, a 4:2:2 image was read by the receiver two bytes a pixel
		// where it held three, and the send reported success (#246).
		return nil, fmt.Errorf("cannot send a %s instance over a context that negotiated %s: "+
			"its pixel data has to be decoded first and %w", source, targetSyntax, err)
	}
}
