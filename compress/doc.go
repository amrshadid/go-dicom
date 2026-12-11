// Package compress provides comprehensive compression and encapsulation handling for DICOM pixel data.
//
// # Overview
//
// The compress package implements the DICOM PS3.5 standard for handling compressed and encapsulated
// pixel data. It supports multiple compression formats (JPEG, RLE, DEFLATE, JPEG-LS, JPEG 2000, JPEG XL, etc.)
// and provides efficient parsing, encoding, and decoding of encapsulated datasets.
//
// # Core Concepts
//
// ## Encapsulation Format
//
// DICOM encapsulation follows a strict format for storing compressed pixel data:
//
//	[Preamble (128 bytes)] [DICM] [File Meta] [Dataset] [Pixel Data]
//
// The Pixel Data (Tag 7FE0,0010) in encapsulated form contains:
//
//	[Basic Offset Table] [Item 1] [Item 2] ... [Item N] [Sequence Delimiter]
//
// Where:
//   - Basic Offset Table: Optional item with 32-bit offsets to each frame
//   - Items: Each item contains one compressed frame
//   - Sequence Delimiter: (FFFE,E0DD) marking end of sequence
//
// ### Basic Offset Table (BOT)
//
// The Basic Offset Table is the first item in encapsulated pixel data:
//   - Tag: (FFFE,E000)
//   - Length: Number of offsets × 4 bytes
//   - Content: 32-bit unsigned integer offsets from end of BOT to each frame
//   - Use Case: Random access to frames without parsing all previous frames
//
// ### Extended Offset Table
//
// For large datasets (>4GB), DICOM provides extended offset tables:
//   - Tag (7FE0,0001): Extended Offset Table (64-bit offsets)
//   - Tag (7FE0,0002): Extended Offset Table Lengths (64-bit frame lengths)
//   - Use Case: Same as BOT but supports 64-bit addressing
//
// # Main Functions
//
// ## Parsing Functions
//
// Parse encapsulated pixel data:
//
//	// Parse Basic Offset Table (32-bit offsets)
//	offsets, err := compress.ParseBasicOffsets(reader, "<")
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Parse extended offsets for large datasets
//	extOffsets, extLengths, err := compress.ParseExtendedOffsetTable(
//		offsetsData, lengthsData, "<",
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Parse all fragments
//	fragmentCount, offsets, err := compress.ParseFragments(reader, "<")
//	if err != nil {
//		log.Fatal(err)
//	}
//
// ## Fragment and Frame Generation
//
// Access encapsulated data efficiently:
//
//	// Sequential fragment access using channels: the fragments, then at
//	// most one error once they are done
//	fragments, errs := compress.GenerateFragments(reader, "<")
//	for fragment := range fragments {
//		fmt.Printf("Fragment length: %d\n", len(fragment))
//	}
//	if err := <-errs; err != nil {
//		log.Fatal(err)
//	}
//
// Frames, each the fragments that make it joined into one codestream, come
// from package encaps, which the rest of the library uses:
//
//	enc, err := encaps.NewParser(bytes.NewReader(pixelData), true).ParseEncapsulatedData()
//	if err != nil {
//		log.Fatal(err)
//	}
//	frames, err := encaps.Frames(enc, numberOfFrames)
//	if err != nil {
//		log.Fatal(err)
//	}
//	for _, frame := range frames {
//		fmt.Printf("Frame: %d bytes\n", len(frame))
//	}
//
// To reach one frame without holding all the pixel data, find the items and
// the frames' ranges in the file, and read only that frame's:
//
//	items, err := encaps.ItemRanges(file, valueOffset, valueLength)
//	if err != nil {
//		log.Fatal(err)
//	}
//	ranges, err := encaps.FrameRanges(file, items, extendedOffsets, numberOfFrames)
//	if err != nil {
//		log.Fatal(err)
//	}
//	joined := encaps.Join(file, ranges[frameIndex])
//	frame := make([]byte, joined.Size())
//	if _, err := joined.ReadAt(frame, 0); err != nil && err != io.EOF {
//		log.Fatal(err)
//	}
//
// GenerateFrames, GenerateFragmentedFrames and GetFrame, which did this here,
// are deprecated.
//
// ## Decompression
//
// Decompress pixel data using built-in decompressors:
//
//	// Create decompressor for DEFLATE
//	decompressor := compress.NewDeflateDecompressor()
//	pixels, err := decompressor.Decompress(compressedData, width, height, bitsPerPixel)
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Use decompressor registry for dynamic compression detection
//	registry := compress.NewDecompressorRegistry()
//	registry.Register("DEFLATE", compress.NewDeflateDecompressor())
//	registry.Register("RLE", compress.NewRLEDecompressor())
//	registry.Register("JPEG", compress.NewJPEGDecompressor())
//
//	decompressor, err := registry.Get("DEFLATE")
//	if err != nil {
//		log.Fatal(err)
//	}
//	pixels, err := decompressor.Decompress(data, width, height, bitsPerPixel)
//
// ## Compression
//
// Compress pixel data using built-in compressors:
//
//	// Create DEFLATE compressor
//	compressor := compress.NewDeflateCompressor(flate.DefaultCompression)
//	compressed, err := compressor.Compress(pixelData, metadata)
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Create RLE compressor
//	rleCompressor := compress.NewRLECompressor()
//	compressed, err := rleCompressor.Compress(pixelData, metadata)
//
// ## Encapsulation Generation
//
// Generate encapsulated pixel data:
//
//	// Create encapsulated buffer from compressed frames
//	frames := []io.ReadSeeker{bytes.NewReader(frame1), bytes.NewReader(frame2)}
//	buffer, err := compress.EncapsulateBuffer(frames, true) // include BOT
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Get encapsulated bytes
//	encapsulatedData, err := io.ReadAll(buffer)
//
//	// Generate encapsulated data with custom fragmentation
//	encapsulated, err := compress.EncapsulateFrames([][]byte{frame1, frame2}, 2, true) // 2 fragments per frame
//
// # Supported Compression Types
//
// ## Built-in Formats (Pure Go)
//
// These formats decode with no external dependency, CGO or otherwise:
//
//   - UNCOMPRESSED: Raw pixel data, no compression
//   - DEFLATE: DEFLATE/zlib (lossless, good compression ratio)
//   - RLE: Run-Length Encoding (lossless, suitable for simple patterns)
//   - JPEG: JPEG baseline and extended (lossy, for photographic images)
//   - JPEG_LOSSLESS: JPEG Lossless, .57 and .70, every predictor
//   - JPEG_LS: JPEG-LS, .80 and .81, lossless and near-lossless, with or
//     without restart intervals
//   - JPEG_2000: JPEG 2000, .90 and .91, both wavelets, tiled and layered,
//     and High-Throughput JPEG 2000, .201, .202 and .203
//   - JPEG_XL: JPEG XL, .110, .111 and .112, lossless (Modular) and lossy
//     (VarDCT) frames, layers, animations (the first frame shown) and
//     recompressed JPEG files, through package compress/jpegxl; the few
//     features it does not decode, and float samples, are refused with
//     ErrJPEGXLNotDecoded
//
// ## Substituting your own decoder
//
// Every codec here has a bundled decoder, so registering one is about
// substitution rather than filling a gap: a faster codec, a CGO binding, or one
// that accepts something this module refuses. Register it with
// ExternalDecoderRegistry.RegisterExternalDecoder and it takes precedence;
// CONFORMANCE.md section 8.1 says what the bundled decoders cover.
//
// GetImplementationGuide(compressionType) reports the current state of any of
// them, and GetExternalCompressionStatus reports which have a decoder.
//
// # Compression
//
// These syntaxes can be compressed *to*: RLE Lossless; JPEG-LS through
// EncodeJPEGLS — lossless — and EncodeJPEGLSNearLossless — every sample within
// the allowed error NEAR the caller gives — 2 to 16 bits, one scan per
// component; JPEG 2000 through EncodeJPEG2000Lossless and, lossy at a ratio or
// a PSNR, EncodeJPEG2000; High-Throughput JPEG 2000 through
// EncodeHTJ2KLossless — .201, or .202 in RPCL order — and, lossy at a ratio
// or a PSNR, EncodeHTJ2K; lossless JPEG (.57 and .70) through
// EncodeJPEGLossless — Process 14, 2 to 16 bits, one to four components in
// one scan, with Huffman tables built for each frame; JPEG Baseline through
// EncodeJPEGBaseline — lossy, 8 bits, one or three components at full
// resolution; JPEG Extended through EncodeJPEGExtended — lossy, 8 or 12
// bits, its Huffman tables built for each frame; Deflated Image Frame
// Compression through DeflateFrame — lossless, any image, a frame's native
// bytes deflated by themselves, which InflateFrame decodes, held to the
// frame's size; JPEG XL Lossless through EncodeJPEGXLLossless — Modular
// mode, a bare codestream, gray or RGB at 1 to 16 bits, the coder being
// jpegxl.EncodeLossless; and JPEG XL (.112) through EncodeJPEGXL — the same
// frame with each residual quantized at the caller's distance
// (jpegxl.EncodeLossy), lossless at distance 0. Decoding is broader than
// encoding, and a request to compress to any other syntax fails rather than
// producing bytes described as something they are not.
//
// How much error to accept belongs to the caller, so nothing here chooses a
// NEAR, a quality or a distance.
//
// JPEG-LS frames are coded and decoded with the default thresholds of T.87
// C.2.4.1.1, which are CharLS's since 2.1 and libjpeg's. dcmtk bundles an older
// CharLS whose defaults differ below 8 bits (losslessly at 6 and 7 bits, and at
// most NEAR values from 2 to 7 bits), so where they differ the encoder writes
// the thresholds in an LSE segment and dcmtk reads the frame. dcmtk's own frames
// at 6 and 7 bits are coded with its thresholds and refused here; the error
// names it.
//
// # Type Definitions
//
// ## Compression Types
//
// CompressionType identifies the compression method used:
//
//	type CompressionType string
//
//	const (
//		UNCOMPRESSED   CompressionType = "UNCOMPRESSED"
//		DEFLATE        CompressionType = "DEFLATE"
//		RLE            CompressionType = "RLE"
//		JPEG           CompressionType = "JPEG"
//		JPEG_LOSSLESS  CompressionType = "JPEG_LOSSLESS"
//		JPEG_LS        CompressionType = "JPEG_LS"
//		JPEG_2000      CompressionType = "JPEG_2000"
//	)
//
// ## EncapsulatedData
//
// Represents parsed encapsulated pixel data:
//
//	type EncapsulatedData struct {
//		BasicOffsetTable []uint32        // Frame offsets (32-bit)
//		Fragments        []*FragmentInfo // Parsed fragments
//		IsExtended       bool            // Uses 64-bit extended offsets
//		ExtendedOffsets  []uint64        // Frame offsets (64-bit)
//		ExtendedLengths  []uint64        // Frame lengths (64-bit)
//	}
//
// ## FragmentInfo
//
// Metadata about a single fragment:
//
//	type FragmentInfo struct {
//		Index  int      // Fragment index in sequence
//		Offset uint32   // Position in encapsulated data
//		Length uint32   // Fragment size in bytes
//		Data   []byte   // Fragment contents
//	}
//
// ## FrameInfo
//
// Metadata about a complete frame (possibly multiple fragments):
//
//	type FrameInfo struct {
//		Index     int          // Frame index (0-based)
//		Fragments []*FragmentInfo // Fragments in this frame
//		Data      []byte       // Combined frame data (all fragments)
//	}
//
// # Interfaces
//
// ## Decompressor Interface
//
// Implement this interface to create custom decompressors:
//
//	type Decompressor interface {
//		// Decompress decompresses pixel data
//		Decompress(data []byte) ([]byte, error)
//
//		// CanDecompress checks if this decompressor can handle the data
//		CanDecompress(data []byte) bool
//	}
//
// Decompress returns samples at the codestream's own width: one byte a sample
// at a precision of 8 or fewer, two above. A decoder that also satisfies
// FrameDecompressor writes them at the width a data set's Bits Allocated says
// instead, which is what a data set's pixel path asks for; every decoder here
// does. A frame coded at 8 bits in an image of 16 bits allocated is legal, and
// at its own width it is half the image.
//
//	type FrameDecompressor interface {
//		Decompressor
//		DecompressFrame(data []byte, bitsAllocated, bitsStored, pixelRepresentation int) ([]byte, error)
//	}
//
// A decoder that also satisfies FrameHeaderReader reads the size of a frame's
// image from its header without decoding it, and a data set's pixel path
// refuses a frame whose columns, rows or components are not its Columns, Rows
// and Samples per Pixel before decoding it (FrameHeader.Check, wrapping
// ErrFrameMismatch). Every decoder here with a size in its header does; RLE,
// which has none, is held to Rows times Columns by DecompressFrameOfSize. A
// frame of any other length than the data set's is refused after the decode
// whatever the decoder.
//
//	type FrameHeaderReader interface {
//		Decompressor
//		FrameHeader(data []byte) (FrameHeader, error)
//	}
//
// ## Stopping a decode or a coding
//
// A decoder that satisfies ContextFrameDecompressor or ContextDecompressor
// takes a context and returns its error, and no samples, once it is done;
// the dataset package hands it the context of the call, so a frame of a
// gigabyte stops within milliseconds when a request is canceled. Every
// bundled decoder is one, looking at the context at its own grain: before
// each line of JPEG-LS and JPEG Lossless, every 64 blocks of 12-bit JPEG,
// before each packet and code-block and every 64 lines of the wavelet
// transform of JPEG 2000 and HTJ2K, before each group of JPEG XL, every 64
// KiB of deflate, and once a segment and a megabyte of RLE. An 8-bit JPEG
// frame is decoded by image/jpeg, which takes no context, and is looked at
// before and after it: at most one frame runs on after a cancel.
//
// Each coder has a Context variant (EncodeJPEGLSContext,
// EncodeJPEG2000LosslessContext, DeflateFrameContext and the others) that
// looks at the context at the same grain, and every row of blocks of JPEG
// Baseline and Extended.
//
// ## Compressor Interface
//
// Implement this interface to create custom compressors:
//
//	type Compressor interface {
//		// Compress compresses pixel data
//		Compress(data []byte, metadata map[string]interface{}) ([]byte, error)
//	}
//
// # Registry Patterns
//
// ## DecompressorRegistry
//
// Thread-safe registry for managing decompressors:
//
//	registry := compress.NewDecompressorRegistry()
//
//	// Register custom decompressor
//	registry.Register("CUSTOM", myDecompressor)
//
//	// Retrieve decompressor
//	decomp, err := registry.Get("DEFLATE")
//
//	// List all registered types
//	types := registry.List()
//
//	// Use registry for decompression
//	data, err := registry.Decompress("JPEG", compressedData, width, height, bits)
//
// ## External Decoder Registry
//
// Holds the substitutable decoder for each of JPEG-LS, lossless JPEG, JPEG
// 2000 and JPEG XL. "External" is historical and does not mean CGO: all four
// are seeded with this package's own decoders, and none starts empty; a
// decoder registered for one of them replaces the seeded one.
//
//	// Get singleton external registry
//	extRegistry := compress.GetExternalRegistry()
//
//	// Check available external decoders
//	status := compress.GetExternalCompressionStatus()
//	compress.PrintExternalCompressionStatus()
//
//	// Get setup instructions
//	guide := compress.GetImplementationGuide("JPEG_2000")
//	fmt.Println(guide)
//
// # EncapsulatedBuffer
//
// Efficient lazy-loading buffer for encapsulated data:
//
//	// Create from multiple frames
//	frames := []io.ReadSeeker{bytes.NewReader(frame1), bytes.NewReader(frame2)}
//	buffer, err := compress.EncapsulateBuffer(frames, true) // include BOT
//
//	// Read sequentially
//	data := make([]byte, 1024)
//	n, err := buffer.Read(data)
//
//	// Seek for random access
//	buffer.Seek(1000, io.SeekStart)
//
//	// Access offset table
//	offsets := buffer.Offsets()
//	lengths := buffer.Lengths()
//
//	// Extended tables for large data: the buffer, with no Basic Offset
//	// Table, and the Extended Offset Table and its lengths
//	buffer, extOffsets, extLengths, err := compress.EncapsulateExtendedBuffer(frames)
//
// # Utility Functions
//
// The package provides helper functions for common operations:
//
//	// Wrap fragment with DICOM item tag
//	item := compress.ItemizeFragment(fragmentData, "<")
//
//	// Split frame into multiple fragments
//	fragments := compress.FragmentFrame(frameData, 3) // 3 fragments
//
//	// Split and itemize frame
//	itemizedFragments := compress.ItemizeFrame(frameData, 2, "<")
//
//	// Calculate compression statistics
//	ratio := compress.CalculateCompressionRatio(1000, 250) // 25%
//
//	// Validate encapsulated data format
//	err := compress.ValidateEncapsulatedData(data, "<")
//
//	// Pad data to even byte count
//	padded := compress.PadToEven(data)
//
// # Data Characteristics
//
// ## Transfer Syntax UIDs
//
// Common transfer syntax UIDs supported:
//   - 1.2.840.10008.1.2: Implicit VR Little Endian (uncompressed)
//   - 1.2.840.10008.1.2.1: Explicit VR Little Endian (uncompressed)
//   - 1.2.840.10008.1.2.2: Explicit VR Big Endian (uncompressed)
//   - 1.2.840.10008.1.2.5: RLE Lossless
//   - 1.2.840.10008.1.2.4.50: JPEG Baseline (Process 1)
//   - 1.2.840.10008.1.2.4.70: JPEG Lossless (Process 14)
//   - 1.2.840.10008.1.2.4.80: JPEG-LS Lossless
//   - 1.2.840.10008.1.2.4.81: JPEG-LS Lossy (Near-Lossless)
//   - 1.2.840.10008.1.2.4.90: JPEG 2000 Lossless
//   - 1.2.840.10008.1.2.4.91: JPEG 2000 Lossy
//   - 1.2.840.10008.1.2.8.1: Deflated Image Frame Compression
//
// # Thread Safety
//
// The following components are thread-safe:
//   - DecompressorRegistry: Protected by RWMutex
//   - ExternalDecoderRegistry: Protected by RWMutex
//   - EncapsulatedBuffer: Designed for concurrent reads
//
// The following are NOT thread-safe without external synchronization:
//   - Individual decompressor/compressor instances
//   - Encapsulation generation functions
//
// # Common Patterns
//
// ## Pattern 1: Decompress from DICOM File
//
// Read a DICOM file and decode its pixel data, whatever syntax it is in. The
// data set picks the decoder from its transfer syntax:
//
//	file, err := os.Open("medical.dcm")
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer file.Close()
//	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
//	if err != nil {
//		log.Fatal(err)
//	}
//	ds := df.GetDataset()
//
//	// The samples of every frame, pixel by pixel, little endian
//	pixels, err := ds.DecodedPixelData()
//
//	// Or the data set itself rewritten as native pixel data
//	err = ds.DecompressInPlace()
//
// ## Pattern 2: Generate Encapsulated Data
//
// Create encapsulated pixel data from raw pixel frames:
//
//	frames := [][]byte{frame1, frame2, frame3}
//	compressor := compress.NewDeflateCompressor(flate.DefaultCompression)
//
//	// Compress each frame
//	compressedFrames := [][]byte{}
//	for _, frame := range frames {
//		compressed, _ := compressor.Compress(frame, nil)
//		compressedFrames = append(compressedFrames, compressed)
//	}
//
//	// Generate encapsulated data
//	encapsulated := compress.EncapsulateFrames(compressedFrames, 1, true)
//
//	// Store in DICOM file
//	ds.Set(0x7FE00010, "OB", encapsulated)
//
// ## Pattern 3: Random Frame Access
//
// Access specific frames without parsing the entire dataset:
//
//	// Get frame 5 without reading frames 0-4
//	items, _ := encaps.ItemRanges(file, valueOffset, valueLength)
//	ranges, _ := encaps.FrameRanges(file, items, nil, 100)
//	joined := encaps.Join(file, ranges[5])
//	frame := make([]byte, joined.Size())
//	_, _ = joined.ReadAt(frame, 0)
//	pixels, _ := decompressor.Decompress(frame, width, height, bits)
//
// # Performance Characteristics
//
// ## Time Complexity
//   - ParseBasicOffsets: O(n) where n is number of frames
//   - GenerateFragments: O(1) per fragment (streaming)
//   - encaps.FrameRanges: O(1) per frame with an offset table, O(n) without
//   - Decompress: Varies by format (JPEG ~10-50ms, DEFLATE ~1-5ms)
//
// ## Space Complexity
//   - EncapsulatedBuffer: O(1) relative to data size (lazy-loading)
//   - Decompression: O(n) where n is frame size (in-memory)
//   - Frame Generation: O(1) buffer size (streaming)
//
// ## Compression Ratios (Typical)
//   - JPEG: 10:1 to 50:1 (lossy)
//   - JPEG-LS: 2:1 to 5:1 (lossless)
//   - RLE: 1:1 to 3:1 (lossless, data-dependent)
//   - DEFLATE: 2:1 to 5:1 (lossless)
//
// # Standards Compliance
//
// This package implements:
//   - DICOM PS3.5 (Data Structures and Encoding) - Encapsulation and compression
//   - DICOM PS3.3 (Information Object Definitions) - Extended offset tables
//   - RFC 1950 (zlib) - DEFLATE compression
//   - JPEG/JFIF standards - JPEG compression
//   - JPEG-LS standard - JPEG-LS compression
//   - JPEG 2000 standard - JPEG 2000 compression
//
// # Testing
//
// The package's tests cover encapsulation parsing, every decoder and coder
// (against pydicom's, dcmtk's and OpenJPEG's test files where those are
// installed), the utilities, concurrent access, and edge cases and error
// conditions.
//
// # Related Packages
//
//   - dataset: Working with DICOM datasets and elements
//   - dataelem: Data element handling and value representations
//   - tag: DICOM tag utilities and dictionary
//   - filereader: Reading DICOM files
//   - filewriter: Writing DICOM files
//
// # References
//
//   - DICOM Standard: https://www.dicomstandard.org/
//   - JPEG Standard: https://jpeg.org/
//   - zlib: https://www.zlib.net/
package compress
