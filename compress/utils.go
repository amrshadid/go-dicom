package compress

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/amrshadid/go-dicom/tag"
)

// Utility Functions for Encapsulated Data

// ItemizeFragment wraps a fragment with DICOM item tag and length.
// Each fragment must be wrapped with item tag (FFFE,E000) and 4-byte length.
// Reference: DICOM PS3.5 Section 7.5
func ItemizeFragment(fragment []byte, endianness string) ([]byte, error) {
	if len(fragment) == 0 {
		return nil, fmt.Errorf("cannot itemize empty fragment")
	}
	out := make([]byte, 0, 8+len(fragment))
	out = appendItem(out, len(fragment), endianness)
	return append(out, fragment...), nil
}

// FragmentFrame splits a frame into multiple fragments.
// Each fragment must be an even number of bytes >= 2.
// The last fragment may be padded with 0x00 if necessary.
// Reference: DICOM PS3.5 Annex A.4
func FragmentFrame(frame []byte, numFragments int) ([][]byte, error) {
	frameLength := len(frame)

	if numFragments < 1 {
		return nil, fmt.Errorf("number of fragments must be >= 1")
	}

	if numFragments > (frameLength+1)/2 {
		return nil, fmt.Errorf("too many fragments requested (minimum fragment size is 2 bytes)")
	}

	fragmentLength := frameLength / numFragments

	if fragmentLength%2 != 0 {
		fragmentLength++
	}

	fragments := make([][]byte, 0, numFragments)

	for i := 0; i < numFragments-1; i++ {
		offset := i * fragmentLength
		endOffset := offset + fragmentLength
		if endOffset > frameLength {
			endOffset = frameLength
		}
		fragments = append(fragments, frame[offset:endOffset])
	}

	lastOffset := fragmentLength * (numFragments - 1)
	fragments = append(fragments, padEven(frame[lastOffset:]))

	return fragments, nil
}

// padEven returns b, or a copy of it with a trailing 0x00 when its length is
// odd. It never appends to b itself, which would write into the caller's
// array when b has spare capacity.
func padEven(b []byte) []byte {
	if len(b)%2 == 0 {
		return b
	}
	out := make([]byte, len(b)+1)
	copy(out, b)
	return out
}

// itemTagBytes is the Item tag (FFFE,E000) as encapsulated Pixel Data
// writes it.
var itemTagBytes = tag.ItemTag.ToBytes(true)

// appendItem appends an item header, the Item tag (FFFE,E000) and a 32-bit
// length (PS3.5 7.5, A.4), the length in the byte order endianness names.
func appendItem(dst []byte, length int, endianness string) []byte {
	dst = append(dst, itemTagBytes...)
	if endianness == "<" {
		return binary.LittleEndian.AppendUint32(dst, uint32(length))
	}
	return binary.BigEndian.AppendUint32(dst, uint32(length))
}

// ItemizeFrame splits a frame into fragments and wraps each with item tags.
// This combines FragmentFrame and ItemizeFragment operations.
// Reference: DICOM PS3.5 Sections 7.5 and A.4
func ItemizeFrame(frame []byte, numFragments int, endianness string) ([][]byte, error) {
	fragments, err := FragmentFrame(frame, numFragments)
	if err != nil {
		return nil, err
	}

	itemizedFragments := make([][]byte, 0, len(fragments))
	for _, fragment := range fragments {
		itemized, err := ItemizeFragment(fragment, endianness)
		if err != nil {
			return nil, fmt.Errorf("failed to itemize fragment: %w", err)
		}
		itemizedFragments = append(itemizedFragments, itemized)
	}

	return itemizedFragments, nil
}

// EncapsulateFrames encapsulates multiple frames into DICOM pixel data format.
// Creates a Basic Offset Table (optionally with offsets), itemizes each frame, and combines everything.
// Reference: DICOM PS3.5 Section 7.5 and Annex A.4
func EncapsulateFrames(frames [][]byte, fragmentsPerFrame int, includeOffsets bool) ([]byte, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("no frames to encapsulate")
	}

	if fragmentsPerFrame < 1 {
		fragmentsPerFrame = 1
	}

	// Split every frame once, and size the whole value, so it is written
	// into one allocation.
	split := make([][][]byte, len(frames))
	offsets := make([]uint64, len(frames))
	var size uint64
	for i, frame := range frames {
		fragments, err := FragmentFrame(frame, fragmentsPerFrame)
		if err != nil {
			return nil, fmt.Errorf("failed to itemize frame %d: %w", i, err)
		}
		for _, fragment := range fragments {
			if len(fragment) == 0 {
				return nil, fmt.Errorf("failed to itemize frame %d: failed to itemize fragment: cannot itemize empty fragment", i)
			}
		}
		split[i] = fragments
		offsets[i] = size
		for _, fragment := range fragments {
			size += 8 + uint64(len(fragment))
		}
	}
	tableLength := 0
	if includeOffsets {
		if offsets[len(offsets)-1] > math.MaxUint32 || size > math.MaxUint32 {
			return nil, fmt.Errorf("total data size exceeds 32-bit limit, use Extended Offset Table")
		}
		tableLength = 4 * len(frames)
	}

	out := make([]byte, 0, 8+uint64(tableLength)+size)
	out = appendItem(out, tableLength, DefaultEndianness)
	if includeOffsets {
		for _, offset := range offsets {
			out = binary.LittleEndian.AppendUint32(out, uint32(offset))
		}
	}
	for _, fragments := range split {
		for _, fragment := range fragments {
			out = appendItem(out, len(fragment), DefaultEndianness)
			out = append(out, fragment...)
		}
	}
	return out, nil
}

// EncapsulateExtended creates encapsulated data with Extended Offset Table support.
// Used when frame offsets exceed 32-bit limits.
// Returns: (encapsulated data, extended offsets, extended lengths).
// Reference: DICOM PS3.3 Section C.7.6.3
func EncapsulateExtended(frames [][]byte) ([]byte, []byte, []byte, error) {
	if len(frames) == 0 {
		return nil, nil, nil, fmt.Errorf("no frames to encapsulate")
	}

	buf := new(bytes.Buffer)
	endianness := DefaultEndianness

	buf.Write(appendItem(nil, 0, endianness))

	var extendedOffsets []uint64
	var extendedLengths []uint64

	currentOffset := uint64(0)

	for i, frame := range frames {
		frameData := padEven(frame)

		extendedOffsets = append(extendedOffsets, currentOffset)
		extendedLengths = append(extendedLengths, uint64(len(frameData)))

		itemized, err := ItemizeFragment(frameData, endianness)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to itemize frame %d: %w", i, err)
		}

		buf.Write(itemized)
		currentOffset += uint64(len(itemized))
	}

	offsetsBuf := new(bytes.Buffer)
	for _, offset := range extendedOffsets {
		offsetBytes := make([]byte, 8)
		binary.LittleEndian.PutUint64(offsetBytes, offset)
		offsetsBuf.Write(offsetBytes)
	}

	lengthsBuf := new(bytes.Buffer)
	for _, length := range extendedLengths {
		lengthBytes := make([]byte, 8)
		binary.LittleEndian.PutUint64(lengthBytes, length)
		lengthsBuf.Write(lengthBytes)
	}

	return buf.Bytes(), offsetsBuf.Bytes(), lengthsBuf.Bytes(), nil
}

// CalculateCompressionRatio calculates the compression ratio.
func CalculateCompressionRatio(originalSize, compressedSize uint64) float64 {
	if originalSize == 0 {
		return 0.0
	}
	return float64(compressedSize) / float64(originalSize)
}

// ValidateEncapsulatedData performs basic validation on encapsulated pixel data.
func ValidateEncapsulatedData(data []byte, endianness string) error {
	if len(data) < 8 {
		return fmt.Errorf("data too short to be valid encapsulated pixel data")
	}

	reader := bytes.NewReader(data)

	_, err := ParseBasicOffsets(reader, endianness)
	if err != nil {
		return fmt.Errorf("invalid Basic Offset Table: %w", err)
	}

	numFragments, _, err := ParseFragments(reader, endianness)
	if err != nil {
		return fmt.Errorf("invalid fragments: %w", err)
	}

	if numFragments == 0 {
		return fmt.Errorf("no fragments found in encapsulated data")
	}

	return nil
}

// ReadItemTag reads and validates an item tag from a reader.
func ReadItemTag(reader io.Reader, endianness string) (uint32, error) {
	tagBytes := make([]byte, 4)
	if _, err := io.ReadFull(reader, tagBytes); err != nil {
		return 0, fmt.Errorf("failed to read item tag: %w", err)
	}

	var tag uint32
	if endianness == "<" {
		tag = binary.LittleEndian.Uint32(tagBytes)
	} else {
		tag = binary.BigEndian.Uint32(tagBytes)
	}

	return tag, nil
}

// ReadItemLength reads a 32-bit item length from a reader.
func ReadItemLength(reader io.Reader, endianness string) (uint32, error) {
	lengthBytes := make([]byte, 4)
	if _, err := io.ReadFull(reader, lengthBytes); err != nil {
		return 0, fmt.Errorf("failed to read item length: %w", err)
	}

	var length uint32
	if endianness == "<" {
		length = binary.LittleEndian.Uint32(lengthBytes)
	} else {
		length = binary.BigEndian.Uint32(lengthBytes)
	}

	return length, nil
}

// DetectJPEGEndMarker searches for JPEG End of Image marker (0xFF 0xD9) in data.
func DetectJPEGEndMarker(data []byte) int {
	for i := 0; i < len(data)-1; i++ {
		if data[i] == 0xFF && data[i+1] == 0xD9 {
			return i
		}
	}
	return -1
}

// PadToEven pads data to even length if necessary.
func PadToEven(data []byte) []byte {
	if len(data)%2 != 0 {
		return append(data, 0x00)
	}
	return data
}
