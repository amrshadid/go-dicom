package h264

import "errors"

// Values of ctxBlockCat (H.264 Table 9-42). The Cb and Cr blocks of 4:4:4
// are coded like luma's, in categories 6 to 13.
const (
	catLumaDC  = iota // Intra16x16DCLevel
	catLumaAC         // Intra16x16ACLevel
	catLuma4x4        // LumaLevel4x4
	catChromaDC
	catChromaAC
	catLuma8x8 // LumaLevel8x8
	catCbDC
	catCbAC
	catCb4x4
	catCb8x8
	catCrDC
	catCrAC
	catCr4x4
	catCr8x8
)

// compCats are the ctxBlockCat of the DC, AC, 4x4 and 8x8 blocks of each
// component coded like luma.
var compCats = [3][4]int{
	{catLumaDC, catLumaAC, catLuma4x4, catLuma8x8},
	{catCbDC, catCbAC, catCb4x4, catCb8x8},
	{catCrDC, catCrAC, catCr4x4, catCr8x8},
}

// lumaCat is the luma ctxBlockCat a category is coded like.
var lumaCat = [14]int{0, 1, 2, 3, 4, 5, 0, 1, 2, 5, 0, 1, 2, 5}

// catComp is the component of a block of a category coded like luma.
var catComp = [14]int{0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2}

// The first ctxIdx of coded_block_flag, significant_coeff_flag (frame and
// field coded), last_significant_coeff_flag (frame and field) and
// coeff_abs_level_minus1 of each ctxBlockCat: ctxIdxOffset (Table 9-34)
// plus ctxBlockCatOffset (Table 9-40).
var (
	cbfCtx      = [14]int{85, 89, 93, 97, 101, 1012, 460, 464, 468, 1016, 472, 476, 480, 1020}
	sigCtx      = [2][14]int{{105, 120, 134, 149, 152, 402, 484, 499, 513, 660, 528, 543, 557, 718}, {277, 292, 306, 321, 324, 436, 776, 791, 805, 675, 820, 835, 849, 733}}
	lastCtx     = [2][14]int{{166, 181, 195, 210, 213, 417, 572, 587, 601, 690, 616, 631, 645, 748}, {338, 353, 367, 382, 385, 451, 864, 879, 893, 699, 908, 923, 937, 757}}
	absLevelCtx = [14]int{227, 237, 247, 257, 266, 426, 952, 962, 972, 708, 982, 992, 1002, 766}
)

// pos8Frame and pos8Field place coefficient k of the 4x4 part i of a
// CAVLC-coded 8x8 block: it is coefficient 4k+i of the 8x8 block (7.3.5.3).
var pos8Frame, pos8Field = func() (a, b [4][16]uint8) {
	for i := 0; i < 4; i++ {
		for k := 0; k < 16; k++ {
			a[i][k], b[i][k] = zigzag8[4*k+i], field8[4*k+i]
		}
	}
	return a, b
}()

// chromaDCPos and chromaDC422Pos are the raster places of the chroma DC
// levels of 4:2:0, a 2x2 array in raster order, and of 4:2:2, the 4x2
// array c of (8-330): 2*row + column.
var (
	chromaDCPos    = [4]uint8{0, 1, 2, 3}
	chromaDC422Pos = [8]uint8{0, 2, 1, 4, 6, 3, 5, 7}
)

// residual reads residual() (7.3.5.3) of macroblock m into the
// coefficient arrays of s.
func (s *sliceDecoder) residual(addr int, m *mbInfo) error {
	s.coded, s.dcCoded = [3]uint32{}, 0
	for c := 0; c < s.p.comps; c++ {
		if err := s.residualLuma(addr, m, c); err != nil {
			return err
		}
	}
	cbpC := m.cbp >> 4
	if !s.p.chroma || cbpC == 0 {
		return nil
	}
	nb, dcPos := s.p.cblk, chromaDCPos[:]
	if nb == 8 {
		dcPos = chromaDC422Pos[:]
	}
	for c := 1; c < 3; c++ {
		n, err := s.block(addr, m, catChromaDC, c, s.dc[c][:], dcPos, nb)
		if err != nil {
			return err
		}
		if n > 0 {
			m.cbf |= 1 << (cbfDC + c)
			s.dcCoded |= 1 << c
		}
	}
	if cbpC != 2 {
		return nil
	}
	for c := 1; c < 3; c++ {
		for b := 0; b < nb; b++ {
			n, err := s.block(addr, m, catChromaAC, 16*c+b, s.coef[c][b][:], s.scan4[1:], 15)
			if err != nil {
				return err
			}
			if n > 0 {
				s.coded[c] |= 1 << (4 + b)
			}
		}
	}
	return nil
}

// residualLuma reads residual_luma() (7.3.5.3) of component c: luma, or Cb
// or Cr of 4:4:4.
func (s *sliceDecoder) residualLuma(addr int, m *mbInfo, c int) error {
	cats := &compCats[c]
	cbpL := m.cbp & 15
	if m.kind == mbI16x16 {
		n, err := s.block(addr, m, cats[0], 16*c, s.dc[c][:], s.scan4[:], 16)
		if err != nil {
			return err
		}
		if n > 0 {
			m.cbf |= 1 << (cbfDC + c)
			s.dcCoded |= 1 << c
		}
	}
	for b8 := 0; b8 < 4; b8++ {
		if cbpL>>b8&1 == 0 {
			continue
		}
		if m.t8x8 {
			s.coded[c] |= 1 << b8
			if s.isCAB {
				// An 8x8 block has a coded_block_flag in 4:4:4 alone;
				// elsewhere it is 1 (7.4.5.3.3).
				inc := 0
				if s.p.comps == 3 {
					for dir := 0; dir < 2; dir++ {
						if s.cbfCond(addr, cats[3], 16*c+4*b8, dir) {
							inc += 1 << dir
						}
					}
				}
				n, err := s.cabacBlock(cats[3], inc, s.coef8[c][b8][:], s.scan8[:], 64)
				if err != nil {
					return err
				}
				if n > 0 {
					m.cbf |= 15 << (16*c + 4*b8)
				}
				for i := 0; i < 4; i++ {
					m.nz[16*c+4*b8+i] = uint8(n)
				}
				continue
			}
			pos := &pos8Frame
			if s.field {
				pos = &pos8Field
			}
			for i := 0; i < 4; i++ {
				if _, err := s.block(addr, m, cats[2], 16*c+4*b8+i, s.coef8[c][b8][:], pos[i][:], 16); err != nil {
					return err
				}
			}
			continue
		}
		for i := 0; i < 4; i++ {
			blk := 4*b8 + i
			var n int
			var err error
			if m.kind == mbI16x16 {
				n, err = s.block(addr, m, cats[1], 16*c+blk, s.coef[c][blk][:], s.scan4[1:], 15)
			} else {
				n, err = s.block(addr, m, cats[2], 16*c+blk, s.coef[c][blk][:], s.scan4[:], 16)
			}
			if err != nil {
				return err
			}
			if n > 0 {
				s.coded[c] |= 1 << (4 + blk)
			}
		}
	}
	return nil
}

// block reads one residual block of ctxBlockCat cat: idx is 16 * component
// + its luma4x4BlkIdx (of component 0, Cb or Cr coded like luma, the DC
// block's that of block 0), the component of a chroma DC block (1 or 2),
// or 16 * component + chroma4x4BlkIdx of a chroma AC block. Coefficient k goes to out[pos[k]].
// It records the block's TotalCoeff and coded_block_flag in m.
func (s *sliceDecoder) block(addr int, m *mbInfo, cat, idx int, out []int32, pos []uint8, maxNum int) (int, error) {
	if s.isCAB {
		inc := 0
		for dir := 0; dir < 2; dir++ {
			if s.cbfCond(addr, cat, idx, dir) {
				inc += 1 << dir
			}
		}
		n, err := s.cabacBlock(cat, inc, out, pos, maxNum)
		if err != nil {
			return 0, err
		}
		s.record(m, cat, idx, n)
		return n, nil
	}
	// nC is -1 for the chroma DC of 4:2:0, -2 for 4:2:2's (9.2.1).
	nC := -1
	if maxNum == 8 {
		nC = -2
	}
	if cat != catChromaDC {
		var avail [2]bool
		var nN [2]int
		for dir := 0; dir < 2; dir++ {
			n, k, ok := s.neighborBlock(addr, cat, idx, dir)
			if ok {
				avail[dir], nN[dir] = true, int(s.p.mbs[n].nz[k])
			}
		}
		switch {
		case avail[0] && avail[1]:
			nC = (nN[0] + nN[1] + 1) >> 1
		case avail[0]:
			nC = nN[0]
		case avail[1]:
			nC = nN[1]
		default:
			nC = 0
		}
	}
	n, err := cavlcBlock(s.res(), nC, out, pos, 0, maxNum-1, maxNum)
	if err != nil {
		return 0, err
	}
	s.record(m, cat, idx, n)
	return n, nil
}

// record keeps TotalCoeff n of a block, and its coded_block_flag.
func (s *sliceDecoder) record(m *mbInfo, cat, idx, n int) {
	switch lumaCat[cat] {
	case catLumaAC, catLuma4x4, catChromaAC:
		m.nz[idx] = uint8(n)
		if n > 0 {
			m.cbf |= 1 << idx
		}
	}
}

// neighborBlock finds block A (dir 0) or B (dir 1) of block idx of
// ctxBlockCat cat (6.4.11.4, 6.4.11.5): the macroblock, the block's index
// in mbInfo.nz and cbf, and whether it is available.
func (s *sliceDecoder) neighborBlock(addr, cat, idx, dir int) (n, k int, ok bool) {
	if cat == catChromaAC {
		c, b := idx>>4, idx&15
		if s.p.mbHC == 16 {
			// 4:2:2 chroma has the rows of luma and half its columns:
			// its neighbors are found at the luma samples of the same
			// rows.
			n, xW, yW, ok := s.neighbor(addr, b&1*8, b>>1*4, dir, 16)
			return n, 16*c + yW>>2<<1 | xW>>3, ok
		}
		n, xW, yW, ok := s.neighbor(addr, b&1*4, b>>1*4, dir, 8)
		return n, 16*c + yW>>2<<1 | xW>>2, ok
	}
	c, b := idx>>4, idx&15
	n, xW, yW, ok := s.neighbor(addr, blkX[b], blkY[b], dir, 16)
	return n, 16*c + blkIdx(xW, yW), ok
}

// cbfCond is condTermFlagN of coded_block_flag (9.3.3.1.1.9) for block
// idx of ctxBlockCat cat, A for dir 0 and B for dir 1. Blocks of
// macroblocks that are not available count as coded in an intra
// macroblock and as not coded in an inter one; an I_PCM macroblock has
// every flag set.
func (s *sliceDecoder) cbfCond(addr, cat, idx, dir int) bool {
	var n, bit int
	var ok bool
	switch lumaCat[cat] {
	case catLumaDC:
		n, _, _, ok = s.neighbor(addr, 0, 0, dir, 16)
		bit = cbfDC + catComp[cat]
	case catChromaDC:
		n, _, _, ok = s.neighbor(addr, 0, 0, dir, 16)
		bit = cbfDC + idx
	case catLuma8x8:
		// The 8x8 block beside counts only when it is coded as one:
		// in a macroblock with the 8x8 transform and its
		// coded_block_pattern bit set (9.3.3.1.1.9).
		n, bit, ok = s.neighborBlock(addr, cat, idx, dir)
		if !ok {
			return s.intra
		}
		nm := &s.p.mbs[n]
		if nm.kind == mbPCM {
			return true
		}
		if !nm.t8x8 || nm.skip || nm.cbp>>(bit&15>>2)&1 == 0 {
			return false
		}
	default:
		n, bit, ok = s.neighborBlock(addr, cat, idx, dir)
	}
	if !ok {
		return s.intra
	}
	return s.p.mbs[n].cbf>>bit&1 == 1
}

var errLevel = errors.New("h264: coeff_abs_level_minus1 out of range")

// cabacBlock reads residual_block_cabac() (7.3.5.3.3) of ctxBlockCat cat
// with ctxIdxInc inc for coded_block_flag; an 8x8 block has none but in
// 4:4:4.
func (s *sliceDecoder) cabacBlock(cat, inc int, out []int32, pos []uint8, maxNum int) (int, error) {
	c := &s.c
	kind := lumaCat[cat]
	if (kind != catLuma8x8 || s.p.comps == 3) && c.decision(cbfCtx[cat]+inc) == 0 {
		return 0, nil
	}
	fld := boolInt(s.field)
	sigBase, lastBase, absBase := sigCtx[fld][cat], lastCtx[fld][cat], absLevelCtx[cat]
	var idx [64]uint8
	n := 0
	last := false
	for i := 0; i < maxNum-1; i++ {
		si, li := i, i
		switch kind {
		case catChromaDC:
			// Min(numDecodAbsLevel / NumC8x8, 2) (9.3.3.1.3).
			si = min(i/(s.p.cblk/4), 2)
			li = si
		case catLuma8x8:
			si, li = int(sigCoeffFlagOffset8x8[fld][i]), int(lastCoeffFlagOffset8x8[i])
		}
		if c.decision(sigBase+si) == 1 {
			idx[n] = uint8(i)
			n++
			if c.decision(lastBase+li) == 1 {
				last = true
				break
			}
		}
	}
	if !last {
		idx[n] = uint8(maxNum - 1)
		n++
	}
	gt1, eq1 := 0, 0
	gtMax := 4
	if kind == catChromaDC {
		gtMax = 3
	}
	for j := n - 1; j >= 0; j-- {
		inc0 := 0
		if gt1 == 0 {
			inc0 = min(4, 1+eq1)
		}
		abs := int32(1)
		if c.decision(absBase+inc0) == 1 {
			ctx := absBase + 5 + min(gtMax, gt1)
			k := int32(1)
			for k < 14 && c.decision(ctx) == 1 {
				k++
			}
			if k == 14 {
				e := 0
				for c.bypass() == 1 {
					k += 1 << e
					if e++; e > 24 {
						return 0, errLevel
					}
				}
				for e > 0 {
					e--
					k += int32(c.bypass()) << e
				}
			}
			abs = k + 1
		}
		if abs == 1 {
			eq1++
		} else {
			gt1++
		}
		if c.bypass() == 1 {
			abs = -abs
		}
		out[pos[idx[j]]] = abs
	}
	return n, nil
}
