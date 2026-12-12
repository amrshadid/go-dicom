package h264

// The decoding of the inter macroblocks of SP slices (H.264 8.6.1). The
// prediction is not added to a residual: it is transformed, its
// coefficients are added to the scaled levels, the sum is quantized again
// with QSY, and that is decoded as the macroblock's samples. An encoder
// can so switch between streams at an SP picture and get the same
// samples. Intra macroblocks of SP slices decode as in P slices.

// spA is A of (8-410): the scale of the transform's basis functions at
// each raster position, 16 where both coordinates are even, 25 where both
// are odd, 20 elsewhere.
var spA = [3]int32{16, 25, 20}

// levelScale2 is LevelScale2 of (8-411), the quantization of the
// coefficients by qP % 6, at the positions norm4 tells apart.
var levelScale2 = [6][3]int32{
	{13107, 5243, 8066}, {11916, 4660, 7490}, {10082, 4194, 6554},
	{9362, 3647, 5825}, {8192, 3355, 5243}, {7282, 2893, 4559},
}

// forward4 is the forward core transform of the 4x4 block at src[off:],
// rows pitch apart: Cf X Cf^T, Cf rows (1 1 1 1), (2 1 -1 -2), (1 -1 -1 1)
// and (1 -2 2 -1), in raster order.
func forward4(src []uint16, off, pitch int) [16]int32 {
	var t, c [16]int32
	for y := 0; y < 4; y++ {
		r := src[off+y*pitch : off+y*pitch+4]
		a, b, d, e := int32(r[0]), int32(r[1]), int32(r[2]), int32(r[3])
		t[4*y] = a + b + d + e
		t[4*y+1] = 2*(a-e) + b - d
		t[4*y+2] = a - b - d + e
		t[4*y+3] = a - e - 2*(b-d)
	}
	for x := 0; x < 4; x++ {
		a, b, d, e := t[x], t[4+x], t[8+x], t[12+x]
		c[x] = a + b + d + e
		c[4+x] = 2*(a-e) + b - d
		c[8+x] = a - b - d + e
		c[12+x] = a - e - 2*(b-d)
	}
	return c
}

// requantize is (8-410) and (8-411) for one coefficient: the prediction's
// coefficient pred and the level lev at a position of kind k (norm4), with
// QP qp and QS qs; shift is 0 for an AC coefficient and 1 for a chroma DC
// one, whose sums carry one more bit.
// The sums are 64-bit: a level of a stream that breaks the bounds of
// 7.4.5.3.3 would overflow 32 bits.
func requantize(pred, lev int32, k uint8, qp, qs int, shift uint) int32 {
	s := int64(pred) + (int64(lev)*16*int64(normAdjust4[qp%6][k]*spA[k])<<(qp/6))>>(10-shift)
	q := (max(s, -s)*int64(levelScale2[qs%6][k]) + 1<<(14+shift+uint(qs/6))) >> (15 + shift + uint(qs/6))
	q = min(q, 1<<20) // far above any level a conforming stream gives
	if s < 0 {
		return int32(-q)
	}
	return int32(q)
}

// spReconstruct decodes inter macroblock m of an SP slice from its
// prediction, already in the planes, and its levels (8.6.1).
func (s *sliceDecoder) spReconstruct(addr int, m *mbInfo) {
	p := s.p
	qp, qs := int(m.qp), s.qs
	flat4 := func(q int) *[16]int32 {
		var ls [16]int32
		for i := range ls {
			ls[i] = 16 * normAdjust4[q%6][norm4[i]]
		}
		return &ls
	}
	lsY := flat4(qs)
	off, pitch := p.lumaPos(addr)
	for blk := 0; blk < 16; blk++ {
		o := off + blkY[blk]*pitch + blkX[blk]
		c := forward4(p.y, o, pitch)
		d := &s.coef[0][blk]
		for i := range d {
			d[i] = requantize(c[i], d[i], norm4[i], qp, qs, 0)
		}
		scale4(d, lsY, qs, false)
		for y := 0; y < 4; y++ {
			clear(p.y[o+y*pitch : o+y*pitch+4])
		}
		idct4Add(p.y, o, pitch, d, p.maxY)
	}
	if !p.chroma {
		return
	}
	coff, cpitch := p.chromaPos(addr)
	for c := 0; c < 2; c++ {
		plane, offset := p.cb, s.h.PPS.ChromaQPIndexOffset
		if c == 1 {
			plane, offset = p.cr, s.h.PPS.SecondChromaQPIndexOffset
		}
		qpc, qsc := chromaQP(qp, offset, 0), chromaQP(qs, offset, 0)
		var pred [4][16]int32
		for b := 0; b < 4; b++ {
			pred[b] = forward4(plane, coff+(b>>1)*4*cpitch+(b&1)*4, cpitch)
		}
		// The DC coefficients of the prediction go through the 2x2
		// transform of chroma DC, as the levels do (8-329).
		p0, p1, p2, p3 := pred[0][0], pred[1][0], pred[2][0], pred[3][0]
		dcp := [4]int32{p0 + p1 + p2 + p3, p0 - p1 + p2 - p3, p0 + p1 - p2 - p3, p0 - p1 - p2 + p3}
		dc := (*[4]int32)(s.dc[1+c][:4])
		for i := range dc {
			dc[i] = requantize(dcp[i], dc[i], 0, qpc, qsc, 1)
		}
		lsC := flat4(qsc)
		chromaDC(dc, lsC[0], qsc)
		for b := 0; b < 4; b++ {
			d := &s.coef[1+c][b]
			for i := 1; i < 16; i++ {
				d[i] = requantize(pred[b][i], d[i], norm4[i], qpc, qsc, 0)
			}
			scale4(d, lsC, qsc, true)
			d[0] = dc[b]
			o := coff + (b>>1)*4*cpitch + (b&1)*4
			for y := 0; y < 4; y++ {
				clear(plane[o+y*cpitch : o+y*cpitch+4])
			}
			idct4Add(plane, o, cpitch, d, p.maxC)
		}
		s.dc[1+c] = [16]int32{}
	}
}
