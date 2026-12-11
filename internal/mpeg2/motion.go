package mpeg2

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/video"
)

// view is a plane seen as a frame, or as one of its fields: rows rows of
// cols samples, the first at base, stride apart.
type view struct {
	p                  []uint8
	base, stride, rows int
	cols               int
}

// views are the three planes of a picture as its frame or one field.
type views [3]view

// planes gives the planes of p as the frame (field < 0) or the field of
// that parity.
func (d *decoder) planes(p *picture, field int) views {
	mk := func(pl []uint8, w, h int) view {
		if field < 0 {
			return view{p: pl, stride: w, rows: h, cols: w}
		}
		return view{p: pl, base: field * w, stride: 2 * w, rows: h / 2, cols: w}
	}
	return views{mk(p.y, d.codedW, d.codedH), mk(p.cb, d.chromaW, d.chromaH), mk(p.cr, d.chromaW, d.chromaH)}
}

// form forms the prediction of a w by h block at (x, y) of the luminance of
// dst, rows and columns of the view, from src moved by the half-sample
// vector (dx, dy), and the chrominance blocks that go with it with the
// vector scaled (7.6.3.7). avg averages it into what dst holds, as the
// second of a bidirectional or dual-prime prediction (7.6.7).
func (d *decoder) form(dst, src views, x, y, w, h, dx, dy int, avg bool) {
	predict(dst[0], src[0], x, y, w, h, dx, dy, avg)
	if d.chroma != 3 {
		x, w, dx = x>>1, w>>1, dx/2
	}
	if d.chroma == 1 {
		y, h, dy = y>>1, h>>1, dy/2
	}
	predict(dst[1], src[1], x, y, w, h, dx, dy, avg)
	predict(dst[2], src[2], x, y, w, h, dx, dy, avg)
}

// predict forms one block of prediction (7.6.4): each sample from the
// reference at the integer part of the vector, averaged with its neighbours
// for a half-sample part, rounded half up. A reference sample outside the
// view is taken from its nearest edge; a conforming stream points at none.
func predict(dst, src view, x, y, w, h, dx, dy int, avg bool) {
	xi, yi := x+dx>>1, y+dy>>1
	xh, yh := dx&1, dy&1
	if xi < 0 || yi < 0 || xi+w+xh > src.cols || yi+h+yh > src.rows {
		predictEdge(dst, src, x, y, w, h, xi, yi, xh, yh, avg)
		return
	}
	s := src.base + yi*src.stride + xi
	o := dst.base + y*dst.stride + x
	sp, dp := src.p, dst.p
	for row := 0; row < h; row++ {
		a := sp[s : s+w+xh]
		out := dp[o : o+w]
		switch {
		case xh == 0 && yh == 0:
			if avg {
				for i := range out {
					out[i] = uint8((int(out[i]) + int(a[i]) + 1) >> 1)
				}
			} else {
				copy(out, a[:w])
			}
		case yh == 0:
			for i := range out {
				v := (int(a[i]) + int(a[i+1]) + 1) >> 1
				if avg {
					v = (int(out[i]) + v + 1) >> 1
				}
				out[i] = uint8(v)
			}
		default:
			b := sp[s+src.stride : s+src.stride+w+xh]
			for i := range out {
				var v int
				if xh == 0 {
					v = (int(a[i]) + int(b[i]) + 1) >> 1
				} else {
					v = (int(a[i]) + int(a[i+1]) + int(b[i]) + int(b[i+1]) + 2) >> 2
				}
				if avg {
					v = (int(out[i]) + v + 1) >> 1
				}
				out[i] = uint8(v)
			}
		}
		s += src.stride
		o += dst.stride
	}
}

// predictEdge is predict with every reference sample clamped into the view.
func predictEdge(dst, src view, x, y, w, h, xi, yi, xh, yh int, avg bool) {
	at := func(c, r int) int {
		c = min(max(c, 0), src.cols-1)
		r = min(max(r, 0), src.rows-1)
		return int(src.p[src.base+r*src.stride+c])
	}
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			c, r := xi+col, yi+row
			var v int
			switch {
			case xh == 0 && yh == 0:
				v = at(c, r)
			case yh == 0:
				v = (at(c, r) + at(c+1, r) + 1) >> 1
			case xh == 0:
				v = (at(c, r) + at(c, r+1) + 1) >> 1
			default:
				v = (at(c, r) + at(c+1, r) + at(c, r+1) + at(c+1, r+1) + 2) >> 2
			}
			o := dst.base + (y+row)*dst.stride + x + col
			if avg {
				v = (int(dst.p[o]) + v + 1) >> 1
			}
			dst.p[o] = uint8(v)
		}
	}
}

// errNoReference is a prediction from a picture that is not in the stream:
// what a P-picture at the start of a stream, which has no reference, is
// predicted from, unless it is the second field of a frame and is predicted
// from the first.
var errNoReference = fmt.Errorf("%w: a prediction from a picture not in the stream", errSyntax)

// predict forms the prediction of the non-intra macroblock at (mbx, mby)
// from the vectors in the predictors (7.6), into the current frame.
func (d *decoder) predict(mbx, mby, typ, motion int) error {
	s := &d.s
	bx, by := mbx*16, mby*16
	frame := d.pic.Structure == video.MPEG2FramePicture
	avg := false
	for dir := 0; dir < 2; dir++ {
		if dir == 0 && typ&mbForward == 0 || dir == 1 && typ&mbBackward == 0 {
			continue
		}
		ref := d.fwd
		if dir == 1 {
			ref = d.bwd
		}
		pmv := &s.pmv
		if frame {
			if ref == nil {
				return errNoReference
			}
			cur := d.planes(d.cur, -1)
			switch motion {
			case mcFrame:
				d.form(cur, d.planes(ref, -1), bx, by, 16, 16, pmv[0][dir][0], pmv[0][dir][1], avg)
			case mcField:
				for f := 0; f < 2; f++ {
					d.form(d.planes(d.cur, f), d.planes(ref, s.fieldSelect[f][dir]), bx, by>>1, 16, 8,
						pmv[f][dir][0], pmv[f][dir][1]>>1, avg)
				}
			case mcDual:
				mvx, mvy := pmv[0][0][0], pmv[0][0][1]>>1
				dmv := d.dualPrime(mvx, mvy)
				for f := 0; f < 2; f++ {
					d.form(d.planes(d.cur, f), d.planes(ref, f), bx, by>>1, 16, 8, mvx, mvy, false)
					d.form(d.planes(d.cur, f), d.planes(ref, 1-f), bx, by>>1, 16, 8, dmv[f][0], dmv[f][1], true)
				}
			default:
				return fmt.Errorf("%w: motion type %d in a frame picture", errSyntax, motion)
			}
			avg = true
			continue
		}
		cf := d.currentParity()
		cur := d.planes(d.cur, cf)
		// A P field picture that is the second field of its frame may be
		// predicted from the first field of the same frame (7.6.2.1).
		refFor := func(sel int) *picture {
			if dir == 0 && d.picType == 'P' && d.secondField && sel != cf {
				return d.cur
			}
			return ref
		}
		for half := 0; half < 2; half++ {
			if motion != mcDual && refFor(s.fieldSelect[half][dir]) == nil || motion == mcDual && ref == nil {
				return errNoReference
			}
		}
		switch motion {
		case mcField:
			sel := s.fieldSelect[0][dir]
			d.form(cur, d.planes(refFor(sel), sel), bx, by, 16, 16, pmv[0][dir][0], pmv[0][dir][1], avg)
		case mc16x8:
			for half := 0; half < 2; half++ {
				sel := s.fieldSelect[half][dir]
				d.form(cur, d.planes(refFor(sel), sel), bx, by+8*half, 16, 8, pmv[half][dir][0],
					pmv[half][dir][1], avg)
			}
		case mcDual:
			mvx, mvy := pmv[0][0][0], pmv[0][0][1]
			dmv := d.dualPrime(mvx, mvy)
			opposite := ref
			if d.secondField {
				opposite = d.cur
			}
			d.form(cur, d.planes(ref, cf), bx, by, 16, 16, mvx, mvy, false)
			d.form(cur, d.planes(opposite, 1-cf), bx, by, 16, 16, dmv[0][0], dmv[0][1], true)
		default:
			return fmt.Errorf("%w: motion type %d in a field picture", errSyntax, motion)
		}
		avg = true
	}
	return nil
}

// dualPrime derives the vectors of dual-prime prediction from the field
// vector (mvx, mvy) and dmvector (7.6.3.6): in a frame picture, [0] predicts
// the top field from the bottom one and [1] the bottom from the top; in a
// field picture, [0] predicts from the field of the other parity.
func (d *decoder) dualPrime(mvx, mvy int) [2][2]int {
	dm := d.s.dmvector
	pos := func(v int) int {
		if v > 0 {
			return 1
		}
		return 0
	}
	var out [2][2]int
	if d.pic.Structure == video.MPEG2FramePicture {
		near := [2]int{(mvx + pos(mvx)) >> 1, (mvy + pos(mvy)) >> 1}
		far := [2]int{(3*mvx + pos(mvx)) >> 1, (3*mvy + pos(mvy)) >> 1}
		top, bottom := near, far
		if !d.pic.TopFieldFirst {
			top, bottom = far, near
		}
		out[0] = [2]int{top[0] + dm[0], top[1] + dm[1] - 1}
		out[1] = [2]int{bottom[0] + dm[0], bottom[1] + dm[1] + 1}
		return out
	}
	out[0] = [2]int{(mvx+pos(mvx))>>1 + dm[0], (mvy+pos(mvy))>>1 + dm[1]}
	if d.pic.Structure == video.MPEG2TopField {
		out[0][1]--
	} else {
		out[0][1]++
	}
	return out
}
