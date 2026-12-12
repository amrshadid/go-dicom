package h264

import "github.com/amrshadid/go-dicom/internal/refpic"

// directMB is the state of a B slice's direct prediction (8.4.1.2): the
// mode, and the colocated picture, RefPicList1[0].
type directMB struct {
	spatial bool
	col     refEntry
	colFD   *frameData
	// colMbs and colSlices are the macroblocks and slices of the colocated
	// frame, of the current color plane.
	colMbs    []mbInfo
	colSlices []sliceParams
	// usable is set when the colocated picture's motion can be read: its
	// motion was read, and it is there.
	usable bool
	// colParity is the field of a colocated frame a frame macroblock
	// takes when the colocated macroblock is a field one (Table 8-6): the
	// one nearer in order, the bottom one when both are as near.
	colParity int
	// fieldOff moves a field picture from the field of its own parity to
	// the other of a frame decoded as two fields, when RefPicList1[0] is
	// that one.
	fieldOff int
}

// The values of vertMvScale (8.4.1.2.1).
const (
	oneToOne = iota
	frmToFld
	fldToFrm
)

// begin sets up the direct prediction of the slice s decodes.
func (dm *directMB) begin(s *sliceDecoder) error {
	*dm = directMB{spatial: s.h.DirectSpatialMVPred}
	if len(s.sp.lists[1]) == 0 || s.sp.lists[1][0].pic == nil {
		return nil
	}
	dm.col = s.sp.lists[1][0]
	dm.colFD = fdata(dm.col.pic)
	fd := dm.colFD
	p := s.p
	// The colocated macroblocks of a color plane are those of the same
	// plane of the colocated frame (7.4.3).
	mbs, slices := fd.planeOf(p.cp)
	dm.colMbs, dm.colSlices = *mbs, *slices
	dm.usable = fd.motion && !fd.nonExisting && fd.serial == dm.col.serial &&
		len(dm.colMbs) == p.w*p.sps.FrameHeightInMbs
	cur := p.poc
	top, bot := fd.poc[0]-cur, fd.poc[1]-cur
	dm.colParity = boolInt(max(top, -top) >= max(bot, -bot))
	if p.field && fd.fieldCoded {
		dm.fieldOff = int(dm.col.parity) - 1 - boolInt(p.bottom)
	}
	return nil
}

// colAt is the macroblock of the colocated frame in column x and row r of
// macroblocks counted as in a frame, a field macroblock's row being twice
// its row in its field plus its parity, as an MBAFF pair has them; and
// whether it is a field macroblock.
func (dm *directMB) colAt(w, x, r int) (*mbInfo, bool) {
	fd, mbs := dm.colFD, dm.colMbs
	switch {
	case fd.fieldCoded:
		return &mbs[r&1*len(mbs)/2+r>>1*w+x], true
	case fd.mbaff:
		m := &mbs[2*(r>>1*w+x)+r&1]
		return m, m.field
	}
	return &mbs[r*w+x], false
}

// colocated is the motion of the colocated 4x4 block of 4x4 block b4 of
// macroblock addr (8.4.1.2.1, Tables 8-6 and 8-8): its vector, unscaled,
// its reference index and the list they come from, -1 when its
// macroblock is intra coded; the macroblock, its parity when it is a field
// macroblock of an MBAFF frame (-1 otherwise), and vertMvScale.
func (s *sliceDecoder) colocated(addr, b4 int) (mv refpicMV, ref, list int, cm *mbInfo, colPar, scale int) {
	dm := &s.direct
	if !dm.usable {
		s.p.exact = false
		return refpicMV{}, -1, 0, nil, -1, oneToOne
	}
	xCol, yCol := b4&3*4, b4>>2*4
	if s.h.SPS.Direct8x8Inference {
		// The corner 4x4 block of the 8x8 block (8-185); frame_mbs_only
		// is 0 only with this inference.
		xCol, yCol = xCol>>3*12, yCol>>3*12
	}
	p := s.p
	// The current macroblock's column and row counted as colAt does.
	x, r := addr%p.w, addr/p.w
	switch {
	case p.mbaff:
		x, r = addr>>1%p.w, addr>>1/p.w*2+addr&1
	case p.field:
		r = 2*r + boolInt(p.bottom)
	}
	curField := p.field || p.mbaff && p.mbs[addr].field
	yM := yCol
	cm, colField := dm.colAt(p.w, x, r)
	switch {
	case colField && !curField:
		// A frame macroblock from a field: of the field nearer in order.
		yM, scale = 8*(r&1)+4*(yCol/8), fldToFrm
		r = r&^1 + dm.colParity
		cm, _ = dm.colAt(p.w, x, r)
	case colField:
		r += dm.fieldOff
		cm, _ = dm.colAt(p.w, x, r)
	case curField:
		// A field macroblock from the frame macroblocks of a pair.
		r = r&^1 + yCol/8
		cm, _ = dm.colAt(p.w, x, r)
		yM, scale = 2*yCol%16, frmToFld
	}
	colPar = -1
	if dm.colFD.mbaff && cm.field {
		colPar = r & 1
	}
	if cm.isIntra() {
		return refpicMV{}, -1, 0, cm, colPar, scale
	}
	b4 = yM>>2<<2 | xCol>>2
	b8 := yM>>3<<1 | xCol>>3
	if r := cm.refIdx[0][b8]; r >= 0 {
		return cm.mv[0][b4], int(r), 0, cm, colPar, scale
	}
	return cm.mv[1][b4], int(cm.refIdx[1][b8]), 1, cm, colPar, scale
}

// predictDirect works out the motion of the 8x8 blocks of macroblock m in
// mask, which are predicted in direct mode (8.4.1.2).
func (s *sliceDecoder) predictDirect(addr int, m *mbInfo, mask uint8) {
	if s.direct.spatial {
		s.spatialDirect(addr, m, mask)
	} else {
		s.temporalDirect(addr, m, mask)
	}
}

// b4In is the raster index of 4x4 block k, in raster order, of the 8x8
// block b8 of a macroblock.
func b4In(b8, k int) int { return (b8>>1*2+k>>1)*4 + b8&1*2 + k&1 }

// minPositive is MinPositive (8-184).
func minPositive(x, y int) int {
	if x >= 0 && y >= 0 {
		return min(x, y)
	}
	return max(x, y)
}

// spatialDirect is 8.4.1.2.2: the reference indices are the smallest of
// the neighbors', the vectors their prediction, each zero where the
// colocated block barely moves from reference index 0.
func (s *sliceDecoder) spatialDirect(addr int, m *mbInfo, mask uint8) {
	var refs [2]int
	var mvs [2]refpicMV
	whole := part{0, 0, 16, 16}
	// The neighbors are those of the whole macroblock, outside it, so the
	// current macroblock's own motion does not matter.
	var nb [2][3]neighborMotion
	for x := 0; x < 2; x++ {
		a, b, c := s.neighbors(addr, m, x, whole)
		nb[x] = [3]neighborMotion{a, b, c}
		refs[x] = minPositive(a.ref, minPositive(b.ref, c.ref))
	}
	zero := refs[0] < 0 && refs[1] < 0
	if zero {
		refs = [2]int{0, 0}
	} else {
		for x := 0; x < 2; x++ {
			if refs[x] >= 0 {
				mvs[x] = medianPred(nb[x][0], nb[x][1], nb[x][2], refs[x], 0)
			}
		}
	}
	// colZeroFlag needs RefPicList1[0] marked "used for short-term
	// reference" (8.4.1.2.2). An inter-view reference is marked in its own
	// view, not in the current one, so it never is: JMVC 8.5 decodes so,
	// and MVCNV-2 checks it.
	l1Short := len(s.sp.lists[1]) > 0 && !s.sp.lists[1][0].long && !s.sp.lists[1][0].view
	for b8 := 0; b8 < 4; b8++ {
		if mask>>b8&1 == 0 {
			continue
		}
		for x := 0; x < 2; x++ {
			m.refIdx[x][b8] = int8(refs[x])
		}
		for k := 0; k < 4; k++ {
			b4 := b4In(b8, k)
			var out [2]refpicMV
			if !zero {
				out = mvs
				colMV, colRef, _, _, _, _ := s.colocated(addr, b4)
				if l1Short && colRef == 0 && colMV.X >= -1 && colMV.X <= 1 && colMV.Y >= -1 && colMV.Y <= 1 {
					// colZeroFlag
					for x := 0; x < 2; x++ {
						if refs[x] == 0 {
							out[x] = refpicMV{}
						}
					}
				}
			}
			for x := 0; x < 2; x++ {
				if refs[x] >= 0 {
					m.mv[x][b4] = out[x]
				}
			}
		}
	}
	for x := 0; x < 2; x++ {
		if refs[x] < 0 {
			for b8 := 0; b8 < 4; b8++ {
				if mask>>b8&1 == 1 {
					m.refIdx[x][b8] = -1
				}
			}
		}
	}
}

// temporalDirect is 8.4.1.2.3: the colocated block's vector scaled by
// the distances of the current picture and its reference from the
// colocated picture.
func (s *sliceDecoder) temporalDirect(addr int, m *mbInfo, mask uint8) {
	cur := s.curPOC(addr)
	p1 := s.entry(addr, 1, 0)
	for b8 := 0; b8 < 4; b8++ {
		if mask>>b8&1 == 0 {
			continue
		}
		for k := 0; k < 4; k++ {
			b4 := b4In(b8, k)
			colMV, colRef, colList, cm, colPar, scale := s.colocated(addr, b4)
			ref0 := 0
			if colRef >= 0 {
				ref0 = s.mapColToList0(addr, cm, colPar, colRef, colList)
			}
			switch scale {
			case frmToFld:
				colMV.Y /= 2
			case fldToFrm:
				colMV.Y *= 2
			}
			m.refIdx[0][b8], m.refIdx[1][b8] = int8(ref0), 0
			var mv0, mv1 refpicMV
			if p0 := s.entry(addr, 0, ref0); p0.pic != nil && p1.pic != nil {
				td := p1.poc - p0.poc
				if p0.long || td == 0 {
					mv0 = colMV
				} else {
					tb := cur - p0.poc
					dsf := refpic.DistScaleFactor(int(max(min(tb, 1<<20), -1<<20)), int(max(min(td, 1<<20), -1<<20)))
					mv0 = refpicMV{X: int16((dsf*int(colMV.X) + 128) >> 8), Y: int16((dsf*int(colMV.Y) + 128) >> 8)}
					mv1 = refpicMV{X: mv0.X - colMV.X, Y: mv0.Y - colMV.Y}
				}
			}
			m.mv[0][b4], m.mv[1][b4] = mv0, mv1
		}
	}
}

// mapColToList0 is refIdxL0 for reference index ref in list x of the
// colocated macroblock cm, of parity colPar when it is a field macroblock
// of an MBAFF frame: the lowest index of the current list 0 that refers to
// the picture refPicCol it refers to (8.4.1.2.3). A field, or a field
// macroblock, takes the field of the current parity of a frame refPicCol,
// and a frame macroblock the frame of a field refPicCol. The picture is not
// exact when there is none.
func (s *sliceDecoder) mapColToList0(addr int, cm *mbInfo, colPar, ref, x int) int {
	slices := s.direct.colSlices
	if cm.slice < 1 || int(cm.slice) > len(slices) {
		s.p.exact = false
		return 0
	}
	lists := slices[cm.slice-1].lists[x]
	i := ref
	if colPar >= 0 {
		i = ref >> 1
	}
	if i >= len(lists) || lists[i].pic == nil {
		s.p.exact = false
		return 0
	}
	want, parity := lists[i].serial, lists[i].parity
	if colPar >= 0 {
		parity = uint8(1 + (colPar ^ ref&1))
	}
	p := s.p
	fieldMB := p.mbaff && p.mbs[addr].field
	switch {
	case !p.field && !fieldMB:
		parity = 0
	case parity == 0:
		parity = uint8(1 + s.parity(addr))
	}
	for i, e := range s.sp.lists[0] {
		switch {
		case e.pic == nil || e.serial != want:
		case fieldMB:
			return 2*i + boolInt(int(parity)-1 != addr&1)
		case e.parity == parity:
			return i
		}
	}
	s.p.exact = false
	return 0
}
