package h264

// neighborMotion is the motion of a neighboring partition in list x
// (8.4.1.3.2): whether the partition is available, and its reference
// index and motion vector, -1 and zero when it is intra coded or does not
// predict from list x.
type neighborMotion struct {
	ok  bool
	ref int
	mv  refpicMV
}

// motionAt finds the partition covering luma sample (xN, yN) of macroblock
// addr, counted from its top left, for the partition whose top left is
// (px, py) (6.4.11.7): inside the macroblock only a partition decoded
// before it is available, which in decoding order is one with a lower
// luma4x4BlkIdx.
func (s *sliceDecoder) motionAt(addr int, m *mbInfo, x, xN, yN, px, py int) neighborMotion {
	p := s.p
	if xN >= 0 && xN < 16 && yN >= 0 && yN < 16 {
		if blkIdx(xN, yN) >= blkIdx(px, py) {
			return neighborMotion{ref: -1}
		}
		ref := int(m.refIdx[x][b8Of(xN, yN)])
		if ref < 0 {
			return neighborMotion{ok: true, ref: -1}
		}
		return neighborMotion{ok: true, ref: ref, mv: m.mv[x][b4Of(xN, yN)]}
	}
	if xN >= 16 && yN >= 0 || xN < 0 && yN >= 16 {
		return neighborMotion{ref: -1} // right of or below the macroblock: not yet decoded
	}
	n, xW, yW, ok := p.locate(addr, xN, yN, 16)
	if !ok {
		return neighborMotion{ref: -1}
	}
	nm := &p.mbs[n]
	ref := int(nm.refIdx[x][b8Of(xW, yW)])
	if nm.isIntra() || ref < 0 {
		return neighborMotion{ok: true, ref: -1}
	}
	mv := nm.mv[x][b4Of(xW, yW)]
	if p.mbaff {
		// A field neighbor of a frame macroblock and the converse
		// (8.4.1.3.2): the vertical vector and the index change scale.
		switch {
		case !s.field && nm.field:
			mv.Y *= 2
			ref >>= 1
		case s.field && !nm.field:
			mv.Y /= 2
			ref *= 2
		}
	}
	return neighborMotion{ok: true, ref: ref, mv: mv}
}

// neighbors returns A, B and C of the partition pt for list x (8.4.1.3.2),
// C replaced by D when it is not available.
func (s *sliceDecoder) neighbors(addr int, m *mbInfo, x int, pt part) (a, b, c neighborMotion) {
	a = s.motionAt(addr, m, x, pt.x-1, pt.y, pt.x, pt.y)
	b = s.motionAt(addr, m, x, pt.x, pt.y-1, pt.x, pt.y)
	c = s.motionAt(addr, m, x, pt.x+pt.w, pt.y-1, pt.x, pt.y)
	if !c.ok {
		c = s.motionAt(addr, m, x, pt.x-1, pt.y-1, pt.x, pt.y)
	}
	return a, b, c
}

// mvPred is mvpLX of partition pt with reference index ref in list x
// (8.4.1.3): the directional prediction of 16x8 (dir 1 and 2) and 8x16
// (dir 3 and 4) partitions, otherwise the median.
func (s *sliceDecoder) mvPred(addr int, m *mbInfo, x, ref int, pt part, dir int) refpicMV {
	a, b, c := s.neighbors(addr, m, x, pt)
	return medianPred(a, b, c, ref, dir)
}

// medianPred is 8.4.1.3.1 with the directional rules of 8.4.1.3.
func medianPred(a, b, c neighborMotion, ref, dir int) refpicMV {
	if !b.ok && !c.ok && a.ok {
		b, c = a, a
	}
	switch dir {
	case 1:
		if b.ref == ref {
			return b.mv
		}
	case 2, 3:
		if a.ref == ref {
			return a.mv
		}
	case 4:
		if c.ref == ref {
			return c.mv
		}
	}
	switch {
	case a.ref == ref && b.ref != ref && c.ref != ref:
		return a.mv
	case a.ref != ref && b.ref == ref && c.ref != ref:
		return b.mv
	case a.ref != ref && b.ref != ref && c.ref == ref:
		return c.mv
	}
	return refpicMV{X: median(a.mv.X, b.mv.X, c.mv.X), Y: median(a.mv.Y, b.mv.Y, c.mv.Y)}
}

func median(a, b, c int16) int16 {
	return max(min(a, b), min(max(a, b), c))
}

// pSkipMV is the motion vector of a P_Skip macroblock (8.4.1.1): zero
// when neighbor A or B is not available, or either has reference index 0
// and a zero vector; otherwise the prediction of a 16x16 partition with
// reference index 0.
func (s *sliceDecoder) pSkipMV(addr int, m *mbInfo) refpicMV {
	pt := part{0, 0, 16, 16}
	a, b, c := s.neighbors(addr, m, 0, pt)
	if !a.ok || !b.ok || a.ref == 0 && a.mv == (refpicMV{}) || b.ref == 0 && b.mv == (refpicMV{}) {
		return refpicMV{}
	}
	return medianPred(a, b, c, 0, 0)
}
