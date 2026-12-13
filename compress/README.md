# Compress

Compression, decompression, and encapsulation handling for DICOM pixel data. Supports JPEG, RLE, DEFLATE, JPEG-LS, JPEG 2000 (Part 1, Part 2 multi-component and HTJ2K) and JPEG XL (lossless and lossy frames, in subpackage `jpegxl`) via built-in and external codecs.

## Quick Start

```go
import "github.com/amrshadid/go-dicom/compress"

// Decompress pixel data
registry := compress.NewDecompressorRegistry()
decompressed, err := registry.Decompress(compress.DEFLATE, compressedData)

// Encapsulate compressed frames
frames := [][]byte{frame1, frame2, frame3}
encapsulated, err := compress.EncapsulateFrames(frames, 1, true)

// Extract frames from encapsulated data: package encaps
// (import "github.com/amrshadid/go-dicom/encaps")
enc, err := encaps.NewParser(bytes.NewReader(pixelData), true).ParseEncapsulatedData()
frames, err := encaps.Frames(enc, numberOfFrames)

// Get compression info
info := compress.GetCompressionInfo(compress.JPEG_LS)
```

## API Reference

```go
type CompressionType string // UNCOMPRESSED, DEFLATE, RLE, JPEG, JPEG_LOSSLESS, JPEG_LS, JPEG_2000

type Decompressor interface {
    Decompress(data []byte) ([]byte, error)
    CanDecompress(data []byte) bool
}

// Satisfied by every bundled decoder: samples at the width Bits Allocated says,
// whatever precision the codestream states; a wider precision is refused.
type FrameDecompressor interface {
    Decompressor
    DecompressFrame(data []byte, bitsAllocated, bitsStored, pixelRepresentation int) ([]byte, error)
}

// Satisfied by the JPEG, JPEG Lossless, JPEG-LS and JPEG 2000 decoders: the
// frame's columns, rows, components and precision read from its header, without
// decoding it. A data set's pixel path refuses a frame that is not its image
// (FrameHeader.Check, ErrFrameMismatch) before decoding it; RLE, which has no
// size of its own, is held to Rows x Columns by DecompressFrameOfSize.
type FrameHeaderReader interface {
    Decompressor
    FrameHeader(data []byte) (FrameHeader, error)
}

type Compressor interface {
    Compress(data []byte) ([]byte, error)
}

func NewDecompressorRegistry() *DecompressorRegistry
func ParseBasicOffsets(buffer, endianness) ([]uint32, error)
func ParseFragments(buffer, endianness) (int, []int64, error)
func EncapsulateFrames(frames [][]byte, fragmentsPerFrame int, withOffsets bool) ([]byte, error)
func FragmentFrame(frameData []byte, numFragments int) ([][]byte, error)
func NewEncapsulatedBuffer(readers []io.ReadSeeker, includeOffsets bool) (*EncapsulatedBuffer, error)
func GetCompressionInfo(ct CompressionType) CompressionInfo
```

Frames are split by package `encaps`: `encaps.Frames` on parsed data, or
`encaps.ItemRanges`, `FrameRanges` and `Join` to read one frame from a file
without holding the rest. `GenerateFrames`, `GenerateFragmentedFrames` and
`GetFrame`, which did this here, are deprecated.

## References

- [DICOM PS3.5 Annex A.4](https://dicom.nema.org/medical/dicom/current/output/html/part05.html) - Transfer Syntaxes for Encapsulation
- DICOM PS3.5 Annex G-J - RLE, JPEG, JPEG-LS, JPEG 2000 Transfer Syntaxes
- DICOM PS3.5 8.2.15 and A.4.12 - JPEG XL Transfer Syntaxes (ISO/IEC 18181-1 and -2)
