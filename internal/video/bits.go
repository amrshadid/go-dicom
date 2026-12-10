package video

import (
	"errors"
	"fmt"
)

// errBitsEnd is a syntax element that runs past the end of its payload.
var errBitsEnd = errors.New("the payload ends inside a syntax element")

// bits reads a bitstream payload most significant bit first, as every syntax
// table of ISO/IEC 13818-2, ITU-T H.264 and ITU-T H.265 is written: u(n),
// ue(v) and se(v) (H.264 7.2 and 9.1, H.265 7.2 and 9.2).
//
// It never panics and never reads past the payload: the first element that
// would sets err, every later read returns 0, and the parser checks err once
// it is done.
type bits struct {
	data []byte
	pos  int // in bits
	err  error
}

func newBits(data []byte) *bits { return &bits{data: data} }

// left is how many bits remain.
func (b *bits) left() int { return len(b.data)*8 - b.pos }

// u reads n bits, at most 32, as an unsigned number.
func (b *bits) u(n int) uint32 {
	if b.err != nil {
		return 0
	}
	if n > b.left() {
		b.err = errBitsEnd
		b.pos = len(b.data) * 8
		return 0
	}
	var v uint32
	for i := 0; i < n; i++ {
		v = v<<1 | uint32(b.data[b.pos>>3]>>(7-b.pos&7)&1)
		b.pos++
	}
	return v
}

// flag reads one bit as a boolean.
func (b *bits) flag() bool { return b.u(1) == 1 }

// skip moves on n bits.
func (b *bits) skip(n int) {
	if b.err != nil {
		return
	}
	if n < 0 || n > b.left() {
		b.err = errBitsEnd
		b.pos = len(b.data) * 8
		return
	}
	b.pos += n
}

// ue reads an Exp-Golomb coded unsigned number (H.264 9.1). A code longer
// than 32 leading zeros cannot stand for a value any syntax element takes,
// and is refused.
func (b *bits) ue() uint32 {
	if b.err != nil {
		return 0
	}
	zeros := 0
	for !b.flag() {
		if b.err != nil {
			return 0
		}
		zeros++
		if zeros > 31 {
			b.err = fmt.Errorf("an Exp-Golomb code with %d leading zero bits", zeros)
			return 0
		}
	}
	if zeros == 0 {
		return 0
	}
	return (1<<zeros - 1) + b.u(zeros)
}

// se reads a signed Exp-Golomb number (H.264 9.1.1).
func (b *bits) se() int32 {
	k := b.ue()
	if k&1 == 1 {
		return int32((k + 1) / 2)
	}
	return -int32(k / 2)
}

// ueMax reads ue(v) and refuses a value above max, which the semantics of
// the element rule out. It keeps every later loop bounded by the standard's
// own limits, not by what a damaged stream says. A value refused reads as
// 0, so that a caller using it as an index or a count before it checks err
// stays in bounds.
func (b *bits) ueMax(max uint32, name string) uint32 {
	v := b.ue()
	if b.err == nil && v > max {
		b.err = fmt.Errorf("%s is %d, more than the %d the standard allows", name, v, max)
	}
	if b.err != nil {
		return 0
	}
	return v
}

// byteAligned reports whether the reader is at a byte boundary.
func (b *bits) byteAligned() bool { return b.pos&7 == 0 }

// moreRBSPData is more_rbsp_data() (H.264 7.2): whether anything but the
// rbsp_stop_one_bit and the zero bits after it remains.
func (b *bits) moreRBSPData() bool {
	if b.err != nil || b.left() <= 0 {
		return false
	}
	last := len(b.data) - 1
	for last >= 0 && b.data[last] == 0 {
		last--
	}
	if last < 0 {
		return false
	}
	// The stop bit is the last 1 bit of the payload.
	stop := last*8 + 7
	for v := b.data[last]; v&1 == 0; v >>= 1 {
		stop--
	}
	return b.pos < stop
}

// unescape removes the emulation prevention bytes of a NAL unit payload,
// giving its RBSP (H.264 7.3.1, H.265 7.3.1.1): every 0x03 that follows two
// zero bytes. It returns the input itself when there is none to remove.
func unescape(nal []byte) []byte {
	zeros := 0
	for i, c := range nal {
		if zeros >= 2 && c == 3 {
			out := make([]byte, i, len(nal))
			copy(out, nal[:i])
			zeros = 0
			for _, c := range nal[i+1:] {
				if zeros >= 2 && c == 3 {
					zeros = 0
					continue
				}
				out = append(out, c)
				if c == 0 {
					zeros++
				} else {
					zeros = 0
				}
			}
			return out
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return nal
}
