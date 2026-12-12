package h264

import (
	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// Macroblock kinds.
const (
	mbI4x4 = 1 + iota
	mbI8x8
	mbI16x16
	mbPCM
	mbInter // a P or B macroblock, skipped ones included
)

// mbInfo is what the decoding of later macroblocks and the deblocking
// filter need of a decoded macroblock.
type mbInfo struct {
	slice      int32 // 1 + the number of its slice in the picture; 0 until decoded
	kind       uint8
	field      bool // a field macroblock of an MBAFF frame
	t8x8       bool // transform_size_8x8_flag
	si         bool // the SI macroblock of an SI slice
	qp         int8 // QPY
	cbp        uint8
	chromaPred uint8
	modes      [16]int8 // Intra4x4PredMode by luma4x4BlkIdx; an Intra8x8PredMode on its four
	// nz is TotalCoeff(coeff_token) of each 4x4 block, at 16*c + blk
	// for component c (0 luma, 1 Cb, 2 Cr): luma4x4BlkIdx, or the
	// chroma4x4BlkIdx of the AC blocks of 4:2:0 and 4:2:2.
	nz [48]uint8
	// cbf is coded_block_flag of each block, bit 16*c + blk as in nz and
	// bit cbfDC + c for the DC block of component c: 0 where the block
	// is not coded at all (its coded_block_pattern bit is 0).
	cbf uint64

	// The inter prediction of the macroblock. skip is set for P_Skip and
	// B_Skip, direct16 for B_Skip and B_Direct_16x16, and direct has a bit
	// for each 8x8 block predicted in direct mode (B_Direct_8x8 too).
	skip, direct16 bool
	direct         uint8
	// refIdx is refIdxL0 and refIdxL1 of each 8x8 block in raster order,
	// -1 where the list is not used; mv the motion vectors of each 4x4
	// block in raster order, 0 where the list is not used.
	refIdx [2][4]int8
	mv     [2][16]refpicMV
	// mvd is the absolute mvd_lX of each 4x4 block in raster order, at most
	// 127, for the contexts of later ones (9.3.3.1.1.7).
	mvd [2][16][2]uint8
}

// bDirect16 reports whether a macroblock is B_Skip or B_Direct_16x16.
func (m *mbInfo) bDirect16() bool { return m.direct16 }

// isIntra reports whether a decoded macroblock is intra coded.
func (m *mbInfo) isIntra() bool { return m.kind != mbInter }

// cbfDC is the bit of mbInfo.cbf for the DC block of luma; Cb's and Cr's
// follow it.
const cbfDC = 48

// sliceParams are what the deblocking filter and later pictures need of a
// slice: its filter parameters, its type and its reference picture lists.
type sliceParams struct {
	disable                 int
	alphaOffset, betaOffset int
	cbOffset, crOffset      int
	typ                     int
	lists                   [2][]refEntry
	// weights is the weighted prediction of the slice: nil for the
	// default; implicit is set for weighted_bipred_idc 2 in a B slice.
	weights  *video.AVCPredWeights
	implicit bool
}

// picture is a frame or field being decoded into its frame of the
// decoded picture buffer.
type picture struct {
	sps    *video.AVCSPS
	pic    *refpic.Picture[uint16]
	fd     *frameData
	index  int  // the frame's place in output order
	field  bool // a field picture
	bottom bool
	mbaff  bool
	chroma bool // ChromaArrayType 1 or 2: chroma coded as DC and AC blocks
	// mbHC is MbHeightC, the rows of a macroblock's chroma: 8 in 4:2:0,
	// 16 in 4:2:2; cblk the chroma AC blocks of each component.
	mbHC, cblk int
	// comps is the components coded like luma: 3 in 4:4:4, whose Cb and
	// Cr are (8.3.4.5, 8.5.5), 1 otherwise.
	comps int
	// cp is the slices' ColorPlane when the SPS has SeparateColorPlane:
	// the picture is then one color plane of the frame, decoded as a
	// monochrome picture is (7.4.2.1.1, 7.4.3), into plane cp of the
	// frame, with macroblocks of its own.
	cp     int
	w, h   int // in macroblocks
	mbs    []mbInfo
	slices []sliceParams
	// The planes and where the picture's rows are in them: row r of the
	// picture begins at off + r*pitch.
	y, cb, cr      []uint16
	yOff, cOff     int
	yPitch, cPitch int
	stride         int // the frame's luma stride
	decoded        int
	// bdY and bdC are the bit depths of luma and chroma, maxY and maxC
	// the largest sample of each.
	bdY, bdC   uint
	maxY, maxC int32
	// qpOffY and qpOffC are QpBdOffsetY and QpBdOffsetC, 6 * (BitDepth -
	// 8): QPY runs from -qpOffY to 51 and the scaling uses QPY + qpOffY
	// (7.4.2.1.1).
	qpOffY, qpOffC int
	// poc is PicOrderCnt of the picture: the frame's smaller order count,
	// or the field's own (8.2.1).
	poc int64
	// exact is cleared when a macroblock is predicted from a picture that
	// was not decoded exactly, or from none.
	exact bool
	// groups is the slice group map of the current slice's picture
	// parameter set, nil for one slice group.
	groups *sliceGroups
}

// newPicture is the picture of frame pic whose first slice is h: color
// plane cp of it when the SPS codes the planes separately, cp 0 otherwise.
func newPicture(pic *refpic.Picture[uint16], h *video.AVCSlice, index, cp int) *picture {
	sps := h.SPS
	fd := fdata(pic)
	mbs, slices := fd.planeOf(cp)
	p := &picture{sps: sps, pic: pic, fd: fd, index: index, field: h.FieldPic, bottom: h.Bottom,
		mbaff: h.MbaffFrame, chroma: sps.ChromaArrayType == 1 || sps.ChromaArrayType == 2, cp: cp,
		w: sps.PicWidthInMbs, h: sps.FrameHeightInMbs,
		y: refPlane(pic, cp).Pix, cb: pic.Cb.Pix, cr: pic.Cr.Pix, stride: pic.Y.Stride, slices: *slices, exact: true}
	p.bdY, p.bdC = uint(sps.BitDepthLuma), uint(sps.BitDepthChroma)
	p.maxY, p.maxC = int32(1)<<p.bdY-1, int32(1)<<p.bdC-1
	p.qpOffY, p.qpOffC = 6*int(p.bdY-8), 6*int(p.bdC-8)
	p.mbHC, p.cblk, p.comps = 8, 4, 1
	switch {
	case sps.ChromaFormatIDC == 2:
		p.mbHC, p.cblk = 16, 8
	case sps.ChromaFormatIDC == 3 && !sps.SeparateColorPlane:
		p.cblk, p.comps = 0, 3
	}
	p.yPitch, p.cPitch = p.stride, pic.Cb.Stride
	p.mbs = *mbs
	if p.field {
		p.h /= 2
		p.mbs = (*mbs)[:p.w*p.h]
		if p.bottom {
			p.yOff, p.cOff = p.yPitch, p.cPitch
			p.mbs = (*mbs)[p.w*p.h:]
		}
		p.yPitch *= 2
		p.cPitch *= 2
	}
	clear(p.mbs)
	return p
}

// refPlane is color plane cp of frame pic: Y, Cb or Cr. A picture of
// separate color planes is predicted from the same plane of its
// reference frames, each plane being a monochrome picture of its own
// (7.4.3: no plane's decoding depends on another's).
func refPlane(pic *refpic.Picture[uint16], cp int) *refpic.Plane[uint16] {
	switch cp {
	case 1:
		return &pic.Cb
	case 2:
		return &pic.Cr
	}
	return &pic.Y
}

// plane is the plane of component c (0 luma, 1 Cb, 2 Cr) and its largest
// sample.
func (p *picture) plane(c int) ([]uint16, int32) {
	switch c {
	case 1:
		return p.cb, p.maxC
	case 2:
		return p.cr, p.maxC
	}
	return p.y, p.maxY
}

// lumaPos returns where macroblock addr's top left luma sample is in the
// luma plane, and its row pitch: in the Cb and Cr planes too in 4:4:4,
// whose planes are laid out as luma's.
func (p *picture) lumaPos(addr int) (off, pitch int) {
	if !p.mbaff {
		return p.yOff + addr/p.w*16*p.yPitch + addr%p.w*16, p.yPitch
	}
	pair, bot := addr>>1, addr&1
	x, y := pair%p.w*16, pair/p.w*32
	if p.mbs[addr].field {
		return (y+bot)*p.stride + x, 2 * p.stride
	}
	return (y+16*bot)*p.stride + x, p.stride
}

// chromaPos is lumaPos for the chroma planes of 4:2:0 and 4:2:2, whose
// macroblocks are 8 samples wide and mbHC high.
func (p *picture) chromaPos(addr int) (off, pitch int) {
	cs, hc := p.stride/2, p.mbHC
	if !p.mbaff {
		return p.cOff + addr/p.w*hc*p.cPitch + addr%p.w*8, p.cPitch
	}
	pair, bot := addr>>1, addr&1
	x, y := pair%p.w*8, pair/p.w*2*hc
	if p.mbs[addr].field {
		return (y+bot)*cs + x, 2 * cs
	}
	return (y+hc*bot)*cs + x, cs
}

// floorDiv is x / n rounded down, for n > 0.
func floorDiv(x, n int) int {
	if x >= 0 {
		return x / n
	}
	return -((n - 1 - x) / n)
}

// locate finds the macroblock covering the sample (x, y) of a plane whose
// macroblocks are size samples wide and high (16 for luma, 8 for 4:2:0
// chroma), (x, y) counted from macroblock addr's top left sample in addr's
// own rows (H.264 6.4.12). It returns the macroblock, the sample's place in
// it, and whether the macroblock is available: decoded, and in addr's
// slice. Samples are found where they are in the frame, which for an MBAFF
// frame (6.4.12.2) gives Table 6-4's macroblocks: a field macroblock's rows
// above and to the left are those of its own parity.
func (p *picture) locate(addr, x, y, size int) (n, xW, yW int, ok bool) {
	if !p.mbaff {
		mx, my := addr%p.w+floorDiv(x, size), addr/p.w+floorDiv(y, size)
		if mx < 0 || mx >= p.w || my < 0 || my >= p.h {
			return 0, 0, 0, false
		}
		n = my*p.w + mx
		xW, yW = x-floorDiv(x, size)*size, y-floorDiv(y, size)*size
		return n, xW, yW, n == addr || p.mbs[n].slice != 0 && p.mbs[n].slice == p.mbs[addr].slice
	}
	pair, bot := addr>>1, addr&1
	var fy int
	if p.mbs[addr].field {
		fy = 2*y + bot
	} else {
		fy = bot*size + y
	}
	dx, dy := floorDiv(x, size), floorDiv(fy, 2*size)
	px, py := pair%p.w+dx, pair/p.w+dy
	if px < 0 || px >= p.w || py < 0 || py >= p.h/2 {
		return 0, 0, 0, false
	}
	npair := py*p.w + px
	top := 2 * npair
	rx, ry := x-dx*size, fy-dy*2*size
	field := p.mbs[top].field
	if npair == pair {
		field = p.mbs[addr].field
	} else if p.mbs[top].slice == 0 {
		return 0, 0, 0, false
	}
	if field {
		n, yW = top+ry&1, ry>>1
	} else {
		n, yW = top+ry/size, ry%size
	}
	return n, rx, yW, n == addr || p.mbs[n].slice != 0 && p.mbs[n].slice == p.mbs[addr].slice
}

// The place of each luma4x4BlkIdx in its macroblock (6.4.3).
var blkX = [16]int{0, 4, 0, 4, 8, 12, 8, 12, 0, 4, 0, 4, 8, 12, 8, 12}
var blkY = [16]int{0, 0, 4, 4, 0, 0, 4, 4, 8, 8, 12, 12, 8, 8, 12, 12}

// blkIdx is luma4x4BlkIdx of the 4x4 block holding luma sample (x, y).
func blkIdx(x, y int) int {
	return (y>>3)<<3 | (x>>3)<<2 | (y>>2&1)<<1 | x>>2&1
}
