// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
)

// Patches (ISO/IEC 18181-1 §G.1.4 and §K.3): rectangles copied from a
// reference frame onto the current one and blended there. Encoders use them
// for repeated content such as text.

var errBadPatch = errors.New("jpegxl: invalid patch")

// maxPatchCount bounds the patches of one frame.
const maxPatchCount = 1 << 20

// Patch dictionary contexts (§G.1.4).
const (
	patchCtxNumRef = iota
	patchCtxRefFrame
	patchCtxSize
	patchCtxRefPos
	patchCtxPos
	patchCtxBlendMode
	patchCtxOffset
	patchCtxCount
	patchCtxAlpha
	patchCtxClamp
	numPatchContexts
)

// Patch blend modes (§K.3, Table K.1).
const (
	patchNone = iota
	patchReplace
	patchAdd
	patchMul
	patchBlendAbove
	patchBlendBelow
	patchAlphaAddAbove
	patchAlphaAddBelow
	numPatchModes
)

type patchBlend struct {
	mode  uint32
	alpha uint32
	clamp bool
}

// patch is one placement: a source rectangle in a reference frame, where it
// goes, and how each channel group (color, then each extra channel) blends.
type patch struct {
	ref    int
	rx, ry int
	w, h   int
	x, y   int
	blend  []patchBlend
}

// readPatches reads the patch dictionary from LfGlobal.
func readPatches(br *bitReader, st *decodeState, fh *frameHeader) ([]patch, error) {
	numExtra := len(st.hd.extra)
	code, err := readEntropyCode(br, numPatchContexts)
	if err != nil {
		return nil, err
	}
	r, err := newEntropyReader(br, code, 0)
	if err != nil {
		return nil, err
	}
	// libjxl's limits, a dictionary describing no more patches than the
	// frame has room for, with the total further capped at 2^20: each patch
	// is a few dozen bytes here, and a symbol can cost no bits, so the frame
	// size alone would let a short hostile stream ask for gigabytes.
	pixels := uint64(fh.width) * uint64(fh.height)
	maxRef := 1024 + pixels/4
	maxPatches := min(maxRef*4, maxPatchCount)
	numRef := uint64(r.read(patchCtxNumRef))
	if numRef > maxRef {
		return nil, errBadPatch
	}
	var out []patch
	total := uint64(0)
	for id := uint64(0); id < numRef; id++ {
		ref := int(r.read(patchCtxRefFrame))
		if ref >= 4 || st.refs[ref] == nil {
			return nil, fmt.Errorf("jpegxl: patch uses empty reference frame %d", ref)
		}
		rf := st.refs[ref]
		rx := uint64(r.read(patchCtxRefPos))
		ry := uint64(r.read(patchCtxRefPos))
		w := uint64(r.read(patchCtxSize)) + 1
		h := uint64(r.read(patchCtxSize)) + 1
		if rx+w > uint64(rf.w) || ry+h > uint64(rf.h) {
			return nil, errBadPatch
		}
		count := uint64(r.read(patchCtxCount))
		if count > maxPatches {
			return nil, errBadPatch
		}
		count++
		total += count
		if total > maxPatches {
			return nil, errBadPatch
		}
		if br.err != nil {
			return nil, br.err
		}
		var px, py uint64
		for i := uint64(0); i < count; i++ {
			if i == 0 {
				px = uint64(r.read(patchCtxPos))
				py = uint64(r.read(patchCtxPos))
			} else {
				dx := unpackSigned64(r.read(patchCtxOffset))
				if dx < 0 && uint64(-dx) > px {
					return nil, errBadPatch
				}
				px = uint64(int64(px) + dx)
				dy := unpackSigned64(r.read(patchCtxOffset))
				if dy < 0 && uint64(-dy) > py {
					return nil, errBadPatch
				}
				py = uint64(int64(py) + dy)
			}
			if px+w > uint64(fh.width) || py+h > uint64(fh.height) {
				return nil, errBadPatch
			}
			p := patch{ref: ref, rx: int(rx), ry: int(ry), w: int(w), h: int(h), x: int(px), y: int(py)}
			p.blend = make([]patchBlend, numExtra+1)
			for j := range p.blend {
				b := &p.blend[j]
				b.mode = r.read(patchCtxBlendMode)
				if b.mode >= numPatchModes {
					return nil, errBadPatch
				}
				usesAlpha := b.mode >= patchBlendAbove
				if usesAlpha && numExtra > 1 {
					b.alpha = r.read(patchCtxAlpha)
					if int(b.alpha) >= numExtra {
						return nil, errBadPatch
					}
				}
				if usesAlpha || b.mode == patchMul {
					b.clamp = r.read(patchCtxClamp) != 0
				}
			}
			if br.err != nil {
				return nil, br.err
			}
			out = append(out, p)
		}
	}
	if err := r.finish(); err != nil {
		return nil, err
	}
	return out, nil
}

// applyPatches draws the patches onto a decoded frame, in dictionary order.
// Replace and Add are exact in the integer domain the modular samples live
// in; the alpha and multiply modes need the floating point pipeline.
func (d *frameDecoder) applyPatches(fr *frameImage) error {
	for _, p := range d.patches {
		src := d.st.refs[p.ref]
		if len(src.planes) != len(fr.planes) || src.nbColor != fr.nbColor {
			return errBadPatch
		}
		for ci := range fr.planes {
			g := 0
			if ci >= fr.nbColor {
				g = 1 + ci - fr.nbColor
			}
			mode := p.blend[g].mode
			switch mode {
			case patchNone:
				continue
			case patchReplace, patchAdd:
			default:
				// patchesAreInteger sends the other modes to
				// applyPatchesFloat.
				return errBadPatch
			}
			dst, sp := fr.planes[ci], src.planes[ci]
			for y := 0; y < p.h; y++ {
				drow := dst[(p.y+y)*fr.w+p.x : (p.y+y)*fr.w+p.x+p.w]
				srow := sp[(p.ry+y)*src.w+p.rx : (p.ry+y)*src.w+p.rx+p.w]
				if mode == patchReplace {
					copy(drow, srow)
				} else {
					for x := range drow {
						drow[x] += srow[x]
					}
				}
			}
		}
	}
	return nil
}

// applyPatchesFloat draws the patches onto a frame's floating point planes
// (color then extra), converting integer reference frames as needed, with
// every blend mode of K.3 (the compositor of blend.go).
func (d *frameDecoder) applyPatchesFloat(planes []*fplane) error {
	if len(d.patches) == 0 {
		return nil
	}
	n := len(planes)
	bl := &blender{hd: d.hd}
	bgRows := make([][]float32, n)
	fgRows := make([][]float32, n)
	floats := map[*frameImage][]*fplane{}
	for _, p := range d.patches {
		ref := d.st.refs[p.ref]
		src := floats[ref]
		if src == nil {
			src = ref.toFloat(d.hd)
			floats[ref] = src
		}
		if len(src) != n || len(p.blend) != n-2 {
			return errBadPatch
		}
		for ci := range planes {
			dst, sp := planes[ci], src[ci]
			if p.x+p.w > dst.w || p.y+p.h > dst.h || p.rx+p.w > sp.w || p.ry+p.h > sp.h {
				return errBadPatch
			}
		}
		for y := 0; y < p.h; y++ {
			for ci := range planes {
				dst, sp := planes[ci], src[ci]
				bgRows[ci] = dst.pix[(p.y+y)*dst.w+p.x : (p.y+y)*dst.w+p.x+p.w]
				fgRows[ci] = sp.pix[(p.ry+y)*sp.w+p.rx : (p.ry+y)*sp.w+p.rx+p.w]
			}
			bl.blendRows(bgRows, fgRows, bgRows, p.blend[0], p.blend[1:])
		}
	}
	return nil
}
