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
// It is a FrameEncapsulator given every frame at once.
// Reference: DICOM PS3.5 Section 7.5 and Annex A.4
func EncapsulateFrames(frames [][]byte, fragmentsPerFrame int, includeOffsets bool) ([]byte, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("no frames to encapsulate")
	}
	if fragmentsPerFrame < 1 {
		fragmentsPerFrame = 1
	}
	// Sized once, so the value is written into one allocation.
	var size uint64
	for _, frame := range frames {
		size += 8*uint64(fragmentsPerFrame) + uint64(len(frame)) + uint64(len(frame)%2)
	}
	e := NewFrameEncapsulator(len(frames), fragmentsPerFrame, size)
	for _, frame := range frames {
		if err := e.Add(frame); err != nil {
			return nil, err
		}
	}
	return e.Bytes(includeOffsets)
}

// FrameEncapsulator writes encapsulated Pixel Data (PS3.5 A.4) a frame at
// a time, as the frames are coded: each frame's items are appended to the
// value as it is added, so a coder holds one coded frame at a time rather
// than all of them and then a copy. The Basic Offset Table is filled in by
// Bytes.
//
// Made by NewFrameEncapsulatorTo, it holds nothing: each frame's items go
// to a writer as the frame is added, after an empty Basic Offset Table,
// since the offsets are not known until the frames are coded. With one
// fragment a frame, a reader finds the frames without it (PS3.5 A.4).
type FrameEncapsulator struct {
	out      []byte
	offsets  []uint64
	frames   int
	perFrame int

	// w, for one made by NewFrameEncapsulatorTo, is where the items go,
	// and written how many bytes of items have gone there.
	w       io.Writer
	written uint64
}

// NewFrameEncapsulator starts the encapsulated value of frames frames, each
// cut into fragmentsPerFrame fragments (at least 1), with room for capacity
// bytes of items beside the table (0 when the coded size is not known).
func NewFrameEncapsulator(frames, fragmentsPerFrame int, capacity uint64) *FrameEncapsulator {
	if fragmentsPerFrame < 1 {
		fragmentsPerFrame = 1
	}
	frames = max(frames, 0)
	head := 8 + 4*frames
	// A capacity past what memory can hold is not reserved: the value grows
	// as it is written instead.
	if capacity > math.MaxInt32 {
		capacity = 0
	}
	return &FrameEncapsulator{
		out:      make([]byte, head, uint64(head)+capacity),
		offsets:  make([]uint64, 0, frames),
		frames:   frames,
		perFrame: fragmentsPerFrame,
	}
}

// NewFrameEncapsulatorTo starts encapsulated Pixel Data of frames frames,
// each cut into fragmentsPerFrame fragments (at least 1), written to w: an
// empty Basic Offset Table, then each frame's items as Add is given the
// frame. What is written is what Bytes(false) returns of the same frames
// added to NewFrameEncapsulator's, the closing delimiter left to the writer
// of the element as there. Close says whether every frame was added.
func NewFrameEncapsulatorTo(w io.Writer, frames, fragmentsPerFrame int) *FrameEncapsulator {
	if fragmentsPerFrame < 1 {
		fragmentsPerFrame = 1
	}
	frames = max(frames, 0)
	return &FrameEncapsulator{offsets: make([]uint64, 0, frames), frames: frames, perFrame: fragmentsPerFrame, w: w}
}

// Close finishes encapsulated Pixel Data written by an encapsulator from
// NewFrameEncapsulatorTo: an error unless every frame was added. For one
// from NewFrameEncapsulator it is that check alone.
func (e *FrameEncapsulator) Close() error {
	if len(e.offsets) != e.frames {
		return fmt.Errorf("%d frames added to an encapsulation of %d", len(e.offsets), e.frames)
	}
	if e.w != nil && e.frames == 0 && e.written == 0 {
		// No frame wrote the table: an image of no frames is the table.
		if _, err := e.w.Write(appendItem(nil, 0, DefaultEndianness)); err != nil {
			return err
		}
	}
	return nil
}

// Add appends the next frame's items, or writes them.
func (e *FrameEncapsulator) Add(frame []byte) error {
	i := len(e.offsets)
	if i >= e.frames {
		return fmt.Errorf("frame %d added to an encapsulation of %d", i, e.frames)
	}
	if len(frame) == 0 {
		return fmt.Errorf("failed to itemize frame %d: failed to itemize fragment: cannot itemize empty fragment", i)
	}
	if e.w != nil {
		return e.write(i, frame)
	}
	start := uint64(len(e.out) - (8 + 4*e.frames))
	if i == 0 && cap(e.out) == len(e.out) && e.frames > 1 {
		// No room was given: the first frame's size, an eighth more, for
		// every frame. Frames of one image code to much the same size, so
		// the value is seldom regrown, each time a copy of all of it.
		guess := (uint64(len(frame)) + 8*uint64(e.perFrame) + 1) * uint64(e.frames) * 9 / 8
		if guess <= math.MaxInt32 {
			grown := make([]byte, len(e.out), uint64(len(e.out))+guess)
			copy(grown, e.out)
			e.out = grown
		}
	}
	if e.perFrame == 1 {
		// One fragment: the frame itself, a pad byte when its length is odd.
		e.out = appendItem(e.out, len(frame)+len(frame)%2, DefaultEndianness)
		e.out = append(e.out, frame...)
		if len(frame)%2 != 0 {
			e.out = append(e.out, 0)
		}
	} else {
		fragments, err := FragmentFrame(frame, e.perFrame)
		if err != nil {
			return fmt.Errorf("failed to itemize frame %d: %w", i, err)
		}
		for _, fragment := range fragments {
			if len(fragment) == 0 {
				return fmt.Errorf("failed to itemize frame %d: failed to itemize fragment: cannot itemize empty fragment", i)
			}
		}
		for _, fragment := range fragments {
			e.out = appendItem(e.out, len(fragment), DefaultEndianness)
			e.out = append(e.out, fragment...)
		}
	}
	e.offsets = append(e.offsets, start)
	return nil
}

// write writes frame i's items, after the empty table for the first: each
// item's header, then its fragment as given, not copied.
func (e *FrameEncapsulator) write(i int, frame []byte) error {
	fragments := [][]byte{frame}
	if e.perFrame > 1 {
		var err error
		if fragments, err = FragmentFrame(frame, e.perFrame); err != nil {
			return fmt.Errorf("failed to itemize frame %d: %w", i, err)
		}
		for _, fragment := range fragments {
			if len(fragment) == 0 {
				return fmt.Errorf("failed to itemize frame %d: failed to itemize fragment: cannot itemize empty fragment", i)
			}
		}
	}
	start := e.written
	if i == 0 {
		if _, err := e.w.Write(appendItem(e.out[:0], 0, DefaultEndianness)); err != nil {
			return err
		}
	}
	for _, fragment := range fragments {
		// One fragment a frame is padded to even, and the fragments
		// FragmentFrame cuts are written as they are, both as Add does.
		pad := e.perFrame == 1 && len(fragment)%2 != 0
		length := len(fragment)
		if pad {
			length++
		}
		e.out = appendItem(e.out[:0], length, DefaultEndianness)
		if _, err := e.w.Write(e.out); err != nil {
			return err
		}
		if _, err := e.w.Write(fragment); err != nil {
			return err
		}
		if pad {
			if _, err := e.w.Write([]byte{0}); err != nil {
				return err
			}
		}
		e.written += 8 + uint64(length)
	}
	e.offsets = append(e.offsets, start)
	return nil
}

// Size is the length of the items added so far, the table aside: where the
// next frame would start.
func (e *FrameEncapsulator) Size() uint64 {
	if e.w != nil {
		return e.written
	}
	return uint64(len(e.out) - (8 + 4*e.frames))
}

// Bytes returns the value once every frame has been added: the Basic Offset
// Table, with each frame's offset when includeOffsets is set (an error past
// what its 32-bit entries count) and empty otherwise, then the items. The
// value is the encapsulator's own, not a copy; it is not to be added to.
func (e *FrameEncapsulator) Bytes(includeOffsets bool) ([]byte, error) {
	if e.w != nil {
		return nil, fmt.Errorf("the encapsulation was written to its writer as it was made")
	}
	if len(e.offsets) != e.frames {
		return nil, fmt.Errorf("%d frames added to an encapsulation of %d", len(e.offsets), e.frames)
	}
	if !includeOffsets {
		// The room kept for the table is left out of the value.
		out := e.out[4*e.frames:]
		appendItem(out[:0], 0, DefaultEndianness)
		return out, nil
	}
	if e.Size() > math.MaxUint32 {
		return nil, fmt.Errorf("total data size exceeds 32-bit limit, use Extended Offset Table")
	}
	table := appendItem(e.out[:0], 4*e.frames, DefaultEndianness)
	for _, offset := range e.offsets {
		table = binary.LittleEndian.AppendUint32(table, uint32(offset))
	}
	return e.out, nil
}

// EncapsulateExtended creates encapsulated data with Extended Offset Table support.
// Used when frame offsets exceed 32-bit limits.
// Returns: (encapsulated data, extended offsets, extended lengths).
// Reference: DICOM PS3.3 Section C.7.6.3
func EncapsulateExtended(frames [][]byte) ([]byte, []byte, []byte, error) {
	if len(frames) == 0 {
		return nil, nil, nil, fmt.Errorf("no frames to encapsulate")
	}

	var size uint64
	for _, frame := range frames {
		size += 8 + uint64(len(frame)) + uint64(len(frame)%2)
	}
	e := NewFrameEncapsulator(len(frames), 1, size)
	for _, frame := range frames {
		if err := e.Add(frame); err != nil {
			return nil, nil, nil, err
		}
	}
	value, err := e.Bytes(false)
	if err != nil {
		return nil, nil, nil, err
	}
	// Each frame's offset, from the first fragment's item tag as the Basic
	// Offset Table counts, and its length, padded to even.
	offsets := make([]byte, 0, 8*len(frames))
	lengths := make([]byte, 0, 8*len(frames))
	for i, frame := range frames {
		offsets = binary.LittleEndian.AppendUint64(offsets, e.offsets[i])
		lengths = binary.LittleEndian.AppendUint64(lengths, uint64(len(frame)+len(frame)%2))
	}
	return value, offsets, lengths, nil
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
