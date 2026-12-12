package hevc

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/bitread"
	ac "github.com/amrshadid/go-dicom/internal/cabac"
	"github.com/amrshadid/go-dicom/internal/video"
)

// errSyntax is slice data that breaks the syntax or its semantics.
var errSyntax = errors.New("hevc: the slice data breaks H.265's syntax")

// sliceDec decodes the slice segments of a picture. What carries from one
// segment to the next (the contexts kept for wavefront and dependent
// segments, the QP of the last coding unit) stays in it between calls.
type sliceDec struct {
	p  *picture
	h  *video.HEVCSlice
	hi int32 // h's index in p.slices
	r  bitread.Reader
	c  ac.Decoder

	ctx [numState]uint8
	wpp [numState]uint8 // the contexts after the second CTB of a row (9.3.2.4)
	ds  [numState]uint8 // the contexts at the end of the last slice segment

	sliceQP      int
	qpBdY, qpBdC int
	minQGLog2    int // Log2MinCuQpDeltaSize

	qpPrev     int  // qPY_PREV: QpY of the last coding unit decoded
	firstQG    bool // the next quantization group is the first of a slice, tile or wavefront row
	qpPred     int  // qPY_PRED of the current quantization group
	cuQPDelta  int  // CuQpDeltaVal
	deltaCoded bool // IsCuQpDeltaCoded
	cuQP       int  // QpY of the current coding unit

	ctbX, ctbY int // the current CTB
	xCb, yCb   int // the current coding unit
	bypass     bool
	intra      bool // the current coding unit's CuPredMode is MODE_INTRA
	part       int  // and its PartMode
	initType   int
	refs       *sliceRefs // the reference picture lists of a P or B slice
	inter      interScratch
	deep       *deepScratch // made for the first block deeper than 12 bits
	filterLeft bool         // filterLeftCbEdgeFlag of the current coding unit
	filterTop  bool

	scaling *scalingFactors
	coeff   [32 * 32]int32
	tmp     [32 * 32]int32

	// The range extensions: IsCuChromaQpOffsetCoded, CuQpOffsetCb and
	// CuQpOffsetCr; whether intra_chroma_pred_mode is 4 for each chroma
	// prediction block of the coding unit, those blocks being 1 << dmLog2
	// on a side; ResScaleVal of the chroma block being decoded, and the
	// luma residual of the transform unit it predicts from.
	offsetCoded      bool
	cuOffCb, cuOffCr int
	dm               [4]bool
	dmLog2           int
	resScale         int
	resY             [32 * 32]int32

	// The screen content extensions: the palette predictor, and its
	// copies kept with wpp and ds; the room palette coding units are
	// decoded in; tu_residual_act_flag of the transform unit being
	// decoded, and its residuals, held for the inverse color transform.
	pal, wppPal, dsPal palettePredictor
	palBuf             *paletteScratch
	act                bool
	actRes             *[3][32 * 32]int32
}

// decode decodes slice segment h of p, whose RBSP is rbsp, h being p.slices
// [hi].
func (s *sliceDec) decode(p *picture, h *video.HEVCSlice, rbsp []byte, hi int) error {
	s.p, s.h, s.hi = p, h, int32(hi)
	s.refs = p.refs[hi]
	sps, pps := p.sps, p.pps
	// 9-7: initType.
	switch {
	case h.Intra():
		s.initType = 0
	case h.SliceType == 1 && !h.CabacInit || h.SliceType == 0 && h.CabacInit:
		s.initType = 1
	default:
		s.initType = 2
	}
	s.r.Reset(rbsp, h.DataBit)
	s.c.R = &s.r
	s.qpBdY, s.qpBdC = 6*(sps.BitDepthLuma-8), 6*(sps.BitDepthChroma-8)
	s.sliceQP = pps.InitQP + h.QPDelta
	s.minQGLog2 = sps.Log2CtbSize - pps.DiffCuQPDeltaDepth
	s.cuOffCb, s.cuOffCr = 0, 0
	n := p.wCtb * p.hCtb
	ts := int(p.rsToTs[h.Address])
	if !h.Dependent || p.substreamStart(ts) {
		s.qpPrev, s.firstQG = s.sliceQP, true
	}
	start := true
	for {
		rs := int(p.tsToRs[ts])
		if p.ctbSlice[rs] >= 0 {
			return fmt.Errorf("%w: CTB %d is coded twice", errSyntax, rs)
		}
		p.ctbSlice[rs] = s.hi
		if start {
			s.initContexts(ts, rs, true)
			if err := s.c.Start(); err != nil {
				return fmt.Errorf("%w: %w", errSyntax, err)
			}
			start = false
		}
		if err := s.ctu(rs, ts); err != nil {
			return err
		}
		p.decoded++
		end := s.c.Terminate()
		if pps.EntropyCodingSync && (rs%p.wCtb == 1 ||
			rs > 1 && p.tileID[ts] != p.tileID[p.rsToTs[rs-2]]) {
			s.wpp, s.wppPal = s.ctx, s.pal
		}
		if s.r.Over() {
			return fmt.Errorf("%w: the slice segment data ends inside a CTU", errSyntax)
		}
		ts++
		if end == 1 {
			break
		}
		if ts >= n {
			return fmt.Errorf("%w: the slice segment runs past the last CTB", errSyntax)
		}
		rs = int(p.tsToRs[ts])
		if p.substreamStart(ts) {
			if s.c.Terminate() != 1 {
				return fmt.Errorf("%w: end_of_subset_one_bit is 0", errSyntax)
			}
			s.r.Align()
			p.ctbSlice[rs] = s.hi // for the availability of the wavefront neighbor
			s.initContexts(ts, rs, false)
			p.ctbSlice[rs] = -1
			if err := s.c.Start(); err != nil {
				return fmt.Errorf("%w: %w", errSyntax, err)
			}
			s.qpPrev, s.firstQG = s.sliceQP, true
		}
	}
	if pps.DependentSliceSegments {
		s.ds, s.dsPal = s.ctx, s.pal
	}
	return nil
}

// substreamStart tells whether the CTB at tile scan address ts begins a
// tile, or with wavefronts a row of CTBs in a tile: where a substream
// starts (7.3.8.1) and the first quantization group of one (8.6.1).
func (p *picture) substreamStart(ts int) bool {
	if ts == 0 || p.tileID[ts] != p.tileID[ts-1] {
		return true
	}
	rs := int(p.tsToRs[ts])
	return p.pps.EntropyCodingSync && (rs%p.wCtb == 0 || p.tileID[ts] != p.tileID[p.rsToTs[rs-1]])
}

// initContexts sets the context variables and the palette predictor for
// the CTU at ts (9.3.2.1), the first of its slice segment when segment is
// set. At the start of a row of wavefront parallel processing whose CTU
// above and right is not available, the reference decoder of the screen
// content extensions (TDecSlice::decompressSlice) keeps the palette
// predictor of the CTU before, or for the first CTU of a slice segment
// takes it as that CTU would without wavefronts.
func (s *sliceDec) initContexts(ts, rs int, segment bool) {
	p := s.p
	switch {
	case ts == 0 || p.tileID[ts] != p.tileID[ts-1]:
		s.resetContexts()
		s.resetPalette()
	case p.pps.EntropyCodingSync && (rs%p.wCtb == 0 || p.tileID[ts] != p.tileID[p.rsToTs[rs-1]]):
		x, y := rs%p.wCtb<<p.ctbLog2, rs/p.wCtb<<p.ctbLog2
		if p.available(x, y, x+p.ctbSize, y-p.ctbSize) {
			s.ctx, s.pal = s.wpp, s.wppPal
			return
		}
		s.resetContexts()
		switch {
		case !segment:
		case s.h.Dependent && p.tileWidth(rs) > 1:
			s.pal = s.dsPal
		default:
			s.resetPalette()
		}
	case segment && s.h.Dependent:
		s.ctx, s.pal = s.ds, s.dsPal
	default:
		s.resetContexts()
		s.resetPalette()
	}
}

// tileWidth is the width in CTBs of the tile of the CTB at raster address
// rs.
func (p *picture) tileWidth(rs int) int {
	x := rs % p.wCtb
	for i := 1; i < len(p.colBd); i++ {
		if x < p.colBd[i] {
			return p.colBd[i] - p.colBd[i-1]
		}
	}
	return p.wCtb
}

// resetContexts initializes every context variable for the slice QP
// (9.3.2.2).
func (s *sliceDec) resetContexts() {
	for i, v := range &initValues[s.initType] {
		s.ctx[i] = ac.State(int(v>>4)*5-45, int(v&15)<<3-16, s.sliceQP)
	}
	clear(s.ctx[ctxStatCoeff:])
}

// dec decodes a bin with context ctx.
func (s *sliceDec) dec(ctx int) int { return s.c.Decision(&s.ctx[ctx]) }

// ctu decodes coding_tree_unit() (7.3.8.2) of the CTB at raster address rs.
func (s *sliceDec) ctu(rs, ts int) error {
	p := s.p
	rx, ry := rs%p.wCtb, rs/p.wCtb
	s.ctbX, s.ctbY = rx<<p.ctbLog2, ry<<p.ctbLog2
	if s.h.SAOLuma || s.h.SAOChroma {
		s.sao(rs, ts, rx, ry)
	}
	return s.quadtree(s.ctbX, s.ctbY, p.ctbLog2, 0)
}

// sao decodes sao() (7.3.8.3) and the offsets it gives (7.4.9.3).
func (s *sliceDec) sao(rs, ts, rx, ry int) {
	p := s.p
	addr := int(p.addrRs[s.hi])
	if rx > 0 && rs > addr && p.tileID[ts] == p.tileID[p.rsToTs[rs-1]] && s.dec(ctxSAOMerge) == 1 {
		p.sao[rs] = p.sao[rs-1]
		return
	}
	if ry > 0 && rs-p.wCtb >= addr && p.tileID[ts] == p.tileID[p.rsToTs[rs-p.wCtb]] && s.dec(ctxSAOMerge) == 1 {
		p.sao[rs] = p.sao[rs-p.wCtb]
		return
	}
	var sp [3]saoParams
	comps := 1
	if p.chroma {
		comps = 3
	}
	for c := range comps {
		if c == 0 && !s.h.SAOLuma || c > 0 && !s.h.SAOChroma {
			continue
		}
		q := &sp[c]
		if c == 2 {
			q.typ, q.class = sp[1].typ, sp[1].class
		} else if s.dec(ctxSAOType) == 1 {
			q.typ = 1 + uint8(s.c.Bypass()) // "10" band offset, "11" edge offset
		}
		if q.typ == 0 {
			continue
		}
		bd := p.bdY
		if c > 0 {
			bd = p.bdC
		}
		cMax := 1<<(min(bd, 10)-5) - 1
		var abs [4]int
		for i := range abs {
			for abs[i] < cMax && s.c.Bypass() == 1 {
				abs[i]++
			}
		}
		// SaoOffsetVal (7-72): the offsets scaled by log2_sao_offset_scale.
		shift := p.pps.Log2SAOOffsetScaleLuma
		if c > 0 {
			shift = p.pps.Log2SAOOffsetScaleChroma
		}
		if q.typ == 1 {
			for i := range abs {
				if abs[i] != 0 && s.c.Bypass() == 1 {
					abs[i] = -abs[i]
				}
			}
			q.band = uint8(s.c.Bypasses(5))
			for i := range abs {
				q.offset[i+1] = int16(abs[i] << shift)
			}
		} else {
			if c < 2 {
				q.class = uint8(s.c.Bypasses(2))
			}
			q.offset[1], q.offset[2] = int16(abs[0]<<shift), int16(abs[1]<<shift)
			q.offset[3], q.offset[4] = -int16(abs[2]<<shift), -int16(abs[3]<<shift)
		}
	}
	p.sao[rs] = sp
}

// quadtree decodes coding_quadtree() (7.3.8.4).
func (s *sliceDec) quadtree(x0, y0, log2, depth int) error {
	p, sps := s.p, s.p.sps
	size := 1 << log2
	var split bool
	if x0+size <= p.w && y0+size <= p.h && log2 > sps.Log2MinCbSize {
		ctx := 0
		if p.available(x0, y0, x0-1, y0) && int(p.ctDepth[p.at4(x0-1, y0)]) > depth {
			ctx++
		}
		if p.available(x0, y0, x0, y0-1) && int(p.ctDepth[p.at4(x0, y0-1)]) > depth {
			ctx++
		}
		split = s.dec(ctxSplitCU+ctx) == 1
	} else {
		split = log2 > sps.Log2MinCbSize
	}
	if log2 >= s.minQGLog2 {
		s.deltaCoded, s.cuQPDelta = false, 0
		s.startQG(x0, y0)
	}
	if s.h.CuChromaQPOffset && log2 >= sps.Log2CtbSize-s.p.pps.DiffCuChromaQPOffsetDepth {
		s.offsetCoded = false
	}
	if !split {
		return s.cu(x0, y0, log2, depth)
	}
	half := size >> 1
	for i := range 4 {
		x, y := x0+(i&1)*half, y0+(i>>1)*half
		if x < p.w && y < p.h {
			if err := s.quadtree(x, y, log2-1, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// startQG derives qPY_PRED for the quantization group at (x, y) (8.6.1).
func (s *sliceDec) startQG(x, y int) {
	p := s.p
	prev := s.qpPrev
	if s.firstQG {
		prev = s.sliceQP
	}
	a, b := prev, prev
	if x-1 >= s.ctbX {
		a = int(p.qp[p.at4(x-1, y)])
	}
	if y-1 >= s.ctbY {
		b = int(p.qp[p.at4(x, y-1)])
	}
	s.qpPred = (a + b + 1) >> 1
}

// setQP derives QpY of the coding unit from qPY_PRED and CuQpDeltaVal
// (8-283).
func (s *sliceDec) setQP() {
	s.cuQP = (s.qpPred+s.cuQPDelta+52+2*s.qpBdY)%(52+s.qpBdY) - s.qpBdY
}

// cu decodes coding_unit() (7.3.8.5) and reconstructs it.
func (s *sliceDec) cu(x0, y0, log2, depth int) error {
	p, sps, pps := s.p, s.p.sps, s.p.pps
	size := 1 << log2
	s.xCb, s.yCb = x0, y0
	s.bypass = pps.TransquantBypass && s.dec(ctxTransquantBypas) == 1
	skip := false
	if !s.h.Intra() {
		ctx := 0
		if p.available(x0, y0, x0-1, y0) && p.skip[p.at4(x0-1, y0)] {
			ctx++
		}
		if p.available(x0, y0, x0, y0-1) && p.skip[p.at4(x0, y0-1)] {
			ctx++
		}
		skip = s.dec(ctxSkip+ctx) == 1
	}
	s.intra = !skip && (s.h.Intra() || s.dec(ctxPredMode) == 1)
	s.setQP()
	s.edgeFlags(x0, y0)
	fill4(p, p.ctDepth, x0, y0, size, uint8(depth))
	fill4(p, p.skip, x0, y0, size, skip)
	fill4(p, p.intra, x0, y0, size, s.intra)
	pcm := false
	if !s.intra {
		fill4(p, p.intraMode, x0, y0, size, 1) // INTRA_DC to the intra blocks after it (8.4.2)
		if err := s.interCU(x0, y0, log2, skip); err != nil {
			return err
		}
	} else if scc := p.spsSCC; scc != nil && scc.PaletteMode && log2 <= sps.Log2MaxTbSize &&
		s.dec(ctxPaletteMode) == 1 {
		s.part = part2Nx2N
		fill4(p, p.pus, x0, y0, size, puInfo{ref: [2]int8{-1, -1}})
		fill4(p, p.intraMode, x0, y0, size, 1) // INTRA_DC to the blocks after it (8.4.2)
		fill4(p, p.palette, x0, y0, size, true)
		if err := s.paletteCU(x0, y0, log2); err != nil {
			return err
		}
		s.markEdges(x0, y0, log2)
	} else {
		s.part = part2Nx2N
		nxn := log2 == sps.Log2MinCbSize && s.dec(ctxPartMode) == 0
		if nxn {
			if log2 <= sps.Log2MinTbSize {
				return fmt.Errorf("%w: an NxN coding unit of %d samples", errSyntax, size)
			}
			s.part = partNxN
		}
		fill4(p, p.pus, x0, y0, size, puInfo{ref: [2]int8{-1, -1}})
		pcm = !nxn && sps.PCM && log2 >= sps.Log2MinPCMCbSize && log2 <= sps.Log2MaxPCMCbSize &&
			s.c.Terminate() == 1
		if pcm {
			if err := s.pcmSample(x0, y0, log2); err != nil {
				return err
			}
			fill4(p, p.intraMode, x0, y0, size, 1)
			s.pcmEdges(x0, y0, log2)
		} else {
			if err := s.intraModes(x0, y0, log2, nxn); err != nil {
				return err
			}
			maxDepth := sps.MaxTransformDepthIntra
			if nxn {
				maxDepth++
			}
			if err := s.transformTree(x0, y0, x0, y0, log2, 0, 0, maxDepth, nxn, [2]bool{}, [2]bool{}); err != nil {
				return err
			}
		}
	}
	fill4(p, p.qp, x0, y0, size, int8(s.cuQP))
	if s.bypass || pcm && sps.PCMLoopFilterOff {
		fill4(p, p.noFilter, x0, y0, size, true)
	}
	s.qpPrev, s.firstQG = s.cuQP, false
	return nil
}

// edgeFlags derives filterLeftCbEdgeFlag and filterTopCbEdgeFlag of the
// coding unit at (x0, y0) (8.7.2.1).
func (s *sliceDec) edgeFlags(x0, y0 int) {
	p := s.p
	s.filterLeft, s.filterTop = false, false
	if s.h.DeblockingDisabled {
		return
	}
	cur := p.ctbOf(x0, y0)
	across := func(n int) bool {
		if p.tileID[p.rsToTs[n]] != p.tileID[p.rsToTs[cur]] && !p.pps.LoopFilterAcrossTiles {
			return false
		}
		sn := p.ctbSlice[n]
		if sn < 0 || p.addrRs[sn] != p.addrRs[s.hi] {
			return s.h.LoopFilterAcrossSlices && sn >= 0
		}
		return true
	}
	if x0 > 0 {
		s.filterLeft = across(p.ctbOf(x0-1, y0))
	}
	if y0 > 0 {
		s.filterTop = across(p.ctbOf(x0, y0-1))
	}
}

// markEdges marks the left and top edges of a transform block for the
// deblocking filter (8.7.2.2).
func (s *sliceDec) markEdges(x0, y0, log2 int) {
	p := s.p
	if s.h.DeblockingDisabled {
		return
	}
	size := 1 << log2
	if x0 != s.xCb || s.filterLeft {
		for y := y0; y < y0+size; y += 4 {
			p.edgeV[p.at4(x0, y)] |= edgeTransform
		}
	}
	if y0 != s.yCb || s.filterTop {
		for x := x0; x < x0+size; x += 4 {
			p.edgeH[p.at4(x, y0)] |= edgeTransform
		}
	}
}

// pcmEdges marks the transform edges of a PCM coding unit, whose transform
// tree splits only where the largest transform block is smaller than it
// (7.4.9.8).
func (s *sliceDec) pcmEdges(x0, y0, log2 int) {
	if log2 <= s.p.sps.Log2MaxTbSize {
		s.markEdges(x0, y0, log2)
		return
	}
	half := 1 << (log2 - 1)
	for i := range 4 {
		s.pcmEdges(x0+(i&1)*half, y0+(i>>1)*half, log2-1)
	}
}

// pcmSample reads pcm_sample() (7.3.8.7) after the alignment, then
// restarts the arithmetic decoder (9.3.2.6).
func (s *sliceDec) pcmSample(x0, y0, log2 int) error {
	p, sps := s.p, s.p.sps
	s.r.Align()
	size := 1 << log2
	f := p.frame
	bits, shift := sps.PCMBitDepthLuma, p.bdY-sps.PCMBitDepthLuma
	if bits > p.bdY || sps.PCMBitDepthChroma > p.bdC {
		return fmt.Errorf("%w: PCM samples deeper than the picture's", errSyntax)
	}
	for y := range size {
		row := f.y[(y0+y)*f.yStride+x0:]
		for x := range size {
			row[x] = uint16(s.r.U(bits)) << shift
		}
	}
	if p.chroma {
		bits, shift = sps.PCMBitDepthChroma, p.bdC-sps.PCMBitDepthChroma
		for _, plane := range [][]uint16{f.cb, f.cr} {
			for y := range size >> p.sh {
				row := plane[(y0>>p.sh+y)*f.cStride+x0>>p.sw:]
				for x := range size >> p.sw {
					row[x] = uint16(s.r.U(bits)) << shift
				}
			}
		}
	}
	if s.r.Over() {
		return fmt.Errorf("%w: the slice data ends inside PCM samples", errSyntax)
	}
	if err := s.c.Start(); err != nil {
		return fmt.Errorf("%w: %w", errSyntax, err)
	}
	return nil
}

// intraModes decodes the intra prediction modes of a coding unit and
// derives IntraPredModeY (8.4.2) and IntraPredModeC (8.4.3).
func (s *sliceDec) intraModes(x0, y0, log2 int, nxn bool) error {
	p := s.p
	parts, pb := 1, 1<<log2
	if nxn {
		parts, pb = 4, pb>>1
	}
	var prev [4]bool
	for i := range parts {
		prev[i] = s.dec(ctxPrevIntraLuma) == 1
	}
	var modes [4]int
	for i := range parts {
		x, y := x0+(i&1)*pb, y0+(i>>1)*pb
		var cand [3]int
		a, b := 1, 1 // INTRA_DC
		if p.available(x, y, x-1, y) {
			a = int(p.intraMode[p.at4(x-1, y)])
		}
		if y-1 >= s.ctbY && p.available(x, y, x, y-1) {
			b = int(p.intraMode[p.at4(x, y-1)])
		}
		switch {
		case a == b && a < 2:
			cand = [3]int{0, 1, 26}
		case a == b:
			cand = [3]int{a, 2 + (a+29)%32, 2 + (a-2+1)%32}
		default:
			cand[0], cand[1] = a, b
			switch {
			case a != 0 && b != 0:
				cand[2] = 0
			case a != 1 && b != 1:
				cand[2] = 1
			default:
				cand[2] = 26
			}
		}
		var mode int
		if prev[i] {
			idx := 0
			if s.c.Bypass() == 1 {
				idx = 1 + s.c.Bypass()
			}
			mode = cand[idx]
		} else {
			mode = s.c.Bypasses(5)
			if cand[0] > cand[1] {
				cand[0], cand[1] = cand[1], cand[0]
			}
			if cand[0] > cand[2] {
				cand[0], cand[2] = cand[2], cand[0]
			}
			if cand[1] > cand[2] {
				cand[1], cand[2] = cand[2], cand[1]
			}
			for _, c := range cand {
				if mode >= c {
					mode++
				}
			}
		}
		modes[i] = mode
		fill4(p, p.intraMode, x, y, pb, uint8(mode))
	}
	if !p.chroma {
		return nil
	}
	// A 4:4:4 NxN coding unit has a chroma mode for each of its blocks.
	cparts, cpb := 1, 1<<log2
	if nxn && p.cat == 3 {
		cparts, cpb = 4, pb
	}
	var icpm [4]int
	s.dmLog2 = log2
	if cparts == 4 {
		s.dmLog2--
	}
	for i := range cparts {
		icpm[i] = 4
		if s.dec(ctxIntraChroma) == 1 {
			icpm[i] = s.c.Bypasses(2)
		}
		s.dm[i] = icpm[i] == 4
	}
	for i := range cparts {
		// Table 8-2, then for 4:2:2 Table 8-3.
		mode := modes[i]
		if icpm[i] < 4 {
			if m := [4]int{0, 26, 10, 1}[icpm[i]]; m == mode {
				mode = 34
			} else {
				mode = m
			}
		}
		if p.cat == 2 {
			mode = int(modes422[mode])
		}
		fill4(p, p.modeC, x0+(i&1)*cpb, y0+(i>>1)*cpb, cpb, uint8(mode))
	}
	return nil
}

// transformTree decodes transform_tree() (7.3.8.8).
func (s *sliceDec) transformTree(x0, y0, xBase, yBase, log2, depth, blk, maxDepth int, intraSplit bool,
	parentCb, parentCr [2]bool) error {
	p, sps := s.p, s.p.sps
	var split bool
	// interSplitFlag (7-34).
	interSplit := sps.MaxTransformDepthInter == 0 && !s.intra && s.part != part2Nx2N && depth == 0
	if log2 <= sps.Log2MaxTbSize && log2 > sps.Log2MinTbSize && depth < maxDepth && (!intraSplit || depth != 0) &&
		!interSplit {
		split = s.dec(ctxSplitTransform+5-log2) == 1
	} else {
		split = log2 > sps.Log2MaxTbSize || intraSplit && depth == 0 || interSplit
	}
	// cbf_cb and cbf_cr, two of each for the two chroma blocks of a 4:2:2
	// transform block.
	var cbfCb, cbfCr [2]bool
	if log2 > 2 && p.chroma || p.cat == 3 {
		two := p.cat == 2 && (!split || log2 == 3)
		for _, c := range [2]struct {
			cbf    *[2]bool
			parent bool
		}{{&cbfCb, parentCb[0]}, {&cbfCr, parentCr[0]}} {
			if depth == 0 || c.parent {
				c.cbf[0] = s.dec(ctxCbfChroma+depth) == 1
				if two {
					c.cbf[1] = s.dec(ctxCbfChroma+depth) == 1
				}
			}
		}
	}
	if split {
		if log2 <= 2 {
			return fmt.Errorf("%w: a transform block split below 4x4", errSyntax)
		}
		half := 1 << (log2 - 1)
		for i := range 4 {
			if err := s.transformTree(x0+(i&1)*half, y0+(i>>1)*half, x0, y0, log2-1, depth+1, i, maxDepth,
				intraSplit, cbfCb, cbfCr); err != nil {
				return err
			}
		}
		return nil
	}
	ctx := ctxCbfLuma
	if depth == 0 {
		ctx++
	}
	cbfLuma := true
	if s.intra || depth != 0 || cbfCb[0] || cbfCr[0] || cbfCb[1] || cbfCr[1] {
		cbfLuma = s.dec(ctx) == 1
	}
	return s.transformUnit(x0, y0, xBase, yBase, log2, blk, cbfLuma, cbfCb, cbfCr, parentCb, parentCr)
}

// transformUnit decodes transform_unit() (7.3.8.10) and reconstructs its
// blocks: intra prediction, then the residual, component after component
// (8.4.4.1).
func (s *sliceDec) transformUnit(x0, y0, xBase, yBase, log2, blk int, cbfLuma bool, cbfCb, cbfCr,
	parentCb, parentCr [2]bool) error {
	p := s.p
	cCb, cCr := cbfCb, cbfCr
	if log2 == 2 && p.cat != 3 {
		cCb, cCr = parentCb, parentCr
	}
	cbfChroma := p.chroma && (cCb[0] || cCr[0] || cCb[1] || cCr[1])
	s.markEdges(x0, y0, log2)
	s.act = false
	if cbfLuma || cbfChroma {
		if scc := p.ppsSCC; scc != nil && scc.ACT && (!s.intra || s.part == part2Nx2N && s.dm[0] ||
			s.part == partNxN && s.dm == [4]bool{true, true, true, true}) {
			s.act = s.dec(ctxResidualACT) == 1
		}
		if err := s.qpDeltaCoding(); err != nil {
			return err
		}
	}
	if cbfChroma && !s.bypass {
		s.chromaQPOffsetCoding()
	}
	if s.act {
		// The residuals of the three components, held for the inverse
		// color transform (8.6.8 of the screen content extensions).
		if s.actRes == nil {
			s.actRes = new([3][32 * 32]int32)
		}
		for c := range s.actRes {
			clear(s.actRes[c][:1<<(2*log2)])
		}
	}
	lumaMode := int(p.intraMode[p.at4(x0, y0)])
	if s.intra {
		s.predict(x0, y0, log2, 0, lumaMode)
	}
	if cbfLuma {
		fill4(p, p.cbfY, x0, y0, 1<<log2, true)
		if err := s.residual(x0, y0, log2, 0, lumaMode); err != nil {
			return err
		}
	}
	if !p.chroma {
		return nil
	}
	switch {
	case p.cat == 3:
		if err := s.chromaBlocks(x0, y0, log2, cbfCb, cbfCr, cbfLuma); err != nil {
			return err
		}
		if s.act {
			s.inverseACT(x0, y0, log2)
		}
		return nil
	case log2 > 2:
		return s.chromaBlocks(x0, y0, log2-1, cbfCb, cbfCr, false)
	case blk == 3:
		// The chroma of four 4x4 luma blocks, with the last of them.
		return s.chromaBlocks(xBase, yBase, 2, parentCb, parentCr, false)
	}
	return nil
}

// qpDeltaCoding decodes cu_qp_delta_abs and cu_qp_delta_sign_flag
// (7.3.8.14) when the quantization group has none yet, and derives QpY.
func (s *sliceDec) qpDeltaCoding() error {
	if !s.p.pps.CuQPDeltaEnabled || s.deltaCoded {
		return nil
	}
	v := 0
	for v < 5 && s.dec(ctxCuQPDelta+min(v, 1)) == 1 {
		v++
	}
	if v == 5 {
		k := 0
		for s.c.Bypass() == 1 {
			if k++; k > 31 {
				return fmt.Errorf("%w: cu_qp_delta_abs too long", errSyntax)
			}
		}
		v += (1<<k - 1) + s.c.Bypasses(k)
	}
	if v != 0 && s.c.Bypass() == 1 {
		v = -v
	}
	if v < -(26+s.qpBdY/2) || v > 25+s.qpBdY/2 {
		return fmt.Errorf("%w: CuQpDeltaVal %d", errSyntax, v)
	}
	s.deltaCoded, s.cuQPDelta = true, v
	s.setQP()
	return nil
}

// chromaQPOffsetCoding decodes cu_chroma_qp_offset_flag and
// cu_chroma_qp_offset_idx (7.3.8.14, 7.4.9.14) when the chroma
// quantization group has none yet.
func (s *sliceDec) chromaQPOffsetCoding() {
	pps := s.p.pps
	if !s.h.CuChromaQPOffset || s.offsetCoded {
		return
	}
	s.cuOffCb, s.cuOffCr = 0, 0
	if s.dec(ctxChromaQPOffset) == 1 {
		idx := 0
		for idx < len(pps.CbQPOffsetList)-1 && s.dec(ctxChromaQPIdx) == 1 {
			idx++
		}
		s.cuOffCb, s.cuOffCr = pps.CbQPOffsetList[idx], pps.CrQPOffsetList[idx]
	}
	s.offsetCoded = true
}

// chromaBlocks predicts and reconstructs the chroma blocks of the
// transform block at luma sample (x0, y0): in each component one block of
// 1 << log2 samples, or for 4:2:2 two, one above the other, each with its
// coded block flag. In 4:4:4, cbfLuma tells whether cross_comp_pred()
// may come before each component's residual.
func (s *sliceDec) chromaBlocks(x0, y0, log2 int, cbfCb, cbfCr [2]bool, cbfLuma bool) error {
	p := s.p
	mode := int(p.modeC[p.at4(x0, y0)])
	ccp := cbfLuma && p.pps.CrossComponentPrediction && (!s.intra || s.dm[s.dmIndex(x0, y0)])
	xc, yc := x0>>p.sw, y0>>p.sh
	blocks := 1
	if p.cat == 2 {
		blocks = 2
	}
	for c, cbf := range [2][2]bool{cbfCb, cbfCr} {
		s.resScale = 0
		if ccp {
			// cross_comp_pred() (7.3.8.12): ResScaleVal (7-60).
			v := 0
			for v < 4 && s.dec(ctxLog2ResScale+4*c+v) == 1 {
				v++
			}
			if v > 0 {
				s.resScale = 1 << (v - 1) * (1 - 2*s.dec(ctxResScaleSign+c))
			}
		}
		for k := range blocks {
			y := yc + k<<log2
			if s.intra {
				s.predict(xc, y, log2, c+1, mode)
			}
			switch {
			case cbf[k]:
				if err := s.residual(xc, y, log2, c+1, mode); err != nil {
					return err
				}
			case s.resScale != 0:
				// No residual of its own: the part of the luma one alone.
				n := 1 << log2
				co := s.coeff[:n*n]
				clear(co)
				s.crossComponent(co)
				s.addResidual(xc, y, n, c+1, co)
			}
		}
	}
	return nil
}

// dmIndex is the index in s.dm of the chroma prediction block of the
// current coding unit that holds luma sample (x, y).
func (s *sliceDec) dmIndex(x, y int) int {
	i := 0
	if x-s.xCb >= 1<<s.dmLog2 {
		i++
	}
	if y-s.yCb >= 1<<s.dmLog2 {
		i += 2
	}
	return i
}
