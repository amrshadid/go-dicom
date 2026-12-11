// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
	"math"
)

// VarDCT mode (ISO/IEC 18181-1 §G.2, §G.3 and Annex I): the image is a grid
// of 8x8 blocks grouped into varblocks of 27 transform types. Each varblock
// carries a quantized LF (DC) value per block, coded in the LF groups as a
// small modular image, and quantized AC coefficients, coded per group and
// pass with contexts drawn from neighboring blocks. Decoding dequantizes,
// restores chroma from luma, fills the lowest frequencies from the LF image
// and inverts the transforms into floating point planes.

var errBadVarDCT = errors.New("jpegxl: invalid VarDCT data")

// Block context map defaults and sizes (§I.3.3).
const (
	numNonzeroBuckets  = 37
	zeroDensityCount   = 458
	zeroDensityLimit   = 474
	maxBlockContexts   = 16
	colorTileBlocks    = 8 // a chroma-from-luma tile is 64 pixels
	defaultColorFactor = 84
	quantMax           = 256
)

var defaultBlockCtxMap = []uint8{
	0, 1, 2, 2, 3, 3, 4, 5, 6, 6, 6, 6, 6,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
}

// coeffFreqContext and coeffNumNonzeroContext bucket a coefficient's
// position and the nonzeros still to come into its context (§I.3.4).
var coeffFreqContext = [64]uint16{
	0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14,
	15, 15, 16, 16, 17, 17, 18, 18, 19, 19, 20, 20, 21, 21, 22, 22,
	23, 23, 23, 23, 24, 24, 24, 24, 25, 25, 25, 25, 26, 26, 26, 26,
	27, 27, 27, 27, 28, 28, 28, 28, 29, 29, 29, 29, 30, 30, 30, 30,
}

var coeffNumNonzeroContext = [64]uint16{
	0, 0, 31, 62, 62, 93, 93, 93, 93, 123, 123, 123, 123,
	152, 152, 152, 152, 152, 152, 152, 152, 180, 180, 180, 180, 180,
	180, 180, 180, 180, 180, 180, 180, 206, 206, 206, 206, 206, 206,
	206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206,
	206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206,
}

// blockCtxMap is the BlockContextMap of LfGlobal (§I.3.3): how a varblock's
// channel, transform order, quantization and LF value choose its context.
type blockCtxMap struct {
	dcThresholds [3][]int32
	qfThresholds []uint32
	ctxMap       []uint8
	numCtxs      int
	numDCCtxs    int
}

func (m *blockCtxMap) context(dcIdx int, qf int32, ord, c int) int {
	qfIdx := 0
	for _, t := range m.qfThresholds {
		if uint32(qf) > t {
			qfIdx++
		}
	}
	idx := 2
	if c < 2 {
		idx = c ^ 1
	}
	idx = idx*numOrders + ord
	idx = idx*(len(m.qfThresholds)+1) + qfIdx
	idx = idx*m.numDCCtxs + dcIdx
	return int(m.ctxMap[idx])
}

func (m *blockCtxMap) numACContexts() int {
	return m.numCtxs * (numNonzeroBuckets + zeroDensityCount)
}

func readBlockCtxMap(br *bitReader) (blockCtxMap, error) {
	m := blockCtxMap{ctxMap: defaultBlockCtxMap, numCtxs: 15, numDCCtxs: 1}
	if br.readBool() {
		return m, br.err
	}
	m.numDCCtxs = 1
	for j := 0; j < 3; j++ {
		n := int(br.readBits(4))
		m.dcThresholds[j] = make([]int32, n)
		m.numDCCtxs *= n + 1
		for i := range m.dcThresholds[j] {
			m.dcThresholds[j][i] = unpackSigned(br.readU32(bitsD(4), bitsOff(8, 16), bitsOff(16, 272), bitsOff(32, 65808)))
		}
	}
	nq := int(br.readBits(4))
	m.qfThresholds = make([]uint32, nq)
	for i := range m.qfThresholds {
		m.qfThresholds[i] = br.readU32(bitsD(2), bitsOff(3, 4), bitsOff(5, 12), bitsOff(8, 44)) + 1
	}
	if br.err != nil {
		return m, br.err
	}
	if m.numDCCtxs*(nq+1) > 64 {
		return m, errBadVarDCT
	}
	m.ctxMap = make([]uint8, 3*numOrders*m.numDCCtxs*(nq+1))
	n, err := readContextMap(br, m.ctxMap)
	if err != nil {
		return m, err
	}
	if n > maxBlockContexts {
		return m, errBadVarDCT
	}
	m.numCtxs = n
	return m, nil
}

// vardct holds one VarDCT frame's state across its sections.
type vardct struct {
	fh *frameHeader
	hd *header

	// LfGlobal: the quantizer, chroma from luma and block contexts.
	globalScale  int32
	quantLF      int32
	lfQuant      [3]float32
	mulDC        [3]float32
	bctx         blockCtxMap
	colorFactor  uint32
	baseX, baseB float32
	ytoxDC       int32
	ytobDC       int32
	quantBias    [4]float32
	xdm, bdm     float32

	// Per block, frame wide.
	bw, bh  int // blocks across and down
	dc      [3][]float32
	quantDC []uint8
	acs     []uint8 // strategy<<1 | first, or 0xFF before the AC metadata
	qf      []int32
	sharp   []uint8
	tilesX  int
	ytox    []int8
	ytob    []int8
	usedACS uint32

	// HfGlobal.
	enc           [numQuantTables]quantEncoding
	matrices      [numQuantTables][]float32
	numHistograms int
	orders        [maxPasses][numOrders][3][]int32
	codes         [maxPasses]*entropyCode

	// Multi-pass coefficient storage, per group.
	coeffs [][]int32

	// Output: the three color channels before the color transform, each
	// padded to whole blocks.
	color   [3][]float32
	cstride [3]int
	hs, vs  [3]int

	scratch idctScratch
	blk     []float32
}

const unsetACS = 0xFF

func newVarDCT(hd *header, fh *frameHeader) *vardct {
	v := &vardct{fh: fh, hd: hd, bw: fh.blocksX, bh: fh.blocksY}
	v.colorFactor = defaultColorFactor
	if hd.xybEncoded {
		v.baseB = 1
	}
	v.quantBias = [4]float32{1 - 0.05465007330715401, 1 - 0.07005449891748593, 1 - 0.049935103337343655, 0.145}
	if !hd.defaultOpsin {
		v.quantBias = hd.quantBias
	}
	v.xdm = float32(math.Pow(1/1.25, float64(fh.xQMScale)-2))
	v.bdm = float32(math.Pow(1/1.25, float64(fh.bQMScale)-2))
	v.lfQuant = defaultLFQuant
	v.enc = libraryEncodings
	for c := 0; c < 3; c++ {
		v.hs[c] = fh.hshift(c)
		v.vs[c] = fh.vshift(c)
	}
	return v
}

// readGlobal reads the VarDCT part of LfGlobal (§G.1.3 to §G.1.5): the
// quantizer, the block context map and the chroma-from-luma factors.
func (v *vardct) readGlobal(br *bitReader) error {
	v.globalScale = int32(br.readU32(bitsOff(11, 1), bitsOff(11, 2049), bitsOff(12, 4097), bitsOff(16, 8193)))
	v.quantLF = int32(br.readU32(val(16), bitsOff(5, 1), bitsOff(8, 1), bitsOff(16, 1)))
	if br.err != nil {
		return br.err
	}
	var err error
	if v.bctx, err = readBlockCtxMap(br); err != nil {
		return err
	}
	if !br.readBool() { // chroma from luma: not all default
		v.colorFactor = br.readU32(val(84), val(256), bitsOff(8, 2), bitsOff(16, 258))
		bx, err := br.readF16()
		if err != nil {
			return err
		}
		bb, err := br.readF16()
		if err != nil {
			return err
		}
		if math.Abs(float64(bx)) > 4 || math.Abs(float64(bb)) > 4 {
			return errBadVarDCT
		}
		v.baseX, v.baseB = bx, bb
		v.ytoxDC = int32(br.readBits(8)) - 128
		v.ytobDC = int32(br.readBits(8)) - 128
	}
	if br.err != nil {
		return br.err
	}
	if v.colorFactor == 0 {
		return errBadVarDCT
	}
	// Allocation follows the frame size, bounded by maxPixels.
	n := v.bw * v.bh
	for c := range v.dc {
		v.dc[c] = make([]float32, n)
	}
	v.quantDC = make([]uint8, n)
	v.acs = make([]uint8, n)
	for i := range v.acs {
		v.acs[i] = unsetACS
	}
	v.qf = make([]int32, n)
	v.sharp = make([]uint8, n)
	v.tilesX = divCeil(v.bw, colorTileBlocks)
	tiles := v.tilesX * divCeil(v.bh, colorTileBlocks)
	v.ytox = make([]int8, tiles)
	v.ytob = make([]int8, tiles)
	invGlobal := float32(65536.0) / float32(v.globalScale)
	invQuantDC := invGlobal / float32(v.quantLF)
	for c := 0; c < 3; c++ {
		v.mulDC[c] = invQuantDC * v.lfQuant[c]
	}
	return nil
}

func (v *vardct) colorScale() float32 { return 1 / float32(v.colorFactor) }

// lfGroupRect returns an LF group's rectangle in blocks.
func (v *vardct) lfGroupRect(g int) (x0, y0, w, h int) {
	fh := v.fh
	gd := fh.groupDim // an LF group spans groupDim blocks
	x0 = (g % fh.lfGroupsX) * gd
	y0 = (g / fh.lfGroupsX) * gd
	return x0, y0, min(gd, v.bw-x0), min(gd, v.bh-y0)
}

// decodeLF decodes an LF group's quantized LF values (§G.2.2) and
// dequantizes them, with chroma from luma, into the LF image.
func (v *vardct) decodeLF(d *frameDecoder, br *bitReader, g int) error {
	x0, y0, w, h := v.lfGroupRect(g)
	extra := br.readBits(2)
	mul := 1 / float32(int(1)<<extra)
	img := &modularImage{bitDepth: int(v.hd.depth.bits)}
	order := [3]int{1, 0, 2} // the stream holds Y, X, B
	for i := 0; i < 3; i++ {
		c := order[i]
		img.channels = append(img.channels, &channel{w: w >> v.hs[c], h: h >> v.vs[c]})
	}
	if _, err := decodeModular(br, img, 1+g, streamOptions{}, &d.global, d.budget); err != nil {
		return err
	}
	if err := undoTransforms(nil, img); err != nil {
		return err
	}
	if len(img.channels) != 3 {
		return errBadTransform
	}
	chOf := func(c int) *channel { return img.channels[order[c]] }
	for c := 0; c < 3; c++ {
		ch := chOf(c)
		if ch.w != w>>v.hs[c] || ch.h != h>>v.vs[c] {
			return errBadTransform
		}
		ch.alloc()
	}
	cfl := [3]float32{v.baseX + float32(v.ytoxDC)*v.colorScale(), 0, v.baseB + float32(v.ytobDC)*v.colorScale()}
	if v.fh.maxHShift == 0 && v.fh.maxVShift == 0 {
		cx, cy, cb := chOf(0), chOf(1), chOf(2)
		fx, fy, fb := v.mulDC[0]*mul, v.mulDC[1]*mul, v.mulDC[2]*mul
		for y := 0; y < h; y++ {
			row := (y0+y)*v.bw + x0
			for x := 0; x < w; x++ {
				iy := float32(cy.pix[y*w+x]) * fy
				ix := float32(cx.pix[y*w+x]) * fx
				ib := float32(cb.pix[y*w+x]) * fb
				v.dc[1][row+x] = iy
				v.dc[0][row+x] = iy*cfl[0] + ix
				v.dc[2][row+x] = iy*cfl[2] + ib
			}
		}
	} else {
		for c := 0; c < 3; c++ {
			ch := chOf(c)
			f := v.mulDC[c] * mul
			for y := 0; y < ch.h; y++ {
				row := ((y0>>v.vs[c])+y)*v.bw + (x0 >> v.hs[c])
				for x := 0; x < ch.w; x++ {
					v.dc[c][row+x] = float32(ch.pix[y*ch.w+x]) * f
				}
			}
		}
	}
	if v.bctx.numDCCtxs > 1 {
		t := &v.bctx.dcThresholds
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var bucket [3]int
				for c := 0; c < 3; c++ {
					ch := chOf(c)
					q := ch.pix[(y>>v.vs[c])*ch.w+(x>>v.hs[c])]
					for _, th := range t[c] {
						if q > th {
							bucket[c]++
						}
					}
				}
				b := bucket[0]
				b = b*(len(t[2])+1) + bucket[2]
				b = b*(len(t[1])+1) + bucket[1]
				v.quantDC[(y0+y)*v.bw+x0+x] = uint8(b)
			}
		}
	}
	return nil
}

// decodeACMetadata decodes an LF group's chroma-from-luma factors,
// transforms, quantization field and filter sharpness (§G.2.4).
func (v *vardct) decodeACMetadata(d *frameDecoder, br *bitReader, g int) error {
	x0, y0, w, h := v.lfGroupRect(g)
	count := int(br.readBits(ceilLog2(uint32(w*h)))) + 1
	if br.err != nil {
		return br.err
	}
	tw, th := (w+7)>>3, (h+7)>>3
	img := &modularImage{bitDepth: int(v.hd.depth.bits)}
	img.channels = []*channel{
		{w: tw, h: th, hshift: 3, vshift: 3},
		{w: tw, h: th, hshift: 3, vshift: 3},
		{w: count, h: 2},
		{w: w, h: h},
	}
	if _, err := decodeModular(br, img, 1+2*v.fh.numLFGroups+g, streamOptions{}, &d.global, d.budget); err != nil {
		return err
	}
	if err := undoTransforms(nil, img); err != nil {
		return err
	}
	if len(img.channels) != 4 {
		return errBadTransform
	}
	want := [4][2]int{{tw, th}, {tw, th}, {count, 2}, {w, h}}
	for i, c := range img.channels {
		if c.w != want[i][0] || c.h != want[i][1] {
			return errBadTransform
		}
		c.alloc()
	}
	clamp8 := func(v int32) int8 { return int8(max(-128, min(127, v))) }
	tx0, ty0 := x0>>3, y0>>3
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			i := (ty0+y)*v.tilesX + tx0 + x
			v.ytox[i] = clamp8(img.channels[0].pix[y*tw+x])
			v.ytob[i] = clamp8(img.channels[1].pix[y*tw+x])
		}
	}
	strategies, quant, sharp := img.channels[2].pix[:count], img.channels[2].pix[count:], img.channels[3].pix
	is444 := v.fh.maxHShift == 0 && v.fh.maxVShift == 0
	gdb := v.fh.groupDim / 8
	num := 0
	for iy := 0; iy < h; iy++ {
		by := y0 + iy
		for ix := 0; ix < w; ix++ {
			bx := x0 + ix
			s := sharp[iy*w+ix]
			if s < 0 || s >= 8 {
				return errBadVarDCT
			}
			v.sharp[by*v.bw+bx] = uint8(s)
			if v.acs[by*v.bw+bx] != unsetACS {
				continue
			}
			if num >= count {
				return errBadVarDCT
			}
			a := strategies[num]
			if a < 0 || a >= numStrategies {
				return errBadVarDCT
			}
			cx, cy := acsCoveredX[a], acsCoveredY[a]
			if (cx > 1 || cy > 1) && !is444 {
				return errBadVarDCT
			}
			// A varblock stays within its group and the frame.
			if bx+cx > (bx/gdb+1)*gdb || bx+cx > x0+w || by+cy > (by/gdb+1)*gdb || by+cy > y0+h {
				return errBadVarDCT
			}
			for yy := 0; yy < cy; yy++ {
				for xx := 0; xx < cx; xx++ {
					p := (by+yy)*v.bw + bx + xx
					if v.acs[p] != unsetACS {
						return errBadVarDCT
					}
					first := uint8(0)
					if xx|yy == 0 {
						first = 1
					}
					v.acs[p] = uint8(a)<<1 | first
				}
			}
			v.usedACS |= 1 << uint(a)
			v.qf[by*v.bw+bx] = 1 + max(0, min(quantMax-1, quant[num]))
			num++
		}
	}
	return nil
}

// smoothLF applies the adaptive LF smoothing of §G.2.3: each LF value
// moves toward a weighted mean of its neighbors where they are close in
// all three channels relative to the quantization step.
func (v *vardct) smoothLF() {
	w, h := v.bw, v.bh
	if w <= 2 || h <= 2 {
		return
	}
	const w1 = 0.20345139757231578
	const w2 = 0.0334829185968739
	const w0 = 1 - 4*(w1+w2)
	var out [3][]float32
	for c := 0; c < 3; c++ {
		out[c] = make([]float32, len(v.dc[c]))
		copy(out[c], v.dc[c])
	}
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			gap := float32(0.5)
			var mc, sm [3]float32
			for c := 0; c < 3; c++ {
				p := v.dc[c]
				i := y*w + x
				corner := (p[i-w-1] + p[i-w+1]) + (p[i+w-1] + p[i+w+1])
				side := (p[i-1] + p[i+1]) + (p[i-w] + p[i+w])
				mc[c] = p[i]
				sm[c] = corner*w2 + (side*w1 + mc[c]*w0)
				g := float32(math.Abs(float64((mc[c] - sm[c]) / v.mulDC[c])))
				if g > gap {
					gap = g
				}
			}
			f := 3 - 4*gap
			if f < 0 {
				f = 0
			}
			for c := 0; c < 3; c++ {
				out[c][y*w+x] = (sm[c]-mc[c])*f + mc[c]
			}
		}
	}
	v.dc = out
}

// readHFGlobal reads HfGlobal (§G.3.1 to §G.3.3): the dequantization
// tables, the histogram sets and, per pass, the coefficient orders and AC
// histograms.
func (v *vardct) readHFGlobal(d *frameDecoder, br *bitReader) error {
	if err := v.readQuantTables(d, br); err != nil {
		return err
	}
	for t := 0; t < numQuantTables; t++ {
		used := false
		for a := 0; a < numStrategies; a++ {
			if v.usedACS&(1<<uint(a)) != 0 && acsQuantTable[a] == t {
				used = true
			}
		}
		if !used {
			continue
		}
		m, err := computeQuantTable(&v.enc[t], t)
		if err != nil {
			return err
		}
		v.matrices[t] = m
	}
	fh := v.fh
	bits := ceilLog2(uint32(fh.numGroups))
	v.numHistograms = 1 + int(br.readBits(bits))
	numCtx := v.numHistograms * v.bctx.numACContexts()
	for p := 0; p < int(fh.passes.numPasses); p++ {
		used := br.readU32(val(0x5F), val(0x13), val(0), bitsD(numOrders))
		if br.err != nil {
			return br.err
		}
		if err := v.readOrders(br, p, used); err != nil {
			return err
		}
		code, err := readEntropyCode(br, numCtx)
		if err != nil {
			return err
		}
		// Contexts past the last block context's zero-density range map to
		// cluster 0, which a corrupt block count can reach before failing.
		for len(code.clusterMap) < numCtx+zeroDensityLimit-zeroDensityCount {
			code.clusterMap = append(code.clusterMap, 0)
		}
		v.codes[p] = code
	}
	if fh.passes.numPasses > 1 {
		v.coeffs = make([][]int32, fh.numGroups)
	}
	// The output planes, padded to whole blocks.
	for c := 0; c < 3; c++ {
		w := (v.bw >> v.hs[c]) * 8
		h := (v.bh >> v.vs[c]) * 8
		v.color[c] = make([]float32, w*h)
		v.cstride[c] = w
	}
	return br.err
}

func (v *vardct) readQuantTables(d *frameDecoder, br *bitReader) error {
	if br.readBool() { // all default
		return br.err
	}
	for t := 0; t < numQuantTables; t++ {
		e := &v.enc[t]
		single := quantTableRows[t]*quantTableCols[t] == 1
		mode := int(br.readBits(3))
		f16 := func() (float64, error) {
			x, err := br.readF16()
			return float64(x), err
		}
		var err error
		switch mode {
		case qmLibrary:
			*e = libraryEncodings[t]
		case qmIdentity, qmDCT2, qmDCT4, qmDCT4x8, qmAFV:
			if !single {
				return errBadQuantTable
			}
			*e = quantEncoding{mode: mode}
			switch mode {
			case qmIdentity:
				for c := 0; c < 3; c++ {
					for i := 0; i < 3; i++ {
						if e.idw[c][i], err = f16(); err != nil {
							return err
						}
						if math.Abs(e.idw[c][i]) < almostZero {
							return errBadQuantTable
						}
						e.idw[c][i] *= 64
					}
				}
			case qmDCT2:
				for c := 0; c < 3; c++ {
					for i := 0; i < 6; i++ {
						if e.dct2w[c][i], err = f16(); err != nil {
							return err
						}
						if math.Abs(e.dct2w[c][i]) < almostZero {
							return errBadQuantTable
						}
						e.dct2w[c][i] *= 64
					}
				}
			case qmDCT4x8:
				for c := 0; c < 3; c++ {
					if e.dct4x8m[c], err = f16(); err != nil {
						return err
					}
					if math.Abs(e.dct4x8m[c]) < almostZero {
						return errBadQuantTable
					}
				}
				if e.dct, err = readDCTParams(br); err != nil {
					return err
				}
			case qmDCT4:
				for c := 0; c < 3; c++ {
					for i := 0; i < 2; i++ {
						if e.dct4mul[c][i], err = f16(); err != nil {
							return err
						}
						if math.Abs(e.dct4mul[c][i]) < almostZero {
							return errBadQuantTable
						}
					}
				}
				if e.dct, err = readDCTParams(br); err != nil {
					return err
				}
			case qmAFV:
				for c := 0; c < 3; c++ {
					for i := 0; i < 9; i++ {
						if e.afvw[c][i], err = f16(); err != nil {
							return err
						}
					}
					for i := 0; i < 6; i++ {
						e.afvw[c][i] *= 64
					}
				}
				if e.dct, err = readDCTParams(br); err != nil {
					return err
				}
				if e.dct4x4, err = readDCTParams(br); err != nil {
					return err
				}
			}
		case qmDCT:
			*e = quantEncoding{mode: qmDCT}
			if e.dct, err = readDCTParams(br); err != nil {
				return err
			}
		case qmRaw:
			*e = quantEncoding{mode: qmRaw}
			if e.rawDen, err = f16(); err != nil {
				return err
			}
			if e.rawDen < almostZero {
				return errBadQuantTable
			}
			w, h := 8*quantTableRows[t], 8*quantTableCols[t]
			img := &modularImage{bitDepth: int(v.hd.depth.bits)}
			for c := 0; c < 3; c++ {
				img.channels = append(img.channels, &channel{w: w, h: h})
			}
			if _, err := decodeModular(br, img, 1+3*v.fh.numLFGroups+t, streamOptions{}, &d.global, d.budget); err != nil {
				return err
			}
			if err := undoTransforms(nil, img); err != nil {
				return err
			}
			if len(img.channels) != 3 {
				return errBadTransform
			}
			e.raw = make([]int32, 0, 3*w*h)
			for _, ch := range img.channels {
				if ch.w != w || ch.h != h {
					return errBadTransform
				}
				ch.alloc()
				for _, q := range ch.pix {
					if q <= 0 {
						return errBadQuantTable
					}
				}
				e.raw = append(e.raw, ch.pix...)
			}
		}
		if br.err != nil {
			return br.err
		}
	}
	return nil
}

// naturalOrder returns the default coefficient order of a transform
// (§I.3.2): the lowest frequencies first, then a zigzag over the block in
// coefficient layout, the longer dimension subsampled to square it.
func naturalOrder(strategy int) []int32 {
	cx, cy := acsCoveredX[strategy], acsCoveredY[strategy]
	if cy > cx {
		cx, cy = cy, cx
	}
	out := make([]int32, 64*cx*cy)
	xs := cx / cy
	xsm := xs - 1
	xss := log2Small(xs)
	cur := cx * cy
	n := cx * 8
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			x, y := j, i-j
			if i%2 == 1 {
				x, y = y, x
			}
			if y&xsm != 0 {
				continue
			}
			y >>= xss
			var val int
			if x < cx && y < cy {
				val = y*cx + x
			} else {
				val = cur
				cur++
			}
			out[val] = int32(y*n + x)
		}
	}
	for ip := n - 1; ip > 0; ip-- {
		i := ip - 1
		for j := 0; j <= i; j++ {
			x, y := n-1-(i-j), n-1-j
			if i%2 == 1 {
				x, y = y, x
			}
			if y&xsm != 0 {
				continue
			}
			y >>= xss
			out[cur] = int32(y*n + x)
			cur++
		}
	}
	return out
}

// readOrders reads one pass's coefficient orders (§I.3.2): the natural
// order, or a permutation of it for each order the pass marks.
func (v *vardct) readOrders(br *bitReader, pass int, used uint32) error {
	var r *entropyReader
	if used != 0 {
		code, err := readEntropyCode(br, 8)
		if err != nil {
			return err
		}
		if r, err = newEntropyReader(br, code, 0); err != nil {
			return err
		}
	}
	usedOrd := uint32(0)
	for a := 0; a < numStrategies; a++ {
		if v.usedACS&(1<<uint(a)) != 0 {
			usedOrd |= 1 << uint(acsOrder[a])
		}
	}
	done := uint32(0)
	for a := 0; a < numStrategies; a++ {
		ord := acsOrder[a]
		if done&(1<<uint(ord)) != 0 {
			continue
		}
		done |= 1 << uint(ord)
		isUsed := usedOrd&(1<<uint(ord)) != 0
		coded := used&(1<<uint(ord)) != 0
		if !isUsed && !coded {
			continue
		}
		nat := naturalOrder(a)
		llf := acsCoveredX[a] * acsCoveredY[a]
		for c := 0; c < 3; c++ {
			if !coded {
				v.orders[pass][ord][c] = nat
				continue
			}
			perm, err := readPermutationWith(br, r, len(nat), llf)
			if err != nil {
				return err
			}
			o := make([]int32, len(nat))
			for k, p := range perm {
				o[k] = nat[p]
			}
			v.orders[pass][ord][c] = o
		}
	}
	if r != nil {
		return r.finish()
	}
	return br.err
}

// groupRect returns a group's rectangle in blocks.
func (v *vardct) groupRect(g int) (x0, y0, w, h int) {
	gdb := v.fh.groupDim / 8
	x0 = (g % v.fh.groupsX) * gdb
	y0 = (g / v.fh.groupsX) * gdb
	return x0, y0, min(gdb, v.bw-x0), min(gdb, v.bh-y0)
}

// decodeACGroup decodes one pass of a group's AC coefficients (§G.3.4) and,
// on the last pass, dequantizes and transforms the group into the output.
func (v *vardct) decodeACGroup(br *bitReader, pass, g int) error {
	x0, y0, w, h := v.groupRect(g)
	if w <= 0 || h <= 0 {
		return nil
	}
	sel := 0
	if bits := ceilLog2(uint32(v.numHistograms)); bits > 0 {
		sel = int(br.readBits(bits))
	}
	if sel >= v.numHistograms {
		return errBadVarDCT
	}
	ctxOffset := sel * v.bctx.numACContexts()
	code := v.codes[pass]
	r, err := newEntropyReader(br, code, 0)
	if err != nil {
		return err
	}
	shift := uint(0)
	if pass < int(v.fh.passes.numPasses)-1 {
		shift = uint(v.fh.passes.shift[pass])
	}
	last := pass == int(v.fh.passes.numPasses)-1
	gdb := v.fh.groupDim / 8
	var nz [3][]int32
	for c := range nz {
		nz[c] = make([]int32, gdb*gdb)
	}
	var store []int32
	if v.coeffs != nil {
		if v.coeffs[g] == nil {
			v.coeffs[g] = make([]int32, 3*w*h*64)
		}
		store = v.coeffs[g]
	}
	var single []int32
	offset := 0
	for by := 0; by < h; by++ {
		for bx := 0; bx < w; bx++ {
			a := v.acs[(y0+by)*v.bw+x0+bx]
			if a == unsetACS {
				return errBadVarDCT
			}
			if a&1 == 0 {
				continue
			}
			strategy := int(a >> 1)
			cx, cy := acsCoveredX[strategy], acsCoveredY[strategy]
			size := 64 * cx * cy
			var q [3][]int32
			if store != nil {
				for c := 0; c < 3; c++ {
					q[c] = store[offset+c*size : offset+(c+1)*size]
				}
			} else {
				if cap(single) < 3*size {
					single = make([]int32, 3*size)
				}
				single = single[:3*size]
				for i := range single {
					single[i] = 0
				}
				for c := 0; c < 3; c++ {
					q[c] = single[c*size : (c+1)*size]
				}
			}
			offset += 3 * size
			for _, c := range [3]int{1, 0, 2} {
				sbx, sby := bx>>v.hs[c], by>>v.vs[c]
				if sbx<<v.hs[c] != bx || sby<<v.vs[c] != by {
					continue
				}
				if err := v.decodeBlock(r, ctxOffset, pass, nz[c], gdb, sbx, sby, bx, x0, y0+by, strategy, c, q[c], shift); err != nil {
					return err
				}
			}
			if br.err != nil {
				return br.err
			}
			if last {
				v.drawBlock(x0+bx, y0+by, strategy, q)
			}
		}
	}
	return r.finish()
}

// decodeBlock decodes one channel of a varblock's coefficients: the count
// of nonzeros, predicted from the neighbors above and to the left, then the
// coefficients in order until that many nonzeros have been seen.
func (v *vardct) decodeBlock(r *entropyReader, ctxOffset, pass int, nz []int32, stride, sbx, sby, bx, gx0, by, strategy, c int, q []int32, shift uint) error {
	cx, cy := acsCoveredX[strategy], acsCoveredY[strategy]
	covered := cx * cy
	logCovered := log2Small(covered)
	size := 64 * covered
	var pred int32
	switch {
	case sbx == 0 && sby == 0:
		pred = 32
	case sbx == 0:
		pred = nz[(sby-1)*stride]
	case sby == 0:
		pred = nz[sby*stride+sbx-1]
	default:
		pred = (nz[(sby-1)*stride+sbx] + nz[sby*stride+sbx-1] + 1) / 2
	}
	ord := acsOrder[strategy]
	order := v.orders[pass][ord][c]
	if order == nil {
		return errBadVarDCT
	}
	// The quantization field is indexed by the channel's block position
	// and the LF context by the luma one, as libjxl does; they differ only
	// for subsampled chroma.
	qf := v.qf[by*v.bw+gx0+sbx]
	qdc := int(v.quantDC[by*v.bw+gx0+bx])
	blockCtx := v.bctx.context(qdc, qf, ord, c)
	p := uint32(pred)
	if p >= 64 {
		p = 64
	}
	var nzCtx uint32
	if p < 8 {
		nzCtx = p
	} else {
		nzCtx = 4 + p/2
	}
	count := int(r.read(ctxOffset + int(nzCtx)*v.bctx.numCtxs + blockCtx))
	if count > size-covered {
		return errBadVarDCT
	}
	stored := int32((count + covered - 1) >> logCovered)
	for y := 0; y < cy; y++ {
		for x := 0; x < cx; x++ {
			if i := (sby+y)*stride + sbx + x; i < len(nz) {
				nz[i] = stored
			}
		}
	}
	histo := ctxOffset + v.bctx.numCtxs*numNonzeroBuckets + zeroDensityCount*blockCtx
	prev := 1
	if count > size/16 {
		prev = 0
	}
	for k := covered; k < size && count != 0; k++ {
		left := (count + covered - 1) >> logCovered
		kk := k >> logCovered
		ctx := histo + (int(coeffNumNonzeroContext[left])+int(coeffFreqContext[kk]))*2 + prev
		u := r.read(ctx)
		coef := int32(unpackSigned(u)) << shift
		q[order[k]] += coef
		prev = 0
		if u != 0 {
			prev = 1
			count--
		}
	}
	if count != 0 {
		return errBadVarDCT
	}
	return nil
}

// dequantBias reconstructs a quantized value (§I.2.3): plus or minus one
// become the channel's bias, larger values move toward zero by a fraction
// of their reciprocal.
func (v *vardct) dequantBias(q int32, c int) float32 {
	switch q {
	case 0:
		return 0
	case 1:
		return v.quantBias[c]
	case -1:
		return -v.quantBias[c]
	}
	f := float32(q)
	return f - v.quantBias[3]/f
}

// drawBlock dequantizes a varblock, applies chroma from luma, fills the
// lowest frequencies from the LF image and inverts the transform.
func (v *vardct) drawBlock(bx, by, strategy int, q [3][]int32) {
	cx, cy := acsCoveredX[strategy], acsCoveredY[strategy]
	size := 64 * cx * cy
	mat := v.matrices[acsQuantTable[strategy]]
	scaled := float32(65536.0) / float32(v.globalScale) / float32(v.qf[by*v.bw+bx])
	tile := (by/colorTileBlocks)*v.tilesX + bx/colorTileBlocks
	xcc := v.baseX + float32(v.ytox[tile])*v.colorScale()
	bcc := v.baseB + float32(v.ytob[tile])*v.colorScale()
	sx, sy, sb := scaled*v.xdm, scaled, scaled*v.bdm
	if cap(v.blk) < 3*size {
		v.blk = make([]float32, 3*size)
	}
	blk := v.blk[:3*size]
	bX, bY, bB := blk[:size], blk[size:2*size], blk[2*size:]
	for k := 0; k < size; k++ {
		y := v.dequantBias(q[1][k], 1) * (mat[size+k] * sy)
		bY[k] = y
		bX[k] = xcc*y + v.dequantBias(q[0][k], 0)*(mat[k]*sx)
		bB[k] = bcc*y + v.dequantBias(q[2][k], 2)*(mat[2*size+k]*sb)
	}
	for _, c := range [3]int{1, 0, 2} {
		sbx, sby := bx>>v.hs[c], by>>v.vs[c]
		if sbx<<v.hs[c] != bx || sby<<v.vs[c] != by {
			continue
		}
		b := blk[c*size : (c+1)*size]
		lowestFrequencies(v.dc[c][sby*v.bw+sbx:], v.bw, cx, cy, b)
		st := v.cstride[c]
		transformToPixels(strategy, b, v.color[c][sby*8*st+sbx*8:], st, &v.scratch)
	}
}

// checkVarDCT refuses a frame whose VarDCT data leaves blocks without a
// transform, which a conforming stream never does.
func (v *vardct) checkComplete() error {
	for _, a := range v.acs {
		if a == unsetACS {
			return fmt.Errorf("jpegxl: VarDCT frame leaves blocks without a transform")
		}
	}
	return nil
}
