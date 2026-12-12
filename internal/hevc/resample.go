package hevc

import (
	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// The 16-phase filters of the resampling of SHVC (H.8.1.4.1): luma
// (Table H.1) and chroma (Table H.2).
var (
	resampleLuma = [16][8]int32{
		{0, 0, 0, 64, 0, 0, 0, 0},
		{0, 1, -3, 63, 4, -2, 1, 0},
		{-1, 2, -5, 62, 8, -3, 1, 0},
		{-1, 3, -8, 60, 13, -4, 1, 0},
		{-1, 4, -10, 58, 17, -5, 1, 0},
		{-1, 4, -11, 52, 26, -8, 3, -1},
		{-1, 3, -9, 47, 31, -10, 4, -1},
		{-1, 4, -11, 45, 34, -10, 4, -1},
		{-1, 4, -11, 40, 40, -11, 4, -1},
		{-1, 4, -10, 34, 45, -11, 4, -1},
		{-1, 4, -10, 31, 47, -9, 3, -1},
		{-1, 3, -8, 26, 52, -11, 4, -1},
		{0, 1, -5, 17, 58, -10, 4, -1},
		{0, 1, -4, 13, 60, -8, 3, -1},
		{0, 1, -3, 8, 62, -5, 2, -1},
		{0, 1, -2, 4, 63, -3, 1, 0},
	}
	resampleChroma = [16][4]int32{
		{0, 64, 0, 0},
		{-2, 62, 4, 0},
		{-2, 58, 10, -2},
		{-4, 56, 14, -2},
		{-4, 54, 16, -2},
		{-6, 52, 20, -2},
		{-6, 46, 28, -4},
		{-4, 42, 30, -4},
		{-4, 36, 36, -4},
		{-4, 30, 42, -4},
		{-4, 28, 46, -6},
		{-2, 20, 52, -6},
		{-2, 16, 54, -4},
		{-2, 14, 56, -4},
		{-2, 10, 58, -2},
		{0, 4, 62, -2},
	}
)

// window is a window of a picture by its left, top, right and bottom
// offsets in luma samples.
type window [4]int

// resampling is how the pictures of a reference layer are made into an
// inter-layer reference picture of the current one (H.8.1.4): the scaled
// reference layer window of the current picture, the reference region of
// the reference layer's, the phases, and the scale factors.
type resampling struct {
	scaled, region     window
	phaseX, phaseY     int // PhaseHorY, PhaseVerY
	phaseXC, phaseYC   int // PhaseHorC, PhaseVerC
	scaleX, scaleY     int64
	mvScaleX, mvScaleY int
	equal              bool // the same size and offsets, and no phase: no sample is moved
	sameDepth          bool
}

// newResampling derives the resampling of reference layer pictures of sps
// a into pictures of sps b with offsets o of the current PPS (nil for
// none).
func newResampling(a, b *video.HEVCSPS, o *video.HEVCRefLocOffsets) resampling {
	var r resampling
	if o != nil {
		r.scaled, r.region = window(o.Scaled), window(o.Region)
		if o.PhasePresent {
			r.phaseX, r.phaseY, r.phaseXC, r.phaseYC = o.PhaseHorLuma, o.PhaseVerLuma, o.PhaseHorChroma, o.PhaseVerChroma
		}
	}
	r.equal = a.PicWidth == b.PicWidth && a.PicHeight == b.PicHeight && r.scaled == r.region &&
		r.phaseX == 0 && r.phaseY == 0 && r.phaseXC == 0 && r.phaseYC == 0
	// A monochrome layer's chroma bit depth, which its SPS or VPS still
	// codes, does not count.
	r.sameDepth = a.BitDepthLuma == b.BitDepthLuma && (a.ChromaFormatIDC == 0 || a.BitDepthChroma == b.BitDepthChroma)
	wBL := a.PicWidth - r.region[0] - r.region[2]
	hBL := a.PicHeight - r.region[1] - r.region[3]
	wEL := b.PicWidth - r.scaled[0] - r.scaled[2]
	hEL := b.PicHeight - r.scaled[1] - r.scaled[3]
	if wBL <= 0 || hBL <= 0 || wEL <= 0 || hEL <= 0 {
		return r
	}
	if (o == nil || !o.PhasePresent) && a.ChromaFormatIDC != 3 {
		// PhaseVerC when it is not sent (H.7.4.3.3.4).
		r.phaseYC = (4*hEL+hBL>>1)/hBL - 4
	}
	r.scaleX = (int64(wBL)<<16 + int64(wEL>>1)) / int64(wEL)
	r.scaleY = (int64(hBL)<<16 + int64(hEL>>1)) / int64(hEL)
	r.mvScaleX, r.mvScaleY = 256, 256
	if wEL != wBL {
		r.mvScaleX = min(max(((wEL<<8)+(wBL>>1))/wBL, -4096), 4095)
	}
	if hEL != hBL {
		r.mvScaleY = min(max(((hEL<<8)+(hBL>>1))/hBL, -4096), 4095)
	}
	return r
}

// valid tells whether the windows leave pictures to resample: the scaled
// window no smaller than the region, as H.7.4.3.3.4 requires.
func (r *resampling) valid(a, b *video.HEVCSPS) bool {
	wBL := a.PicWidth - r.region[0] - r.region[2]
	hBL := a.PicHeight - r.region[1] - r.region[3]
	wEL := b.PicWidth - r.scaled[0] - r.scaled[2]
	hEL := b.PicHeight - r.scaled[1] - r.scaled[3]
	return wBL > 0 && hBL > 0 && wEL >= wBL && hEL >= hBL
}

// resample makes dst, a picture of sps b, the inter-layer reference
// picture of src, a picture of the reference layer (H.8.1.4.1): every
// sample resampled with the filters of H.1 and H.2, and, when motion is
// set, the motion of each 16x16 block mapped from the reference layer's
// (H.8.1.4.2). tmp is a buffer to work in.
func (r *resampling) resample(dst, src *frameBuf, b *video.HEVCSPS, motion bool, tmp []int32) []int32 {
	a := src.sps
	tmp = resize(tmp, b.PicWidth*a.PicHeight)
	sp, dp := src.pic, dst.pic
	r.plane(&dp.Y, &sp.Y, a.BitDepthLuma, b.BitDepthLuma, r.scaled[0], r.scaled[1], r.region[0], r.region[1],
		r.phaseX, r.phaseY, true, tmp)
	if b.ChromaFormatIDC != 0 {
		sw, sh, bw, bh := b.SubWidthC, b.SubHeightC, a.SubWidthC, a.SubHeightC
		for c := range 2 {
			d, s := &dp.Cb, &sp.Cb
			if c == 1 {
				d, s = &dp.Cr, &sp.Cr
			}
			r.plane(d, s, a.BitDepthChroma, b.BitDepthChroma, r.scaled[0]/sw, r.scaled[1]/sh,
				r.region[0]/bw, r.region[1]/bh, r.phaseXC, r.phaseYC, false, tmp)
		}
	}
	dst.colW = (b.PicWidth + 15) >> 4
	dst.col = resize(dst.col, dst.colW*((b.PicHeight+15)>>4))
	for i := range dst.col {
		m := &dst.col[i]
		*m = colMotion{}
		if !motion || src.col == nil {
			continue
		}
		x, y := i%dst.colW<<4, i/dst.colW<<4
		bx, by := x, y
		if !r.equal {
			bx = int((int64(x+8-r.scaled[0])*r.scaleX+1<<15)>>16) + r.region[0]
			by = int((int64(y+8-r.scaled[1])*r.scaleY+1<<15)>>16) + r.region[1]
			bx, by = (bx+4)>>4<<4, (by+4)>>4<<4
		}
		if bx < 0 || by < 0 || bx >= a.PicWidth || by >= a.PicHeight {
			continue
		}
		bm := src.col[(by>>4)*src.colW+bx>>4]
		for l := range 2 {
			if bm.pred[l] {
				bm.mv[l].X = int16(scaleBaseMV(int(bm.mv[l].X), r.mvScaleX))
				bm.mv[l].Y = int16(scaleBaseMV(int(bm.mv[l].Y), r.mvScaleY))
			}
		}
		*m = bm
	}
	return tmp
}

// scaleBaseMV scales a motion vector component of the reference layer by
// s, in 256ths (H.8.1.4.2).
func scaleBaseMV(v, s int) int {
	if s == 256 {
		return v
	}
	p := s * v
	n := 0
	if p < 0 {
		n = 1
	}
	return min(max((p+127+n)>>8, -32768), 32767)
}

// plane resamples one component of the reference layer, src, at bit
// depth srcDepth, into dst at depth depth: offX and offY are the scaled
// window's top left in the plane's samples, refX and refY the region's,
// phaseX and phaseY the phases, and luma tells the filters.
func (r *resampling) plane(dst, src *refpic.Plane[uint16], srcDepth, depth, offX, offY, refX, refY,
	phaseX, phaseY int, luma bool, tmp []int32) {
	taps := 4
	if luma {
		taps = 8
	}
	half := taps/2 - 1
	wBL, hBL := src.Width, src.Height
	addX := (int64(phaseX)*r.scaleX+8)>>4 - 1<<11
	addY := (int64(phaseY)*r.scaleY+8)>>4 - 1<<11
	shift1 := uint(srcDepth - 8)
	clampTo := func(v, hi int) int { return min(max(v, 0), hi) }
	// Horizontally, the rows of the reference layer into tmp.
	for x := range dst.Width {
		pos := int((int64(x-offX)*r.scaleX-addX)>>12) + refX<<4
		phase, ref := pos&15, pos>>4
		ref = min(max(ref, -taps/2), wBL-1+taps/2)
		for y := range hBL {
			row := src.Pix[y*src.Stride:]
			var sum int32
			for k, c := range resampleFilter(luma, phase) {
				sum += c * int32(row[clampTo(ref-half+k, wBL-1)])
			}
			tmp[y*dst.Width+x] = sum >> shift1
		}
	}
	// Vertically, from tmp into dst.
	shift := uint(20 - depth)
	off := int32(1) << (shift - 1)
	top := int32(1)<<depth - 1
	for y := range dst.Height {
		pos := int((int64(y-offY)*r.scaleY-addY)>>12) + refY<<4
		phase, ref := pos&15, pos>>4
		ref = min(max(ref, -taps/2), hBL-1+taps/2)
		out := dst.Pix[y*dst.Stride : y*dst.Stride+dst.Width]
		for x := range out {
			var sum int32
			for k, c := range resampleFilter(luma, phase) {
				sum += c * tmp[clampTo(ref-half+k, hBL-1)*dst.Width+x]
			}
			out[x] = uint16(min(max((sum+off)>>shift, 0), top))
		}
	}
}

// resampleFilter is the luma or chroma filter of phase.
func resampleFilter(luma bool, phase int) []int32 {
	if luma {
		return resampleLuma[phase][:]
	}
	return resampleChroma[phase][:]
}
