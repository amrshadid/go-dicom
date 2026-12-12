package h264

// clip is Clip1Y and Clip1C (5-47, 5-48): v clipped to 0..hi, hi being
// (1 << BitDepth) - 1 of the component.
func clip(v, hi int32) uint16 {
	if v < 0 {
		return 0
	}
	if v > hi {
		return uint16(hi)
	}
	return uint16(v)
}

// The directions of the residual DPCM of transform bypass (8.5.15).
const (
	dpcmNone = iota
	dpcmVertical
	dpcmHorizontal
)

// dpcmOf is the DPCM of a block predicted with Intra4x4PredMode,
// Intra8x8PredMode or Intra16x16PredMode mode: vertical for 0, horizontal
// for 1.
func dpcmOf(mode int) int {
	switch mode {
	case 0:
		return dpcmVertical
	case 1:
		return dpcmHorizontal
	}
	return dpcmNone
}

// bypassAdd adds the w by h residual r of a block in transform bypass
// (8.5.12.1 and the like: the levels as they are), rows w apart, to the
// prediction at dst[off:], rows pitch apart, clipped to 0..hi; with dpcm
// the residual is first summed down the columns or along the rows
// (8.5.15). r is cleared.
func bypassAdd(dst []uint16, off, pitch int, r []int32, w, h, dpcm int, hi int32) {
	switch dpcm {
	case dpcmVertical:
		for i := w; i < w*h; i++ {
			r[i] += r[i-w]
		}
	case dpcmHorizontal:
		for y := 0; y < h; y++ {
			for x := 1; x < w; x++ {
				r[y*w+x] += r[y*w+x-1]
			}
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := off + y*pitch + x
			dst[i] = clip(int32(dst[i])+r[y*w+x], hi)
		}
	}
	clear(r[:w*h])
}

// idct4Add transforms the scaled 4x4 block d (H.264 8.5.12.2) and adds it
// to the prediction at dst[off:], rows pitch apart (8.5.14), clipped to
// 0..hi. d is cleared.
func idct4Add(dst []uint16, off, pitch int, d *[16]int32, hi int32) {
	for y := 0; y < 4; y++ {
		r := d[4*y : 4*y+4 : 4*y+4]
		e0, e1 := r[0]+r[2], r[0]-r[2]
		e2, e3 := r[1]>>1-r[3], r[1]+r[3]>>1
		r[0], r[1], r[2], r[3] = e0+e3, e1+e2, e1-e2, e0-e3
	}
	for x := 0; x < 4; x++ {
		g0, g1 := d[x]+d[8+x], d[x]-d[8+x]
		g2, g3 := d[4+x]>>1-d[12+x], d[4+x]+d[12+x]>>1
		h := [4]int32{g0 + g3, g1 + g2, g1 - g2, g0 - g3}
		for y := 0; y < 4; y++ {
			i := off + y*pitch + x
			dst[i] = clip(int32(dst[i])+(h[y]+32)>>6, hi)
		}
	}
	*d = [16]int32{}
}

// idct8Add is idct4Add for an 8x8 block (8.5.13.2).
func idct8Add(dst []uint16, off, pitch int, d *[64]int32, hi int32) {
	var t [64]int32
	idct8Row := func(in func(int) int32, out func(int, int32)) {
		d0, d1, d2, d3, d4, d5, d6, d7 := in(0), in(1), in(2), in(3), in(4), in(5), in(6), in(7)
		a0, a4 := d0+d4, d0-d4
		a2, a6 := d2>>1-d6, d2+d6>>1
		b0, b2, b4, b6 := a0+a6, a4+a2, a4-a2, a0-a6
		a1 := -d3 + d5 - d7 - d7>>1
		a3 := d1 + d7 - d3 - d3>>1
		a5 := -d1 + d7 + d5 + d5>>1
		a7 := d3 + d5 + d1 + d1>>1
		b1, b7 := a1+a7>>2, a7-a1>>2
		b3, b5 := a3+a5>>2, a3>>2-a5
		out(0, b0+b7)
		out(1, b2+b5)
		out(2, b4+b3)
		out(3, b6+b1)
		out(4, b6-b1)
		out(5, b4-b3)
		out(6, b2-b5)
		out(7, b0-b7)
	}
	for y := 0; y < 8; y++ {
		idct8Row(func(k int) int32 { return d[8*y+k] }, func(k int, v int32) { t[8*y+k] = v })
	}
	for x := 0; x < 8; x++ {
		idct8Row(func(k int) int32 { return t[8*k+x] }, func(k int, v int32) {
			i := off + k*pitch + x
			dst[i] = clip(int32(dst[i])+(v+32)>>6, hi)
		})
	}
	*d = [64]int32{}
}

// scale4 scales the levels of a 4x4 block (8.5.12.1); with dc set the
// first coefficient is already scaled (Intra 16x16 and chroma).
func scale4(d *[16]int32, ls *[16]int32, qp int, dc bool) {
	start := 0
	if dc {
		start = 1
	}
	if qp >= 24 {
		sh := uint(qp/6 - 4)
		for i := start; i < 16; i++ {
			if d[i] != 0 {
				d[i] = d[i] * ls[i] << sh
			}
		}
		return
	}
	sh := uint(4 - qp/6)
	rnd := int32(1) << (sh - 1)
	for i := start; i < 16; i++ {
		if d[i] != 0 {
			d[i] = (d[i]*ls[i] + rnd) >> sh
		}
	}
}

// scale8 is scale4 for an 8x8 block.
func scale8(d *[64]int32, ls *[64]int32, qp int) {
	if qp >= 36 {
		sh := uint(qp/6 - 6)
		for i := range d {
			if d[i] != 0 {
				d[i] = d[i] * ls[i] << sh
			}
		}
		return
	}
	sh := uint(6 - qp/6)
	rnd := int32(1) << (sh - 1)
	for i := range d {
		if d[i] != 0 {
			d[i] = (d[i]*ls[i] + rnd) >> sh
		}
	}
}

// lumaDC transforms and scales the Intra 16x16 DC levels c (8.5.10),
// leaving dcY in c.
func lumaDC(c *[16]int32, ls int32, qp int) {
	var f [16]int32
	for y := 0; y < 4; y++ {
		r := c[4*y : 4*y+4]
		f[4*y] = r[0] + r[1] + r[2] + r[3]
		f[4*y+1] = r[0] + r[1] - r[2] - r[3]
		f[4*y+2] = r[0] - r[1] - r[2] + r[3]
		f[4*y+3] = r[0] - r[1] + r[2] - r[3]
	}
	for x := 0; x < 4; x++ {
		a, b, cc, d := f[x], f[4+x], f[8+x], f[12+x]
		f[x] = a + b + cc + d
		f[4+x] = a + b - cc - d
		f[8+x] = a - b - cc + d
		f[12+x] = a - b + cc - d
	}
	if qp >= 36 {
		sh := uint(qp/6 - 6)
		for i := range f {
			c[i] = f[i] * ls << sh
		}
		return
	}
	sh := uint(6 - qp/6)
	rnd := int32(1) << (sh - 1)
	for i := range f {
		c[i] = (f[i]*ls + rnd) >> sh
	}
}

// chromaDC422 transforms and scales the chroma DC levels c of 4:2:2, the
// 4x2 array c of (8-330) at c[2*row+column], with LevelScale4x4 ls and
// QP'C,DC qp, QP'C + 3 (8-331 to 8-333); it leaves dcC in c by
// chroma4x4BlkIdx.
func chromaDC422(c *[8]int32, ls int32, qp int) {
	var t [8]int32
	for r := 0; r < 4; r++ {
		t[2*r], t[2*r+1] = c[2*r]+c[2*r+1], c[2*r]-c[2*r+1]
	}
	for j := 0; j < 2; j++ {
		t0, t1, t2, t3 := t[j], t[2+j], t[4+j], t[6+j]
		c[j] = t0 + t1 + t2 + t3
		c[2+j] = t0 + t1 - t2 - t3
		c[4+j] = t0 - t1 - t2 + t3
		c[6+j] = t0 - t1 + t2 - t3
	}
	if qp >= 36 {
		for i := range c {
			c[i] = c[i] * ls << uint(qp/6-6)
		}
		return
	}
	sh := uint(6 - qp/6)
	for i := range c {
		c[i] = (c[i]*ls + 1<<(sh-1)) >> sh
	}
}

// chromaDC transforms and scales the 2x2 chroma DC levels c of 4:2:0
// (8.5.11), leaving dcC in c.
func chromaDC(c *[4]int32, ls int32, qp int) {
	f0, f1 := c[0]+c[1]+c[2]+c[3], c[0]-c[1]+c[2]-c[3]
	f2, f3 := c[0]+c[1]-c[2]-c[3], c[0]-c[1]-c[2]+c[3]
	sh := uint(qp / 6)
	c[0] = f0 * ls << sh >> 5
	c[1] = f1 * ls << sh >> 5
	c[2] = f2 * ls << sh >> 5
	c[3] = f3 * ls << sh >> 5
}
