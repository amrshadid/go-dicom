package h264

// The deblocking filter of H.264 8.7, for pictures of intra macroblocks
// only: every edge has bS 3 or 4 (8.7.2.1), so the filter depends on the
// macroblocks and the edges alone, not on coefficients or motion.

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
	for k := 0; k < 16; k++ {
		n, _, _, _ := p.locate(addr, -1, k, 16)
		if !p.filters(addr, n, sp) {
			continue
		}
		py, _, _ := p.mbQP(n, sp)
		filterEdge(p.y, off+k*pitch, 1, pitch, 1, 4, (py+qy+1)>>1, sp, false)
	}
	if !p.chroma {
		return
	}
	off, pitch = p.chromaPos(addr)
	for k := 0; k < 8; k++ {
		n, _, _, _ := p.locate(addr, -1, k, 8)
		if !p.filters(addr, n, sp) {
			continue
		}
		_, pcb, pcr := p.mbQP(n, sp)
		filterEdge(p.cb, off+k*pitch, 1, pitch, 1, 4, (pcb+qcb+1)>>1, sp, true)
		filterEdge(p.cr, off+k*pitch, 1, pitch, 1, 4, (pcr+qcr+1)>>1, sp, true)
	}
}

// deblockInside filters the edges inside a macroblock, vertical or
// horizontal, all with bS 3.
func (p *picture) deblockInside(addr int, m *mbInfo, sp *sliceParams, horizontal bool) {
	qy, qcb, qcr := p.mbQP(addr, sp)
	off, pitch := p.lumaPos(addr)
	across, along := 1, pitch
	if horizontal {
		across, along = pitch, 1
	}
	for e := 4; e < 16; e += 4 {
		if m.t8x8 && e != 8 {
			continue
		}
		filterEdge(p.y, off+e*across, across, along, 16, 3, qy, sp, false)
	}
	if !p.chroma {
		return
	}
	off, pitch = p.chromaPos(addr)
	across, along = 1, pitch
	if horizontal {
		across, along = pitch, 1
	}
	filterEdge(p.cb, off+4*across, across, along, 8, 3, qcb, sp, true)
	filterEdge(p.cr, off+4*across, across, along, 8, 3, qcr, sp, true)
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
		filterEdge(p.y, off+ps.parity*lineY, ps.step*lineY, 1, 16, bS, (py+qy+1)>>1, sp, false)
		if p.chroma {
			filterEdge(p.cb, coff+ps.parity*lineC, ps.step*lineC, 1, 8, bS, (pcb+qcb+1)>>1, sp, true)
			filterEdge(p.cr, coff+ps.parity*lineC, ps.step*lineC, 1, 8, bS, (pcr+qcr+1)>>1, sp, true)
		}
	}
}
