package h264

import (
	"errors"
	"math/bits"
)

// cabac is the arithmetic decoding engine of H.264 9.3.1.2 and 9.3.3.2,
// with the context variables of a slice. It reads r one bit per
// renormalisation step, as the standard's decoder does, so r is exactly
// past the bits the engine has consumed: what pcm_alignment_zero_bit and
// the PCM samples after an I_PCM mb_type need.
type cabac struct {
	r        *reader
	rng, off uint32
	state    [1024]uint8 // pStateIdx << 1 | valMPS
}

var errCABACInit = errors.New("h264: the arithmetic decoder starts with codIOffset 510 or 511")

// start initializes the decoding engine at r's position (9.3.1.2).
func (c *cabac) start() error {
	c.rng = 510
	c.off = c.r.U(9)
	if c.off >= 510 {
		return errCABACInit
	}
	return nil
}

// initContexts sets every context variable from the I slice table for
// SliceQPY qp (9.3.1.1).
func (c *cabac) initContexts(qp int) {
	qp = min(max(qp, 0), 51)
	for i, mn := range cabacInitI {
		pre := (int(mn[0])*qp)>>4 + int(mn[1])
		pre = min(max(pre, 1), 126)
		if pre <= 63 {
			c.state[i] = uint8(63-pre) << 1
		} else {
			c.state[i] = uint8(pre-64)<<1 | 1
		}
	}
}

// decision decodes one bin with context ctxIdx (9.3.3.2.1).
func (c *cabac) decision(ctxIdx int) int {
	s := c.state[ctxIdx]
	p, mps := s>>1, int(s&1)
	lps := uint32(rangeTabLPS[p][(c.rng>>6)&3])
	c.rng -= lps
	var bin int
	if c.off >= c.rng {
		bin = 1 - mps
		c.off -= c.rng
		c.rng = lps
		if p == 0 {
			mps = 1 - mps
		}
		c.state[ctxIdx] = transIdxLPS[p]<<1 | uint8(mps)
	} else {
		bin = mps
		if p < 62 {
			p++
		}
		c.state[ctxIdx] = p<<1 | uint8(mps)
	}
	if c.rng < 256 {
		n := bits.LeadingZeros32(c.rng) - 23
		c.rng <<= n
		c.off = c.off<<n | c.r.U(n)
	}
	return bin
}

// bypass decodes one equiprobable bin (9.3.3.2.3).
func (c *cabac) bypass() int {
	c.off = c.off<<1 | c.r.Bit()
	if c.off >= c.rng {
		c.off -= c.rng
		return 1
	}
	return 0
}

// terminate decodes a bin with ctxIdx 276 (9.3.3.2.2.3): end_of_slice_flag
// and the I_PCM bin of mb_type. On 1 nothing more is read, and r is past
// the last bit of the arithmetic code.
func (c *cabac) terminate() int {
	c.rng -= 2
	if c.off >= c.rng {
		return 1
	}
	if c.rng < 256 {
		n := bits.LeadingZeros32(c.rng) - 23
		c.rng <<= n
		c.off = c.off<<n | c.r.U(n)
	}
	return 0
}
