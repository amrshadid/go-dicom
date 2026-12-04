package jpeg2000

// The tier-1 block decoder, PS 15444-1 Annex D.
//
// A code-block's bytes are one MQ-coded stream, and this is what reads it. The
// coefficients are decoded a bit plane at a time, most significant first, and
// each plane in three passes: significance propagation, magnitude refinement,
// and cleanup. Which pass a coefficient's bit belongs to depends on what its
// neighbors have done so far, so the passes are not independent — they walk
// the same block in the same order, and the order is what keeps encoder and
// decoder in step.
//
// The contexts are the point of the whole design: a bit is coded against a
// probability learned from the eight neighbors, so a smooth image spends
// almost nothing on the long runs of zeros that make up most of a subband.
//
// The code-block style options (D.5 to D.7) are decoded in decodeStyled, apart
// from the loop that decodes style 0, which is what nearly every file uses.

// The 19 contexts (Table D.1 and following): nine for significance, one for the
// run of a cleanup pass, five for sign, three for refinement, and one uniform.
const (
	cxZero       = 0 // significance, contexts 0..8
	cxSignFirst  = 9 // sign, contexts 9..13
	cxRefineNone = 14
	cxRefineNear = 15
	cxRefineMore = 16
	cxRunLen     = 17
	cxUniform    = 18
	numContexts  = 19
)

// Coefficient state, one word per sample.
//
// The low bits are the coefficient's own state. The high bits say which of its
// eight neighbors are significant, and they are written by the neighbor when it
// becomes significant rather than read back when a context is needed: the
// context of a sample is then a table lookup on those eight bits, instead of
// eight loads and a count. Tier-1 asks for a context far more often than a
// coefficient becomes significant, so paying at the write is much the cheaper
// side — it was 43% of a decode before the change.
const (
	flagSignificant = 1 << iota
	flagVisited     // coded in the significance pass of this bit plane
	flagRefined     // has been through at least one refinement pass
	flagNegative

	// The eight neighbors, in the order the lookup table counts them: the two
	// horizontal, the two vertical, then the four diagonal.
	flagLeft
	flagRight
	flagUp
	flagDown
	flagNW
	flagNE
	flagSW
	flagSE

	flagNeighbors = flagLeft | flagRight | flagUp | flagDown |
		flagNW | flagNE | flagSW | flagSE
	neighborShift = 4 // where the neighbor bits start
)

// passState is what the coding passes know about a code-block as they walk
// it: which coefficients are significant, their signs, and what each one's
// neighbors have done. The decoder and the encoder walk the same block in the
// same order and must choose the same context for every decision, so the
// state and the rules that read it are in one place, used by both.
//
// The sample grid is padded by one on every side, so the eight neighbors of a
// real sample always exist and no neighbor lookup needs a bounds test. The
// padding stays zero, which is exactly what a sample outside the block should
// contribute: blocks are coded independently, and a neighbor in another block
// is treated as insignificant (D.3).
type passState struct {
	w, h   int
	stride int
	flags  []uint16
	// zc is the significance context table for this band's orientation.
	zc *[256]uint8
	// vertical is the vertically causal context (D.7): the last row of each
	// stripe of four takes no context from the row below it, which belongs
	// to the next stripe.
	vertical bool
}

// newPassState prepares the state of a block of w by h samples.
func newPassState(w, h, bandType int) passState {
	stride := w + 2
	return passState{
		w:      w,
		h:      h,
		stride: stride,
		flags:  make([]uint16, stride*(h+2)),
		zc:     &zeroCodingTables[orientationOf(bandType)],
	}
}

// blockDecoder decodes one code-block.
type blockDecoder struct {
	passState
	data []int32 // magnitudes, built up plane by plane

	mq *mqDecoder
}

// neighborWrite is one of the eight bits a newly significant coefficient sets:
// where the neighbor sits, and which of its neighbor bits this one is. Read
// each entry as "the neighbor at (dx, dy) learns that the coefficient on its
// opposite side became significant".
type neighborWrite struct {
	dx, dy int
	bit    uint16
}

var neighborWrites = [8]neighborWrite{
	{-1, 0, flagRight}, {1, 0, flagLeft},
	{0, -1, flagDown}, {0, 1, flagUp},
	{-1, -1, flagSE}, {1, -1, flagSW},
	{-1, 1, flagNE}, {1, 1, flagNW},
}

// newBlockDecoder prepares a decoder for a block of w by h samples.
func newBlockDecoder(w, h, bandType int, data []byte) *blockDecoder {
	return &blockDecoder{
		passState: newPassState(w, h, bandType),
		data:      make([]int32, w*h),
		mq:        newMQDecoder(data, numContexts),
	}
}

// Band orientations, which is what the significance context depends on: the LL
// and LH bands share a table, HL has it transposed, and HH has its own.
const (
	orientLLandLH = 0
	orientHL      = 1
	orientHH      = 2
)

func orientationOf(bandType int) int {
	switch bandType {
	case BandHL:
		return orientHL
	case BandHH:
		return orientHH
	default:
		return orientLLandLH
	}
}

// zeroCodingTables is Table D.1 as one entry per arrangement of the eight
// neighbors, built once. The table is the decoder's only copy of the rules:
// there is no second path that computes a context from counts at decode time,
// so what the tests check is what runs.
var zeroCodingTables = func() [3][256]uint8 {
	var tables [3][256]uint8
	for orientation := range tables {
		for mask := 0; mask < 256; mask++ {
			h := bitsIn(mask, 0, 1)
			v := bitsIn(mask, 2, 3)
			d := bitsIn(mask, 4, 5, 6, 7)
			tables[orientation][mask] = uint8(zeroCodingContext(orientation, h, v, d))
		}
	}
	return tables
}()

func bitsIn(mask int, positions ...int) int {
	n := 0
	for _, p := range positions {
		if mask&(1<<p) != 0 {
			n++
		}
	}
	return n
}

// index is the offset of sample (x, y) in the padded flag grid.
func (b *passState) index(x, y int) int { return (y+1)*b.stride + x + 1 }

// SubbandIndex is where a subband's quantization values sit in a QCD or QCC
// list (A.6.4): the LL band first, then HL, LH and HH of each resolution.
func SubbandIndex(resolution, bandType int) int {
	if resolution == 0 {
		return 0
	}
	return 3*(resolution-1) + bandType
}

// MagnitudeBits is Mb, how many bit planes a subband's coefficients can hold
// (Equation E-2): the guard bits plus the band's exponent, less one. It is what
// a code-block's zero bit planes are counted down from, so getting it wrong
// shifts every coefficient of the band by a power of two.
func MagnitudeBits(q Quantization, band Band, resolution, levels int) (int, error) {
	exponent := 0
	switch q.Style {
	case QuantDerived:
		// E-5: one exponent is signaled, and each band's is derived from how
		// many decompositions separate it from the image.
		if len(q.Exponents) == 0 {
			return 0, errorf("a derived quantization with no exponent")
		}
		exponent = q.Exponents[0] + band.Level - levels
	default:
		index := SubbandIndex(resolution, band.Type)
		if index < 0 || index >= len(q.Exponents) {
			return 0, errorf("subband %d has no quantization exponent, of %d given",
				index, len(q.Exponents))
		}
		exponent = q.Exponents[index]
	}

	bits := q.GuardBits + exponent - 1
	if bits < 0 || bits > 31 {
		return 0, errorf("a subband claiming %d magnitude bits", bits)
	}
	return bits, nil
}

// DecodeBlock decodes one code-block into signed coefficients, row by row.
//
// The values returned are in units of half a coefficient: a returned 3 means
// 1.5. The half is the reconstruction estimate a truncated coefficient carries
// (see setSignificant), and it is kept rather than rounded away because a lossy
// decode multiplies these by a quantization step, where half a unit still
// counts. Dividing by two, rounding towards zero, gives the coefficient.
//
// magnitudeBits is the band's Mb, from MagnitudeBits.
//
// An HT code-block (T.814), one whose Style has BlockStyleHT, is decoded by
// the HT block decoder into the same values.
func DecodeBlock(block CodeBlockData, magnitudeBits int) ([]int32, error) {
	if block.Style&BlockStyleHT != 0 {
		return decodeHTBlock(&block, magnitudeBits)
	}
	d, err := decodeBlock(&block, magnitudeBits)
	if err != nil {
		return nil, err
	}
	return d.data, nil
}

// DecodeBlockBytesReadForTest decodes a block and reports how far into its data
// the coding passes read.
//
// It exists for the test that requires every code-block of every fixture to
// land on its last byte, which is the check that says tier-1 made the encoder's
// decisions in the encoder's contexts. That test reads the corpus, so it has to
// live in the external test package, which cannot see decodeBlock.
//
// Deprecated: for tests only. It is exported because the tests that use it
// are in the external test package, and is not part of the package's API: it
// may change or go in a later major version.
func DecodeBlockBytesReadForTest(block CodeBlockData, magnitudeBits int) (int, error) {
	d, err := decodeBlock(&block, magnitudeBits)
	if err != nil {
		return 0, err
	}
	return d.mq.bp, nil
}

// decodeBlock is DecodeBlock, returning the decoder itself so that tests can
// ask how much of the block's data the passes consumed.
func decodeBlock(block *CodeBlockData, magnitudeBits int) (*blockDecoder, error) {
	w, h := block.Block.Width(), block.Block.Height()
	if w <= 0 || h <= 0 {
		return nil, errorf("a code-block of %dx%d samples", w, h)
	}
	if w > 1<<12 || h > 1<<12 || w*h > 1<<22 {
		return nil, errorf("a code-block of %dx%d samples is larger than any legal one", w, h)
	}

	d := newBlockDecoder(w, h, block.BandType, block.Data)

	for _, start := range initialContexts {
		d.mq.setContext(int(start[0]), start[1], 0)
	}

	// The first plane a block can hold is its most significant, less the planes
	// the header said are entirely zero. The first pass of that plane is always
	// a cleanup pass: with nothing significant yet, the other two have nothing
	// to say (D.2).
	plane := magnitudeBits - 1 - block.ZeroBitPlanes
	if plane < 0 {
		// Every plane the band could hold is zero, so the block is all zeros.
		return d, nil
	}
	// One less than an int32 holds: the estimates below are kept in units of
	// half a coefficient, which costs a bit.
	if plane > 29 {
		return nil, errorf("a code-block claims bit plane %d, past what an int32 holds", plane)
	}

	// A block's planes allow exactly three passes each, less the two the first
	// plane does not have: it opens with a cleanup pass, since nothing is
	// significant yet for the other two to work on. More passes than that is a
	// contradiction within the header, and the usual cause is a field read at
	// the wrong width — which is worth saying rather than quietly truncating.
	if limit := 3*(plane+1) - 2; block.Passes > limit {
		return nil, errorf("a code-block claims %d coding passes, of the %d its %d bit planes hold",
			block.Passes, limit, plane+1)
	}

	if block.Style != 0 {
		if err := d.decodeStyled(block, plane); err != nil {
			return nil, err
		}
		d.applySigns()
		return d, nil
	}

	passType := passCleanup
	for pass := 0; pass < block.Passes && plane >= 0; pass++ {
		switch passType {
		case passSignificance:
			d.significancePass(plane)
		case passRefinement:
			d.refinementPass(plane)
		case passCleanup:
			d.cleanupPass(plane)
		}

		if passType == passCleanup {
			plane--
			passType = passSignificance
		} else {
			passType++
		}
	}

	d.applySigns()
	return d, nil
}

// decodeStyled runs a code-block's passes under the code-block style options
// (D.5 to D.7), starting at bit plane first. It is apart from decodeBlock's
// loop so that a block coded with style 0, which is nearly every block there
// is, pays nothing for options it does not use.
//
// The block's data is a sequence of codeword segments, each its own
// terminated stream. A segment's passes are raw when bypass is on and the
// segment opens with a significance or refinement pass below the four most
// significant planes the block codes (D.6); the rest are MQ-coded, and an
// MQ-coded segment restarts the decoder on its own bytes without forgetting
// the contexts, unless reset puts them back after every MQ-coded pass. The
// segmentation symbol is four uniform decisions after each cleanup pass.
// Their value, 1010, is not checked: the reference decoder reads them and
// moves on too, and a pass cut short by rate allocation may end without them
// intact. Predictable termination is how the encoder ended its segments, and
// asks nothing of a decoder.
func (d *blockDecoder) decodeStyled(block *CodeBlockData, first int) error {
	d.vertical = block.Style&BlockStyleVertical != 0
	segments := block.Segments
	if len(segments) == 0 {
		segments = []CodewordSegment{{Passes: block.Passes, Length: len(block.Data)}}
	}

	var raw rawDecoder
	plane, passType := first, passCleanup
	offset, segment, left, bypassed := 0, -1, 0, false
	for pass := 0; pass < block.Passes && plane >= 0; pass++ {
		if left == 0 {
			segment++
			if segment >= len(segments) {
				return errorf("a code-block's %d coding passes run past its %d codeword segments",
					block.Passes, len(segments))
			}
			s := segments[segment]
			if s.Length < 0 || s.Passes <= 0 || offset+s.Length > len(block.Data) {
				return errorf("codeword segment %d of a code-block claims %d passes in %d bytes, %d remain",
					segment, s.Passes, s.Length, len(block.Data)-offset)
			}
			data := block.Data[offset : offset+s.Length]
			offset += s.Length
			left = s.Passes
			bypassed = block.Style&BlockStyleBypass != 0 && passType != passCleanup && plane <= first-4
			if bypassed {
				raw = rawDecoder{data: data}
			} else {
				d.mq.start(data)
			}
		}

		switch {
		case bypassed && passType == passSignificance:
			d.significancePassRaw(plane, &raw)
		case bypassed && passType == passRefinement:
			d.refinementPassRaw(plane, &raw)
		case passType == passSignificance:
			d.significancePass(plane)
		case passType == passRefinement:
			d.refinementPass(plane)
		default:
			d.cleanupPass(plane)
			if block.Style&BlockStyleSegmentation != 0 {
				for range 4 {
					d.mq.decode(cxUniform)
				}
			}
		}
		if block.Style&BlockStyleReset != 0 && !bypassed {
			d.mq.resetContexts()
		}
		if d.vertical {
			d.forgetTheRowBelow()
		}
		left--

		if passType == passCleanup {
			plane--
			passType = passSignificance
		} else {
			passType++
		}
	}
	return nil
}

// significancePassRaw is significancePass with selective arithmetic coding
// bypass (D.6): the same coefficients in the same order, each decision and
// each sign a raw bit, a sign of 1 being negative.
func (b *blockDecoder) significancePassRaw(plane int, raw *rawDecoder) {
	for y0 := 0; y0 < b.h; y0 += 4 {
		for x := 0; x < b.w; x++ {
			i := b.index(x, y0)
			for y := y0; y < y0+4 && y < b.h; y, i = y+1, i+b.stride {
				f := b.flags[i]
				if f&flagSignificant != 0 || f&flagNeighbors == 0 {
					continue
				}
				if raw.bit() == 1 {
					b.setSignificant(x, y, i, plane)
					if raw.bit() == 1 {
						b.flags[i] |= flagNegative
					}
				}
				b.flags[i] |= flagVisited
			}
		}
	}
}

// refinementPassRaw is refinementPass with selective arithmetic coding bypass:
// one raw bit per coefficient refined.
func (b *blockDecoder) refinementPassRaw(plane int, raw *rawDecoder) {
	for y0 := 0; y0 < b.h; y0 += 4 {
		for x := 0; x < b.w; x++ {
			i := b.index(x, y0)
			for y := y0; y < y0+4 && y < b.h; y, i = y+1, i+b.stride {
				f := b.flags[i]
				if f&flagSignificant == 0 || f&flagVisited != 0 {
					continue
				}
				if raw.bit() == 1 {
					b.data[y*b.w+x] += 1 << uint(plane)
				} else {
					b.data[y*b.w+x] -= 1 << uint(plane)
				}
				b.flags[i] |= flagRefined
			}
		}
	}
}

// The three pass types, in the order they run within a bit plane.
const (
	passSignificance = iota
	passRefinement
	passCleanup
)

// zeroCodingContext is Table D.1: the context a significance bit is coded in,
// from how many of the horizontal, vertical and diagonal neighbors are already
// significant. The HL band's rules are the LL and LH ones with the horizontal
// and vertical roles exchanged, because its structure is transposed.
func zeroCodingContext(orientation, h, v, d int) int {
	if orientation == orientHL {
		h, v = v, h
	}

	if orientation == orientHH {
		hv := h + v
		switch {
		case d >= 3:
			return 8
		case d == 2:
			if hv >= 1 {
				return 7
			}
			return 6
		case d == 1:
			if hv >= 2 {
				return 5
			}
			return 3 + hv
		default:
			if hv >= 2 {
				return 2
			}
			return hv
		}
	}

	switch {
	case h == 2:
		return 8
	case h == 1:
		switch {
		case v >= 1:
			return 7
		case d >= 1:
			return 6
		default:
			return 5
		}
	case v == 2:
		return 4
	case v == 1:
		return 3
	case d >= 2:
		return 2
	default:
		return d
	}
}

// significanceContext looks up the context of the sample at flag index i.
func (b *passState) significanceContext(i int) int {
	return int(b.zc[(b.flags[i]>>neighborShift)&0xFF])
}

// signContext is the context and the XOR bit for a sign (Table D.3 and D.4).
//
// The horizontal and vertical neighbors vote: each contributes +1 if it is
// significant and positive, -1 if significant and negative, and nothing if it is
// not significant yet. The two sums pick one of five contexts and say whether
// the decoded bit means the sign it appears to or its opposite.
func (b *passState) signContext(i int) (int, int) {
	h := b.contribution(i-1) + b.contribution(i+1)
	v := b.contribution(i - b.stride)
	if !b.vertical || (i/b.stride-1)%4 != 3 {
		v += b.contribution(i + b.stride)
	}
	h, v = clampUnit(h), clampUnit(v)

	if h == 0 {
		switch v {
		case 0:
			return cxSignFirst, 0
		case 1:
			return cxSignFirst + 1, 0
		default:
			return cxSignFirst + 1, 1
		}
	}
	if h == 1 {
		switch v {
		case 0:
			return cxSignFirst + 3, 0
		case 1:
			return cxSignFirst + 4, 0
		default:
			return cxSignFirst + 2, 0
		}
	}
	switch v {
	case 0:
		return cxSignFirst + 3, 1
	case 1:
		return cxSignFirst + 2, 1
	default:
		return cxSignFirst + 4, 1
	}
}

// contribution is one neighbor's vote for the sign context: +1 positive, -1
// negative, 0 not yet significant.
func (b *passState) contribution(i int) int {
	f := b.flags[i]
	if f&flagSignificant == 0 {
		return 0
	}
	if f&flagNegative != 0 {
		return -1
	}
	return 1
}

func clampUnit(v int) int {
	switch {
	case v > 1:
		return 1
	case v < -1:
		return -1
	}
	return v
}

// decodeSign reads a coefficient's sign and records it.
func (b *blockDecoder) decodeSign(i int) {
	cx, xorBit := b.signContext(i)
	if b.mq.decode(cx)^xorBit == 1 {
		b.flags[i] |= flagNegative
	}
}

// setSignificant marks a coefficient significant and gives it the value its
// new bit plane implies.
//
// That value is the middle of the interval the bit plane leaves open, not its
// floor. A coefficient that first becomes significant at plane p is known only
// to lie in [2^p, 2^(p+1)), and the best estimate of it is 1.5 * 2^p. Taking
// the floor instead biases every truncated coefficient downwards, which is
// visible in the decoded image: against pydicom it was 1005 of MR_small's 4096
// samples wrong, three quarters of them low by one.
//
// The half is carried by working in units of half a coefficient throughout and
// halving at the end (applySigns), so the estimate stays exact in integers. A
// coefficient decoded all the way to plane 0 comes out at its true value, since
// the half is then below the last bit and the halving drops it.
func (b *blockDecoder) setSignificant(x, y, i, plane int) {
	b.markSignificant(i)
	b.data[y*b.w+x] = 3 << uint(plane)
}

// markSignificant records that the coefficient at flag index i has become
// significant, and tells its eight neighbors.
func (b *passState) markSignificant(i int) {
	b.flags[i] |= flagSignificant
	for _, n := range neighborWrites {
		b.flags[i+n.dy*b.stride+n.dx] |= n.bit
	}
}

// forgetTheRowBelow applies the vertically causal context (D.7) between
// passes: in the last row of every stripe it clears the bits that say a
// neighbor in the row below, the next stripe's first, is significant.
//
// Clearing after the pass is the same as never setting them. Only the
// coefficient directly below sets those three bits of a sample, so nothing
// else is lost; and a pass finishes a stripe before it starts the next, so
// a bit set while the stripe below is coded is not read until a later pass,
// by which time it is gone. Doing it here keeps markSignificant, which every
// block runs for every coefficient that becomes significant, as small as it
// was and inlined.
func (b *passState) forgetTheRowBelow() {
	const below = flagDown | flagSW | flagSE
	for y := 3; y+1 < b.h; y += 4 {
		start := b.index(0, y)
		for k := start; k < start+b.w; k++ {
			b.flags[k] &^= below
		}
	}
}

// initialContexts are the contexts that do not start at state 0 (Table D.7),
// as (context, state) pairs. The encoder and the decoder start from the same
// ones or agree on nothing after the first decision.
var initialContexts = [3][2]uint8{{cxUniform, 46}, {cxRunLen, 3}, {cxZero, 4}}

// significancePass is D.3.1: every coefficient that is not yet significant but
// has a significant neighbor gets a bit. Those are the ones most likely to
// become significant in this plane, which is why they are coded first and why a
// truncated stream loses the least.
func (b *blockDecoder) significancePass(plane int) {
	for y0 := 0; y0 < b.h; y0 += 4 {
		for x := 0; x < b.w; x++ {
			i := b.index(x, y0)
			for y := y0; y < y0+4 && y < b.h; y, i = y+1, i+b.stride {
				f := b.flags[i]
				// Significant already, or with no significant neighbor: the
				// first has nothing left to say in this pass, the second
				// belongs to the cleanup pass and is not marked visited.
				if f&flagSignificant != 0 || f&flagNeighbors == 0 {
					continue
				}
				if b.mq.decode(b.significanceContext(i)) == 1 {
					b.setSignificant(x, y, i, plane)
					b.decodeSign(i)
				}
				b.flags[i] |= flagVisited
			}
		}
	}
}

// refinementPass is D.3.2: one more bit of every coefficient that was already
// significant before this plane. The first refinement of a coefficient uses a
// context chosen by its neighbors, later ones a single context, because after
// the first the bits are close to random.
func (b *blockDecoder) refinementPass(plane int) {
	for y0 := 0; y0 < b.h; y0 += 4 {
		for x := 0; x < b.w; x++ {
			i := b.index(x, y0)
			for y := y0; y < y0+4 && y < b.h; y, i = y+1, i+b.stride {
				f := b.flags[i]
				if f&flagSignificant == 0 || f&flagVisited != 0 {
					continue
				}

				cx := cxRefineMore
				if f&flagRefined == 0 {
					if f&flagNeighbors == 0 {
						cx = cxRefineNone
					} else {
						cx = cxRefineNear
					}
				}
				// A refinement halves the interval the coefficient is known
				// to lie in, and moves the estimate to the middle of whichever
				// half it names.
				if b.mq.decode(cx) == 1 {
					b.data[y*b.w+x] += 1 << uint(plane)
				} else {
					b.data[y*b.w+x] -= 1 << uint(plane)
				}
				b.flags[i] |= flagRefined
			}
		}
	}
}

// cleanupPass is D.3.4: everything the other two passes left. Its own trick is
// the run-length mode — when a whole column of four is insignificant with no
// significant neighbor, which is the usual case in a high-frequency band, one
// decision says so and four coefficients cost almost nothing.
func (b *blockDecoder) cleanupPass(plane int) {
	for y0 := 0; y0 < b.h; y0 += 4 {
		for x := 0; x < b.w; x++ {
			y := y0
			for y < y0+4 && y < b.h {
				i := b.index(x, y)

				if y == y0 && y0+4 <= b.h && b.columnIsClean(i) {
					if b.mq.decode(cxRunLen) == 0 {
						// All four stay insignificant.
						b.clearVisited(i, 4)
						y = y0 + 4
						continue
					}
					// Two bits, most significant first, say which of the four
					// becomes significant; the ones above it are known zero.
					first := b.mq.decode(cxUniform)<<1 | b.mq.decode(cxUniform)
					b.clearVisited(i, first)
					y = y0 + first
					i += first * b.stride
					b.setSignificant(x, y, i, plane)
					b.decodeSign(i)
					b.flags[i] &^= flagVisited
					y++
					continue
				}

				if b.flags[i]&(flagSignificant|flagVisited) == 0 {
					if b.mq.decode(b.significanceContext(i)) == 1 {
						b.setSignificant(x, y, i, plane)
						b.decodeSign(i)
					}
				}
				b.flags[i] &^= flagVisited
				y++
			}
		}
	}
}

// columnIsClean says whether the column of four starting at flag index i can go
// into run-length mode: nothing in it significant or already coded this plane,
// and no neighbor of any of the four significant either (D.3.4).
func (b *passState) columnIsClean(i int) bool {
	const busy = flagSignificant | flagVisited | flagNeighbors
	return b.flags[i]&busy == 0 &&
		b.flags[i+b.stride]&busy == 0 &&
		b.flags[i+2*b.stride]&busy == 0 &&
		b.flags[i+3*b.stride]&busy == 0
}

// clearVisited clears the visited mark on n samples down a column.
func (b *passState) clearVisited(i, n int) {
	for k := 0; k < n; k++ {
		b.flags[i+k*b.stride] &^= flagVisited
	}
}

// applySigns gives the estimates their signs. The half a unit they are carried
// in is kept: a lossy decode multiplies them by a quantization step, and
// rounding them to whole coefficients first would throw the half away before it
// could count.
func (b *blockDecoder) applySigns() {
	for y := 0; y < b.h; y++ {
		for x := 0; x < b.w; x++ {
			if b.flags[b.index(x, y)]&flagNegative != 0 {
				b.data[y*b.w+x] = -b.data[y*b.w+x]
			}
		}
	}
}
