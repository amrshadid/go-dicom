package h264

import (
	"encoding/binary"
	"math/bits"
)

// reader reads an RBSP most significant bit first. Bits past the end read
// as 0, and over reports a read that went past it, which the slice decoder
// checks after each macroblock.
type reader struct {
	data []byte
	pos  int // in bits
}

// window is the 64 bits from pos, zero past the end.
func (r *reader) window() uint64 {
	at := r.pos >> 3
	var w uint64
	if at+8 <= len(r.data) {
		w = binary.BigEndian.Uint64(r.data[at:])
	} else {
		for i := 0; i < 8; i++ {
			w <<= 8
			if at+i < len(r.data) {
				w |= uint64(r.data[at+i])
			}
		}
	}
	return w << (r.pos & 7)
}

// peek returns the next n bits, 1 to 32, without reading them.
func (r *reader) peek(n int) uint32 { return uint32(r.window() >> (64 - n)) }

func (r *reader) skip(n int) { r.pos += n }

// u reads n bits, 0 to 32.
func (r *reader) u(n int) uint32 {
	if n == 0 {
		return 0
	}
	v := r.peek(n)
	r.pos += n
	return v
}

func (r *reader) bit() uint32 {
	at := r.pos >> 3
	var v uint32
	if at < len(r.data) {
		v = uint32(r.data[at]>>(7-r.pos&7)) & 1
	}
	r.pos++
	return v
}

func (r *reader) flag() bool { return r.bit() == 1 }

// ue reads an Exp-Golomb code ue(v) (9.1) of up to 32 leading zeros.
func (r *reader) ue() uint32 {
	w := r.window()
	zeros := bits.LeadingZeros64(w)
	if zeros > 31 {
		r.pos += 64
		return 0
	}
	if 2*zeros+1 <= 64 {
		r.pos += 2*zeros + 1
		return uint32(w>>(63-2*zeros)) - 1
	}
	r.pos += zeros + 1
	return (1<<zeros - 1) + r.u(zeros)
}

// se reads se(v).
func (r *reader) se() int32 {
	k := r.ue()
	if k&1 == 1 {
		return int32((k + 1) >> 1)
	}
	return -int32(k >> 1)
}

// over reports whether a read went past the end of the data.
func (r *reader) over() bool { return r.pos > len(r.data)*8 }

// moreRBSPData is more_rbsp_data() (7.2): whether anything but the
// rbsp_stop_one_bit and the zero bits after it is left.
func (r *reader) moreRBSPData() bool {
	last := len(r.data) - 1
	for last >= 0 && r.data[last] == 0 {
		last--
	}
	if last < 0 {
		return false
	}
	stop := last*8 + 7 - bits.TrailingZeros8(r.data[last])
	return r.pos < stop
}

// align moves to the next byte boundary.
func (r *reader) align() { r.pos = (r.pos + 7) &^ 7 }
