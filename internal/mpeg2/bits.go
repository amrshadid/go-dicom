package mpeg2

import "encoding/binary"

// reader reads the slice data of ISO/IEC 13818-2 most significant bit
// first. It peeks up to 32 bits at a time, which the variable length codes
// of Annex B need, and never reads past its data: bits beyond the end read
// as 0, and over is set once a read has gone past it, which the slice
// decoder checks after each macroblock.
type reader struct {
	data []byte
	pos  int // in bits
}

// window is the 64 bits from pos, zero past the end of the data.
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

// skip reads n bits and drops them.
func (r *reader) skip(n int) { r.pos += n }

// u reads n bits, 1 to 32, as an unsigned number.
func (r *reader) u(n int) uint32 {
	v := r.peek(n)
	r.pos += n
	return v
}

// flag reads one bit.
func (r *reader) flag() bool { return r.u(1) == 1 }

// over reports whether a read has gone past the end of the data.
func (r *reader) over() bool { return r.pos > len(r.data)*8 }

// nextStartCodeAhead reports whether only zero bits are left before the
// end of the data or a start code prefix: the end of a slice (6.2.4), where
// next_start_code() follows the last macroblock.
func (r *reader) nextStartCodeAhead() bool {
	return r.pos >= len(r.data)*8 || r.peek(23) == 0
}
