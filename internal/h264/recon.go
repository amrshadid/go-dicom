package h264

// chromaQPTable is QPC for qPI from 30 to 51 (H.264 Table 8-15); below
// 30 QPC is qPI.
var chromaQPTable = [22]int8{29, 30, 31, 32, 32, 33, 34, 34, 35, 35, 36, 36, 37, 37, 37, 38, 38, 38, 39, 39, 39, 39}

// chromaQP is QPC for luma QPY qp and a chroma_qp_index_offset (8.5.8).
func chromaQP(qp, offset int) int {
	qpi := min(max(qp+offset, 0), 51)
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
	_, _, _, ok := s.p.locate(addr, x, y, 16)
	return ok
}

// reconstruct predicts macroblock m and adds its residual (8.3, 8.5).
// pred16 is its Intra16x16PredMode.
func (s *sliceDecoder) reconstruct(addr int, m *mbInfo, pred16 int) {
	p := s.p
	qp := int(m.qp)
	off, pitch := p.lumaPos(addr)
	var e edge
	switch m.kind {
	case mbI16x16:
		e.hasLeft = s.avail(addr, -1, 0, 0, 4)
		e.hasTop = s.avail(addr, 0, -1, 0, 4)
		e.hasTopLeft = s.avail(addr, -1, -1, 0, 4)
		e.load(p.y, off, pitch, 16, 16, 0)
		pred16x16(p.y, off, pitch, pred16, &e)
		if m.cbf>>cbfLumaDC&1 == 1 {
			lumaDC(&s.dcY, s.sc.l4[0][qp%6][0], qp)
		}
		ls := &s.sc.l4[0][qp%6]
		for blk := 0; blk < 16; blk++ {
			d := &s.coef[blk]
			dc := s.dcY[blkX[blk]>>2+blkY[blk]]
			if s.coded>>(4+blk)&1 == 0 && dc == 0 {
				continue
			}
			scale4(d, ls, qp, true)
			d[0] = dc
			idct4Add(p.y, off+blkY[blk]*pitch+blkX[blk], pitch, d)
		}
		s.dcY = [16]int32{}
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
			if s.coded>>(4+blk)&1 == 1 {
				scale4(&s.coef[blk], ls, qp, false)
				idct4Add(p.y, o, pitch, &s.coef[blk])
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
			if s.coded>>b8&1 == 1 {
				scale8(&s.coef8[b8], ls, qp)
				idct8Add(p.y, o, pitch, &s.coef8[b8])
			}
		}
	}
	if !p.chroma {
		return
	}
	coff, cpitch := p.chromaPos(addr)
	var ce edge
	ce.hasLeft = s.avail(addr, -1, 0, 0, 4)
	ce.hasTop = s.avail(addr, 0, -1, 0, 4)
	ce.hasTopLeft = s.avail(addr, -1, -1, 0, 4)
	for c := 0; c < 2; c++ {
		plane := p.cb
		qpc := chromaQP(qp, s.h.PPS.ChromaQPIndexOffset)
		if c == 1 {
			plane = p.cr
			qpc = chromaQP(qp, s.h.PPS.SecondChromaQPIndexOffset)
		}
		ce.load(plane, coff, cpitch, 8, 8, 0)
		predChroma(plane, coff, cpitch, int(m.chromaPred), &ce)
		ls := &s.sc.l4[1+c][qpc%6]
		if s.chromaC>>c&1 == 1 {
			chromaDC(&s.dcC[c], ls[0], qpc)
		}
		for b := 0; b < 4; b++ {
			dc := s.dcC[c][b]
			if s.coded>>(20+4*c+b)&1 == 0 && dc == 0 {
				continue
			}
			d := &s.ac[c][b]
			scale4(d, ls, qpc, true)
			d[0] = dc
			idct4Add(plane, coff+(b>>1)*4*cpitch+(b&1)*4, cpitch, d)
		}
		s.dcC[c] = [4]int32{}
	}
}
