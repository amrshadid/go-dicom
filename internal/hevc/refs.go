package hevc

import (
	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// rps is the reference picture set of the current picture (8.3.2): the
// pictures of the buffer it may predict from, nil where the set names a
// picture the buffer does not hold.
type rps struct {
	stBefore, stAfter, ltCurr []*frameBuf
	// il0 and il1 are RefPicSetInterLayer0 and RefPicSetInterLayer1 of a
	// picture of a layer above 0 (F.8.1.4): the pictures of its reference
	// layers in the same access unit, used for long-term reference.
	il0, il1 []*frameBuf
}

// derive works out the reference picture set of the picture whose first
// slice segment is h and whose PicOrderCntVal is poc, and marks the
// pictures of buf (8.3.2): those of its long-term sets long-term, those
// outside it unused. An IRAP picture with NoRaslOutputFlag (noRasl) has
// marked every picture unused already.
func (r *rps) derive(buf *refpic.DPB[uint16], h *video.HEVCSlice, poc int64, noRasl bool) {
	r.stBefore, r.stAfter, r.ltCurr = r.stBefore[:0], r.stAfter[:0], r.ltCurr[:0]
	if h.IDR() || noRasl {
		buf.MarkAllUnused()
		return
	}
	maxLsb := int64(1) << h.SPS.Log2MaxPOCLsb
	keep := make(map[*refpic.Picture[uint16]]refpic.Marking, 16)
	// The long-term pictures first, from every reference picture (8-5).
	for _, lt := range h.LongTerm {
		want := int64(lt.POCLsb)
		if lt.MSBPresent {
			want += poc - int64(lt.DeltaMSB)*maxLsb - poc&(maxLsb-1)
		}
		var found *refpic.Picture[uint16]
		for _, q := range buf.Pics {
			if q.Ref() && (lt.MSBPresent && q.POC == want || !lt.MSBPresent && q.POC&(maxLsb-1) == want) {
				found = q
				break
			}
		}
		if found != nil {
			keep[found] = refpic.LongTerm
		}
		if lt.UsedByCurr {
			r.ltCurr = append(r.ltCurr, frameOf(found))
		}
	}
	for q, m := range keep {
		q.Marking = m
	}
	// Then the short-term ones, from the short-term reference pictures
	// left (8-6).
	if st := h.ShortTerm; st != nil {
		find := func(delta int) *refpic.Picture[uint16] {
			for _, q := range buf.Pics {
				if q.Marking == refpic.ShortTerm && q.POC == poc+int64(delta) {
					return q
				}
			}
			return nil
		}
		for i, delta := range st.DeltaPOCS0 {
			q := find(delta)
			if q != nil {
				keep[q] = refpic.ShortTerm
			}
			if st.UsedS0[i] {
				r.stBefore = append(r.stBefore, frameOf(q))
			}
		}
		for i, delta := range st.DeltaPOCS1 {
			q := find(delta)
			if q != nil {
				keep[q] = refpic.ShortTerm
			}
			if st.UsedS1[i] {
				r.stAfter = append(r.stAfter, frameOf(q))
			}
		}
	}
	for _, q := range buf.Pics {
		if _, ok := keep[q]; !ok {
			q.Marking = refpic.Unused
		}
	}
}

// frameOf is the frameBuf of q, nil for none.
func frameOf(q *refpic.Picture[uint16]) *frameBuf {
	if q == nil {
		return nil
	}
	return q.Data.(*frameBuf)
}

// sliceRefs are the reference picture lists of a P or B slice (8.3.4),
// with what motion vector prediction needs of each picture: its
// PicOrderCntVal and whether it is long-term.
type sliceRefs struct {
	pic [2][16]*frameBuf
	poc [2][16]int64
	lt  [2][16]bool
	n   [2]int
	// noBackward is NoBackwardPredFlag: no picture of the lists follows
	// the current one in output order (8.5.3.2.9).
	noBackward bool
	// col is ColPic, the collocated picture (8.5.3.2.8).
	col *frameBuf
}

// lists builds the reference picture lists of slice h of the picture
// whose PicOrderCntVal is poc (8.3.4), cur. It returns nil when an entry of
// the lists is not there or not decoded. With pps_curr_pic_ref_enabled_flag
// the current picture follows the others, as a long-term picture, and is
// the last entry of an unmodified list 0 that would not reach it
// otherwise.
func (r *rps) lists(h *video.HEVCSlice, poc int64, cur *frameBuf) *sliceRefs {
	var self []*frameBuf
	if h.CurrPicRef {
		self = []*frameBuf{cur}
	}
	total := len(r.stBefore) + len(r.stAfter) + len(r.ltCurr) + len(r.il0) + len(r.il1) + len(self)
	if total == 0 {
		return nil
	}
	refs := &sliceRefs{noBackward: true}
	var temp [32]*frameBuf
	var tempLT [32]bool
	for x := range 2 {
		n := h.NumRefIdx[x]
		if n == 0 {
			continue
		}
		// RefPicListTemp0 and RefPicListTemp1 (8-8, 8-10, F.8.3.4): the
		// inter-layer reference pictures go after the short-term pictures
		// before the current one, and after the long-term ones.
		sets := [6][]*frameBuf{r.stBefore, r.il0, r.stAfter, r.ltCurr, r.il1, self}
		if x == 1 {
			sets = [6][]*frameBuf{r.stAfter, r.il1, r.stBefore, r.ltCurr, r.il0, self}
		}
		k := 0
		for k < max(n, total) {
			for si, set := range sets {
				for _, f := range set {
					if k < len(temp) {
						temp[k], tempLT[k] = f, si != 0 && si != 2
					}
					k++
				}
			}
		}
		for i := range n {
			e := i
			switch {
			case h.ListEntry[x] != nil:
				e = h.ListEntry[x][i]
			case x == 0 && h.CurrPicRef && total > n && i == n-1:
				e = total - 1
			}
			if e >= min(k, len(temp)) {
				return nil
			}
			f := temp[e]
			if f == nil || f.broken {
				return nil
			}
			refs.pic[x][i], refs.poc[x][i], refs.lt[x][i] = f, f.pic.POC, tempLT[e]
			if f.layer != h.Layer {
				// An inter-layer reference picture has the current
				// picture's PicOrderCntVal (F.8.1.4).
				refs.poc[x][i] = poc
			}
			if refs.poc[x][i] > poc {
				refs.noBackward = false
			}
		}
		refs.n[x] = n
	}
	c := 0
	if h.SliceType == 0 && !h.CollocatedFromL0 {
		c = 1
	}
	if h.TemporalMVP {
		if h.CollocatedRefIdx >= refs.n[c] {
			return nil
		}
		refs.col = refs.pic[c][h.CollocatedRefIdx]
		if len(refs.col.col) == 0 || refs.col.sps.PicWidth != h.SPS.PicWidth || refs.col.sps.PicHeight != h.SPS.PicHeight {
			return nil
		}
	}
	return refs
}

// colMotion is the motion of a 16x16 block of a decoded picture, as the
// temporal motion vector prediction of a later picture reads it
// (8.5.3.2.9): for each list, whether it is used, the vector, and the
// PicOrderCntVal of its reference picture and whether that was long-term
// when the picture was decoded.
type colMotion struct {
	mv   [2]refpic.MV
	poc  [2]int64
	pred [2]bool
	lt   [2]bool
}

// keepMotion keeps the motion of every 16x16 block of the picture, the
// block's top left 4x4 one (8-206), for the pictures predicted after it.
func (p *picture) keepMotion() {
	f := p.frame
	f.colW = (p.w + 15) >> 4
	n := f.colW * ((p.h + 15) >> 4)
	f.col = resize(f.col, n)
	for i := range f.col {
		x, y := i%f.colW<<4, i/f.colW<<4
		m := &f.col[i]
		*m = colMotion{}
		b := p.at4(x, y)
		if p.intra[b] {
			continue
		}
		u := &p.pus[b]
		refs := p.refs[p.ctbSlice[p.ctbOf(x, y)]]
		for l := range 2 {
			if r := u.ref[l]; r >= 0 {
				m.pred[l], m.mv[l], m.poc[l], m.lt[l] = true, u.mv[l], refs.poc[l][r], refs.lt[l][r]
			}
		}
	}
}

// maxLumaPs is MaxLumaPs of general_level_idc (Table A.8), 0 for a level
// the table does not have.
func maxLumaPs(level int) int {
	switch {
	case level <= 0:
		return 0
	case level <= 30:
		return 36864
	case level <= 60:
		return 122880
	case level <= 63:
		return 245760
	case level <= 90:
		return 552960
	case level <= 93:
		return 983040
	case level <= 123:
		return 2228224
	case level <= 156:
		return 8912896
	case level <= 186:
		return 35651584
	}
	return 0
}

// dpbSamples bounds the samples of the pictures the decoded picture
// buffer of sps holds with the one being decoded: A.4.2 lets it hold at
// most 6 pictures of MaxLumaPs, or more of smaller ones to the same total
// (A-2), so 7 pictures of MaxLumaPs luma samples and their 4:2:0 chroma.
// MaxLumaPs is the level's, or the picture's own when that is larger, and
// never more than maxSamples. The SPS of a layer above 0 that takes its
// format from the VPS (MultiLayerExtSpsFlag) has no level of its own: the
// smallest level of A.4.2 whose buffer holds its pictures is taken.
func dpbSamples(sps *video.HEVCSPS, maxSamples int) int {
	ps := max(maxLumaPs(sps.PTL.LevelIDC), sps.PicWidth*sps.PicHeight)
	if sps.MultiLayerExt {
		// A-2: maxDpbSize is 16 for pictures of at most MaxLumaPs / 4,
		// fewer of larger ones.
		n := sps.MaxDecPicBuffering[sps.MaxSubLayers-1]
		ps = max(ps, (n*sps.PicWidth*sps.PicHeight+6)/7)
	}
	ps = min(ps, maxSamples)
	if sps.ChromaFormatIDC != 0 {
		ps += 2 * ps / (sps.SubWidthC * sps.SubHeightC)
	}
	if sps.SCC != nil && sps.SCC.CurrPicRef {
		// sps_curr_pic_ref_enabled_flag makes maxDpbPicBuf 7 (A.4.2).
		return 8 * ps
	}
	return 7 * ps
}
