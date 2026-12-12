package h264

// edge holds the samples around a block for intra prediction: top[0] is
// p[-1,-1] and top[1+x] is p[x,-1]; left[y] is p[-1,y].
type edge struct {
	top                   [33]int32
	left                  [16]int32
	hasTop, hasLeft       bool
	hasTopLeft, hasTopRgt bool
	// hi is the largest sample, (1 << BitDepth) - 1.
	hi int32
	// leftHalf tells the chroma DC prediction of each half that its left
	// samples are there when hasLeft is not set for all of them.
	leftHalf [2]bool
}

// load reads the samples around the w by h block at off of plane, rows
// pitch apart; tr is how many samples right of the block the top row
// takes when they are available.
func (e *edge) load(plane []uint16, off, pitch, w, h, tr int) {
	if e.hasTop {
		row := off - pitch
		for x := 0; x < w; x++ {
			e.top[1+x] = int32(plane[row+x])
		}
		if e.hasTopRgt {
			for x := w; x < w+tr; x++ {
				e.top[1+x] = int32(plane[row+x])
			}
		} else {
			for x := w; x < w+tr; x++ {
				e.top[1+x] = e.top[w]
			}
		}
	}
	if e.hasTopLeft {
		e.top[0] = int32(plane[off-pitch-1])
	}
	if e.hasLeft || e.leftHalf[0] || e.leftHalf[1] {
		for y := 0; y < h; y++ {
			e.left[y] = int32(plane[off+y*pitch-1])
		}
	}
}

// pred4x4 predicts a 4x4 luma block with Intra4x4PredMode mode (8.3.1.2).
func pred4x4(dst []uint16, off, pitch, mode int, e *edge) {
	t := e.top[1:]
	l := e.left[:]
	tl := e.top[0]
	// p(x, y) for x or y of -1.
	P := func(x, y int) int32 {
		if y < 0 {
			if x < 0 {
				return tl
			}
			return t[x]
		}
		return l[y]
	}
	set := func(x, y int, v int32) { dst[off+y*pitch+x] = uint16(v) }
	switch mode {
	case 0: // Vertical
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				set(x, y, t[x])
			}
		}
	case 1: // Horizontal
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				set(x, y, l[y])
			}
		}
	case 2: // DC
		var v int32
		switch {
		case e.hasTop && e.hasLeft:
			v = (t[0] + t[1] + t[2] + t[3] + l[0] + l[1] + l[2] + l[3] + 4) >> 3
		case e.hasLeft:
			v = (l[0] + l[1] + l[2] + l[3] + 2) >> 2
		case e.hasTop:
			v = (t[0] + t[1] + t[2] + t[3] + 2) >> 2
		default:
			v = (e.hi + 1) >> 1
		}
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				set(x, y, v)
			}
		}
	case 3: // Diagonal_Down_Left
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				if x == 3 && y == 3 {
					set(x, y, (t[6]+3*t[7]+2)>>2)
				} else {
					set(x, y, (t[x+y]+2*t[x+y+1]+t[x+y+2]+2)>>2)
				}
			}
		}
	case 4: // Diagonal_Down_Right
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				switch {
				case x > y:
					set(x, y, (P(x-y-2, -1)+2*P(x-y-1, -1)+P(x-y, -1)+2)>>2)
				case x < y:
					set(x, y, (P(-1, y-x-2)+2*P(-1, y-x-1)+P(-1, y-x)+2)>>2)
				default:
					set(x, y, (P(0, -1)+2*tl+P(-1, 0)+2)>>2)
				}
			}
		}
	case 5: // Vertical_Right
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				z := 2*x - y
				switch {
				case z >= 0 && z&1 == 0:
					set(x, y, (P(x-y>>1-1, -1)+P(x-y>>1, -1)+1)>>1)
				case z >= 0:
					set(x, y, (P(x-y>>1-2, -1)+2*P(x-y>>1-1, -1)+P(x-y>>1, -1)+2)>>2)
				case z == -1:
					set(x, y, (P(-1, 0)+2*tl+P(0, -1)+2)>>2)
				default:
					set(x, y, (P(-1, y-1)+2*P(-1, y-2)+P(-1, y-3)+2)>>2)
				}
			}
		}
	case 6: // Horizontal_Down
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				z := 2*y - x
				switch {
				case z >= 0 && z&1 == 0:
					set(x, y, (P(-1, y-x>>1-1)+P(-1, y-x>>1)+1)>>1)
				case z >= 0:
					set(x, y, (P(-1, y-x>>1-2)+2*P(-1, y-x>>1-1)+P(-1, y-x>>1)+2)>>2)
				case z == -1:
					set(x, y, (P(-1, 0)+2*tl+P(0, -1)+2)>>2)
				default:
					set(x, y, (P(x-1, -1)+2*P(x-2, -1)+P(x-3, -1)+2)>>2)
				}
			}
		}
	case 7: // Vertical_Left
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				i := x + y>>1
				if y&1 == 0 {
					set(x, y, (t[i]+t[i+1]+1)>>1)
				} else {
					set(x, y, (t[i]+2*t[i+1]+t[i+2]+2)>>2)
				}
			}
		}
	case 8: // Horizontal_Up
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				z := x + 2*y
				i := y + x>>1
				switch {
				case z > 5:
					set(x, y, l[3])
				case z == 5:
					set(x, y, (l[2]+3*l[3]+2)>>2)
				case z&1 == 0:
					set(x, y, (l[i]+l[i+1]+1)>>1)
				default:
					set(x, y, (l[i]+2*l[i+1]+l[i+2]+2)>>2)
				}
			}
		}
	}
}

// pred8x8 predicts an 8x8 luma block with Intra8x8PredMode mode, after
// filtering the reference samples (8.3.2.2).
func pred8x8(dst []uint16, off, pitch, mode int, e *edge) {
	// The filtered samples p'.
	var t [17]int32 // t[0] is p'[-1,-1], t[1+x] is p'[x,-1]
	var l [8]int32
	pt := e.top[1:]
	if e.hasTop {
		if e.hasTopLeft {
			t[1] = (e.top[0] + 2*pt[0] + pt[1] + 2) >> 2
		} else {
			t[1] = (3*pt[0] + pt[1] + 2) >> 2
		}
		for x := 1; x < 15; x++ {
			t[1+x] = (pt[x-1] + 2*pt[x] + pt[x+1] + 2) >> 2
		}
		t[16] = (pt[14] + 3*pt[15] + 2) >> 2
	}
	if e.hasTopLeft {
		switch {
		case e.hasTop && e.hasLeft:
			t[0] = (pt[0] + 2*e.top[0] + e.left[0] + 2) >> 2
		case e.hasTop:
			t[0] = (3*e.top[0] + pt[0] + 2) >> 2
		case e.hasLeft:
			t[0] = (3*e.top[0] + e.left[0] + 2) >> 2
		default:
			t[0] = e.top[0]
		}
	}
	if e.hasLeft {
		if e.hasTopLeft {
			l[0] = (e.top[0] + 2*e.left[0] + e.left[1] + 2) >> 2
		} else {
			l[0] = (3*e.left[0] + e.left[1] + 2) >> 2
		}
		for y := 1; y < 7; y++ {
			l[y] = (e.left[y-1] + 2*e.left[y] + e.left[y+1] + 2) >> 2
		}
		l[7] = (e.left[6] + 3*e.left[7] + 2) >> 2
	}
	T := t[1:]
	tl := t[0]
	P := func(x, y int) int32 {
		if y < 0 {
			if x < 0 {
				return tl
			}
			return T[x]
		}
		return l[y]
	}
	set := func(x, y int, v int32) { dst[off+y*pitch+x] = uint16(v) }
	switch mode {
	case 0:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				set(x, y, T[x])
			}
		}
	case 1:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				set(x, y, l[y])
			}
		}
	case 2:
		var v int32
		var st, sl int32
		for i := 0; i < 8; i++ {
			st += T[i]
			sl += l[i]
		}
		switch {
		case e.hasTop && e.hasLeft:
			v = (st + sl + 8) >> 4
		case e.hasLeft:
			v = (sl + 4) >> 3
		case e.hasTop:
			v = (st + 4) >> 3
		default:
			v = (e.hi + 1) >> 1
		}
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				set(x, y, v)
			}
		}
	case 3:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				if x == 7 && y == 7 {
					set(x, y, (T[14]+3*T[15]+2)>>2)
				} else {
					set(x, y, (T[x+y]+2*T[x+y+1]+T[x+y+2]+2)>>2)
				}
			}
		}
	case 4:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				switch {
				case x > y:
					set(x, y, (P(x-y-2, -1)+2*P(x-y-1, -1)+P(x-y, -1)+2)>>2)
				case x < y:
					set(x, y, (P(-1, y-x-2)+2*P(-1, y-x-1)+P(-1, y-x)+2)>>2)
				default:
					set(x, y, (P(0, -1)+2*tl+P(-1, 0)+2)>>2)
				}
			}
		}
	case 5:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				z := 2*x - y
				switch {
				case z >= 0 && z&1 == 0:
					set(x, y, (P(x-y>>1-1, -1)+P(x-y>>1, -1)+1)>>1)
				case z >= 0:
					set(x, y, (P(x-y>>1-2, -1)+2*P(x-y>>1-1, -1)+P(x-y>>1, -1)+2)>>2)
				case z == -1:
					set(x, y, (P(-1, 0)+2*tl+P(0, -1)+2)>>2)
				default:
					set(x, y, (P(-1, y-2*x-1)+2*P(-1, y-2*x-2)+P(-1, y-2*x-3)+2)>>2)
				}
			}
		}
	case 6:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				z := 2*y - x
				switch {
				case z >= 0 && z&1 == 0:
					set(x, y, (P(-1, y-x>>1-1)+P(-1, y-x>>1)+1)>>1)
				case z >= 0:
					set(x, y, (P(-1, y-x>>1-2)+2*P(-1, y-x>>1-1)+P(-1, y-x>>1)+2)>>2)
				case z == -1:
					set(x, y, (P(-1, 0)+2*tl+P(0, -1)+2)>>2)
				default:
					set(x, y, (P(x-2*y-1, -1)+2*P(x-2*y-2, -1)+P(x-2*y-3, -1)+2)>>2)
				}
			}
		}
	case 7:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				i := x + y>>1
				if y&1 == 0 {
					set(x, y, (T[i]+T[i+1]+1)>>1)
				} else {
					set(x, y, (T[i]+2*T[i+1]+T[i+2]+2)>>2)
				}
			}
		}
	case 8:
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				z := x + 2*y
				i := y + x>>1
				switch {
				case z > 13:
					set(x, y, l[7])
				case z == 13:
					set(x, y, (l[6]+3*l[7]+2)>>2)
				case z&1 == 0:
					set(x, y, (l[i]+l[i+1]+1)>>1)
				default:
					set(x, y, (l[i]+2*l[i+1]+l[i+2]+2)>>2)
				}
			}
		}
	}
}

// predPlane predicts a w by h block with the plane mode: 16x16 luma
// (8.3.3.4), or the chroma of 4:2:0 (8x8) or 4:2:2 (8x16) (8.3.4.4,
// where xCF and yCF are w/2 - 4 and h/2 - 4).
func predPlane(dst []uint16, off, pitch, w, h int, e *edge) {
	t, l, tl := e.top[1:], e.left[:], e.top[0]
	P := func(x, y int) int32 {
		if y < 0 {
			if x < 0 {
				return tl
			}
			return t[x]
		}
		if x < 0 && y >= 0 {
			return l[y]
		}
		return 0
	}
	hw, hh := w/2, h/2
	var H, V int32
	for i := 0; i < hw; i++ {
		H += int32(i+1) * (P(hw+i, -1) - P(hw-2-i, -1))
	}
	for i := 0; i < hh; i++ {
		V += int32(i+1) * (P(-1, hh+i) - P(-1, hh-2-i))
	}
	a := 16 * (l[h-1] + t[w-1])
	// The factor is 5 across 16 samples, 34 across 8.
	factor := func(n int) int32 {
		if n == 16 {
			return 5
		}
		return 34
	}
	b, c := (factor(w)*H+32)>>6, (factor(h)*V+32)>>6
	mx, my := int32(hw-1), int32(hh-1)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst[off+y*pitch+x] = clip((a+b*(int32(x)-mx)+c*(int32(y)-my)+16)>>5, e.hi)
		}
	}
}

// pred16x16 predicts a 16x16 luma block with Intra16x16PredMode mode.
func pred16x16(dst []uint16, off, pitch, mode int, e *edge) {
	t, l := e.top[1:], e.left[:]
	fill := func(f func(x, y int) int32) {
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				dst[off+y*pitch+x] = uint16(f(x, y))
			}
		}
	}
	switch mode {
	case 0:
		fill(func(x, _ int) int32 { return t[x] })
	case 1:
		fill(func(_, y int) int32 { return l[y] })
	case 2:
		var st, sl int32
		for i := 0; i < 16; i++ {
			st += t[i]
			sl += l[i]
		}
		v := (e.hi + 1) >> 1
		switch {
		case e.hasTop && e.hasLeft:
			v = (st + sl + 16) >> 5
		case e.hasLeft:
			v = (sl + 8) >> 4
		case e.hasTop:
			v = (st + 8) >> 4
		}
		fill(func(_, _ int) int32 { return v })
	case 3:
		predPlane(dst, off, pitch, 16, 16, e)
	}
}

// predChroma predicts the chroma block of 4:2:0 (8x8) or 4:2:2 (8x16, h
// 16) with intra_chroma_pred_mode mode (8.3.4).
func predChroma(dst []uint16, off, pitch, mode, h int, e *edge) {
	t, l := e.top[1:], e.left[:]
	switch mode {
	case 0: // DC, for each 4x4 block (8.3.4.1 to 8.3.4.3)
		for by := 0; by < h/4; by++ {
			for bx := 0; bx < 2; bx++ {
				var st, sl int32
				for i := 0; i < 4; i++ {
					st += t[4*bx+i]
					sl += l[4*by+i]
				}
				v := (e.hi + 1) >> 1
				top, left := e.hasTop, e.hasLeft || e.leftHalf[8*by/h]
				switch {
				case (bx == 0) == (by == 0) && top && left:
					v = (st + sl + 4) >> 3
				case (bx == 0) == (by == 0) && left, bx == 0 && left:
					v = (sl + 2) >> 2
				case (bx == 0) == (by == 0) && top, by == 0 && top:
					v = (st + 2) >> 2
				case by == 0 && left:
					v = (sl + 2) >> 2
				case bx == 0 && top:
					v = (st + 2) >> 2
				}
				for y := 0; y < 4; y++ {
					for x := 0; x < 4; x++ {
						dst[off+(4*by+y)*pitch+4*bx+x] = uint16(v)
					}
				}
			}
		}
	case 1: // Horizontal
		for y := 0; y < h; y++ {
			for x := 0; x < 8; x++ {
				dst[off+y*pitch+x] = uint16(l[y])
			}
		}
	case 2: // Vertical
		for y := 0; y < h; y++ {
			for x := 0; x < 8; x++ {
				dst[off+y*pitch+x] = uint16(t[x])
			}
		}
	case 3:
		predPlane(dst, off, pitch, 8, h, e)
	}
}
