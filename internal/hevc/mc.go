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
		bd := p.depth(c)
		for l := range 2 {
			if m.ref[l] < 0 {
				continue
			}
			ref := s.refs.pic[l][m.ref[l]].pic
			mv := m.mv[l]
			if c == 0 {
				s.lumaSamples(s.inter.pred[l][:bw*bh], &ref.Y, x0+int(mv.X>>2), y0+int(mv.Y>>2),
					int(mv.X&3), int(mv.Y&3), bw, bh, bd)
			} else {
				plane := &ref.Cb
				if c == 2 {
					plane = &ref.Cr
				}
				// The vector in eighths of a chroma sample (8-228, 8-229).
				mx, my := int(mv.X)<<(1-p.sw), int(mv.Y)<<(1-p.sh)
				s.chromaSamples(s.inter.pred[l][:bw*bh], plane, x0+mx>>3, y0+my>>3, mx&7, my&7, bw, bh, bd)
			}
		}
		s.weighted(c, x0, y0, bw, bh, m)
	}
}

// lumaSamples is the luma sample interpolation process (8.5.3.3.3.1): the
// w by h samples at full-sample position (xInt, yInt) and fraction
// (xFrac, yFrac) of ref, at 14 bits.
func (s *sliceDec) lumaSamples(dst []int16, ref *refpic.Plane[uint16], xInt, yInt, xFrac, yFrac, w, h, bd int) {
	shift1, shift3 := uint(min(4, bd-8)), uint(14-bd)
	src := s.inter.src[:]
	if xFrac == 0 && yFrac == 0 {
		ref.Block(src, w, xInt, yInt, w, h)
		for i, v := range src[:w*h] {
			dst[i] = int16(v) << shift3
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
				dst[y*w+x] = int16(v >> shift1)
			}
		}
	case xFrac == 0:
		for y := range h {
			for x := range w {
				var v int32
				for k := range 8 {
					v += fy[k] * int32(src[(y+k)*sw+x+3])
				}
				dst[y*w+x] = int16(v >> shift1)
			}
		}
	default:
		tmp := s.inter.tmp[:]
		for y := range h + 7 {
			row := src[y*sw:]
			for x := range w {
				r := row[x : x+8]
				v := fx[0]*int32(r[0]) + fx[1]*int32(r[1]) + fx[2]*int32(r[2]) + fx[3]*int32(r[3]) +
					fx[4]*int32(r[4]) + fx[5]*int32(r[5]) + fx[6]*int32(r[6]) + fx[7]*int32(r[7])
				tmp[y*w+x] = int16(v >> shift1)
			}
		}
		for y := range h {
			for x := range w {
				var v int32
				for k := range 8 {
					v += fy[k] * int32(tmp[(y+k)*w+x])
				}
				dst[y*w+x] = int16(v >> 6)
			}
		}
	}
}

// chromaSamples is the chroma sample interpolation process (8.5.3.3.3.2),
// the fraction in eighths of a chroma sample.
func (s *sliceDec) chromaSamples(dst []int16, ref *refpic.Plane[uint16], xInt, yInt, xFrac, yFrac, w, h, bd int) {
	shift1, shift3 := uint(min(4, bd-8)), uint(14-bd)
	src := s.inter.src[:]
	if xFrac == 0 && yFrac == 0 {
		ref.Block(src, w, xInt, yInt, w, h)
		for i, v := range src[:w*h] {
			dst[i] = int16(v) << shift3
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
				dst[y*w+x] = int16(v >> shift1)
			}
		}
	case xFrac == 0:
		for y := range h {
			for x := range w {
				v := fy[0]*int32(src[y*sw+x+1]) + fy[1]*int32(src[(y+1)*sw+x+1]) +
					fy[2]*int32(src[(y+2)*sw+x+1]) + fy[3]*int32(src[(y+3)*sw+x+1])
				dst[y*w+x] = int16(v >> shift1)
			}
		}
	default:
		tmp := s.inter.tmp[:]
		for y := range h + 3 {
			row := src[y*sw:]
			for x := range w {
				r := row[x : x+4]
				v := fx[0]*int32(r[0]) + fx[1]*int32(r[1]) + fx[2]*int32(r[2]) + fx[3]*int32(r[3])
				tmp[y*w+x] = int16(v >> shift1)
			}
		}
		for y := range h {
			for x := range w {
				v := fy[0]*int32(tmp[y*w+x]) + fy[1]*int32(tmp[(y+1)*w+x]) + fy[2]*int32(tmp[(y+2)*w+x]) +
					fy[3]*int32(tmp[(y+3)*w+x])
				dst[y*w+x] = int16(v >> 6)
			}
		}
	}
}

// weighted is the weighted sample prediction process (8.5.3.3.4): it
// writes the w by h samples of component c at (x0, y0) from the
// predictions of the lists m uses, by the default weights or the explicit
// ones of pred_weight_table().
func (s *sliceDec) weighted(c, x0, y0, w, h int, m *puInfo) {
	p := s.p
	plane, stride := p.plane(c)
	bd := p.depth(c)
	maxV := int32(1)<<bd - 1
	out := plane[y0*stride+x0:]
	p0, p1 := s.inter.pred[0][:w*h], s.inter.pred[1][:w*h]
	bi := m.ref[0] >= 0 && m.ref[1] >= 0
	if wt := s.h.Weights; wt != nil {
		var w0, w1, o0, o1 int32
		log2WD := 14 - bd
		if c == 0 {
			log2WD += wt.LumaLog2Denom
		} else {
			log2WD += wt.ChromaLog2Denom
		}
		get := func(l int) (int32, int32) {
			r := m.ref[l]
			if c == 0 {
				return int32(wt.LumaWeight[l][r]), int32(wt.LumaOffset[l][r] << (bd - 8))
			}
			return int32(wt.ChromaWeight[l][r][c-1]), int32(wt.ChromaOffset[l][r][c-1] << (bd - 8))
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
		shift := 15 - bd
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
	shift := 14 - bd
	off := int32(1) << (shift - 1)
	for y := range h {
		for x := range w {
			out[y*stride+x] = uint16(clip((int32(src[y*w+x])+off)>>shift, maxV))
		}
	}
}
