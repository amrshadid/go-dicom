// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"math"
)

// errTruncated reports a read past the end of the data. Reading past the end
// is not allowed to yield zeros silently: a hostile stream could then make the
// decoder spin through billions of zero symbols without consuming anything.
var errTruncated = errors.New("jpegxl: unexpected end of data")

// bitReader reads the codestream least significant bit first, the order
// ISO/IEC 18181-1 §B.2 defines for every field.
type bitReader struct {
	data []byte
	pos  int    // next byte to load into buf
	buf  uint64 // bits not yet consumed, the next one in bit 0
	n    uint   // number of valid bits in buf
	err  error  // sticky: the first failure
	// consumed counts bits handed out, so section boundaries and extension
	// skips can be checked against what was actually read.
	consumed uint64
}

func newBitReader(data []byte) *bitReader {
	return &bitReader{data: data}
}

// refill tops buf up to at least 57 bits while bytes remain.
func (br *bitReader) refill() {
	for br.n <= 56 && br.pos < len(br.data) {
		br.buf |= uint64(br.data[br.pos]) << br.n
		br.pos++
		br.n += 8
	}
}

// readBits returns the next n bits, n at most 32.
func (br *bitReader) readBits(n uint) uint32 {
	if n == 0 {
		return 0
	}
	if br.n < n {
		br.refill()
		if br.n < n {
			if br.err == nil {
				br.err = errTruncated
			}
			br.n = 0
			br.buf = 0
			return 0
		}
	}
	v := uint32(br.buf & (1<<n - 1))
	br.buf >>= n
	br.n -= n
	br.consumed += uint64(n)
	return v
}

// peekBits returns up to n bits without consuming them; missing bits past the
// end read as zero, and consuming them later is what reports the truncation.
func (br *bitReader) peekBits(n uint) uint32 {
	if br.n < n {
		br.refill()
	}
	return uint32(br.buf & (1<<n - 1))
}

// skipBits consumes n bits that were peeked.
func (br *bitReader) skipBits(n uint) {
	_ = br.readBits(n)
}

func (br *bitReader) readBool() bool { return br.readBits(1) == 1 }

// totalBits is the number of bits in the data.
func (br *bitReader) totalBits() uint64 { return uint64(len(br.data)) * 8 }

// skipLong skips n bits, n possibly large (extension payloads).
func (br *bitReader) skipLong(n uint64) {
	if br.err != nil {
		return
	}
	if n > br.totalBits()-br.consumed || br.consumed > br.totalBits() {
		br.err = errTruncated
		return
	}
	for n > 0 {
		k := uint(32)
		if n < 32 {
			k = uint(n)
		}
		br.readBits(k)
		n -= uint64(k)
	}
}

// zeroPadToByte discards bits up to the next byte boundary, which §B.2.4
// requires to be zero; a decoder may check that, and libjxl does not, so
// neither does this one.
func (br *bitReader) zeroPadToByte() {
	if r := br.consumed % 8; r != 0 {
		br.readBits(uint(8 - r))
	}
}

// u32dist is one of the four distributions a U32 field selects between
// (§B.2.2): either a constant or an offset plus n raw bits.
type u32dist struct {
	bits   uint
	offset uint32
}

func val(v uint32) u32dist             { return u32dist{0, v} }
func bitsD(n uint) u32dist             { return u32dist{n, 0} }
func bitsOff(n uint, o uint32) u32dist { return u32dist{n, o} }

// readU32 reads a U32 field: a 2-bit selector, then the chosen distribution.
func (br *bitReader) readU32(d0, d1, d2, d3 u32dist) uint32 {
	d := [4]u32dist{d0, d1, d2, d3}[br.readBits(2)]
	return br.readBits(d.bits) + d.offset
}

// readU64 reads a U64 field (§B.2.3).
func (br *bitReader) readU64() uint64 {
	switch br.readBits(2) {
	case 0:
		return 0
	case 1:
		return 1 + uint64(br.readBits(4))
	case 2:
		return 17 + uint64(br.readBits(8))
	}
	v := uint64(br.readBits(12))
	shift := uint(12)
	for br.readBool() {
		if shift == 60 {
			v |= uint64(br.readBits(4)) << 60
			break
		}
		v |= uint64(br.readBits(8)) << shift
		shift += 8
	}
	return v
}

// readEnum reads an Enum field, which §B.2.5 codes as a U32.
func (br *bitReader) readEnum() uint32 {
	return br.readU32(val(0), val(1), bitsOff(4, 2), bitsOff(6, 18))
}

// readF16 reads an IEEE 754 binary16 value (§B.2.6). NaN and infinity are
// invalid in every field that uses it.
func (br *bitReader) readF16() (float32, error) {
	bits := br.readBits(16)
	sign := bits >> 15
	exp := (bits >> 10) & 31
	mant := bits & 1023
	if exp == 31 {
		return 0, errors.New("jpegxl: F16 field is infinite or NaN")
	}
	var f float32
	if exp == 0 {
		f = float32(mant) / 1024 / 16384
	} else {
		f = float32(math.Ldexp(1+float64(mant)/1024, int(exp)-15))
	}
	if sign == 1 {
		f = -f
	}
	return f, nil
}

// readU8 is the variable-length 8-bit integer of §C.2.5's histogram coding.
func (br *bitReader) readU8() uint32 {
	if !br.readBool() {
		return 0
	}
	n := uint(br.readBits(3))
	if n == 0 {
		return 1
	}
	return br.readBits(n) + 1<<n
}

// unpackSigned maps the zigzag code of §B.2.7 back to a signed value.
func unpackSigned(u uint32) int32 {
	return int32(u>>1) ^ -int32(u&1)
}

// unpackSigned64 is unpackSigned for values that later meet 64-bit arithmetic.
func unpackSigned64(u uint32) int64 {
	return int64(u>>1) ^ -int64(u&1)
}
