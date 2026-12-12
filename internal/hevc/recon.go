package hevc

import (
	"fmt"
	"slices"

	"github.com/amrshadid/go-dicom/internal/video"
)

// plane returns component c of the picture's frame and its stride.
func (p *picture) plane(c int) ([]uint16, int) {
	f := p.frame
	switch c {
	case 1:
		return f.cb, f.cStride
	case 2:
		return f.cr, f.cStride
	}
	return f.y, f.yStride
}

// depth is the bit depth of component c.
func (p *picture) depth(c int) int {
	if c == 0 {
		return p.bdY
	}
	return p.bdC
}

// predict writes the intra prediction of the nxn block of component c at
// (xT, yT), n = 1 << log2, in that component's samples (8.4.4.2).
func (s *sliceDec) predict(xT, yT, log2, c, mode int) {
	p := s.p
	n := 1 << log2
	plane, stride := p.plane(c)
	bd := p.depth(c)
	sw, sh := 0, 0
	if c > 0 {
		sw, sh = p.sw, p.sh
	}
	// ref holds p[-1][2n-1] up to p[-1][0], then p[-1][-1], then p[0][-1]
	// to p[2n-1][-1]: the order of the substitution of 8.4.4.2.2.
	var ref, filt [4*32 + 1]int32
	var have [4*32 + 1]bool
	last := 4 * n
	found := false
	xCur, yCur := xT<<sw, yT<<sh
	for k := 0; k <= last; k++ {
		var x, y int
		switch {
		case k < 2*n:
			x, y = xT-1, yT+2*n-1-k
		case k == 2*n:
			x, y = xT-1, yT-1
		default:
			x, y = xT+k-2*n-1, yT-1
		}
		if p.available(xCur, yCur, x<<sw, y<<sh) &&
			(!p.pps.ConstrainedIntraPred || p.intra[p.at4(x<<sw, y<<sh)]) {
			ref[k], have[k], found = int32(plane[y*stride+x]), true, true
		}
	}
	if !found {
		for k := 0; k <= last; k++ {
			ref[k] = 1 << (bd - 1)
		}
	} else {
		if !have[0] {
			for k := 1; k <= last; k++ {
				if have[k] {
					ref[0] = ref[k]
					break
				}
			}
		}
		for k := 1; k <= last; k++ {
			if !have[k] {
				ref[k] = ref[k-1]
			}
		}
	}
	// 8.4.4.2.3: filtering of neighboring samples.
	if !p.sps.IntraSmoothingDisabled && (c == 0 || p.cat == 3) && mode != 1 && n != 4 {
		dist := min(abs(mode-26), abs(mode-10))
		thres := 0 // intraHorVerDistThres[nTbS]
		switch n {
		case 8:
			thres = 7
		case 16:
			thres = 1
		}
		if dist > thres {
			corner, bottom, right := ref[2*n], ref[0], ref[last]
			thr := int32(1) << (bd - 5)
			if p.sps.StrongIntraSmooth && c == 0 && n == 32 && abs32(corner+right-2*ref[3*n]) < thr &&
				abs32(corner+bottom-2*ref[n]) < thr {
				filt[0], filt[2*n], filt[last] = bottom, corner, right
				for i := range 63 {
					filt[63-i] = ((63-int32(i))*corner + (int32(i)+1)*bottom + 32) >> 6
					filt[65+i] = ((63-int32(i))*corner + (int32(i)+1)*right + 32) >> 6
				}
			} else {
				filt[0], filt[last] = ref[0], ref[last]
				for k := 1; k < last; k++ {
					filt[k] = (ref[k-1] + 2*ref[k] + ref[k+1] + 2) >> 2
				}
			}
			ref = filt
		}
	}
	left := func(y int) int32 { return ref[2*n-1-y] } // p[-1][y], y from -1
	top := func(x int) int32 { return ref[2*n+1+x] }  // p[x][-1], x from -1
	maxV := int32(1)<<bd - 1
	out := plane[yT*stride+xT:]
	switch mode {
	case 0: // planar (8.4.4.2.4)
		for y := range n {
			for x := range n {
				v := (int32(n-1-x)*left(y) + int32(x+1)*top(n) + int32(n-1-y)*top(x) + int32(y+1)*left(n) +
					int32(n)) >> (log2 + 1)
				out[y*stride+x] = uint16(v)
			}
		}
	case 1: // DC (8.4.4.2.5)
		var sum int32
		for i := range n {
			sum += top(i) + left(i)
		}
		dc := (sum + int32(n)) >> (log2 + 1)
		for y := range n {
			for x := range n {
				out[y*stride+x] = uint16(dc)
			}
		}
		if c == 0 && n < 32 && !s.noBoundaryFilter() {
			out[0] = uint16((left(0) + 2*dc + top(0) + 2) >> 2)
			for x := 1; x < n; x++ {
				out[x] = uint16((top(x) + 3*dc + 2) >> 2)
			}
			for y := 1; y < n; y++ {
				out[y*stride] = uint16((left(y) + 3*dc + 2) >> 2)
			}
		}
	default: // angular (8.4.4.2.6)
		angle := intraPredAngle[mode]
		var line [3*32 + 2]int32 // ref[] of 8-48 and 8-56, from index -n
		vertical := mode >= 18
		main, side := top, left
		if !vertical {
			main, side = left, top
		}
		for x := 0; x <= n; x++ {
			line[n+x] = main(x - 1)
		}
		if angle < 0 {
			if lo := (n * angle) >> 5; lo < -1 {
				for x := lo; x <= -1; x++ {
					line[n+x] = side(-1 + (x*invAngle[mode]+128)>>8)
				}
			}
		} else {
			for x := n + 1; x <= 2*n; x++ {
				line[n+x] = main(x - 1)
			}
		}
		for j := range n {
			idx, fact := ((j+1)*angle)>>5, int32(((j+1)*angle)&31)
			for i := range n {
				k := n + i + idx + 1
				v := line[k]
				if fact != 0 {
					v = ((32-fact)*line[k] + fact*line[k+1] + 16) >> 5
				}
				if vertical {
					out[j*stride+i] = uint16(v)
				} else {
					out[i*stride+j] = uint16(v)
				}
			}
		}
		// implicit_rdpcm_enabled_flag turns the edge filters off in a
		// transquant-bypass coding unit (disableIntraBoundaryFilter).
		edgeFilters := (!s.bypass || !p.sps.ImplicitRDPCM) && !s.noBoundaryFilter()
		if c == 0 && n < 32 && edgeFilters {
			switch mode {
			case 26:
				for y := range n {
					out[y*stride] = uint16(clip(top(0)+(left(y)-left(-1))>>1, maxV))
				}
			case 10:
				for x := range n {
					out[x] = uint16(clip(left(0)+(top(x)-top(-1))>>1, maxV))
				}
			}
		}
	}
}

// noBoundaryFilter is intra_boundary_filtering_disabled_flag: the DC
// and angular predictions keep their edges unfiltered.
func (s *sliceDec) noBoundaryFilter() bool {
	return s.p.spsSCC != nil && s.p.spsSCC.IntraBoundaryFilteringDisabled
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// clip is Clip3(0, maxV, v).
func clip(v, maxV int32) int32 {
	if v < 0 {
		return 0
	}
	if v > maxV {
		return maxV
	}
	return v
}

// clipCoeff is Clip3(CoeffMin, CoeffMax, v) for coefficients of the
// dynamic range rng: 15 bits, or with extended_precision_processing_flag
// Max(15, BitDepth + 6) (7-27 to 7-30).
func clipCoeff(v int64, rng uint) int32 {
	lo := -int64(1) << rng
	if v < lo {
		return int32(lo)
	}
	if hi := int64(1)<<rng - 1; v > hi {
		return int32(hi)
	}
	return int32(v)
}

// coeffRange is log2 of the dynamic range of the coefficients of
// component c.
func (p *picture) coeffRange(c int) uint {
	if p.sps.ExtendedPrecision {
		return uint(max(15, p.depth(c)+6))
	}
	return 15
}

// residual decodes residual_coding() of the nxn block of component c at
// (xT, yT) and adds the residual to its prediction (8.6): scaled and
// transformed, or transform skipped, or as it is in a transquant-bypass
// coding unit; then the residual DPCM of the range extensions, and the
// cross-component prediction of a chroma block (8.6.6).
func (s *sliceDec) residual(xT, yT, log2, c, predMode int) error {
	tc, err := s.residualCoding(log2, c, predMode)
	if err != nil {
		return err
	}
	p, sps, pps := s.p, s.p.sps, s.p.pps
	qp := s.qpOf(c)
	n := 1 << log2
	co := s.coeff[:n*n]
	bd := p.depth(c)
	rng := p.coeffRange(c)
	// The rotation and the residual DPCM of a block left untransformed
	// (8.6.2, 8.6.8).
	rot := sps.TransformSkipRotation && log2 == 2 && s.intra
	dir := tc.rdpcm
	if s.intra && sps.ImplicitRDPCM && (tc.ts || s.bypass) {
		switch predMode {
		case 10:
			dir = rdpcmHorizontal
		case 26:
			dir = rdpcmVertical
		}
	}
	switch {
	case s.bypass:
		if rot {
			slices.Reverse(co)
		}
	case tc.ts:
		// tsShift and the bdShift of 8.6.4.2 with extended precision come
		// to one shift: the transform shift, at least 0 there.
		shift := int(rng) - bd - log2
		if sps.ExtendedPrecision {
			shift = max(0, shift)
		}
		s.scale(co, log2, c, qp, 10-shift, log2 > 2, rng)
		if rot {
			slices.Reverse(co)
		}
		if shift > 0 {
			round := int32(1) << (shift - 1)
			for i, v := range co {
				co[i] = (v + round) >> shift
			}
		} else {
			for i, v := range co {
				co[i] = v << -shift
			}
		}
	default:
		s.scale(co, log2, c, qp, bd+log2+10-int(rng), false, rng)
		s.inverseTransform(co, log2, s.intra && c == 0 && log2 == 2, int(rng)+5-bd, rng)
	}
	switch dir {
	case rdpcmHorizontal:
		for y := range n {
			for x := 1; x < n; x++ {
				co[y*n+x] += co[y*n+x-1]
			}
		}
	case rdpcmVertical:
		for i := n; i < n*n; i++ {
			co[i] += co[i-n]
		}
	}
	if pps.CrossComponentPrediction {
		if c == 0 {
			copy(s.resY[:], co)
		} else if s.resScale != 0 {
			s.crossComponent(co)
		}
	}
	s.addResidual(xT, yT, n, c, co)
	return nil
}

// qpOf is Qp′Y, Qp′Cb or Qp′Cr of the current coding unit (8.6.1). With
// tu_residual_act_flag it is that of the color transform's offsets, as
// the reference decoder of the screen content extensions derives it
// (QpParam of TComTrQuant.cpp): for luma Clip3(0, 51 + QpBdOffsetY, QpY +
// QpBdOffsetY + PpsActQpOffsetY + slice_act_y_qp_offset), for chroma the
// ACT offsets in place of pps_cb_qp_offset and slice_cb_qp_offset.
func (s *sliceDec) qpOf(c int) int {
	p, pps, h := s.p, s.p.pps, s.h
	var off int
	switch {
	case s.act && c == 0:
		return min(max(s.cuQP+s.qpBdY+p.ppsSCC.ACTQPOffset[0]+h.ACTQPOffset[0], 0), 51+s.qpBdY)
	case c == 0:
		return s.cuQP + s.qpBdY
	case s.act:
		off = p.ppsSCC.ACTQPOffset[c] + h.ACTQPOffset[c]
	case c == 1:
		off = pps.CbQPOffset + h.CbQPOffset
	default:
		off = pps.CrQPOffset + h.CrQPOffset
	}
	if c == 1 {
		off += s.cuOffCb
	} else {
		off += s.cuOffCr
	}
	qpi := min(max(s.cuQP+off, -s.qpBdC), 57)
	if p.cat == 1 {
		return chromaQP(qpi) + s.qpBdC
	}
	return min(qpi, 51) + s.qpBdC
}

// inverseACT is the residual modification process for blocks using the
// inverse adaptive color transform (8.6.8 of the screen content
// extensions, TComYuv::convert of its reference decoder): the YCgCo
// residuals of the transform unit at (x0, y0) of a 4:4:4 picture become
// those of the three components, which are added to the predictions.
// Transquant bypass uses the lossless transform, YCgCo-R.
func (s *sliceDec) inverseACT(x0, y0, log2 int) {
	p := s.p
	n := 1 << log2
	r := s.actRes
	clipTo := func(v int64, rng uint) int64 { return int64(clipCoeff(v, rng)) }
	rngY, rngC := p.coeffRange(0), p.coeffRange(1)
	shY, shC := 0, 0
	if !s.bypass {
		bd := max(p.bdY, p.bdC)
		shY, shC = bd-p.bdY, bd-p.bdC
	}
	round := func(v int64, sh int) int32 {
		if sh == 0 {
			return int32(v)
		}
		return int32((v + 1<<(sh-1)) >> sh)
	}
	for i := range n * n {
		y := clipTo(int64(r[0][i]), rngY)
		cg := clipTo(int64(r[1][i]), rngC)
		co := clipTo(int64(r[2][i]), rngC)
		if !s.bypass {
			y <<= shY
			cg <<= shC + 1
			co <<= shC + 1
		}
		t := y - cg>>1
		g := clipTo(cg+t, rngY)
		b := clipTo(t-co>>1, rngC)
		rr := clipTo(co+b, rngC)
		r[0][i], r[1][i], r[2][i] = round(g, shY), round(b, shC), round(rr, shC)
	}
	s.act = false
	for c := range 3 {
		s.addResidual(x0, y0, n, c, r[c][:n*n])
	}
}

// crossComponent adds to the residual co of a chroma block the part
// ResScaleVal gives it of the luma residual (7-60, 8.6.6).
func (s *sliceDec) crossComponent(co []int32) {
	p := s.p
	bdY, bdC := p.bdY, p.bdC
	for i := range co {
		co[i] += int32((int64(s.resScale) * ((int64(s.resY[i]) << bdC) >> bdY)) >> 3)
	}
}

// addResidual adds the nxn residual co to the samples of component c at
// (xT, yT).
func (s *sliceDec) addResidual(xT, yT, n, c int, co []int32) {
	p := s.p
	if s.act {
		// Held for the inverse color transform; the blocks of a 4:4:4
		// transform unit all have its position and size.
		copy(s.actRes[c][:n*n], co)
		return
	}
	plane, stride := p.plane(c)
	maxV := int32(1)<<p.depth(c) - 1
	for y := range n {
		row := plane[(yT+y)*stride+xT:]
		for x := range n {
			row[x] = uint16(clip(int32(row[x])+co[y*n+x], maxV))
		}
	}
}

// The directions of the residual DPCM.
const (
	rdpcmNone = iota
	rdpcmHorizontal
	rdpcmVertical
)

// scale is the scaling process for transform coefficients (8.6.3), with
// bdShift and the coefficient range rng; flat uses m = 16 for every
// coefficient, as a transform skipped block larger than 4x4 does
// (scaling_list_enabled_flag notwithstanding).
func (s *sliceDec) scale(co []int32, log2, c, qp, bdShift int, flat bool, rng uint) {
	ls := int64(levelScale[qp%6]) << (qp / 6)
	var m []uint8
	if s.scaling != nil && !flat {
		if s.intra {
			m = s.scaling.m[log2-2][c][:]
		} else {
			m = s.scaling.m[log2-2][3+c][:]
		}
	}
	for i, v := range co {
		if v == 0 {
			continue
		}
		f := int64(16)
		if m != nil {
			f = int64(m[i])
		}
		x := int64(v) * f * ls
		if bdShift > 0 {
			x = (x + int64(1)<<(bdShift-1)) >> bdShift
		} else {
			x <<= -bdShift
		}
		co[i] = clipCoeff(x, rng)
	}
}

// inverseTransform is the transformation process for scaled transform
// coefficients (8.6.4.2): columns, then rows, the DST for a 4x4 intra luma
// block and the DCT otherwise. The first stage's values are clipped to the
// coefficient range rng.
func (s *sliceDec) inverseTransform(co []int32, log2 int, useDST bool, bdShift int, rng uint) {
	n := 1 << log2
	step := 32 >> log2
	mat := func(freq, pos int) int32 { return dct[freq*step][pos] }
	if useDST {
		mat = func(freq, pos int) int32 { return dst[freq][pos] }
	}
	// The last row holding a coefficient bounds the first stage.
	rows := 0
	for j := n - 1; j >= 0 && rows == 0; j-- {
		for x := range n {
			if co[j*n+x] != 0 {
				rows = j + 1
				break
			}
		}
	}
	tmp := s.tmp[:n*n]
	for x := range n {
		for y := range n {
			var sum int64
			for j := range rows {
				if v := co[j*n+x]; v != 0 {
					sum += int64(mat(j, y)) * int64(v)
				}
			}
			tmp[y*n+x] = clipCoeff((sum+64)>>7, rng)
		}
	}
	round := int64(1) << (bdShift - 1)
	for y := range n {
		r := tmp[y*n : y*n+n]
		for x := range n {
			var sum int64
			for j, v := range r {
				if v != 0 {
					sum += int64(mat(j, x)) * int64(v)
				}
			}
			co[y*n+x] = int32((sum + round) >> bdShift)
		}
	}
}

// scalingFactors are ScalingFactor (7.4.5) for the blocks of a 4:2:0
// picture, by log2 size less 2 and matrixId (the intra Y, Cb and Cr, then
// the inter ones), each in raster order.
type scalingFactors struct {
	m [4][6][1024]uint8
}

// newScalingFactors expands the scaling lists l.
func newScalingFactors(l *video.HEVCScalingList) *scalingFactors {
	f := &scalingFactors{}
	for size := range 4 {
		n := 4 << size
		for c := range 6 {
			list, dc := l.List[size][c], l.DC[size][c]
			coded, rep := scans[2][0], 1 // 4x4 lists in 4x4 diagonal order
			if size > 0 {
				coded, rep = scans[3][0], n/8
			}
			if size == 3 && c%3 > 0 {
				// A 32x32 chroma block, of 4:4:4: the 16x16 list (7.4.5).
				list, dc = l.List[2][c], l.DC[2][c]
			}
			for i, pos := range coded {
				for j := range rep {
					for k := range rep {
						x, y := int(pos[0])*rep+k, int(pos[1])*rep+j
						f.m[size][c][y*n+x] = list[i]
					}
				}
			}
			if size >= 2 {
				f.m[size][c][0] = dc
			}
		}
	}
	return f
}

// codedBlock is what residual_coding() tells of a block besides its
// coefficients: transform_skip_flag, and the direction explicit_rdpcm_flag
// and explicit_rdpcm_dir_flag give.
type codedBlock struct {
	ts    bool
	rdpcm int
}

// residualCoding decodes residual_coding() (7.3.8.11) into s.coeff, in
// raster order.
func (s *sliceDec) residualCoding(log2, c, predMode int) (codedBlock, error) {
	p, sps, pps := s.p, s.p.sps, s.p.pps
	n := 1 << log2
	co := s.coeff[:n*n]
	clear(co)
	var tc codedBlock
	if pps.TransformSkip && !s.bypass && log2 <= pps.Log2MaxTransformSkipSize {
		tc.ts = s.dec(ctxTransformSkip+min(c, 1)) == 1
	}
	if !s.intra && sps.ExplicitRDPCM && (tc.ts || s.bypass) && s.dec(ctxExplicitRDPCM+min(c, 1)) == 1 {
		tc.rdpcm = rdpcmHorizontal + s.dec(ctxRDPCMDir+min(c, 1))
	}
	ts := tc.ts
	untransformed := ts || s.bypass
	// transform_skip_context_enabled_flag gives the significance of an
	// untransformed block one context of its own (9.3.4.2.5).
	tsCtx := sps.TransformSkipContext && untransformed
	// Sign data hiding is off for blocks the residual DPCM codes (7.3.8.11).
	noHiding := s.bypass || tc.rdpcm != rdpcmNone ||
		s.intra && sps.ImplicitRDPCM && ts && (predMode == 10 || predMode == 26)
	// The Rice parameter statistics of 9.3.3.11: StatCoeff[sbType].
	var stat *uint8
	if sps.PersistentRiceAdaptation {
		sbType := 0
		if c > 0 {
			sbType = 2
		}
		if untransformed {
			sbType++
		}
		stat = &s.ctx[ctxStatCoeff+sbType]
	}
	rng := p.coeffRange(c)
	// last_sig_coeff_x/y_prefix and suffix (9.3.4.2.3).
	off, shift := 3*(log2-2)+((log2-1)>>2), (log2+1)>>2
	if c > 0 {
		off, shift = 15, log2-2
	}
	maxPrefix := log2<<1 - 1
	px, py := 0, 0
	for px < maxPrefix && s.dec(ctxLastX+off+px>>shift) == 1 {
		px++
	}
	for py < maxPrefix && s.dec(ctxLastY+off+py>>shift) == 1 {
		py++
	}
	last := func(prefix int) int {
		if prefix <= 3 {
			return prefix
		}
		k := prefix>>1 - 1
		return 1<<k*(2+prefix&1) + s.c.Bypasses(k)
	}
	lastX, lastY := last(px), last(py)
	scanIdx := 0
	if s.intra && (log2 == 2 || log2 == 3 && (c == 0 || s.p.cat == 3)) {
		switch {
		case predMode >= 6 && predMode <= 14:
			scanIdx = 2
		case predMode >= 22 && predMode <= 30:
			scanIdx = 1
		}
	}
	if scanIdx == 2 {
		lastX, lastY = lastY, lastX
	}
	if lastX >= n || lastY >= n {
		return tc, fmt.Errorf("%w: the last coefficient lies outside its block", errSyntax)
	}
	sub, in4 := scans[log2-2][scanIdx], scans[2][scanIdx]
	lastSub, lastPos := 0, 0
	for i, q := range sub {
		if int(q[0]) == lastX>>2 && int(q[1]) == lastY>>2 {
			lastSub = i
		}
	}
	for i, q := range in4 {
		if int(q[0]) == lastX&3 && int(q[1]) == lastY&3 {
			lastPos = i
		}
	}
	w := 1 << (log2 - 2) // sub-blocks on a side
	var csbf [64]bool
	firstSet, lastG1Ctx := true, 1
	for i := lastSub; i >= 0; i-- {
		xS, yS := int(sub[i][0]), int(sub[i][1])
		right := xS < w-1 && csbf[yS*8+xS+1]
		below := yS < w-1 && csbf[(yS+1)*8+xS]
		inferDC := false
		if i < lastSub && i > 0 {
			ctx := 0
			if right || below {
				ctx = 1
			}
			if c > 0 {
				ctx += 2
			}
			csbf[yS*8+xS] = s.dec(ctxCodedSubBlock+ctx) == 1
			inferDC = true
		} else {
			csbf[yS*8+xS] = true
		}
		var sig [16]uint8 // scan positions of the significant coefficients, from the last
		nSig := 0
		start := 15
		if i == lastSub {
			start = lastPos - 1
			sig[0], nSig = uint8(lastPos), 1
		}
		if csbf[yS*8+xS] {
			prevCsbf := 0
			if right {
				prevCsbf |= 1
			}
			if below {
				prevCsbf |= 2
			}
			for k := start; k >= 0; k-- {
				xP, yP := int(in4[k][0]), int(in4[k][1])
				if k == 0 && inferDC {
					sig[nSig], nSig = 0, nSig+1
					break
				}
				xC, yC := xS<<2+xP, yS<<2+yP
				var sigCtx int
				switch {
				case tsCtx:
					sigCtx = 42
					if c > 0 {
						sigCtx = 16
					}
				case log2 == 2:
					sigCtx = int(ctxIdxMap[yC<<2+xC])
				case xC+yC == 0:
					sigCtx = 0
				default:
					switch prevCsbf {
					case 0:
						switch {
						case xP+yP == 0:
							sigCtx = 2
						case xP+yP < 3:
							sigCtx = 1
						}
					case 1:
						sigCtx = max(2-yP, 0)
					case 2:
						sigCtx = max(2-xP, 0)
					default:
						sigCtx = 2
					}
					if c == 0 {
						if xS+yS > 0 {
							sigCtx += 3
						}
						if log2 == 3 {
							if scanIdx == 0 {
								sigCtx += 9
							} else {
								sigCtx += 15
							}
						} else {
							sigCtx += 21
						}
					} else if log2 == 3 {
						sigCtx += 9
					} else {
						sigCtx += 12
					}
				}
				if c > 0 {
					sigCtx += 27
				}
				if s.dec(ctxSig+sigCtx) == 1 {
					sig[nSig], nSig = uint8(k), nSig+1
					inferDC = false
				}
			}
		}
		if nSig == 0 {
			continue
		}
		// coeff_abs_level_greater1_flag and greater2 (9.3.4.2.6, 9.3.4.2.7).
		ctxSet := 0
		if i > 0 && c == 0 {
			ctxSet = 2
		}
		if !firstSet && lastG1Ctx == 0 {
			ctxSet++
		}
		firstSet = false
		g1 := 1
		var gt1 [16]bool
		firstG1, nGt1 := -1, 0
		for k := range min(nSig, 8) {
			ctx := ctxSet*4 + min(3, g1)
			if c > 0 {
				ctx += 16
			}
			if s.dec(ctxGreater1+ctx) == 1 {
				gt1[k] = true
				nGt1++
				g1 = 0
				if firstG1 < 0 {
					firstG1 = k
				}
			} else if g1 > 0 {
				g1++
			}
		}
		lastG1Ctx = g1
		gt2 := false
		if firstG1 >= 0 {
			ctx := ctxSet
			if c > 0 {
				ctx += 4
			}
			gt2 = s.dec(ctxGreater2+ctx) == 1
		}
		if sps.CabacBypassAlignment && (nSig > 8 || gt2 || nGt1 > 1) {
			// The sub-block has escape data: its bypass bins are aligned
			// (9.3.4.3.6).
			s.c.Align()
		}
		hidden := pps.SignDataHiding && !noHiding && int(sig[0])-int(sig[nSig-1]) > 3
		nSigns := nSig
		if hidden {
			nSigns--
		}
		signs := s.c.Bypasses(nSigns) << (32 - nSigns)
		rice, sum := 0, 0
		if stat != nil {
			rice = int(*stat) / 4
		}
		first := stat != nil // the first coeff_abs_level_remaining of the sub-block updates StatCoeff
		for k := range nSig {
			base := 1
			if gt1[k] {
				base++
			}
			if k == firstG1 && gt2 {
				base++
			}
			threshold := 1
			if k < 8 {
				threshold = 2
				if k == firstG1 {
					threshold = 3
				}
			}
			level := base
			if base == threshold {
				rem, err := s.remaining(rice, sps.ExtendedPrecision, rng)
				if err != nil {
					return tc, err
				}
				level += rem
				if level > 3<<rice {
					if stat != nil {
						rice++
					} else {
						rice = min(rice+1, 4)
					}
				}
				if first {
					init := int(*stat) / 4
					switch {
					case rem >= 3<<init:
						*stat++
					case 2*rem < 1<<init && *stat > 0:
						*stat--
					}
					first = false
				}
			}
			v := int64(level)
			if k < nSigns && signs&(1<<(31-k)) != 0 {
				v = -v
			}
			if hidden {
				sum += level
				if k == nSig-1 && sum&1 == 1 {
					v = -v
				}
			}
			pos := in4[sig[k]]
			xC, yC := xS<<2+int(pos[0]), yS<<2+int(pos[1])
			co[yC*n+xC] = clipCoeff(v, rng)
		}
	}
	return tc, nil
}

// remaining decodes coeff_abs_level_remaining with Rice parameter rice
// (9.3.3.11), as palette_num_indices is too. When limited
// (extended_precision_processing_flag) the prefix is at most 32 - rng
// bins, rng the coefficient range, and the longest prefix is followed by
// rng bins.
func (s *sliceDec) remaining(rice int, limited bool, rng uint) (int, error) {
	if rice > 24 {
		return 0, fmt.Errorf("%w: a Rice parameter of %d", errSyntax, rice)
	}
	longest := 32 - int(rng)
	prefix := 0
	for (!limited || prefix < longest) && s.c.Bypass() == 1 {
		if prefix++; prefix > 32 {
			return 0, fmt.Errorf("%w: coeff_abs_level_remaining too long", errSyntax)
		}
	}
	if prefix <= 3 {
		return prefix<<rice + s.c.Bypasses(rice), nil
	}
	k := prefix - 3 + rice
	if limited && prefix == longest {
		k = int(rng)
	}
	if k > 24 {
		return 0, fmt.Errorf("%w: coeff_abs_level_remaining out of range", errSyntax)
	}
	return (1<<(prefix-3)+3-1)<<rice + s.c.Bypasses(k), nil
}
