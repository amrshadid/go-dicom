// Package bitread reads a bitstream most significant bit first, as every
// syntax table of ISO/IEC 13818-2 (MPEG-2 video), ITU-T H.264 and ITU-T
// H.265 is written: fixed-length fields u(n), Exp-Golomb codes ue(v) and
// se(v) (H.264 9.1, H.265 9.2), byte alignment and more_rbsp_data().
//
// It is the one bit reader of the module's video code: internal/video's
// header parsers, internal/mpeg2 and internal/h264 build on it. It never
// panics and never reads outside its data: bits past the end read as 0,
// and Over reports that a read went past it, which a caller checks once
// after a run of reads rather than after each.
package bitread

import (
	"encoding/binary"
	"math/bits"
)

// Reader reads its data from a bit position. The zero Reader reads an
// empty stream.
type Reader struct {
	data []byte
	pos  int // in bits
}

// New returns a Reader of data from its first bit.
func New(data []byte) Reader { return Reader{data: data} }

// Reset makes r read data from bit pos.
func (r *Reader) Reset(data []byte, pos int) { r.data, r.pos = data, pos }

// Data is the data r reads.
func (r *Reader) Data() []byte { return r.data }

// Pos is the position of the next bit to read.
func (r *Reader) Pos() int { return r.pos }

// SetPos moves to bit pos.
func (r *Reader) SetPos(pos int) { r.pos = pos }

// Left is how many bits remain before the end, negative once a read has
// gone past it.
func (r *Reader) Left() int { return len(r.data)*8 - r.pos }

// Over reports whether a read has gone past the end of the data.
func (r *Reader) Over() bool { return r.pos > len(r.data)*8 }

// Window is the 64 bits from the position, zero past the end.
func (r *Reader) Window() uint64 {
	at := r.pos >> 3
	if at+8 <= len(r.data) && at >= 0 {
		return binary.BigEndian.Uint64(r.data[at:]) << (r.pos & 7)
	}
	return r.windowSlow(at)
}

// windowSlow is Window near the end of the data.
func (r *Reader) windowSlow(at int) uint64 {
	var w uint64
	for i := 0; i < 8; i++ {
		w <<= 8
		if at+i >= 0 && at+i < len(r.data) {
			w |= uint64(r.data[at+i])
		}
	}
	return w << (r.pos & 7)
}

// Peek returns the next n bits, 1 to 32, without reading them.
func (r *Reader) Peek(n int) uint32 { return uint32(r.Window() >> (64 - n)) }

// Skip moves on n bits.
func (r *Reader) Skip(n int) { r.pos += n }

// U reads n bits, 0 to 32, as an unsigned number.
func (r *Reader) U(n int) uint32 {
	if n == 0 {
		return 0
	}
	v := uint32(r.Window() >> (64 - n))
	r.pos += n
	return v
}

// Bit reads one bit.
func (r *Reader) Bit() uint32 {
	at := r.pos >> 3
	var v uint32
	if at >= 0 && at < len(r.data) {
		v = uint32(r.data[at]>>(7-r.pos&7)) & 1
	}
	r.pos++
	return v
}

// Flag reads one bit as a boolean.
func (r *Reader) Flag() bool { return r.Bit() == 1 }

// LeadingZeros is how many zero bits come next, up to 64, without reading
// them: the length of an Exp-Golomb code's prefix.
func (r *Reader) LeadingZeros() int { return bits.LeadingZeros64(r.Window()) }

// UE reads an Exp-Golomb code ue(v) of up to 31 leading zero bits. A
// longer prefix cannot stand for a value of 32 bits: it reads as 0 and
// moves past the end, so Over reports it.
func (r *Reader) UE() uint32 {
	w := r.Window()
	zeros := bits.LeadingZeros64(w)
	if zeros > 31 {
		r.pos = len(r.data)*8 + 1
		return 0
	}
	if 2*zeros+1 <= 57 {
		// Window holds at least 57 bits of the data.
		r.pos += 2*zeros + 1
		return uint32(w>>(63-2*zeros)) - 1
	}
	r.pos += zeros + 1
	return (1<<zeros - 1) + r.U(zeros)
}

// SE reads a signed Exp-Golomb code se(v).
func (r *Reader) SE() int32 {
	k := r.UE()
	if k&1 == 1 {
		return int32((k + 1) >> 1)
	}
	return -int32(k >> 1)
}

// Align moves to the next byte boundary.
func (r *Reader) Align() { r.pos = (r.pos + 7) &^ 7 }

// MoreRBSPData is more_rbsp_data() (H.264 7.2, H.265 7.2): whether
// anything but the rbsp_stop_one_bit and the zero bits after it is left.
func (r *Reader) MoreRBSPData() bool {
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
