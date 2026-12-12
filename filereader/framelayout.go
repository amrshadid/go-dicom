package filereader

import (
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/internal/video"
)

// FrameLayout is what it takes to turn the stored bytes of one native frame,
// read by an archive's own index, into the frame FrameReader.ReadFrame
// gives: little endian samples, a 1-bit frame from bit 0 of its first byte.
// DICOMFile.LayoutOf gives it, once, when the file is at hand; NativeFrame
// applies it to the bytes read later, with no file and no state.
//
// Three layouts need more than the bytes of the frame's range (FrameRanges):
//
//   - Explicit VR Big Endian (PS3.5 A.3, retired, in PS3.5 2016b): samples
//     are reversed at the width the reader reverses Pixel Data at
//     (dataelem.PixelDataSwapWidth), counted from the first byte of the
//     value, so a frame of an 8-bit image in OW whose length is odd begins
//     or ends inside a pair it shares with the frame beside it.
//   - A 1-bit image whose frame is not a whole number of bytes: the frames
//     are packed with no padding between them (PS3.5 8.1.1), so every frame
//     after the first may begin inside a byte.
//   - Deflated Explicit VR Little Endian (PS3.5 A.5): the positions count
//     the inflated data set, not the file, so there is no range of the file
//     to read. Read them from DICOMFile.ValueSource(file), or use
//     FrameReader over it, which inflates the stream forward as frames are
//     asked for in order.
type FrameLayout struct {
	// Offset and Length are the bytes to read: the frame's range, widened in
	// a big endian file to the whole units its samples are reversed in.
	// They count the file's bytes, or the inflated data set's when Inflated
	// is set. They are 0 for an encapsulated frame, whose fragments
	// FrameRanges gives.
	Offset, Length int64
	// Inflated says the file is deflated and Offset counts the inflated
	// data set (DICOMFile.Deflated).
	Inflated bool
	// Encapsulated says the frame is compressed: NativeFrame returns its
	// codestream as given, for a decoder.
	Encapsulated bool
	// SwapWidth is the width in bytes at which the bytes read are reversed
	// to little endian: 2, 4 or 8 in a big endian file, else 0.
	SwapWidth int
	// Start and FrameLength are where the frame's own bytes lie within the
	// bytes read, once reversed.
	Start, FrameLength int64
	// FirstBit is the bit of the frame's first byte, from the least
	// significant, at which a 1-bit frame packed across bytes begins
	// (DICOMFile.FrameFirstBit); PackedBits is that frame's length in bits.
	// Both are 0 for every frame whose frames are whole bytes.
	FirstBit   int
	PackedBits int64
}

// LayoutOf is the FrameLayout of frame i, counted from 0, of the file's
// pixel data. It reads nothing but the file's attributes: a file read with
// ReadOptions.SkipBulkData does. A video has no frames to lay out and is
// refused as FrameRanges refuses it.
func (df *DICOMFile) LayoutOf(i int) (FrameLayout, error) {
	pixels := df.PixelDataElement()
	if pixels == nil {
		return FrameLayout{}, fmt.Errorf("the file has no Pixel Data")
	}
	if pixels.UndefinedLength {
		if _, err := df.GetDataset().GetPixelDataInfo(); err != nil {
			return FrameLayout{}, err
		}
		if syntax := df.GetDataset().TransferSyntaxUID(); video.IsSyntax(syntax) {
			return FrameLayout{}, videoFramesError{syntax}
		}
		return FrameLayout{Encapsulated: true, Inflated: df.Deflated}, nil
	}
	// Native frames are laid out from the attributes alone, so no source is
	// needed to find their ranges.
	r, err := df.FrameReader(nil)
	if err != nil {
		return FrameLayout{}, err
	}
	if i < 0 || i >= len(r.ranges) {
		return FrameLayout{}, fmt.Errorf("frame %d does not exist; there are %d, counted from 0", i, len(r.ranges))
	}
	l := r.layout(r.ranges[i][0], i)
	l.Inflated = df.Deflated
	return l, nil
}

// NativeFrame turns stored, the l.Length bytes read at l.Offset, into frame
// as FrameReader.ReadFrame gives it: native samples reversed to little
// endian, a 1-bit frame that begins inside a byte moved to begin at bit 0
// and the bits after it cleared. An encapsulated frame's codestream is
// returned as it is. stored is not changed, but the frame may be a part of
// it when there was nothing to reverse or move.
func NativeFrame(stored []byte, l FrameLayout) ([]byte, error) {
	if l.Encapsulated {
		return stored, nil
	}
	if int64(len(stored)) < l.Length {
		return nil, fmt.Errorf("the frame's layout reads %d bytes and %d were given", l.Length, len(stored))
	}
	if l.Start < 0 || l.FrameLength < 0 || l.Start+l.FrameLength > l.Length {
		return nil, fmt.Errorf("the frame's layout puts bytes %d to %d inside %d read", l.Start, l.Start+l.FrameLength, l.Length)
	}
	data := stored[:l.Length]
	if l.SwapWidth > 1 {
		data = append([]byte(nil), data...)
		dataelem.SwapBytes(data, l.SwapWidth)
	}
	data = data[l.Start : l.Start+l.FrameLength]
	if l.PackedBits > 0 {
		if l.FirstBit < 0 || l.FirstBit > 7 || (int64(l.FirstBit)+l.PackedBits+7)/8 > int64(len(data)) {
			return nil, fmt.Errorf("the frame's layout has %d bits from bit %d in %d bytes", l.PackedBits, l.FirstBit, len(data))
		}
		return shiftBits(data, l.FirstBit, l.PackedBits), nil
	}
	return data, nil
}

// layout is the FrameLayout of part, a range of native frame i or of part of
// it.
func (r *FrameReader) layout(part encaps.Range, i int) FrameLayout {
	l := FrameLayout{Offset: part.Offset, Length: part.Length, FrameLength: part.Length}
	if r.swap > 1 {
		unit := int64(r.swap)
		start := part.Offset - (part.Offset-r.value.Offset)%unit
		end := part.Offset + part.Length
		end += (unit - (end-r.value.Offset)%unit) % unit
		end = min(end, r.value.Offset+r.value.Length)
		l.Offset, l.Length, l.Start, l.SwapWidth = start, end-start, part.Offset-start, r.swap
	}
	if r.packed > 0 {
		l.FirstBit, l.PackedBits = r.firstBit[i], r.packed
	}
	return l
}
