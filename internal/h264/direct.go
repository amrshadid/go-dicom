package h264

import "github.com/amrshadid/go-dicom/internal/refpic"

// directMB is the state of a B slice's direct prediction (8.4.1.2): the
// mode, and the colocated picture, RefPicList1[0].
type directMB struct {
	spatial bool
	col     refEntry
	colFD   *frameData
	// usable is set when the colocated picture's motion can be read: it
	// was decoded as a frame, its motion was read, and it is there.
	usable bool
}

// begin sets up the direct prediction of the slice s decodes.
func (dm *directMB) begin(s *sliceDecoder) error {
	dm.spatial = s.h.DirectSpatialMVPred
	dm.col, dm.colFD, dm.usable = refEntry{}, nil, false
	if len(s.sp.lists[1]) == 0 || s.sp.lists[1][0].pic == nil {
		return nil
	}
	dm.col = s.sp.lists[1][0]
	dm.colFD = fdata(dm.col.pic)
	fd := dm.colFD
	dm.usable = fd.motion && !fd.nonExisting && !fd.fieldCoded && !fd.mbaff && fd.serial == dm.col.serial &&
		len(fd.mbs) == len(s.p.mbs)
	return nil
}

// colocated is the motion of the colocated 4x4 block b4 of macroblock addr
// (8.4.1.2.1): its vector and reference index, the list they come from,
// and whether its macroblock is intra coded (refIdxCol -1).
func (s *sliceDecoder) colocated(addr, b4 int) (mv refpicMV, ref, list int) {
	dm := &s.direct
	if !dm.usable {
		s.p.exact = false
		return refpicMV{}, -1, 0
	}
	if s.h.SPS.Direct8x8Inference {
		// The corner 4x4 block of the 8x8 block (8-185).
		x, y := b4&3, b4>>2
		b4 = (y>>1*3)<<2 | x>>1*3
	}
	cm := &dm.colFD.mbs[addr]
	if cm.isIntra() {
		return refpicMV{}, -1, 0
	}
	b8 := b4>>3<<1 | b4&3>>1
	if r := cm.refIdx[0][b8]; r >= 0 {
		return cm.mv[0][b4], int(r), 0
	}
	return cm.mv[1][b4], int(cm.refIdx[1][b8]), 1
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
	l1Short := len(s.sp.lists[1]) > 0 && !s.sp.lists[1][0].long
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
				colMV, colRef, _ := s.colocated(addr, b4)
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
	l0, l1 := s.sp.lists[0], s.sp.lists[1]
	cur := s.p.pic.POC
	for b8 := 0; b8 < 4; b8++ {
		if mask>>b8&1 == 0 {
			continue
		}
		for k := 0; k < 4; k++ {
			b4 := b4In(b8, k)
			colMV, colRef, colList := s.colocated(addr, b4)
			ref0 := 0
			if colRef >= 0 {
				ref0 = s.mapColToList0(addr, colRef, colList)
			}
			m.refIdx[0][b8], m.refIdx[1][b8] = int8(ref0), 0
			var mv0, mv1 refpicMV
			if ref0 < len(l0) && len(l1) > 0 {
				p0, p1 := l0[ref0], l1[0]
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

// mapColToList0 is refIdxL0 for the colocated block's reference index ref
// in its list x: the lowest index of the current list 0 that refers to the
// same frame (8.4.1.2.3). The picture is not exact when there is none.
func (s *sliceDecoder) mapColToList0(addr, ref, x int) int {
	fd := s.direct.colFD
	cm := &fd.mbs[addr]
	if cm.slice < 1 || int(cm.slice) > len(fd.slices) {
		s.p.exact = false
		return 0
	}
	lists := fd.slices[cm.slice-1].lists[x]
	if ref >= len(lists) || lists[ref].pic == nil {
		s.p.exact = false
		return 0
	}
	want := lists[ref].serial
	for i, e := range s.sp.lists[0] {
		if e.pic != nil && e.serial == want {
			return i
		}
	}
	s.p.exact = false
	return 0
}
