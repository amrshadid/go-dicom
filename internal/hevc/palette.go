package hevc

import (
	"fmt"
	"math/bits"
)

// Palette mode of the screen content extensions: palette_coding() and the
// reconstruction of a palette coding unit, and the palette predictor kept
// from one coding unit to the next. The syntax and its binarization are
// those of the extensions' reference decoder, HM-16.21+SCM-8.8
// (TDecSbac::parsePaletteModeSyntax, TDecCu::xDecodePaletteTexture,
// TComDataCU::saveLastPaletteInLcuFinal and TDecSlice), whose output the
// conformance streams' checksums are of.

// maxPalettePredictor bounds PaletteMaxPredictorSize, and maxPalette
// palette_max_size (7.4.3.2.3).
const (
	maxPalettePredictor = 128
	maxPalette          = 64
)

// palettePredictor is the palette predictor: PredictorPaletteSize entries
// of each component.
type palettePredictor struct {
	n int
	e [3][maxPalettePredictor]uint16
}

// paletteScratch is the room the index map of a palette coding unit is
// decoded in, in the order of its traverse scan (the scan's own
// coordinates, before the transpose): the index of each sample, whether
// its run copies from above, whether it is an escape sample, and the
// escape values of each component in the coding unit's own coordinates.
type paletteScratch struct {
	level  [32 * 32]uint8
	above  [32 * 32]bool
	escape [32 * 32]bool
	escVal [3][32 * 32]int32
	idx    [32 * 32]uint8
}

// travScans are the traverse scans of 8x8, 16x16 and 32x32 blocks: raster
// positions, left to right on even rows and right to left on odd ones.
var travScans [3][]uint16

func init() {
	for l := range travScans {
		n := 8 << l
		sc := make([]uint16, 0, n*n)
		for y := range n {
			for x := range n {
				if y&1 == 1 {
					x = n - 1 - x
				}
				sc = append(sc, uint16(y*n+x))
			}
		}
		travScans[l] = sc
	}
}

// resetPalette initializes the palette predictor (9.3.2.3): from the
// initializers of the PPS, or else of the SPS, or empty.
func (s *sliceDec) resetPalette() {
	s.pal.n = 0
	sps, pps := s.p.spsSCC, s.p.ppsSCC
	if sps == nil || !sps.PaletteMode {
		return
	}
	init := sps.PredictorInit
	if pps != nil && pps.PredictorInitPresent {
		init = pps.PredictorInit
	}
	if len(init) == 0 {
		return
	}
	n := min(len(init[0]), sps.PaletteMaxPredictorSize)
	for c := range s.p.comps() {
		if c < len(init) {
			copy(s.pal.e[c][:n], init[c])
		} else {
			clear(s.pal.e[c][:n])
		}
	}
	s.pal.n = n
}

// comps is the number of color components of the picture.
func (p *picture) comps() int {
	if p.chroma {
		return 3
	}
	return 1
}

// egk decodes a k-th order Exp-Golomb bypass code (9.3.3.5).
func (s *sliceDec) egk(k int) (int, error) {
	v := 0
	for s.c.Bypass() == 1 {
		v += 1 << k
		if k++; k > 24 {
			return 0, fmt.Errorf("%w: an Exp-Golomb code too long", errSyntax)
		}
	}
	return v + s.c.Bypasses(k), nil
}

// truncBin decodes a truncated binary code of n values, 0 to n - 1 (the
// TB binarization of the screen content extensions): k = Floor(Log2(n))
// bins, and one more for the values from 2^(k+1) - n on.
func (s *sliceDec) truncBin(n int) int {
	if n <= 1 {
		return 0
	}
	k := bits.Len(uint(n)) - 1
	u := 1<<(k+1) - n
	v := s.c.Bypasses(k)
	if v >= u {
		v = (v<<1 | s.c.Bypass()) - u
	}
	return v
}

// paletteRun decodes palette_run_prefix and palette_run_suffix, a run of
// at most maxRun after an index whose coded value is idx or, when above,
// after a copy from above: the number of bins of the value's most
// significant bit plus one, truncated unary with contexts for the first
// five, then the bits below it.
func (s *sliceDec) paletteRun(above bool, idx, maxRun int) int {
	if maxRun <= 0 {
		return 0
	}
	n := bits.Len(uint(maxRun))
	msb := 0
	for msb < n {
		var b int
		switch {
		case msb > 4:
			b = s.c.Bypass()
		case above:
			b = s.dec(ctxRunAbove + [5]int{0, 1, 1, 2, 2}[msb])
		case msb > 0:
			b = s.dec(ctxRunIndex + [5]int{0, 3, 3, 4, 4}[msb])
		case idx < 1:
			b = s.dec(ctxRunIndex)
		case idx < 3:
			b = s.dec(ctxRunIndex + 1)
		default:
			b = s.dec(ctxRunIndex + 2)
		}
		if b == 0 {
			break
		}
		msb++
	}
	switch {
	case msb <= 1:
		return msb
	case msb < n:
		return 1<<(msb-1) | s.c.Bypasses(msb-1)
	}
	base := 1 << (n - 1)
	return base + s.truncBin(maxRun+1-base)
}

// paletteCU decodes palette_coding() of the coding unit at (x0, y0), of
// 1 << log2 samples, reconstructs it, and updates the palette predictor.
func (s *sliceDec) paletteCU(x0, y0, log2 int) error {
	p, scc := s.p, s.p.spsSCC
	if log2 < 3 || log2 > 5 {
		return fmt.Errorf("%w: a palette coding unit of %d samples", errSyntax, 1<<log2)
	}
	if s.palBuf == nil {
		s.palBuf = new(paletteScratch)
	}
	ps := s.palBuf
	n := 1 << log2
	total := n * n
	comps := p.comps()
	maxSize := scc.PaletteMaxSize
	// The entries reused from the predictor, in its order, then the new
	// ones (7.3.8.13).
	var pal [3][maxPalette]uint16
	var reused [maxPalettePredictor]bool
	size := 0
	prev := &s.pal
	if prev.n > 0 {
		v, err := s.egk(0)
		if err != nil {
			return err
		}
		if v != 1 {
			for i := 0; i < prev.n && size < maxSize; i++ {
				if i > 0 {
					if v, err = s.egk(0); err != nil {
						return err
					}
				}
				if v == 1 {
					break
				}
				if v > 0 {
					i += v - 1
				}
				if i >= prev.n {
					return fmt.Errorf("%w: palette_predictor_run past the predictor", errSyntax)
				}
				reused[i] = true
				size++
			}
		}
		k := 0
		for i := range prev.n {
			if reused[i] {
				for c := range comps {
					pal[c][k] = prev.e[c][i]
				}
				k++
			}
		}
	}
	if size < maxSize {
		v, err := s.egk(0)
		if err != nil {
			return err
		}
		if v > maxSize-size {
			return fmt.Errorf("%w: a palette of more than %d entries", errSyntax, maxSize)
		}
		for c := range comps {
			bd := p.depth(c)
			for i := size; i < size+v; i++ {
				pal[c][i] = uint16(s.c.Bypasses(bd))
			}
		}
		size += v
	}
	escape := true // palette_escape_val_present_flag, 1 when not coded
	if size > 0 {
		escape = s.c.Bypass() == 1
	}
	maxIdx := size // MaxPaletteIndex + 1
	if escape {
		maxIdx++
	}
	transpose, lastAbove := false, false
	numIdx, copyRuns := 0, -1
	if maxIdx > 1 {
		v, err := s.remaining(3+maxIdx>>3, false, 0)
		if err != nil {
			return err
		}
		if numIdx = v + 1; numIdx > total {
			return fmt.Errorf("%w: %d palette indices in %d samples", errSyntax, numIdx, total)
		}
		copyRuns = numIdx
		for k := range numIdx {
			adj := 1
			if k == 0 {
				adj = 0
			}
			ps.idx[k] = uint8(s.truncBin(maxIdx - adj))
		}
		lastAbove = s.dec(ctxCopyAbove) == 1
		transpose = s.dec(ctxPaletteTransp) == 1
	}
	if escape {
		if err := s.qpDeltaCoding(); err != nil {
			return err
		}
		if !s.bypass {
			s.chromaQPOffsetCoding()
		}
	}
	scan := travScans[log2-3]
	next := 0
	for i := 0; i < total; {
		t := int(scan[i])
		above := false
		if maxIdx > 1 && t >= n && !ps.above[scan[i-1]] {
			if copyRuns != 0 && i < total-1 {
				above = s.dec(ctxCopyAbove) == 1
			} else {
				above = copyRuns == 0
			}
		}
		ps.above[t] = above
		cur := 0 // the index as coded
		if !above {
			if next < numIdx {
				cur, next = int(ps.idx[next]), next+1
			}
			lvl := cur
			if i > 0 {
				// The index differs from the one the previous sample ends
				// with (7.4.9.13).
				ref := int(ps.level[scan[i-1]])
				if ps.above[scan[i-1]] {
					ref = int(ps.level[t-n])
				}
				if cur >= ref {
					lvl++
				}
			}
			if lvl >= max(maxIdx, 1) {
				return fmt.Errorf("%w: palette index %d of %d", errSyntax, lvl, maxIdx)
			}
			ps.level[t] = uint8(lvl)
			ps.escape[t] = lvl == size
		} else {
			ps.level[t], ps.escape[t] = ps.level[t-n], ps.escape[t-n]
		}
		run := total - i - 1
		if maxIdx > 1 {
			if !above {
				copyRuns--
			}
			if copyRuns != 0 || above != lastAbove {
				maxRun := total - copyRuns - i - 1
				if lastAbove {
					maxRun--
				}
				if run = s.paletteRun(above, cur, maxRun); i+run >= total {
					return fmt.Errorf("%w: a palette run past the coding unit", errSyntax)
				}
			}
		}
		for k := 1; k <= run; k++ {
			t2 := int(scan[i+k])
			ps.above[t2] = above
			if above {
				ps.level[t2], ps.escape[t2] = ps.level[t2-n], ps.escape[t2-n]
			} else {
				ps.level[t2], ps.escape[t2] = ps.level[t], ps.escape[t]
			}
		}
		i += run + 1
	}
	// palette_escape_val of each component, in scan order.
	for c := range comps {
		bd := p.depth(c)
		sw, sh := 0, 0
		if c > 0 {
			sw, sh = p.sw, p.sh
		}
		for i := range total {
			t := int(scan[i])
			if !ps.escape[t] {
				continue
			}
			x, y := t%n, t/n
			if transpose {
				x, y = y, x
			}
			if x&(1<<sw-1) != 0 || y&(1<<sh-1) != 0 {
				continue
			}
			var v int
			if s.bypass {
				v = s.c.Bypasses(bd)
			} else {
				var err error
				if v, err = s.egk(3); err != nil {
					return err
				}
				if v >= 1<<(bd+1) {
					return fmt.Errorf("%w: palette_escape_val %d", errSyntax, v)
				}
			}
			ps.escVal[c][(y>>sh)*(n>>sw)+x>>sw] = int32(v)
		}
	}
	s.paletteSamples(x0, y0, log2, transpose, &pal)
	// The predictor for the next palette coding unit: this palette, then
	// the entries of the last predictor it did not reuse (9.3.2.3,
	// TComDataCU::saveLastPaletteInLcuFinal).
	var np palettePredictor
	maxPred := scc.PaletteMaxPredictorSize
	k := min(size, maxPred)
	for c := range comps {
		copy(np.e[c][:k], pal[c][:k])
	}
	for i := 0; i < prev.n && k < maxPred; i++ {
		if !reused[i] {
			for c := range comps {
				np.e[c][k] = prev.e[c][i]
			}
			k++
		}
	}
	np.n = k
	s.pal = np
	return nil
}

// paletteSamples writes the samples of a palette coding unit: the palette
// entry of each index, and the escape values, scaled unless the coding
// unit is transquant bypass (8.4.4.2.7).
func (s *sliceDec) paletteSamples(x0, y0, log2 int, transpose bool, pal *[3][maxPalette]uint16) {
	p, ps := s.p, s.palBuf
	n := 1 << log2
	for c := range p.comps() {
		plane, stride := p.plane(c)
		sw, sh := 0, 0
		if c > 0 {
			sw, sh = p.sw, p.sh
		}
		maxV := int64(1)<<p.depth(c) - 1
		qp := s.qpOf(c)
		ls := int64(levelScale[qp%6]) << (qp / 6)
		w := n >> sw
		for y := range n >> sh {
			row := plane[(y0>>sh+y)*stride+x0>>sw:]
			for x := range w {
				lx, ly := x<<sw, y<<sh
				t := ly*n + lx
				if transpose {
					t = lx*n + ly
				}
				if !ps.escape[t] {
					row[x] = pal[c][ps.level[t]]
					continue
				}
				v := int64(ps.escVal[c][y*w+x])
				if !s.bypass {
					v = min(max((v*ls+32)>>6, 0), maxV)
				}
				row[x] = uint16(v)
			}
		}
	}
}
