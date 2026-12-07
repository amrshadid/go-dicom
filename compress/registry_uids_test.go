package compress_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/uid"
)

// The transfer syntax constants of this package are untyped string constants
// and stay so: they are exported, and a caller may use one as a case of a
// switch or in a constant expression, which a value computed from the uid
// registry could not be. This holds each to the registry, by the keyword the
// standard gives the syntax, so a mistyped UID (the deflated and Process 14
// constants once were) fails here and not in a file.
func TestTransferSyntaxConstantsAreTheRegistrys(t *testing.T) {
	for keyword, value := range map[string]string{
		"ImplicitVRLittleEndian":         compress.ImplicitVRLittleEndian,
		"ExplicitVRLittleEndian":         compress.ExplicitVRLittleEndian,
		"ExplicitVRBigEndian":            compress.ExplicitVRBigEndian,
		"DeflatedExplicitVRLittleEndian": compress.DeflatedExplicitVRLittleEnd,
		"RLELossless":                    compress.RLELossless,
		"JPEGBaseline8Bit":               compress.JPEGBaseline,
		"JPEGExtended12Bit":              compress.JPEGExtended,
		"JPEGLossless":                   compress.JPEGLosslessNonHierarch,
		"JPEGLosslessSV1":                compress.JPEGLossless,
		"JPEGLSLossless":                 compress.JPEGLSLossless,
		"JPEGLSNearLossless":             compress.JPEGLSNearLossless,
		"JPEG2000Lossless":               compress.JPEG2000Lossless,
		"JPEG2000":                       compress.JPEG2000Lossy,
		"JPEG2000MCLossless":             compress.JPEG2000Part2MCLossless,
		"JPEG2000MC":                     compress.JPEG2000Part2MC,
		"HTJ2KLossless":                  compress.HTJ2KLossless,
		"HTJ2KLosslessRPCL":              compress.HTJ2KLosslessRPCL,
		"HTJ2K":                          compress.HTJ2K,
		"JPEGXLLossless":                 compress.JPEGXLLossless,
		"JPEGXLJPEGRecompression":        compress.JPEGXLJPEGRecompression,
		"JPEGXL":                         compress.JPEGXL,
		"DeflatedImageFrameCompression":  compress.DeflatedImageFrameCompression,
	} {
		info := uid.GetUIDInfo(value)
		if info == nil || info.Type != "TransferSyntax" {
			t.Errorf("%s: %q is not a transfer syntax of the registry", keyword, value)
			continue
		}
		if info.Keyword != keyword {
			t.Errorf("%q is %s in the registry, and the constant is meant for %s", value, info.Keyword, keyword)
		}
	}
}
