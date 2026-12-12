package hevc

import "github.com/amrshadid/go-dicom/internal/refpic"

// lumaFilter is fL of Table 8-11: the 8-tap filter of the quarter, half
// and three-quarter sample positions.
var lumaFilter = [4][8]int32{
	{},
	{-1, 4, -10, 58, 17, -5, 1, 0},
	{-1, 4, -11, 40, 40, -11, 4, -1},
	{0, 1, -5, 17, 58, -10, 4, -1},
}

// chromaFilter is fC of Table 8-12: the 4-tap filter of the eighth sample
// positions.
var chromaFilter = [8][4]int32{
	{},
	{-2, 58, 10, -2},
	{-4, 54, 16, -2},
	{-6, 46, 28, -4},
	{-4, 36, 36, -4},
	{-4, 28, 46, -6},
	{-2, 16, 54, -4},
	{-2, 10, 58, -2},
}

// predSample is the type of the intermediate samples of inter
// prediction: int16 holds them for bit depths up to 12, where they have
// 14 bits; int32 above, where they have the bit depth plus 2 (shift1 and
// shift3 of 8.5.3.3.3.1).
type predSample interface{ int16 | int32 }

// deepFrom is the least bit depth predicted with int32 intermediates; a
// test lowers it to check that path against the int16 one.
var deepFrom = 13

// predictInter predicts the samples of the prediction block at (xPb, yPb),
// w by h luma samples, from the reference pictures m names (8.5.3.3), and
// writes them to the picture.
func (s *sliceDec) predictInter(xPb, yPb, w, h int, m *puInfo) {
	p := s.p
	comps := 1
	if p.chroma {
		comps = 3
	}
	for c := range comps {
		x0, y0, bw, bh := xPb, yPb, w, h
		if c > 0 {
			x0, y0, bw, bh = xPb>>p.sw, yPb>>p.sh, w>>p.sw, h>>p.sh
		}
		if p.depth(c) >= deepFrom {
			if s.deep == nil {
				s.deep = new(deepScratch)
			}
			predictComponent(s, s.deep.pred[0][:bw*bh], s.deep.pred[1][:bw*bh], s.deep.tmp[:], c, x0, y0, bw, bh, m)
			continue
		}
		predictComponent(s, s.inter.pred[0][:bw*bh], s.inter.pred[1][:bw*bh], s.inter.tmp[:], c, x0, y0, bw, bh, m)
	}
}

// predictComponent predicts the bw by bh block of component c at (x0, y0)
// into p0 and p1, one for each list m uses, and weights them into the
// picture.
func predictComponent[T predSample](s *sliceDec, p0, p1, tmp []T, c, x0, y0, bw, bh int, m *puInfo) {
	p := s.p
	bd := p.depth(c)
	pred := [2][]T{p0, p1}
	for l := range 2 {
		if m.ref[l] < 0 {
			continue
		}
		ref := s.refs.pic[l][m.ref[l]].pic
		mv := m.mv[l]
		if c == 0 {
			lumaSamples(pred[l], tmp, s.inter.src[:], &ref.Y, x0+int(mv.X>>2), y0+int(mv.Y>>2),
				int(mv.X&3), int(mv.Y&3), bw, bh, bd)
			continue
		}
		plane := &ref.Cb
		if c == 2 {
			plane = &ref.Cr
		}
		// The vector in eighths of a chroma sample (8-228, 8-229).
		mx, my := int(mv.X)<<(1-p.sw), int(mv.Y)<<(1-p.sh)
		chromaSamples(pred[l], tmp, s.inter.src[:], plane, x0+mx>>3, y0+my>>3, mx&7, my&7, bw, bh, bd)
	}
	weighted(s, p0, p1, c, x0, y0, bw, bh, m)
}

// interShifts are shift1 and shift3 of 8.5.3.3.3.1 for bit depth bd:
// Min(4, BitDepth - 8) and Max(2, 14 - BitDepth).
func interShifts(bd int) (shift1, shift3 uint) {
	return uint(min(4, bd-8)), uint(max(2, 14-bd))
}

// lumaSamples is the luma sample interpolation process (8.5.3.3.3.1): the
// w by h samples at full-sample position (xInt, yInt) and fraction
// (xFrac, yFrac) of ref, with src and tmp to work in.
func lumaSamples[T predSample](dst, tmp []T, src []uint16, ref *refpic.Plane[uint16], xInt, yInt, xFrac, yFrac, w, h, bd int) {
	shift1, shift3 := interShifts(bd)
	if xFrac == 0 && yFrac == 0 {
		ref.Block(src, w, xInt, yInt, w, h)
		for i, v := range src[:w*h] {
			dst[i] = T(v) << shift3
		}
		return
	}
	sw := w + 7
	ref.Block(src, sw, xInt-3, yInt-3, sw, h+7)
	fx, fy := &lumaFilter[xFrac], &lumaFilter[yFrac]
	switch {
	case yFrac == 0:
		for y := range h {
			row := src[(y+3)*sw:]
			for x := range w {
				r := row[x : x+8]
				v := fx[0]*int32(r[0]) + fx[1]*int32(r[1]) + fx[2]*int32(r[2]) + fx[3]*int32(r[3]) +
					fx[4]*int32(r[4]) + fx[5]*int32(r[5]) + fx[6]*int32(r[6]) + fx[7]*int32(r[7])
				dst[y*w+x] = T(v >> shift1)
			}
		}
	case xFrac == 0:
		for y := range h {
			for x := range w {
				var v int32
				for k := range 8 {
					v += fy[k] * int32(src[(y+k)*sw+x+3])
				}
				dst[y*w+x] = T(v >> shift1)
			}
		}
	default:
		for y := range h + 7 {
			row := src[y*sw:]
			for x := range w {
				r := row[x : x+8]
				v := fx[0]*int32(r[0]) + fx[1]*int32(r[1]) + fx[2]*int32(r[2]) + fx[3]*int32(r[3]) +
					fx[4]*int32(r[4]) + fx[5]*int32(r[5]) + fx[6]*int32(r[6]) + fx[7]*int32(r[7])
				tmp[y*w+x] = T(v >> shift1)
			}
		}
		for y := range h {
			for x := range w {
				var v int32
				for k := range 8 {
					v += fy[k] * int32(tmp[(y+k)*w+x])
				}
				dst[y*w+x] = T(v >> 6)
			}
		}
	}
}

// chromaSamples is the chroma sample interpolation process (8.5.3.3.3.2),
// the fraction in eighths of a chroma sample.
func chromaSamples[T predSample](dst, tmp []T, src []uint16, ref *refpic.Plane[uint16], xInt, yInt, xFrac, yFrac, w, h, bd int) {
	shift1, shift3 := interShifts(bd)
	if xFrac == 0 && yFrac == 0 {
		ref.Block(src, w, xInt, yInt, w, h)
		for i, v := range src[:w*h] {
			dst[i] = T(v) << shift3
		}
		return
	}
	sw := w + 3
	ref.Block(src, sw, xInt-1, yInt-1, sw, h+3)
	fx, fy := &chromaFilter[xFrac], &chromaFilter[yFrac]
	switch {
	case yFrac == 0:
		for y := range h {
			row := src[(y+1)*sw:]
			for x := range w {
				r := row[x : x+4]
				v := fx[0]*int32(r[0]) + fx[1]*int32(r[1]) + fx[2]*int32(r[2]) + fx[3]*int32(r[3])
				dst[y*w+x] = T(v >> shift1)
			}
		}
	case xFrac == 0:
		for y := range h {
			for x := range w {
				v := fy[0]*int32(src[y*sw+x+1]) + fy[1]*int32(src[(y+1)*sw+x+1]) +
					fy[2]*int32(src[(y+2)*sw+x+1]) + fy[3]*int32(src[(y+3)*sw+x+1])
				dst[y*w+x] = T(v >> shift1)
			}
		}
	default:
		for y := range h + 3 {
			row := src[y*sw:]
			for x := range w {
				r := row[x : x+4]
				v := fx[0]*int32(r[0]) + fx[1]*int32(r[1]) + fx[2]*int32(r[2]) + fx[3]*int32(r[3])
				tmp[y*w+x] = T(v >> shift1)
			}
		}
		for y := range h {
			for x := range w {
				v := fy[0]*int32(tmp[y*w+x]) + fy[1]*int32(tmp[(y+1)*w+x]) + fy[2]*int32(tmp[(y+2)*w+x]) +
					fy[3]*int32(tmp[(y+3)*w+x])
				dst[y*w+x] = T(v >> 6)
			}
		}
	}
}

// weighted is the weighted sample prediction process (8.5.3.3.4): it
// writes the w by h samples of component c at (x0, y0) from the
// predictions p0 and p1 of the lists m uses, by the default weights or the
// explicit ones of pred_weight_table().
func weighted[T predSample](s *sliceDec, p0, p1 []T, c, x0, y0, w, h int, m *puInfo) {
	p := s.p
	plane, stride := p.plane(c)
	bd := p.depth(c)
	maxV := int32(1)<<bd - 1
	out := plane[y0*stride+x0:]
	bi := m.ref[0] >= 0 && m.ref[1] >= 0
	_, shift1 := interShifts(bd) // shift1 of 8.5.3.3.4.2 and 8.5.3.3.4.3
	if wt := s.h.Weights; wt != nil {
		var w0, w1, o0, o1 int32
		log2WD := int(shift1)
		if c == 0 {
			log2WD += wt.LumaLog2Denom
		} else {
			log2WD += wt.ChromaLog2Denom
		}
		// The offsets are in units of the bit depth with
		// high_precision_offsets_enabled_flag, of 8 bits otherwise (7-56).
		up := bd - 8
		if p.sps.HighPrecisionOffsets {
			up = 0
		}
		get := func(l int) (int32, int32) {
			r := m.ref[l]
			if c == 0 {
				return int32(wt.LumaWeight[l][r]), int32(wt.LumaOffset[l][r] << up)
			}
			return int32(wt.ChromaWeight[l][r][c-1]), int32(wt.ChromaOffset[l][r][c-1] << up)
		}
		switch {
		case bi:
			w0, o0 = get(0)
			w1, o1 = get(1)
			for y := range h {
				for x := range w {
					i := y*w + x
					v := (int32(p0[i])*w0 + int32(p1[i])*w1 + (o0+o1+1)<<log2WD) >> (log2WD + 1)
					out[y*stride+x] = uint16(clip(v, maxV))
				}
			}
		default:
			l, src := 0, p0
			if m.ref[0] < 0 {
				l, src = 1, p1
			}
			w0, o0 = get(l)
			for y := range h {
				for x := range w {
					v := int32(src[y*w+x]) * w0
					if log2WD >= 1 {
						v = (v + 1<<(log2WD-1)) >> log2WD
					}
					out[y*stride+x] = uint16(clip(v+o0, maxV))
				}
			}
		}
		return
	}
	if bi {
		shift := shift1 + 1
		off := int32(1) << (shift - 1)
		for y := range h {
			for x := range w {
				i := y*w + x
				out[y*stride+x] = uint16(clip((int32(p0[i])+int32(p1[i])+off)>>shift, maxV))
			}
		}
		return
	}
	src := p0
	if m.ref[0] < 0 {
		src = p1
	}
	off := int32(1) << (shift1 - 1)
	for y := range h {
		for x := range w {
			out[y*stride+x] = uint16(clip((int32(src[y*w+x])+off)>>shift1, maxV))
		}
	}
}
