// Copyright 2025 Go DICOM authors. See LICENSE file for details.
// Code generated and added for production integration.

package compress

import (
	"fmt"

	suid "github.com/amrshadid/go-dicom/uid"
)

// ========================================================================
// Transfer Syntax UID Constants
// ========================================================================

const (
	// Uncompressed transfer syntaxes
	ImplicitVRLittleEndian = "1.2.840.10008.1.2"
	ExplicitVRLittleEndian = "1.2.840.10008.1.2.1"
	ExplicitVRBigEndian    = "1.2.840.10008.1.2.2"
	// The deflated syntax is 1.2.840.10008.1.2.1.99, an extension of Explicit
	// VR Little Endian. This constant previously read 1.2.840.10008.1.2.4.1,
	// which is in the JPEG arc and is not a transfer syntax at all — so a real
	// deflated file fell through to "unknown transfer syntax" while a UID no
	// file carries mapped to DEFLATE.
	DeflatedExplicitVRLittleEnd = "1.2.840.10008.1.2.1.99"

	// Compressed transfer syntaxes
	RLELossless  = "1.2.840.10008.1.2.5"
	JPEGBaseline = "1.2.840.10008.1.2.4.50"
	JPEGExtended = "1.2.840.10008.1.2.4.51"
	// JPEGLosslessNonHierarch is Process 14 with any selection value, and
	// JPEGLossless is the same process fixed to selection value 1.
	//
	// This constant previously read 1.2.840.10008.1.2.4.71, which the standard
	// does not define at all, so a real Process 14 frame matched nothing and
	// fell through to UNCOMPRESSED — its compressed bytes handed back as though
	// they were pixels.
	JPEGLosslessNonHierarch = "1.2.840.10008.1.2.4.57"
	JPEGLossless            = "1.2.840.10008.1.2.4.70"
	JPEGLSLossless          = "1.2.840.10008.1.2.4.80"
	JPEGLSNearLossless      = "1.2.840.10008.1.2.4.81"
	JPEG2000Lossless        = "1.2.840.10008.1.2.4.90"
	JPEG2000Lossy           = "1.2.840.10008.1.2.4.91"
	// The two JPEG 2000 Part 2 Multi-component syntaxes (ISO/IEC 15444-2,
	// PS3.5 A.4.4): lossless, and lossless or lossy. Their codestreams may
	// carry Part 2's multiple component transformations (Annex J), which
	// the same decoder as .90 and .91 reads.
	JPEG2000Part2MCLossless = "1.2.840.10008.1.2.4.92"
	JPEG2000Part2MC         = "1.2.840.10008.1.2.4.93"
	// The three High-Throughput JPEG 2000 syntaxes (ISO/IEC 15444-15): lossless,
	// lossless in RPCL order, and lossless or lossy. They
	// carry JPEG 2000 codestreams whose code-blocks may be HT ones, so they
	// decode through the same decoder as .90 and .91.
	HTJ2KLossless     = "1.2.840.10008.1.2.4.201"
	HTJ2KLosslessRPCL = "1.2.840.10008.1.2.4.202"
	HTJ2K             = "1.2.840.10008.1.2.4.203"
	// The three JPEG XL syntaxes (PS3.5 8.2.15): lossless, the reversible
	// recompression of a JPEG, and any JPEG XL coding. All three decode
	// through one decoder; what a frame needs is in its codestream.
	JPEGXLLossless          = "1.2.840.10008.1.2.4.110"
	JPEGXLJPEGRecompression = "1.2.840.10008.1.2.4.111"
	JPEGXL                  = "1.2.840.10008.1.2.4.112"
	// DeflatedImageFrameCompression holds each frame's native bytes deflated
	// (RFC 1951) in a fragment of its own (PS3.5 8.2.16 and A.4.13). Unlike
	// Deflated Explicit VR Little Endian it compresses Pixel Data alone, and
	// the Pixel Data is encapsulated.
	DeflatedImageFrameCompression = "1.2.840.10008.1.2.8.1"
)

// ========================================================================
// Transfer Syntax to Compression Type Mapping
// ========================================================================

// TransferSyntaxToCompressionType maps DICOM transfer syntax UIDs to compression types
func TransferSyntaxToCompressionType(uid string) (CompressionType, error) {
	switch uid {
	case ImplicitVRLittleEndian, ExplicitVRLittleEndian, ExplicitVRBigEndian:
		return UNCOMPRESSED, nil
	case RLELossless:
		return RLE, nil
	case JPEGBaseline, JPEGExtended:
		return JPEG, nil
	case JPEGLossless, JPEGLosslessNonHierarch:
		return JPEG_LOSSLESS, nil
	case JPEGLSLossless, JPEGLSNearLossless:
		return JPEG_LS, nil
	case JPEG2000Lossless, JPEG2000Lossy, JPEG2000Part2MCLossless, JPEG2000Part2MC,
		HTJ2KLossless, HTJ2KLosslessRPCL, HTJ2K:
		return JPEG_2000, nil
	case JPEGXLLossless, JPEGXLJPEGRecompression, JPEGXL:
		return JPEG_XL, nil
	case DeflatedExplicitVRLittleEnd:
		return DEFLATE, nil
	case DeflatedImageFrameCompression:
		return DEFLATED_IMAGE_FRAME, nil
	default:
		return "", fmt.Errorf("unknown transfer syntax: %s", uid)
	}
}

// ========================================================================
// Helper Functions for Transfer Syntax Detection
// ========================================================================

// IsEncapsulated reports whether a transfer syntax carries Pixel Data as
// fragments rather than as native samples.
//
// It is not the same question as IsCompressed. Deflated Explicit VR Little
// Endian compresses the whole data set, and its Pixel Data is native. Asking
// IsCompressed sent the network transcoder looking for a pixel encoder for
// Deflated, so no image could be sent to a peer that chose it (#132).
//
// Everything outside the uncompressed syntaxes and Deflated is encapsulated.
// Listing those rather than the compressed ones means a syntax added to the
// standard later is treated as encapsulated, which is the safe direction:
// native bytes described as fragments would be caught by any round trip, while
// fragments described as native would not. An empty syntax is not encapsulated:
// nothing says it is.
//
// A transfer syntax of PS3.6 Table A-1 is answered from uid.TransferSyntaxFacts,
// the one table of what PS3.5 Annex A says. A UID that is not in it is
// encapsulated, for the reason above.
func IsEncapsulated(uid string) bool {
	if f, ok := suid.GetTransferSyntaxFacts(uid); ok {
		return f.Encapsulated
	}
	return uid != ""
}

// IsCompressed reports whether a transfer syntax compresses anything, the
// data set (Deflated) or the pixel data. Whether Pixel Data is fragments is
// IsEncapsulated.
//
// A transfer syntax of PS3.6 Table A-1 is answered from uid.TransferSyntaxFacts.
// A UID that is not in it is taken to be compressed: nothing says it is native.
func IsCompressed(uid string) bool {
	if f, ok := suid.GetTransferSyntaxFacts(uid); ok {
		return f.Compressed
	}
	return true
}

// GetCompressionType returns the compression type for the given transfer syntax
func GetCompressionType(uid string) CompressionType {
	switch uid {
	case RLELossless:
		return RLE
	case JPEGBaseline, JPEGExtended:
		return JPEG
	case JPEGLossless, JPEGLosslessNonHierarch:
		return JPEG_LOSSLESS
	case JPEGLSLossless, JPEGLSNearLossless:
		return JPEG_LS
	case JPEG2000Lossless, JPEG2000Lossy, JPEG2000Part2MCLossless, JPEG2000Part2MC,
		HTJ2KLossless, HTJ2KLosslessRPCL, HTJ2K:
		return JPEG_2000
	case JPEGXLLossless, JPEGXLJPEGRecompression, JPEGXL:
		return JPEG_XL
	case DeflatedExplicitVRLittleEnd:
		return DEFLATE
	case DeflatedImageFrameCompression:
		return DEFLATED_IMAGE_FRAME
	default:
		return UNCOMPRESSED
	}
}
