package dataset

import "math"

// Single-bit pixel data (Bits Allocated 1: segmentations, overlays, the
// bi-level Secondary Capture) is stored as one run of bits for all the
// frames. Sample i of the value is bit i%8 of byte i/8, counting from the
// least significant bit, and frame k begins at bit k x Rows x Columns of the
// run: there is no padding between rows or between frames (PS3.5 8.1.1 and
// Annex D.1). A frame whose size is not a multiple of eight therefore starts
// inside a byte. These are the one implementation of that layout: the reader
// of 1-bit frames, the Deflated Image Frame Compression encoder and the
// writers of Segmentation and Secondary Capture objects all use it.

// PackBits packs 1-bit frames into native Pixel Data. Each plane holds
// rows x cols samples, one per element in row order; a nonzero sample is 1.
// The frames run on from one another with no padding (PS3.5 8.1.1), so the
// result is (len(planes) x rows x cols + 7) / 8 bytes, the last one padded
// with zero bits. The value of a Pixel Data element is even in length
// (PS3.5 7.1.1): the caller pads it, as dataelem.PadToEven does.
//
// It returns nil when there is nothing to pack or a plane is not rows x cols
// samples, since a short plane would shift every bit after it; a writer
// checks its planes first and says which one is wrong.
func PackBits(planes [][]uint8, rows, cols int) []byte {
	perFrame, ok := frameBitCount(rows, cols)
	if !ok || len(planes) == 0 || len(planes) > math.MaxInt/perFrame {
		return nil
	}
	for _, p := range planes {
		if len(p) != perFrame {
			return nil
		}
	}
	out := make([]byte, (len(planes)*perFrame+7)/8)
	bit := 0
	for _, p := range planes {
		for _, v := range p {
			if v != 0 {
				out[bit>>3] |= 1 << (bit & 7)
			}
			bit++
		}
	}
	return out
}

// UnpackFrameBits reads frame number frame (counted from 0) of 1-bit native
// Pixel Data as rows x cols samples, each 0 or 1, in row order: the inverse
// of PackBits for one frame. It starts at bit frame x rows x cols of data, so
// it reads a frame that does not begin on a byte boundary.
//
// It returns nil when data does not hold the whole frame, or the arguments
// are not a frame (a negative index, no rows or columns, a size that
// overflows), rather than a short or wrong frame.
func UnpackFrameBits(data []byte, frame, rows, cols int) []uint8 {
	perFrame, ok := frameBitCount(rows, cols)
	if !ok || frame < 0 || frame > math.MaxInt/perFrame-1 {
		return nil
	}
	if len(data) > math.MaxInt/8 {
		return nil
	}
	first := frame * perFrame
	if first+perFrame > len(data)*8 {
		return nil
	}
	out := make([]uint8, perFrame)
	for i := range out {
		bit := first + i
		out[i] = data[bit>>3] >> (bit & 7) & 1
	}
	return out
}

// frameBitCount is the samples of a frame of rows x cols, and false when
// either is not positive or the product does not fit in an int.
func frameBitCount(rows, cols int) (int, bool) {
	if rows <= 0 || cols <= 0 || rows > math.MaxInt/cols {
		return 0, false
	}
	return rows * cols, true
}

// copyBits copies n bits of src, starting at bit srcBit, onto dst starting at
// bit dstBit, and leaves the other bits of dst as they were. Bits are counted
// as the run above counts them, from the least significant bit of byte 0.
// Both must hold the bits named.
func copyBits(dst []byte, dstBit int, src []byte, srcBit, n int) {
	if dstBit%8 == 0 && srcBit%8 == 0 {
		whole := n / 8
		copy(dst[dstBit/8:], src[srcBit/8:srcBit/8+whole])
		dstBit, srcBit, n = dstBit+whole*8, srcBit+whole*8, n-whole*8
	}
	for i := 0; i < n; i++ {
		from, to := srcBit+i, dstBit+i
		dst[to>>3] = dst[to>>3]&^(1<<(to&7)) | (src[from>>3]>>(from&7)&1)<<(to&7)
	}
}
