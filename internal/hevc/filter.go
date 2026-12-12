package hevc

import "github.com/amrshadid/go-dicom/internal/refpic"

// deblock is the deblocking filter process (8.7.2): every vertical edge of
// the picture, then every horizontal one.
func (p *picture) deblock() {
	bs := p.bsBuf[:0]
	for _, dir := range [2]bool{true, false} {
		edges := p.edgeH
		if dir {
			edges = p.edgeV
		}
		// The boundary strength of every four samples of edge on the 8x8
		// grid, before any is filtered.
		bs = resize(bs, p.w4*p.h4)
		for y := 0; y < p.h; y += 4 {
			for x := 0; x < p.w; x += 4 {
				i := p.at4(x, y)
				bs[i] = 0
				if dir && x%8 != 0 || !dir && y%8 != 0 || edges[i] == 0 {
					continue
				}
				px, py := x, y-1
				if dir {
					px, py = x-1, y
				}
				bs[i] = p.strength(i, p.at4(px, py), edges[i]&edgeTransform != 0)
			}
		}
		// Luma: the 8x8 grid, four samples of edge at a time.
		for y := 0; y < p.h; y += 4 {
			for x := 0; x < p.w; x += 4 {
				if b := bs[p.at4(x, y)]; b != 0 {
					p.lumaEdge(x, y, dir, int(b))
				}
			}
		}
		if !p.chroma {
			continue
		}
		// Chroma: the 8x8 grid of chroma samples, an edge four chroma
		// samples long taking the bS of the luma edge it starts at; only
		// an edge of bS 2 is filtered (8.7.2.5.5).
		for yc := 0; yc < p.h>>p.sh; yc += 4 {
			for xc := 0; xc < p.w>>p.sw; xc += 4 {
				if dir && xc%8 != 0 || !dir && yc%8 != 0 || bs[p.at4(xc<<p.sw, yc<<p.sh)] != 2 {
					continue
				}
				p.chromaEdge(xc, yc, dir)
			}
		}
	}
	p.bsBuf = bs
}

// strength is the boundary strength bS of the edge between the 4x4 blocks
// q and p (8.7.2.4); transform tells whether it is a transform block edge.
func (p *picture) strength(q, pp int, transform bool) uint8 {
	if p.intra[q] || p.intra[pp] {
		return 2
	}
	if transform && (p.cbfY[q] || p.cbfY[pp]) {
		return 1
	}
	mq, mp := &p.pus[q], &p.pus[pp]
	rq, rp := p.refsOf4(q), p.refsOf4(pp)
	// The pictures each block refers to, whichever list names them.
	var picQ, picP [2]*frameBuf
	var mvQ, mvP [2]refpic.MV
	nq, np := 0, 0
	for l := range 2 {
		if r := mq.ref[l]; r >= 0 {
			picQ[nq], mvQ[nq] = rq.pic[l][r], mq.mv[l]
			nq++
		}
		if r := mp.ref[l]; r >= 0 {
			picP[np], mvP[np] = rp.pic[l][r], mp.mv[l]
			np++
		}
	}
	if nq != np {
		return 1
	}
	far := func(a, b refpic.MV) bool {
		return abs(int(a.X)-int(b.X)) >= 4 || abs(int(a.Y)-int(b.Y)) >= 4
	}
	if nq == 1 {
		if picQ[0] != picP[0] || far(mvQ[0], mvP[0]) {
			return 1
		}
		return 0
	}
	samePics := picQ[0] == picP[0] && picQ[1] == picP[1] || picQ[0] == picP[1] && picQ[1] == picP[0]
	switch {
	case !samePics:
		return 1
	case picQ[0] != picQ[1]:
		// Two different pictures: the vectors of each picture compared.
		if picQ[0] == picP[0] {
			if far(mvQ[0], mvP[0]) || far(mvQ[1], mvP[1]) {
				return 1
			}
		} else if far(mvQ[0], mvP[1]) || far(mvQ[1], mvP[0]) {
			return 1
		}
		return 0
	case (far(mvQ[0], mvP[0]) || far(mvQ[1], mvP[1])) && (far(mvQ[0], mvP[1]) || far(mvQ[1], mvP[0])):
		// The same picture twice: far whichever way they pair.
		return 1
	}
	return 0
}

// refsOf4 is the reference picture lists of the slice holding the 4x4
// block i.
func (p *picture) refsOf4(i int) *sliceRefs {
	x, y := i%p.w4<<2, i/p.w4<<2
	return p.refs[p.ctbSlice[p.ctbOf(x, y)]]
}

// offsets returns the slice_beta_offset_div2 and slice_tc_offset_div2 of
// the slice holding luma sample (x, y), times 2.
func (p *picture) offsets(x, y int) (beta, tc int) {
	h := p.slices[p.ctbSlice[p.ctbOf(x, y)]]
	return h.BetaOffset, h.TcOffset
}

// lumaEdge filters the four rows (dir: a vertical edge) or columns of a
// luma edge of strength bs whose q0 is at (x, y) (8.7.2.5.3, 8.7.2.5.6,
// 8.7.2.5.7).
func (p *picture) lumaEdge(x, y int, vertical bool, bs int) {
	f := p.frame
	stride := f.yStride
	across, along := stride, 1 // from p0 to q0, and along the edge
	px, py := x, y-1
	if vertical {
		across, along = 1, stride
		px, py = x-1, y
	}
	qpQ, qpP := int(p.qp[p.at4(x, y)]), int(p.qp[p.at4(px, py)])
	noP, noQ := p.unfiltered(p.at4(px, py)), p.unfiltered(p.at4(x, y))
	betaOff, tcOff := p.offsets(x, y)
	qpL := (qpQ + qpP + 1) >> 1
	scale := 1 << (p.bdY - 8)
	beta := betaTable[min(max(qpL+betaOff, 0), 51)] * scale
	tc := tcTable[min(max(qpL+2*(bs-1)+tcOff, 0), 53)] * scale
	s := f.y
	q0 := y*stride + x
	at := func(k, i int) int { return int(s[q0+k*along+i*across]) } // i < 0: p side
	dp0 := abs(at(0, -3) - 2*at(0, -2) + at(0, -1))
	dp3 := abs(at(3, -3) - 2*at(3, -2) + at(3, -1))
	dq0 := abs(at(0, 2) - 2*at(0, 1) + at(0, 0))
	dq3 := abs(at(3, 2) - 2*at(3, 1) + at(3, 0))
	dpq0, dpq3 := dp0+dq0, dp3+dq3
	if dpq0+dpq3 >= beta {
		return
	}
	sam := func(k, dpq int) bool {
		return 2*dpq < beta>>2 && abs(at(k, -4)-at(k, -1))+abs(at(k, 0)-at(k, 3)) < beta>>3 &&
			abs(at(k, -1)-at(k, 0)) < (5*tc+1)>>1
	}
	strong := sam(0, dpq0) && sam(3, dpq3)
	side := (beta + beta>>1) >> 3
	dEp, dEq := dp0+dp3 < side, dq0+dq3 < side
	maxV := 1<<p.bdY - 1
	set := func(k, i, v int) {
		if i < 0 && noP || i >= 0 && noQ {
			return
		}
		s[q0+k*along+i*across] = uint16(v)
	}
	for k := range 4 {
		p3, p2, p1, p0 := at(k, -4), at(k, -3), at(k, -2), at(k, -1)
		q0v, q1, q2, q3 := at(k, 0), at(k, 1), at(k, 2), at(k, 3)
		if strong {
			c := 2 * tc
			set(k, -1, clamp((p2+2*p1+2*p0+2*q0v+q1+4)>>3, p0-c, p0+c))
			set(k, -2, clamp((p2+p1+p0+q0v+2)>>2, p1-c, p1+c))
			set(k, -3, clamp((2*p3+3*p2+p1+p0+q0v+4)>>3, p2-c, p2+c))
			set(k, 0, clamp((p1+2*p0+2*q0v+2*q1+q2+4)>>3, q0v-c, q0v+c))
			set(k, 1, clamp((p0+q0v+q1+q2+2)>>2, q1-c, q1+c))
			set(k, 2, clamp((p0+q0v+q1+3*q2+2*q3+4)>>3, q2-c, q2+c))
			continue
		}
		delta := (9*(q0v-p0) - 3*(q1-p1) + 8) >> 4
		if abs(delta) >= tc*10 {
			continue
		}
		delta = clamp(delta, -tc, tc)
		set(k, -1, clamp(p0+delta, 0, maxV))
		set(k, 0, clamp(q0v-delta, 0, maxV))
		if dEp {
			d := clamp(((p2+p0+1)>>1-p1+delta)>>1, -(tc >> 1), tc>>1)
			set(k, -2, clamp(p1+d, 0, maxV))
		}
		if dEq {
			d := clamp(((q2+q0v+1)>>1-q1-delta)>>1, -(tc >> 1), tc>>1)
			set(k, 1, clamp(q1+d, 0, maxV))
		}
	}
}

// chromaEdge filters the four chroma rows or columns of an edge whose q0 is
// at chroma sample (x, y), in both chroma components (8.7.2.5.5, 8.7.2.5.8).
func (p *picture) chromaEdge(x, y int, vertical bool) {
	f := p.frame
	stride := f.cStride
	across, along := stride, 1
	lx, ly := x<<p.sw, y<<p.sh
	px, py := lx, ly-1
	if vertical {
		across, along = 1, stride
		px, py = lx-1, ly
	}
	qpQ, qpP := int(p.qp[p.at4(lx, ly)]), int(p.qp[p.at4(px, py)])
	noP, noQ := p.unfiltered(p.at4(px, py)), p.unfiltered(p.at4(lx, ly))
	_, tcOff := p.offsets(lx, ly)
	maxV := 1<<p.bdC - 1
	for c, off := range [2]int{p.pps.CbQPOffset, p.pps.CrQPOffset} {
		s := f.cb
		if c == 1 {
			s = f.cr
		}
		qpc := ((qpQ + qpP + 1) >> 1) + off
		if p.cat == 1 {
			qpc = chromaQP(qpc)
		} else {
			qpc = min(qpc, 51)
		}
		tc := tcTable[min(max(qpc+2+tcOff, 0), 53)] * (1 << (p.bdC - 8))
		q0 := y*stride + x
		for k := range 4 {
			i := q0 + k*along
			p1, p0, q0v, q1 := int(s[i-2*across]), int(s[i-across]), int(s[i]), int(s[i+across])
			delta := clamp(((q0v-p0)<<2+p1-q1+4)>>3, -tc, tc)
			if !noP {
				s[i-across] = uint16(clamp(p0+delta, 0, maxV))
			}
			if !noQ {
				s[i] = uint16(clamp(q0v-delta, 0, maxV))
			}
		}
	}
}

// clamp is Clip3(lo, hi, v).
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// saoNeighbours are hPos and vPos of Table 8-13 by SaoEoClass.
var saoNeighbours = [4][2][2]int{
	{{-1, 0}, {1, 0}},
	{{0, -1}, {0, 1}},
	{{-1, -1}, {1, 1}},
	{{1, -1}, {-1, 1}},
}

// applySAO is the sample adaptive offset process (8.7.3), reading the
// deblocked picture from a copy in src and writing the frame.
func (p *picture) applySAO(src *[3][]uint16) {
	any := false
	for rs := range p.sao {
		h := p.slices[p.ctbSlice[rs]]
		for c := range 3 {
			if p.sao[rs][c].typ != 0 && (c == 0 && h.SAOLuma || c > 0 && h.SAOChroma) {
				any = true
			}
		}
	}
	if !any {
		return
	}
	f := p.frame
	comps := 1
	if p.chroma {
		comps = 3
	}
	for c := range comps {
		plane, _ := p.plane(c)
		src[c] = append(src[c][:0], plane...)
	}
	for rs := range p.sao {
		h := p.slices[p.ctbSlice[rs]]
		var cross [3][3]bool // whether the CTB next to this one (by dy, dx) may be read
		rx, ry := rs%p.wCtb, rs/p.wCtb
		ts := p.rsToTs[rs]
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				nx, ny := rx+dx, ry+dy
				if nx < 0 || ny < 0 || nx >= p.wCtb || ny >= p.hCtb {
					continue
				}
				n := ny*p.wCtb + nx
				ok := true
				if hn := p.ctbSlice[n]; p.addrRs[hn] != p.addrRs[p.ctbSlice[rs]] {
					if p.rsToTs[n] < ts {
						ok = h.LoopFilterAcrossSlices
					} else {
						ok = p.slices[hn].LoopFilterAcrossSlices
					}
				}
				if !p.pps.LoopFilterAcrossTiles && p.tileID[p.rsToTs[n]] != p.tileID[ts] {
					ok = false
				}
				cross[dy+1][dx+1] = ok
			}
		}
		for c := range comps {
			sp := &p.sao[rs][c]
			if sp.typ == 0 || c == 0 && !h.SAOLuma || c > 0 && !h.SAOChroma {
				continue
			}
			sw, sh := 0, 0
			if c > 0 {
				sw, sh = p.sw, p.sh
			}
			plane, stride := p.plane(c)
			in := src[c]
			sizeW, sizeH := p.ctbSize>>sw, p.ctbSize>>sh
			x0, y0 := rx*sizeW, ry*sizeH
			pw, ph := p.w>>sw, p.h>>sh
			w, h := min(sizeW, pw-x0), min(sizeH, ph-y0)
			bd := p.depth(c)
			maxV := int32(1)<<bd - 1
			var band [32]uint8
			if sp.typ == 1 {
				for k := range 4 {
					band[(k+int(sp.band))&31] = uint8(k + 1)
				}
			}
			nb := saoNeighbours[sp.class]
			for y := range h {
				for x := range w {
					if p.noFilter[p.at4((x0+x)<<sw, (y0+y)<<sh)] {
						continue
					}
					i := (y0+y)*stride + x0 + x
					v := int32(in[i])
					var k uint8
					if sp.typ == 1 {
						k = band[v>>(bd-5)]
					} else {
						edge := 2
						skip := false
						for _, d := range nb {
							xn, yn := x+d[0], y+d[1]
							dx, dy := 0, 0
							if xn < 0 {
								dx = -1
							} else if xn >= sizeW {
								dx = 1
							}
							if yn < 0 {
								dy = -1
							} else if yn >= sizeH {
								dy = 1
							}
							if (dx != 0 || dy != 0) && !cross[dy+1][dx+1] || x0+xn >= pw || y0+yn >= ph {
								skip = true
								break
							}
							nv := int32(in[(y0+yn)*stride+x0+xn])
							switch {
							case v < nv:
								edge--
							case v > nv:
								edge++
							}
						}
						if skip {
							continue
						}
						k = [5]uint8{1, 2, 0, 3, 4}[edge]
					}
					if k != 0 {
						plane[i] = uint16(clip(v+int32(sp.offset[k]), maxV))
					}
				}
			}
		}
	}
	_ = f
}

// unfiltered tells whether the deblocking filter leaves the samples of 4x4
// block i as they are: those of PCM with pcm_loop_filter_disabled_flag, of
// transquant bypass, and of palette mode (8.7.2.5.7).
func (p *picture) unfiltered(i int) bool { return p.noFilter[i] || p.palette[i] }
