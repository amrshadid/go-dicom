package dataset

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/tag"
)

// RecompressRedactingRegionsWith fills the regions in every frame, as
// DecompressRedactingRegionsWith does, and codes each filled frame again in
// the transfer syntax it is held in, losslessly, so that the image keeps its
// compression (PS3.15 E.3.1 asks only that the pixels be cleaned). It
// reports whether the syntax was kept.
//
// The work is a frame at a time: a frame is decoded, filled, coded by the
// library's coder for the syntax (PixelEncoderFor), the same one
// CompressRLELosslessInPlace and the others use, and only its coded bytes
// are kept before the next is decoded. Beside the stored image and the coded
// result, about one decoded frame is held, where decoding the image whole
// holds all of them.
//
// The syntaxes kept are those with a lossless coder: RLE Lossless, JPEG-LS
// Lossless, JPEG-LS Near-Lossless (coded at NEAR 0), JPEG Lossless
// (Process 14 and Selection Value 1), JPEG 2000 and HTJ2K lossless (Part 1
// and Part 2), JPEG XL Lossless and JPEG XL (at distance 0), and Deflated
// Image Frame Compression. Each frame's codestream declares the depth its
// own samples need, as the coder chooses it for a whole image. For any
// other encapsulated syntax, a lossy one that cannot be coded again without
// a second loss (JPEG Baseline, JPEG 2000 .91, HTJ2K .203) or one with no
// coder, the image is left native, exactly as
// DecompressRedactingRegionsWith leaves it, and false is returned. Native
// Pixel Data is filled in place, and true is returned: its syntax is kept.
// Pixel Data left in the file the data set was read from is filled and
// decoded as it is written (DecompressRedactingRegionsWith), so it is left
// native and false is returned.
//
// The attributes change as the syntax's coder changes them (a color JPEG
// 2000 image becomes YBR_RCT, Planar Configuration 0); Lossy Image
// Compression and the UIDs are not touched. On an error nothing is changed.
func (ds *Dataset) RecompressRedactingRegionsWith(options RedactOptions, regions ...PixelRegion) (bool, error) {
	return ds.recompressRedacting(context.Background(), regions, &options)
}

// recompressRedacting is RecompressRedactingRegionsWith under ctx.
func (ds *Dataset) recompressRedacting(ctx context.Context, regions []PixelRegion, options *RedactOptions) (bool, error) {
	syntax := ds.TransferSyntaxUID()
	elem, ok := ds.Get(pixelDataTag)
	if !ok || pendingOf(elem) != nil {
		return true, ds.redactWith(-1, regions, options)
	}
	if _, inFile := elem.GetValue().(dataelem.ValueInFile); inFile {
		return false, ds.decompressRedacting(regions, options)
	}
	stored, err := extractBytesValue(elem)
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	compression, compressed := ds.pixelCompression(stored, info)
	if !compressed {
		return true, ds.redactWith(-1, regions, options)
	}
	encoder, ok := PixelEncoderFor(syntax)
	if compression == "" || compression == compress.DEFLATE || !ok || encoder.Loses(EncoderParams{}) {
		return false, ds.decompressRedacting(regions, options)
	}
	if len(regions) == 0 && (options == nil || len(options.Masks) == 0) {
		return false, fmt.Errorf("redact: no region given")
	}

	// The image as one frame decodes, which is what the regions are placed
	// in and what the coder is given.
	described := ds.cloneWithoutPixelData()
	describeDecompressed(described, info)
	after, err := described.GetPixelDataInfo()
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	size := int64(after.BytesPerFrame) * int64(after.NumberOfFrames)
	fill, err := newRegionFill(described, after, -1, regions, size, options)
	if err != nil {
		return false, err
	}
	// The data set one frame is coded in: the decoded image's attributes,
	// one frame.
	one := described.Clone()
	one.Remove(tag.New(0x0028, 0x0008))

	// The stored frames, found in the stored bytes without copying them
	// (a frame cut into several fragments is joined, one at a time).
	src := bytes.NewReader(stored)
	items, err := encaps.ItemRanges(src, 0, int64(len(stored)))
	if err != nil {
		return false, err
	}
	extended, err := ds.extendedOffsetTable()(src)
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	ranges, err := encaps.FrameRanges(src, items, extended, info.NumberOfFrames)
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	storedFrame := func(i int) []byte {
		if parts := ranges[i]; len(parts) == 1 {
			return stored[parts[0].Offset : parts[0].Offset+parts[0].Length]
		}
		var joined []byte
		for _, part := range ranges[i] {
			joined = append(joined, stored[part.Offset:part.Offset+part.Length]...)
		}
		return joined
	}

	// The result is written as it is coded: a Basic Offset Table of one
	// entry a frame, filled in at the end, then each frame's items as its
	// coder wrote them. Its room is the stored size, which a lossless
	// coding of nearly the same samples comes close to (a filled region
	// codes smaller).
	n := info.NumberOfFrames
	out := make([]byte, 8+4*n, 8+4*n+len(stored))
	offsets := make([]uint64, n)
	var last *Dataset
	vr := dataelem.OB
	if after.BitsAllocated > 8 {
		vr = dataelem.OW
	}
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		frame, err := decompressPixelFrameContext(ctx, compression, storedFrame(i), info)
		if err != nil {
			return false, fmt.Errorf("redact: decoding %s frame %d: %w", compression, i, err)
		}
		if len(frame) < after.BytesPerFrame {
			return false, fmt.Errorf("redact: frame %d decodes to %d bytes and a frame is %d", i, len(frame), after.BytesPerFrame)
		}
		frame = frame[:after.BytesPerFrame]
		fill.apply(frame, int64(i)*int64(after.BytesPerFrame))
		last = one.Clone()
		_ = last.Add(dataelem.NewDataElement(pixelDataTag, vr, frame))
		if err := encoder.EncodeInPlaceContext(ctx, last, EncoderParams{}); err != nil {
			return false, fmt.Errorf("redact: coding frame %d as %s again: %w", i, encoder.Name, err)
		}
		items, err := frameItems(last)
		if err != nil {
			return false, fmt.Errorf("redact: frame %d: %w", i, err)
		}
		offsets[i] = uint64(len(out) - (8 + 4*n))
		if len(out)+len(items) > cap(out) {
			// Coded larger than stored: room for an eighth more, not
			// the doubling append would give a large image.
			grown := make([]byte, len(out), len(out)+len(items)+len(stored)/8)
			copy(grown, out)
			out = grown
		}
		out = append(out, items...)
		// Only the coded bytes stay: the decoded frame and the data set
		// that held it are let go before the next frame is decoded.
		last = last.cloneWithoutPixelData()
	}
	if end := uint64(len(out) - (8 + 4*n)); end <= math.MaxUint32 {
		table := make([]byte, 4*n)
		for i, off := range offsets {
			binary.LittleEndian.PutUint32(table[4*i:], uint32(off))
		}
		item, err := compress.ItemizeFragment(table, "<")
		if err != nil {
			return false, fmt.Errorf("redact: %w", err)
		}
		copy(out, item)
	} else {
		// Past what a 32-bit table counts the table is left empty, as
		// encapsulateFrames leaves it: the frames are found one a fragment.
		out = out[4*n:]
		copy(out, []byte{0xFE, 0xFF, 0x00, 0xE0, 0, 0, 0, 0})
	}
	encapsulated := out

	// Everything that can fail has; from here the data set changes.
	// The result is handed over, not copied: it is not shared.
	replaceElement(ds, pixelDataTag, dataelem.OB, encapsulated)
	ds.Remove(tag.New(0x7FE0, 0x0001)) // the Extended Offset Table, which no longer applies
	ds.Remove(tag.New(0x7FE0, 0x0002))
	ds.describeCoded(last, info, "")
	return true, nil
}

// frameItems returns the items of a one-frame data set's encapsulated
// Pixel Data after its Basic Offset Table: the frame's fragments, each with
// its item header and padded as its coder wrote them.
func frameItems(one *Dataset) ([]byte, error) {
	elem, ok := one.Get(pixelDataTag)
	if !ok {
		return nil, fmt.Errorf("the coder left no Pixel Data")
	}
	value, err := extractBytesValue(elem)
	if err != nil {
		return nil, err
	}
	if len(value) < 8 || binary.LittleEndian.Uint16(value) != 0xFFFE || binary.LittleEndian.Uint16(value[2:]) != 0xE000 {
		return nil, fmt.Errorf("the coder's Pixel Data does not start with a Basic Offset Table")
	}
	table := uint64(binary.LittleEndian.Uint32(value[4:]))
	if 8+table > uint64(len(value)) {
		return nil, fmt.Errorf("the coder's Basic Offset Table runs past its Pixel Data")
	}
	return value[8+table:], nil
}
