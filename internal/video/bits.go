package video

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/bitread"
)

// errBitsEnd is a syntax element that runs past the end of its payload.
var errBitsEnd = errors.New("the payload ends inside a syntax element")

// bits reads a bitstream payload most significant bit first, as every syntax
// table of ISO/IEC 13818-2, ITU-T H.264 and ITU-T H.265 is written: u(n),
// ue(v) and se(v) (H.264 7.2 and 9.1, H.265 7.2 and 9.2), on
// internal/bitread.
//
// It never panics and never reads past the payload: the first element that
// would sets err, every later read returns 0, and the parser checks err once
// it is done.
type bits struct {
	r   bitread.Reader
	err error
}

func newBits(data []byte) *bits { return &bits{r: bitread.New(data)} }

// left is how many bits remain.
func (b *bits) left() int { return b.r.Left() }

// pos is the position of the next bit.
func (b *bits) pos() int { return b.r.Pos() }

// end sets err and moves to the end of the payload.
func (b *bits) end(err error) {
	b.err = err
	b.r.SetPos(len(b.r.Data()) * 8)
}

// u reads n bits, at most 32, as an unsigned number.
func (b *bits) u(n int) uint32 {
	if b.err != nil {
		return 0
	}
	if n > b.left() {
		b.end(errBitsEnd)
		return 0
	}
	return b.r.U(n)
}

// flag reads one bit as a boolean.
func (b *bits) flag() bool { return b.u(1) == 1 }

// skip moves on n bits.
func (b *bits) skip(n int) {
	if b.err != nil {
		return
	}
	if n < 0 || n > b.left() {
		b.end(errBitsEnd)
		return
	}
	b.r.Skip(n)
}

// ue reads an Exp-Golomb coded unsigned number (H.264 9.1). A code longer
// than 32 leading zeros cannot stand for a value any syntax element takes,
// and is refused.
func (b *bits) ue() uint32 {
	if b.err != nil {
		return 0
	}
	if b.r.LeadingZeros() > 31 && b.left() >= 32 {
		b.end(errors.New("an Exp-Golomb code with 32 leading zero bits"))
		return 0
	}
	v := b.r.UE()
	if b.r.Over() {
		b.end(errBitsEnd)
		return 0
	}
	return v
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

// moreRBSPData is more_rbsp_data() (H.264 7.2): whether anything but the
// rbsp_stop_one_bit and the zero bits after it remains.
func (b *bits) moreRBSPData() bool {
	return b.err == nil && b.left() > 0 && b.r.MoreRBSPData()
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
