package hevc

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/refpic"
)

// The values of PartMode (Table 7-10).
const (
	part2Nx2N = iota
	part2NxN
	partNx2N
	partNxN
	part2NxnU
	part2NxnD
	partnLx2N
	partnRx2N
)

// puInfo is the motion of a prediction block: for each list, the motion
// vector and the reference index, -1 when the list is not used
// (PredFlagLX 0). An intra block uses neither.
type puInfo struct {
	mv  [2]refpic.MV
	ref [2]int8
}

// interScratch is the room inter prediction works in.
type interScratch struct {
	src  [(64 + 7) * (64 + 7)]uint16
	tmp  [(64 + 7) * 64]int16
	pred [2][64 * 64]int16
}

// deepScratch is interScratch's room for the intermediate samples of
// bit depths above 12, which int16 cannot hold.
type deepScratch struct {
	tmp  [(64 + 7) * 64]int32
	pred [2][64 * 64]int32
}

// interCU decodes the prediction units of an inter coding unit at (x0, y0),
// predicts them, and decodes its residual (7.3.8.5).
func (s *sliceDec) interCU(x0, y0, log2 int, skip bool) error {
	p, sps := s.p, s.p.sps
	n := 1 << log2
	s.part = part2Nx2N
	if !skip {
		s.part = s.partMode(log2)
		if s.part == partNxN && log2 == 3 {
			return fmt.Errorf("%w: an 8x8 inter coding unit split NxN", errSyntax)
		}
	}
	var pbs [4][4]int // x, y, w, h
	q, h3 := n/4, 3*n/4
	np := 2
	switch s.part {
	case part2Nx2N:
		pbs[0], np = [4]int{x0, y0, n, n}, 1
	case part2NxN:
		pbs[0], pbs[1] = [4]int{x0, y0, n, n / 2}, [4]int{x0, y0 + n/2, n, n / 2}
	case partNx2N:
		pbs[0], pbs[1] = [4]int{x0, y0, n / 2, n}, [4]int{x0 + n/2, y0, n / 2, n}
	case part2NxnU:
		pbs[0], pbs[1] = [4]int{x0, y0, n, q}, [4]int{x0, y0 + q, n, h3}
	case part2NxnD:
		pbs[0], pbs[1] = [4]int{x0, y0, n, h3}, [4]int{x0, y0 + h3, n, q}
	case partnLx2N:
		pbs[0], pbs[1] = [4]int{x0, y0, q, n}, [4]int{x0 + q, y0, h3, n}
	case partnRx2N:
		pbs[0], pbs[1] = [4]int{x0, y0, h3, n}, [4]int{x0 + h3, y0, q, n}
	default:
		np = 4
		for i := range 4 {
			pbs[i] = [4]int{x0 + i&1*n/2, y0 + i>>1*n/2, n / 2, n / 2}
		}
	}
	merge0 := false
	for i := range np {
		b := pbs[i]
		merge, err := s.predictionUnit(x0, y0, n, b[0], b[1], b[2], b[3], i, skip)
		if err != nil {
			return err
		}
		if i == 0 {
			merge0 = merge
		}
		if !s.h.DeblockingDisabled {
			// The edges of the prediction block inside the coding unit
			// (8.7.2.3).
			if b[0] != x0 {
				for y := b[1]; y < b[1]+b[3]; y += 4 {
					p.edgeV[p.at4(b[0], y)] |= edgePU
				}
			}
			if b[1] != y0 {
				for x := b[0]; x < b[0]+b[2]; x += 4 {
					p.edgeH[p.at4(x, b[1])] |= edgePU
				}
			}
		}
	}
	// rqt_root_cbf is coded unless the unit is one 2Nx2N merge block.
	rqtCoded := s.part != part2Nx2N || !merge0
	if skip || rqtCoded && s.dec(ctxRqtRootCbf) == 0 {
		// No residual: the coding block is one transform block of no
		// coefficients for the deblocking filter.
		s.markEdges(x0, y0, log2)
		return nil
	}
	return s.transformTree(x0, y0, x0, y0, log2, 0, 0, sps.MaxTransformDepthInter, false, [2]bool{}, [2]bool{})
}

// partMode decodes part_mode of an inter coding unit (9.3.3.7, Table 9-43).
func (s *sliceDec) partMode(log2 int) int {
	sps := s.p.sps
	if s.dec(ctxPartMode) == 1 {
		return part2Nx2N
	}
	if log2 == sps.Log2MinCbSize {
		if s.dec(ctxPartMode+1) == 1 {
			return part2NxN
		}
		if log2 == 3 || s.dec(ctxPartMode+2) == 1 {
			return partNx2N
		}
		return partNxN
	}
	if !sps.AMP {
		if s.dec(ctxPartMode+1) == 1 {
			return part2NxN
		}
		return partNx2N
	}
	if s.dec(ctxPartMode+1) == 1 {
		if s.dec(ctxPartMode+3) == 1 {
			return part2NxN
		}
		if s.c.Bypass() == 1 {
			return part2NxnD
		}
		return part2NxnU
	}
	if s.dec(ctxPartMode+3) == 1 {
		return partNx2N
	}
	if s.c.Bypass() == 1 {
		return partnRx2N
	}
	return partnLx2N
}

// The values of inter_pred_idc (Table 7-11).
const (
	predL0 = iota
	predL1
	predBi
)

// predictionUnit decodes prediction_unit() (7.3.8.6) of the block partIdx
// of the coding unit at (xCb, yCb) of nCbS samples, derives its motion
// (8.5.3.2) and predicts its samples (8.5.3.3). It reports merge_flag.
func (s *sliceDec) predictionUnit(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx int, skip bool) (bool, error) {
	p, sh := s.p, s.h
	var m puInfo
	merge := skip || s.dec(ctxMergeFlag) == 1
	if merge {
		idx := 0
		if sh.MaxNumMergeCand > 1 {
			if s.dec(ctxMergeIdx) == 1 {
				idx = 1
				for idx < sh.MaxNumMergeCand-1 && s.c.Bypass() == 1 {
					idx++
				}
			}
		}
		m = s.mergeMotion(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, idx)
		s.roundMerge(&m)
	} else {
		idc := predL0
		if sh.SliceType == 0 {
			// 9.3.4.2.2: the first bin's context is CtDepth.
			if w+h == 12 || s.dec(ctxInterPred+int(p.ctDepth[p.at4(xCb, yCb)])) == 0 {
				idc = s.dec(ctxInterPred + 4)
			} else {
				idc = predBi
			}
		}
		var mvd [2]refpic.MV
		var mvp [2]int
		for x := range 2 {
			m.ref[x] = -1
			if idc == 1-x {
				continue // predL1 for list 0, predL0 for list 1
			}
			ref := 0
			if n := sh.NumRefIdx[x]; n > 1 {
				ref = s.refIdx(n - 1)
			}
			m.ref[x] = int8(ref)
			if x == 0 || !sh.MvdL1Zero || idc != predBi {
				var err error
				if mvd[x], err = s.mvdCoding(); err != nil {
					return false, err
				}
			}
			mvp[x] = s.dec(ctxMvpFlag)
		}
		for x := range 2 {
			if m.ref[x] < 0 {
				continue
			}
			c := s.mvpCandidates(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, x, int(m.ref[x]))
			pred := c[mvp[x]]
			// 8-198 to 8-201: the sum wraps to 16 bits. A vector in whole
			// samples (use_integer_mv_flag, or the current picture as
			// the reference) adds the difference to the predictor's
			// whole part.
			if s.integerMV(x, int(m.ref[x])) {
				m.mv[x] = refpic.MV{X: (pred.X>>2 + mvd[x].X) << 2, Y: (pred.Y>>2 + mvd[x].Y) << 2}
			} else {
				m.mv[x] = refpic.MV{X: pred.X + mvd[x].X, Y: pred.Y + mvd[x].Y}
			}
		}
	}
	if m.ref[0] >= 0 && m.ref[1] >= 0 && w <= 8 && h <= 8 && s.restrictBi8x8(&m) {
		m.ref[1], m.mv[1] = -1, refpic.MV{}
	}
	for j := yPb; j < yPb+h; j += 4 {
		row := p.pus[(j>>2)*p.w4+xPb>>2:]
		for i := range w >> 2 {
			row[i] = m
		}
	}
	s.predictInter(xPb, yPb, w, h, &m)
	return merge, nil
}

// integerMV tells whether the vectors of list x that refer to picture
// refIdx are in whole samples: use_integer_mv_flag, or a reference that is
// the current picture (the screen content extensions).
func (s *sliceDec) integerMV(x, refIdx int) bool {
	return s.h.UseIntegerMV || s.refs.pic[x][refIdx] == s.p.frame
}

// roundMerge rounds the vectors of a merge candidate that are in whole
// samples down to them, as the reference decoder of the screen content
// extensions does (TComDataCU::roundMergeCandidates).
func (s *sliceDec) roundMerge(m *puInfo) {
	if s.p.spsSCC == nil {
		return
	}
	for x := range 2 {
		if r := m.ref[x]; r >= 0 && s.integerMV(x, int(r)) {
			m.mv[x] = refpic.MV{X: m.mv[x].X >> 2 << 2, Y: m.mv[x].Y >> 2 << 2}
		}
	}
}

// restrictBi8x8 tells whether a bi-predicted block of at most 8x8 samples
// predicts from list 0 alone: with pps_curr_pic_ref_enabled_flag and a
// loop filter, when both vectors point between samples and they are not
// the same vector of the same picture (8.5.3.2.2 of the screen content
// extensions, TComDataCU::is8x8BipredRestriction).
func (s *sliceDec) restrictBi8x8(m *puInfo) bool {
	p := s.p
	if p.ppsSCC == nil || !p.ppsSCC.CurrPicRef ||
		!p.sps.SAO && p.pps.DeblockingDisabled && !p.pps.DeblockingOverrideEnabled {
		return false
	}
	frac := func(v refpic.MV) bool { return v.X&3 != 0 || v.Y&3 != 0 }
	same := m.mv[0] == m.mv[1] && s.refs.poc[0][m.ref[0]] == s.refs.poc[1][m.ref[1]]
	return frac(m.mv[0]) && frac(m.mv[1]) && !same
}

// refIdx decodes ref_idx_lX, truncated rice with cMax (9.3.3.2): the first
// two bins with contexts 0 and 1, the rest bypass.
func (s *sliceDec) refIdx(cMax int) int {
	v := 0
	for v < cMax {
		var b int
		if v < 2 {
			b = s.dec(ctxRefIdx + v)
		} else {
			b = s.c.Bypass()
		}
		if b == 0 {
			break
		}
		v++
	}
	return v
}

// mvdCoding decodes mvd_coding() (7.3.8.9).
func (s *sliceDec) mvdCoding() (refpic.MV, error) {
	g0x := s.dec(ctxMvdGreater0) == 1
	g0y := s.dec(ctxMvdGreater0) == 1
	g1x, g1y := false, false
	if g0x {
		g1x = s.dec(ctxMvdGreater1) == 1
	}
	if g0y {
		g1y = s.dec(ctxMvdGreater1) == 1
	}
	comp := func(g0, g1 bool) (int16, error) {
		if !g0 {
			return 0, nil
		}
		v := 1
		if g1 {
			// abs_mvd_minus2: first order Exp-Golomb, bypass (9.3.3.5).
			k := 1
			for s.c.Bypass() == 1 {
				v += 1 << k
				if k++; k > 16 {
					return 0, fmt.Errorf("%w: abs_mvd_minus2 too long", errSyntax)
				}
			}
			v += 1 + s.c.Bypasses(k)
		}
		if v > 1<<15 {
			return 0, fmt.Errorf("%w: a motion vector difference of %d", errSyntax, v)
		}
		if s.c.Bypass() == 1 {
			v = -v
		}
		if v == 1<<15 {
			return 0, fmt.Errorf("%w: a motion vector difference of %d", errSyntax, v)
		}
		return int16(v), nil
	}
	x, err := comp(g0x, g1x)
	if err != nil {
		return refpic.MV{}, err
	}
	y, err := comp(g0y, g1y)
	return refpic.MV{X: x, Y: y}, err
}

// availablePB is the availability of the prediction block holding luma
// sample (xN, yN) to the prediction block partIdx at (xPb, yPb), w by h,
// of the coding unit at (xCb, yCb) of nCbS samples (6.4.2): available in
// z-scan order, or before it in the same coding unit, and not intra.
func (s *sliceDec) availablePB(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, xN, yN int) bool {
	p := s.p
	var ok bool
	if xCb <= xN && yCb <= yN && xCb+nCbS > xN && yCb+nCbS > yN {
		// The second block of an NxN coding unit does not see the third.
		ok = w<<1 != nCbS || h<<1 != nCbS || partIdx != 1 || yCb+h > yN || xCb+w <= xN
	} else {
		ok = p.available(xPb, yPb, xN, yN)
	}
	return ok && !p.intra[p.at4(xN, yN)]
}

// mergeMotion derives the motion of a prediction block in merge mode, the
// candidate mergeIdx of its list (8.5.3.2.2 to 8.5.3.2.5).
func (s *sliceDec) mergeMotion(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, mergeIdx int) puInfo {
	p, sh := s.p, s.h
	origW, origH := w, h
	partMode := s.part
	if p.pps.Log2ParallelMergeLevel > 2 && nCbS == 8 {
		// singleMCLFlag: the blocks of the coding unit share the list of
		// its 2Nx2N block.
		xPb, yPb, w, h, partIdx, partMode = xCb, yCb, nCbS, nCbS, 0, part2Nx2N
	}
	plevel := p.pps.Log2ParallelMergeLevel
	at := func(xN, yN int) (*puInfo, bool) {
		if xPb>>plevel == xN>>plevel && yPb>>plevel == yN>>plevel {
			return nil, false
		}
		if !s.availablePB(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, xN, yN) {
			return nil, false
		}
		return &p.pus[p.at4(xN, yN)], true
	}
	// same: the candidate c has the motion of the available candidate o.
	same := func(c *puInfo, o *puInfo, ok bool) bool { return ok && *c == *o }
	var list [5]puInfo
	n := 0
	a1, okA1 := at(xPb-1, yPb+h-1)
	if partIdx == 1 && (partMode == partNx2N || partMode == partnLx2N || partMode == partnRx2N) {
		okA1 = false
	}
	if okA1 {
		list[n], n = *a1, n+1
	}
	b1, okB1 := at(xPb+w-1, yPb-1)
	if partIdx == 1 && (partMode == part2NxN || partMode == part2NxnU || partMode == part2NxnD) {
		okB1 = false
	}
	flagB1 := okB1 && !same(b1, a1, okA1)
	if flagB1 {
		list[n], n = *b1, n+1
	}
	b0, okB0 := at(xPb+w, yPb-1)
	flagB0 := okB0 && !same(b0, b1, okB1)
	if flagB0 {
		list[n], n = *b0, n+1
	}
	a0, okA0 := at(xPb-1, yPb+h)
	flagA0 := okA0 && !same(a0, a1, okA1)
	if flagA0 {
		list[n], n = *a0, n+1
	}
	if n < 4 {
		b2, okB2 := at(xPb-1, yPb-1)
		if okB2 && !same(b2, a1, okA1) && !same(b2, b1, okB1) {
			list[n], n = *b2, n+1
		}
	}
	if n > mergeIdx {
		return restrictBi(list[mergeIdx], origW, origH)
	}
	// The temporal candidate (8.5.3.2.8 with refIdxLXCol 0).
	var cand [maxMergeCand]puInfo
	copy(cand[:], list[:n])
	if sh.TemporalMVP {
		col := puInfo{ref: [2]int8{-1, -1}}
		if mv, ok := s.temporalMV(xPb, yPb, w, h, 0, 0); ok {
			col.mv[0], col.ref[0] = mv, 0
		}
		if sh.SliceType == 0 {
			if mv, ok := s.temporalMV(xPb, yPb, w, h, 0, 1); ok {
				col.mv[1], col.ref[1] = mv, 0
			}
		}
		if col.ref[0] >= 0 || col.ref[1] >= 0 {
			cand[n], n = col, n+1
		}
	}
	// The combined bi-predictive candidates (8.5.3.2.3).
	if sh.SliceType == 0 && n > 1 && n < sh.MaxNumMergeCand {
		orig := n
		for comb := 0; comb < orig*(orig-1) && n < sh.MaxNumMergeCand; comb++ {
			l0, l1 := cand[combL0[comb]], cand[combL1[comb]]
			if l0.ref[0] >= 0 && l1.ref[1] >= 0 &&
				(s.refs.poc[0][l0.ref[0]] != s.refs.poc[1][l1.ref[1]] || l0.mv[0] != l1.mv[1]) {
				cand[n] = puInfo{mv: [2]refpic.MV{l0.mv[0], l1.mv[1]}, ref: [2]int8{l0.ref[0], l1.ref[1]}}
				n++
			}
		}
	}
	// The zero candidates (8.5.3.2.4).
	numRef := sh.NumRefIdx[0]
	if sh.SliceType == 0 {
		numRef = min(numRef, sh.NumRefIdx[1])
	}
	for zero := 0; n < sh.MaxNumMergeCand; zero++ {
		r := int8(0)
		if zero < numRef {
			r = int8(zero)
		}
		c := puInfo{ref: [2]int8{r, -1}}
		if sh.SliceType == 0 {
			c.ref[1] = r
		}
		cand[n], n = c, n+1
	}
	return restrictBi(cand[mergeIdx], origW, origH)
}

// maxMergeCand is the most candidates a merge list holds.
const maxMergeCand = 5

// combL0 and combL1 are l0CandIdx and l1CandIdx of Table 8-6 by combIdx.
var (
	combL0 = [12]int{0, 1, 0, 2, 1, 2, 0, 3, 1, 3, 2, 3}
	combL1 = [12]int{1, 0, 2, 0, 2, 1, 3, 0, 3, 1, 3, 2}
)

// restrictBi makes the merge candidate of an 8x4 or 4x8 prediction block
// predict from list 0 alone (8-102).
func restrictBi(m puInfo, w, h int) puInfo {
	if w+h == 12 && m.ref[0] >= 0 && m.ref[1] >= 0 {
		m.ref[1] = -1
		m.mv[1] = refpic.MV{}
	}
	return m
}

// mvpCandidates derives mvpListLX, the two luma motion vector predictor
// candidates of list x for reference index refIdx (8.5.3.2.6, 8.5.3.2.7).
func (s *sliceDec) mvpCandidates(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, x, refIdx int) [2]refpic.MV {
	p, r := s.p, s.refs
	y := 1 - x
	poc := p.frame.pic.POC
	refPOC, refLT := r.poc[x][refIdx], r.lt[x][refIdx]
	at := func(xN, yN int) (*puInfo, bool) {
		if !s.availablePB(xCb, yCb, nCbS, xPb, yPb, w, h, partIdx, xN, yN) {
			return nil, false
		}
		return &p.pus[p.at4(xN, yN)], true
	}
	// unscaled is a vector of u that refers to the very picture asked for.
	unscaled := func(u *puInfo) (refpic.MV, bool) {
		if u.ref[x] >= 0 && r.poc[x][u.ref[x]] == refPOC {
			return u.mv[x], true
		}
		if u.ref[y] >= 0 && r.poc[y][u.ref[y]] == refPOC {
			return u.mv[y], true
		}
		return refpic.MV{}, false
	}
	// scaled is a vector of u whose reference is long-term as the one asked
	// for is, scaled by the distances when both are short-term.
	scaled := func(u *puInfo) (refpic.MV, bool) {
		for _, l := range [2]int{x, y} {
			if u.ref[l] < 0 || r.lt[l][u.ref[l]] != refLT {
				continue
			}
			mv := u.mv[l]
			if !refLT {
				mv = scaleMV(mv, int(poc-refPOC), int(poc-r.poc[l][u.ref[l]]))
			}
			return mv, true
		}
		return refpic.MV{}, false
	}
	var nb [5]*puInfo // A0, A1, B0, B1, B2
	var ok [5]bool
	nb[0], ok[0] = at(xPb-1, yPb+h)
	nb[1], ok[1] = at(xPb-1, yPb+h-1)
	nb[2], ok[2] = at(xPb+w, yPb-1)
	nb[3], ok[3] = at(xPb+w-1, yPb-1)
	nb[4], ok[4] = at(xPb-1, yPb-1)
	isScaled := ok[0] || ok[1]
	var mvA, mvB refpic.MV
	flagA, flagB := false, false
	for k := 0; k < 2 && !flagA; k++ {
		if ok[k] {
			mvA, flagA = unscaled(nb[k])
		}
	}
	for k := 0; k < 2 && !flagA; k++ {
		if ok[k] {
			mvA, flagA = scaled(nb[k])
		}
	}
	for k := 2; k < 5 && !flagB; k++ {
		if ok[k] {
			mvB, flagB = unscaled(nb[k])
		}
	}
	if !isScaled && flagB {
		mvA, flagA = mvB, true
	}
	if !isScaled {
		flagB = false
		for k := 2; k < 5 && !flagB; k++ {
			if ok[k] {
				mvB, flagB = scaled(nb[k])
			}
		}
	}
	var list [2]refpic.MV
	n := 0
	if flagA {
		list[n], n = mvA, n+1
	}
	if flagB && (!flagA || mvA != mvB) {
		list[n], n = mvB, n+1
	}
	if n < 2 && s.h.TemporalMVP {
		if mv, ok := s.temporalMV(xPb, yPb, w, h, refIdx, x); ok {
			list[n] = mv
		}
	}
	return list
}

// temporalMV derives mvLXCol, the temporal luma motion vector prediction
// of list x for reference index refIdx (8.5.3.2.8): from the collocated
// block below and right of the prediction block, or else from its
// center.
func (s *sliceDec) temporalMV(xPb, yPb, w, h, refIdx, x int) (refpic.MV, bool) {
	p := s.p
	xBr, yBr := xPb+w, yPb+h
	if yPb>>p.ctbLog2 == yBr>>p.ctbLog2 && yBr < p.h && xBr < p.w {
		if mv, ok := s.colMV(xBr, yBr, refIdx, x); ok {
			return mv, true
		}
	}
	return s.colMV(xPb+w>>1, yPb+h>>1, refIdx, x)
}

// colMV derives the collocated motion vector of the block of ColPic
// covering ((x >> 4) << 4, (y >> 4) << 4) (8.5.3.2.9).
func (s *sliceDec) colMV(xc, yc, refIdx, x int) (refpic.MV, bool) {
	r := s.refs
	col := r.col
	m := &col.col[(yc>>4)*col.colW+xc>>4]
	var l int
	switch {
	case !m.pred[0] && !m.pred[1]:
		return refpic.MV{}, false
	case !m.pred[0]:
		l = 1
	case !m.pred[1]:
		l = 0
	case r.noBackward:
		l = x
	case s.h.CollocatedFromL0:
		l = 1
	default:
		l = 0
	}
	if r.lt[x][refIdx] != m.lt[l] {
		return refpic.MV{}, false
	}
	colDiff := col.pic.POC - m.poc[l]
	curDiff := s.p.frame.pic.POC - r.poc[x][refIdx]
	if r.lt[x][refIdx] || colDiff == curDiff || colDiff == 0 {
		return m.mv[l], true
	}
	return scaleMV(m.mv[l], int(curDiff), int(colDiff)), true
}

// scaleMV scales a motion vector by tb/td, the picture distances of the
// vector wanted and of the one there (8-179 to 8-183, 8-207 to 8-211).
// The factor is clipped to -4096..4095, not to -1024..1023 as H.264's
// DistScaleFactor is.
func scaleMV(mv refpic.MV, tb, td int) refpic.MV {
	tb, td = min(max(tb, -128), 127), min(max(td, -128), 127)
	if td == 0 {
		return mv
	}
	tx := (16384 + abs(td)>>1) / td
	f := min(max((tb*tx+32)>>6, -4096), 4095)
	c := func(v int16) int16 {
		d := f * int(v)
		r := (abs(d) + 127) >> 8
		if d < 0 {
			r = -r
		}
		return int16(min(max(r, -32768), 32767))
	}
	return refpic.MV{X: c(mv.X), Y: c(mv.Y)}
}
