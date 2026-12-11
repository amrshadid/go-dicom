package h264

import "github.com/amrshadid/go-dicom/internal/video"

// Macroblock kinds.
const (
	mbI4x4 = 1 + iota
	mbI8x8
	mbI16x16
	mbPCM
)

// mbInfo is what the decoding of later macroblocks and the deblocking
// filter need of a decoded macroblock.
type mbInfo struct {
	slice      int32 // 1 + the number of its slice in the picture; 0 until decoded
	kind       uint8
	field      bool // a field macroblock of an MBAFF frame
	t8x8       bool // transform_size_8x8_flag
	qp         int8 // QPY
	cbp        uint8
	chromaPred uint8
	modes      [16]int8 // Intra4x4PredMode by luma4x4BlkIdx; an Intra8x8PredMode on its four
	// nz is TotalCoeff(coeff_token) of each 4x4 block: luma by
	// luma4x4BlkIdx, then Cb and Cr AC by chroma4x4BlkIdx.
	nz [24]uint8
	// cbf is coded_block_flag of each block, in the bits of cbfLuma,
	// cbfCb, cbfCr and the DC bits below: 0 where the block is not
	// coded at all (its coded_block_pattern bit is 0).
	cbf uint32
}

// The bits of mbInfo.cbf.
const (
	cbfCbAC   = 16 // Cb AC blocks, 16 to 19
	cbfCrAC   = 20 // Cr AC blocks, 20 to 23
	cbfLumaDC = 24
	cbfCbDC   = 25
	cbfCrDC   = 26
)

// sliceParams are what the deblocking filter needs of a slice.
type sliceParams struct {
	disable                 int
	alphaOffset, betaOffset int
	cbOffset, crOffset      int
}

// picture is a frame or field being decoded into its frame buffer.
type picture struct {
	sps    *video.AVCSPS
	frame  *frameBuf
	field  bool // a field picture
	bottom bool
	mbaff  bool
	chroma bool // ChromaArrayType 1
	w, h   int  // in macroblocks
	mbs    []mbInfo
	slices []sliceParams
	// The planes and where the picture's rows are in them: row r of the
	// picture begins at off + r*pitch.
	y, cb, cr      []uint8
	yOff, cOff     int
	yPitch, cPitch int
	stride         int // the frame's luma stride
	decoded        int
	// groups is the slice group map of the current slice's picture
	// parameter set, nil for one slice group.
	groups *sliceGroups
}

func newPicture(f *frameBuf, h *video.AVCSlice) *picture {
	sps := h.SPS
	p := &picture{sps: sps, frame: f, field: h.FieldPic, bottom: h.Bottom, mbaff: h.MbaffFrame,
		chroma: sps.ChromaFormatIDC == 1, w: sps.PicWidthInMbs, h: sps.FrameHeightInMbs,
		y: f.y, cb: f.cb, cr: f.cr, stride: sps.CodedWidth}
	p.yPitch, p.cPitch = p.stride, p.stride/2
	if p.field {
		p.h /= 2
		if p.bottom {
			p.yOff, p.cOff = p.yPitch, p.cPitch
		}
		p.yPitch *= 2
		p.cPitch *= 2
	}
	p.mbs = make([]mbInfo, p.w*p.h)
	return p
}

// lumaPos returns where macroblock addr's top left luma sample is in the
// luma plane, and its row pitch.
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

// chromaPos is lumaPos for the chroma planes of 4:2:0.
func (p *picture) chromaPos(addr int) (off, pitch int) {
	cs := p.stride / 2
	if !p.mbaff {
		return p.cOff + addr/p.w*8*p.cPitch + addr%p.w*8, p.cPitch
	}
	pair, bot := addr>>1, addr&1
	x, y := pair%p.w*8, pair/p.w*16
	if p.mbs[addr].field {
		return (y+bot)*cs + x, 2 * cs
	}
	return (y+8*bot)*cs + x, cs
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
