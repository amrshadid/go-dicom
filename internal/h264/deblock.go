package h264

// The deblocking filter of H.264 8.7. An edge of an intra macroblock has
// bS 3 or 4 (8.7.2.1) by the macroblocks and the edge alone; between inter
// blocks bS depends on their coefficients and motion, for each four
// samples of the edge.

func abs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func clip3(lo, hi, v int32) int32 {
	return min(max(v, lo), hi)
}

// filterLine filters the samples across one edge (8.7.2.3, 8.7.2.4): q0
// is at plane[q], p0 at plane[q-d].
func filterLine(plane []uint8, q, d int, bS int, alpha, beta, tc0 int32, chroma bool) {
	p0, q0 := int32(plane[q-d]), int32(plane[q])
	p1, q1 := int32(plane[q-2*d]), int32(plane[q+d])
	if abs(p0-q0) >= alpha || abs(p1-p0) >= beta || abs(q1-q0) >= beta {
		return
	}
	if chroma {
		if bS < 4 {
			tc := tc0 + 1
			delta := clip3(-tc, tc, ((q0-p0)<<2+(p1-q1)+4)>>3)
			plane[q-d], plane[q] = clip1(p0+delta), clip1(q0-delta)
			return
		}
		plane[q-d] = uint8((2*p1 + p0 + q1 + 2) >> 2)
		plane[q] = uint8((2*q1 + q0 + p1 + 2) >> 2)
		return
	}
	p2, q2 := int32(plane[q-3*d]), int32(plane[q+2*d])
	ap, aq := abs(p2-p0), abs(q2-q0)
	if bS < 4 {
		tc := tc0
		if ap < beta {
			tc++
		}
		if aq < beta {
			tc++
		}
		delta := clip3(-tc, tc, ((q0-p0)<<2+(p1-q1)+4)>>3)
		plane[q-d], plane[q] = clip1(p0+delta), clip1(q0-delta)
		if ap < beta {
			plane[q-2*d] = uint8(p1 + clip3(-tc0, tc0, (p2+(p0+q0+1)>>1-p1<<1)>>1))
		}
		if aq < beta {
			plane[q+d] = uint8(q1 + clip3(-tc0, tc0, (q2+(p0+q0+1)>>1-q1<<1)>>1))
		}
		return
	}
	strong := abs(p0-q0) < alpha>>2+2
	if ap < beta && strong {
		p3 := int32(plane[q-4*d])
		plane[q-d] = uint8((p2 + 2*p1 + 2*p0 + 2*q0 + q1 + 4) >> 3)
		plane[q-2*d] = uint8((p2 + p1 + p0 + q0 + 2) >> 2)
		plane[q-3*d] = uint8((2*p3 + 3*p2 + p1 + p0 + q0 + 4) >> 3)
	} else {
		plane[q-d] = uint8((2*p1 + p0 + q1 + 2) >> 2)
	}
	if aq < beta && strong {
		q3 := int32(plane[q+3*d])
		plane[q] = uint8((p1 + 2*p0 + 2*q0 + 2*q1 + q2 + 4) >> 3)
		plane[q+d] = uint8((p0 + q0 + q1 + q2 + 2) >> 2)
		plane[q+2*d] = uint8((2*q3 + 3*q2 + q1 + q0 + p0 + 4) >> 3)
	} else {
		plane[q] = uint8((2*q1 + q0 + p1 + 2) >> 2)
	}
}

// mbQP returns the QPY of macroblock n as the filter sees it, 0 for I_PCM,
// and its QPC for Cb and Cr.
func (p *picture) mbQP(n int, sp *sliceParams) (y, cb, cr int) {
	m := &p.mbs[n]
	if m.kind != mbPCM {
		y = int(m.qp)
	}
	return y, chromaQP(y, sp.cbOffset), chromaQP(y, sp.crOffset)
}

// filterEdge filters n lines of an edge of a plane: q0 of line k is at
// plane[q + k*along], p0 at q - across.
func filterEdge(plane []uint8, q, across, along, n, bS, qp int, sp *sliceParams, chroma bool) {
	ia := min(max(qp+sp.alphaOffset, 0), 51)
	ib := min(max(qp+sp.betaOffset, 0), 51)
	alpha, beta := int32(alphaTable[ia]), int32(betaTable[ib])
	var tc0 int32
	if bS < 4 {
		tc0 = int32(tc0Table[ia][bS-1])
	}
	for k := 0; k < n; k++ {
		filterLine(plane, q+k*along, across, bS, alpha, beta, tc0, chroma)
	}
}

// deblock filters the picture's macroblocks in order (8.7).
func (p *picture) deblock() {
	for addr := range p.mbs {
		m := &p.mbs[addr]
		sp := &p.slices[m.slice-1]
		if sp.disable == 1 {
			continue
		}
		p.deblockLeft(addr, sp)
		p.deblockInside(addr, m, sp, false)
		p.deblockTop(addr, m, sp)
		p.deblockInside(addr, m, sp, true)
	}
}

// filters reports whether an edge with macroblock n is filtered for the
// current one, cur.
func (p *picture) filters(cur, n int, sp *sliceParams) bool {
	return sp.disable != 2 || p.mbs[n].slice == p.mbs[cur].slice
}

// deblockLeft filters the left macroblock edge, line by line: in an MBAFF
// frame the lines may cross into either macroblock of the pair on the left.
func (p *picture) deblockLeft(addr int, sp *sliceParams) {
	col := addr % p.w
	if p.mbaff {
		col = addr / 2 % p.w
	}
	if col == 0 {
		return
	}
	qy, qcb, qcr := p.mbQP(addr, sp)
	off, pitch := p.lumaPos(addr)
	var bS [16]int
	for k := 0; k < 16; k++ {
		n, xW, yW, _ := p.locate(addr, -1, k, 16)
		bS[k] = 4
		if !p.mbs[n].isIntra() && !p.mbs[addr].isIntra() {
			bS[k] = p.interStrength(n, b4Of(xW, yW), addr, b4Of(0, k))
		}
		if bS[k] == 0 || !p.filters(addr, n, sp) {
			continue
		}
		py, _, _ := p.mbQP(n, sp)
		filterEdge(p.y, off+k*pitch, 1, pitch, 1, bS[k], (py+qy+1)>>1, sp, false)
	}
	if !p.chroma {
		return
	}
	off, pitch = p.chromaPos(addr)
	for k := 0; k < 8; k++ {
		n, _, _, _ := p.locate(addr, -1, k, 8)
		if bS[2*k] == 0 || !p.filters(addr, n, sp) {
			continue
		}
		_, pcb, pcr := p.mbQP(n, sp)
		filterEdge(p.cb, off+k*pitch, 1, pitch, 1, bS[2*k], (pcb+qcb+1)>>1, sp, true)
		filterEdge(p.cr, off+k*pitch, 1, pitch, 1, bS[2*k], (pcr+qcr+1)>>1, sp, true)
	}
}

// deblockInside filters the edges inside a macroblock, vertical or
// horizontal: all with bS 3 in an intra macroblock.
func (p *picture) deblockInside(addr int, m *mbInfo, sp *sliceParams, horizontal bool) {
	qy, qcb, qcr := p.mbQP(addr, sp)
	off, pitch := p.lumaPos(addr)
	across, along := 1, pitch
	if horizontal {
		across, along = pitch, 1
	}
	// bS of each four samples of the edges 4, 8 and 12.
	var bS [3][4]int
	for e := 4; e < 16; e += 4 {
		for k := 0; k < 4; k++ {
			bS[e/4-1][k] = 3
			if !m.isIntra() {
				bp, bq := b4Of(e-1, 4*k), b4Of(e, 4*k)
				if horizontal {
					bp, bq = b4Of(4*k, e-1), b4Of(4*k, e)
				}
				bS[e/4-1][k] = p.interStrength(addr, bp, addr, bq)
			}
		}
		if m.t8x8 && e != 8 {
			continue
		}
		for k := 0; k < 4; k++ {
			if bS[e/4-1][k] > 0 {
				filterEdge(p.y, off+e*across+4*k*along, across, along, 4, bS[e/4-1][k], qy, sp, false)
			}
		}
	}
	if !p.chroma {
		return
	}
	off, pitch = p.chromaPos(addr)
	across, along = 1, pitch
	if horizontal {
		across, along = pitch, 1
	}
	for k := 0; k < 4; k++ {
		if b := bS[1][k]; b > 0 {
			filterEdge(p.cb, off+4*across+2*k*along, across, along, 2, b, qcb, sp, true)
			filterEdge(p.cr, off+4*across+2*k*along, across, along, 2, b, qcr, sp, true)
		}
	}
}

// interStrength is bS of the edge between 4x4 block bp of macroblock np
// and 4x4 block bq of macroblock nq, both inter coded, in a frame
// (8.7.2.1): 2 when either block has coefficients, 1 when they predict
// from different pictures or by vectors 4 quarter samples apart or more,
// 0 otherwise.
func (p *picture) interStrength(np, bp, nq, bq int) int {
	mp, mq := &p.mbs[np], &p.mbs[nq]
	if coefficients(mp, bp) || coefficients(mq, bq) {
		return 2
	}
	if p.motionDiffers(mp, bp, mq, bq) {
		return 1
	}
	return 0
}

// coefficients reports whether the luma transform block holding 4x4 block
// b4 of m has nonzero coefficients: the 8x8 block when m uses the 8x8
// transform.
func coefficients(m *mbInfo, b4 int) bool {
	k := blkIdx(b4&3*4, b4>>2*4)
	if m.t8x8 {
		k &^= 3
		return m.nz[k]|m.nz[k+1]|m.nz[k+2]|m.nz[k+3] != 0
	}
	return m.nz[k] != 0
}

// motionDiffers is the motion condition of bS 1 (8.7.2.1): the blocks use
// different reference pictures or numbers of vectors, or vectors for the
// same picture that differ by 4 quarter samples or more in either
// component.
func (p *picture) motionDiffers(mp *mbInfo, bp int, mq *mbInfo, bq int) bool {
	rp0, rp1 := p.refKey(mp, bp, 0), p.refKey(mp, bp, 1)
	rq0, rq1 := p.refKey(mq, bq, 0), p.refKey(mq, bq, 1)
	mp0, mp1, mq0, mq1 := mp.mv[0][bp], mp.mv[1][bp], mq.mv[0][bq], mq.mv[1][bq]
	far := func(a, b refpicMV) bool {
		return abs32(int32(a.X)-int32(b.X)) >= 4 || abs32(int32(a.Y)-int32(b.Y)) >= 4
	}
	switch {
	case rp0 != rp1 && rp0 == rq0 && rp1 == rq1:
		return far(mp0, mq0) || far(mp1, mq1)
	case rp0 != rp1 && rp0 == rq1 && rp1 == rq0:
		return far(mp0, mq1) || far(mp1, mq0)
	case rp0 != rp1:
		return true
	case rq0 != rq1 || rp0 != rq0:
		return true
	}
	// Both blocks predict twice from the same picture.
	return (far(mp0, mq0) || far(mp1, mq1)) && (far(mp0, mq1) || far(mp1, mq0))
}

// refKey identifies the picture 4x4 block b4 of m predicts from in list x,
// -1 for none.
func (p *picture) refKey(m *mbInfo, b4, x int) int64 {
	r := int(m.refIdx[x][b4>>3<<1|b4&3>>1])
	if r < 0 {
		return -1
	}
	lists := p.slices[m.slice-1].lists[x]
	if r >= len(lists) || lists[r].pic == nil {
		return -2
	}
	return lists[r].serial<<2 | int64(lists[r].parity)
}

// deblockTop filters the top macroblock edge.
func (p *picture) deblockTop(addr int, m *mbInfo, sp *sliceParams) {
	type pass struct {
		n      int // the macroblock above
		parity int // the first line of the current macroblock, 0 or 1
		step   int // in lines of the frame between p0 and q0
	}
	var passes [2]pass
	np := 0
	bS := 4
	frameRows := 1 // the current macroblock's line pitch, in frame lines
	if !p.mbaff {
		if addr < p.w {
			return
		}
		passes[0] = pass{n: addr - p.w, step: 1}
		np = 1
		if p.field {
			bS = 3
		}
	} else {
		pair, bot := addr>>1, addr&1
		above := 2 * (pair - p.w)
		switch {
		case !m.field && bot == 1:
			passes[0] = pass{n: addr - 1, step: 1}
			np = 1
		case pair < p.w:
			return
		case !m.field && p.mbs[above].field:
			// A frame macroblock under a field pair: its top field lines
			// against the top field macroblock, then the bottom ones.
			passes[0] = pass{n: above, parity: 0, step: 2}
			passes[1] = pass{n: above + 1, parity: 1, step: 2}
			np, bS = 2, 3
		case !m.field:
			passes[0] = pass{n: above + 1, step: 1}
			np = 1
		default:
			frameRows = 2
			n := above + 1
			if bot == 0 && p.mbs[above].field {
				n = above
			}
			passes[0] = pass{n: n, step: 2}
			np, bS = 1, 3
		}
	}
	qy, qcb, qcr := p.mbQP(addr, sp)
	off, pitch := p.lumaPos(addr)
	coff, cpitch := 0, 0
	if p.chroma {
		coff, cpitch = p.chromaPos(addr)
	}
	// The frame (or field picture) line pitch of each plane.
	lineY, lineC := pitch/frameRows, cpitch/frameRows
	for _, ps := range passes[:np] {
		if !p.filters(addr, ps.n, sp) {
			continue
		}
		py, pcb, pcr := p.mbQP(ps.n, sp)
		for k := 0; k < 4; k++ {
			b := bS
			if !m.isIntra() && !p.mbs[ps.n].isIntra() {
				b = p.interStrength(ps.n, b4Of(4*k, 15), addr, b4Of(4*k, 0))
			}
			if b == 0 {
				continue
			}
			filterEdge(p.y, off+ps.parity*lineY+4*k, ps.step*lineY, 1, 4, b, (py+qy+1)>>1, sp, false)
			if p.chroma {
				filterEdge(p.cb, coff+ps.parity*lineC+2*k, ps.step*lineC, 1, 2, b, (pcb+qcb+1)>>1, sp, true)
				filterEdge(p.cr, coff+ps.parity*lineC+2*k, ps.step*lineC, 1, 2, b, (pcr+qcr+1)>>1, sp, true)
			}
		}
	}
}
