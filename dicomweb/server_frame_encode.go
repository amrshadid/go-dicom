package dicomweb

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// A frame encoded on request (PS3.18 8.7.3.3.2): when a request names a
// compressed media type, or a transfer syntax of one, that the instance is
// not stored in, the frame is encoded into it with the library's own coders,
// the ones compress and a send use, on a data set holding that frame alone.
//
// A media type named without a syntax gets the default Table 8.7.3-5 gives
// it, and every default is lossless. A lossy syntax is used only when the
// request names it; how much is lost is the server's, in FrameEncoding,
// since PS3.18 gives a request no way to say.

// mediaDefault is the transfer syntax Table 8.7.3-5 marks as the default of
// each compressed media type.
var mediaDefault = map[string]string{
	"image/jpeg": compress.JPEGLossless,
	"image/jls":  compress.JPEGLSLossless,
	"image/jp2":  compress.JPEG2000Lossless,
	"image/jpx":  compress.JPEG2000Part2MCLossless,
	"image/jphc": compress.HTJ2KLossless,
	// JPEG XL Lossless is written by the Modular encoder in compress/jpegxl.
	"image/jxl": compress.JPEGXLLossless,
	mediaRLE:    compress.RLELossless,
}

// lossySyntaxes are the syntaxes that may lose detail. A frame stored in one
// is not encoded into another compressed syntax: the copy would carry a loss
// its syntax does not say, or add a second one. They are the lossy syntaxes
// of the library's table of coders, and the one it reads but does not
// write: JPEG XL JPEG Recompression (.111), which recompresses a lossy
// JPEG.
var lossySyntaxes = func() map[string]bool {
	lossy := map[string]bool{
		compress.JPEGXLJPEGRecompression: true,
	}
	for _, e := range dataset.PixelEncoders() {
		if e.Lossy {
			lossy[e.UID] = true
		}
	}
	return lossy
}()

// FrameEncoding is how much a frame encoded on request into a lossy syntax
// may lose. A request names the syntax; the amount is the server's.
type FrameEncoding struct {
	// JPEGQuality is the quality, 1 to 100, of a frame encoded as JPEG
	// Baseline or JPEG Extended.
	JPEGQuality int
	// JPEGLSNear is the error allowed each sample, NEAR of ITU-T T.87, of a
	// frame encoded as JPEG-LS Near-Lossless.
	JPEGLSNear int
	// JPEG2000Rate is the rate a frame encoded as lossy JPEG 2000 is to
	// meet.
	JPEG2000Rate compress.JPEG2000Rate
	// JPEGXLDistance is the distance, 0 to jpegxl.MaxDistance, of a frame
	// encoded as JPEG XL (1.2.840.10008.1.2.4.112); see
	// dataset.Dataset.CompressJPEGXLInPlace. Below 0.5 nothing is lost.
	JPEGXLDistance float64
}

// DefaultFrameEncoding is what a server loses when it is not told: JPEG at
// quality 90, the quality a rendered JPEG has here when the request gives
// none; JPEG-LS within 2 of each sample, dcmtk's dcmcjpls default; JPEG
// 2000 at a ratio of 10 to 1; and JPEG XL at distance 1, an 8-bit gray
// sample within 1 of its value.
var DefaultFrameEncoding = FrameEncoding{JPEGQuality: 90, JPEGLSNear: 2, JPEG2000Rate: compress.JPEG2000Rate{Ratio: 10}}

// The JPEG XL distance is set here, not in the declaration above, which is
// kept as released so that its text, part of the package's API, is the
// same.
func init() { DefaultFrameEncoding.JPEGXLDistance = 1 }

// WithFrameEncoding sets how much a frame encoded on request into a lossy
// syntax may lose, in place of DefaultFrameEncoding.
func WithFrameEncoding(encoding FrameEncoding) ServerOption {
	return func(server *Server) {
		server.encoding = encoding
	}
}

// frameEncoder is the coder a frame can be encoded into syntax with: the
// library's one table (dataset.PixelEncoderFor), the coders compress and a
// send use.
func frameEncoder(syntax string) (dataset.PixelEncoder, bool) {
	return dataset.PixelEncoderFor(syntax)
}

// encoderParams are what a lossy coder is asked with: the server's encoding.
func (e FrameEncoding) encoderParams() dataset.EncoderParams {
	return dataset.EncoderParams{JPEGQuality: e.JPEGQuality, JPEGLSNear: e.JPEGLSNear, JPEG2000Rate: e.JPEG2000Rate,
		JPEGXLDistance: e.JPEGXLDistance}
}

// tagLossyImageCompression is Lossy Image Compression (0028,2110), "01"
// when the pixels have been through a lossy coding at some time.
var tagLossyImageCompression = tag.New(0x0028, 0x2110)

// lossy reports whether the frames have been through a lossy coding.
func (f *frameSource) lossy() bool {
	return strings.TrimSpace(text(f.attributes, tagLossyImageCompression)) == "01"
}

// encodeTarget returns the syntax a want asks the frames to be encoded into,
// or the reason they cannot be, for frames held in the syntax stored, lossy
// when they have been through a lossy coding at some time.
func encodeTarget(want frameWant, stored string, lossy bool) (string, error) {
	target := want.syntax
	if target == "" {
		target = mediaDefault[want.media]
	}
	if target == "" {
		return "", fmt.Errorf("%s is not the media type of a transfer syntax this server encodes", want.media)
	}
	if frameMedia[target] != want.media {
		return "", fmt.Errorf("%s is not a transfer syntax of %s", target, want.media)
	}
	if _, ok := frameEncoder(target); !ok {
		return "", fmt.Errorf("this server does not encode %s", target)
	}
	if lossySyntaxes[stored] || lossy {
		return "", fmt.Errorf("the frames are held lossy, and are not encoded again into %s", target)
	}
	if compress.IsEncapsulated(stored) {
		if _, err := compress.TransferSyntaxToCompressionType(stored); err != nil {
			return "", fmt.Errorf("the frames are held in %s, which this server does not decode", stored)
		}
	}
	return target, nil
}

// encode returns frame n, counted from 1, encoded into syntax: the frame
// alone in a data set, decoded first when it is held compressed, given to
// the syntax's coder, and its one fragment taken out.
func (f *frameSource) encode(ctx context.Context, n int, syntax string, encoding FrameEncoding) ([]byte, error) {
	ds, err := f.alone(n)
	if err != nil {
		return nil, err
	}
	if compress.IsEncapsulated(ds.TransferSyntaxUID()) {
		if err := ds.DecompressInPlaceContext(ctx); err != nil {
			return nil, err
		}
	}
	// encodeTarget has found the coder; one that is not there refuses through
	// EncodeInPlace rather than being called.
	encoder, _ := frameEncoder(syntax)
	if err := encoder.EncodeInPlaceContext(ctx, ds, encoding.encoderParams()); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, refuse(http.StatusNotAcceptable, "frame %d cannot be encoded as %s: %v", n, syntax, err)
	}
	return ds.GetEncapsulatedFrame(0)
}
