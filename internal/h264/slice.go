package h264

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// sliceDecoder decodes the slice data of I, P and B slices (H.264 7.3.4)
// and reconstructs each macroblock.
type sliceDecoder struct {
	p  *picture
	h  *video.AVCSlice
	sp *sliceParams
	r  reader
	// rB and rC read partitions B and C of a partitioned slice (parts).
	rB, rC reader
	parts  bool
	c      cabac
	isCAB  bool
	num    int32
	qp     int
	// prevQPDelta is whether the previous macroblock of the slice had a
	// nonzero mb_qp_delta, for its CABAC context.
	prevQPDelta bool
	field       bool // the current macroblock is a field macroblock
	// switching is set in an SP slice, whose QSY is qs, spSwitch too when
	// it is for switching (sp_for_switch_flag); si in an SI slice, whose
	// QSY is qs as well.
	switching, spSwitch, si bool
	qs                      int
	// curSI is set while an SI macroblock is decoded.
	curSI bool
	// nextSkipped is mb_skip_flag of the bottom macroblock of an MBAFF
	// pair, read with a skipped top one (CABAC).
	nextSkipped bool
	intra       bool // the current macroblock is intra coded
	scan4       *[16]uint8
	scan8       *[64]uint8
	sc          *scales
	scPPS       *video.AVCPPS
	scPlane     int

	// The residual of the current macroblock by component (0 luma, 1 Cb,
	// 2 Cr), at raster positions: the DC levels, the 4x4 blocks (the
	// chroma AC blocks of 4:2:0 and 4:2:2 among them) and the 8x8 blocks.
	dc    [3][16]int32
	coef  [3][16][16]int32
	coef8 [3][4][64]int32
	// coded marks, for each component, the 8x8 blocks (bits 0 to 3) and
	// the 4x4 blocks (bits 4 and up) that hold levels; dcCoded the
	// components whose DC block does.
	coded   [3]uint32
	dcCoded uint8

	// The inter prediction of the current macroblock.
	direct directMB
	pred   predBuf
}

var errOver = errors.New("h264: slice data runs past the end of its NAL unit")

// Slice types (7.4.3), modulo 5.
const (
	sliceP = 0
	sliceB = 1
	sliceI = 2
	// sliceSP is an SP slice: a P slice whose inter macroblocks decode
	// by 8.6.1, or 8.6.2 when it is for switching.
	sliceSP = 3
	// sliceSI is an SI slice: an I slice with SI macroblocks too, which
	// decode by 8.6.2.
	sliceSI = 4
)

// decode decodes slice h of picture p from rbsp, its partitions from
// parts when the slice is partitioned (parts nil otherwise).
func (s *sliceDecoder) decode(d *decoder, p *picture, h *video.AVCSlice, rbsp []byte, parts *partition) error {
	s.switching, s.spSwitch, s.si, s.curSI = false, false, false, false
	switch h.SliceType {
	case sliceI, sliceP, sliceB:
	case sliceSP, sliceSI:
		// SP and SI slices are Extended profile only, whose samples are
		// 8-bit 4:2:0 and whose entropy coding is CAVLC (A.2.3): 8.6 has
		// no rule for others, and no SI macroblock type is in Table 9-34's
		// binarization with the others.
		if p.bdY != 8 || p.bdC != 8 || p.cblk != 4 || h.PPS.EntropyCodingMode {
			return fmt.Errorf("%w: an SP or SI slice with samples deeper than 8 bits, chroma other than 4:2:0 or CABAC (frame %d)",
				ErrUnsupported, p.index)
		}
		// Parsed and predicted as a P or an I slice; its inter or SI
		// macroblocks decode as 8.6.1 or 8.6.2 says.
		c := *h
		if h.SliceType == sliceSP {
			c.SliceType = sliceP
			s.switching, s.spSwitch = true, h.SPForSwitch
		} else {
			c.SliceType = sliceI
			s.si = true
		}
		h = &c
		s.qs = h.PPS.PicInitQS + h.QSDelta
		if s.qs < 0 || s.qs > 51 {
			return fmt.Errorf("h264: QSY %d is outside 0..51", s.qs)
		}
	default:
		return fmt.Errorf("h264: slice_type %d (frame %d)", h.SliceType, p.index)
	}
	if h.FieldPic != p.field || h.Bottom != p.bottom || h.MbaffFrame != p.mbaff || h.SPS != p.sps &&
		(h.SPS.CodedWidth != p.sps.CodedWidth || h.SPS.CodedHeight != p.sps.CodedHeight) {
		return fmt.Errorf("h264: the slices of a picture of frame %d disagree on its structure", p.index)
	}
	if h.PPS.NumSliceGroups > 1 {
		if g := p.groups; g == nil || g.pps != h.PPS || g.cycle != h.SliceGroupChangeCycle {
			p.groups = newSliceGroups(p, h)
		}
	} else {
		p.groups = nil
	}
	s.p, s.h = p, h
	s.r.Reset(rbsp, h.DataBit)
	s.parts = parts != nil
	if s.parts {
		s.r.Reset(rbsp, parts.pos)
		s.rB.Reset(parts.b, parts.bPos)
		s.rC.Reset(parts.c, parts.cPos)
	}
	s.isCAB = h.PPS.EntropyCodingMode
	sp := sliceParams{disable: h.DisableDeblock, alphaOffset: h.AlphaOffset,
		betaOffset: h.BetaOffset, cbOffset: h.PPS.ChromaQPIndexOffset, crOffset: h.PPS.SecondChromaQPIndexOffset,
		typ: h.SliceType}
	if s.switching {
		sp.typ = sliceSP
	}
	if s.si {
		sp.typ = sliceSI
	}
	if h.SliceType != sliceI {
		lists, err := d.buildLists(h, p.poc)
		if err != nil {
			return fmt.Errorf("h264: frame %d: %w", p.index, err)
		}
		sp.lists = lists
		if err := unchecked(h, lists); err != nil {
			return fmt.Errorf("%w (frame %d)", err, p.index)
		}
		if err := s.setWeights(&sp, h); err != nil {
			return fmt.Errorf("h264: frame %d: %w", p.index, err)
		}
	}
	p.slices = append(p.slices, sp)
	s.sp = &p.slices[len(p.slices)-1]
	s.num = int32(len(p.slices))
	if s.scPPS != h.PPS || s.scPlane != p.cp {
		s.sc, s.scPPS, s.scPlane = newScales(h.SPS, h.PPS, p.cp), h.PPS, p.cp
	}
	s.qp = h.PPS.PicInitQP + h.QPDelta
	if s.qp < -p.qpOffY || s.qp > 51 {
		return fmt.Errorf("h264: SliceQPY %d is outside %d..51", s.qp, -p.qpOffY)
	}
	s.prevQPDelta = false
	if h.SliceType == sliceB {
		if err := s.direct.begin(s); err != nil {
			return fmt.Errorf("h264: frame %d: %w", p.index, err)
		}
	}
	addr := h.FirstMb
	if p.mbaff {
		addr *= 2
	}
	if s.isCAB {
		s.r.Align()
		s.c.R = &s.r
		s.c.initContexts(h.SliceType, h.CabacInitIDC, s.qp)
		if err := s.c.start(); err != nil {
			return err
		}
	}
	skipRun := -1 // mb_skip_run left to apply, CAVLC; -1 when it is to be read
	for {
		if addr >= len(p.mbs) {
			return fmt.Errorf("h264: frame %d: a slice runs past the last macroblock", p.index)
		}
		m := &p.mbs[addr]
		if m.slice != 0 {
			return fmt.Errorf("h264: frame %d: macroblock %d is in two slices", p.index, addr)
		}
		*m = mbInfo{slice: s.num}
		s.field = p.field
		if p.mbaff {
			// The pair's flag until it is read: inferred for the top
			// macroblock, the top's for the bottom one.
			if addr&1 == 0 {
				m.field = s.inferField(addr)
			} else {
				m.field = p.mbs[addr-1].field
			}
			s.field = m.field
		}
		skip := false
		if h.SliceType != sliceI {
			if s.isCAB {
				if p.mbaff && addr&1 == 1 && p.mbs[addr-1].skip {
					skip = s.nextSkipped // read with the top macroblock
				} else {
					skip = s.skipFlag(addr)
				}
			} else {
				if skipRun < 0 {
					skipRun = int(s.r.UE())
					if skipRun > len(p.mbs) {
						return fmt.Errorf("h264: frame %d: mb_skip_run %d", p.index, skipRun)
					}
				}
				// After a run, the next macroblock is coded: skipRun stays
				// 0 for it and is read again after it.
				if skipRun > 0 {
					skipRun--
					skip = true
				} else {
					skipRun = -1
				}
			}
		}
		if p.mbaff && addr&1 == 0 {
			s.pairField(addr, m, skip, skipRun)
		}
		var err error
		if skip {
			err = s.skipped(addr, m)
		} else {
			err = s.macroblock(addr, m)
		}
		if err != nil {
			// A code read past the end of a partition that is absent or
			// cut short is told as that.
			if over := s.partsOver(); over != nil {
				err = over
			}
			return fmt.Errorf("h264: frame %d, macroblock %d: %w", p.index, addr, err)
		}
		p.decoded++
		var more bool
		switch {
		case s.isCAB && p.mbaff && addr&1 == 0:
			more = true // no end_of_slice_flag inside a macroblock pair (7.3.4)
		case s.isCAB:
			more = s.c.terminate() == 0
		case skip && skipRun > 0:
			more = true // the rest of the run (7.3.4)
		default:
			more = s.r.MoreRBSPData()
		}
		if s.r.Over() {
			return fmt.Errorf("h264: frame %d, macroblock %d: %w", p.index, addr, errOver)
		}
		if err := s.partsOver(); err != nil {
			return fmt.Errorf("h264: frame %d, macroblock %d: %w", p.index, addr, err)
		}
		if p.groups != nil {
			addr = p.groups.next(addr) // NextMbAddress (8.2.2)
		} else {
			addr++
		}
		if !more {
			return nil
		}
	}
}

// pairField reads mb_field_decoding_flag where the top macroblock addr of
// an MBAFF pair has it (7.3.4): before the top macroblock's layer when it
// is coded, and otherwise before the bottom one's when that is coded. A
// skipped top macroblock takes the flag read for the bottom one, so the
// bottom's mb_skip_flag is read first, with the inferred flag.
func (s *sliceDecoder) pairField(addr int, m *mbInfo, skip bool, skipRun int) {
	switch {
	case !skip:
		m.field = s.readFieldFlag(addr)
	case s.isCAB:
		m.skip = true
		b := &s.p.mbs[addr+1]
		*b = mbInfo{slice: s.num, field: m.field}
		s.nextSkipped = s.skipFlag(addr + 1)
		*b = mbInfo{}
		if !s.nextSkipped {
			m.field = s.readFieldFlag(addr)
		}
	case skipRun == 0:
		m.field = s.readFieldFlag(addr) // the run ends with the top macroblock
	}
	s.field = m.field
}

// inferField is the mb_field_decoding_flag inferred for the pair whose
// top macroblock is addr when neither macroblock has it (7.4.4): the left
// pair's, else the pair above's, when in the same slice, else frame.
func (s *sliceDecoder) inferField(addr int) bool {
	p := s.p
	pair := addr >> 1
	if pair%p.w > 0 && p.mbs[addr-2].slice == s.num {
		return p.mbs[addr-2].field
	}
	if pair >= p.w && p.mbs[addr-2*p.w].slice == s.num {
		return p.mbs[addr-2*p.w].field
	}
	return false
}

// readFieldFlag reads mb_field_decoding_flag for the pair whose top
// macroblock is addr.
func (s *sliceDecoder) readFieldFlag(addr int) bool {
	if !s.isCAB {
		return s.r.Flag()
	}
	p := s.p
	pair := addr >> 1
	inc := 0
	if pair%p.w > 0 {
		if n := addr - 2; p.mbs[n].slice == s.num && p.mbs[n].field {
			inc++
		}
	}
	if pair >= p.w {
		if n := addr - 2*p.w; p.mbs[n].slice == s.num && p.mbs[n].field {
			inc++
		}
	}
	return s.c.decision(70+inc) == 1
}

// neighbor returns macroblock A (dir 0, the sample left of (x, y)) or B
// (dir 1, the sample above) of addr and the sample's place in it.
func (s *sliceDecoder) neighbor(addr, x, y, dir, size int) (n, xW, yW int, ok bool) {
	if dir == 0 {
		return s.p.locate(addr, x-1, y, size)
	}
	return s.p.locate(addr, x, y-1, size)
}

// macroblock decodes macroblock_layer() (7.3.5) and reconstructs the
// macroblock.
func (s *sliceDecoder) macroblock(addr int, m *mbInfo) error {
	intra, mbType, err := s.mbType(addr)
	if err != nil {
		return err
	}
	s.scan4, s.scan8 = &zigzag4, &zigzag8
	if s.field {
		s.scan4, s.scan8 = &field4, &field8
	}
	s.intra = intra
	if !intra {
		return s.interMB(addr, m, mbType)
	}
	m.refIdx = noRefs
	if mbType == 25 {
		return s.pcm(addr, m)
	}
	s.curSI = mbType == mbTypeSI
	if s.siBeside(addr) {
		return fmt.Errorf("%w: an intra macroblock beside an SI macroblock with constrained_intra_pred_flag (frame %d)",
			ErrUnsupported, s.p.index)
	}
	chroma := s.p.chroma
	if s.curSI {
		m.kind, m.si = mbI4x4, true // predicted as Intra_4x4 (Table 7-12)
		if err := s.predModes(addr, m); err != nil {
			return err
		}
	} else if mbType == 0 {
		m.kind = mbI4x4
		if s.h.PPS.Transform8x8Mode && s.transform8x8(addr) {
			m.kind, m.t8x8 = mbI8x8, true
		}
		if err := s.predModes(addr, m); err != nil {
			return err
		}
	} else {
		m.kind = mbI16x16
		t := mbType - 1
		m.chromaPred = 0
		m.cbp = uint8(t/4%3) << 4
		if t >= 12 {
			m.cbp |= 15
		}
		m.modes[0] = int8(t % 4) // Intra16x16PredMode, kept apart from the 4x4 modes below
	}
	if chroma {
		v, err := s.chromaPredMode(addr)
		if err != nil {
			return err
		}
		m.chromaPred = uint8(v)
	}
	if m.kind != mbI16x16 {
		cbp, err := s.codedBlockPattern(addr, m, true)
		if err != nil {
			return err
		}
		m.cbp = cbp
	}
	if m.cbp != 0 || m.kind == mbI16x16 {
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
	pred16 := int(m.modes[0])
	if m.kind == mbI16x16 {
		for i := range m.modes {
			m.modes[i] = 2 // Intra_4x4 neighbors see DC
		}
	}
	if m.si {
		s.siReconstruct(addr, m)
		return nil
	}
	s.reconstruct(addr, m, pred16)
	return nil
}

// mbTypeSI is the type mbType gives the SI macroblock of an SI slice
// (Table 7-12), apart from the I types 0 to 25.
const mbTypeSI = 26

// siBeside reports whether an intra macroblock other than SI at addr, in
// an SI slice with constrained_intra_pred_flag, has an SI macroblock among
// the neighbors its intra prediction may read (A, B, C or D). The
// standard has such a macroblock not predict from an SI one (8.3.1.2 and
// the like), JM's decoder predicts from it as from any intra macroblock,
// and no stream shows which a decoder must do: the slice is refused.
func (s *sliceDecoder) siBeside(addr int) bool {
	if !s.si || s.curSI || !s.h.PPS.ConstrainedIntraPred {
		return false
	}
	for _, xy := range [4][2]int{{-1, 0}, {0, -1}, {-1, -1}, {16, -1}} {
		if n, _, _, ok := s.p.locate(addr, xy[0], xy[1], 16); ok && s.p.mbs[n].si {
			return true
		}
	}
	return false
}

// noRefs is refIdx of a macroblock without inter prediction.
var noRefs = [2][4]int8{{-1, -1, -1, -1}, {-1, -1, -1, -1}}

// mbType reads mb_type: whether the macroblock is intra, and its type,
// for intra that of an I slice (0 I_NxN, 1 to 24 I_16x16, 25 I_PCM) and
// otherwise that of a P slice (Table 7-13) or a B slice (Table 7-14).
func (s *sliceDecoder) mbType(addr int) (bool, int, error) {
	typ := s.h.SliceType
	if !s.isCAB {
		t := int(s.r.UE())
		if s.si {
			// mb_type of an SI slice: 0 SI, then the I types (Table 7-12).
			if t == 0 {
				return true, mbTypeSI, nil
			}
			t--
		}
		switch {
		case typ == sliceP && t < 5:
			return false, t, nil
		case typ == sliceP:
			t -= 5
		case typ == sliceB && t < 23:
			return false, t, nil
		case typ == sliceB:
			t -= 23
		}
		if t > 25 {
			return false, 0, fmt.Errorf("mb_type %d", t)
		}
		return true, t, nil
	}
	c := &s.c
	switch typ {
	case sliceP:
		// Table 9-37 and 9.3.3.1.2: the prefix, ctxIdx 14 to 20.
		if c.decision(14) == 0 {
			if c.decision(15) == 0 {
				return false, 3 * c.decision(16), nil // P_L0_16x16 or P_8x8
			}
			return false, 2 - c.decision(17), nil // P_L0_L0_8x16 or P_L0_L0_16x8
		}
		t, err := s.intraType(17, 0)
		return true, t, err
	case sliceB:
		inc := 0
		for dir := 0; dir < 2; dir++ {
			if n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16); ok && !s.p.mbs[n].bDirect16() {
				inc++
			}
		}
		if c.decision(27+inc) == 0 {
			return false, 0, nil // B_Direct_16x16
		}
		if c.decision(27+3) == 0 {
			return false, 1 + c.decision(27+5), nil // B_L0_16x16, B_L1_16x16
		}
		bits := c.decision(27+4) << 3
		bits |= c.decision(27+5) << 2
		bits |= c.decision(27+5) << 1
		bits |= c.decision(27 + 5)
		switch {
		case bits < 8:
			return false, bits + 3, nil // B_Bi_16x16 to B_L1_L0_16x8
		case bits == 13:
			t, err := s.intraType(32, 0)
			return true, t, err
		case bits == 14:
			return false, 11, nil // B_L1_L0_8x16
		case bits == 15:
			return false, 22, nil // B_8x8
		}
		return false, bits<<1 | c.decision(27+5) - 4, nil // B_L0_Bi_16x8 to B_Bi_Bi_8x16
	}
	inc := 0
	for dir := 0; dir < 2; dir++ {
		if n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16); ok && s.p.mbs[n].kind != mbI4x4 && s.p.mbs[n].kind != mbI8x8 {
			inc++
		}
	}
	t, err := s.intraType(3, inc)
	return true, t, err
}

// intraType reads the bins of an I slice's mb_type, alone with ctxIdxOffset
// 3 and ctxIdxInc inc for the first bin, or as the suffix of a P or B
// slice's with offset 17 or 32 (Tables 9-34 and 9-39).
func (s *sliceDecoder) intraType(off, inc int) (int, error) {
	c := &s.c
	prefix := off != 3
	if c.decision(off+inc) == 0 {
		return 0, nil
	}
	if c.terminate() == 1 {
		return 25, nil
	}
	// The context increments of bins 2 to 6 alone and as a suffix.
	b2, b3, b4c, b4, b5c, b5, b6 := 3, 4, 5, 6, 6, 7, 7
	if prefix {
		b2, b3, b4c, b4, b5c, b5, b6 = 1, 2, 2, 3, 3, 3, 3
	}
	t := 1 + 12*c.decision(off+b2)
	if c.decision(off+b3) == 1 {
		t += 4 + 4*c.decision(off+b4c)
		t += 2 * c.decision(off+b5c)
		t += c.decision(off + b6)
		return t, nil
	}
	t += 2 * c.decision(off+b4)
	t += c.decision(off + b5)
	return t, nil
}

// skipFlag reads mb_skip_flag (ctxIdx 11 to 13 in P slices, 24 to 26 in B
// slices): its context counts the neighbors A and B that are available and
// not skipped (9.3.3.1.1.1).
func (s *sliceDecoder) skipFlag(addr int) bool {
	inc := 0
	for dir := 0; dir < 2; dir++ {
		if n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16); ok && !s.p.mbs[n].skip {
			inc++
		}
	}
	off := 11
	if s.h.SliceType == sliceB {
		off = 24
	}
	return s.c.decision(off+inc) == 1
}

// refpicMV is a motion vector.
type refpicMV = refpic.MV

// transform8x8 reads transform_size_8x8_flag.
func (s *sliceDecoder) transform8x8(addr int) bool {
	if !s.isCAB {
		return s.r.Flag()
	}
	inc := 0
	for dir := 0; dir < 2; dir++ {
		if n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16); ok && s.p.mbs[n].t8x8 {
			inc++
		}
	}
	return s.c.decision(399+inc) == 1
}

// predModes reads the Intra4x4PredMode or Intra8x8PredMode of each block
// and works out the modes (8.3.1.1, 8.3.2.1).
func (s *sliceDecoder) predModes(addr int, m *mbInfo) error {
	p := s.p
	step := 1
	if m.t8x8 {
		step = 4
	}
	for blk := 0; blk < 16; blk += step {
		var prevFlag bool
		var rem int
		if s.isCAB {
			prevFlag = s.c.decision(68) == 1
			if !prevFlag {
				rem = s.c.decision(69) | s.c.decision(69)<<1 | s.c.decision(69)<<2
			}
		} else {
			prevFlag = s.r.Flag()
			if !prevFlag {
				rem = int(s.r.U(3))
			}
		}
		pred := 2
		x, y := blkX[blk], blkY[blk]
		var modeN [2]int
		dc := false
		for dir := 0; dir < 2; dir++ {
			n, xW, yW, ok := s.neighbor(addr, x, y, dir, 16)
			if !ok {
				dc = true
				break
			}
			nm := &p.mbs[n]
			if s.h.PPS.ConstrainedIntraPred && !nm.isIntra() {
				dc = true
				break
			}
			switch {
			case nm.kind == mbI8x8:
				modeN[dir] = int(nm.modes[blkIdx(xW, yW)])
			case nm.kind == mbI4x4 && m.t8x8:
				// A 4x4 block of the neighboring 8x8 block (8.3.2.1): n
				// is 1 to the left and 2 above, but 3 to the left of the
				// third 8x8 block of a frame macroblock beside a field
				// pair in an MBAFF frame.
				k := 1 + dir
				if dir == 0 && p.mbaff && !m.field && nm.field && blk == 8 {
					k = 3
				}
				modeN[dir] = int(nm.modes[blkIdx(xW, yW)>>2<<2|k])
			case nm.kind == mbI4x4:
				modeN[dir] = int(nm.modes[blkIdx(xW, yW)])
			default:
				modeN[dir] = 2
			}
		}
		if !dc {
			pred = min(modeN[0], modeN[1])
		}
		mode := pred
		if !prevFlag {
			mode = rem
			if rem >= pred {
				mode = rem + 1
			}
		}
		for i := 0; i < step; i++ {
			m.modes[blk+i] = int8(mode)
		}
	}
	return nil
}

// chromaPredMode reads intra_chroma_pred_mode.
func (s *sliceDecoder) chromaPredMode(addr int) (int, error) {
	if !s.isCAB {
		v := int(s.r.UE())
		if v > 3 {
			return 0, fmt.Errorf("intra_chroma_pred_mode %d", v)
		}
		return v, nil
	}
	inc := 0
	for dir := 0; dir < 2; dir++ {
		if n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16); ok && s.p.mbs[n].kind != mbPCM && s.p.mbs[n].chromaPred != 0 {
			inc++
		}
	}
	if s.c.decision(64+inc) == 0 {
		return 0, nil
	}
	if s.c.decision(67) == 0 {
		return 1, nil
	}
	if s.c.decision(67) == 0 {
		return 2, nil
	}
	return 3, nil
}

// codedBlockPattern reads coded_block_pattern of an I_NxN macroblock, or
// with intra false of an inter macroblock.
func (s *sliceDecoder) codedBlockPattern(addr int, m *mbInfo, intra bool) (uint8, error) {
	if !s.isCAB {
		k := int(s.r.UE())
		table := cbpIntraGray[:]
		switch {
		case s.p.chroma && intra:
			table = cbpIntra[:]
		case s.p.chroma:
			table = cbpInter[:]
		case !intra:
			table = cbpInterGray[:]
		}
		if k >= len(table) {
			return 0, fmt.Errorf("coded_block_pattern code %d", k)
		}
		return table[k], nil
	}
	p := s.p
	var luma uint8
	for b8 := 0; b8 < 4; b8++ {
		x, y := b8&1*8, b8>>1*8
		inc := 0
		for dir := 0; dir < 2; dir++ {
			n, xW, yW, ok := s.neighbor(addr, x, y, dir, 16)
			if !ok {
				continue
			}
			var bit uint8
			switch {
			case n == addr:
				bit = luma >> (blkIdx(xW, yW) >> 2) & 1
			case p.mbs[n].kind == mbPCM:
				continue
			default:
				bit = p.mbs[n].cbp >> (blkIdx(xW, yW) >> 2) & 1
			}
			if bit == 0 {
				inc += 1 << dir
			}
		}
		luma |= uint8(s.c.decision(73+inc)) << b8
	}
	if !p.chroma {
		return luma, nil
	}
	var cond [2][2]int // [bin][dir]
	for dir := 0; dir < 2; dir++ {
		n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16)
		if !ok {
			continue
		}
		nm := &p.mbs[n]
		if nm.kind == mbPCM || nm.cbp>>4 != 0 {
			cond[0][dir] = 1
		}
		if nm.kind == mbPCM || nm.cbp>>4 == 2 {
			cond[1][dir] = 1
		}
	}
	if s.c.decision(77+cond[0][0]+2*cond[0][1]) == 0 {
		return luma, nil
	}
	return luma | uint8(1+s.c.decision(77+4+cond[1][0]+2*cond[1][1]))<<4, nil
}

// qpDelta reads mb_qp_delta and sets QPY (7.4.5).
func (s *sliceDecoder) qpDelta() error {
	var d int
	if s.isCAB {
		inc := 0
		if s.prevQPDelta {
			inc = 1
		}
		k := 0
		if s.c.decision(60+inc) == 1 {
			k = 1
			for ctx := 62; s.c.decision(ctx) == 1; ctx = 63 {
				k++
				if k > 2*(52+48) {
					return errors.New("mb_qp_delta out of range")
				}
			}
		}
		if k&1 == 1 {
			d = (k + 1) / 2
		} else {
			d = -k / 2
		}
	} else {
		d = int(s.r.SE())
	}
	// mb_qp_delta is in -(26 + QpBdOffsetY/2)..25 + QpBdOffsetY/2 and
	// QPY wraps within -QpBdOffsetY..51 (7-37).
	off := s.p.qpOffY
	if d < -(26+off/2) || d > 25+off/2 {
		return fmt.Errorf("mb_qp_delta %d is outside %d..%d", d, -(26 + off/2), 25+off/2)
	}
	s.prevQPDelta = d != 0
	s.qp = (s.qp+d+52+2*off)%(52+off) - off
	return nil
}

// pcm reads the samples of an I_PCM macroblock into the picture.
func (s *sliceDecoder) pcm(addr int, m *mbInfo) error {
	p := s.p
	m.kind = mbPCM
	m.qp = int8(s.qp)
	m.cbp = 0x2f
	m.chromaPred = 0
	m.cbf = 1<<(cbfDC+3) - 1
	for i := range m.nz {
		m.nz[i] = 16
	}
	for i := range m.modes {
		m.modes[i] = 2
	}
	s.prevQPDelta = false
	r := s.res() // partition B when partitioned: category 3 (7.3.5)
	r.Align()
	// pcm_sample_luma and pcm_sample_chroma, BitDepthY and BitDepthC bits
	// each (7.3.5).
	n := 256 * int(p.bdY)
	switch {
	case p.chroma:
		n += 2 * 8 * p.mbHC * int(p.bdC)
	case p.comps == 3:
		n += 2 * 256 * int(p.bdC)
	}
	if r.Left() < n {
		return errOver
	}
	off, pitch := p.lumaPos(addr)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			p.y[off+y*pitch+x] = uint16(r.U(int(p.bdY)))
		}
	}
	if p.comps == 3 {
		for _, plane := range [2][]uint16{p.cb, p.cr} {
			for y := 0; y < 16; y++ {
				for x := 0; x < 16; x++ {
					plane[off+y*pitch+x] = uint16(r.U(int(p.bdC)))
				}
			}
		}
	}
	if p.chroma {
		off, pitch = p.chromaPos(addr)
		for _, plane := range [2][]uint16{p.cb, p.cr} {
			for y := 0; y < p.mbHC; y++ {
				for x := 0; x < 8; x++ {
					plane[off+y*pitch+x] = uint16(r.U(int(p.bdC)))
				}
			}
		}
	}
	if s.isCAB {
		return s.c.start()
	}
	return nil
}
