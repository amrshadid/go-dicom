package h264

// chromaQPTable is QPC for qPI from 30 to 51 (H.264 Table 8-15); below
// 30 QPC is qPI.
var chromaQPTable = [22]int8{29, 30, 31, 32, 32, 33, 34, 34, 35, 35, 36, 36, 37, 37, 37, 38, 38, 38, 39, 39, 39, 39}

// chromaQP is QPC for luma QPY qp and a chroma_qp_index_offset, with
// QpBdOffsetC bdOff (8-313, 8.5.8): qPI is clipped to -bdOff..51, and the
// scaling then uses QPC + bdOff.
func chromaQP(qp, offset, bdOff int) int {
	qpi := min(max(qp+offset, -bdOff), 51)
	if qpi < 30 {
		return qpi
	}
	return int(chromaQPTable[qpi-30])
}

// avail reports whether the sample (x, y) of macroblock addr, in its own
// rows, is there to predict block cur from: inside the macroblock it must
// be in a block decoded before cur (blocks of size 4 or 8 in decoding
// order), outside it in an available macroblock, and never right of the
// macroblock below its top row (6.4.11.4, 6.4.12).
func (s *sliceDecoder) avail(addr, x, y, cur, size int) bool {
	if x >= 0 && x < 16 && y >= 0 && y < 16 {
		b := blkIdx(x, y)
		if size == 8 {
			b >>= 2
		}
		return b < cur
	}
	if x >= 16 && y >= 0 {
		return false
	}
	n, _, _, ok := s.p.locate(addr, x, y, 16)
	// With constrained_intra_pred_flag, intra prediction does not read
	// the samples of inter macroblocks (8.3.1.2 and the like).
	ok = ok && (!s.h.PPS.ConstrainedIntraPred || s.p.mbs[n].isIntra())
	if ok && x < 0 && y >= 0 && y < 16 && s.p.mbaff && s.h.PPS.ConstrainedIntraPred {
		// A frame macroblock's rows on the left alternate between the
		// two macroblocks of a field pair: a block's left samples are
		// there only when both macroblocks' are.
		n2, _, _, _ := s.p.locate(addr, x, y^1, 16)
		ok = s.p.mbs[n2].isIntra()
	}
	return ok
}

// leftHalves reports whether the left samples of the upper and the lower
// half of macroblock addr are there for intra prediction: in an MBAFF
// frame with constrained_intra_pred_flag, a field macroblock beside a
// frame pair takes them from two macroblocks, one of which may be inter.
func (s *sliceDecoder) leftHalves(addr int) (upper, lower bool) {
	return s.avail(addr, -1, 0, 0, 4), s.avail(addr, -1, 15, 0, 4)
}

// reconstruct predicts macroblock m and adds its residual (8.3, 8.5).
// pred16 is its Intra16x16PredMode.
func (s *sliceDecoder) reconstruct(addr int, m *mbInfo, pred16 int) {
	p := s.p
	qp := int(m.qp) + p.qpOffY // QP'Y (7-38)
	off, pitch := p.lumaPos(addr)
	e := edge{hi: p.maxY}
	switch m.kind {
	case mbI16x16:
		upper, lower := s.leftHalves(addr)
		e.hasLeft = upper && lower
		e.hasTop = s.avail(addr, 0, -1, 0, 4)
		e.hasTopLeft = s.avail(addr, -1, -1, 0, 4)
		e.load(p.y, off, pitch, 16, 16, 0)
		pred16x16(p.y, off, pitch, pred16, &e)
		if m.cbf>>cbfDC&1 == 1 {
			lumaDC(&s.dc[0], s.sc.l4[0][qp%6][0], qp)
		}
		ls := &s.sc.l4[0][qp%6]
		for blk := 0; blk < 16; blk++ {
			d := &s.coef[0][blk]
			dc := s.dc[0][blkX[blk]>>2+blkY[blk]]
			if s.coded[0]>>(4+blk)&1 == 0 && dc == 0 {
				continue
			}
			scale4(d, ls, qp, true)
			d[0] = dc
			idct4Add(p.y, off+blkY[blk]*pitch+blkX[blk], pitch, d, p.maxY)
		}
		s.dc[0] = [16]int32{}
	case mbI4x4:
		ls := &s.sc.l4[0][qp%6]
		for blk := 0; blk < 16; blk++ {
			x, y := blkX[blk], blkY[blk]
			e.hasLeft = s.avail(addr, x-1, y, blk, 4)
			e.hasTop = s.avail(addr, x, y-1, blk, 4)
			e.hasTopLeft = s.avail(addr, x-1, y-1, blk, 4)
			e.hasTopRgt = s.avail(addr, x+4, y-1, blk, 4)
			o := off + y*pitch + x
			e.load(p.y, o, pitch, 4, 4, 4)
			pred4x4(p.y, o, pitch, int(m.modes[blk]), &e)
			if s.coded[0]>>(4+blk)&1 == 1 {
				scale4(&s.coef[0][blk], ls, qp, false)
				idct4Add(p.y, o, pitch, &s.coef[0][blk], p.maxY)
			}
		}
	case mbI8x8:
		ls := &s.sc.l8[0][qp%6]
		for b8 := 0; b8 < 4; b8++ {
			x, y := b8&1*8, b8>>1*8
			e.hasLeft = s.avail(addr, x-1, y, b8, 8)
			e.hasTop = s.avail(addr, x, y-1, b8, 8)
			e.hasTopLeft = s.avail(addr, x-1, y-1, b8, 8)
			e.hasTopRgt = s.avail(addr, x+8, y-1, b8, 8)
			o := off + y*pitch + x
			e.load(p.y, o, pitch, 8, 8, 8)
			pred8x8(p.y, o, pitch, int(m.modes[4*b8]), &e)
			if s.coded[0]>>b8&1 == 1 {
				scale8(&s.coef8[0][b8], ls, qp)
				idct8Add(p.y, o, pitch, &s.coef8[0][b8], p.maxY)
			}
		}
	}
	if !p.chroma {
		return
	}
	coff, cpitch := p.chromaPos(addr)
	ce := edge{hi: p.maxC}
	upper, lower := s.leftHalves(addr)
	ce.hasLeft, ce.leftHalf = upper && lower, [2]bool{upper, lower}
	ce.hasTop = s.avail(addr, 0, -1, 0, 4)
	ce.hasTopLeft = s.avail(addr, -1, -1, 0, 4)
	for _, plane := range [2][]uint16{p.cb, p.cr} {
		ce.load(plane, coff, cpitch, 8, p.mbHC, 0)
		predChroma(plane, coff, cpitch, int(m.chromaPred), p.mbHC, &ce)
	}
	s.chromaResidual(addr, m, 1)
}
