// Package cabac is the arithmetic decoding engine that ITU-T H.264 (9.3.1.2,
// 9.3.3.2) and ITU-T H.265 (9.3.2.6, 9.3.4.3) share: the same range table,
// the same state transitions and the same renormalization. Each decoder
// keeps its own context variables, a byte each (pStateIdx << 1 | valMps),
// and its own syntax; only the engine is here.
//
// The engine reads its bitread.Reader one bit per renormalization step, as
// the standards' decoders do, so the reader is exactly past the bits the
// engine has consumed: what the PCM samples after an I_PCM macroblock or a
// pcm_flag, and the byte alignment at the end of a substream, need.
package cabac

import (
	"errors"
	"math/bits"

	"github.com/amrshadid/go-dicom/internal/bitread"
)

// ErrStart is an arithmetic code that starts with codIOffset 510 or 511,
// which no encoder writes (H.264 9.3.1.2, H.265 9.3.2.6).
var ErrStart = errors.New("the arithmetic decoder starts with codIOffset 510 or 511")

// Decoder is the decoding engine: codIRange and codIOffset, and the reader
// they are refilled from.
type Decoder struct {
	R        *bitread.Reader
	rng, off uint32
}

// Start initializes the engine at R's position.
func (d *Decoder) Start() error {
	d.rng = 510
	d.off = d.R.U(9)
	if d.off >= 510 {
		return ErrStart
	}
	return nil
}

// State is a context variable initialized from m and n for slice QP qp
// (H.264 9-5, H.265 9-6).
func State(m, n, qp int) uint8 {
	qp = min(max(qp, 0), 51)
	pre := min(max((m*qp)>>4+n, 1), 126)
	if pre <= 63 {
		return uint8(63-pre) << 1
	}
	return uint8(pre-64)<<1 | 1
}

// Decision decodes one bin with the context variable s, which it updates
// (H.264 9.3.3.2.1, H.265 9.3.4.3.2).
func (d *Decoder) Decision(s *uint8) int {
	p, mps := *s>>1, int(*s&1)
	lps := uint32(rangeTabLPS[p][(d.rng>>6)&3])
	d.rng -= lps
	var bin int
	if d.off >= d.rng {
		bin = 1 - mps
		d.off -= d.rng
		d.rng = lps
		if p == 0 {
			mps = 1 - mps
		}
		*s = transIdxLPS[p]<<1 | uint8(mps)
	} else {
		bin = mps
		if p < 62 {
			p++
		}
		*s = p<<1 | uint8(mps)
	}
	if d.rng < 256 {
		n := bits.LeadingZeros32(d.rng) - 23
		d.rng <<= n
		d.off = d.off<<n | d.R.U(n)
	}
	return bin
}

// Bypass decodes one equiprobable bin (H.264 9.3.3.2.3, H.265 9.3.4.3.4).
func (d *Decoder) Bypass() int {
	d.off = d.off<<1 | d.R.Bit()
	if d.off >= d.rng {
		d.off -= d.rng
		return 1
	}
	return 0
}

// Align is the alignment process before aligned bypass decoding of H.265
// (9.3.4.3.6), for cabac_bypass_alignment_enabled_flag: ivlCurrRange
// becomes 256.
func (d *Decoder) Align() { d.rng = 256 }

// Bypasses decodes n equiprobable bins, the first the most significant.
func (d *Decoder) Bypasses(n int) int {
	v := 0
	for range n {
		v = v<<1 | d.Bypass()
	}
	return v
}

// Terminate decodes a bin before termination (H.264 9.3.3.2.2.3, H.265
// 9.3.4.3.5). On 1 nothing more is read, and R is past the last bit of the
// arithmetic code.
func (d *Decoder) Terminate() int {
	d.rng -= 2
	if d.off >= d.rng {
		return 1
	}
	if d.rng < 256 {
		n := bits.LeadingZeros32(d.rng) - 23
		d.rng <<= n
		d.off = d.off<<n | d.R.U(n)
	}
	return 0
}

// rangeTabLPS is H.264 Table 9-44 and H.265 Table 9-52, by pStateIdx and
// qCodIRangeIdx.
var rangeTabLPS = [64][4]uint8{
	{128, 176, 208, 240},
	{128, 167, 197, 227},
	{128, 158, 187, 216},
	{123, 150, 178, 205},
	{116, 142, 169, 195},
	{111, 135, 160, 185},
	{105, 128, 152, 175},
	{100, 122, 144, 166},
	{95, 116, 137, 158},
	{90, 110, 130, 150},
	{85, 104, 123, 142},
	{81, 99, 117, 135},
	{77, 94, 111, 128},
	{73, 89, 105, 122},
	{69, 85, 100, 116},
	{66, 80, 95, 110},
	{62, 76, 90, 104},
	{59, 72, 86, 99},
	{56, 69, 81, 94},
	{53, 65, 77, 89},
	{51, 62, 73, 85},
	{48, 59, 69, 80},
	{46, 56, 66, 76},
	{43, 53, 63, 72},
	{41, 50, 59, 69},
	{39, 48, 56, 65},
	{37, 45, 54, 62},
	{35, 43, 51, 59},
	{33, 41, 48, 56},
	{32, 39, 46, 53},
	{30, 37, 43, 50},
	{29, 35, 41, 48},
	{27, 33, 39, 45},
	{26, 31, 37, 43},
	{24, 30, 35, 41},
	{23, 28, 33, 39},
	{22, 27, 32, 37},
	{21, 26, 30, 35},
	{20, 24, 29, 33},
	{19, 23, 27, 31},
	{18, 22, 26, 30},
	{17, 21, 25, 28},
	{16, 20, 23, 27},
	{15, 19, 22, 25},
	{14, 18, 21, 24},
	{14, 17, 20, 23},
	{13, 16, 19, 22},
	{12, 15, 18, 21},
	{12, 14, 17, 20},
	{11, 14, 16, 19},
	{11, 13, 15, 18},
	{10, 12, 15, 17},
	{10, 12, 14, 16},
	{9, 11, 13, 15},
	{9, 11, 12, 14},
	{8, 10, 12, 14},
	{8, 9, 11, 13},
	{7, 9, 11, 12},
	{7, 9, 10, 12},
	{7, 8, 10, 11},
	{6, 8, 9, 11},
	{6, 7, 9, 10},
	{6, 7, 8, 9},
	{2, 2, 2, 2},
}

// transIdxLPS is H.264 Table 9-45's and H.265 Table 9-53's transIdxLPS;
// transIdxMps is min(pStateIdx+1, 62) below 63.
var transIdxLPS = [64]uint8{
	0, 0, 1, 2, 2, 4, 4, 5, 6, 7, 8, 9, 9, 11, 11, 12,
	13, 13, 15, 15, 16, 16, 18, 18, 19, 19, 21, 21, 22, 22, 23, 24,
	24, 25, 26, 26, 27, 27, 28, 29, 29, 30, 30, 30, 31, 32, 32, 33,
	33, 33, 34, 34, 35, 35, 35, 36, 36, 36, 37, 37, 37, 38, 38, 63,
}
