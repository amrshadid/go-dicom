package h264

import (
	"errors"
	"fmt"
)

// The shapes of macroblock partitions (Tables 7-13, 7-14) and of
// sub-macroblock partitions (Tables 7-17, 7-18).
const (
	shape16x16 = iota // or 8x8 of a sub-macroblock
	shape16x8         // or 8x4
	shape8x16         // or 4x8
	shape8x8          // or 4x4
)

// interType is a P or B macroblock type or sub-macroblock type: its shape
// and the lists each partition predicts from, bit 0 list 0 and bit 1 list
// 1; pred 0 is direct.
type interType struct {
	shape uint8
	pred  [2]uint8
}

// pTypes are mb_type 0 to 4 of a P slice; P_8x8 and P_8x8ref0 have their
// shape only.
var pTypes = [5]interType{{shape16x16, [2]uint8{1}}, {shape16x8, [2]uint8{1, 1}},
	{shape8x16, [2]uint8{1, 1}}, {shape8x8, [2]uint8{}}, {shape8x8, [2]uint8{}}}

// bTypes are mb_type 0 to 22 of a B slice; B_Direct_16x16 has pred 0.
var bTypes = func() (t [23]interType) {
	t[0] = interType{shape16x16, [2]uint8{0}}
	for k := 1; k <= 3; k++ {
		t[k] = interType{shape16x16, [2]uint8{uint8(k)}}
	}
	// B_L0_L0 to B_Bi_Bi, each as 16x8 then 8x16 (Table 7-14).
	pairs := [9][2]uint8{{1, 1}, {2, 2}, {1, 2}, {2, 1}, {1, 3}, {2, 3}, {3, 1}, {3, 2}, {3, 3}}
	for i, pr := range pairs {
		t[4+2*i] = interType{shape16x8, pr}
		t[5+2*i] = interType{shape8x16, pr}
	}
	t[22] = interType{shape: shape8x8}
	return t
}()

// pSubTypes are sub_mb_type of a P macroblock (Table 7-17), bSubTypes of a
// B macroblock (Table 7-18), B_Direct_8x8 with pred 0.
var (
	pSubTypes = [4]interType{{shape16x16, [2]uint8{1}}, {shape16x8, [2]uint8{1}},
		{shape8x16, [2]uint8{1}}, {shape8x8, [2]uint8{1}}}
	bSubTypes = [13]interType{{shape16x16, [2]uint8{0}},
		{shape16x16, [2]uint8{1}}, {shape16x16, [2]uint8{2}}, {shape16x16, [2]uint8{3}},
		{shape16x8, [2]uint8{1}}, {shape8x16, [2]uint8{1}}, {shape16x8, [2]uint8{2}},
		{shape8x16, [2]uint8{2}}, {shape16x8, [2]uint8{3}}, {shape8x16, [2]uint8{3}},
		{shape8x8, [2]uint8{1}}, {shape8x8, [2]uint8{2}}, {shape8x8, [2]uint8{3}}}
)

// part is a rectangle of a macroblock, in luma samples.
type part struct{ x, y, w, h int }

// mbParts are the partitions of each macroblock shape.
var mbParts = [4][]part{
	{{0, 0, 16, 16}},
	{{0, 0, 16, 8}, {0, 8, 16, 8}},
	{{0, 0, 8, 16}, {8, 0, 8, 16}},
	{{0, 0, 8, 8}, {8, 0, 8, 8}, {0, 8, 8, 8}, {8, 8, 8, 8}},
}

// subParts are the partitions of each sub-macroblock shape, within its
// 8x8 block.
var subParts = [4][]part{
	{{0, 0, 8, 8}},
	{{0, 0, 8, 4}, {0, 4, 8, 4}},
	{{0, 0, 4, 8}, {4, 0, 4, 8}},
	{{0, 0, 4, 4}, {4, 0, 4, 4}, {0, 4, 4, 4}, {4, 4, 4, 4}},
}

// b8Of is the raster index of the 8x8 block holding luma sample (x, y) of
// a macroblock, b4Of that of the 4x4 block.
func b8Of(x, y int) int { return y>>3<<1 | x>>3 }
func b4Of(x, y int) int { return y>>2<<2 | x>>2 }

var errRefIdx = errors.New("h264: a reference index past the end of its list")

// skipped decodes a P_Skip or B_Skip macroblock (7.4.4): predicted only,
// with no residual, at the QP of the macroblock before it.
func (s *sliceDecoder) skipped(addr int, m *mbInfo) error {
	m.kind, m.skip, m.qp = mbInter, true, int8(s.qp)
	m.refIdx = noRefs
	s.prevQPDelta = false
	s.intra = false
	if s.h.SliceType == sliceB {
		m.direct16, m.direct = true, 15
		s.predictDirect(addr, m, 15)
	} else {
		mv := s.pSkipMV(addr, m)
		m.refIdx[0] = [4]int8{}
		for i := range m.mv[0] {
			m.mv[0][i] = mv
		}
	}
	s.interPredict(addr, m)
	if s.switching {
		s.spReconstruct(addr, m) // P_Skip too is quantized again with QSY
	}
	return nil
}

// interMB decodes the rest of macroblock_layer() of a P or B macroblock of
// type t, and reconstructs it.
func (s *sliceDecoder) interMB(addr int, m *mbInfo, t int) error {
	m.kind = mbInter
	m.refIdx = noRefs
	var typ interType
	b := s.h.SliceType == sliceB
	if b {
		typ = bTypes[t]
	} else {
		typ = pTypes[t]
	}
	small := false // a sub-macroblock partition smaller than 8x8, for transform_size_8x8_flag
	var err error
	switch {
	case b && t == 0:
		m.direct16, m.direct = true, 15
		s.predictDirect(addr, m, 15)
	case typ.shape == shape8x8:
		small, err = s.subMBPred(addr, m, b, !b && t == 4)
	default:
		err = s.mbPred(addr, m, typ)
	}
	if err != nil {
		return err
	}
	cbp, err := s.codedBlockPattern(addr, m, false)
	if err != nil {
		return err
	}
	m.cbp = cbp
	if cbp&15 != 0 && s.h.PPS.Transform8x8Mode && !small && (!m.direct16 || s.h.SPS.Direct8x8Inference) {
		m.t8x8 = s.transform8x8(addr)
	}
	if cbp != 0 {
		if err := s.qpDelta(); err != nil {
			return err
		}
	} else {
		s.prevQPDelta = false
	}
	m.qp = int8(s.qp)
	if err := s.residual(addr, m); err != nil {
		return err
	}
	s.interPredict(addr, m)
	if s.switching {
		s.spReconstruct(addr, m)
	} else {
		s.interResidual(addr, m)
	}
	return nil
}

// mbPred reads mb_pred() (7.3.5.1) of an inter macroblock of one, two or
// four partitions that are not sub-macroblocks, and works out its motion.
func (s *sliceDecoder) mbPred(addr int, m *mbInfo, typ interType) error {
	parts := mbParts[typ.shape]
	for x := 0; x < 2; x++ {
		for i, pt := range parts {
			if typ.pred[i]>>x&1 == 0 {
				continue
			}
			ref, err := s.refIdx(addr, m, x, pt.x, pt.y)
			if err != nil {
				return err
			}
			for y8 := pt.y >> 3; y8 < (pt.y+pt.h)>>3; y8++ {
				for x8 := pt.x >> 3; x8 < (pt.x+pt.w)>>3; x8++ {
					m.refIdx[x][y8<<1|x8] = int8(ref)
				}
			}
		}
	}
	for x := 0; x < 2; x++ {
		for i, pt := range parts {
			if typ.pred[i]>>x&1 == 0 {
				continue
			}
			dir := 0
			switch typ.shape {
			case shape16x8:
				dir = 1 + i
			case shape8x16:
				dir = 3 + i
			}
			if err := s.partMotion(addr, m, x, pt, dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// subMBPred reads sub_mb_pred() (7.3.5.2) and works out the motion of each
// 8x8 block. ref0 is P_8x8ref0, whose reference indices are all 0. It
// reports whether a partition is smaller than 8x8, as transform_size_8x8_flag
// needs (7.3.5).
func (s *sliceDecoder) subMBPred(addr int, m *mbInfo, b, ref0 bool) (bool, error) {
	var types [4]interType
	small := false
	for i := 0; i < 4; i++ {
		t, err := s.subMBType(b)
		if err != nil {
			return false, err
		}
		if b {
			types[i] = bSubTypes[t]
		} else {
			types[i] = pSubTypes[t]
		}
		switch {
		case types[i].pred[0] == 0:
			m.direct |= 1 << i
			small = small || !s.h.SPS.Direct8x8Inference
		case types[i].shape != shape16x16:
			small = true
		}
	}
	if m.direct != 0 {
		s.predictDirect(addr, m, m.direct)
	}
	for x := 0; x < 2; x++ {
		for i := 0; i < 4; i++ {
			if types[i].pred[0]>>x&1 == 0 {
				continue
			}
			ref := 0
			if !ref0 {
				var err error
				if ref, err = s.refIdx(addr, m, x, i&1*8, i>>1*8); err != nil {
					return false, err
				}
			}
			m.refIdx[x][i] = int8(ref)
		}
	}
	for x := 0; x < 2; x++ {
		for i := 0; i < 4; i++ {
			if types[i].pred[0]>>x&1 == 0 {
				continue
			}
			for _, sp := range subParts[types[i].shape] {
				pt := part{i&1*8 + sp.x, i>>1*8 + sp.y, sp.w, sp.h}
				if err := s.partMotion(addr, m, x, pt, 0); err != nil {
					return false, err
				}
			}
		}
	}
	return small, nil
}

// subMBType reads sub_mb_type.
func (s *sliceDecoder) subMBType(b bool) (int, error) {
	if !s.isCAB {
		t := int(s.r.UE())
		if b && t > 12 || !b && t > 3 {
			return 0, fmt.Errorf("sub_mb_type %d", t)
		}
		return t, nil
	}
	c := &s.c
	if !b {
		// Table 9-38: P_L0_8x8 1, P_L0_8x4 00, P_L0_4x8 011, P_L0_4x4 010.
		switch {
		case c.decision(21) == 1:
			return 0, nil
		case c.decision(22) == 0:
			return 1, nil
		case c.decision(23) == 1:
			return 2, nil
		}
		return 3, nil
	}
	if c.decision(36) == 0 {
		return 0, nil // B_Direct_8x8
	}
	if c.decision(37) == 0 {
		return 1 + c.decision(39), nil // B_L0_8x8, B_L1_8x8
	}
	t := 3
	if c.decision(38) == 1 {
		if c.decision(39) == 1 {
			return 11 + c.decision(39), nil // B_L1_4x4, B_Bi_4x4
		}
		t += 4
	}
	t += 2 * c.decision(39)
	t += c.decision(39)
	return t, nil
}

// numRefs is how many reference indices list x of the current macroblock
// may use: num_ref_idx_lX_active, twice as many for a field macroblock of
// an MBAFF frame (7.4.5.1).
func (s *sliceDecoder) numRefs(x int) int {
	n := s.h.NumRefIdxActive[x]
	if s.p.mbaff && s.field {
		n *= 2
	}
	return n
}

// refIdx reads ref_idx_lX of the partition whose top left is (px, py),
// or infers 0 when the list has one entry.
func (s *sliceDecoder) refIdx(addr int, m *mbInfo, x, px, py int) (int, error) {
	n := s.numRefs(x)
	if n <= 1 {
		return 0, nil
	}
	var v int
	if !s.isCAB {
		if n == 2 {
			v = 1 - int(s.r.Bit()) // te(v) with cMax 1
		} else {
			v = int(s.r.UE())
		}
	} else {
		inc := 0
		for dir := 0; dir < 2; dir++ {
			if s.refCond(addr, m, x, px, py, dir) {
				inc += 1 << dir
			}
		}
		c := &s.c
		if c.decision(54+inc) == 1 {
			v = 1
			ctx := 54 + 4
			for c.decision(ctx) == 1 {
				v++
				ctx = 54 + 5
				if v >= n {
					break
				}
			}
		}
	}
	if v >= n {
		return 0, errRefIdx
	}
	return v, nil
}

// refCond is condTermFlagN of ref_idx_lX (9.3.3.1.1.6) for the partition
// at (px, py), neighbor A for dir 0 and B for dir 1: set when the
// neighboring partition is available, inter predicted from list x but not
// in direct mode, and with a reference index above 0 (above 1 for a field
// macroblock beside a frame macroblock of an MBAFF frame).
func (s *sliceDecoder) refCond(addr int, m *mbInfo, x, px, py, dir int) bool {
	n, xW, yW, ok := s.neighbor(addr, px, py, dir, 16)
	if !ok {
		return false
	}
	nm := &s.p.mbs[n]
	if n == addr {
		nm = m
	}
	b8 := b8Of(xW, yW)
	if nm.skip || nm.isIntra() || nm.direct>>b8&1 == 1 {
		return false
	}
	ref := int(nm.refIdx[x][b8])
	if s.p.mbaff && !s.field && nm.field {
		return ref > 1
	}
	return ref > 0
}

// partMotion reads mvd_lX of the partition pt, adds the prediction of
// 8.4.1.3 and sets the motion vectors of its 4x4 blocks. dir picks the
// directional prediction of a 16x8 (1, 2) or 8x16 (3, 4) partition.
func (s *sliceDecoder) partMotion(addr int, m *mbInfo, x int, pt part, dir int) error {
	var d [2]int
	for comp := 0; comp < 2; comp++ {
		if !s.isCAB {
			d[comp] = int(s.r.SE())
		} else {
			d[comp] = s.mvdCABAC(addr, m, x, pt.x, pt.y, comp)
		}
		if d[comp] < -1<<15 || d[comp] >= 1<<15 {
			return fmt.Errorf("mvd %d out of range", d[comp])
		}
	}
	ref := int(m.refIdx[x][b8Of(pt.x, pt.y)])
	pred := s.mvPred(addr, m, x, ref, pt, dir)
	mv := refpicMV{X: int16(int(pred.X) + d[0]), Y: int16(int(pred.Y) + d[1])}
	ad := [2]uint8{uint8(min(abs32(int32(d[0])), 127)), uint8(min(abs32(int32(d[1])), 127))}
	for y := pt.y >> 2; y < (pt.y+pt.h)>>2; y++ {
		for xx := pt.x >> 2; xx < (pt.x+pt.w)>>2; xx++ {
			m.mv[x][y<<2|xx] = mv
			m.mvd[x][y<<2|xx] = ad
		}
	}
	return nil
}

// mvdCABAC reads one component of mvd_lX with CABAC (9.3.2.3, 9.3.3.1.1.7):
// UEG3 with a prefix of at most 9, its first bin's context from the sum of
// the absolute mvd of neighbors A and B.
func (s *sliceDecoder) mvdCABAC(addr int, m *mbInfo, x, px, py, comp int) int {
	sum := 0
	for dir := 0; dir < 2; dir++ {
		n, xW, yW, ok := s.neighbor(addr, px, py, dir, 16)
		if !ok {
			continue
		}
		nm := &s.p.mbs[n]
		if n == addr {
			nm = m
		}
		v := int(nm.mvd[x][b4Of(xW, yW)][comp])
		if comp == 1 && s.p.mbaff && n != addr {
			switch {
			case !s.field && nm.field:
				v *= 2
			case s.field && !nm.field:
				v /= 2
			}
		}
		sum += v
	}
	base := 40
	if comp == 1 {
		base = 47
	}
	inc := 0
	switch {
	case sum > 32:
		inc = 2
	case sum >= 3:
		inc = 1
	}
	c := &s.c
	if c.decision(base+inc) == 0 {
		return 0
	}
	v := 1
	ctx := base + 3
	for v < 9 && c.decision(ctx) == 1 {
		if v < 4 {
			ctx++
		}
		v++
	}
	if v >= 9 {
		k := 3
		for c.bypass() == 1 {
			v += 1 << k
			if k++; k > 24 {
				return 1 << 16 // out of range, refused by the caller
			}
		}
		for k > 0 {
			k--
			v += c.bypass() << k
		}
	}
	if c.bypass() == 1 {
		return -v
	}
	return v
}
