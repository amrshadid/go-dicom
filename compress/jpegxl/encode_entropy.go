// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "sort"

// The writing half of the bit-level coding the decoder reads: fields of
// ISO/IEC 18181-1 §B.2 least significant bit first, and the prefix-coded
// entropy streams of Annex C. The encoder writes prefix codes only, without
// LZ77, one cluster per context: the simplest coding every decoder must
// read, and the one libjxl's fastest lossless effort writes too.

// encBitWriter writes bits least significant first, the order of §B.2.
type encBitWriter struct {
	buf []byte
	acc uint64 // bits not yet written out, the next one in bit 0
	n   uint   // number of valid bits in acc
}

// write appends the low n bits of v, n at most 32.
func (w *encBitWriter) write(n uint, v uint64) {
	if n == 0 {
		return
	}
	w.acc |= (v & (1<<n - 1)) << w.n
	w.n += n
	for w.n >= 8 {
		w.buf = append(w.buf, byte(w.acc))
		w.acc >>= 8
		w.n -= 8
	}
}

func (w *encBitWriter) writeBool(b bool) {
	if b {
		w.write(1, 1)
	} else {
		w.write(1, 0)
	}
}

// zeroPadToByte fills the current byte with zero bits (§B.2.4).
func (w *encBitWriter) zeroPadToByte() {
	if w.n > 0 {
		w.buf = append(w.buf, byte(w.acc))
		w.acc, w.n = 0, 0
	}
}

// bytes pads to a byte boundary and returns what was written.
func (w *encBitWriter) bytes() []byte {
	w.zeroPadToByte()
	return w.buf
}

// encDist is one of a U32 field's four distributions: a constant when bits
// is zero, else offset plus bits raw bits.
type encDist struct {
	bits   uint
	offset uint32
}

func encVal(v uint32) encDist             { return encDist{0, v} }
func encBits(n uint) encDist              { return encDist{n, 0} }
func encBitsOff(n uint, o uint32) encDist { return encDist{n, o} }

// writeU32 writes v as a U32 field (§B.2.2) with the first distribution that
// holds it. The callers pass values their distributions can hold.
func (w *encBitWriter) writeU32(v uint32, d [4]encDist) {
	for sel, dd := range d {
		if dd.bits == 0 {
			if v == dd.offset {
				w.write(2, uint64(sel))
				return
			}
			continue
		}
		if v >= dd.offset && uint64(v-dd.offset) < 1<<dd.bits {
			w.write(2, uint64(sel))
			w.write(dd.bits, uint64(v-dd.offset))
			return
		}
	}
	panic("jpegxl: value does not fit its U32 field")
}

// writeEnum writes an Enum field (§B.2.5).
func (w *encBitWriter) writeEnum(v uint32) {
	w.writeU32(v, [4]encDist{encVal(0), encVal(1), encBitsOff(4, 2), encBitsOff(6, 18)})
}

// writeU64Zero writes a U64 field (§B.2.3) of value zero (empty extensions,
// no flags).
func (w *encBitWriter) writeU64Zero() { w.write(2, 0) }

// writeU64 writes a U64 field (§B.2.3) below 273, which the frame flags
// are.
func (w *encBitWriter) writeU64(v uint64) {
	switch {
	case v == 0:
		w.write(2, 0)
	case v <= 16:
		w.write(2, 1)
		w.write(4, v-1)
	case v <= 272:
		w.write(2, 2)
		w.write(8, v-17)
	default:
		panic("jpegxl: U64 value too large for writeU64")
	}
}

// encFloorLog2 is the index of the highest set bit of v, v > 0.
func encFloorLog2(v uint32) uint32 {
	n := uint32(0)
	for v > 1 {
		v >>= 1
		n++
	}
	return n
}

// encCeilLog2 is the number of bits to hold values below x (x >= 1).
func encCeilLog2(x uint32) uint {
	n := uint(0)
	for (uint32(1) << n) < x {
		n++
	}
	return n
}

// encHybrid is a HybridUintConfig (§C.2.3).
type encHybrid struct {
	splitExp, msb, lsb uint32
}

// encDataHybrid is the configuration every cluster is written with: values
// below 16 are tokens of their own, larger ones a token for their exponent
// and the two bits below the top one, the rest raw. libjxl uses it for
// modular residuals by default.
var encDataHybrid = encHybrid{splitExp: 4, msb: 2, lsb: 0}

// encode splits v into a token and the raw bits that follow it.
func (c encHybrid) encode(v uint32) (token uint32, nbits uint32, bits uint32) {
	split := uint32(1) << c.splitExp
	if v < split {
		return v, 0, 0
	}
	n := encFloorLog2(v)
	m := v - 1<<n
	token = split + (n-c.splitExp)<<(c.msb+c.lsb) +
		(m>>(n-c.msb))<<c.lsb + m&(1<<c.lsb-1)
	nbits = n - c.msb - c.lsb
	bits = (v >> c.lsb) & (1<<nbits - 1)
	return token, nbits, bits
}

// write writes the configuration for prefix codes, whose log alphabet size is
// 15 (§C.2.1).
func (c encHybrid) write(w *encBitWriter) { c.writeLog(w, 15) }

// writeLog writes the configuration for a log alphabet size of logAlpha: 15
// for a cluster's prefix code, 8 for LZ77 lengths (§C.2.1).
func (c encHybrid) writeLog(w *encBitWriter, logAlpha uint32) {
	w.write(encCeilLog2(logAlpha+1), uint64(c.splitExp))
	if c.splitExp != logAlpha {
		w.write(encCeilLog2(c.splitExp+1), uint64(c.msb))
		w.write(encCeilLog2(c.splitExp-c.msb+1), uint64(c.lsb))
	}
}

// encValue is one integer to code and the context it is read in.
type encValue struct {
	ctx uint8
	v   uint32
}

// encSymbol is one coded symbol: its cluster, token and raw bits.
type encSymbol struct {
	cluster uint8
	token   uint16
	nbits   uint8
	bits    uint32
}

// encStream gathers the integers of one entropy-coded stream, so that the
// histograms can be written before the symbols. Contexts and clusters are
// the same here: numCtx contexts, context i coded with prefix code i.
type encStream struct {
	numCtx int
	vals   []encValue
	// rle has a run of repeats coded as an LZ77 copy of the integer before
	// (§C.3.3), which is how a flat area costs nearly nothing where a
	// prefix code spends at least a bit a sample.
	rle bool

	lz77      bool // the stream as written uses LZ77
	minSymbol uint32
	syms      []encSymbol
}

func (s *encStream) add(ctx int, v uint32) {
	s.vals = append(s.vals, encValue{uint8(ctx), v})
}

// LZ77 as the encoder writes it: copies at distance 1 alone, of runs this
// long or longer, the length coded with encLenHybrid.
const (
	encLZ77MinLength = 3
	encRunThreshold  = 16
)

// encLenHybrid codes LZ77 lengths: a token for each length below 16, a token
// for each exponent above.
var encLenHybrid = encHybrid{splitExp: 4, msb: 0, lsb: 0}

// tokenize turns the integers into symbols, finding the runs when rle is
// set. With LZ77 the distance has a cluster of its own, numCtx, and is always
// the special distance 1, (1, 0): the integer just before (§C.3.3).
func (s *encStream) tokenize() {
	if cap(s.syms) < len(s.vals) {
		s.syms = make([]encSymbol, 0, len(s.vals))
	}
	s.syms = s.syms[:0]
	maxToken := uint32(0)
	for _, v := range s.vals {
		t, _, _ := encDataHybrid.encode(v.v)
		maxToken = max(maxToken, t)
	}
	// Literal tokens stay below the first LZ77 length token.
	s.minSymbol = max(maxToken+1, 8)
	s.lz77 = false
	for i := 0; i < len(s.vals); {
		v := s.vals[i]
		if s.rle && i > 0 && v.v == s.vals[i-1].v {
			run := 1
			for i+run < len(s.vals) && s.vals[i+run].v == v.v {
				run++
			}
			if run >= encRunThreshold {
				t, nbits, bits := encLenHybrid.encode(uint32(run - encLZ77MinLength))
				s.syms = append(s.syms, encSymbol{v.ctx, uint16(s.minSymbol + t), uint8(nbits), bits})
				s.syms = append(s.syms, encSymbol{uint8(s.numCtx), 1, 0, 0})
				s.lz77 = true
				i += run
				continue
			}
		}
		t, nbits, bits := encDataHybrid.encode(v.v)
		s.syms = append(s.syms, encSymbol{v.ctx, uint16(t), uint8(nbits), bits})
		i++
	}
}

// encPrefixCode is a canonical prefix code over one cluster's tokens.
type encPrefixCode struct {
	alphabet int     // the alphabet size written: the largest token plus one
	lengths  []uint8 // code length of each token, 0 if unused
	codes    []uint16
	single   bool // one symbol, which takes no bits
}

// writeCode writes the histograms (§C.2.1) for the stream and returns the
// codes the symbols are then written with. ctxMap gives the cluster of each
// of the decoder's contexts, and holds every cluster below s.numCtx; the
// stream's integers are gathered by cluster. With LZ77 the decoder has one
// context more, the distance's, which gets a cluster of its own.
func (s *encStream) writeCode(w *encBitWriter, ctxMap []int) []encPrefixCode {
	s.tokenize()
	numClusters := s.numCtx
	w.writeBool(s.lz77)
	if s.lz77 {
		w.writeU32(s.minSymbol, [4]encDist{encVal(224), encVal(512), encVal(4096), encBitsOff(15, 8)})
		w.writeU32(encLZ77MinLength, [4]encDist{encVal(3), encVal(4), encBitsOff(2, 5), encBitsOff(8, 9)})
		encLenHybrid.writeLog(w, 8)
		ctxMap = append(append([]int(nil), ctxMap...), numClusters)
		numClusters++
	}
	if len(ctxMap) > 1 {
		// A simple context map (§C.2.2).
		w.writeBool(true)
		nbits := encCeilLog2(uint32(numClusters))
		w.write(2, uint64(nbits))
		for _, c := range ctxMap {
			w.write(nbits, uint64(c))
		}
	}
	w.writeBool(true) // prefix codes
	for i := 0; i < numClusters; i++ {
		encDataHybrid.write(w)
	}
	freqs := make([][]uint64, numClusters)
	for _, sym := range s.syms {
		f := freqs[sym.cluster]
		if int(sym.token) >= len(f) {
			nf := make([]uint64, int(sym.token)+1)
			copy(nf, f)
			freqs[sym.cluster], f = nf, nf
		}
		f[sym.token]++
	}
	codes := make([]encPrefixCode, numClusters)
	for i, f := range freqs {
		alphabet := max(len(f), 1)
		codes[i] = encPrefixCode{alphabet: alphabet}
		codes[i].lengths = encHuffmanLengths(append(f, make([]uint64, alphabet-len(f))...), 15)
		codes[i].codes = encCanonicalCodes(codes[i].lengths)
		used := 0
		for _, l := range codes[i].lengths {
			if l != 0 {
				used++
			}
		}
		codes[i].single = used <= 1
	}
	// The alphabet sizes, then the codes (§C.2.1, §C.2.4).
	for _, c := range codes {
		if c.alphabet == 1 {
			w.writeBool(false)
			continue
		}
		w.writeBool(true)
		k := encFloorLog2(uint32(c.alphabet - 1))
		w.write(4, uint64(k))
		if k > 0 {
			w.write(uint(k), uint64(c.alphabet-1-1<<k))
		}
	}
	for _, c := range codes {
		encWritePrefixCode(w, c)
	}
	return codes
}

// writeSymbols writes every symbol with the codes.
func (s *encStream) writeSymbols(w *encBitWriter, codes []encPrefixCode) {
	for _, sym := range s.syms {
		c := &codes[sym.cluster]
		if !c.single {
			w.write(uint(c.lengths[sym.token]), uint64(c.codes[sym.token]))
		}
		w.write(uint(sym.nbits), uint64(sym.bits))
	}
}

// encHuffmanLengths returns code lengths no longer than limit for the
// frequencies: a Huffman code, its frequencies flattened until it fits. A
// lone used symbol gets length 1 (it is then coded with no bits at all); with
// no used symbol, symbol 0 does.
func encHuffmanLengths(freqs []uint64, limit int) []uint8 {
	lengths := make([]uint8, len(freqs))
	var used []int
	for s, f := range freqs {
		if f != 0 {
			used = append(used, s)
		}
	}
	if len(used) <= 1 {
		if len(used) == 1 {
			lengths[used[0]] = 1
		} else if len(lengths) > 0 {
			lengths[0] = 1
		}
		return lengths
	}
	w := make([]uint64, len(used))
	for i, s := range used {
		w[i] = freqs[s]
	}
	for {
		depths := encHuffmanDepths(w)
		ok := true
		for _, d := range depths {
			if d > limit {
				ok = false
				break
			}
		}
		if ok {
			for i, s := range used {
				lengths[s] = uint8(depths[i])
			}
			return lengths
		}
		for i := range w {
			w[i] = (w[i] + 1) / 2
		}
	}
}

// encHuffmanDepths builds a Huffman tree over weights (at least two) and
// returns each leaf's depth.
func encHuffmanDepths(weights []uint64) []int {
	n := len(weights)
	type node struct {
		w      uint64
		parent int
	}
	nodes := make([]node, n, 2*n)
	for i, wt := range weights {
		nodes[i] = node{wt, -1}
	}
	active := make([]int, n)
	for i := range active {
		active[i] = i
	}
	for len(active) > 1 {
		// Take the two lightest; ties go to the lower index, which keeps
		// the result deterministic.
		sort.SliceStable(active, func(a, b int) bool { return nodes[active[a]].w < nodes[active[b]].w })
		a, b := active[0], active[1]
		nodes = append(nodes, node{nodes[a].w + nodes[b].w, -1})
		p := len(nodes) - 1
		nodes[a].parent, nodes[b].parent = p, p
		active = append(active[2:], p)
	}
	depths := make([]int, n)
	for i := 0; i < n; i++ {
		d := 0
		for j := i; nodes[j].parent >= 0; j = nodes[j].parent {
			d++
		}
		depths[i] = d
	}
	return depths
}

// encCanonicalCodes assigns canonical codes (§C.2.4, RFC 7932 §3.2) in
// (length, symbol) order, each returned bit-reversed so that writing it least
// significant bit first sends its most significant bit first, as the decoder
// reads it.
func encCanonicalCodes(lengths []uint8) []uint16 {
	codes := make([]uint16, len(lengths))
	code := 0
	for l := 1; l <= 15; l++ {
		for s, sl := range lengths {
			if int(sl) != l {
				continue
			}
			rev := 0
			for b := 0; b < l; b++ {
				if code&(1<<b) != 0 {
					rev |= 1 << (l - 1 - b)
				}
			}
			codes[s] = uint16(rev)
			code++
		}
		code <<= 1
	}
	return codes
}

// encCodeLengthOrder is the order the code length code lengths are sent in
// (RFC 7932 §3.5).
var encCodeLengthOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// encCLCLCode is the fixed code of the code length code lengths 0 to 5
// (RFC 7932 §3.5) as value and length, the bits as written least
// significant first.
var encCLCLCode = [6][2]uint8{{0, 2}, {7, 4}, {3, 3}, {2, 2}, {1, 2}, {15, 4}}

// encWritePrefixCode writes one prefix code (§C.2.4). An alphabet of one symbol
// needs nothing; up to four used symbols take the simple form, more the
// form with code lengths that are prefix coded themselves, sent without the
// repeat codes 16 and 17.
func encWritePrefixCode(w *encBitWriter, c encPrefixCode) {
	if c.alphabet == 1 {
		return
	}
	var used []int
	for s, l := range c.lengths {
		if l != 0 {
			used = append(used, s)
		}
	}
	if len(used) <= 4 {
		w.write(2, 1) // HSKIP 1: the simple form
		w.write(2, uint64(len(used)-1))
		// The first symbol listed takes the shortest code.
		sort.SliceStable(used, func(a, b int) bool { return c.lengths[used[a]] < c.lengths[used[b]] })
		maxBits := encCeilLog2(uint32(c.alphabet))
		for _, s := range used {
			w.write(maxBits, uint64(s))
		}
		if len(used) == 4 {
			w.writeBool(c.lengths[used[0]] == 1) // tree select: 1,2,3,3
		}
		return
	}
	// The code length code over the lengths 0..15.
	var clFreq [18]uint64
	for _, l := range c.lengths {
		clFreq[l]++
	}
	clLengths := encHuffmanLengths(clFreq[:], 5)
	clCodes := encCanonicalCodes(clLengths)
	numCodes := 0
	for _, l := range clLengths {
		if l != 0 {
			numCodes++
		}
	}
	w.write(2, 0) // HSKIP 0
	space := 32
	for _, sym := range encCodeLengthOrder {
		l := clLengths[sym]
		e := encCLCLCode[l]
		w.write(uint(e[1]), uint64(e[0]))
		if l != 0 {
			space -= 32 >> l
		}
		// The reader stops once the code is complete; a single code length
		// leaves it incomplete, and then every entry is sent.
		if space == 0 {
			break
		}
	}
	for _, l := range c.lengths {
		if numCodes > 1 {
			w.write(uint(clLengths[l]), uint64(clCodes[l]))
		}
	}
}
