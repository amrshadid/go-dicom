package mpeg2

import (
	"strings"
	"sync"
)

// The variable length codes of ISO/IEC 13818-2 Annex B, written as the
// standard prints them (spaces only group the bits), and built at first use
// into flat tables indexed by the next bits of the stream. An entry is
// packed as value<<8 | code length; length 0 is a code the table does not
// have.

// vlcCode is one row of an Annex B table.
type vlcCode struct {
	code  string
	value int
}

// vlcTable is a flat lookup table over the next bits bits.
type vlcTable struct {
	bits    int
	entries []uint32
}

// buildVLC builds the table of codes over bits bits. A value must fit in
// 24 bits.
func buildVLC(bits int, codes []vlcCode) vlcTable {
	t := vlcTable{bits: bits, entries: make([]uint32, 1<<bits)}
	for _, c := range codes {
		code := strings.ReplaceAll(c.code, " ", "")
		n := len(code)
		if n > bits {
			panic("mpeg2: a code longer than its table: " + c.code)
		}
		v := 0
		for _, ch := range code {
			v = v<<1 | int(ch-'0')
		}
		first := v << (bits - n)
		for i := 0; i < 1<<(bits-n); i++ {
			if t.entries[first+i] != 0 {
				panic("mpeg2: overlapping codes at " + c.code)
			}
			t.entries[first+i] = uint32(c.value)<<8 | uint32(n)
		}
	}
	return t
}

// read decodes one code from r. ok is false for bits that begin no code of
// the table; nothing is read then.
func (t *vlcTable) read(r *reader) (value int, ok bool) {
	e := t.entries[r.peek(t.bits)]
	if e&0xFF == 0 {
		return 0, false
	}
	r.skip(int(e & 0xFF))
	return int(e >> 8), true
}

// Special values of macroblock_address_increment (Table B-1).
const (
	mbaEscape   = 34 // macroblock_escape: 33 more
	mbaStuffing = 35 // macroblock_stuffing, ISO/IEC 11172-2 only
)

// Table B-1, macroblock_address_increment.
var mbaCodes = []vlcCode{
	{"1", 1}, {"011", 2}, {"010", 3}, {"0011", 4}, {"0010", 5}, {"0001 1", 6}, {"0001 0", 7},
	{"0000 111", 8}, {"0000 110", 9}, {"0000 1011", 10}, {"0000 1010", 11}, {"0000 1001", 12},
	{"0000 1000", 13}, {"0000 0111", 14}, {"0000 0110", 15}, {"0000 0101 11", 16}, {"0000 0101 10", 17},
	{"0000 0101 01", 18}, {"0000 0101 00", 19}, {"0000 0100 11", 20}, {"0000 0100 10", 21},
	{"0000 0100 011", 22}, {"0000 0100 010", 23}, {"0000 0100 001", 24}, {"0000 0100 000", 25},
	{"0000 0011 111", 26}, {"0000 0011 110", 27}, {"0000 0011 101", 28}, {"0000 0011 100", 29},
	{"0000 0011 011", 30}, {"0000 0011 010", 31}, {"0000 0011 001", 32}, {"0000 0011 000", 33},
	{"0000 0001 000", mbaEscape}, {"0000 0001 111", mbaStuffing},
}

// The flags of macroblock_type (Tables B-2 to B-4, 6.3.17.1).
const (
	mbQuant    = 1 << iota // macroblock_quant
	mbForward              // macroblock_motion_forward
	mbBackward             // macroblock_motion_backward
	mbPattern              // macroblock_pattern
	mbIntra                // macroblock_intra
)

// Table B-2, macroblock_type in I-pictures.
var mbTypeICodes = []vlcCode{{"1", mbIntra}, {"01", mbIntra | mbQuant}}

// Table B-3, macroblock_type in P-pictures.
var mbTypePCodes = []vlcCode{
	{"1", mbForward | mbPattern}, {"01", mbPattern}, {"001", mbForward}, {"0001 1", mbIntra},
	{"0001 0", mbQuant | mbForward | mbPattern}, {"0000 1", mbQuant | mbPattern}, {"0000 01", mbQuant | mbIntra},
}

// Table B-4, macroblock_type in B-pictures.
var mbTypeBCodes = []vlcCode{
	{"10", mbForward | mbBackward}, {"11", mbForward | mbBackward | mbPattern}, {"010", mbBackward},
	{"011", mbBackward | mbPattern}, {"0010", mbForward}, {"0011", mbForward | mbPattern},
	{"0001 1", mbIntra}, {"0001 0", mbQuant | mbForward | mbBackward | mbPattern},
	{"0000 11", mbQuant | mbForward | mbPattern}, {"0000 10", mbQuant | mbBackward | mbPattern},
	{"0000 01", mbQuant | mbIntra},
}

// ISO/IEC 11172-2 Table B.2d, macroblock_type in D-pictures.
var mbTypeDCodes = []vlcCode{{"1", mbIntra}}

// Table B-9, coded_block_pattern.
var cbpCodes = []vlcCode{
	{"111", 60}, {"1101", 4}, {"1100", 8}, {"1011", 16}, {"1010", 32}, {"1001 1", 12}, {"1001 0", 48},
	{"1000 1", 20}, {"1000 0", 40}, {"0111 1", 28}, {"0111 0", 44}, {"0110 1", 52}, {"0110 0", 56},
	{"0101 1", 1}, {"0101 0", 61}, {"0100 1", 2}, {"0100 0", 62}, {"0011 11", 24}, {"0011 10", 36},
	{"0011 01", 3}, {"0011 00", 63}, {"0010 111", 5}, {"0010 110", 9}, {"0010 101", 17}, {"0010 100", 33},
	{"0010 011", 6}, {"0010 010", 10}, {"0010 001", 18}, {"0010 000", 34}, {"0001 1111", 7},
	{"0001 1110", 11}, {"0001 1101", 19}, {"0001 1100", 35}, {"0001 1011", 13}, {"0001 1010", 49},
	{"0001 1001", 21}, {"0001 1000", 41}, {"0001 0111", 14}, {"0001 0110", 50}, {"0001 0101", 22},
	{"0001 0100", 42}, {"0001 0011", 15}, {"0001 0010", 51}, {"0001 0001", 23}, {"0001 0000", 43},
	{"0000 1111", 25}, {"0000 1110", 37}, {"0000 1101", 26}, {"0000 1100", 38}, {"0000 1011", 29},
	{"0000 1010", 45}, {"0000 1001", 53}, {"0000 1000", 57}, {"0000 0111", 30}, {"0000 0110", 46},
	{"0000 0101", 54}, {"0000 0100", 58}, {"0000 0011 1", 31}, {"0000 0011 0", 47}, {"0000 0010 1", 55},
	{"0000 0010 0", 59}, {"0000 0001 1", 27}, {"0000 0001 0", 39}, {"0000 0000 1", 0},
}

// Table B-10, motion_code, its magnitude; a sign bit follows a code other
// than 0.
var motionCodes = []vlcCode{
	{"1", 0}, {"01", 1}, {"001", 2}, {"0001", 3}, {"0000 11", 4}, {"0000 101", 5}, {"0000 100", 6},
	{"0000 011", 7}, {"0000 0101 1", 8}, {"0000 0101 0", 9}, {"0000 0100 1", 10}, {"0000 0100 01", 11},
	{"0000 0100 00", 12}, {"0000 0011 11", 13}, {"0000 0011 10", 14}, {"0000 0011 01", 15},
	{"0000 0011 00", 16},
}

// Table B-12, dct_dc_size_luminance.
var dcLumaCodes = []vlcCode{
	{"100", 0}, {"00", 1}, {"01", 2}, {"101", 3}, {"110", 4}, {"1110", 5}, {"1111 0", 6}, {"1111 10", 7},
	{"1111 110", 8}, {"1111 1110", 9}, {"1111 1111 0", 10}, {"1111 1111 1", 11},
}

// Table B-13, dct_dc_size_chrominance.
var dcChromaCodes = []vlcCode{
	{"00", 0}, {"01", 1}, {"10", 2}, {"110", 3}, {"1110", 4}, {"1111 0", 5}, {"1111 10", 6},
	{"1111 110", 7}, {"1111 1110", 8}, {"1111 1111 0", 9}, {"1111 1111 10", 10}, {"1111 1111 11", 11},
}

// Special runs of the DCT coefficient tables.
const (
	runEOB    = 64 // End of Block
	runEscape = 65 // Escape, run and level coded as fixed length codes
)

// dct packs a run and level of Tables B-14 and B-15 into a value.
func dct(run, level int) int { return run | level<<8 }

// dctShared are the rows of Table B-14 that table one reads too: Escape
// and every code of 12 bits or more. Six of the 12-bit codes, for runs and
// levels Table B-15 codes shorter ((0,8) to (0,11), (1,5) and (2,4)), are
// read in table one as in table zero, as the MSSG reference decoder of
// ISO/IEC TR 13818-5 reads them, so that a stream using them decodes alike.
var dctShared = []vlcCode{
	{"0000 01", runEscape},
	{"0000 0001 1101", dct(0, 8)}, {"0000 0001 1000", dct(0, 9)}, {"0000 0001 0011", dct(0, 10)},
	{"0000 0001 0000", dct(0, 11)}, {"0000 0001 1011", dct(1, 5)}, {"0000 0001 0100", dct(2, 4)},
	{"0000 0001 1100", dct(3, 3)}, {"0000 0001 0010", dct(4, 3)}, {"0000 0001 1110", dct(6, 2)},
	{"0000 0001 0101", dct(7, 2)}, {"0000 0001 0001", dct(8, 2)}, {"0000 0001 1111", dct(17, 1)},
	{"0000 0001 1010", dct(18, 1)}, {"0000 0001 1001", dct(19, 1)}, {"0000 0001 0111", dct(20, 1)},
	{"0000 0001 0110", dct(21, 1)},
	{"0000 0000 1011 0", dct(1, 6)}, {"0000 0000 1010 1", dct(1, 7)}, {"0000 0000 1010 0", dct(2, 5)},
	{"0000 0000 1001 1", dct(3, 4)}, {"0000 0000 1001 0", dct(5, 3)}, {"0000 0000 1000 1", dct(9, 2)},
	{"0000 0000 1000 0", dct(10, 2)}, {"0000 0000 1111 1", dct(22, 1)}, {"0000 0000 1111 0", dct(23, 1)},
	{"0000 0000 1110 1", dct(24, 1)}, {"0000 0000 1110 0", dct(25, 1)}, {"0000 0000 1101 1", dct(26, 1)},
	{"0000 0000 1101 0", dct(0, 12)}, {"0000 0000 1100 1", dct(0, 13)}, {"0000 0000 1100 0", dct(0, 14)},
	{"0000 0000 1011 1", dct(0, 15)},
	{"0000 0000 0111 11", dct(0, 16)}, {"0000 0000 0111 10", dct(0, 17)}, {"0000 0000 0111 01", dct(0, 18)},
	{"0000 0000 0111 00", dct(0, 19)}, {"0000 0000 0110 11", dct(0, 20)}, {"0000 0000 0110 10", dct(0, 21)},
	{"0000 0000 0110 01", dct(0, 22)}, {"0000 0000 0110 00", dct(0, 23)}, {"0000 0000 0101 11", dct(0, 24)},
	{"0000 0000 0101 10", dct(0, 25)}, {"0000 0000 0101 01", dct(0, 26)}, {"0000 0000 0101 00", dct(0, 27)},
	{"0000 0000 0100 11", dct(0, 28)}, {"0000 0000 0100 10", dct(0, 29)}, {"0000 0000 0100 01", dct(0, 30)},
	{"0000 0000 0100 00", dct(0, 31)},
	{"0000 0000 0011 000", dct(0, 32)}, {"0000 0000 0010 111", dct(0, 33)}, {"0000 0000 0010 110", dct(0, 34)},
	{"0000 0000 0010 101", dct(0, 35)}, {"0000 0000 0010 100", dct(0, 36)}, {"0000 0000 0010 011", dct(0, 37)},
	{"0000 0000 0010 010", dct(0, 38)}, {"0000 0000 0010 001", dct(0, 39)}, {"0000 0000 0010 000", dct(0, 40)},
	{"0000 0000 0011 111", dct(1, 8)}, {"0000 0000 0011 110", dct(1, 9)}, {"0000 0000 0011 101", dct(1, 10)},
	{"0000 0000 0011 100", dct(1, 11)}, {"0000 0000 0011 011", dct(1, 12)}, {"0000 0000 0011 010", dct(1, 13)},
	{"0000 0000 0011 001", dct(1, 14)},
	{"0000 0000 0001 0011", dct(1, 15)}, {"0000 0000 0001 0010", dct(1, 16)}, {"0000 0000 0001 0001", dct(1, 17)},
	{"0000 0000 0001 0000", dct(1, 18)}, {"0000 0000 0001 0100", dct(6, 3)}, {"0000 0000 0001 1010", dct(11, 2)},
	{"0000 0000 0001 1001", dct(12, 2)}, {"0000 0000 0001 1000", dct(13, 2)}, {"0000 0000 0001 0111", dct(14, 2)},
	{"0000 0000 0001 0110", dct(15, 2)}, {"0000 0000 0001 0101", dct(16, 2)}, {"0000 0000 0001 1111", dct(27, 1)},
	{"0000 0000 0001 1110", dct(28, 1)}, {"0000 0000 0001 1101", dct(29, 1)}, {"0000 0000 0001 1100", dct(30, 1)},
	{"0000 0000 0001 1011", dct(31, 1)},
}

// Table B-14, DCT coefficients table zero, the rows of its own. Its first
// row, "1s" for run 0 level 1, stands only for the first coefficient of a
// non-intra block and is read apart; "11s" is that run and level elsewhere.
var dctZeroCodes = []vlcCode{
	{"10", runEOB}, {"11", dct(0, 1)}, {"011", dct(1, 1)}, {"0100", dct(0, 2)}, {"0101", dct(2, 1)},
	{"0010 1", dct(0, 3)}, {"0011 1", dct(3, 1)}, {"0011 0", dct(4, 1)}, {"0001 10", dct(1, 2)},
	{"0001 11", dct(5, 1)}, {"0001 01", dct(6, 1)}, {"0001 00", dct(7, 1)}, {"0000 110", dct(0, 4)},
	{"0000 100", dct(2, 2)}, {"0000 111", dct(8, 1)}, {"0000 101", dct(9, 1)}, {"0010 0110", dct(0, 5)},
	{"0010 0001", dct(0, 6)}, {"0010 0101", dct(1, 3)}, {"0010 0100", dct(3, 2)}, {"0010 0111", dct(10, 1)},
	{"0010 0011", dct(11, 1)}, {"0010 0010", dct(12, 1)}, {"0010 0000", dct(13, 1)},
	{"0000 0010 10", dct(0, 7)}, {"0000 0011 00", dct(1, 4)}, {"0000 0010 11", dct(2, 3)},
	{"0000 0011 11", dct(4, 2)}, {"0000 0010 01", dct(5, 2)}, {"0000 0011 10", dct(14, 1)},
	{"0000 0011 01", dct(15, 1)}, {"0000 0010 00", dct(16, 1)},
}

// Table B-15, DCT coefficients table one, the rows of its own.
var dctOneCodes = []vlcCode{
	{"0110", runEOB}, {"10", dct(0, 1)}, {"010", dct(1, 1)}, {"110", dct(0, 2)}, {"0010 1", dct(2, 1)},
	{"0111", dct(0, 3)}, {"0011 1", dct(3, 1)}, {"0001 10", dct(4, 1)}, {"0011 0", dct(1, 2)},
	{"0001 11", dct(5, 1)}, {"0000 110", dct(6, 1)}, {"0000 100", dct(7, 1)}, {"1110 0", dct(0, 4)},
	{"0000 111", dct(2, 2)}, {"0000 101", dct(8, 1)}, {"1111 000", dct(9, 1)}, {"1110 1", dct(0, 5)},
	{"0001 01", dct(0, 6)}, {"1111 001", dct(1, 3)}, {"0010 0110", dct(3, 2)}, {"1111 010", dct(10, 1)},
	{"0010 0001", dct(11, 1)}, {"0010 0101", dct(12, 1)}, {"0010 0100", dct(13, 1)}, {"0001 00", dct(0, 7)},
	{"0010 0111", dct(1, 4)}, {"1111 1100", dct(2, 3)}, {"1111 1101", dct(4, 2)}, {"0000 0010 0", dct(5, 2)},
	{"0000 0010 1", dct(14, 1)}, {"0000 0011 1", dct(15, 1)}, {"0000 0011 01", dct(16, 1)},
	{"1111 011", dct(0, 8)}, {"1111 100", dct(0, 9)}, {"0010 0011", dct(0, 10)}, {"0010 0010", dct(0, 11)},
	{"0010 0000", dct(1, 5)}, {"0000 0011 00", dct(2, 4)}, {"1111 1010", dct(0, 12)}, {"1111 1011", dct(0, 13)},
	{"1111 1110", dct(0, 14)}, {"1111 1111", dct(0, 15)},
}

// tables are the built tables, made once at first use.
type tables struct {
	mba, mbTypeI, mbTypeP, mbTypeB, mbTypeD, cbp, motion, dcLuma, dcChroma vlcTable
	dctZero, dctOne                                                        vlcTable
}

var (
	builtOnce sync.Once
	built     *tables
)

// vlc returns the built tables.
func vlc() *tables {
	builtOnce.Do(func() {
		built = &tables{
			mba:      buildVLC(11, mbaCodes),
			mbTypeI:  buildVLC(2, mbTypeICodes),
			mbTypeP:  buildVLC(6, mbTypePCodes),
			mbTypeB:  buildVLC(6, mbTypeBCodes),
			mbTypeD:  buildVLC(1, mbTypeDCodes),
			cbp:      buildVLC(9, cbpCodes),
			motion:   buildVLC(11, motionCodes),
			dcLuma:   buildVLC(9, dcLumaCodes),
			dcChroma: buildVLC(10, dcChromaCodes),
			dctZero:  buildVLC(16, append(append([]vlcCode(nil), dctZeroCodes...), dctShared...)),
			dctOne:   buildVLC(16, append(append([]vlcCode(nil), dctOneCodes...), dctShared...)),
		}
	})
	return built
}
