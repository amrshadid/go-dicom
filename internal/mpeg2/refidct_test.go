package mpeg2

import "math"

// The IEEE 1180 reference IDCT, double precision and separable, as the MSSG
// reference decoder of ISO/IEC TR 13818-5 computes it with its -r option:
// decoding with it gives what that decoder gives, which is how the parts of
// this package other than its own IDCT are checked against a second
// decoder. Every product is converted before it is added, so that no
// multiply-add is fused and the sums round as the C code's do.

// refCos is c[freq][time] = scale * cos(pi/8 * freq * (time + 0.5)), with
// scale sqrt(1/8) for freq 0 and 1/2 otherwise, as the reference decoder's
// C library computes it. The cosines are written out because math.Cos
// rounds 15 of them one unit in the last place the other way, and the
// float sums of the reference IDCT turn such a unit into a level of
// difference at the odd sample that lies on a rounding tie.
var refCos = [8][8]float64{
	{0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2, 0x1.6a09e667f3bcdp-2},
	{0x1.f6297cff75cbp-2, 0x1.a9b66290ea1a3p-2, 0x1.1c73b39ae68c9p-2, 0x1.8f8b83c69a60dp-4, -0x1.8f8b83c69a608p-4, -0x1.1c73b39ae68c6p-2, -0x1.a9b66290ea1a4p-2, -0x1.f6297cff75cbp-2},
	{0x1.d906bcf328d46p-2, 0x1.87de2a6aea964p-3, -0x1.87de2a6aea962p-3, -0x1.d906bcf328d46p-2, -0x1.d906bcf328d47p-2, -0x1.87de2a6aea96dp-3, 0x1.87de2a6aea967p-3, 0x1.d906bcf328d44p-2},
	{0x1.a9b66290ea1a3p-2, -0x1.8f8b83c69a608p-4, -0x1.f6297cff75cbp-2, -0x1.1c73b39ae68c8p-2, 0x1.1c73b39ae68c5p-2, 0x1.f6297cff75cbp-2, 0x1.8f8b83c69a61dp-4, -0x1.a9b66290ea1a2p-2},
	{0x1.6a09e667f3bcdp-2, -0x1.6a09e667f3bccp-2, -0x1.6a09e667f3bcep-2, 0x1.6a09e667f3bcbp-2, 0x1.6a09e667f3bcep-2, -0x1.6a09e667f3bc5p-2, -0x1.6a09e667f3bcap-2, 0x1.6a09e667f3bc4p-2},
	{0x1.1c73b39ae68c9p-2, -0x1.f6297cff75cbp-2, 0x1.8f8b83c69a60cp-4, 0x1.a9b66290ea1a5p-2, -0x1.a9b66290ea1a2p-2, -0x1.8f8b83c69a602p-4, 0x1.f6297cff75cb2p-2, -0x1.1c73b39ae68c2p-2},
	{0x1.87de2a6aea964p-3, -0x1.d906bcf328d47p-2, 0x1.d906bcf328d44p-2, -0x1.87de2a6aea965p-3, -0x1.87de2a6aea971p-3, 0x1.d906bcf328d46p-2, -0x1.d906bcf328d43p-2, 0x1.87de2a6aea95fp-3},
	{0x1.8f8b83c69a60dp-4, -0x1.1c73b39ae68c8p-2, 0x1.a9b66290ea1a5p-2, -0x1.f6297cff75cb2p-2, 0x1.f6297cff75cbp-2, -0x1.a9b66290ea1a1p-2, 0x1.1c73b39ae68c2p-2, -0x1.8f8b83c69a616p-4},
}

// refIDCT transforms a block into samples saturated to -256..255.
func refIDCT(b *[64]int16) (out [64]int32) {
	var tmp [64]float64
	for i := 0; i < 8; i++ {
		for j := 0; j < 8; j++ {
			p := 0.0
			for k := 0; k < 8; k++ {
				p += float64(refCos[k][j] * float64(b[8*i+k]))
			}
			tmp[8*i+j] = p
		}
	}
	for j := 0; j < 8; j++ {
		for i := 0; i < 8; i++ {
			p := 0.0
			for k := 0; k < 8; k++ {
				p += float64(refCos[k][i] * tmp[8*k+j])
			}
			v := int32(math.Floor(p + 0.5))
			out[8*i+j] = min(max(v, -256), 255)
		}
	}
	return out
}

// refPut stores an intra block as that decoder does: its DC predictors
// start at 0, not 2^(7+intra_dc_precision), and it adds 128 after the
// transform, so the DC term it transforms is 1024 less.
func refPut(b *[64]int16, dst []uint8, stride int) {
	b[0] -= 1024
	out := refIDCT(b)
	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			dst[r*stride+c] = clip8(out[r*8+c] + 128)
		}
	}
}

// refAdd adds a non-intra block to the prediction.
func refAdd(b *[64]int16, dst []uint8, stride int) {
	out := refIDCT(b)
	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			dst[r*stride+c] = clip8(int32(dst[r*stride+c]) + out[r*8+c])
		}
	}
}
