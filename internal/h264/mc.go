package h264

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// predBuf holds the predictions of one block from each list, and the
// reference samples the interpolation reads.
type predBuf struct {
	y   [2][256]uint16    // luma, rows 16 apart
	c   [2][2][256]uint16 // Cb and Cr, rows 8 apart, or 16 in 4:4:4
	ref [21 * 21]uint16   // a block and the samples its filter reaches
	h   [21 * 16]int32    // the horizontal half-sample sums of every row
}

// setWeights sets the weighted prediction of slice h (8.4.2.3): explicit
// from pred_weight_table in a P slice with weighted_pred_flag and a B slice
// with weighted_bipred_idc 1, implicit in a B slice with idc 2.
func (s *sliceDecoder) setWeights(sp *sliceParams, h *video.AVCSlice) error {
	switch {
	case h.SliceType == sliceP && h.PPS.WeightedPred, h.SliceType == sliceB && h.PPS.WeightedBipredIDC == 1:
		if h.PredWeights == nil {
			return fmt.Errorf("a slice without pred_weight_table")
		}
		sp.weights = h.PredWeights
	case h.SliceType == sliceB && h.PPS.WeightedBipredIDC == 2:
		sp.implicit = true
	case h.SliceType == sliceB && h.PPS.WeightedBipredIDC == 3:
		return fmt.Errorf("weighted_bipred_idc 3")
	}
	return nil
}

// interPredict predicts every partition of inter macroblock m into the
// picture (8.4.2).
func (s *sliceDecoder) interPredict(addr int, m *mbInfo) {
	inference := s.h.SPS.Direct8x8Inference
	for b8 := 0; b8 < 4; b8++ {
		x8, y8 := b8&1*8, b8>>1*8
		if m.direct>>b8&1 == 1 && !inference {
			for k := 0; k < 4; k++ {
				s.predictBlock(addr, m, part{x8 + k&1*4, y8 + k>>1*4, 4, 4})
			}
			continue
		}
		// The 4x4 blocks of an 8x8 block share their motion unless they
		// are sub-macroblock partitions of it.
		uniform := true
		b4 := b4In(b8, 0)
		for k := 1; k < 4 && uniform; k++ {
			o := b4In(b8, k)
			uniform = m.mv[0][o] == m.mv[0][b4] && m.mv[1][o] == m.mv[1][b4]
		}
		if uniform {
			s.predictBlock(addr, m, part{x8, y8, 8, 8})
			continue
		}
		for k := 0; k < 4; k++ {
			s.predictBlock(addr, m, part{x8 + k&1*4, y8 + k>>1*4, 4, 4})
		}
	}
}

// predictBlock predicts block pt of macroblock m, every 4x4 block of which
// has the same motion, from one list or both, and weights the predictions
// (8.4.2.2, 8.4.2.3).
func (s *sliceDecoder) predictBlock(addr int, m *mbInfo, pt part) {
	p := s.p
	b8, b4 := b8Of(pt.x, pt.y), b4Of(pt.x, pt.y)
	var refs [2]int
	var entries [2]refEntry
	use := 0
	for x := 0; x < 2; x++ {
		refs[x] = int(m.refIdx[x][b8])
		if refs[x] < 0 {
			continue
		}
		use |= 1 << x
		e := s.entry(addr, x, refs[x])
		if e.pic == nil {
			p.exact = false
			continue
		}
		entries[x] = e
		if !e.exact {
			p.exact = false
		}
	}
	off, pitch := p.lumaPos(addr)
	mbx, mby := s.mbOrigin(addr)
	pb := &s.pred
	for x := 0; x < 2; x++ {
		if use>>x&1 == 0 {
			continue
		}
		e := entries[x]
		if e.pic == nil {
			clear(pb.y[x][:])
			clear(pb.c[x][0][:])
			clear(pb.c[x][1][:])
			continue
		}
		mv := m.mv[x][b4]
		ly := fieldPlane(refPlane(e.pic, p.cp), e.parity)
		pb.lumaBlock(pb.y[x][:], 16, &ly, mbx+pt.x, mby+pt.y, pt.w, pt.h, mv, p.maxY)
		if p.chroma {
			cx, cy, ch := (mbx+pt.x)/2, (mby+pt.y)/2, pt.h/2
			cmy := int(mv.Y)
			switch {
			case p.mbHC == 16:
				// 4:2:2 chroma has the rows of luma: its vertical
				// vector is in quarter rows, twice the eighths
				// (8-229, 8-230), and has no field offset (8.4.1.4).
				cy, ch, cmy = mby+pt.y, pt.h, 2*cmy
			case e.parity != 0:
				// A field predicted from a field of the other parity
				// moves its chroma vector by a quarter of a chroma row
				// (Table 8-9).
				cmy += 2 * (s.parity(addr) - int(e.parity-1))
			}
			cb, cr := fieldPlane(&e.pic.Cb, e.parity), fieldPlane(&e.pic.Cr, e.parity)
			pb.chromaBlock(pb.c[x][0][:], 8, &cb, cx, cy, pt.w/2, ch, int(mv.X), cmy)
			pb.chromaBlock(pb.c[x][1][:], 8, &cr, cx, cy, pt.w/2, ch, int(mv.X), cmy)
		}
		if p.comps == 3 {
			// 4:4:4 chroma is interpolated as luma is, with the luma
			// vector (8.4.2.2).
			cb, cr := fieldPlane(&e.pic.Cb, e.parity), fieldPlane(&e.pic.Cr, e.parity)
			pb.lumaBlock(pb.c[x][0][:], 16, &cb, mbx+pt.x, mby+pt.y, pt.w, pt.h, mv, p.maxC)
			pb.lumaBlock(pb.c[x][1][:], 16, &cr, mbx+pt.x, mby+pt.y, pt.w, pt.h, mv, p.maxC)
		}
	}
	w := s.weightsOf(addr, refs, entries, use)
	weigh(p.y, off+pt.y*pitch+pt.x, pitch, pb.y[0][:], pb.y[1][:], 16, pt.w, pt.h, use, w.luma, p.maxY)
	if p.chroma {
		coff, cpitch := p.chromaPos(addr)
		cy, ch := pt.y*p.mbHC/16, pt.h*p.mbHC/16
		at := coff + cy*cpitch + pt.x/2
		weigh(p.cb, at, cpitch, pb.c[0][0][:], pb.c[1][0][:], 8, pt.w/2, ch, use, w.chroma[0], p.maxC)
		weigh(p.cr, at, cpitch, pb.c[0][1][:], pb.c[1][1][:], 8, pt.w/2, ch, use, w.chroma[1], p.maxC)
	}
	if p.comps == 3 {
		at := off + pt.y*pitch + pt.x
		weigh(p.cb, at, pitch, pb.c[0][0][:], pb.c[1][0][:], 16, pt.w, pt.h, use, w.chroma[0], p.maxC)
		weigh(p.cr, at, pitch, pb.c[0][1][:], pb.c[1][1][:], 16, pt.w, pt.h, use, w.chroma[1], p.maxC)
	}
}

// fieldPlane is the plane of the field parity (1 top, 2 bottom) of a
// frame's plane pl, or pl itself for parity 0, the frame.
func fieldPlane(pl *refpic.Plane[uint16], parity uint8) refpic.Plane[uint16] {
	if parity == 0 {
		return *pl
	}
	return refpic.Plane[uint16]{Pix: pl.Pix[int(parity-1)*pl.Stride:], Width: pl.Width,
		Height: pl.Height / 2, Stride: 2 * pl.Stride}
}

// parity is the parity of the field macroblock addr, 1 for the bottom: of
// its field picture, or of its place in an MBAFF macroblock pair.
func (s *sliceDecoder) parity(addr int) int {
	if s.p.mbaff {
		return addr & 1
	}
	return boolInt(s.p.bottom)
}

// mbOrigin is where macroblock addr's top left luma sample is in the
// picture's own rows, or for a field macroblock of an MBAFF frame in the
// rows of its field.
func (s *sliceDecoder) mbOrigin(addr int) (x, y int) {
	p := s.p
	if !p.mbaff {
		return addr % p.w * 16, addr / p.w * 16
	}
	pair := addr >> 1
	if p.mbs[addr].field {
		return pair % p.w * 16, pair / p.w * 16
	}
	return pair % p.w * 16, pair/p.w*32 + addr&1*16
}

// entry is reference index ref of list x for macroblock addr, the entry
// with no picture when the list has none there. A field macroblock of an
// MBAFF frame refers to fields (8.4.2.1): index 2i is the field of entry
// i of the same parity as the macroblock, 2i+1 the other one.
func (s *sliceDecoder) entry(addr, x, ref int) refEntry {
	l := s.sp.lists[x]
	if !s.p.mbaff || !s.p.mbs[addr].field {
		if ref >= len(l) {
			return refEntry{}
		}
		return l[ref]
	}
	if ref>>1 >= len(l) || l[ref>>1].pic == nil {
		return refEntry{}
	}
	return fieldEntry(l[ref>>1].pic, addr&1^ref&1)
}

// curPOC is PicOrderCnt of the current picture as macroblock addr sees
// it: its field's for a field macroblock of an MBAFF frame (8.4.1.2.3,
// 8.4.2.3.1).
func (s *sliceDecoder) curPOC(addr int) int64 {
	if s.p.mbaff && s.p.mbs[addr].field {
		return s.p.fd.poc[addr&1]
	}
	return s.p.poc
}

// weight is how a block's predictions are combined: logWD, the weights
// and offsets of list 0 and list 1; explicit false for the default, the
// average.
type weight struct {
	explicit bool
	logWD    int
	w, o     [2]int
}

// blockWeights are the weights of a block's luma and its two chroma
// components.
type blockWeights struct {
	luma   weight
	chroma [2]weight
}

// weightsOf is the weighting of a block with reference indices refs of the
// lists in use (8.4.2.3).
func (s *sliceDecoder) weightsOf(addr int, refs [2]int, entries [2]refEntry, use int) blockWeights {
	var bw blockWeights
	sp := s.sp
	switch {
	case sp.weights != nil:
		pw := sp.weights
		for x := 0; x < 2; x++ {
			if use>>x&1 == 0 {
				continue
			}
			r := refs[x]
			if s.p.mbaff && s.field {
				r >>= 1 // refIdxL0WP (8-293)
			}
			e := &pw.Entries[x][r]
			// The offsets are in 8-bit units (8-294, 8-295).
			bw.luma.w[x], bw.luma.o[x] = e.Luma.Weight, e.Luma.Offset<<(s.p.bdY-8)
			for c := 0; c < 2; c++ {
				bw.chroma[c].w[x], bw.chroma[c].o[x] = e.Chroma[c].Weight, e.Chroma[c].Offset<<(s.p.bdC-8)
			}
		}
		bw.luma.explicit, bw.luma.logWD = true, pw.LumaLog2Denom
		for c := 0; c < 2; c++ {
			bw.chroma[c].explicit, bw.chroma[c].logWD = true, pw.ChromaLog2Denom
		}
	case sp.implicit && use == 3:
		w0, w1 := implicitWeights(s.curPOC(addr), entries[0], entries[1])
		bw.luma = weight{explicit: true, logWD: 5, w: [2]int{w0, w1}}
		bw.chroma = [2]weight{bw.luma, bw.luma}
	}
	return bw
}

// implicitWeights are w0 and w1 of implicit bi-prediction (8.4.2.3.1)
// from the distances of the current picture at order count cur and its
// two references.
func implicitWeights(cur int64, e0, e1 refEntry) (int, int) {
	td := e1.poc - e0.poc
	if e0.pic == nil || e1.pic == nil || e0.long || e1.long || td == 0 {
		return 32, 32
	}
	tb := cur - e0.poc
	dsf := refpic.DistScaleFactor(int(max(min(tb, 1<<20), -1<<20)), int(max(min(td, 1<<20), -1<<20))) >> 2
	if dsf < -64 || dsf > 128 {
		return 32, 32
	}
	return 64 - dsf, dsf
}

// weigh writes the w by h prediction of a block to dst at off, rows pitch
// apart, from the predictions of the lists in use, each rows stride apart
// (8.4.2.3).
func weigh(dst []uint16, off, pitch int, p0, p1 []uint16, stride, w, h, use int, wt weight, hi int32) {
	switch {
	case use == 3 && !wt.explicit:
		for y := 0; y < h; y++ {
			d := dst[off+y*pitch : off+y*pitch+w]
			a, b := p0[y*stride:y*stride+w], p1[y*stride:y*stride+w]
			for i := range d {
				d[i] = uint16((int(a[i]) + int(b[i]) + 1) >> 1)
			}
		}
	case use == 3:
		w0, w1, o := int32(wt.w[0]), int32(wt.w[1]), int32((wt.o[0]+wt.o[1]+1)>>1)
		sh := uint(wt.logWD + 1)
		rnd := int32(1) << wt.logWD
		for y := 0; y < h; y++ {
			d := dst[off+y*pitch : off+y*pitch+w]
			a, b := p0[y*stride:y*stride+w], p1[y*stride:y*stride+w]
			for i := range d {
				d[i] = clip((int32(a[i])*w0+int32(b[i])*w1+rnd)>>sh+o, hi)
			}
		}
	default:
		src := p0
		x := 0
		if use == 2 {
			src, x = p1, 1
		}
		if !wt.explicit {
			for y := 0; y < h; y++ {
				copy(dst[off+y*pitch:off+y*pitch+w], src[y*stride:y*stride+w])
			}
			return
		}
		ww, o := int32(wt.w[x]), int32(wt.o[x])
		for y := 0; y < h; y++ {
			d := dst[off+y*pitch : off+y*pitch+w]
			a := src[y*stride : y*stride+w]
			for i := range d {
				if wt.logWD >= 1 {
					d[i] = clip((int32(a[i])*ww+int32(1)<<(wt.logWD-1))>>wt.logWD+o, hi)
				} else {
					d[i] = clip(int32(a[i])*ww+o, hi)
				}
			}
		}
	}
}

// lumaBlock predicts the w by h luma block whose top left is (x, y) in
// ref, displaced by mv in quarter samples, into dst, rows stride apart
// (8.4.2.2.1): the 6-tap filter gives the half-sample positions, and the
// quarter-sample positions average the two nearest.
func (pb *predBuf) lumaBlock(dst []uint16, stride int, ref *refpic.Plane[uint16], x, y, w, h int, mv refpicMV, hi int32) {
	xi, yi := x+int(mv.X>>2), y+int(mv.Y>>2)
	xf, yf := int(mv.X&3), int(mv.Y&3)
	if xf == 0 && yf == 0 {
		ref.Block(dst, stride, xi, yi, w, h)
		return
	}
	const bs = 21
	ref.Block(pb.ref[:], bs, xi-2, yi-2, w+5, h+5)
	r := &pb.ref
	g := func(i, j int) int32 { return int32(r[(j+2)*bs+i+2]) }
	tapH := func(i, j int) int32 { // b1 between (i, j) and (i+1, j)
		k := (j+2)*bs + i
		return int32(r[k]) - 5*int32(r[k+1]) + 20*int32(r[k+2]) + 20*int32(r[k+3]) - 5*int32(r[k+4]) + int32(r[k+5])
	}
	tapV := func(i, j int) int32 { // h1 between (i, j) and (i, j+1)
		k := j*bs + i + 2
		return int32(r[k]) - 5*int32(r[k+bs]) + 20*int32(r[k+2*bs]) + 20*int32(r[k+3*bs]) -
			5*int32(r[k+4*bs]) + int32(r[k+5*bs])
	}
	half := func(v int32) int32 { return int32(clip((v+16)>>5, hi)) }
	// The horizontal sums b1 of rows -2 to h+2, for j.
	if xf == 2 && yf != 0 {
		for j := -2; j < h+3; j++ {
			for i := 0; i < w; i++ {
				pb.h[(j+2)*16+i] = tapH(i, j)
			}
		}
	}
	jAt := func(i, j int) int32 {
		k := (j+2)*16 + i
		v := pb.h[k-32] - 5*pb.h[k-16] + 20*pb.h[k] + 20*pb.h[k+16] - 5*pb.h[k+32] + pb.h[k+48]
		return int32(clip((v+512)>>10, hi))
	}
	jAtV := func(i, j int) int32 { // j from the vertical sums, for k and i
		v := tapV(i-2, j) - 5*tapV(i-1, j) + 20*tapV(i, j) + 20*tapV(i+1, j) - 5*tapV(i+2, j) + tapV(i+3, j)
		return int32(clip((v+512)>>10, hi))
	}
	for j := 0; j < h; j++ {
		row := dst[j*stride : j*stride+w]
		for i := range row {
			var v int32
			switch xf<<2 | yf {
			case 0<<2 | 1:
				v = (g(i, j) + half(tapV(i, j)) + 1) >> 1
			case 0<<2 | 2:
				v = half(tapV(i, j))
			case 0<<2 | 3:
				v = (g(i, j+1) + half(tapV(i, j)) + 1) >> 1
			case 1 << 2: // (1, 0)
				v = (g(i, j) + half(tapH(i, j)) + 1) >> 1
			case 2 << 2: // (2, 0)
				v = half(tapH(i, j))
			case 3 << 2: // (3, 0)
				v = (g(i+1, j) + half(tapH(i, j)) + 1) >> 1
			case 1<<2 | 1:
				v = (half(tapH(i, j)) + half(tapV(i, j)) + 1) >> 1
			case 3<<2 | 1:
				v = (half(tapH(i, j)) + half(tapV(i+1, j)) + 1) >> 1
			case 1<<2 | 3:
				v = (half(tapV(i, j)) + half(tapH(i, j+1)) + 1) >> 1
			case 3<<2 | 3:
				v = (half(tapV(i+1, j)) + half(tapH(i, j+1)) + 1) >> 1
			case 2<<2 | 2:
				v = jAt(i, j)
			case 2<<2 | 1:
				v = (half(tapH(i, j)) + jAt(i, j) + 1) >> 1
			case 2<<2 | 3:
				v = (jAt(i, j) + half(tapH(i, j+1)) + 1) >> 1
			case 1<<2 | 2:
				v = (half(tapV(i, j)) + jAtV(i, j) + 1) >> 1
			case 3<<2 | 2:
				v = (jAtV(i, j) + half(tapV(i+1, j)) + 1) >> 1
			}
			row[i] = uint16(v)
		}
	}
}

// chromaBlock predicts the w by h chroma block whose top left is (x, y)
// in ref, displaced by (mvx, mvy) in eighth samples, into dst, rows stride
// apart (8.4.2.2.2).
func (pb *predBuf) chromaBlock(dst []uint16, stride int, ref *refpic.Plane[uint16], x, y, w, h, mvx, mvy int) {
	xi, yi := x+mvx>>3, y+mvy>>3
	xf, yf := int32(mvx&7), int32(mvy&7)
	if xf == 0 && yf == 0 {
		ref.Block(dst, stride, xi, yi, w, h)
		return
	}
	const bs = 9
	ref.Block(pb.ref[:], bs, xi, yi, w+1, h+1)
	r := &pb.ref
	a, b, c, d := (8-xf)*(8-yf), xf*(8-yf), (8-xf)*yf, xf*yf
	for j := 0; j < h; j++ {
		row := dst[j*stride : j*stride+w]
		k := j * bs
		for i := range row {
			row[i] = uint16((a*int32(r[k+i]) + b*int32(r[k+i+1]) + c*int32(r[k+i+bs]) + d*int32(r[k+i+bs+1]) + 32) >> 6)
		}
	}
}

// interResidual adds the residual of inter macroblock m to its prediction
// (8.5), with the inter scaling lists: of luma, and of Cb and Cr, coded
// like luma in 4:4:4 or as chroma otherwise.
func (s *sliceDecoder) interResidual(addr int, m *mbInfo) {
	p := s.p
	off, pitch := p.lumaPos(addr)
	byp := s.bypass(m)
	for c := 0; c < p.comps; c++ {
		qp := s.compQP(m, c)
		y, hi := p.plane(c)
		if m.t8x8 {
			ls := &s.sc.l8[2*c+1][qp%6]
			for b8 := 0; b8 < 4; b8++ {
				o := off + b8>>1*8*pitch + b8&1*8
				switch {
				case s.coded[c]>>b8&1 == 0:
				case byp:
					bypassAdd(y, o, pitch, s.coef8[c][b8][:], 8, 8, dpcmNone, hi)
				default:
					scale8(&s.coef8[c][b8], ls, qp)
					idct8Add(y, o, pitch, &s.coef8[c][b8], hi)
				}
			}
			continue
		}
		ls := &s.sc.l4[3+c][qp%6]
		for blk := 0; blk < 16; blk++ {
			o := off + blkY[blk]*pitch + blkX[blk]
			switch {
			case s.coded[c]>>(4+blk)&1 == 0:
			case byp:
				bypassAdd(y, o, pitch, s.coef[c][blk][:], 4, 4, dpcmNone, hi)
			default:
				scale4(&s.coef[c][blk], ls, qp, false)
				idct4Add(y, o, pitch, &s.coef[c][blk], hi)
			}
		}
	}
	if p.chroma {
		s.chromaResidual(addr, m, 4)
	}
}

// chromaResidual adds the chroma residual of macroblock m to its
// prediction, with the scaling lists list and list+1 for Cb and Cr: 1 for
// intra, 4 for inter.
func (s *sliceDecoder) chromaResidual(addr int, m *mbInfo, list int) {
	p := s.p
	coff, cpitch := p.chromaPos(addr)
	if s.bypass(m) {
		// The DC levels are those of each block as they are (8.5.11.1),
		// and intra chroma predicted horizontally or vertically has the
		// DPCM of 8.5.15 over the whole macroblock.
		dpcm := dpcmNone
		if list == 1 && m.chromaPred == 1 {
			dpcm = dpcmHorizontal
		} else if list == 1 && m.chromaPred == 2 {
			dpcm = dpcmVertical
		}
		for c := 1; c < 3; c++ {
			plane, _ := p.plane(c)
			var r [8 * 16]int32
			for b := 0; b < p.cblk; b++ {
				d := &s.coef[c][b]
				d[0] = s.dc[c][b]
				for i, v := range d {
					r[(b>>1*4+i>>2)*8+b&1*4+i&3] = v
				}
				*d = [16]int32{}
			}
			s.dc[c] = [16]int32{}
			bypassAdd(plane, coff, cpitch, r[:], 8, p.mbHC, dpcm, p.maxC)
		}
		return
	}
	for c := 0; c < 2; c++ {
		plane, _ := p.plane(1 + c)
		qpc := s.compQP(m, 1+c)
		ls := &s.sc.l4[list+c][qpc%6]
		if s.dcCoded>>(1+c)&1 == 1 {
			if p.cblk == 8 {
				chromaDC422((*[8]int32)(s.dc[1+c][:8]), s.sc.l4[list+c][(qpc+3)%6][0], qpc+3)
			} else {
				chromaDC((*[4]int32)(s.dc[1+c][:4]), ls[0], qpc)
			}
		}
		for b := 0; b < p.cblk; b++ {
			dc := s.dc[1+c][b]
			if s.coded[1+c]>>(4+b)&1 == 0 && dc == 0 {
				continue
			}
			d := &s.coef[1+c][b]
			scale4(d, ls, qpc, true)
			d[0] = dc
			idct4Add(plane, coff+(b>>1)*4*cpitch+(b&1)*4, cpitch, d, p.maxC)
		}
		s.dc[1+c] = [16]int32{}
	}
}
