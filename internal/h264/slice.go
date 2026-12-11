package h264

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/video"
)

// sliceDecoder decodes the slice data of I slices (H.264 7.3.4) and
// reconstructs each macroblock.
type sliceDecoder struct {
	p     *picture
	h     *video.AVCSlice
	r     reader
	c     cabac
	isCAB bool
	num   int32
	qp    int
	// prevQPDelta is whether the previous macroblock of the slice had a
	// nonzero mb_qp_delta, for its CABAC context.
	prevQPDelta bool
	field       bool // the current macroblock is a field macroblock
	scan4       *[16]uint8
	scan8       *[64]uint8
	sc          *scales
	scPPS       *video.AVCPPS

	// The residual of the current macroblock, at raster positions.
	dcY   [16]int32
	coef  [16][16]int32
	coef8 [4][64]int32
	dcC   [2][4]int32
	ac    [2][4][16]int32
	// coded marks the blocks of coef/coef8 and ac that hold levels.
	coded   uint32
	chromaC uint8 // bit c: the chroma DC of component c holds levels
}

var errOver = errors.New("h264: slice data runs past the end of its NAL unit")

// decode decodes slice h of picture p from rbsp.
func (s *sliceDecoder) decode(p *picture, h *video.AVCSlice, rbsp []byte) error {
	if h.SliceType != 2 {
		if h.SliceType == 4 {
			return fmt.Errorf("%w: an SI slice (frame %d)", ErrUnsupported, p.frame.index)
		}
		return fmt.Errorf("h264: frame %d is intra by its scan but has a slice of type %d", p.frame.index, h.SliceType)
	}
	if h.FieldPic != p.field || h.Bottom != p.bottom || h.MbaffFrame != p.mbaff || h.SPS != p.sps &&
		(h.SPS.CodedWidth != p.sps.CodedWidth || h.SPS.CodedHeight != p.sps.CodedHeight) {
		return fmt.Errorf("h264: the slices of a picture of frame %d disagree on its structure", p.frame.index)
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
	s.isCAB = h.PPS.EntropyCodingMode
	p.slices = append(p.slices, sliceParams{disable: h.DisableDeblock, alphaOffset: h.AlphaOffset,
		betaOffset: h.BetaOffset, cbOffset: h.PPS.ChromaQPIndexOffset, crOffset: h.PPS.SecondChromaQPIndexOffset})
	s.num = int32(len(p.slices))
	if s.scPPS != h.PPS {
		s.sc, s.scPPS = newScales(h.SPS, h.PPS), h.PPS
	}
	s.qp = h.PPS.PicInitQP + h.QPDelta
	if s.qp < 0 || s.qp > 51 {
		return fmt.Errorf("h264: SliceQPY %d is outside 0..51", s.qp)
	}
	s.prevQPDelta = false
	addr := h.FirstMb
	if p.mbaff {
		addr *= 2
	}
	if s.isCAB {
		s.r.Align()
		s.c.r = &s.r
		s.c.initContexts(s.qp)
		if err := s.c.start(); err != nil {
			return err
		}
	}
	for {
		if addr >= len(p.mbs) {
			return fmt.Errorf("h264: frame %d: a slice runs past the last macroblock", p.frame.index)
		}
		m := &p.mbs[addr]
		if m.slice != 0 {
			return fmt.Errorf("h264: frame %d: macroblock %d is in two slices", p.frame.index, addr)
		}
		*m = mbInfo{slice: s.num}
		s.field = p.field
		if p.mbaff {
			if addr&1 == 0 {
				m.field = s.readFieldFlag(addr)
			} else {
				m.field = p.mbs[addr-1].field
			}
			s.field = m.field
		}
		if err := s.macroblock(addr, m); err != nil {
			return fmt.Errorf("h264: frame %d, macroblock %d: %w", p.frame.index, addr, err)
		}
		p.decoded++
		var more bool
		switch {
		case s.isCAB && p.mbaff && addr&1 == 0:
			more = true // no end_of_slice_flag inside a macroblock pair (7.3.4)
		case s.isCAB:
			more = s.c.terminate() == 0
		default:
			more = s.r.MoreRBSPData()
		}
		if s.r.Over() {
			return fmt.Errorf("h264: frame %d, macroblock %d: %w", p.frame.index, addr, errOver)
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

// macroblock decodes macroblock_layer() (7.3.5) of an I slice and
// reconstructs the macroblock.
func (s *sliceDecoder) macroblock(addr int, m *mbInfo) error {
	mbType, err := s.mbType(addr)
	if err != nil {
		return err
	}
	s.scan4, s.scan8 = &zigzag4, &zigzag8
	if s.field {
		s.scan4, s.scan8 = &field4, &field8
	}
	if mbType == 25 {
		return s.pcm(addr, m)
	}
	chroma := s.p.chroma
	if mbType == 0 {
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
		cbp, err := s.codedBlockPattern(addr, m)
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
	s.reconstruct(addr, m, pred16)
	return nil
}

// mbType reads mb_type of an I slice: 0 I_NxN, 1 to 24 I_16x16, 25 I_PCM.
func (s *sliceDecoder) mbType(addr int) (int, error) {
	if !s.isCAB {
		t := int(s.r.UE())
		if t > 25 {
			return 0, fmt.Errorf("mb_type %d in an I slice", t)
		}
		return t, nil
	}
	inc := 0
	for dir := 0; dir < 2; dir++ {
		if n, _, _, ok := s.neighbor(addr, 0, 0, dir, 16); ok && s.p.mbs[n].kind != mbI4x4 && s.p.mbs[n].kind != mbI8x8 {
			inc++
		}
	}
	c := &s.c
	if c.decision(3+inc) == 0 {
		return 0, nil
	}
	if c.terminate() == 1 {
		return 25, nil
	}
	t := 1 + 12*c.decision(3+3)
	if c.decision(3+4) == 1 {
		t += 4 + 4*c.decision(3+5)
	}
	t += 2 * c.decision(3+6)
	t += c.decision(3 + 7)
	return t, nil
}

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

// codedBlockPattern reads coded_block_pattern of an I_NxN macroblock.
func (s *sliceDecoder) codedBlockPattern(addr int, m *mbInfo) (uint8, error) {
	if !s.isCAB {
		k := int(s.r.UE())
		if s.p.chroma {
			if k >= len(cbpIntra) {
				return 0, fmt.Errorf("coded_block_pattern code %d", k)
			}
			return cbpIntra[k], nil
		}
		if k >= len(cbpIntraGray) {
			return 0, fmt.Errorf("coded_block_pattern code %d", k)
		}
		return cbpIntraGray[k], nil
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
				if k > 2*52 {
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
	if d < -26 || d > 25 {
		return fmt.Errorf("mb_qp_delta %d is outside -26..25", d)
	}
	s.prevQPDelta = d != 0
	s.qp = (s.qp + d + 52) % 52
	return nil
}

// pcm reads the samples of an I_PCM macroblock into the picture.
func (s *sliceDecoder) pcm(addr int, m *mbInfo) error {
	p := s.p
	m.kind = mbPCM
	m.qp = int8(s.qp)
	m.cbp = 0x2f
	m.chromaPred = 0
	m.cbf = 1<<27 - 1
	for i := range m.nz {
		m.nz[i] = 16
	}
	for i := range m.modes {
		m.modes[i] = 2
	}
	s.prevQPDelta = false
	s.r.Align()
	n := 256
	if p.chroma {
		n += 128
	}
	at := s.r.Pos() >> 3
	if at+n > len(s.r.Data()) {
		return errOver
	}
	data := s.r.Data()[at : at+n]
	s.r.Skip(8 * n)
	off, pitch := p.lumaPos(addr)
	for y := 0; y < 16; y++ {
		copy(p.y[off+y*pitch:off+y*pitch+16], data[16*y:])
	}
	if p.chroma {
		off, pitch = p.chromaPos(addr)
		for y := 0; y < 8; y++ {
			copy(p.cb[off+y*pitch:off+y*pitch+8], data[256+8*y:])
			copy(p.cr[off+y*pitch:off+y*pitch+8], data[320+8*y:])
		}
	}
	if s.isCAB {
		return s.c.start()
	}
	return nil
}
