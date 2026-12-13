// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "errors"

// One compositor serves frame blending (ISO/IEC 18181-1 F.2, a frame drawn
// over the canvas a reference slot holds) and patch blending (K.3, a
// rectangle of a reference frame drawn over the frame being decoded). A
// frame's blend mode is one of the patch modes: replace, add, blend (alpha
// over), alpha-weighted add and multiply; patches add none and the "below"
// forms. The arithmetic is libjxl's PerformBlending, in floating point
// samples scaled to 0..1; replace and add on integer samples are exact
// either way and stay integer.

// errBlendSource reports a blending source of another size than the image.
var errBlendSource = errors.New("jpegxl: a frame blends over a reference frame that is not the size of the image")

// frameBlendMode maps a frame header's blend mode (F.2) to the patch mode
// that does the same.
func frameBlendMode(mode uint32) uint32 {
	switch mode {
	case blendAdd:
		return patchAdd
	case blendBlend:
		return patchBlendAbove
	case blendMulAdd:
		return patchAlphaAddAbove
	case blendMul:
		return patchMul
	}
	return patchReplace
}

// clamp01 limits an alpha to 0..1, as a mode whose clamp flag is set does.
func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// blender blends rows: bg and fg hold 3 color rows and one per extra
// channel, all n samples long; out receives the result, and may be bg.
type blender struct {
	hd *header
	// tmp holds a row per channel, so out may alias bg or fg.
	tmp [][]float32
}

// alphaOf returns alpha, clamped when clamp is set.
func alphaOf(a float32, clamp bool) float32 {
	if clamp {
		return clamp01(a)
	}
	return a
}

// blendAlpha is libjxl's single channel PerformAlphaBlending: c drawn over
// with alpha fga onto bg with alpha bga.
func blendAlpha(bg, bga, fg, fga, out []float32, premultiplied, clamp, isAlpha bool) {
	for x := range out {
		fa := alphaOf(fga[x], clamp)
		if isAlpha {
			out[x] = 1 - (1-fa)*(1-bga[x])
			continue
		}
		if premultiplied {
			out[x] = fg[x] + bg[x]*(1-fa)
			continue
		}
		na := 1 - (1-fa)*(1-bga[x])
		var r float32
		if na > 0 {
			r = 1 / na
		}
		out[x] = (fg[x]*fa + bg[x]*bga[x]*(1-fa)) * r
	}
}

// blendRows blends one row of every channel by the color mode and each extra
// channel's mode (patchBlend.alpha names the alpha channel of a mode that
// uses one; clamp limits that alpha, or the factor of multiply, to 0..1).
// The extra channels are blended first, with the alpha from before; the
// color mode that blends by alpha then sets that alpha channel too.
func (b *blender) blendRows(bg, fg, out [][]float32, color patchBlend, extra []patchBlend) {
	n := len(out[0])
	if len(b.tmp) < len(out) {
		b.tmp = make([][]float32, len(out))
	}
	for c := range out {
		if cap(b.tmp[c]) < n {
			b.tmp[c] = make([]float32, n)
		}
		b.tmp[c] = b.tmp[c][:n]
	}
	hasAlpha := false
	for _, ec := range b.hd.extra {
		if ec.typ == ecAlpha {
			hasAlpha = true
		}
	}
	tmp := b.tmp
	for i, m := range extra {
		c := 3 + i
		a := 3 + int(m.alpha)
		pre := b.hd.extra[m.alpha].alphaAssociated
		switch m.mode {
		case patchAdd:
			for x := range tmp[c] {
				tmp[c][x] = bg[c][x] + fg[c][x]
			}
		case patchBlendAbove:
			blendAlpha(bg[c], bg[a], fg[c], fg[a], tmp[c], pre, m.clamp, c == a)
		case patchBlendBelow:
			blendAlpha(fg[c], fg[a], bg[c], bg[a], tmp[c], pre, m.clamp, c == a)
		case patchAlphaAddAbove:
			weightedAdd(bg[c], fg[c], fg[a], tmp[c], m.clamp, c == a)
		case patchAlphaAddBelow:
			weightedAdd(fg[c], bg[c], bg[a], tmp[c], m.clamp, c == a)
		case patchMul:
			mulRows(bg[c], fg[c], tmp[c], m.clamp)
		case patchReplace:
			copy(tmp[c], fg[c])
		default: // patchNone
			copy(tmp[c], bg[c])
		}
	}
	a := 3 + int(color.alpha)
	pre := len(b.hd.extra) > int(color.alpha) && b.hd.extra[color.alpha].alphaAssociated
	switch {
	case color.mode == patchAdd ||
		((color.mode == patchAlphaAddAbove || color.mode == patchAlphaAddBelow) && !hasAlpha):
		for c := 0; c < 3; c++ {
			for x := range tmp[c] {
				tmp[c][x] = bg[c][x] + fg[c][x]
			}
		}
	case color.mode == patchBlendAbove && hasAlpha:
		for c := 0; c < 3; c++ {
			blendAlpha(bg[c], bg[a], fg[c], fg[a], tmp[c], pre, color.clamp, false)
		}
		blendAlpha(bg[a], bg[a], fg[a], fg[a], tmp[a], pre, color.clamp, true)
	case color.mode == patchBlendBelow && hasAlpha:
		for c := 0; c < 3; c++ {
			blendAlpha(fg[c], fg[a], bg[c], bg[a], tmp[c], pre, color.clamp, false)
		}
		blendAlpha(fg[a], fg[a], bg[a], bg[a], tmp[a], pre, color.clamp, true)
	case color.mode == patchAlphaAddAbove:
		for c := 0; c < 3; c++ {
			weightedAdd(bg[c], fg[c], fg[a], tmp[c], color.clamp, false)
		}
	case color.mode == patchAlphaAddBelow:
		for c := 0; c < 3; c++ {
			weightedAdd(fg[c], bg[c], bg[a], tmp[c], color.clamp, false)
		}
	case color.mode == patchMul:
		for c := 0; c < 3; c++ {
			mulRows(bg[c], fg[c], tmp[c], color.clamp)
		}
	case color.mode == patchReplace || color.mode == patchBlendAbove || color.mode == patchBlendBelow:
		for c := 0; c < 3; c++ {
			copy(tmp[c], fg[c])
		}
	default: // patchNone
		for c := 0; c < 3; c++ {
			copy(tmp[c], bg[c])
		}
	}
	for c := range out {
		copy(out[c], tmp[c])
	}
}

// weightedAdd is libjxl's PerformAlphaWeightedAdd: fg times its alpha added
// to bg. The alpha channel itself keeps bg's value.
func weightedAdd(bg, fg, fga, out []float32, clamp, isAlpha bool) {
	if isAlpha {
		copy(out, bg)
		return
	}
	for x := range out {
		out[x] = bg[x] + fg[x]*alphaOf(fga[x], clamp)
	}
}

// mulRows is libjxl's PerformMulBlending: bg times fg.
func mulRows(bg, fg, out []float32, clamp bool) {
	for x := range out {
		out[x] = bg[x] * alphaOf(fg[x], clamp)
	}
}

// coalesce draws a regular frame onto the image: each channel starts from
// the reference slot its blending info names (zero when the slot is
// empty), and the frame, placed at its crop offset, is blended over the
// part of the image it covers (F.2). A frame that covers the whole image
// and replaces is the canvas as it is.
func (st *decodeState) coalesce(fh *frameHeader, fr *frameImage) (*frameImage, error) {
	hd := st.hd
	W, H := int(hd.width), int(hd.height)
	modes := make([]uint32, 1+len(hd.extra))
	modes[0] = frameBlendMode(fh.blend.mode)
	replaceAll := modes[0] == patchReplace
	intOK := !fr.isFloat()
	for i, b := range fh.ecBlend {
		modes[1+i] = frameBlendMode(b.mode)
		if modes[1+i] != patchReplace {
			replaceAll = false
		}
	}
	x0, y0 := int(fh.x0), int(fh.y0)
	if replaceAll && x0 == 0 && y0 == 0 && fr.w == W && fr.h == H {
		return fr, nil
	}
	sources := make([]*frameImage, 1+len(hd.extra))
	sources[0] = st.refs[fh.blend.source]
	for i, b := range fh.ecBlend {
		sources[1+i] = st.refs[b.source]
	}
	for i, s := range sources {
		if s == nil {
			continue
		}
		if s.w != W || s.h != H {
			return nil, errBlendSource
		}
		if s.isFloat() || (len(s.planes) != len(fr.planes) || s.nbColor != fr.nbColor) {
			intOK = false
		}
		if modes[i] != patchReplace && modes[i] != patchAdd {
			intOK = false
		}
	}
	for _, m := range modes {
		if m != patchReplace && m != patchAdd {
			intOK = false
		}
	}
	// The part of the image the frame covers, in image and frame
	// coordinates.
	ix0, iy0 := max(x0, 0), max(y0, 0)
	ix1, iy1 := min(x0+fr.w, W), min(y0+fr.h, H)
	if intOK {
		return st.coalesceInt(fr, sources, modes, x0, y0, ix0, iy0, ix1, iy1), nil
	}
	fg := fr.toFloat(hd)
	n := 3 + len(hd.extra)
	out := &frameImage{w: W, h: H, nbColor: 3}
	bgOf := make([]*fplane, n)
	floats := map[*frameImage][]*fplane{}
	for c := 0; c < n; c++ {
		g := 0
		if c >= 3 {
			g = c - 2
		}
		p := newFPlane(W, H)
		if s := sources[g]; s != nil {
			if floats[s] == nil {
				floats[s] = s.toFloat(hd)
			}
			copy(p.pix, floats[s][c].pix)
		}
		bgOf[c] = p
		out.fplanes = append(out.fplanes, p)
	}
	if ix0 >= ix1 || iy0 >= iy1 {
		return out, nil
	}
	color := patchBlend{mode: modes[0], alpha: fh.blend.alphaChannel, clamp: fh.blend.clamp}
	extra := make([]patchBlend, len(hd.extra))
	for i, b := range fh.ecBlend {
		extra[i] = patchBlend{mode: modes[1+i], alpha: b.alphaChannel, clamp: b.clamp}
	}
	bl := &blender{hd: hd}
	bgRows := make([][]float32, n)
	fgRows := make([][]float32, n)
	for y := iy0; y < iy1; y++ {
		fy := y - y0
		for c := 0; c < n; c++ {
			bgRows[c] = bgOf[c].pix[y*W+ix0 : y*W+ix1]
			fgRows[c] = fg[c].pix[fy*fr.w+ix0-x0 : fy*fr.w+ix1-x0]
		}
		bl.blendRows(bgRows, fgRows, bgRows, color, extra)
	}
	return out, nil
}

// coalesceInt is coalesce for integer samples blended by replace and add,
// which are exact without the floating point pipeline.
func (st *decodeState) coalesceInt(fr *frameImage, sources []*frameImage, modes []uint32,
	x0, y0, ix0, iy0, ix1, iy1 int) *frameImage {
	W, H := int(st.hd.width), int(st.hd.height)
	out := &frameImage{w: W, h: H, nbColor: fr.nbColor}
	for c := range fr.planes {
		g := 0
		if c >= fr.nbColor {
			g = 1 + c - fr.nbColor
		}
		p := make([]int32, W*H)
		if s := sources[g]; s != nil {
			copy(p, s.planes[c])
		}
		for y := iy0; y < iy1; y++ {
			drow := p[y*W+ix0 : y*W+ix1]
			srow := fr.planes[c][(y-y0)*fr.w+ix0-x0 : (y-y0)*fr.w+ix1-x0]
			if modes[g] == patchReplace {
				copy(drow, srow)
			} else {
				for x := range drow {
					drow[x] += srow[x]
				}
			}
		}
		out.planes = append(out.planes, p)
	}
	return out
}
