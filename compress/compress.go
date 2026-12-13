package compress

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
	"github.com/amrshadid/go-dicom/internal/inflate"
)

// Parsing Encapsulated Data

// ParseBasicOffsets parses the Basic Offset Table from encapsulated pixel data.
// Returns the list of frame offsets from the Basic Offset Table.
//
// The Basic Offset Table is the first item in encapsulated pixel data and contains
// 32-bit unsigned integer offsets to each frame, measured from the end of the table.
//
// Reference: DICOM PS3.5 Section A.4
func ParseBasicOffsets(buffer io.ReadSeeker, endianness string) ([]uint32, error) {
	tagBytes := make([]byte, 4)
	if _, err := buffer.Read(tagBytes); err != nil {
		return nil, fmt.Errorf("failed to read Basic Offset Table tag: %w", err)
	}

	var tag uint32
	if endianness == "<" {
		tag = binary.LittleEndian.Uint32(tagBytes)
	} else {
		tag = binary.BigEndian.Uint32(tagBytes)
	}

	if tag != ItemTag {
		return nil, fmt.Errorf("expected tag (FFFE,E000), found 0x%08X", tag)
	}

	lengthBytes := make([]byte, 4)
	if _, err := buffer.Read(lengthBytes); err != nil {
		return nil, fmt.Errorf("failed to read Basic Offset Table length: %w", err)
	}

	var length uint32
	if endianness == "<" {
		length = binary.LittleEndian.Uint32(lengthBytes)
	} else {
		length = binary.BigEndian.Uint32(lengthBytes)
	}

	if length%4 != 0 {
		return nil, fmt.Errorf("basic offset table length (%d) is not a multiple of 4", length)
	}

	if length == 0 {
		return []uint32{}, nil
	}

	numOffsets := length / 4
	offsets := make([]uint32, numOffsets)

	for i := uint32(0); i < numOffsets; i++ {
		offsetBytes := make([]byte, 4)
		if _, err := buffer.Read(offsetBytes); err != nil {
			return nil, fmt.Errorf("failed to read offset %d: %w", i, err)
		}

		if endianness == "<" {
			offsets[i] = binary.LittleEndian.Uint32(offsetBytes)
		} else {
			offsets[i] = binary.BigEndian.Uint32(offsetBytes)
		}
	}

	return offsets, nil
}

// ParseExtendedOffsetTable parses the Extended Offset Table from raw bytes.
//
// The Extended Offset Table is used for large multi-frame datasets (>4GB) where
// 32-bit offsets are insufficient. It contains 64-bit offsets and lengths.
//
// This function expects the raw data from DICOM tags:
//   - (7FE0,0001) Extended Offset Table: byte offsets (64-bit)
//   - (7FE0,0002) Extended Offset Table Lengths: frame lengths (64-bit)
//
// Reference: DICOM PS3.3 Section C.7.6.3.1.8
func ParseExtendedOffsetTable(
	offsetsData []byte,
	lengthsData []byte,
	endianness string,
) ([]uint64, []uint64, error) {
	if len(offsetsData)%8 != 0 {
		return nil, nil, fmt.Errorf("extended offset table data length (%d) is not a multiple of 8", len(offsetsData))
	}
	if len(lengthsData)%8 != 0 {
		return nil, nil, fmt.Errorf("extended offset table lengths data length (%d) is not a multiple of 8", len(lengthsData))
	}

	numOffsets := len(offsetsData) / 8
	numLengths := len(lengthsData) / 8

	if numOffsets != numLengths {
		return nil, nil, fmt.Errorf("extended offset table mismatch: %d offsets but %d lengths", numOffsets, numLengths)
	}

	offsets := make([]uint64, numOffsets)
	for i := 0; i < numOffsets; i++ {
		offsetBytes := offsetsData[i*8 : (i+1)*8]
		if endianness == "<" {
			offsets[i] = binary.LittleEndian.Uint64(offsetBytes)
		} else {
			offsets[i] = binary.BigEndian.Uint64(offsetBytes)
		}
	}

	lengths := make([]uint64, numLengths)
	for i := 0; i < numLengths; i++ {
		lengthBytes := lengthsData[i*8 : (i+1)*8]
		if endianness == "<" {
			lengths[i] = binary.LittleEndian.Uint64(lengthBytes)
		} else {
			lengths[i] = binary.BigEndian.Uint64(lengthBytes)
		}
	}

	return offsets, lengths, nil
}

// ParseFragments returns the number of fragments and their offsets in the buffer.
//
// This scans through the encapsulated data starting after the Basic Offset Table
// to find all fragment items and their positions.
//
// Reference: DICOM PS3.5 Section A.4
func ParseFragments(buffer io.ReadSeeker, endianness string) (int, []uint64, error) {
	startOffset, err := buffer.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get current position: %w", err)
	}

	numFragments := 0
	var fragmentOffsets []uint64

	for {
		currentPos, err := buffer.Seek(0, io.SeekCurrent)
		if err != nil {
			return 0, nil, fmt.Errorf("failed to get position: %w", err)
		}

		tagBytes := make([]byte, 4)
		n, err := buffer.Read(tagBytes)
		if err == io.EOF || n != 4 {
			break
		}
		if err != nil {
			return 0, nil, fmt.Errorf("failed to read tag at offset %d: %w", currentPos, err)
		}

		var tag uint32
		if endianness == "<" {
			tag = binary.LittleEndian.Uint32(tagBytes)
		} else {
			tag = binary.BigEndian.Uint32(tagBytes)
		}

		if tag == SequenceDelimiterTag {
			break
		}

		if tag != ItemTag {
			return 0, nil, fmt.Errorf("unexpected tag 0x%08X at offset %d", tag, currentPos)
		}

		lengthBytes := make([]byte, 4)
		if _, err := buffer.Read(lengthBytes); err != nil {
			return 0, nil, fmt.Errorf("failed to read length at offset %d: %w", currentPos+4, err)
		}

		var length uint32
		if endianness == "<" {
			length = binary.LittleEndian.Uint32(lengthBytes)
		} else {
			length = binary.BigEndian.Uint32(lengthBytes)
		}

		if length == 0xFFFFFFFF {
			return 0, nil, fmt.Errorf("undefined item length at offset %d", currentPos+4)
		}

		numFragments++
		fragmentOffsets = append(fragmentOffsets, uint64(currentPos))

		if _, err := buffer.Seek(int64(length), io.SeekCurrent); err != nil {
			return 0, nil, fmt.Errorf("failed to skip fragment data: %w", err)
		}
	}

	if _, err := buffer.Seek(startOffset, io.SeekStart); err != nil {
		return 0, nil, fmt.Errorf("failed to reset buffer position: %w", err)
	}

	return numFragments, fragmentOffsets, nil
}

// GenerateFragments yields frame fragments from the encapsulated pixel data.
//
// This is a generator-style function that reads fragments sequentially from the buffer.
//
// Reference: DICOM PS3.5 Section A.4
func GenerateFragments(buffer io.Reader, endianness string) (<-chan []byte, <-chan error) {
	fragments := make(chan []byte)
	errors := make(chan error, 1)

	go func() {
		defer close(fragments)
		defer close(errors)

		for {
			tagBytes := make([]byte, 4)
			n, err := buffer.Read(tagBytes)
			if err == io.EOF || n != 4 {
				return
			}
			if err != nil {
				errors <- fmt.Errorf("failed to read tag: %w", err)
				return
			}

			var tag uint32
			if endianness == "<" {
				tag = binary.LittleEndian.Uint32(tagBytes)
			} else {
				tag = binary.BigEndian.Uint32(tagBytes)
			}

			if tag == SequenceDelimiterTag {
				return
			}

			if tag != ItemTag {
				errors <- fmt.Errorf("unexpected tag 0x%08X", tag)
				return
			}

			lengthBytes := make([]byte, 4)
			if _, err := buffer.Read(lengthBytes); err != nil {
				errors <- fmt.Errorf("failed to read length: %w", err)
				return
			}

			var length uint32
			if endianness == "<" {
				length = binary.LittleEndian.Uint32(lengthBytes)
			} else {
				length = binary.BigEndian.Uint32(lengthBytes)
			}

			if length == 0xFFFFFFFF {
				errors <- fmt.Errorf("undefined item length")
				return
			}

			fragmentData := make([]byte, length)
			if _, err := io.ReadFull(buffer, fragmentData); err != nil {
				errors <- fmt.Errorf("failed to read fragment data: %w", err)
				return
			}

			fragments <- fragmentData
		}
	}()

	return fragments, errors
}

// GenerateFragmentedFrames yields fragmented frames from encapsulated pixel data.
//
// This function returns frames where each frame consists of one or more fragments.
// It handles multiple encapsulation scenarios based on the Basic Offset Table
// and number of frames.
//
// Parameters:
//   - buffer: Reader containing encapsulated pixel data starting at BOT
//   - numberOfFrames: Expected number of frames (from DICOM tag 0028,0008)
//   - endianness: Byte order ("<" for little-endian, ">" for big-endian)
//
// Returns: Two channels - one for FrameInfo and one for errors
//
// Reference: DICOM PS3.5 Section A.4
//
// Deprecated: the rest of the library splits frames with package encaps,
// which applies the same rules and returns the frames as a slice rather than
// on channels. Use encaps.Frames on the EncapsulatedData of
// encaps.NewParser; or, to reach a frame without holding all the pixel data,
// encaps.ItemRanges, encaps.FrameRanges (which also reads the Extended
// Offset Table) and encaps.Join.
func GenerateFragmentedFrames(
	buffer io.ReadSeeker,
	numberOfFrames int,
	endianness string,
) (<-chan *FrameInfo, <-chan error) {
	frames := make(chan *FrameInfo)
	errors := make(chan error, 1)

	go func() {
		defer close(frames)
		defer close(errors)

		basicOffsets, err := ParseBasicOffsets(buffer, endianness)
		if err != nil {
			errors <- fmt.Errorf("failed to parse Basic Offset Table: %w", err)
			return
		}

		numFragments, fragmentOffsets, err := ParseFragments(buffer, endianness)
		if err != nil {
			errors <- fmt.Errorf("failed to parse fragments: %w", err)
			return
		}

		fragmentsChan, fragmentErrors := GenerateFragments(buffer, endianness)

		var allFragments [][]byte
		for fragment := range fragmentsChan {
			allFragments = append(allFragments, fragment)
		}
		if err := <-fragmentErrors; err != nil {
			errors <- err
			return
		}

		if len(basicOffsets) > 0 {
			generateFramesFromBOT(allFragments, basicOffsets, fragmentOffsets, frames)
		} else if numFragments == 1 {
			frames <- &FrameInfo{
				Index:         0,
				Offset:        fragmentOffsets[0],
				FragmentCount: 1,
				Fragments:     [][]byte{allFragments[0]},
				Length:        uint64(len(allFragments[0])),
			}
		} else if numberOfFrames == 0 {
			errors <- fmt.Errorf("number of frames required when BOT is empty and multiple fragments exist")
			return
		} else if numFragments == numberOfFrames {
			for i, fragment := range allFragments {
				frames <- &FrameInfo{
					Index:         i,
					Offset:        fragmentOffsets[i],
					FragmentCount: 1,
					Fragments:     [][]byte{fragment},
					Length:        uint64(len(fragment)),
				}
			}
		} else if numberOfFrames == 1 {
			totalLength := uint64(0)
			for _, frag := range allFragments {
				totalLength += uint64(len(frag))
			}
			frames <- &FrameInfo{
				Index:         0,
				Offset:        fragmentOffsets[0],
				FragmentCount: len(allFragments),
				Fragments:     allFragments,
				Length:        totalLength,
			}
		} else if numFragments > numberOfFrames {
			generateFramesFromJPEGMarkers(allFragments, fragmentOffsets, numberOfFrames, frames)
		} else {
			errors <- fmt.Errorf("insufficient fragments (%d) for frames (%d)", numFragments, numberOfFrames)
		}
	}()

	return frames, errors
}

// generateFramesFromBOT uses the Basic Offset Table to split fragments into frames
func generateFramesFromBOT(
	fragments [][]byte,
	basicOffsets []uint32,
	fragmentOffsets []uint64,
	frames chan<- *FrameInfo,
) {
	currentFragIdx := 0
	currentOffset := uint64(0)

	for frameIdx := 0; frameIdx < len(basicOffsets); frameIdx++ {
		frameFragments := [][]byte{}
		frameLength := uint64(0)
		frameStartOffset := fragmentOffsets[currentFragIdx]

		var nextBoundary uint64
		if frameIdx < len(basicOffsets)-1 {
			nextBoundary = uint64(basicOffsets[frameIdx+1])
		} else {
			nextBoundary = ^uint64(0)
		}

		for currentFragIdx < len(fragments) && currentOffset < nextBoundary {
			frameFragments = append(frameFragments, fragments[currentFragIdx])
			frameLength += uint64(len(fragments[currentFragIdx]))
			currentOffset += uint64(len(fragments[currentFragIdx])) + 8
			currentFragIdx++
		}

		frames <- &FrameInfo{
			Index:         frameIdx,
			Offset:        frameStartOffset,
			FragmentCount: len(frameFragments),
			Fragments:     frameFragments,
			Length:        frameLength,
		}
	}
}

// generateFramesFromJPEGMarkers uses JPEG EOI markers to split fragments into frames
func generateFramesFromJPEGMarkers(
	fragments [][]byte,
	fragmentOffsets []uint64,
	numberOfFrames int,
	frames chan<- *FrameInfo,
) {
	frameIdx := 0
	currentFragments := [][]byte{}
	frameStartOffset := fragmentOffsets[0]
	frameLength := uint64(0)

	for fragIdx, fragment := range fragments {
		currentFragments = append(currentFragments, fragment)
		frameLength += uint64(len(fragment))

		if len(fragment) >= 2 {
			hasEOI := false
			searchStart := len(fragment) - 10
			if searchStart < 0 {
				searchStart = 0
			}
			for i := searchStart; i < len(fragment)-1; i++ {
				if fragment[i] == 0xFF && fragment[i+1] == 0xD9 {
					hasEOI = true
					break
				}
			}

			if hasEOI {
				frames <- &FrameInfo{
					Index:         frameIdx,
					Offset:        frameStartOffset,
					FragmentCount: len(currentFragments),
					Fragments:     currentFragments,
					Length:        frameLength,
				}

				frameIdx++
				currentFragments = [][]byte{}
				frameLength = 0
				if fragIdx+1 < len(fragmentOffsets) {
					frameStartOffset = fragmentOffsets[fragIdx+1]
				}

				if frameIdx >= numberOfFrames {
					return
				}
			}
		}
	}

	if len(currentFragments) > 0 && frameIdx < numberOfFrames {
		frames <- &FrameInfo{
			Index:         frameIdx,
			Offset:        frameStartOffset,
			FragmentCount: len(currentFragments),
			Fragments:     currentFragments,
			Length:        frameLength,
		}
	}
}

// GenerateFrames yields complete frames from encapsulated pixel data.
//
// This is a convenience function that joins fragmented frames into complete
// byte arrays, making it easier to process frames without worrying about
// fragment boundaries.
//
// Parameters:
//   - buffer: Reader containing encapsulated pixel data starting at BOT
//   - numberOfFrames: Expected number of frames (from DICOM tag 0028,0008)
//   - endianness: Byte order ("<" for little-endian, ">" for big-endian)
//
// Returns: Two channels - one for complete frame data and one for errors
//
// Reference: DICOM PS3.5 Section A.4
//
// Deprecated: the rest of the library splits frames with package encaps,
// which applies the same rules and returns the frames as a slice rather than
// on channels. Use encaps.Frames on the EncapsulatedData of
// encaps.NewParser; or, to reach a frame without holding all the pixel data,
// encaps.ItemRanges, encaps.FrameRanges (which also reads the Extended
// Offset Table) and encaps.Join.
func GenerateFrames(
	buffer io.ReadSeeker,
	numberOfFrames int,
	endianness string,
) (<-chan []byte, <-chan error) {
	frames := make(chan []byte)
	errors := make(chan error, 1)

	go func() {
		defer close(frames)
		defer close(errors)

		fragmentedFrames, fragErrors := GenerateFragmentedFrames(buffer, numberOfFrames, endianness)

		for frameInfo := range fragmentedFrames {
			// Join all fragments into a single byte array
			var completeFrame []byte
			for _, fragment := range frameInfo.Fragments {
				completeFrame = append(completeFrame, fragment...)
			}
			frames <- completeFrame
		}

		if err := <-fragErrors; err != nil {
			errors <- err
		}
	}()

	return frames, errors
}

// GetFrame extracts a single frame by index from encapsulated pixel data.
//
// This function provides random access to frames, allowing you to extract
// a specific frame without processing all previous frames. It's more efficient
// than iterating through GenerateFrames when you only need one frame.
//
// Parameters:
//   - buffer: ReadSeeker containing encapsulated pixel data starting at BOT
//   - index: Zero-based frame index to extract
//   - numberOfFrames: Total expected number of frames (from DICOM tag 0028,0008)
//   - endianness: Byte order ("<" for little-endian, ">" for big-endian)
//
// Returns: Complete frame data as bytes
//
// Reference: DICOM PS3.5 Section A.4
//
// Deprecated: the rest of the library splits frames with package encaps,
// which applies the same rules and returns the frames as a slice rather than
// on channels. Use encaps.Frames on the EncapsulatedData of
// encaps.NewParser; or, to reach a frame without holding all the pixel data,
// encaps.ItemRanges, encaps.FrameRanges (which also reads the Extended
// Offset Table) and encaps.Join.
func GetFrame(
	buffer io.ReadSeeker,
	index int,
	numberOfFrames int,
	endianness string,
) ([]byte, error) {
	if index < 0 {
		return nil, fmt.Errorf("frame index must be non-negative, got %d", index)
	}

	startPosition, err := buffer.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("failed to get starting position: %w", err)
	}

	basicOffsets, err := ParseBasicOffsets(buffer, endianness)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Basic Offset Table: %w", err)
	}

	numFragments, fragmentOffsets, err := ParseFragments(buffer, endianness)
	if err != nil {
		return nil, fmt.Errorf("failed to parse fragments: %w", err)
	}

	if _, err := buffer.Seek(startPosition, io.SeekStart); err != nil {
		return nil, fmt.Errorf("failed to reset buffer: %w", err)
	}
	if _, err := ParseBasicOffsets(buffer, endianness); err != nil {
		return nil, fmt.Errorf("failed to parse basic offsets: %w", err)
	}

	if len(basicOffsets) > 0 {
		return getFrameFromBOT(buffer, index, basicOffsets, endianness)
	} else if numFragments == 1 {
		if index != 0 {
			return nil, fmt.Errorf("only frame 0 exists, requested index %d", index)
		}
		fragmentsChan, errorsChan := GenerateFragments(buffer, endianness)
		frame := <-fragmentsChan
		if err := <-errorsChan; err != nil {
			return nil, err
		}
		return frame, nil
	} else if numberOfFrames == 0 {
		return nil, fmt.Errorf("number of frames required when BOT is empty")
	} else if numFragments == numberOfFrames {
		if index >= numFragments {
			return nil, fmt.Errorf("frame index %d out of range (0-%d)", index, numFragments-1)
		}
		return getFrameByFragmentIndex(buffer, index, fragmentOffsets, endianness)
	} else if numberOfFrames == 1 {
		if index != 0 {
			return nil, fmt.Errorf("only frame 0 exists, requested index %d", index)
		}
		return getAllFragmentsAsFrame(buffer, endianness)
	} else {
		return getFrameViaGenerator(buffer, index, numberOfFrames, startPosition, endianness)
	}
}

// getFrameFromBOT uses the Basic Offset Table for direct frame access
func getFrameFromBOT(
	buffer io.ReadSeeker,
	index int,
	basicOffsets []uint32,
	endianness string,
) ([]byte, error) {
	if index >= len(basicOffsets) {
		return nil, fmt.Errorf("frame index %d out of range (0-%d)", index, len(basicOffsets)-1)
	}

	// Seek to frame offset
	offset := int64(basicOffsets[index])
	if _, err := buffer.Seek(offset, io.SeekCurrent); err != nil {
		return nil, fmt.Errorf("failed to seek to frame %d: %w", index, err)
	}

	// Determine frame length
	var frameLength int64
	if index < len(basicOffsets)-1 {
		frameLength = int64(basicOffsets[index+1] - basicOffsets[index])
	} else {
		frameLength = -1 // Read until sequence delimiter for last frame
	}

	// Read fragments for this frame
	var frameData []byte
	fragmentsChan, errorsChan := GenerateFragments(buffer, endianness)

	if frameLength > 0 {
		// Known length - read specific amount
		bytesRead := int64(0)
		for fragment := range fragmentsChan {
			if bytesRead < frameLength {
				frameData = append(frameData, fragment...)
				bytesRead += int64(len(fragment)) + 8 // +8 for item tag/length
			}
			// Continue consuming the channel even after we have enough data
			// to avoid blocking the generator goroutine
		}
	} else {
		// Unknown length - read all remaining fragments
		for fragment := range fragmentsChan {
			frameData = append(frameData, fragment...)
		}
	}

	if err := <-errorsChan; err != nil {
		return nil, err
	}

	return frameData, nil
}

// getFrameByFragmentIndex gets a frame when there's 1:1 fragment-to-frame mapping
func getFrameByFragmentIndex(
	buffer io.ReadSeeker,
	index int,
	fragmentOffsets []uint64,
	endianness string,
) ([]byte, error) {
	// Seek to the specific fragment
	if _, err := buffer.Seek(int64(fragmentOffsets[index]), io.SeekStart); err != nil {
		return nil, fmt.Errorf("failed to seek to fragment %d: %w", index, err)
	}

	fragmentsChan, errorsChan := GenerateFragments(buffer, endianness)
	frame := <-fragmentsChan
	if err := <-errorsChan; err != nil {
		return nil, err
	}

	return frame, nil
}

// getAllFragmentsAsFrame reads all fragments and joins them into one frame
func getAllFragmentsAsFrame(buffer io.ReadSeeker, endianness string) ([]byte, error) {
	var frameData []byte
	fragmentsChan, errorsChan := GenerateFragments(buffer, endianness)

	for fragment := range fragmentsChan {
		frameData = append(frameData, fragment...)
	}

	if err := <-errorsChan; err != nil {
		return nil, err
	}

	return frameData, nil
}

// getFrameViaGenerator uses the generator as a fallback (less efficient)
func getFrameViaGenerator(
	buffer io.ReadSeeker,
	index int,
	numberOfFrames int,
	startPosition int64,
	endianness string,
) ([]byte, error) {
	// Reset buffer to start
	if _, err := buffer.Seek(startPosition, io.SeekStart); err != nil {
		return nil, fmt.Errorf("failed to reset buffer: %w", err)
	}

	framesChan, errorsChan := GenerateFrames(buffer, numberOfFrames, endianness)

	// Iterate to the desired frame
	frameIdx := 0
	for frame := range framesChan {
		if frameIdx == index {
			return frame, nil
		}
		frameIdx++
	}

	if err := <-errorsChan; err != nil {
		return nil, err
	}

	return nil, fmt.Errorf("frame index %d not found", index)
}

// Decompressor Implementations

// DeflateDecompressor handles DEFLATE (zlib) decompression.
type DeflateDecompressor struct {
	mu sync.RWMutex
}

// MaxDecompressedSize bounds how large decompressed output may become.
//
// DEFLATE reaches ratios above 1000:1 on repetitive input, so a few kilobytes
// of crafted data can expand without limit — a decompression bomb. SECURITY.md
// warns callers about this for compressed transfer syntaxes from untrusted
// sources; this constant is what makes that warning enforceable rather than
// advisory. 256 MiB is far above any legitimate DICOM pixel data while keeping
// a hostile input cheap to reject.
const MaxDecompressedSize int64 = 256 << 20

// NewDeflateDecompressor creates a new DEFLATE decompressor.
func NewDeflateDecompressor() *DeflateDecompressor {
	return &DeflateDecompressor{}
}

// Decompress decompresses DEFLATE-compressed data.
func (d *DeflateDecompressor) Decompress(data []byte) ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if len(data) == 0 {
		return nil, fmt.Errorf("empty data for DEFLATE decompression")
	}

	reader := bytes.NewReader(data)
	zlibReader, err := zlib.NewReader(reader)
	if err != nil {
		return nil, fmt.Errorf("failed to create zlib reader: %w", err)
	}
	defer zlibReader.Close()

	// Read one byte past the limit: if that byte materializes, the input
	// expands beyond what is allowed and the rest is not worth decompressing.
	limited := io.LimitReader(zlibReader, MaxDecompressedSize+1)
	decompressed, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("failed to decompress DEFLATE data: %w", err)
	}
	if int64(len(decompressed)) > MaxDecompressedSize {
		return nil, fmt.Errorf(
			"DEFLATE data expands beyond the %d byte limit; refusing to continue "+
				"(input was %d bytes, a ratio of at least %d:1)",
			MaxDecompressedSize, len(data), MaxDecompressedSize/int64(max(len(data), 1)))
	}

	return decompressed, nil
}

// CanDecompress checks if data looks like DEFLATE.
func (d *DeflateDecompressor) CanDecompress(data []byte) bool {
	if len(data) < 2 {
		return false
	}
	// DEFLATE data starts with 0x78
	return data[0] == 0x78
}

// RLEDecompressor handles RLE (Run-Length Encoding) decompression.
type RLEDecompressor struct {
	mu sync.RWMutex
}

// NewRLEDecompressor creates a new RLE decompressor.
func NewRLEDecompressor() *RLEDecompressor {
	return &RLEDecompressor{}
}

// RLEHeaderSize is the fixed size of the RLE segment header that begins every
// RLE-compressed frame (PS3.5 §G.5): a segment count followed by 15 offsets.
const RLEHeaderSize = 64

// MaxRLESegments is the number of segment offsets the header can hold.
const MaxRLESegments = 15

// Decompress decompresses one RLE-compressed frame, inferring its layout from
// the segment count in the header.
//
// A frame is not a single byte stream. It begins with a 64-byte header
// (PS3.5 §G.5) naming up to 15 independently encoded segments, and each sample
// of each pixel is split across one segment per byte, most significant first.
// Reassembling the pixels means decoding every segment and interleaving them.
//
// An earlier version did none of that: it PackBits-decoded the whole fragment,
// header included, treating the offsets as control bytes. For MR_small_RLE.dcm
// that produced 8736 bytes where 8192 is correct, and the content was not
// pixels at any offset.
//
// The layout is inferred because this method's signature carries no image
// metadata. Segment count is samples per pixel times bytes per sample, so 1 and
// 2 are single-sample 8- and 16-bit, and 3 and 6 are three-sample. Callers that
// know the real values should use DecompressFrame, which does not guess.
func (d *RLEDecompressor) Decompress(data []byte) ([]byte, error) {
	return d.DecompressContext(context.Background(), data)
}

// DecompressContext is Decompress under ctx, which can stop it: once ctx is
// done it returns ctx's error. It looks once a segment and once a megabyte
// decoded (ContextDecompressor).
func (d *RLEDecompressor) DecompressContext(ctx context.Context, data []byte) ([]byte, error) {
	// Empty in, empty out. A zero-length frame is not valid RLE, but callers
	// iterating frames should not have to special-case an absent one.
	if len(data) == 0 {
		return []byte{}, nil
	}

	offsets, err := parseRLEHeader(data)
	if err != nil {
		return nil, err
	}

	var samplesPerPixel, bitsAllocated int
	switch len(offsets) {
	case 1:
		samplesPerPixel, bitsAllocated = 1, 8
	case 2:
		samplesPerPixel, bitsAllocated = 1, 16
	case 3:
		samplesPerPixel, bitsAllocated = 3, 8
	case 4:
		samplesPerPixel, bitsAllocated = 1, 32
	case 6:
		samplesPerPixel, bitsAllocated = 3, 16
	default:
		return nil, fmt.Errorf("rle: cannot infer image layout from %d segments; use DecompressFrame",
			len(offsets))
	}

	return d.DecompressFrameOfSizeContext(ctx, data, samplesPerPixel, bitsAllocated, 0)
}

// DecompressFrame decompresses one RLE-compressed frame with the layout stated
// rather than inferred.
//
// The returned bytes are little endian and pixel-interleaved (planar
// configuration 0): for color data the samples of a pixel are adjacent, and
// for multi-byte samples the least significant byte comes first. RLE stores the
// opposite of both — one planar segment per byte position, most significant
// first — so the reassembly reverses the byte order within each sample.
//
// The frame is as many pixels as its segments hold; DecompressFrameOfSize
// holds it to the number of pixels a data set says it has.
func (d *RLEDecompressor) DecompressFrame(data []byte, samplesPerPixel, bitsAllocated int) ([]byte, error) {
	return d.DecompressFrameOfSize(data, samplesPerPixel, bitsAllocated, 0)
}

// DecompressFrameOfSize is DecompressFrame for a frame of a known number of
// pixels, Rows times Columns. A pixels of 0 or less is not known.
//
// An RLE frame states no size of its own (PS3.5 G.3): its header says only how
// many segments follow, which DecompressFrame already holds to the samples and
// bytes of a pixel. What says the size is each segment's length, one byte for
// every pixel, so each must decode to exactly pixels bytes; one that decodes to
// more is refused when it passes the number, without decoding the rest of it,
// which bounds what a frame costs by the image the data set describes and not
// by what its runs expand to. The refusal wraps ErrFrameMismatch.
//
// One byte more is accepted when pixels is odd, and dropped. G.3.1 pads each
// segment to an even length, and an encoder that pads with a literal run rather
// than after the last one leaves a segment that decodes one byte long; pydicom
// accepts it with a warning.
//
// A frame of the right number of pixels in another shape (64x64 for 32x128)
// cannot be told from the right one: nothing in RLE says where a row ends.
func (d *RLEDecompressor) DecompressFrameOfSize(data []byte, samplesPerPixel, bitsAllocated, pixels int) ([]byte, error) {
	return d.DecompressFrameOfSizeContext(context.Background(), data, samplesPerPixel, bitsAllocated, pixels)
}

// DecompressFrameOfSizeContext is DecompressFrameOfSize under ctx, which can
// stop it: once ctx is done it returns ctx's error. It looks before each
// segment, and once a megabyte decoded within one, so a frame of a
// gigabyte in one segment stops as soon as one of many does.
func (d *RLEDecompressor) DecompressFrameOfSizeContext(ctx context.Context, data []byte, samplesPerPixel, bitsAllocated, pixels int) ([]byte, error) {
	check := ctxcheck.New(ctx)
	d.mu.RLock()
	defer d.mu.RUnlock()

	if samplesPerPixel < 1 {
		return nil, fmt.Errorf("rle: samples per pixel must be at least 1, got %d", samplesPerPixel)
	}
	if bitsAllocated < 8 || bitsAllocated%8 != 0 {
		return nil, fmt.Errorf("rle: bits allocated must be a positive multiple of 8, got %d", bitsAllocated)
	}
	bytesPerSample := bitsAllocated / 8

	offsets, err := parseRLEHeader(data)
	if err != nil {
		return nil, err
	}

	wantSegments := samplesPerPixel * bytesPerSample
	if len(offsets) != wantSegments {
		return nil, fmt.Errorf("rle: header declares %d segments but %d samples of %d bits need %d",
			len(offsets), samplesPerPixel, bitsAllocated, wantSegments)
	}

	// Decode every segment first: each holds one byte position of one sample
	// for every pixel, so they must all be the same length.
	segments := make([][]byte, len(offsets))
	pixelCount := -1
	limit := 0
	if pixels > 0 {
		limit = pixels + pixels%2
	}
	for i, off := range offsets {
		// The offsets are 32 bits of the file's choosing. Compared as ints
		// they are negative on a 32-bit platform once past 2^31, and a
		// negative offset is not past the end of anything (#258).
		start, end := int64(off), int64(len(data))
		if i+1 < len(offsets) {
			end = int64(offsets[i+1])
		}
		if start > int64(len(data)) || end > int64(len(data)) || start > end {
			return nil, fmt.Errorf("rle: segment %d spans [%d,%d) outside a %d byte frame",
				i, start, end, len(data))
		}

		if err := check.Now(); err != nil {
			return nil, err
		}
		segment, err := decodeRLESegment(check, data[start:end], limit)
		if check.Err() != nil {
			return nil, check.Err()
		}
		if errors.Is(err, errRLESegmentTooLong) {
			return nil, fmt.Errorf("%w: its RLE segment %d holds more than %d bytes, one a pixel, "+
				"and Rows times Columns is %d", ErrFrameMismatch, i, limit, pixels)
		}
		if err != nil {
			return nil, fmt.Errorf("rle: segment %d: %w", i, err)
		}
		if pixels > 0 {
			if len(segment) < pixels {
				return nil, fmt.Errorf("%w: its RLE segment %d holds %d bytes, one a pixel, "+
					"and Rows times Columns is %d", ErrFrameMismatch, i, len(segment), pixels)
			}
			segment = segment[:pixels]
		}
		if pixelCount == -1 {
			pixelCount = len(segment)
		} else if len(segment) != pixelCount {
			return nil, fmt.Errorf("rle: segment %d decoded to %d bytes, segment 0 gave %d; "+
				"every segment holds one byte per pixel and they must agree",
				i, len(segment), pixelCount)
		}
		segments[i] = segment
	}

	out := make([]byte, pixelCount*wantSegments)
	for sample := 0; sample < samplesPerPixel; sample++ {
		for b := 0; b < bytesPerSample; b++ {
			segment := segments[sample*bytesPerSample+b]

			// Segments run most significant byte first; the output is little
			// endian, so segment b lands at the mirrored position.
			dst := sample*bytesPerSample + (bytesPerSample - 1 - b)
			stride := samplesPerPixel * bytesPerSample
			for p := 0; p < pixelCount; p++ {
				out[p*stride+dst] = segment[p]
			}
		}
	}

	return out, nil
}

// parseRLEHeader reads the segment offsets from an RLE frame header.
//
// The header states how many segments follow and where each begins, as offsets
// from the start of the frame. Trailing offsets beyond the declared count are
// reserved and must be ignored rather than treated as segments.
func parseRLEHeader(data []byte) ([]uint32, error) {
	if len(data) < RLEHeaderSize {
		return nil, fmt.Errorf("rle: frame is %d bytes, too short for the %d byte segment header",
			len(data), RLEHeaderSize)
	}

	count := binary.LittleEndian.Uint32(data[0:4])
	if count == 0 || count > MaxRLESegments {
		return nil, fmt.Errorf("rle: header declares %d segments, which is outside 1..%d",
			count, MaxRLESegments)
	}

	offsets := make([]uint32, count)
	for i := range offsets {
		off := binary.LittleEndian.Uint32(data[4+i*4 : 8+i*4])
		if off < RLEHeaderSize || int64(off) > int64(len(data)) {
			return nil, fmt.Errorf("rle: segment %d starts at %d, outside the frame body [%d,%d]",
				i, off, RLEHeaderSize, len(data))
		}
		if i > 0 && off < offsets[i-1] {
			return nil, fmt.Errorf("rle: segment %d starts at %d, before segment %d at %d",
				i, off, i-1, offsets[i-1])
		}
		offsets[i] = off
	}
	return offsets, nil
}

// decodeRLESegment expands one PackBits-encoded segment (PS3.5 §G.3).
//
//   - 0x00-0x7F: the next N+1 bytes are literal
//   - 0x80:      no-op
//   - 0x81-0xFF: repeat the next byte 257-N times
//
// A run cut short by the end of the segment ends the segment rather than
// failing. PS3.5 §G.3.2 requires every segment to occupy an even number of
// bytes, so encoders append a pad byte after the last complete run — and a pad
// byte is indistinguishable from a control byte that begins a run. In
// MR_small_RLE.dcm the encoded data ends at byte 1883 having produced exactly
// the expected 4096 bytes, and the 1884th is a 0x00 pad that reads as the start
// of a one-byte literal run with nothing to follow it. Treating that as
// corruption rejects a conformant file.
//
// Genuine corruption is still caught, by the caller: every segment carries one
// byte per pixel, so DecompressFrame requires them all to decode to the same
// length. A segment truncated anywhere but the pad byte comes out short.
//
// A limit above 0 is the most bytes the segment may decode to: past it the
// decode stops with errRLESegmentTooLong, and the output is allocated at the
// limit, which a segment of the right size fills exactly.
//
// A check that is not nil is looked at once a megabyte decoded; when it
// finds its context done the decode stops, and the caller returns its error.
func decodeRLESegment(check *ctxcheck.Check, data []byte, limit int) ([]byte, error) {
	var result []byte
	if limit > 0 {
		result = make([]byte, 0, limit)
	}
	look := ctxcheck.Bytes

	for i := 0; i < len(data); {
		control := data[i]
		i++

		switch {
		case control <= 0x7F:
			n := int(control) + 1
			if i+n > len(data) {
				return result, nil
			}
			result = append(result, data[i:i+n]...)
			i += n

		case control == 0x80:
			// No-op.

		default:
			if i >= len(data) {
				return result, nil
			}
			n := 257 - int(control)
			for j := 0; j < n; j++ {
				result = append(result, data[i])
			}
			i++
		}
		if limit > 0 && len(result) > limit {
			return nil, errRLESegmentTooLong
		}
		if check != nil && len(result) >= look {
			if err := check.Now(); err != nil {
				return nil, err
			}
			look += ctxcheck.Bytes
		}
	}

	return result, nil
}

// errRLESegmentTooLong is decodeRLESegment's refusal of a segment that decodes
// to more bytes than its limit.
var errRLESegmentTooLong = errors.New("rle: the segment decodes to more bytes than the frame has pixels")

// CanDecompress reports whether data begins with a plausible RLE segment
// header.
//
// This previously returned false unconditionally, with a comment that RLE
// cannot be identified without decompressing it. That is not so: the 64-byte
// header is checkable on its own, and returning false meant callers that ask
// before decoding were told RLE data was not RLE.
func (d *RLEDecompressor) CanDecompress(data []byte) bool {
	_, err := parseRLEHeader(data)
	return err == nil
}

// JPEGDecompressor handles JPEG decompression.
type JPEGDecompressor struct {
	mu sync.RWMutex

	// KeepYCbCr returns the three components of a color frame as the stream
	// stores them, with no YCbCr to RGB conversion. Without it the decoder
	// guesses the color space from the stream the way libjpeg does (a JFIF or
	// Adobe marker, else the component identifiers) and converts a frame it
	// takes for YCbCr.
	//
	// The name is older than the rule: NewJPEGDecompressorForPhotometric sets
	// it for RGB as well as for the YBR forms, because once a data set says
	// what the components are, the stream is not asked.
	KeepYCbCr bool
}

// NewJPEGDecompressor creates a new JPEG decompressor.
func NewJPEGDecompressor() *JPEGDecompressor {
	return &JPEGDecompressor{}
}

// NewJPEGDecompressorForPhotometric returns a decompressor whose color frames
// come back in the color space the Photometric Interpretation names: the
// components as stored, never converted.
//
// The JPEG Interchange Format does not say what color space its components
// are in, and PS3.5 8.2.1 has the data set say it instead: RGB means no color
// transform was applied when the frame was compressed, YBR_FULL and
// YBR_FULL_422 that one was. A JFIF or Adobe marker, or component identifiers
// spelling R, G, B, are what a JPEG decoder without a data set guesses from;
// with one they do not overrule it. Guessing made a JPEG whose attribute says
// RGB, and whose stream carries no marker, come out as if it were YCbCr: a
// gray picture turned magenta. dcmtk decodes by the same rule by default. A
// YBR frame stays YBR, described as such, for the reader to convert.
//
// Any other value, MONOCHROME2 or none, leaves the guess to the stream, as
// NewJPEGDecompressor does.
func NewJPEGDecompressorForPhotometric(photometric string) *JPEGDecompressor {
	return &JPEGDecompressor{KeepYCbCr: photometric == "RGB" || strings.HasPrefix(photometric, "YBR")}
}

// Decompress decompresses JPEG data and returns raw pixel data, one byte a
// sample for an 8-bit frame and two for a 12-bit one.
func (d *JPEGDecompressor) Decompress(data []byte) ([]byte, error) {
	return d.DecompressContext(context.Background(), data)
}

// DecompressContext is Decompress under ctx, which can stop it: once ctx is
// done it returns ctx's error and no samples (ContextDecompressor). A 12-bit
// frame is decoded here and looked at every 64 MCUs. An 8-bit one is
// decoded by image/jpeg, which takes no context: it is looked at before and
// after, so it can run to the end of one frame after a cancel.
func (d *JPEGDecompressor) DecompressContext(ctx context.Context, data []byte) ([]byte, error) {
	samples, _, err := d.decode(ctx, data)
	if err != nil {
		return nil, stopped(ctx, err)
	}
	return samples, nil
}

// DecompressFrame decodes one JPEG frame to samples bitsAllocated bits wide,
// the layout a data set describes; see FrameDecompressor.
//
// An 8-bit frame in an image of 16 bits allocated is legal and comes back two
// bytes a sample; a 12-bit frame in an image of 8 bits allocated is refused.
// bitsStored and pixelRepresentation are not needed.
func (d *JPEGDecompressor) DecompressFrame(data []byte, bitsAllocated, bitsStored,
	pixelRepresentation int) ([]byte, error) {
	return d.DecompressFrameContext(context.Background(), data, bitsAllocated, bitsStored, pixelRepresentation)
}

// DecompressFrameContext is DecompressFrame under ctx, as DecompressContext
// is Decompress (ContextFrameDecompressor).
func (d *JPEGDecompressor) DecompressFrameContext(ctx context.Context, data []byte, bitsAllocated, bitsStored,
	pixelRepresentation int) ([]byte, error) {

	samples, precision, err := d.decode(ctx, data)
	if err != nil {
		return nil, stopped(ctx, err)
	}
	samples, err = atBitsAllocated(samples, precision, bitsAllocated)
	if err != nil {
		return nil, fmt.Errorf("jpeg: %w", err)
	}
	return samples, nil
}

// FrameHeader reads the frame's size from its frame header without decoding
// it; see FrameHeaderReader. The components are those the frame is coded in:
// one or three, whatever the subsampling, and four for a CMYK frame, which a
// decode hands back as three.
//
// It reads the header as the decoder that will decode the frame does: a
// 12-bit frame as the decoder here, and an 8-bit one with image/jpeg, whose
// reading of the bytes ahead of the frame header is its own (it takes FF 00
// for padding, where the decoders here take it for a segment).
func (d *JPEGDecompressor) FrameHeader(data []byte) (FrameHeader, error) {
	if sequentialJPEGPrecision(data) == 12 {
		header, _, err := jpegFrameHeader(data)
		if err != nil {
			return FrameHeader{}, fmt.Errorf("jpeg: %w", err)
		}
		return header, nil
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return FrameHeader{}, fmt.Errorf("failed to decode JPEG: %w", err)
	}
	components := 3
	switch config.ColorModel {
	case color.GrayModel:
		components = 1
	case color.CMYKModel:
		components = 4
	}
	return FrameHeader{Columns: config.Width, Rows: config.Height, Components: components, Precision: 8}, nil
}

// decode decodes one frame at its own width and reports its precision.
func (d *JPEGDecompressor) decode(ctx context.Context, data []byte) ([]byte, int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if err := ctxcheck.Poll(ctx); err != nil {
		return nil, 0, err
	}
	if len(data) == 0 {
		return nil, 0, fmt.Errorf("empty data for JPEG decompression")
	}

	// The standard library covers 8-bit frames, baseline and progressive alike,
	// and is the better decoder for them. It rejects 12-bit precision, which
	// JPEG Extended allows and which DICOM uses for the extra depth that made
	// the syntax worth defining; those go to the decoder here.
	if sequentialJPEGPrecision(data) == 12 {
		img, err := decodeSequentialJPEGContext(ctx, data)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to decode 12-bit JPEG: %w", err)
		}
		return img.pack(), img.precision, nil
	}

	if d.KeepYCbCr {
		data = withJFIFMarker(data)
	}
	reader := bytes.NewReader(data)
	img, err := jpeg.Decode(reader)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to decode JPEG: %w", err)
	}
	if err := ctxcheck.Poll(ctx); err != nil {
		return nil, 0, err
	}
	// image/jpeg returns an empty image, not an error, for a frame of zero
	// columns, or of zero rows with the count in a DNL marker it does not read.
	if bounds := img.Bounds(); bounds.Empty() {
		return nil, 0, fmt.Errorf("failed to decode JPEG: the frame is %dx%d",
			bounds.Dx(), bounds.Dy())
	}

	return samplesFromImage(img, d.KeepYCbCr), 8, nil
}

// withJFIFMarker returns data with a JFIF APP0 segment after its SOI.
//
// image/jpeg makes the color decision itself: an Adobe marker with transform 0,
// or component identifiers R, G, B, give an RGBA image of the components as
// stored, and anything else a YCbCr image converted on the way out. Where the
// data set has already said what the components are, a JFIF marker is how to
// tell image/jpeg not to decide: it rules out RGB before the other two are
// looked at, so the frame always comes back as its three stored planes, and
// subsampled chroma is upsampled the one way samplesFromImage does it, not by
// image/jpeg's RGB path, which repeats it along a row and not at all down a
// column. The marker carries nothing else the decoder uses.
func withJFIFMarker(data []byte) []byte {
	if len(data) < 2 {
		return data
	}
	jfif := []byte{0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00}
	out := make([]byte, 0, len(data)+len(jfif))
	out = append(out, data[:2]...)
	out = append(out, jfif...)
	return append(out, data[2:]...)
}

// samplesFromImage flattens a decoded JPEG to DICOM pixel data.
//
// The sample count has to follow the image, not a guess. This emitted three
// bytes per pixel unconditionally, so a grayscale frame came back at triple
// length with every value repeated — and the accessors above, sizing from
// SamplesPerPixel, then kept the first third of it. The picture was the first
// third of the rows, each pixel smeared across three, and nothing reported a
// problem.
//
// keepYCbCr returns the components of a color frame as stored. A DICOM
// instance whose Photometric Interpretation is YBR_FULL describes the samples
// as stored, and converting them to RGB while the attribute still says YBR
// leaves a reader to apply the conversion a second time; one that says RGB
// was never transformed, and converting it invents a transform.
func samplesFromImage(img image.Image, keepYCbCr bool) []byte {
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	switch src := img.(type) {
	case *image.Gray:
		out := make([]byte, 0, width*height)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				out = append(out, src.GrayAt(x, y).Y)
			}
		}
		return out

	case *image.YCbCr:
		out := make([]byte, 0, width*height*3)
		// 4:2:2 and 4:2:0 chroma is filtered as libjpeg filters it, so a
		// subsampled frame decodes to the picture dcmtk and pydicom show;
		// see upsample.go. Other layouts are repeated, through YCbCrAt.
		if cb, cr, ok := fancyChroma(src); ok {
			i := 0
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				for x := bounds.Min.X; x < bounds.Max.X; x++ {
					c := color.YCbCr{Y: src.Y[src.YOffset(x, y)], Cb: cb[i], Cr: cr[i]}
					i++
					if keepYCbCr {
						out = append(out, c.Y, c.Cb, c.Cr)
						continue
					}
					r, g, b := yccToRGB(c.Y, c.Cb, c.Cr)
					out = append(out, r, g, b)
				}
			}
			return out
		}
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				c := src.YCbCrAt(x, y)
				if keepYCbCr {
					out = append(out, c.Y, c.Cb, c.Cr)
					continue
				}
				// Converted as libjpeg converts, not by image/color; see ycc.go.
				r, g, b := yccToRGB(c.Y, c.Cb, c.Cr)
				out = append(out, r, g, b)
			}
		}
		return out
	}

	out := make([]byte, 0, width*height*3)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			out = append(out, byte(r>>8), byte(g>>8), byte(b>>8))
		}
	}
	return out
}

// CanDecompress checks if data looks like JPEG.
func (d *JPEGDecompressor) CanDecompress(data []byte) bool {
	if len(data) < 3 {
		return false
	}
	// JPEG data starts with 0xFF 0xD8 0xFF (SOI marker)
	return data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF
}

// Decompressor Registry

// NewDecompressorRegistry creates a new decompressor registry with built-in decompressors.
//
// Every codec this package decodes is registered: Deflate, RLE, JPEG, JPEG
// Lossless, JPEG-LS, JPEG 2000 (HTJ2K included) and JPEG XL. Register replaces any of
// them. JPEG Lossless, JPEG-LS and JPEG 2000 were once left out, as if they
// needed an outside library, long after this package decoded them.
func NewDecompressorRegistry() *DecompressorRegistry {
	registry := &DecompressorRegistry{
		decompressors: make(map[CompressionType]Decompressor),
	}

	// Register built-in decompressors
	_ = registry.Register(DEFLATE, NewDeflateDecompressor())
	_ = registry.Register(RLE, NewRLEDecompressor())
	_ = registry.Register(JPEG, NewJPEGDecompressor())
	_ = registry.Register(JPEG_LOSSLESS, NewJPEGLosslessDecompressor())
	_ = registry.Register(JPEG_LS, NewJPEGLSDecompressor())
	_ = registry.Register(JPEG_2000, NewJPEG2000Decompressor())
	_ = registry.Register(JPEG_XL, NewJPEGXLDecompressor())

	return registry
}

// Register registers a decompressor for a specific compression type.
func (r *DecompressorRegistry) Register(compressionType CompressionType, decompressor Decompressor) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if decompressor == nil {
		return fmt.Errorf("decompressor cannot be nil")
	}

	r.decompressors[compressionType] = decompressor
	return nil
}

// Get retrieves a registered decompressor.
func (r *DecompressorRegistry) Get(compressionType CompressionType) (Decompressor, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	decompressor, exists := r.decompressors[compressionType]
	if !exists {
		return nil, fmt.Errorf("decompressor for %s not found", compressionType)
	}

	return decompressor, nil
}

// List returns all registered compression types.
func (r *DecompressorRegistry) List() []CompressionType {
	r.mu.RLock()
	defer r.mu.RUnlock()

	types := make([]CompressionType, 0, len(r.decompressors))
	for t := range r.decompressors {
		types = append(types, t)
	}
	return types
}

// Decompress decompresses data using the registered decompressor.
func (r *DecompressorRegistry) Decompress(compressionType CompressionType, data []byte) ([]byte, error) {
	decompressor, err := r.Get(compressionType)
	if err != nil {
		return nil, err
	}

	return decompressor.Decompress(data)
}

// Compressor Implementations

// DeflateCompressor handles DEFLATE (zlib) compression.
type DeflateCompressor struct {
	compressionLevel int
	mu               sync.RWMutex
}

// NewDeflateCompressor creates a new DEFLATE compressor.
func NewDeflateCompressor(compressionLevel int) *DeflateCompressor {
	if compressionLevel < flate.DefaultCompression || compressionLevel > flate.BestCompression {
		compressionLevel = flate.DefaultCompression
	}
	return &DeflateCompressor{
		compressionLevel: compressionLevel,
	}
}

// Compress compresses data using DEFLATE.
func (c *DeflateCompressor) Compress(data []byte) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(data) == 0 {
		return []byte{}, nil
	}

	var buf bytes.Buffer
	writer := zlib.NewWriter(&buf)

	_, err := writer.Write(data)
	if err != nil {
		return nil, fmt.Errorf("failed to compress with DEFLATE: %w", err)
	}

	err = writer.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to close DEFLATE writer: %w", err)
	}

	return buf.Bytes(), nil
}

// RLECompressor handles RLE compression.
type RLECompressor struct {
	mu sync.RWMutex
}

// NewRLECompressor creates a new RLE compressor.
func NewRLECompressor() *RLECompressor {
	return &RLECompressor{}
}

// Compress compresses data as a single-sample 8-bit RLE frame.
//
// The result is a conformant frame: a 64-byte segment header followed by one
// PackBits segment. An earlier version emitted the PackBits stream alone, with
// no header, which no DICOM tool could read — and which this package's own
// decompressor accepted, because it had the matching defect.
//
// For anything other than 8-bit single-sample data, use CompressFrame.
func (c *RLECompressor) Compress(data []byte) ([]byte, error) {
	return c.CompressFrame(data, 1, 8)
}

// CompressContext is Compress under ctx, which can stop it: once ctx is done
// it returns ctx's error (ContextCompressor).
func (c *RLECompressor) CompressContext(ctx context.Context, data []byte) ([]byte, error) {
	return c.CompressFrameContext(ctx, data, 1, 8)
}

// CompressFrame compresses one frame of little-endian, pixel-interleaved data
// into an RLE frame.
//
// The input layout is what DecompressFrame returns, and this reverses it:
// samples are separated into planar segments, each sample's bytes are emitted
// most significant first, and every segment is padded to an even length as
// PS3.5 §G.3.2 requires.
func (c *RLECompressor) CompressFrame(data []byte, samplesPerPixel, bitsAllocated int) ([]byte, error) {
	return c.CompressFrameContext(context.Background(), data, samplesPerPixel, bitsAllocated)
}

// CompressFrameContext is CompressFrame under ctx, which can stop it: once
// ctx is done it returns ctx's error. It looks before each segment, and once
// a megabyte coded within one.
func (c *RLECompressor) CompressFrameContext(ctx context.Context, data []byte, samplesPerPixel, bitsAllocated int) ([]byte, error) {
	check := ctxcheck.New(ctx)
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(data) == 0 {
		return []byte{}, nil
	}
	if samplesPerPixel < 1 {
		return nil, fmt.Errorf("rle: samples per pixel must be at least 1, got %d", samplesPerPixel)
	}
	if bitsAllocated < 8 || bitsAllocated%8 != 0 {
		return nil, fmt.Errorf("rle: bits allocated must be a positive multiple of 8, got %d", bitsAllocated)
	}

	bytesPerSample := bitsAllocated / 8
	stride := samplesPerPixel * bytesPerSample
	if len(data)%stride != 0 {
		return nil, fmt.Errorf("rle: %d bytes is not a whole number of %d-byte pixels", len(data), stride)
	}
	pixelCount := len(data) / stride

	segmentCount := samplesPerPixel * bytesPerSample
	if segmentCount > MaxRLESegments {
		return nil, fmt.Errorf("rle: %d samples of %d bits need %d segments, more than the %d a header holds",
			samplesPerPixel, bitsAllocated, segmentCount, MaxRLESegments)
	}

	segments := make([][]byte, 0, segmentCount)
	plane := make([]byte, pixelCount) // one plane at a time, reused
	for sample := 0; sample < samplesPerPixel; sample++ {
		for b := 0; b < bytesPerSample; b++ {
			// Mirrors DecompressFrame: segment b holds the byte at the
			// mirrored position, since segments run most significant first
			// while the input is little endian.
			src := sample*bytesPerSample + (bytesPerSample - 1 - b)
			if err := check.Now(); err != nil {
				return nil, err
			}
			for p := 0; p < pixelCount; p++ {
				plane[p] = data[p*stride+src]
			}

			encoded, err := encodeRLESegment(check, plane)
			if err != nil {
				return nil, err
			}
			if len(encoded)%2 != 0 {
				encoded = append(encoded, 0x00)
			}
			segments = append(segments, encoded)
		}
	}

	offset := uint32(RLEHeaderSize)
	header := make([]byte, RLEHeaderSize)
	binary.LittleEndian.PutUint32(header[0:4], uint32(len(segments)))
	for i, seg := range segments {
		binary.LittleEndian.PutUint32(header[4+i*4:8+i*4], offset)
		offset += uint32(len(seg))
	}
	// Sized once from the header's last offset: the frame is not regrown.
	out := make([]byte, 0, offset)
	out = append(out, header...)
	for _, seg := range segments {
		out = append(out, seg...)
	}
	return out, nil
}

// encodeRLESegment PackBits-encodes one byte plane (PS3.5 §G.3).
//
// A check that is not nil is looked at once a megabyte of the plane is
// coded, and its context's error ends the coding.
func encodeRLESegment(check *ctxcheck.Check, data []byte) ([]byte, error) {
	// The most a plane codes to: literal runs of 128 bytes, each with its
	// control byte, and the pad byte an odd length takes. Sized once, the
	// result is not regrown as it fills.
	result := make([]byte, 0, len(data)+(len(data)+127)/128+1)
	i := 0
	look := ctxcheck.Bytes

	for i < len(data) {
		if check != nil && i >= look {
			if err := check.Now(); err != nil {
				return nil, err
			}
			look += ctxcheck.Bytes
		}
		// Look ahead to find runs
		runByte := data[i]
		runLength := 1

		// A replicate run is encoded as 257-N, and the control byte for a run
		// must land in 0x81..0xFF — so N tops out at 128. Allowing 256 emitted
		// 257-256 = 1, which a decoder reads as a two-byte *literal* run.
		for i+runLength < len(data) && data[i+runLength] == runByte && runLength < 128 {
			runLength++
		}

		// If we have a run of at least 3 bytes, encode it as a run
		if runLength >= 3 {
			// Encode as run: control byte (257 - runLength) followed by the byte
			result = append(result, byte(257-runLength), runByte)
			i += runLength
		} else {
			// Literal run: find consecutive non-repeating bytes
			literalStart := i
			literalLength := 1
			// The literal control byte is N-1 and must stay below 0x80, so a
			// literal run holds at most 128 bytes. Allowing 129 emitted 0x80,
			// which is the no-op marker, losing the bytes that followed it.
			for i+literalLength < len(data) && literalLength < 128 {
				// Check if next byte starts a run
				nextByte := data[i+literalLength]
				if i+literalLength+2 < len(data) &&
					data[i+literalLength+1] == nextByte &&
					data[i+literalLength+2] == nextByte {
					break // Start of a run, stop the literal
				}
				literalLength++
			}

			// Encode literal: control byte (literalLength-1) followed by bytes
			result = append(result, byte(literalLength-1))
			result = append(result, data[literalStart:literalStart+literalLength]...)
			i += literalLength
		}
	}

	return result, nil
}

// MaxInflateRatio is the largest expansion a deflated stream may claim relative
// to its own compressed size.
//
// A ratio bound catches what an absolute bound alone cannot. An absolute limit
// of 256 MiB permits a 300 KB file to allocate 256 MiB before being rejected,
// and because io.ReadAll grows its buffer by doubling, the true peak is closer
// to twice that. The attacker chooses the input size; without a ratio the cost
// of rejecting a bomb is set entirely by the limit rather than by the effort
// spent constructing it.
//
// 1000:1 is deliberately generous. Deflate reaches it on genuinely repetitive
// medical data — an all-black CT frame is mostly zeros — so a tighter ratio
// would reject legitimate files.
const MaxInflateRatio int64 = inflate.MaxRatio

// MinInflateAllowance is the smallest output any deflated stream may produce
// regardless of how small its compressed form is.
//
// Without a floor the ratio bound would reject a 500-byte stream holding a
// legitimately blank 512 KiB frame. The floor is what keeps the ratio safe to
// apply to genuinely tiny inputs.
const MinInflateAllowance int64 = inflate.MinAllowance

// InflateLimitFor returns how many bytes a deflated stream of compressedSize
// bytes may be allowed to produce, given an absolute ceiling.
//
// Pass a non-positive compressedSize when the compressed length is unknown; the
// absolute ceiling is then the only bound available.
func InflateLimitFor(compressedSize, absoluteMax int64) int64 {
	return inflate.LimitFor(compressedSize, absoluteMax)
}
