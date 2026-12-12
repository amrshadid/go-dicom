package h264

import (
	"errors"
	"fmt"
)

// vlcEntry is one entry of a vlc lookup table: the symbol and its code
// length, or, with sub set, where the table for the longer codes sharing
// this prefix begins.
type vlcEntry struct {
	sym int16
	len int8
	sub bool
}

// vlc decodes the codes of one H.264 code table: the first bits bits
// index table; a longer code goes through a second table of subBits.
type vlc struct {
	bits, subBits int
	table         []vlcEntry
}

// vlcCode is one code of a table: its symbol, length and value.
type vlcCode struct {
	sym  int
	len  int
	code uint32
}

// newVLC builds the lookup of codes, which must be prefix free; a code
// longer than first bits has its own second level of up to 16 bits in all.
func newVLC(first int, codes []vlcCode) *vlc {
	v := &vlc{bits: first, table: make([]vlcEntry, 1<<first)}
	long := 0
	for _, c := range codes {
		if c.len > long {
			long = c.len
		}
	}
	if long > first {
		v.subBits = long - first
	}
	for _, c := range codes {
		if c.len <= first {
			start := c.code << (first - c.len)
			for i := uint32(0); i < 1<<(first-c.len); i++ {
				v.table[start+i] = vlcEntry{sym: int16(c.sym), len: int8(c.len)}
			}
			continue
		}
		prefix := c.code >> (c.len - first)
		e := &v.table[prefix]
		if !e.sub {
			*e = vlcEntry{sym: int16(len(v.table)), sub: true}
			v.table = append(v.table, make([]vlcEntry, 1<<v.subBits)...)
			e = &v.table[prefix]
		}
		rest := c.len - first
		low := c.code & (1<<rest - 1)
		start := int(e.sym) + int(low<<(v.subBits-rest))
		for i := 0; i < 1<<(v.subBits-rest); i++ {
			v.table[start+i] = vlcEntry{sym: int16(c.sym), len: int8(rest)}
		}
	}
	return v
}

// errVLC is a code that is in no table.
var errVLC = errors.New("h264: a variable length code that is in no table")

// read decodes one code from r.
func (v *vlc) read(r *reader) (int, error) {
	e := v.table[r.Peek(v.bits)]
	if e.sub {
		r.Skip(v.bits)
		e = v.table[int(e.sym)+int(r.Peek(v.subBits))]
	}
	if e.len == 0 {
		return 0, errVLC
	}
	r.Skip(int(e.len))
	return int(e.sym), nil
}

// The CAVLC tables (H.264 9.2), built once.
var (
	coeffTokenVLC   [4]*vlc // by the nC ranges of Table 9-5
	chromaDCTokenVL *vlc
	chroma422Token  *vlc
	totalZerosVLC   [15]*vlc // by TotalCoeff-1
	chromaDCZeros   [3]*vlc  // by TotalCoeff-1
	chroma422Zeros  [7]*vlc  // by TotalCoeff-1
	runBeforeVLC    [7]*vlc  // by min(zerosLeft, 7)-1
)

func init() {
	table := func(first int, lens, bits []uint8) *vlc {
		var codes []vlcCode
		for i, l := range lens {
			if l > 0 {
				codes = append(codes, vlcCode{sym: i, len: int(l), code: uint32(bits[i])})
			}
		}
		return newVLC(first, codes)
	}
	for i := range coeffTokenVLC {
		coeffTokenVLC[i] = table(8, coeffTokenLen[i][:], coeffTokenBits[i][:])
	}
	chromaDCTokenVL = table(8, chromaDCTokenLen[:], chromaDCTokenBits[:])
	chroma422Token = table(8, chroma422TokenLen[:], chroma422TokenBits[:])
	for i := range totalZerosVLC {
		totalZerosVLC[i] = table(9, totalZerosLen[i][:], totalZerosBits[i][:])
	}
	for i := range chromaDCZeros {
		chromaDCZeros[i] = table(3, chromaDCZerosLen[i][:], chromaDCZerosBits[i][:])
	}
	for i := range chroma422Zeros {
		chroma422Zeros[i] = table(5, chroma422ZerosLen[i][:], chroma422ZerosBits[i][:])
	}
	for i := range runBeforeVLC {
		runBeforeVLC[i] = table(6, runLen[i][:], runBits[i][:])
	}
}

// cavlcBlock reads residual_block_cavlc() (H.264 7.3.5.3.2, 9.2) of up to
// maxNumCoeff coefficients with the given nC (-1 for the chroma DC of
// 4:2:0, -2 for 4:2:2's), placing coefficient k, from startIdx, at out[pos[k]]. It returns
// TotalCoeff.
func cavlcBlock(r *reader, nC int, out []int32, pos []uint8, startIdx, endIdx, maxNumCoeff int) (int, error) {
	var tok int
	var err error
	switch {
	case nC == -1:
		tok, err = chromaDCTokenVL.read(r)
	case nC == -2:
		tok, err = chroma422Token.read(r)
	case nC < 2:
		tok, err = coeffTokenVLC[0].read(r)
	case nC < 4:
		tok, err = coeffTokenVLC[1].read(r)
	case nC < 8:
		tok, err = coeffTokenVLC[2].read(r)
	default:
		tok, err = coeffTokenVLC[3].read(r)
	}
	if err != nil {
		return 0, err
	}
	total, ones := tok>>2, tok&3
	if total == 0 {
		return 0, nil
	}
	if total > endIdx-startIdx+1 || total > maxNumCoeff {
		return 0, fmt.Errorf("h264: coeff_token gives %d coefficients for a block of %d", total, endIdx-startIdx+1)
	}
	var levels [16]int32
	suffixLength := 0
	if total > 10 && ones < 3 {
		suffixLength = 1
	}
	for i := 0; i < total; i++ {
		if i < ones {
			levels[i] = 1 - 2*int32(r.Bit())
			continue
		}
		prefix := 0
		for r.Bit() == 0 {
			prefix++
			if prefix > 31 {
				return 0, errors.New("h264: a level_prefix of more than 31 zeros")
			}
		}
		levelCode := min(15, prefix) << suffixLength
		size := suffixLength
		if prefix == 14 && suffixLength == 0 {
			size = 4
		}
		if prefix >= 15 {
			size = prefix - 3
		}
		if size > 0 {
			levelCode += int(r.U(size))
		}
		if prefix >= 15 && suffixLength == 0 {
			levelCode += 15
		}
		if prefix >= 16 {
			levelCode += 1<<(prefix-3) - 4096
		}
		if i == ones && ones < 3 {
			levelCode += 2
		}
		if levelCode&1 == 0 {
			levels[i] = int32((levelCode + 2) >> 1)
		} else {
			levels[i] = int32((-levelCode - 1) >> 1)
		}
		if suffixLength == 0 {
			suffixLength = 1
		}
		if abs32(levels[i]) > 3<<(suffixLength-1) && suffixLength < 6 {
			suffixLength++
		}
	}
	zerosLeft := 0
	if total < endIdx-startIdx+1 {
		var z int
		switch maxNumCoeff {
		case 4:
			z, err = chromaDCZeros[total-1].read(r)
		case 8:
			z, err = chroma422Zeros[total-1].read(r)
		default:
			z, err = totalZerosVLC[total-1].read(r)
		}
		if err != nil {
			return 0, err
		}
		zerosLeft = z
	}
	if zerosLeft+total > endIdx-startIdx+1 {
		return 0, fmt.Errorf("h264: total_zeros %d with %d coefficients overflows a block of %d",
			zerosLeft, total, endIdx-startIdx+1)
	}
	var runs [16]int
	for i := 0; i < total-1; i++ {
		if zerosLeft > 0 {
			run, err := runBeforeVLC[min(zerosLeft, 7)-1].read(r)
			if err != nil {
				return 0, err
			}
			if run > zerosLeft {
				return 0, errors.New("h264: run_before exceeds the zeros left")
			}
			runs[i] = run
			zerosLeft -= run
		}
	}
	runs[total-1] = zerosLeft
	k := -1
	for i := total - 1; i >= 0; i-- {
		k += runs[i] + 1
		out[pos[startIdx+k]] = levels[i]
	}
	return total, nil
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}
