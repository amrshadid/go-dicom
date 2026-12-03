// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "errors"

// Prefix codes (ISO/IEC 18181-1 §C.2.4), which are Brotli's (RFC 7932 §3.4
// and §3.5): canonical Huffman codes up to 15 bits, transmitted either as a
// "simple" code of up to four symbols or as code lengths that are themselves
// prefix coded.

var errBadPrefixCode = errors.New("jpegxl: invalid prefix code")

const (
	prefixMaxBits   = 15
	prefixFastBits  = 8
	codeLengthCodes = 18
)

// codeLengthOrder is the order in which the code length code lengths are sent
// (RFC 7932 §3.5), the most commonly used lengths first.
var codeLengthOrder = [codeLengthCodes]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// huffman decodes one canonical prefix code.
type huffman struct {
	single  bool   // one symbol, coded with zero bits
	symbol0 uint16 // that symbol
	count   [prefixMaxBits + 1]uint16
	symbols []uint16 // sorted by code length, then by symbol value
	// fast maps the next prefixFastBits bits to symbol<<4|length for codes no
	// longer than that; zero means the code is longer.
	fast [1 << prefixFastBits]uint32
}

// newHuffman builds the canonical code for the given lengths (0 = unused).
// The lengths must already be known to form a complete code, or a single
// symbol.
func newHuffman(lengths []uint8) (*huffman, error) {
	h := &huffman{}
	nonzero := 0
	for s, l := range lengths {
		if l > prefixMaxBits {
			return nil, errBadPrefixCode
		}
		if l != 0 {
			h.count[l]++
			nonzero++
			h.symbol0 = uint16(s)
		}
	}
	if nonzero == 0 {
		return nil, errBadPrefixCode
	}
	if nonzero == 1 {
		// A lone symbol takes no bits whatever its stated length, as in
		// RFC 7932 and libjxl's table builder.
		h.single = true
		return h, nil
	}
	var offs [prefixMaxBits + 2]int
	for l := 1; l <= prefixMaxBits; l++ {
		offs[l+1] = offs[l] + int(h.count[l])
	}
	h.symbols = make([]uint16, nonzero)
	next := offs
	for s, l := range lengths {
		if l != 0 {
			h.symbols[next[l]] = uint16(s)
			next[l]++
		}
	}
	// Fill the fast table: canonical codes are assigned in (length, symbol)
	// order, and are read most significant bit first from an LSB-first stream,
	// so the table index is the code bit-reversed.
	code := 0
	idx := 0
	for l := 1; l <= prefixMaxBits; l++ {
		for i := 0; i < int(h.count[l]); i++ {
			if l <= prefixFastBits {
				rev := 0
				for b := 0; b < l; b++ {
					if code&(1<<b) != 0 {
						rev |= 1 << (l - 1 - b)
					}
				}
				entry := uint32(h.symbols[idx])<<4 | uint32(l)
				for k := rev; k < 1<<prefixFastBits; k += 1 << l {
					h.fast[k] = entry
				}
			}
			code++
			idx++
		}
		code <<= 1
	}
	return h, nil
}

// read decodes one symbol.
func (h *huffman) read(br *bitReader) uint32 {
	if h.single {
		return uint32(h.symbol0)
	}
	if e := h.fast[br.peekBits(prefixFastBits)]; e != 0 {
		br.skipBits(uint(e & 15))
		return e >> 4
	}
	code, first, index := 0, 0, 0
	for l := 1; l <= prefixMaxBits; l++ {
		code |= int(br.readBits(1))
		c := int(h.count[l])
		if code-first < c {
			return uint32(h.symbols[index+code-first])
		}
		index += c
		first = (first + c) << 1
		code <<= 1
	}
	// The code is complete, so this is reached only on truncated input.
	if br.err == nil {
		br.err = errBadPrefixCode
	}
	return 0
}

// readPrefixCode reads one prefix code over an alphabet of the given size.
func readPrefixCode(br *bitReader, alphabetSize int) (*huffman, error) {
	if alphabetSize == 1 {
		return &huffman{single: true}, nil
	}
	hskip := br.readBits(2)
	lengths := make([]uint8, alphabetSize)
	if hskip == 1 {
		return readSimplePrefixCode(br, alphabetSize, lengths)
	}
	var clcl [codeLengthCodes]uint8
	space := 32
	numCodes := 0
	for i := int(hskip); i < codeLengthCodes && space > 0; i++ {
		// The code length code lengths have a fixed prefix code of their own
		// (RFC 7932 §3.5): 00, 0111, 011, 10, 01 and 1111 for 0..5, here as
		// the value of the next four bits read least significant first.
		v := [16]uint8{0, 4, 3, 2, 0, 4, 3, 1, 0, 4, 3, 2, 0, 4, 3, 5}[br.peekBits(4)]
		br.skipBits(uint([16]uint8{2, 2, 2, 3, 2, 2, 2, 4, 2, 2, 2, 3, 2, 2, 2, 4}[br.peekBits(4)]))
		clcl[codeLengthOrder[i]] = v
		if v != 0 {
			space -= 32 >> v
			numCodes++
		}
	}
	if br.err != nil {
		return nil, br.err
	}
	if numCodes != 1 && space != 0 {
		return nil, errBadPrefixCode
	}
	clc, err := newHuffman(clcl[:])
	if err != nil {
		return nil, err
	}
	symbol := 0
	prevLen := uint8(8)
	repeat := 0
	repeatLen := uint8(0)
	space = 32768
	for symbol < alphabetSize && space > 0 {
		if br.err != nil {
			return nil, br.err
		}
		l := uint8(clc.read(br))
		if l < 16 {
			repeat = 0
			lengths[symbol] = l
			symbol++
			if l != 0 {
				prevLen = l
				space -= 32768 >> l
			}
			continue
		}
		extra := uint(l - 14)
		newLen := uint8(0)
		if l == 16 {
			newLen = prevLen
		}
		if repeatLen != newLen {
			repeat = 0
			repeatLen = newLen
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += int(br.readBits(extra)) + 3
		delta := repeat - old
		if symbol+delta > alphabetSize {
			return nil, errBadPrefixCode
		}
		for k := 0; k < delta; k++ {
			lengths[symbol+k] = repeatLen
		}
		symbol += delta
		if repeatLen != 0 {
			space -= delta << (15 - repeatLen)
		}
	}
	if br.err != nil {
		return nil, br.err
	}
	if space != 0 {
		return nil, errBadPrefixCode
	}
	return newHuffman(lengths)
}

// readSimplePrefixCode reads the short form of RFC 7932 §3.4: up to four
// symbols with implied lengths.
func readSimplePrefixCode(br *bitReader, alphabetSize int, lengths []uint8) (*huffman, error) {
	maxBits := uint(0)
	for (1 << maxBits) < alphabetSize {
		maxBits++
	}
	n := int(br.readBits(2)) + 1
	var syms [4]int
	for i := 0; i < n; i++ {
		s := int(br.readBits(maxBits))
		if s >= alphabetSize {
			return nil, errBadPrefixCode
		}
		for j := 0; j < i; j++ {
			if syms[j] == s {
				return nil, errBadPrefixCode
			}
		}
		syms[i] = s
	}
	switch n {
	case 1:
		lengths[syms[0]] = 1
	case 2:
		lengths[syms[0]], lengths[syms[1]] = 1, 1
	case 3:
		lengths[syms[0]], lengths[syms[1]], lengths[syms[2]] = 1, 2, 2
	case 4:
		if br.readBool() {
			lengths[syms[0]], lengths[syms[1]], lengths[syms[2]], lengths[syms[3]] = 1, 2, 3, 3
		} else {
			for i := 0; i < 4; i++ {
				lengths[syms[i]] = 2
			}
		}
	}
	if br.err != nil {
		return nil, br.err
	}
	return newHuffman(lengths)
}
