// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "errors"

// Entropy decoding (ISO/IEC 18181-1 Annex C): a set of distributions, each
// either an ANS table or a prefix code, chosen through a context map; symbols
// that are hybrid-integer tokens with raw low bits; and optional LZ77 copies
// over the decoded integers.

var (
	errBadHistogram  = errors.New("jpegxl: invalid entropy histogram")
	errBadContextMap = errors.New("jpegxl: invalid context map")
	errANSFinalState = errors.New("jpegxl: ANS stream did not end in its final state")
)

const (
	ansLogTabSize = 12
	ansTabSize    = 1 << ansLogTabSize
	// ansSignature is the ANS state's required value at the end of a stream
	// (§C.2.1), 0x13 shifted into the upper half.
	ansFinalState = 0x13 << 16
	// lz77WindowSize is the window of §C.3.3, 2^20 decoded integers.
	lz77WindowSize = 1 << 20
	maxClusters    = 256
)

// hybridUint is a HybridUintConfig (§C.2.3): how a token splits into a
// directly coded part and raw bits.
type hybridUint struct {
	splitExp uint32
	split    uint32
	msb      uint32
	lsb      uint32
}

func readHybridUintConfig(br *bitReader, logAlphaSize uint32) (hybridUint, error) {
	splitExp := br.readBits(ceilLog2(logAlphaSize + 1))
	var msb, lsb uint32
	if splitExp != logAlphaSize {
		msb = br.readBits(ceilLog2(splitExp + 1))
		if msb > splitExp {
			return hybridUint{}, errBadHistogram
		}
		lsb = br.readBits(ceilLog2(splitExp - msb + 1))
	}
	if msb+lsb > splitExp {
		return hybridUint{}, errBadHistogram
	}
	return hybridUint{splitExp: splitExp, split: 1 << splitExp, msb: msb, lsb: lsb}, nil
}

// decode turns a token into an integer, reading the raw bits it calls for.
func (c hybridUint) decode(br *bitReader, token uint32) uint32 {
	if token < c.split {
		return token
	}
	n := c.splitExp - c.msb - c.lsb + ((token - c.split) >> (c.msb + c.lsb))
	// libjxl masks the bit count to five bits rather than failing, and a
	// conforming stream never needs more than 32; masking keeps the two
	// decoders in step on the streams that matter and bounds the read.
	n &= 31
	low := token & (1<<c.lsb - 1)
	token >>= c.lsb
	bits := uint64(br.readBits(uint(n)))
	high := uint64(token&(1<<c.msb-1)) | 1<<c.msb
	return uint32((((high << n) | bits) << c.lsb) | uint64(low))
}

// ceilLog2 is the number of bits to hold values below x (x >= 1).
func ceilLog2(x uint32) uint {
	n := uint(0)
	for (uint32(1) << n) < x {
		n++
	}
	return n
}

// ansEntry is one bucket of the alias table of §C.2.6.
type ansEntry struct {
	cutoff  uint16
	right   uint16 // the symbol owning the bucket above cutoff
	offset1 uint16 // that symbol's offset, less cutoff
}

// entropyCode is everything a DecodeHistograms call (§C.2.1) produces.
type entropyCode struct {
	lz77          bool
	lz77MinSymbol uint32
	lz77MinLength uint32
	lz77LenConf   hybridUint
	distCluster   int     // the cluster of the extra LZ77 distance context
	clusterMap    []uint8 // context to cluster
	usePrefix     bool
	logAlphaSize  uint32
	configs       []hybridUint
	freqs         [][]uint16 // ANS: per cluster, frequency of each symbol
	tables        [][]ansEntry
	huff          []*huffman
	// degenerate[c] is the only symbol cluster c can produce, or -1.
	degenerate []int
}

// readEntropyCode reads the histograms for numContexts contexts.
func readEntropyCode(br *bitReader, numContexts int) (*entropyCode, error) {
	return readEntropyCodeDepth(br, numContexts, false)
}

func readEntropyCodeDepth(br *bitReader, numContexts int, disallowLZ77 bool) (*entropyCode, error) {
	c := &entropyCode{}
	c.lz77 = br.readBool()
	if c.lz77 {
		if disallowLZ77 {
			return nil, errBadHistogram
		}
		c.lz77MinSymbol = br.readU32(val(224), val(512), val(4096), bitsOff(15, 8))
		c.lz77MinLength = br.readU32(val(3), val(4), bitsOff(2, 5), bitsOff(8, 9))
		var err error
		if c.lz77LenConf, err = readHybridUintConfig(br, 8); err != nil {
			return nil, err
		}
		numContexts++
	}
	if br.err != nil {
		return nil, br.err
	}
	c.clusterMap = make([]uint8, numContexts)
	numClusters := 1
	if numContexts > 1 {
		var err error
		if numClusters, err = readContextMap(br, c.clusterMap); err != nil {
			return nil, err
		}
	}
	c.distCluster = int(c.clusterMap[numContexts-1])
	c.usePrefix = br.readBool()
	if c.usePrefix {
		c.logAlphaSize = prefixMaxBits
	} else {
		c.logAlphaSize = 5 + br.readBits(2)
	}
	c.configs = make([]hybridUint, numClusters)
	for i := range c.configs {
		var err error
		if c.configs[i], err = readHybridUintConfig(br, c.logAlphaSize); err != nil {
			return nil, err
		}
	}
	c.degenerate = make([]int, numClusters)
	if c.usePrefix {
		sizes := make([]int, numClusters)
		for i := range sizes {
			// A variable-length 16-bit count, the prefix-code counterpart of U8.
			n := 1
			if br.readBool() {
				k := uint(br.readBits(4))
				if k == 0 {
					n = 2
				} else {
					n = int(br.readBits(k)) + 1<<k + 1
				}
			}
			if n > 1<<prefixMaxBits {
				return nil, errBadHistogram
			}
			sizes[i] = n
		}
		c.huff = make([]*huffman, numClusters)
		for i := range c.huff {
			h, err := readPrefixCode(br, sizes[i])
			if err != nil {
				return nil, err
			}
			c.huff[i] = h
			c.degenerate[i] = -1
			if h.single {
				c.degenerate[i] = int(h.symbol0)
			}
		}
	} else {
		c.freqs = make([][]uint16, numClusters)
		c.tables = make([][]ansEntry, numClusters)
		for i := 0; i < numClusters; i++ {
			freqs, err := readANSDistribution(br, c.logAlphaSize)
			if err != nil {
				return nil, err
			}
			c.degenerate[i] = -1
			last := -1
			nz := 0
			for s, f := range freqs {
				if f != 0 {
					nz++
					last = s
				}
			}
			if nz == 1 {
				c.degenerate[i] = last
			}
			c.freqs[i] = freqs
			if c.tables[i], err = buildAliasTable(freqs, c.logAlphaSize); err != nil {
				return nil, err
			}
		}
	}
	if br.err != nil {
		return nil, br.err
	}
	return c, nil
}

// readContextMap reads the context-to-cluster map of §C.2.2 into m and
// returns the number of clusters.
func readContextMap(br *bitReader, m []uint8) (int, error) {
	if br.readBool() { // simple
		nbits := uint(br.readBits(2))
		for i := range m {
			m[i] = uint8(br.readBits(nbits))
		}
	} else {
		useMTF := br.readBool()
		// The map is itself entropy coded with one context. Nested LZ77 is
		// refused for maps of two entries or fewer, which bounds the
		// recursion at two levels exactly as libjxl does.
		code, err := readEntropyCodeDepth(br, 1, len(m) <= 2)
		if err != nil {
			return 0, err
		}
		r, err := newEntropyReader(br, code, 0)
		if err != nil {
			return 0, err
		}
		for i := range m {
			v := r.read(0)
			if v >= maxClusters {
				return 0, errBadContextMap
			}
			m[i] = uint8(v)
		}
		if err := r.finish(); err != nil {
			return 0, err
		}
		if useMTF {
			var mtf [256]uint8
			for i := range mtf {
				mtf[i] = uint8(i)
			}
			for i, idx := range m {
				v := mtf[idx]
				copy(mtf[1:int(idx)+1], mtf[:idx])
				mtf[0] = v
				m[i] = v
			}
		}
	}
	if br.err != nil {
		return 0, br.err
	}
	maxC := 0
	for _, v := range m {
		if int(v) > maxC {
			maxC = int(v)
		}
	}
	n := maxC + 1
	// Every cluster up to the largest must be used, or the histograms that
	// follow would include ones no context can reach (libjxl refuses it too).
	var seen [256]bool
	found := 0
	for _, v := range m {
		if !seen[v] {
			seen[v] = true
			found++
		}
	}
	if found != n {
		return 0, errBadContextMap
	}
	return n, nil
}

// logCountCode is the fixed prefix code for the log-counts of a distribution
// (§C.2.5), as symbol<<4|length indexed by the next seven bits.
var logCountCode = func() [128]uint8 {
	// Each entry is a code (the bits as read, first bit lowest), its length,
	// and its symbol: 3 bits for 6..10, 4 for 1..5, 5 for 0, 6 for 11 and 7
	// for 12 and 13, the RLE marker.
	var t [128]uint8
	type ent struct{ code, length, sym int }
	ents := []ent{
		{0, 3, 10}, {2, 3, 7}, {4, 3, 6}, {5, 3, 8}, {6, 3, 9},
		{3, 4, 3}, {11, 4, 1}, {7, 4, 5}, {15, 4, 2}, {9, 4, 4},
		{17, 5, 0}, {33, 6, 11}, {1, 7, 12}, {65, 7, 13},
	}
	for _, e := range ents {
		for k := e.code; k < 128; k += 1 << e.length {
			t[k] = uint8(e.sym<<4 | e.length)
		}
	}
	return t
}()

// readANSDistribution reads one distribution of 2^12 total frequency.
func readANSDistribution(br *bitReader, logAlphaSize uint32) ([]uint16, error) {
	alphabetMax := 1 << logAlphaSize
	if br.readBool() { // simple: one or two symbols
		n := int(br.readBits(1)) + 1
		var syms [2]int
		maxSym := 0
		for i := 0; i < n; i++ {
			syms[i] = int(br.readU8())
			if syms[i] > maxSym {
				maxSym = syms[i]
			}
		}
		if maxSym >= alphabetMax {
			return nil, errBadHistogram
		}
		f := make([]uint16, maxSym+1)
		if n == 1 {
			f[syms[0]] = ansTabSize
		} else {
			if syms[0] == syms[1] {
				return nil, errBadHistogram
			}
			f[syms[0]] = uint16(br.readBits(ansLogTabSize))
			f[syms[1]] = ansTabSize - f[syms[0]]
		}
		return f, br.err
	}
	if br.readBool() { // flat
		n := int(br.readU8()) + 1
		if n > alphabetMax {
			return nil, errBadHistogram
		}
		f := make([]uint16, n)
		for i := range f {
			f[i] = uint16(ansTabSize / n)
		}
		for i := 0; i < ansTabSize%n; i++ {
			f[i]++
		}
		return f, br.err
	}
	logLen := uint(0)
	for logLen < 3 && br.readBool() {
		logLen++
	}
	shift := (br.readBits(logLen) | 1<<logLen) - 1
	if shift > ansLogTabSize+1 {
		return nil, errBadHistogram
	}
	n := int(br.readU8()) + 3
	if n > alphabetMax {
		return nil, errBadHistogram
	}
	logCounts := make([]uint8, n)
	same := make([]int, n)
	omitLog, omitPos := -1, -1
	for i := 0; i < n; i++ {
		e := logCountCode[br.peekBits(7)]
		br.skipBits(uint(e & 15))
		lc := e >> 4
		logCounts[i] = lc
		if lc == ansLogTabSize+1 {
			rle := int(br.readU8())
			same[i] = rle + 5
			i += rle + 3
			continue
		}
		if int(lc) > omitLog {
			omitLog, omitPos = int(lc), i
		}
	}
	if br.err != nil {
		return nil, br.err
	}
	if omitPos < 0 {
		return nil, errBadHistogram
	}
	f := make([]uint16, n)
	total := 0
	prev, numSame := 0, 0
	for i := 0; i < n; i++ {
		if same[i] != 0 {
			numSame = same[i] - 1
			if i > 0 {
				prev = int(f[i-1])
			} else {
				prev = 0
			}
		}
		var v int
		if numSame > 0 {
			v = prev
			numSame--
		} else {
			code := int(logCounts[i])
			switch {
			case i == omitPos || code == 0:
				continue
			case code == 1:
				v = 1
			default:
				// The number of raw bits refining a count shrinks as the
				// count's magnitude falls (§C.2.5).
				lc := code - 1
				bitcount := int(shift) - (ansLogTabSize-lc)>>1
				if bitcount > lc {
					bitcount = lc
				}
				if bitcount < 0 {
					bitcount = 0
				}
				v = 1<<lc + int(br.readBits(uint(bitcount)))<<(lc-bitcount)
			}
		}
		f[i] = uint16(v)
		total += v
	}
	if br.err != nil {
		return nil, br.err
	}
	if total >= ansTabSize {
		return nil, errBadHistogram
	}
	f[omitPos] = uint16(ansTabSize - total)
	return f, nil
}

// buildAliasTable builds the alias table of §C.2.6 from frequencies summing
// to 2^12. The construction order (stacks, filled and emptied from the back)
// is normative: the encoder builds the same table.
func buildAliasTable(freqs []uint16, logAlphaSize uint32) ([]ansEntry, error) {
	tableSize := 1 << logAlphaSize
	entrySize := ansTabSize >> logAlphaSize
	// Trailing zero frequencies do not count toward the alphabet size.
	n := len(freqs)
	for n > 0 && freqs[n-1] == 0 {
		n--
	}
	if n > tableSize {
		return nil, errBadHistogram
	}
	t := make([]ansEntry, tableSize)
	sum := 0
	for _, f := range freqs[:n] {
		sum += int(f)
	}
	if n == 0 {
		// An empty distribution acts as symbol 0 with every slot.
		for i := range t {
			t[i] = ansEntry{cutoff: 0, right: 0, offset1: uint16(entrySize * i)}
		}
		return t, nil
	}
	if sum != ansTabSize {
		return nil, errBadHistogram
	}
	for s, f := range freqs[:n] {
		if int(f) == ansTabSize {
			for i := range t {
				t[i] = ansEntry{cutoff: 0, right: uint16(s), offset1: uint16(entrySize * i)}
			}
			return t, nil
		}
	}
	cutoffs := make([]int, tableSize)
	var under, over []int
	for i := 0; i < n; i++ {
		cutoffs[i] = int(freqs[i])
		if cutoffs[i] > entrySize {
			over = append(over, i)
		} else if cutoffs[i] < entrySize {
			under = append(under, i)
		}
	}
	for i := n; i < tableSize; i++ {
		under = append(under, i)
	}
	for len(over) > 0 {
		o := over[len(over)-1]
		over = over[:len(over)-1]
		if len(under) == 0 {
			return nil, errBadHistogram
		}
		u := under[len(under)-1]
		under = under[:len(under)-1]
		by := entrySize - cutoffs[u]
		cutoffs[o] -= by
		t[u].right = uint16(o)
		t[u].offset1 = uint16(cutoffs[o])
		if cutoffs[o] < entrySize {
			under = append(under, o)
		} else if cutoffs[o] > entrySize {
			over = append(over, o)
		}
	}
	for i := range t {
		if cutoffs[i] == entrySize {
			t[i] = ansEntry{cutoff: 0, right: uint16(i), offset1: 0}
		} else {
			t[i].offset1 -= uint16(cutoffs[i])
			t[i].cutoff = uint16(cutoffs[i])
		}
	}
	return t, nil
}

// specialDistances are the 120 short (dx, dy) offsets of §C.3.3 that an LZ77
// distance below 120 selects when the stream is two-dimensional.
var specialDistances = [120][2]int8{
	{0, 1}, {1, 0}, {1, 1}, {-1, 1}, {0, 2}, {2, 0}, {1, 2}, {-1, 2},
	{2, 1}, {-2, 1}, {2, 2}, {-2, 2}, {0, 3}, {3, 0}, {1, 3}, {-1, 3},
	{3, 1}, {-3, 1}, {2, 3}, {-2, 3}, {3, 2}, {-3, 2}, {0, 4}, {4, 0},
	{1, 4}, {-1, 4}, {4, 1}, {-4, 1}, {3, 3}, {-3, 3}, {2, 4}, {-2, 4},
	{4, 2}, {-4, 2}, {0, 5}, {3, 4}, {-3, 4}, {4, 3}, {-4, 3}, {5, 0},
	{1, 5}, {-1, 5}, {5, 1}, {-5, 1}, {2, 5}, {-2, 5}, {5, 2}, {-5, 2},
	{4, 4}, {-4, 4}, {3, 5}, {-3, 5}, {5, 3}, {-5, 3}, {0, 6}, {6, 0},
	{1, 6}, {-1, 6}, {6, 1}, {-6, 1}, {2, 6}, {-2, 6}, {6, 2}, {-6, 2},
	{4, 5}, {-4, 5}, {5, 4}, {-5, 4}, {3, 6}, {-3, 6}, {6, 3}, {-6, 3},
	{0, 7}, {7, 0}, {1, 7}, {-1, 7}, {5, 5}, {-5, 5}, {7, 1}, {-7, 1},
	{4, 6}, {-4, 6}, {6, 4}, {-6, 4}, {2, 7}, {-2, 7}, {7, 2}, {-7, 2},
	{3, 7}, {-3, 7}, {7, 3}, {-7, 3}, {5, 6}, {-5, 6}, {6, 5}, {-6, 5},
	{8, 0}, {4, 7}, {-4, 7}, {7, 4}, {-7, 4}, {8, 1}, {8, 2}, {6, 6},
	{-6, 6}, {8, 3}, {5, 7}, {-5, 7}, {7, 5}, {-7, 5}, {8, 4}, {6, 7},
	{-6, 7}, {7, 6}, {-7, 6}, {8, 5}, {7, 7}, {-7, 7}, {8, 6}, {8, 7},
}

// entropyReader decodes integers with an entropyCode. Each coded stream gets
// its own reader, since the ANS state and the LZ77 window are per stream.
type entropyReader struct {
	br    *bitReader
	code  *entropyCode
	state uint32
	// LZ77 state.
	window     []uint32
	numToCopy  uint32
	copyPos    uint64
	numDecoded uint64
	special    [120]uint64
	numSpecial uint64
}

// newEntropyReader starts a stream; distMultiplier is the row width that
// gives special distances their meaning, or 0 for a one-dimensional stream.
func newEntropyReader(br *bitReader, code *entropyCode, distMultiplier int) (*entropyReader, error) {
	r := &entropyReader{br: br, code: code, state: ansFinalState}
	if !code.usePrefix {
		r.state = br.readBits(32)
	}
	if code.lz77 {
		r.window = make([]uint32, lz77WindowSize)
		if distMultiplier != 0 {
			r.numSpecial = 120
			for i, d := range specialDistances {
				v := int(d[0]) + distMultiplier*int(d[1])
				if v < 1 {
					v = 1
				}
				r.special[i] = uint64(v)
			}
		}
	}
	return r, br.err
}

// readSymbol decodes one token from the given cluster.
func (r *entropyReader) readSymbol(cluster int) uint32 {
	c := r.code
	if c.usePrefix {
		return c.huff[cluster].read(r.br)
	}
	res := r.state & (ansTabSize - 1)
	logEntry := ansLogTabSize - c.logAlphaSize
	i := res >> logEntry
	pos := res & (1<<logEntry - 1)
	e := c.tables[cluster][i]
	var sym, offset uint32
	if pos < uint32(e.cutoff) {
		sym, offset = i, pos
	} else {
		sym, offset = uint32(e.right), uint32(e.offset1)+pos
	}
	var freq uint32
	if f := c.freqs[cluster]; int(sym) < len(f) {
		freq = uint32(f[sym])
	}
	r.state = freq*(r.state>>ansLogTabSize) + offset
	if r.state < 1<<16 {
		r.state = r.state<<16 | r.br.readBits(16)
	}
	return sym
}

// read decodes one integer in the given context.
func (r *entropyReader) read(ctx int) uint32 {
	if r.numToCopy > 0 {
		return r.copyOne()
	}
	c := r.code
	cluster := int(c.clusterMap[ctx])
	token := r.readSymbol(cluster)
	if c.lz77 && token >= c.lz77MinSymbol {
		n := uint64(c.lz77LenConf.decode(r.br, token-c.lz77MinSymbol)) + uint64(c.lz77MinLength)
		if n > 1<<32-1 {
			// libjxl's length wraps here and the stream is invalid.
			if r.br.err == nil {
				r.br.err = errBadHistogram
			}
			return 0
		}
		r.numToCopy = uint32(n)
		dtoken := r.readSymbol(c.distCluster)
		dist := uint64(c.configs[c.distCluster].decode(r.br, dtoken))
		if dist < r.numSpecial {
			dist = r.special[dist]
		} else {
			dist = dist + 1 - r.numSpecial
		}
		if dist > r.numDecoded {
			dist = r.numDecoded
		}
		if dist > lz77WindowSize {
			dist = lz77WindowSize
		}
		r.copyPos = r.numDecoded - dist
		// A distance of zero can only arise before anything is decoded, and
		// copying from there reads the window's initial zeros (§C.3.3).
		return r.copyOne()
	}
	v := c.configs[cluster].decode(r.br, token)
	if c.lz77 {
		r.window[r.numDecoded&(lz77WindowSize-1)] = v
		r.numDecoded++
	}
	return v
}

func (r *entropyReader) copyOne() uint32 {
	v := r.window[r.copyPos&(lz77WindowSize-1)]
	r.copyPos++
	r.numToCopy--
	r.window[r.numDecoded&(lz77WindowSize-1)] = v
	r.numDecoded++
	return v
}

// finish checks the end-of-stream condition: an ANS stream must return to
// its initial state (§C.2.1), which catches most corruption.
func (r *entropyReader) finish() error {
	if r.br.err != nil {
		return r.br.err
	}
	if !r.code.usePrefix && r.state != ansFinalState {
		return errANSFinalState
	}
	return nil
}

// isSingleValue reports whether every integer the cluster for ctx will
// produce is the same, without LZ77, and what it is.
func (r *entropyReader) singleValue(ctx int) (uint32, bool) {
	c := r.code
	if c.lz77 {
		return 0, false
	}
	cl := int(c.clusterMap[ctx])
	s := c.degenerate[cl]
	if s < 0 || uint32(s) >= c.configs[cl].split {
		return 0, false
	}
	return uint32(s), true
}
