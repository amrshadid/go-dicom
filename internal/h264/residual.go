package h264

import "errors"

// Values of ctxBlockCat (H.264 Table 9-42).
const (
	catLumaDC  = iota // Intra16x16DCLevel
	catLumaAC         // Intra16x16ACLevel
	catLuma4x4        // LumaLevel4x4
	catChromaDC
	catChromaAC
	catLuma8x8 // LumaLevel8x8
)

// The context offsets of each ctxBlockCat (Table 9-40).
var (
	cbfCatOffset = [5]int{0, 4, 8, 12, 16}
	sigCatOffset = [5]int{0, 15, 29, 44, 47}
	absCatOffset = [5]int{0, 10, 20, 30, 39}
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

// chromaPos is the raster place of the chroma DC coefficients of 4:2:0
// (8.5.11.1: c is the 2x2 array of chroma DC levels in raster order).
var chromaDCPos = [4]uint8{0, 1, 2, 3}

// residual reads residual() (7.3.5.3) of macroblock m into the
// coefficient arrays of s.
func (s *sliceDecoder) residual(addr int, m *mbInfo) error {
	s.coded, s.chromaC = 0, 0
	cbpL, cbpC := m.cbp&15, m.cbp>>4
	if m.kind == mbI16x16 {
		n, err := s.block(addr, m, catLumaDC, 0, s.dcY[:], s.scan4[:], 16)
		if err != nil {
			return err
		}
		if n > 0 {
			m.cbf |= 1 << cbfLumaDC
		}
	}
	for b8 := 0; b8 < 4; b8++ {
		if cbpL>>b8&1 == 0 {
			continue
		}
		if m.t8x8 {
			s.coded |= 1 << b8
			if s.isCAB {
				n, err := s.cabacBlock(catLuma8x8, 0, s.coef8[b8][:], s.scan8[:], 64)
				if err != nil {
					return err
				}
				m.cbf |= 15 << (4 * b8) // coded_block_flag of an 8x8 block is 1 (7.4.5.3.3)
				for i := 0; i < 4; i++ {
					m.nz[4*b8+i] = uint8(n)
				}
				continue
			}
			pos := &pos8Frame
			if s.field {
				pos = &pos8Field
			}
			for i := 0; i < 4; i++ {
				if _, err := s.block(addr, m, catLuma4x4, 4*b8+i, s.coef8[b8][:], pos[i][:], 16); err != nil {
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
				n, err = s.block(addr, m, catLumaAC, blk, s.coef[blk][:], s.scan4[1:], 15)
			} else {
				n, err = s.block(addr, m, catLuma4x4, blk, s.coef[blk][:], s.scan4[:], 16)
			}
			if err != nil {
				return err
			}
			if n > 0 {
				s.coded |= 1 << (4 + blk)
			}
		}
	}
	if !s.p.chroma || cbpC == 0 {
		return nil
	}
	for c := 0; c < 2; c++ {
		n, err := s.block(addr, m, catChromaDC, c, s.dcC[c][:], chromaDCPos[:], 4)
		if err != nil {
			return err
		}
		if n > 0 {
			m.cbf |= 1 << (cbfCbDC + c)
			s.chromaC |= 1 << c
		}
	}
	if cbpC != 2 {
		return nil
	}
	for c := 0; c < 2; c++ {
		for b := 0; b < 4; b++ {
			n, err := s.block(addr, m, catChromaAC, 4*c+b, s.ac[c][b][:], s.scan4[1:], 15)
			if err != nil {
				return err
			}
			if n > 0 {
				s.coded |= 1 << (20 + 4*c + b)
			}
		}
	}
	return nil
}

// block reads one residual block of ctxBlockCat cat: idx is its
// luma4x4BlkIdx, the component of a chroma DC block, or 4*component +
// chroma4x4BlkIdx of a chroma AC block. Coefficient k goes to out[pos[k]].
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
	nC := -1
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
	n, err := cavlcBlock(&s.r, nC, out, pos, 0, maxNum-1, maxNum)
	if err != nil {
		return 0, err
	}
	s.record(m, cat, idx, n)
	return n, nil
}

// record keeps TotalCoeff n of a block, and its coded_block_flag.
func (s *sliceDecoder) record(m *mbInfo, cat, idx, n int) {
	switch cat {
	case catLumaAC, catLuma4x4:
		m.nz[idx] = uint8(n)
		if n > 0 {
			m.cbf |= 1 << idx
		}
	case catChromaAC:
		m.nz[16+idx] = uint8(n)
		if n > 0 {
			m.cbf |= 1 << (cbfCbAC + idx)
		}
	}
}

// neighborBlock finds block A (dir 0) or B (dir 1) of block idx of
// ctxBlockCat cat (6.4.11.4, 6.4.11.5): the macroblock, the block's index
// in mbInfo.nz and cbf, and whether it is available.
func (s *sliceDecoder) neighborBlock(addr, cat, idx, dir int) (n, k int, ok bool) {
	if cat == catChromaAC {
		c, b := idx>>2, idx&3
		n, xW, yW, ok := s.neighbor(addr, b&1*4, b>>1*4, dir, 8)
		return n, 16 + 4*c + yW>>2<<1 | xW>>2, ok
	}
	n, xW, yW, ok := s.neighbor(addr, blkX[idx], blkY[idx], dir, 16)
	return n, blkIdx(xW, yW), ok
}

// cbfCond is condTermFlagN of coded_block_flag (9.3.3.1.1.9) for block
// idx of ctxBlockCat cat, A for dir 0 and B for dir 1. Blocks of
// macroblocks that are not available count as coded in an intra
// macroblock and as not coded in an inter one; an I_PCM macroblock has
// every flag set.
func (s *sliceDecoder) cbfCond(addr, cat, idx, dir int) bool {
	var n, bit int
	var ok bool
	switch cat {
	case catLumaDC:
		n, _, _, ok = s.neighbor(addr, 0, 0, dir, 16)
		bit = cbfLumaDC
	case catChromaDC:
		n, _, _, ok = s.neighbor(addr, 0, 0, dir, 16)
		bit = cbfCbDC + idx
	case catChromaAC:
		n, bit, ok = s.neighborBlock(addr, cat, idx, dir)
		bit += cbfCbAC - 16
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
// with ctxIdxInc inc for coded_block_flag; an 8x8 block of 4:2:0 has none.
func (s *sliceDecoder) cabacBlock(cat, inc int, out []int32, pos []uint8, maxNum int) (int, error) {
	c := &s.c
	if cat != catLuma8x8 && c.decision(85+cbfCatOffset[cat]+inc) == 0 {
		return 0, nil
	}
	fld := boolInt(s.field)
	var sigBase, lastBase, absBase int
	if cat == catLuma8x8 {
		sigBase, lastBase, absBase = 402+34*fld, 417+34*fld, 426
	} else {
		sigBase = 105 + 172*fld + sigCatOffset[cat]
		lastBase = 166 + 172*fld + sigCatOffset[cat]
		absBase = 227 + absCatOffset[cat]
	}
	var idx [64]uint8
	n := 0
	last := false
	for i := 0; i < maxNum-1; i++ {
		si, li := i, i
		switch cat {
		case catChromaDC:
			si, li = min(i, 2), min(i, 2)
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
	if cat == catChromaDC {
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
