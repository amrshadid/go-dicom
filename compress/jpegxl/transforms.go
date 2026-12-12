// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Modular transforms (ISO/IEC 18181-1 §H.6): their effect on the channel list
// when a stream is read, and their inversion once the samples are decoded.

var errBadTransform = errors.New("jpegxl: invalid modular transform")

// checkEqualChannels verifies channels c1..c2 exist, are all meta or all not,
// and share dimensions and shifts.
func checkEqualChannels(img *modularImage, c1, c2 int) error {
	if c1 < 0 || c2 >= len(img.channels) || c2 < c1 {
		return errBadTransform
	}
	if c1 < img.nbMeta && c2 >= img.nbMeta {
		return errBadTransform
	}
	a := img.channels[c1]
	for c := c1 + 1; c <= c2; c++ {
		b := img.channels[c]
		if a.w != b.w || a.h != b.h || a.hshift != b.hshift || a.vshift != b.vshift {
			return errBadTransform
		}
	}
	return nil
}

// metaApply updates the channel list for a transform about to be read past.
func metaApply(img *modularImage, t *transform) error {
	switch t.id {
	case 0:
		return checkEqualChannels(img, t.beginC, t.beginC+2)
	case 1:
		end := t.beginC + t.numC - 1
		if err := checkEqualChannels(img, t.beginC, end); err != nil {
			return err
		}
		nb := t.numC
		if t.beginC >= img.nbMeta {
			img.nbMeta++
		} else {
			if end >= img.nbMeta {
				return errBadTransform
			}
			img.nbMeta += 2 - nb
		}
		// The nb channels collapse into one index channel, and a palette of
		// nbColors + nbDeltas entries by nb rows becomes channel 0.
		chs := append([]*channel{}, img.channels[:t.beginC+1]...)
		chs = append(chs, img.channels[end+1:]...)
		pal := &channel{w: t.nbColors + t.nbDeltas, h: nb, hshift: -1, vshift: -1}
		img.channels = append([]*channel{pal}, chs...)
	case 2:
		if len(t.squeezes) == 0 {
			t.squeezes = defaultSqueeze(img)
		}
		for _, sp := range t.squeezes {
			if err := metaSqueeze(img, sp); err != nil {
				return err
			}
		}
	default:
		return errBadTransform
	}
	if len(img.channels) > maxChannels {
		return fmt.Errorf("jpegxl: transforms produce more than %d channels", maxChannels)
	}
	return nil
}

// defaultSqueeze is the squeeze sequence of §H.6.2.1 used when a Squeeze
// transform lists no parameters.
func defaultSqueeze(img *modularImage) []squeezeParams {
	var out []squeezeParams
	nb := len(img.channels) - img.nbMeta
	if nb <= 0 {
		return nil
	}
	first := img.channels[img.nbMeta]
	w, h := first.w, first.h
	if nb > 2 {
		second := img.channels[img.nbMeta+1]
		if second.w == w && second.h == h {
			// Chroma first: squeeze channels 1 and 2 once each way, the
			// residuals going to the end of the list.
			out = append(out,
				squeezeParams{horizontal: true, inPlace: false, beginC: img.nbMeta + 1, numC: 2},
				squeezeParams{horizontal: false, inPlace: false, beginC: img.nbMeta + 1, numC: 2})
		}
	}
	p := squeezeParams{beginC: img.nbMeta, numC: nb, inPlace: true}
	const maxFirstPreview = 8
	if w <= h && h > maxFirstPreview {
		p.horizontal = false
		out = append(out, p)
		h = (h + 1) / 2
	}
	for w > maxFirstPreview || h > maxFirstPreview {
		if w > maxFirstPreview {
			p.horizontal = true
			out = append(out, p)
			w = (w + 1) / 2
		}
		if h > maxFirstPreview {
			p.horizontal = false
			out = append(out, p)
			h = (h + 1) / 2
		}
	}
	return out
}

func metaSqueeze(img *modularImage, sp squeezeParams) error {
	begin, end := sp.beginC, sp.beginC+sp.numC-1
	if begin < 0 || begin >= len(img.channels) || end >= len(img.channels) || end < begin {
		return errBadTransform
	}
	if begin < img.nbMeta {
		if end >= img.nbMeta || !sp.inPlace {
			return errBadTransform
		}
		img.nbMeta += sp.numC
	}
	offset := len(img.channels)
	if sp.inPlace {
		offset = end + 1
	}
	for c := begin; c <= end; c++ {
		ch := img.channels[c]
		if ch.hshift > 30 || ch.vshift > 30 {
			return errBadTransform
		}
		if ch.w == 0 || ch.h == 0 {
			return errBadTransform
		}
		res := &channel{}
		if sp.horizontal {
			res.w, res.h = ch.w-(ch.w+1)/2, ch.h
			ch.w = (ch.w + 1) / 2
			if ch.hshift >= 0 {
				ch.hshift++
			}
		} else {
			res.w, res.h = ch.w, ch.h-(ch.h+1)/2
			ch.h = (ch.h + 1) / 2
			if ch.vshift >= 0 {
				ch.vshift++
			}
		}
		res.hshift, res.vshift = ch.hshift, ch.vshift
		pos := offset + (c - begin)
		img.channels = append(img.channels, nil)
		copy(img.channels[pos+1:], img.channels[pos:])
		img.channels[pos] = res
		if len(img.channels) > maxChannels {
			return fmt.Errorf("jpegxl: transforms produce more than %d channels", maxChannels)
		}
	}
	return nil
}

// undoTransforms inverts the image's transforms, last first.
func undoTransforms(check *ctxcheck.Check, img *modularImage) error {
	for i := len(img.transforms) - 1; i >= 0; i-- {
		if err := check.Now(); err != nil {
			return err
		}
		t := &img.transforms[i]
		var err error
		switch t.id {
		case 0:
			err = invRCT(img, t.beginC, t.rctType)
		case 1:
			err = invPalette(img, t)
		case 2:
			err = invSqueeze(img, t.squeezes)
		}
		if err != nil {
			return err
		}
	}
	img.transforms = nil
	return nil
}

// invRCT undoes a reversible color transform (§H.6.3): one of seven integer
// decorrelations, then one of six channel permutations.
func invRCT(img *modularImage, begin int, rctType uint32) error {
	if err := checkEqualChannels(img, begin, begin+2); err != nil {
		return err
	}
	if rctType == 0 {
		return nil
	}
	perm := int(rctType / 7)
	custom := rctType % 7
	in := [3]*channel{img.channels[begin], img.channels[begin+1], img.channels[begin+2]}
	for _, c := range in {
		c.alloc()
	}
	if custom != 0 {
		second, third := custom>>1, custom&1
		a, b, c := in[0].pix, in[1].pix, in[2].pix
		for i := range a {
			if custom == 6 {
				// YCoCg-R.
				y, co, cg := a[i], b[i], c[i]
				tmp := y - (cg >> 1)
				g := cg + tmp
				bl := tmp - (co >> 1)
				r := bl + co
				a[i], b[i], c[i] = r, g, bl
				continue
			}
			first, sec, thr := a[i], b[i], c[i]
			if third == 1 {
				thr += first
			}
			switch second {
			case 1:
				sec += first
			case 2:
				sec += (first + thr) >> 1
			}
			a[i], b[i], c[i] = first, sec, thr
		}
	}
	img.channels[begin+perm%3] = in[0]
	img.channels[begin+(perm+1+perm/3)%3] = in[1]
	img.channels[begin+(perm+2-perm/3)%3] = in[2]
	return nil
}

// deltaPalette is the implicit palette of small signed deltas (§H.6.4.1)
// used by negative indices.
var deltaPalette = [72][3]int32{
	{0, 0, 0}, {4, 4, 4}, {11, 0, 0}, {0, 0, -13}, {0, -12, 0}, {-10, -10, -10},
	{-18, -18, -18}, {-27, -27, -27}, {-18, -18, 0}, {0, 0, -32}, {-32, 0, 0}, {-37, -37, -37},
	{0, -32, -32}, {24, 24, 45}, {50, 50, 50}, {-45, -24, -24}, {-24, -45, -45}, {0, -24, -24},
	{-34, -34, 0}, {-24, 0, -24}, {-45, -45, -24}, {64, 64, 64}, {-32, 0, -32}, {0, -32, 0},
	{-32, 0, 32}, {-24, -45, -24}, {45, 24, 45}, {24, -24, -45}, {-45, -24, 24}, {80, 80, 80},
	{64, 0, 0}, {0, 0, -64}, {0, -64, -64}, {-24, -24, 45}, {96, 96, 96}, {64, 64, 0},
	{45, -24, -24}, {34, -34, 0}, {112, 112, 112}, {24, -45, -45}, {45, 45, -24}, {0, -32, 32},
	{24, -24, 45}, {0, 96, 96}, {45, -24, 24}, {24, -45, -24}, {-24, -45, 24}, {0, -64, 0},
	{96, 0, 0}, {128, 128, 128}, {64, 0, 64}, {144, 144, 144}, {96, 96, 0}, {-36, -36, 36},
	{45, -24, -45}, {45, -45, -24}, {0, 0, -96}, {0, 128, 128}, {0, 96, 0}, {45, 24, -45},
	{-128, 0, 0}, {24, -45, 24}, {-45, 24, -45}, {64, 0, -64}, {64, -64, -64}, {96, 0, 96},
	{45, -45, 24}, {24, 45, -45}, {64, 64, -64}, {128, 128, 0}, {0, 0, -128}, {-24, 45, -45},
}

// paletteValue is entry index of palette component c (§H.6.4.1), including
// the implicit entries beyond the explicit palette.
func paletteValue(pal *channel, index int64, c int, bitDepth int) int32 {
	size := int64(pal.w)
	switch {
	case index < 0:
		if c >= 3 {
			return 0
		}
		i := -(index + 1)
		i %= 1 + 2*(int64(len(deltaPalette))-1)
		v := deltaPalette[(i+1)>>1][c]
		if i&1 == 0 {
			v = -v
		}
		if bitDepth > 8 {
			v *= 1 << uint(bitDepth-8)
		}
		return v
	case index >= size && index < size+64:
		// A 4x4x4 cube of colors, offset to the cube cells' centers.
		if c >= 3 {
			return 0
		}
		i := index - size
		i >>= uint(2 * c)
		return int32((uint64(i%4)*(uint64(1)<<uint(bitDepth)-1))>>2) + int32(1)<<uint(max(0, bitDepth-3))
	case index >= size+64:
		// A 5x5x5 cube spanning the full range.
		if c >= 3 {
			return 0
		}
		i := index - size - 64
		switch c {
		case 1:
			i /= 5
		case 2:
			i /= 25
		}
		return int32((uint64(i%5) * (uint64(1)<<uint(bitDepth) - 1)) >> 2)
	}
	return pal.pix[c*pal.w+int(index)]
}

// invPalette replaces the index channel with nb channels of palette values,
// adding a prediction for the delta entries (§H.6.4).
func invPalette(img *modularImage, t *transform) error {
	if img.nbMeta < 1 {
		return errBadTransform
	}
	pal := img.channels[0]
	pal.alloc()
	nb := pal.h
	c0 := t.beginC + 1
	if c0 >= len(img.channels) || nb < 1 {
		return errBadTransform
	}
	idx := img.channels[c0]
	idx.alloc()
	w, h := idx.w, idx.h
	bitDepth := min(img.bitDepth, 24)
	outs := make([]*channel, nb)
	outs[0] = idx
	for i := 1; i < nb; i++ {
		outs[i] = &channel{w: w, h: h, hshift: idx.hshift, vshift: idx.vshift}
		outs[i].alloc()
	}
	if w > 0 && h > 0 {
		if t.nbDeltas == 0 && t.predictor == predZero {
			if nb == 1 {
				for i, v := range idx.pix {
					// A single channel palette clamps its index, as libjxl
					// does, rather than reaching the implicit entries.
					k := int64(v)
					if k < 0 {
						k = 0
					}
					if k >= int64(pal.w) {
						k = int64(pal.w) - 1
					}
					if k < 0 {
						idx.pix[i] = 0
						continue
					}
					idx.pix[i] = paletteValue(pal, k, 0, bitDepth)
				}
			} else {
				for i := range idx.pix {
					k := int64(idx.pix[i])
					for c := nb - 1; c >= 0; c-- {
						outs[c].pix[i] = paletteValue(pal, k, c, bitDepth)
					}
				}
			}
		} else {
			indices := append([]int32(nil), idx.pix...)
			for c := 0; c < nb; c++ {
				ch := outs[c]
				var wp *wpState
				if t.predictor == predWeighted {
					wp = newWPState(&img.wp, w)
				}
				for y := 0; y < h; y++ {
					for x := 0; x < w; x++ {
						k := int64(indices[y*w+x])
						v := int64(paletteValue(pal, k, c, bitDepth))
						if k < int64(t.nbDeltas) {
							left, top, toptop, topleft, topright, leftleft, toprightright := neighbors(ch.pix, w, x, y)
							var wpPred int64
							if wp != nil {
								wpPred, _ = wp.predict(x, y, top, left, topright, topleft, toptop)
							}
							v += predictOne(t.predictor, left, top, toptop, topleft, topright, leftleft, toprightright, wpPred)
						}
						ch.pix[y*w+x] = int32(v)
						if wp != nil {
							wp.update(int32(v), x, y)
						}
					}
				}
			}
		}
	}
	chs := append([]*channel{}, img.channels[:c0+1]...)
	chs = append(chs, outs[1:]...)
	chs = append(chs, img.channels[c0+1:]...)
	if c0 >= img.nbMeta {
		img.nbMeta--
	} else {
		img.nbMeta -= 2 - nb
	}
	img.channels = chs[1:]
	return nil
}

// smoothTendency is the squeeze's predicted difference (§H.6.2.2).
func smoothTendency(b, a, n int64) int64 {
	var diff int64
	if b >= a && a >= n {
		diff = (4*b - 3*n - a + 6) / 12
		if diff-(diff&1) > 2*(b-a) {
			diff = 2*(b-a) + 1
		}
		if diff+(diff&1) > 2*(a-n) {
			diff = 2 * (a - n)
		}
	} else if b <= a && a <= n {
		diff = (4*b - 3*n - a - 6) / 12
		if diff+(diff&1) < 2*(b-a) {
			diff = 2*(b-a) - 1
		}
		if diff-(diff&1) < 2*(a-n) {
			diff = 2 * (a - n)
		}
	}
	return diff
}

// invSqueeze undoes the squeeze steps, last first (§H.6.2).
func invSqueeze(img *modularImage, params []squeezeParams) error {
	for i := len(params) - 1; i >= 0; i-- {
		sp := params[i]
		begin, end := sp.beginC, sp.beginC+sp.numC-1
		if begin < 0 || begin >= len(img.channels) || end >= len(img.channels) || end < begin {
			return errBadTransform
		}
		offset := len(img.channels) + begin - end - 1
		if sp.inPlace {
			offset = end + 1
		}
		if begin < img.nbMeta {
			if img.nbMeta <= sp.numC {
				return errBadTransform
			}
			img.nbMeta -= sp.numC
		}
		for c := begin; c <= end; c++ {
			rc := offset + c - begin
			if rc >= len(img.channels) {
				return errBadTransform
			}
			ch, res := img.channels[c], img.channels[rc]
			if ch.w < res.w || ch.h < res.h {
				return errBadTransform
			}
			var out *channel
			var err error
			if sp.horizontal {
				out, err = unsqueezeH(ch, res)
			} else {
				out, err = unsqueezeV(ch, res)
			}
			if err != nil {
				return err
			}
			img.channels[c] = out
		}
		img.channels = append(img.channels[:offset], img.channels[offset+end-begin+1:]...)
	}
	return nil
}

func unsqueezeH(ch, res *channel) (*channel, error) {
	if ch.w != (ch.w+res.w+1)/2 || ch.h != res.h {
		return nil, errBadTransform
	}
	if res.w == 0 {
		ch.hshift--
		return ch, nil
	}
	out := &channel{w: ch.w + res.w, h: ch.h, hshift: ch.hshift - 1, vshift: ch.vshift}
	out.alloc()
	if res.h == 0 {
		return out, nil
	}
	ch.alloc()
	res.alloc()
	for y := 0; y < ch.h; y++ {
		avgRow := ch.pix[y*ch.w : (y+1)*ch.w]
		resRow := res.pix[y*res.w : (y+1)*res.w]
		o := out.pix[y*out.w : (y+1)*out.w]
		for x := 0; x < res.w; x++ {
			avg := int64(avgRow[x])
			next := avg
			if x+1 < ch.w {
				next = int64(avgRow[x+1])
			}
			left := avg
			if x > 0 {
				left = int64(o[2*x-1])
			}
			diff := int64(resRow[x]) + smoothTendency(left, avg, next)
			a := avg + diff/2
			o[2*x] = int32(a)
			o[2*x+1] = int32(a - diff)
		}
		if out.w&1 == 1 {
			o[out.w-1] = avgRow[ch.w-1]
		}
	}
	return out, nil
}

func unsqueezeV(ch, res *channel) (*channel, error) {
	if ch.h != (ch.h+res.h+1)/2 || ch.w != res.w {
		return nil, errBadTransform
	}
	if res.h == 0 {
		ch.vshift--
		return ch, nil
	}
	out := &channel{w: ch.w, h: ch.h + res.h, hshift: ch.hshift, vshift: ch.vshift - 1}
	out.alloc()
	if res.w == 0 {
		return out, nil
	}
	ch.alloc()
	res.alloc()
	w := ch.w
	for y := 0; y < res.h; y++ {
		avgRow := ch.pix[y*w : (y+1)*w]
		nextRow := avgRow
		if y+1 < ch.h {
			nextRow = ch.pix[(y+1)*w : (y+2)*w]
		}
		topRow := avgRow
		if y > 0 {
			topRow = out.pix[(2*y-1)*w : 2*y*w]
		}
		o := out.pix[2*y*w : (2*y+1)*w]
		on := out.pix[(2*y+1)*w : (2*y+2)*w]
		resRow := res.pix[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			avg := int64(avgRow[x])
			diff := int64(resRow[x]) + smoothTendency(int64(topRow[x]), avg, int64(nextRow[x]))
			v := avg + diff/2
			o[x] = int32(v)
			on[x] = int32(v - diff)
		}
	}
	if out.h&1 == 1 {
		copy(out.pix[(out.h-1)*w:], ch.pix[(ch.h-1)*w:ch.h*w])
	}
	return out, nil
}
