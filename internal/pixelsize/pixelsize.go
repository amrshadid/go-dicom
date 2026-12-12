// Package pixelsize holds the rule for how many bits a frame of pixel data
// takes, which the file reader (to find native frames in a file) and the
// dataset package (to say what decoding produces) share, so the two cannot
// disagree about an image.
package pixelsize

import "math/bits"

// FrameBits is the bits of one frame of rows x columns pixels of samples
// samples of bitsAllocated bits, and false when that does not fit an int64
// or a dimension is not positive.
func FrameBits(rows, columns, samples, bitsAllocated int) (int64, bool) {
	total := uint64(1)
	for _, n := range []int{rows, columns, samples, bitsAllocated} {
		if n <= 0 {
			return 0, false
		}
		hi, lo := bits.Mul64(total, uint64(n))
		if hi != 0 || lo > 1<<63-1 {
			return 0, false
		}
		total = lo
	}
	return int64(total), true
}

// NativeSubsampled reports whether native pixel data of this description
// stores chroma for every second pixel only: 8-bit YBR_FULL_422 (or the
// retired YBR_PARTIAL_422, PS 3.3-1998 C.7.6.3.1.2) of three
// samples, laid out Y1 Y2 Cb Cr for each pair of pixels (PS3.5 8.2.1), so
// a frame takes two thirds of the bits Samples per Pixel says. Decoding
// gives every pixel its chroma, and takes the full count.
func NativeSubsampled(photometric string, samples, bitsAllocated int) bool {
	return (photometric == "YBR_FULL_422" || photometric == "YBR_PARTIAL_422") && samples == 3 && bitsAllocated == 8
}

// Bytes is bits rounded up to whole bytes.
func Bytes(bits int64) int64 {
	return bits/8 + min(bits%8, 1)
}

// Mul multiplies two non-negative counts, and reports false on overflow.
func Mul(a, b int64) (int64, bool) {
	if a < 0 || b < 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi != 0 || lo > 1<<63-1 {
		return 0, false
	}
	return int64(lo), true
}
