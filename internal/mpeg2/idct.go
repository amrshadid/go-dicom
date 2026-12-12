package mpeg2

// The inverse DCT of ISO/IEC 13818-2 7.5 and Annex A. MPEG-2 does not fix
// the arithmetic of the IDCT: any that meets the accuracy of IEEE 1180-1990
// (Annex A) conforms, so two conforming decoders can differ by a level, and
// with mismatch control (7.4.4) the drift stays bounded. This one is the
// integer separable transform that the widest used software decoder calls
// "simple": 13 fractional bits for the cosines, rows first with rounding at
// 11 bits, then columns at 20. It meets IEEE 1180, and decoding with it
// gives, sample for sample, what that decoder gives, which is how this
// package is checked bit for bit and not only within a tolerance.

// The cosines cos(k*pi/16)*sqrt(2)*2^14, rounded; w4 is one less, so that a
// DC-only row is exact under the shift.
const (
	w1 = 22725
	w2 = 21407
	w3 = 19266
	w4 = 16383
	w5 = 12873
	w6 = 8867
	w7 = 4520

	rowShift = 11
	colShift = 20
)

// idctRow transforms one row of eight coefficients in place. The results are
// kept to 16 bits, as the coefficients are.
func idctRow(b []int16) {
	_ = b[7]
	if b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] == 0 {
		dc := int16(int32(b[0]) << 3)
		for i := range b[:8] {
			b[i] = dc
		}
		return
	}
	x0, x1, x2, x3 := int32(b[0]), int32(b[1]), int32(b[2]), int32(b[3])
	x4, x5, x6, x7 := int32(b[4]), int32(b[5]), int32(b[6]), int32(b[7])

	a0 := w4*x0 + 1<<(rowShift-1)
	a1, a2, a3 := a0, a0, a0
	a0 += w2 * x2
	a1 += w6 * x2
	a2 -= w6 * x2
	a3 -= w2 * x2

	b0 := w1*x1 + w3*x3
	b1 := w3*x1 - w7*x3
	b2 := w5*x1 - w1*x3
	b3 := w7*x1 - w5*x3

	a0 += w4*x4 + w6*x6
	a1 += -w4*x4 - w2*x6
	a2 += -w4*x4 + w2*x6
	a3 += w4*x4 - w6*x6

	b0 += w5*x5 + w7*x7
	b1 += -w1*x5 - w5*x7
	b2 += w7*x5 + w3*x7
	b3 += w3*x5 - w1*x7

	b[0] = int16((a0 + b0) >> rowShift)
	b[7] = int16((a0 - b0) >> rowShift)
	b[1] = int16((a1 + b1) >> rowShift)
	b[6] = int16((a1 - b1) >> rowShift)
	b[2] = int16((a2 + b2) >> rowShift)
	b[5] = int16((a2 - b2) >> rowShift)
	b[3] = int16((a3 + b3) >> rowShift)
	b[4] = int16((a3 - b3) >> rowShift)
}

// idctCol transforms column c of a block whose rows are done, giving the
// eight samples of the column.
func idctCol(b *[64]int16, c int, out *[8]int32) {
	x0, x1, x2, x3 := int32(b[c]), int32(b[8+c]), int32(b[16+c]), int32(b[24+c])
	x4, x5, x6, x7 := int32(b[32+c]), int32(b[40+c]), int32(b[48+c]), int32(b[56+c])

	// (1<<(colShift-1))/w4 is 32: the rounding term folded into the DC.
	a0 := w4 * (x0 + (1<<(colShift-1))/w4)
	a1, a2, a3 := a0, a0, a0
	a0 += w2 * x2
	a1 += w6 * x2
	a2 -= w6 * x2
	a3 -= w2 * x2

	b0 := w1*x1 + w3*x3
	b1 := w3*x1 - w7*x3
	b2 := w5*x1 - w1*x3
	b3 := w7*x1 - w5*x3

	a0 += w4 * x4
	a1 -= w4 * x4
	a2 -= w4 * x4
	a3 += w4 * x4

	b0 += w5*x5 + w7*x7
	b1 += -w1*x5 - w5*x7
	b2 += w7*x5 + w3*x7
	b3 += w3*x5 - w1*x7

	a0 += w6 * x6
	a1 -= w2 * x6
	a2 += w2 * x6
	a3 -= w6 * x6

	out[0] = (a0 + b0) >> colShift
	out[7] = (a0 - b0) >> colShift
	out[1] = (a1 + b1) >> colShift
	out[6] = (a1 - b1) >> colShift
	out[2] = (a2 + b2) >> colShift
	out[5] = (a2 - b2) >> colShift
	out[3] = (a3 + b3) >> colShift
	out[4] = (a3 - b3) >> colShift
}

// clip8 saturates a sample to 0..255.
func clip8(v int32) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// idctPut transforms a block and stores it as the samples of an intra block,
// saturated to 0..255 (7.5): eight rows of dst, stride apart.
func idctPut(b *[64]int16, dst []uint8, stride int) {
	for r := 0; r < 8; r++ {
		idctRow(b[r*8 : r*8+8])
	}
	var col [8]int32
	for c := 0; c < 8; c++ {
		idctCol(b, c, &col)
		for r := 0; r < 8; r++ {
			dst[r*stride+c] = clip8(col[r])
		}
	}
}

// idctAdd transforms a block and adds it to the prediction in dst,
// saturating the sum to 0..255 (7.6.8). Saturating the IDCT output to
// -256..255 first, as 7.5 says, gives the same sum for every prediction in
// 0..255, so it is left out.
func idctAdd(b *[64]int16, dst []uint8, stride int) {
	for r := 0; r < 8; r++ {
		idctRow(b[r*8 : r*8+8])
	}
	var col [8]int32
	for c := 0; c < 8; c++ {
		idctCol(b, c, &col)
		for r := 0; r < 8; r++ {
			dst[r*stride+c] = clip8(int32(dst[r*stride+c]) + col[r])
		}
	}
}
