package compress

import "math"

// yuvMatrix turns a decoded video's Y, Cb and Cr into R, G and B, as the
// stream's video usability information says (H.264 and H.265 Annex E,
// ISO/IEC 13818-2 6.3.6): by its matrix_coefficients (ITU-T H.273
// Table 4), limited or full range. Its terms are in 16-bit fixed point.
type yuvMatrix struct {
	identity, ycgco    bool
	y, c               int64 // the luma and chroma range scales
	crR, cbG, crG, cbB int64 // the matrix's terms, chroma scale included
	yOff               int64 // the luma offset at 8 bits: 16 limited, 0 full
}

// bt601Limited is the matrix of PS3.3 C.7.6.3.1.2's YBR_PARTIAL: ITU-R
// BT.601, Y from 16 to 235, Cb and Cr from 16 to 240. A stream that says
// nothing of its color is converted by it.
var bt601Limited = yuvMatrixFor(2, false)

// yuvMatrixFor is the conversion of matrix_coefficients matrix, full range
// or not. Matrices 1 (BT.709), 4 (FCC), 5 and 6 (BT.601), 7 (SMPTE 240M) and
// 9 (BT.2020) are applied by their Kr and Kb (H.273 equations 34 to 38), 0
// (identity, GBR) and 8 (YCgCo) by their own equations; 10 (BT.2020
// constant luminance) is taken as 9, and 2 (unspecified) and the matrices
// H.273 derives from the color primaries or defines otherwise as BT.601,
// which is what PS3.3 gives video in YBR_PARTIAL_420.
func yuvMatrixFor(matrix int, full bool) yuvMatrix {
	kr, kb := 0.299, 0.114
	var m yuvMatrix
	switch matrix {
	case 0:
		m.identity = true
	case 1:
		kr, kb = 0.2126, 0.0722
	case 4:
		kr, kb = 0.30, 0.11
	case 7:
		kr, kb = 0.212, 0.087
	case 8:
		m.ycgco = true
	case 9, 10:
		kr, kb = 0.2627, 0.0593
	}
	ys, cs := 255.0/219, 255.0/224
	m.yOff = 16
	if full {
		ys, cs, m.yOff = 1, 1, 0
	}
	fixed := func(f float64) int64 { return int64(math.Round(f * 65536)) }
	kg := 1 - kr - kb
	m.y, m.c = fixed(ys), fixed(cs)
	m.crR = fixed(2 * (1 - kr) * cs)
	m.cbB = fixed(2 * (1 - kb) * cs)
	m.cbG = fixed(2 * kb * (1 - kb) / kg * cs)
	m.crG = fixed(2 * kr * (1 - kr) / kg * cs)
	return m
}

// rgb converts one sample of bit depth bd, rounded to nearest and clamped
// to 0..2^bd-1.
func (m *yuvMatrix) rgb(y, cb, cr int32, bd int) (r, g, b uint16) {
	s := uint(bd - 8)
	yOff, mid := m.yOff<<s, int64(128)<<s
	top := int64(1)<<bd - 1
	c := func(x int64) uint16 {
		x = (x + 1<<15) >> 16
		if x < 0 {
			return 0
		}
		if x > top {
			return uint16(top)
		}
		return uint16(x)
	}
	l := m.y * (int64(y) - yOff)
	u, v := int64(cb)-mid, int64(cr)-mid
	switch {
	case m.identity:
		// G is coded as Y, B as Cb and R as Cr, each in the luma's range.
		return c(m.y * (int64(cr) - yOff)), c(l), c(m.y * (int64(cb) - yOff))
	case m.ycgco:
		// Cb carries Cg and Cr carries Co (H.273 equations 44 to 46).
		cg, co := m.c*u, m.c*v
		return c(l - cg + co), c(l + cg), c(l - cg - co)
	}
	return c(l + m.crR*v), c(l - m.cbG*u - m.crG*v), c(l + m.cbB*u)
}

// rgb8 is rgb for 8-bit samples.
func (m *yuvMatrix) rgb8(y, cb, cr uint8) (r, g, b uint8) {
	r16, g16, b16 := m.rgb(int32(y), int32(cb), int32(cr), 8)
	return uint8(r16), uint8(g16), uint8(b16)
}
