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

// compQP is QP' of component c of macroblock m: QP'Y (7-38), or QP'C of
// Cb or Cr (8-313, 8-314).
func (s *sliceDecoder) compQP(m *mbInfo, c int) int {
	p := s.p
	switch c {
	case 1:
		return chromaQP(int(m.qp), s.h.PPS.ChromaQPIndexOffset, p.qpOffC) + p.qpOffC
	case 2:
		return chromaQP(int(m.qp), s.h.PPS.SecondChromaQPIndexOffset, p.qpOffC) + p.qpOffC
	}
	return int(m.qp) + p.qpOffY
}

// bypass reports whether macroblock m is coded losslessly:
// TransformBypassModeFlag, qpprime_y_zero_transform_bypass_flag with QP'Y
// 0 (8.5).
func (s *sliceDecoder) bypass(m *mbInfo) bool {
	return s.h.SPS.TransformBypass && int(m.qp)+s.p.qpOffY == 0
}

// bypass16 adds the residual of component c of an Intra_16x16 macroblock
// in transform bypass: the DC levels are those of each 4x4 block as they
// are (8.5.10), and the DPCM of 8.5.15 runs over the whole macroblock.
func (s *sliceDecoder) bypass16(pl []uint16, off, pitch, c, pred16 int, hi int32) {
	var r [256]int32
	for blk := 0; blk < 16; blk++ {
		bx, by := blkX[blk], blkY[blk]
		d := &s.coef[c][blk]
		d[0] = s.dc[c][bx>>2+by]
		for i, v := range d {
			r[(by+i>>2)*16+bx+i&3] = v
		}
		*d = [16]int32{}
	}
	s.dc[c] = [16]int32{}
	bypassAdd(pl, off, pitch, r[:], 16, 16, dpcmOf(pred16), hi)
}

// reconstruct predicts macroblock m and adds its residual (8.3, 8.5).
// pred16 is its Intra16x16PredMode.
func (s *sliceDecoder) reconstruct(addr int, m *mbInfo, pred16 int) {
	p := s.p
	for c := 0; c < p.comps; c++ {
		s.reconstructPlane(addr, m, pred16, c)
	}
	if !p.chroma {
		return
	}
	s.predictChroma(addr, m)
	s.chromaResidual(addr, m, 1)
}

// predictChroma predicts the chroma of intra macroblock m, in 4:2:0 and
// 4:2:2 (8.3.4).
func (s *sliceDecoder) predictChroma(addr int, m *mbInfo) {
	p := s.p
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
}

// reconstructPlane predicts component c of macroblock m, luma or, in
// 4:4:4, Cb or Cr, which are predicted as luma is (8.3.4.5), and adds its
// residual with the intra scaling lists of c.
func (s *sliceDecoder) reconstructPlane(addr int, m *mbInfo, pred16, c int) {
	p := s.p
	qp := s.compQP(m, c)
	pl, hi := p.plane(c)
	off, pitch := p.lumaPos(addr)
	e := edge{hi: hi}
	coef, coef8, coded := &s.coef[c], &s.coef8[c], s.coded[c]
	byp := s.bypass(m)
	switch m.kind {
	case mbI16x16:
		upper, lower := s.leftHalves(addr)
		e.hasLeft = upper && lower
		e.hasTop = s.avail(addr, 0, -1, 0, 4)
		e.hasTopLeft = s.avail(addr, -1, -1, 0, 4)
		e.load(pl, off, pitch, 16, 16, 0)
		pred16x16(pl, off, pitch, pred16, &e)
		if byp {
			s.bypass16(pl, off, pitch, c, pred16, hi)
			break
		}
		if s.dcCoded>>c&1 == 1 {
			lumaDC(&s.dc[c], s.sc.l4[c][qp%6][0], qp)
		}
		ls := &s.sc.l4[c][qp%6]
		for blk := 0; blk < 16; blk++ {
			d := &coef[blk]
			dc := s.dc[c][blkX[blk]>>2+blkY[blk]]
			if coded>>(4+blk)&1 == 0 && dc == 0 {
				continue
			}
			scale4(d, ls, qp, true)
			d[0] = dc
			idct4Add(pl, off+blkY[blk]*pitch+blkX[blk], pitch, d, hi)
		}
		s.dc[c] = [16]int32{}
	case mbI4x4:
		ls := &s.sc.l4[c][qp%6]
		for blk := 0; blk < 16; blk++ {
			x, y := blkX[blk], blkY[blk]
			e.hasLeft = s.avail(addr, x-1, y, blk, 4)
			e.hasTop = s.avail(addr, x, y-1, blk, 4)
			e.hasTopLeft = s.avail(addr, x-1, y-1, blk, 4)
			e.hasTopRgt = s.avail(addr, x+4, y-1, blk, 4)
			o := off + y*pitch + x
			e.load(pl, o, pitch, 4, 4, 4)
			pred4x4(pl, o, pitch, int(m.modes[blk]), &e)
			switch {
			case coded>>(4+blk)&1 == 0:
			case byp:
				bypassAdd(pl, o, pitch, coef[blk][:], 4, 4, dpcmOf(int(m.modes[blk])), hi)
			default:
				scale4(&coef[blk], ls, qp, false)
				idct4Add(pl, o, pitch, &coef[blk], hi)
			}
		}
	case mbI8x8:
		ls := &s.sc.l8[2*c][qp%6]
		for b8 := 0; b8 < 4; b8++ {
			x, y := b8&1*8, b8>>1*8
			e.hasLeft = s.avail(addr, x-1, y, b8, 8)
			e.hasTop = s.avail(addr, x, y-1, b8, 8)
			e.hasTopLeft = s.avail(addr, x-1, y-1, b8, 8)
			e.hasTopRgt = s.avail(addr, x+8, y-1, b8, 8)
			o := off + y*pitch + x
			e.load(pl, o, pitch, 8, 8, 8)
			pred8x8(pl, o, pitch, int(m.modes[4*b8]), &e)
			switch {
			case coded>>b8&1 == 0:
			case byp:
				bypassAdd(pl, o, pitch, coef8[b8][:], 8, 8, dpcmOf(int(m.modes[4*b8])), hi)
			default:
				scale8(&coef8[b8], ls, qp)
				idct8Add(pl, o, pitch, &coef8[b8], hi)
			}
		}
	}
}
