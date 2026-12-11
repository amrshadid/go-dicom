// Package compress provides compression and encapsulation handling for DICOM pixel data.
// Supports parsing and generating encapsulated pixel data with Basic Offset Tables,
// fragment extraction, multiple compression formats (JPEG, RLE, DEFLATE, etc.),
// and external decoder support for advanced formats.
package compress

import (
	"context"
	"io"
	"sync"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Type Definitions

// CompressionType represents the type of compression used in DICOM pixel data.
type CompressionType string

const (
	// UNCOMPRESSED represents uncompressed pixel data
	UNCOMPRESSED CompressionType = "UNCOMPRESSED"
	// DEFLATE represents DEFLATE (zlib) compression
	DEFLATE CompressionType = "DEFLATE"
	// DEFLATED_IMAGE_FRAME is Deflated Image Frame Compression: each frame
	// deflated by itself (RFC 1951, no zlib wrapper), where DEFLATE is the
	// whole data set of Deflated Explicit VR Little Endian.
	DEFLATED_IMAGE_FRAME CompressionType = "DEFLATED_IMAGE_FRAME"
	// RLE represents Run-Length Encoding compression
	RLE CompressionType = "RLE"
	// JPEG represents JPEG baseline compression (lossy)
	JPEG CompressionType = "JPEG"
	// JPEG_LOSSLESS represents JPEG lossless compression
	JPEG_LOSSLESS CompressionType = "JPEG_LOSSLESS"
	// JPEG_LS represents JPEG-LS compression
	JPEG_LS CompressionType = "JPEG_LS"
	// JPEG_2000 represents JPEG 2000 compression
	JPEG_2000 CompressionType = "JPEG_2000"
	// JPEG_XL is JPEG XL (ISO/IEC 18181), the codec of transfer syntaxes
	// 1.2.840.10008.1.2.4.110, .111 and .112 (PS3.5 8.2.15).
	JPEG_XL CompressionType = "JPEG_XL"
)

// Interfaces

// Decompressor is an interface for decompressing pixel data.
// Implementations should be thread-safe and reusable.
type Decompressor interface {
	// Decompress decompresses the given data and returns raw pixel data
	Decompress(data []byte) ([]byte, error)

	// CanDecompress checks if this decompressor can handle the given data
	CanDecompress(data []byte) bool
}

// FrameDecompressor is a Decompressor that can write a frame in the layout a
// data set describes rather than the one its codestream does.
//
// The two differ in the width of a sample. A codestream states its own
// precision, and Decompress packs one byte a sample at 8 bits or fewer and two
// above; a data set's Bits Allocated fixes the width independently of it, and
// nothing in T.81, T.87 or ISO/IEC 15444-1 makes the two agree. A frame coded at
// 8 bits inside an image of 16 bits allocated, unpacked by Decompress, is half
// the size the data set describes.
//
// DecompressFrame returns samples bitsAllocated bits wide, pixel-interleaved
// and little endian, and refuses a frame whose precision is wider than
// bitsAllocated rather than truncating it. bitsStored and pixelRepresentation
// are the data set's, for a decoder whose codestream can disagree with the
// data set about sign (JPEG 2000); the others ignore them.
//
// Every decoder of this package that a data set's pixel path uses satisfies
// it, and the path prefers it to Decompress for any registered decoder that
// does, a caller's own included.
type FrameDecompressor interface {
	Decompressor
	DecompressFrame(data []byte, bitsAllocated, bitsStored, pixelRepresentation int) ([]byte, error)
}

// Compressor is an interface for compressing pixel data.
// Implementations should be thread-safe and reusable.
type Compressor interface {
	// Compress compresses the given data
	Compress(data []byte) ([]byte, error)
}

// ContextDecompressor is a decoder that a context can stop. The dataset
// package checks for it with a type assertion, as it does for
// FrameDecompressor, and uses it when a call carries a context
// (Dataset.DecompressInPlaceContext, Dataset.TranscodeContext); a decoder
// without it is called as before, and only the frame boundaries are points
// at which such a call can stop.
//
// DecompressContext is Decompress, and once ctx is done it returns ctx's
// error (context.Canceled or context.DeadlineExceeded) instead of a frame.
// How often it looks is the decoder's: often enough that a large frame stops
// within milliseconds. Every bundled decoder implements it: RLE looks once a
// segment and a megabyte, JPEG-LS and JPEG Lossless once a line, JPEG 2000
// once a code-block, JPEG XL once a group. A decoder registered by the caller
// (GetExternalRegistry) is canceled only if it implements this.
type ContextDecompressor interface {
	DecompressContext(ctx context.Context, data []byte) ([]byte, error)
}

// ContextFrameDecompressor is FrameDecompressor that a context can stop, as
// ContextDecompressor is Decompressor. The dataset package prefers it to
// DecompressFrame when a call carries a context.
type ContextFrameDecompressor interface {
	DecompressFrameContext(ctx context.Context, data []byte, bitsAllocated, bitsStored, pixelRepresentation int) ([]byte, error)
}

// ContextCompressor is a coder that a context can stop: CompressContext is
// Compress, and once ctx is done it returns ctx's error instead of a frame.
// It is checked for with a type assertion, as ContextDecompressor is.
type ContextCompressor interface {
	CompressContext(ctx context.Context, data []byte) ([]byte, error)
}

// Encapsulation Types

// EncapsulatedData represents encapsulated (compressed) DICOM pixel data.
// This follows the DICOM encapsulation format with Basic Offset Table
// and fragment items.
type EncapsulatedData struct {
	// BasicOffsetTable contains byte offsets to the first fragment of each frame
	BasicOffsetTable []uint32

	// Fragments contains the compressed data fragments
	Fragments [][]byte

	// FragmentOffsets is where each fragment's item starts, counted from the
	// first fragment's item tag, which is how the Basic Offset Table counts
	// (PS3.5 A.4): every item's 8-byte header is in it. It is parallel to
	// Fragments, and empty when the fragments were not parsed from a value.
	FragmentOffsets []uint64

	// NumberOfFrames is the expected number of frames (from DICOM tag 0028,0008)
	NumberOfFrames int

	// ExtendedOffsetTable contains 64-bit offsets (optional, for large data)
	ExtendedOffsetTable []uint64

	// ExtendedOffsetTableLengths contains lengths of each frame (optional)
	ExtendedOffsetTableLengths []uint64

	// Endianness specifies byte order ("<" for little-endian, ">" for big-endian)
	Endianness string
}

// FragmentInfo holds metadata about a single fragment in encapsulated data.
type FragmentInfo struct {
	// Offset is the absolute byte position of the fragment's item tag
	Offset uint64

	// Length is the length of the fragment data (excluding tag and length fields)
	Length uint32

	// FrameIndex is the frame number this fragment belongs to (0-indexed)
	FrameIndex int
}

// FrameInfo holds metadata about a frame in encapsulated data.
type FrameInfo struct {
	// Index is the frame number (0-indexed)
	Index int

	// Offset is the byte position of the first fragment
	Offset uint64

	// Length is the total length of all fragments for this frame
	Length uint64

	// FragmentCount is the number of fragments that make up this frame
	FragmentCount int

	// Fragments contains references to the fragment data
	Fragments [][]byte
}

// Decompressor Registry

// DecompressorRegistry manages available decompressors for different compression types.
// It provides thread-safe registration and retrieval of decompressors.
type DecompressorRegistry struct {
	decompressors map[CompressionType]Decompressor
	mu            sync.RWMutex
}

// Compression Information

// CompressionInfo holds information about a compression method.
type CompressionInfo struct {
	// Type is the compression type identifier
	Type CompressionType

	// Name is the human-readable name
	Name string

	// IsLossless indicates if this is lossless compression
	IsLossless bool

	// IsSupported indicates if this compression is currently supported
	IsSupported bool

	// RequiresExternal indicates if external libraries are needed
	RequiresExternal bool

	// Description provides details about the compression method
	Description string
}

// Statistics

// Statistics holds compression/decompression statistics.
type Statistics struct {
	// OriginalSize is the size of the uncompressed data in bytes
	OriginalSize uint64

	// CompressedSize is the size of the compressed data in bytes
	CompressedSize uint64

	// CompressionRatio is the ratio of compressed to original size
	CompressionRatio float64

	// CompressionType is the type of compression used
	CompressionType CompressionType

	// CompressionTime is the time taken to compress (nanoseconds)
	CompressionTime int64

	// DecompressionTime is the time taken to decompress (nanoseconds)
	DecompressionTime int64
}

// Buffered Item (Internal)

// BufferedItem represents a buffered encapsulation item.
// This is used internally for lazy loading of encapsulated data.
// This exported type is provided for advanced users who need to work
// with buffered items directly; the buffer field is typically used internally
// by the EncapsulatedBuffer implementation.
type BufferedItem struct {
	// Buffer is the underlying io.ReadSeeker for the item data
	Buffer io.ReadSeeker
	// Length is the total length of the item including tag and padding
	Length uint32
	// Padding indicates if a padding byte is needed
	Padding bool
}

// Constants

const (
	// ItemTag is the DICOM item tag (FFFE,E000)
	// When written as bytes {0xFE, 0xFF, 0x00, 0xE0} and read as little-endian uint32
	ItemTag uint32 = 0xE000FFFE

	// SequenceDelimiterTag is the DICOM sequence delimiter tag (FFFE,E0DD)
	// When written as bytes {0xFE, 0xFF, 0xDD, 0xE0} and read as little-endian uint32
	SequenceDelimiterTag uint32 = 0xE0DDFFFE

	// JPEGEOIMarker is the JPEG End of Image marker (0xFF 0xD9)
	JPEGEOIMarker = "\xff\xd9"

	// DefaultEndianness is the default byte order for DICOM (little-endian)
	DefaultEndianness = "<"
)

// Error Types

// ErrorType represents different categories of compression errors.
type ErrorType int

const (
	// ErrorTypeUnknown represents an unknown error
	ErrorTypeUnknown ErrorType = iota

	// ErrorTypeInvalidData indicates invalid or corrupted input data
	ErrorTypeInvalidData

	// ErrorTypeUnsupportedCompression indicates unsupported compression format
	ErrorTypeUnsupportedCompression

	// ErrorTypeDecompressionFailed indicates decompression operation failed
	ErrorTypeDecompressionFailed

	// ErrorTypeCompressionFailed indicates compression operation failed
	ErrorTypeCompressionFailed

	// ErrorTypeInvalidEncapsulation indicates invalid encapsulation format
	ErrorTypeInvalidEncapsulation
)

// Compression Type Information Map

// compressionInfoMap provides detailed information about each compression type.
// This is used by GetCompressionInfo to return metadata about compression methods.
var compressionInfoMap = map[CompressionType]CompressionInfo{
	UNCOMPRESSED: {
		Type:             UNCOMPRESSED,
		Name:             "Uncompressed",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "No compression applied",
	},
	DEFLATE: {
		Type:             DEFLATE,
		Name:             "DEFLATE",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "DEFLATE compression (zlib)",
	},
	DEFLATED_IMAGE_FRAME: {
		Type:             DEFLATED_IMAGE_FRAME,
		Name:             "Deflated Image Frame",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "Each frame deflated by itself (RFC 1951)",
	},
	RLE: {
		Type:             RLE,
		Name:             "RLE",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "Run-Length Encoding",
	},
	JPEG: {
		Type:             JPEG,
		Name:             "JPEG",
		IsLossless:       false,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "JPEG Lossy compression (baseline)",
	},
	JPEG_LOSSLESS: {
		Type:             JPEG_LOSSLESS,
		Name:             "JPEG Lossless",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "JPEG Lossless compression",
	},
	JPEG_LS: {
		Type:             JPEG_LS,
		Name:             "JPEG-LS",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "JPEG-LS lossless and near-lossless compression",
	},
	JPEG_2000: {
		Type:             JPEG_2000,
		Name:             "JPEG 2000",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "JPEG 2000 compression, HTJ2K included",
	},
	// JPEG XL may be lossless (.110) or not (.112); IsLossless says what
	// the codec can be, as it does for JPEG 2000.
	JPEG_XL: {
		Type:             JPEG_XL,
		Name:             "JPEG XL",
		IsLossless:       true,
		IsSupported:      true,
		RequiresExternal: false,
		Description:      "JPEG XL compression; lossless (Modular) and lossy (VarDCT) frames are decoded",
	},
}

// GetCompressionInfo returns information about a compression type.
func GetCompressionInfo(compressionType CompressionType) CompressionInfo {
	if info, exists := compressionInfoMap[compressionType]; exists {
		return info
	}

	return CompressionInfo{
		Type:             compressionType,
		Name:             string(compressionType),
		IsLossless:       false,
		IsSupported:      false,
		RequiresExternal: true,
		Description:      "Unknown compression type",
	}
}

// stopped is err, or ctx's error in its place once ctx is done: a decode a
// cancel stopped part way fails on whatever it reached, and what the caller
// needs to hear is why it stopped.
func stopped(ctx context.Context, err error) error {
	if err != nil {
		if done := ctxcheck.Poll(ctx); done != nil {
			return done
		}
	}
	return err
}
