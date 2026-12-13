package hevc

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/video"
)

// saoParams are the sample adaptive offset parameters of a CTB for one
// color component (7.4.9.3).
type saoParams struct {
	typ    uint8 // SaoTypeIdx: 0 off, 1 band offset, 2 edge offset
	band   uint8 // sao_band_position
	class  uint8 // SaoEoClass
	offset [5]int16
}

// The kinds of edge the deblocking filter looks at (8.7.2.3, 8.7.2.4).
const (
	edgeTransform = 1 << iota // the edge of a transform block
	edgePU                    // the edge of a prediction block
)

// picture is the picture being decoded: its samples, the geometry of its
// CTBs, tiles and minimum blocks, and what the loop filters need of every
// block.
type picture struct {
	frame *frameBuf
	sps   *video.HEVCSPS
	pps   *video.HEVCPPS

	w, h      int // pic_width/height_in_luma_samples
	chroma    bool
	cat       int // ChromaArrayType
	sw, sh    int // log2 of SubWidthC and SubHeightC
	bdY, bdC  int
	ctbLog2   int
	ctbSize   int
	wCtb      int
	hCtb      int
	minTbLog2 int
	wTb       int

	rsToTs, tsToRs []int32
	tileID         []int32 // by CtbAddrInTs
	colBd, rowBd   []int   // tile boundaries in CTBs
	zs             []int32 // MinTbAddrZs, row after row of minimum transform blocks

	// Per 4x4 luma block, row after row of w4.
	w4, h4    int
	intraMode []uint8 // IntraPredModeY, INTRA_DC for PCM
	modeC     []uint8 // IntraPredModeC
	qp        []int8  // QpY of the coding unit
	ctDepth   []uint8 // CtDepth
	noFilter  []bool  // pcm with pcm_loop_filter_disabled_flag, or cu_transquant_bypass_flag
	edgeV     []uint8 // the left edge of the block is an edge to deblock: edgeTransform, edgePU
	edgeH     []uint8 // and the top edge
	intra     []bool  // CuPredMode is MODE_INTRA
	skip      []bool  // cu_skip_flag
	cbfY      []bool  // the luma transform block holds a coefficient other than 0
	pus       []puInfo
	palette   []bool  // palette_mode_flag, whose samples the deblocking filter leaves
	bsBuf     []uint8 // the boundary strengths of the edges of one direction

	// Per CTB in raster scan.
	ctbSlice []int32 // index of slices, -1 before the CTB is decoded
	sao      [][3]saoParams

	// spsSCC and ppsSCC are the screen content extensions of the SPS and
	// PPS of a picture of layer 0, nil for one of a layer above 0, where
	// their flags are bits version 2 ignores (supportedPPS).
	spsSCC *video.HEVCSPSSCC
	ppsSCC *video.HEVCPPSSCC

	slices  []*video.HEVCSlice // the slice segment headers, dependent ones with their slice's values
	refs    []*sliceRefs       // the reference picture lists of each, nil for an I slice
	addrRs  []int32            // SliceAddrRs of each
	decoded int                // CTBs decoded
}

// newPicture lays out the picture of sps and pps in f.
func newPicture(f *frameBuf, sps *video.HEVCSPS, pps *video.HEVCPPS, old *picture) (*picture, error) {
	p := old
	if p == nil {
		p = &picture{}
	}
	*p = picture{frame: f, sps: sps, pps: pps, w: sps.PicWidth, h: sps.PicHeight,
		chroma: sps.ChromaFormatIDC != 0, cat: sps.ChromaFormatIDC, sw: sps.SubWidthC >> 1, sh: sps.SubHeightC >> 1,
		bdY: sps.BitDepthLuma, bdC: sps.BitDepthChroma,
		ctbLog2: sps.Log2CtbSize, ctbSize: sps.CtbSize, wCtb: sps.PicWidthInCtbs, hCtb: sps.PicHeightInCtbs,
		minTbLog2: sps.Log2MinTbSize,
		rsToTs:    p.rsToTs[:0], tsToRs: p.tsToRs[:0], tileID: p.tileID[:0], zs: p.zs[:0],
		intraMode: p.intraMode, modeC: p.modeC, qp: p.qp, ctDepth: p.ctDepth, noFilter: p.noFilter, edgeV: p.edgeV,
		edgeH: p.edgeH, intra: p.intra, skip: p.skip, cbfY: p.cbfY, pus: p.pus, palette: p.palette, ctbSlice: p.ctbSlice,
		sao:    p.sao,
		slices: p.slices[:0], refs: p.refs[:0], addrRs: p.addrRs[:0], bsBuf: p.bsBuf}
	if f.layer == 0 {
		p.spsSCC, p.ppsSCC = sps.SCC, pps.SCC
	}
	if err := p.tiles(); err != nil {
		return nil, err
	}
	p.w4, p.h4 = p.w>>2, p.h>>2
	n := p.w4 * p.h4
	p.intraMode = resize(p.intraMode, n)
	p.modeC = resize(p.modeC, n)
	p.qp = resize(p.qp, n)
	p.ctDepth = resize(p.ctDepth, n)
	p.noFilter = resize(p.noFilter, n)
	p.edgeV = resize(p.edgeV, n)
	p.edgeH = resize(p.edgeH, n)
	p.intra = resize(p.intra, n)
	p.skip = resize(p.skip, n)
	p.cbfY = resize(p.cbfY, n)
	p.pus = resize(p.pus, n)
	p.palette = resize(p.palette, n)
	clear(p.palette)
	clear(p.noFilter)
	clear(p.edgeV)
	clear(p.edgeH)
	clear(p.cbfY)
	nCtb := p.wCtb * p.hCtb
	p.ctbSlice = resize(p.ctbSlice, nCtb)
	for i := range p.ctbSlice {
		p.ctbSlice[i] = -1
	}
	p.sao = resize(p.sao, nCtb)
	clear(p.sao)
	p.zscan()
	return p, nil
}

// resize returns s with length n, reusing it when it is large enough.
func resize[T any](s []T, n int) []T {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]T, n)
}

// tiles works out the tile boundaries and the CTB raster and tile scans
// (6.5.1).
func (p *picture) tiles() error {
	pps := p.pps
	cols, rows := pps.NumTileColumns, pps.NumTileRows
	if cols > p.wCtb || rows > p.hCtb {
		return fmt.Errorf("hevc: %dx%d tiles in a picture of %dx%d CTBs", cols, rows, p.wCtb, p.hCtb)
	}
	widths := make([]int, cols)
	heights := make([]int, rows)
	if pps.UniformSpacing || cols == 1 && rows == 1 {
		for i := range cols {
			widths[i] = (i+1)*p.wCtb/cols - i*p.wCtb/cols
		}
		for j := range rows {
			heights[j] = (j+1)*p.hCtb/rows - j*p.hCtb/rows
		}
	} else {
		left, top := p.wCtb, p.hCtb
		for i := 0; i < cols-1; i++ {
			widths[i] = pps.ColumnWidths[i]
			left -= widths[i]
		}
		for j := 0; j < rows-1; j++ {
			heights[j] = pps.RowHeights[j]
			top -= heights[j]
		}
		if left <= 0 || top <= 0 {
			return fmt.Errorf("hevc: the tile columns or rows are wider than the picture")
		}
		widths[cols-1], heights[rows-1] = left, top
	}
	p.colBd = append(p.colBd[:0], 0)
	for i := range cols {
		p.colBd = append(p.colBd, p.colBd[i]+widths[i])
	}
	p.rowBd = append(p.rowBd[:0], 0)
	for j := range rows {
		p.rowBd = append(p.rowBd, p.rowBd[j]+heights[j])
	}
	n := p.wCtb * p.hCtb
	p.rsToTs = resize(p.rsToTs, n)
	p.tsToRs = resize(p.tsToRs, n)
	p.tileID = resize(p.tileID, n)
	for rs := range n {
		tbX, tbY := rs%p.wCtb, rs/p.wCtb
		tileX, tileY := 0, 0
		for i := range cols {
			if tbX >= p.colBd[i] {
				tileX = i
			}
		}
		for j := range rows {
			if tbY >= p.rowBd[j] {
				tileY = j
			}
		}
		// The CTBs of the tiles before this one, then those before it in its
		// own tile (6-5).
		v := 0
		for i := range tileX {
			v += heights[tileY] * widths[i]
		}
		for j := range tileY {
			v += p.wCtb * heights[j]
		}
		v += (tbY-p.rowBd[tileY])*widths[tileX] + tbX - p.colBd[tileX]
		p.rsToTs[rs] = int32(v)
		p.tsToRs[v] = int32(rs)
	}
	tid := 0
	for j := range rows {
		for i := range cols {
			for y := p.rowBd[j]; y < p.rowBd[j+1]; y++ {
				for x := p.colBd[i]; x < p.colBd[i+1]; x++ {
					p.tileID[p.rsToTs[y*p.wCtb+x]] = int32(tid)
				}
			}
			tid++
		}
	}
	return nil
}

// zscan works out MinTbAddrZs (6-10).
func (p *picture) zscan() {
	p.wTb = p.w >> p.minTbLog2
	hTb := p.h >> p.minTbLog2
	p.zs = resize(p.zs, p.wTb*hTb)
	shift := p.ctbLog2 - p.minTbLog2
	for y := range hTb {
		for x := range p.wTb {
			tbX, tbY := (x<<p.minTbLog2)>>p.ctbLog2, (y<<p.minTbLog2)>>p.ctbLog2
			v := int(p.rsToTs[tbY*p.wCtb+tbX]) << (shift * 2)
			for i := range shift {
				m := 1 << i
				if m&x != 0 {
					v += m * m
				}
				if m&y != 0 {
					v += 2 * m * m
				}
			}
			p.zs[y*p.wTb+x] = int32(v)
		}
	}
}

// ctbOf is the raster address of the CTB holding luma sample (x, y).
func (p *picture) ctbOf(x, y int) int { return (y>>p.ctbLog2)*p.wCtb + x>>p.ctbLog2 }

// available is the availability of the block holding luma sample (xN, yN)
// to the block at (xCur, yCur) (6.4.1): inside the picture, before it in
// z-scan order, in the same slice and in the same tile.
func (p *picture) available(xCur, yCur, xN, yN int) bool {
	if xN < 0 || yN < 0 || xN >= p.w || yN >= p.h {
		return false
	}
	zn := p.zs[(yN>>p.minTbLog2)*p.wTb+xN>>p.minTbLog2]
	if zn > p.zs[(yCur>>p.minTbLog2)*p.wTb+xCur>>p.minTbLog2] {
		return false
	}
	cn, cc := p.ctbOf(xN, yN), p.ctbOf(xCur, yCur)
	sn, sc := p.ctbSlice[cn], p.ctbSlice[cc]
	if sn < 0 || sc < 0 || p.addrRs[sn] != p.addrRs[sc] {
		return false
	}
	return p.tileID[p.rsToTs[cn]] == p.tileID[p.rsToTs[cc]]
}

// at4 is the index of the 4x4 block holding luma sample (x, y).
func (p *picture) at4(x, y int) int { return (y>>2)*p.w4 + x>>2 }

// fill4 sets the 4x4 blocks of a square of luma samples to v in a.
func fill4[T any](p *picture, a []T, x0, y0, size int, v T) {
	n := max(size>>2, 1)
	for j := range n {
		row := a[((y0>>2)+j)*p.w4+x0>>2:]
		for i := range n {
			row[i] = v
		}
	}
}
