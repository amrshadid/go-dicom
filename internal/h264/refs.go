package h264

import (
	"fmt"
	"slices"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// frameData is what this package keeps with a frame of the decoded
// picture buffer, as its refpic.Picture's Data: the marking of each field,
// the order counts, and the motion of its macroblocks for the direct
// prediction of later B pictures (8.4.1.2.1).
type frameData struct {
	serial int64 // counts the frames of the stream in decoding order, from 1
	// mark is the marking of the top and the bottom field (8.2.5): a
	// frame is used for reference as a frame only when both are.
	mark [2]refpic.Marking
	// poc are TopFieldOrderCnt and BottomFieldOrderCnt.
	poc [2]int64
	// exact is set when every sample of the frame's decoded pictures is
	// the standard's; motion when its macroblocks' motion was read, as a
	// colocated picture needs it.
	exact, motion bool
	// fields are the fields decoded so far as field pictures, bit 0 the
	// top; 3 when the frame was coded as a frame. exactFields are those
	// decoded exactly.
	fields, exactFields uint8
	sps                 *video.AVCSPS
	// fieldCoded is set for a frame decoded as two field pictures, mbaff
	// for an MBAFF frame: a direct prediction from it maps macroblocks
	// otherwise than between frames (8.4.1.2.1).
	fieldCoded, mbaff bool
	// nonExisting is a frame inferred for a gap in frame_num (8.2.5.2).
	nonExisting bool
	// index is the frame's place in output order, -1 when it is not output.
	index int
	// mbs and slices are the frame's macroblocks and slices as decoded;
	// planeMbs and planeSlices those of color planes 1 and 2 when the
	// SPS codes the planes separately, each with macroblocks of its own.
	mbs         []mbInfo
	slices      []sliceParams
	planeMbs    [2][]mbInfo
	planeSlices [2][]sliceParams
}

// planeOf is the macroblocks and the slices of color plane cp of the
// frame, 0 when the planes are not coded separately.
func (fd *frameData) planeOf(cp int) (*[]mbInfo, *[]sliceParams) {
	if cp == 0 {
		return &fd.mbs, &fd.slices
	}
	return &fd.planeMbs[cp-1], &fd.planeSlices[cp-1]
}

// fdata is the frameData of a picture of the buffer.
func fdata(p *refpic.Picture[uint16]) *frameData {
	fd, _ := p.Data.(*frameData)
	return fd
}

// refEntry is an entry of a reference picture list: a frame, or one field
// of it.
type refEntry struct {
	pic    *refpic.Picture[uint16] // nil for "no reference picture"
	serial int64
	parity uint8 // 0 for the frame, 1 for its top field, 2 for its bottom field
	long   bool
	poc    int64 // PicOrderCnt of the frame or field
	exact  bool
	// view is set for an inter-view reference: a picture of another view
	// of the same access unit (H.8.2.1).
	view bool
}

// entry is the list entry of the frame pic.
func frameEntry(pic *refpic.Picture[uint16]) refEntry {
	fd := fdata(pic)
	return refEntry{pic: pic, serial: fd.serial, long: fd.mark[0] == refpic.LongTerm,
		poc: min(fd.poc[0], fd.poc[1]), exact: fd.exact && !fd.nonExisting}
}

// levelMaxDpbMbs is MaxDpbMbs of each level_idc (H.264 Table A-1); level
// 1b is level_idc 9, or 11 with constraint_set3_flag in the profiles
// that code it so, and has level 1's.
var levelMaxDpbMbs = map[int]int{9: 396, 10: 396, 11: 900, 12: 2376, 13: 2376, 20: 2376,
	21: 4752, 22: 8100, 30: 8100, 31: 18000, 32: 20480, 40: 32768, 41: 32768, 42: 34816,
	50: 110400, 51: 184320, 52: 184320, 60: 696320, 61: 696320, 62: 696320}

// dpbFrames is the size of the decoded picture buffer of sps, in frames
// (A.3.1 item h, A.3.2 item f): MaxDpbFrames of its level, or the larger
// max_dec_frame_buffering or max_num_ref_frames when it codes one, at most
// 16. A level this package does not know has 16.
func dpbFrames(sps *video.AVCSPS) int {
	n := 16
	if mbs, ok := levelMaxDpbMbs[sps.LevelIDC]; ok {
		if sps.LevelIDC == 11 && sps.ConstraintFlags&0x10 != 0 && (sps.ProfileIDC == 66 ||
			sps.ProfileIDC == 77 || sps.ProfileIDC == 88) {
			mbs = levelMaxDpbMbs[9]
		}
		n = min(mbs/(sps.PicWidthInMbs*sps.FrameHeightInMbs), 16)
	}
	return min(max(n, sps.MaxDecFrameBuffering, sps.MaxNumRefFrames, 1), 16)
}

// maxDpbSamples bounds the samples of the decoded picture buffer: the
// largest level's MaxDpbMbs, 696320 macroblocks of 384 samples, or the
// frames of the bound a caller set.
func maxDpbSamples(maxSamples int) int {
	return min(696320*384, 17*maxSamples*3/2)
}

// refState is the state of the reference marking process (8.2.5) the
// decoder carries from picture to picture.
type refState struct {
	// prevRefFrameNum is PrevRefFrameNum (7.4.3), -1 before the first
	// picture.
	prevRefFrameNum int
	// maxLongTermIdx is MaxLongTermFrameIdx, -1 for "no long-term frame
	// indices".
	maxLongTermIdx int
}

// frameNumWrap is FrameNumWrap of a short-term frame with frame_num fn
// when the current picture's is cur (8-27).
func frameNumWrap(fn, cur, maxFrameNum int) int {
	if fn > cur {
		return fn - maxFrameNum
	}
	return fn
}

// refFrames lists the frames of the buffer whose fields are both marked
// m, the frames reference lists of a frame picture take (8.2.4.2.1).
func (d *decoder) refFrames(m refpic.Marking) []*refpic.Picture[uint16] {
	var out []*refpic.Picture[uint16]
	for _, p := range d.dpb.Pics {
		if fd := fdata(p); fd.mark[0] == m && fd.mark[1] == m {
			out = append(out, p)
		}
	}
	return out
}

// anyFields lists the frames of the buffer with a field marked m, the
// frames the reference lists of a field picture take (8.2.4.2.2,
// 8.2.4.2.4): a frame or complementary field pair counts when one or both
// of its fields are references, the first field of the current frame
// among them.
func (d *decoder) anyFields(m refpic.Marking) []*refpic.Picture[uint16] {
	var out []*refpic.Picture[uint16]
	for _, p := range d.dpb.Pics {
		if fd := fdata(p); fd.mark[0] == m || fd.mark[1] == m {
			out = append(out, p)
		}
	}
	return out
}

// fieldEntry is the list entry of field q (0 top, 1 bottom) of frame pic.
func fieldEntry(pic *refpic.Picture[uint16], q int) refEntry {
	fd := fdata(pic)
	return refEntry{pic: pic, serial: fd.serial, parity: uint8(q + 1), long: fd.mark[q] == refpic.LongTerm,
		poc: fd.poc[q], exact: fd.exactFields>>q&1 == 1 && !fd.nonExisting}
}

// curParity is the parity of the current field picture h, 0 for the top.
func curParity(h *video.AVCSlice) int { return boolInt(h.Bottom) }

// currPicNum is CurrPicNum and MaxPicNum of slice h (7.4.3): frame_num
// for a frame, 2*frame_num+1 for a field, which counts fields.
func currPicNum(h *video.AVCSlice) (cur, maxPicNum int) {
	maxFrameNum := 1 << h.SPS.Log2MaxFrameNum
	if h.FieldPic {
		return 2*h.FrameNum + 1, 2 * maxFrameNum
	}
	return h.FrameNum, maxFrameNum
}

// shortPic finds the short-term reference picture whose PicNum is num
// (8.2.4.1): a frame, by FrameNumWrap, when h is a frame picture; a field,
// 2*FrameNumWrap+1 for the current parity and 2*FrameNumWrap for the
// other, when it is a field. It returns the frame and the fields it means,
// a mask with bit 0 for the top.
func (d *decoder) shortPic(h *video.AVCSlice, num int) (*refpic.Picture[uint16], uint8) {
	maxFrameNum := 1 << h.SPS.Log2MaxFrameNum
	if !h.FieldPic {
		for _, p := range d.refFrames(refpic.ShortTerm) {
			if frameNumWrap(p.FrameNum, h.FrameNum, maxFrameNum) == num {
				return p, 3
			}
		}
		return nil, 0
	}
	cp := curParity(h)
	for _, p := range d.anyFields(refpic.ShortTerm) {
		fd := fdata(p)
		w := frameNumWrap(p.FrameNum, h.FrameNum, maxFrameNum)
		for q := 0; q < 2; q++ {
			if fd.mark[q] == refpic.ShortTerm && 2*w+boolInt(q == cp) == num {
				return p, 1 << q
			}
		}
	}
	return nil, 0
}

// longPic is shortPic for the long-term picture whose LongTermPicNum is
// num: LongTermFrameIdx for a frame, 2*LongTermFrameIdx+1 for a field of
// the current parity and 2*LongTermFrameIdx for the other.
func (d *decoder) longPic(h *video.AVCSlice, num int) (*refpic.Picture[uint16], uint8) {
	if !h.FieldPic {
		for _, p := range d.refFrames(refpic.LongTerm) {
			if p.LongTermIdx == num {
				return p, 3
			}
		}
		return nil, 0
	}
	cp := curParity(h)
	for _, p := range d.anyFields(refpic.LongTerm) {
		fd := fdata(p)
		for q := 0; q < 2; q++ {
			if fd.mark[q] == refpic.LongTerm && 2*p.LongTermIdx+boolInt(q == cp) == num {
				return p, 1 << q
			}
		}
	}
	return nil, 0
}

// entryOf is the list entry of the fields mask of frame p: the frame for
// 3, else the one field.
func entryOf(p *refpic.Picture[uint16], mask uint8) refEntry {
	switch mask {
	case 1:
		return fieldEntry(p, 0)
	case 2:
		return fieldEntry(p, 1)
	}
	return frameEntry(p)
}

// initLists builds the initial reference picture lists of a slice
// (8.2.4.2), each as long as the stream has pictures for it.
func (d *decoder) initLists(h *video.AVCSlice, curPOC int64) (l0, l1 []refEntry) {
	if h.FieldPic {
		return d.initFieldLists(h, curPOC)
	}
	maxFrameNum := 1 << h.SPS.Log2MaxFrameNum
	short := d.refFrames(refpic.ShortTerm)
	long := d.refFrames(refpic.LongTerm)
	slices.SortStableFunc(long, func(a, b *refpic.Picture[uint16]) int { return a.LongTermIdx - b.LongTermIdx })
	if h.SliceType != sliceB {
		// P and SP: descending PicNum, which is FrameNumWrap (8.2.4.2.1).
		slices.SortStableFunc(short, func(a, b *refpic.Picture[uint16]) int {
			return frameNumWrap(b.FrameNum, h.FrameNum, maxFrameNum) - frameNumWrap(a.FrameNum, h.FrameNum, maxFrameNum)
		})
		for _, set := range [][]*refpic.Picture[uint16]{short, long} {
			for _, p := range set {
				l0 = append(l0, frameEntry(p))
			}
		}
		return l0, nil
	}
	// B: by order count, those before the current picture first in list
	// 0 and those after first in list 1 (8.2.4.2.3).
	before, after := byOrder(short, curPOC, func(p *refpic.Picture[uint16]) int64 { return frameEntry(p).poc })
	for _, set := range [][]*refpic.Picture[uint16]{before, after, long} {
		for _, p := range set {
			l0 = append(l0, frameEntry(p))
		}
	}
	for _, set := range [][]*refpic.Picture[uint16]{after, before, long} {
		for _, p := range set {
			l1 = append(l1, frameEntry(p))
		}
	}
	return l0, swapSame(l0, l1)
}

// byOrder splits the frames ps at order count cur: those at or before it
// in descending order, and those after it in ascending order.
func byOrder(ps []*refpic.Picture[uint16], cur int64, poc func(*refpic.Picture[uint16]) int64) (before, after []*refpic.Picture[uint16]) {
	for _, p := range ps {
		if poc(p) <= cur {
			before = append(before, p)
		} else {
			after = append(after, p)
		}
	}
	slices.SortStableFunc(before, func(a, b *refpic.Picture[uint16]) int { return cmpInt64(poc(b), poc(a)) })
	slices.SortStableFunc(after, func(a, b *refpic.Picture[uint16]) int { return cmpInt64(poc(a), poc(b)) })
	return before, after
}

// swapSame swaps the first two entries of list 1 when it has more than
// one and equals list 0 (8.2.4.2.3, 8.2.4.2.4).
func swapSame(l0, l1 []refEntry) []refEntry {
	if len(l1) > 1 && slices.EqualFunc(l0, l1, func(a, b refEntry) bool {
		return a.serial == b.serial && a.parity == b.parity
	}) {
		l1[0], l1[1] = l1[1], l1[0]
	}
	return l1
}

// initFieldLists is initLists for a field picture: the frames ordered as
// for a frame, by FrameNumWrap for P (8.2.4.2.2) and by the order counts
// of their reference fields for B (8.2.4.2.4), then their fields taken in
// turn from each parity (8.2.4.2.5).
func (d *decoder) initFieldLists(h *video.AVCSlice, curPOC int64) (l0, l1 []refEntry) {
	maxFrameNum := 1 << h.SPS.Log2MaxFrameNum
	cp := curParity(h)
	short := d.anyFields(refpic.ShortTerm)
	long := d.anyFields(refpic.LongTerm)
	slices.SortStableFunc(long, func(a, b *refpic.Picture[uint16]) int { return a.LongTermIdx - b.LongTermIdx })
	longFields := alternate(long, cp, refpic.LongTerm)
	if h.SliceType != sliceB {
		slices.SortStableFunc(short, func(a, b *refpic.Picture[uint16]) int {
			return frameNumWrap(b.FrameNum, h.FrameNum, maxFrameNum) - frameNumWrap(a.FrameNum, h.FrameNum, maxFrameNum)
		})
		return append(alternate(short, cp, refpic.ShortTerm), longFields...), nil
	}
	// The order count of a frame is that of its short-term fields, the
	// smaller when both are.
	poc := func(p *refpic.Picture[uint16]) int64 {
		fd := fdata(p)
		switch {
		case fd.mark[0] != refpic.ShortTerm:
			return fd.poc[1]
		case fd.mark[1] != refpic.ShortTerm:
			return fd.poc[0]
		}
		return min(fd.poc[0], fd.poc[1])
	}
	before, after := byOrder(short, curPOC, poc)
	l0 = append(alternate(append(before, after...), cp, refpic.ShortTerm), longFields...)
	l1 = append(alternate(append(after, before...), cp, refpic.ShortTerm), longFields...)
	return l0, swapSame(l0, l1)
}

// alternate makes a list of fields from the ordered frames ps (8.2.4.2.5):
// fields marked m taken alternately from each parity, the current one,
// cp, first, and the rest of one parity once the other runs out.
func alternate(ps []*refpic.Picture[uint16], cp int, m refpic.Marking) []refEntry {
	var out []refEntry
	idx := [2]int{}
	next := func(q int) bool { // q is 0 for the current parity
		par := cp ^ q
		for ; idx[q] < len(ps); idx[q]++ {
			if fdata(ps[idx[q]]).mark[par] == m {
				out = append(out, fieldEntry(ps[idx[q]], par))
				idx[q]++
				return true
			}
		}
		return false
	}
	for q := 0; ; q ^= 1 {
		if !next(q) {
			for next(q ^ 1) {
			}
			return out
		}
	}
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// buildLists makes RefPicList0 and RefPicList1 of slice h: the initial
// lists cut or padded to num_ref_idx_lX_active and then modified (8.2.4).
func (d *decoder) buildLists(h *video.AVCSlice, curPOC int64) ([2][]refEntry, error) {
	var lists [2][]refEntry
	init0, init1 := d.initLists(h, curPOC)
	if d.view.nonBase() {
		init0 = d.interView(h, 0, init0)
		if h.SliceType == sliceB {
			init1 = d.interView(h, 1, init1)
		}
	}
	for x, init := range [2][]refEntry{init0, init1} {
		n := h.NumRefIdxActive[x]
		if n == 0 {
			continue
		}
		l := make([]refEntry, n+1)
		copy(l, init[:min(len(init), n)])
		if err := d.modifyList(h, x, l, h.RefListMods[x]); err != nil {
			return lists, err
		}
		lists[x] = l[:n]
	}
	return lists, nil
}

// modifyList applies ref_pic_list_modification() to list x, l, one entry
// longer than num_ref_idx_lX_active (8.2.4.3, and H.8.2.2.3 for the
// inter-view references of a view other than the base).
func (d *decoder) modifyList(h *video.AVCSlice, x int, l []refEntry, mods []video.AVCRefListMod) error {
	cur, maxPicNum := currPicNum(h)
	pred := cur
	viewPred := -1 // picViewIdxLXPred
	n := len(l) - 1
	for refIdx, m := range mods {
		if refIdx >= n {
			return fmt.Errorf("h264: a reference list modification of %d operations for %d entries", len(mods), n)
		}
		var e refEntry
		var p *refpic.Picture[uint16]
		var mask uint8
		switch m.Idc {
		case 0, 1:
			diff := m.Value + 1
			if diff > maxPicNum {
				return fmt.Errorf("h264: abs_diff_pic_num_minus1 %d", m.Value)
			}
			noWrap := pred - diff
			if m.Idc == 0 && noWrap < 0 {
				noWrap += maxPicNum
			}
			if m.Idc == 1 {
				noWrap = pred + diff
				if noWrap >= maxPicNum {
					noWrap -= maxPicNum
				}
			}
			pred = noWrap
			num := noWrap
			if num > cur {
				num -= maxPicNum
			}
			p, mask = d.shortPic(h, num)
		case 2:
			p, mask = d.longPic(h, m.Value)
		case 4, 5:
			if !d.view.nonBase() {
				return fmt.Errorf("h264: modification_of_pic_nums_idc %d outside a view of a multiview stream", m.Idc)
			}
			num := len(d.view.refViews(x))
			if num == 0 || m.Value+1 > num {
				return fmt.Errorf("h264: abs_diff_view_idx_minus1 %d of %d views", m.Value, num)
			}
			idx := viewPred - (m.Value + 1)
			if m.Idc == 4 && idx < 0 {
				idx += num
			}
			if m.Idc == 5 {
				if idx = viewPred + m.Value + 1; idx >= num {
					idx -= num
				}
			}
			viewPred = idx
			e, _ = d.interViewPic(h, x, idx)
		default:
			return fmt.Errorf("h264: modification_of_pic_nums_idc %d", m.Idc)
		}
		if p != nil {
			e = entryOf(p, mask)
		}
		copy(l[refIdx+1:], l[refIdx:n])
		l[refIdx] = e
		k := refIdx + 1
		for c := refIdx + 1; c <= n; c++ {
			q := l[c]
			if q.pic == nil || q.long != e.long || q.pic != e.pic || q.parity != e.parity {
				l[k] = q
				k++
			}
		}
	}
	return nil
}

// setMark marks the fields mask (bit 0 the top) of frame p m, and keeps
// the frame's Marking the strongest of its fields', so that refpic keeps a
// frame while either field is a reference.
func setMark(p *refpic.Picture[uint16], mask uint8, m refpic.Marking) {
	fd := fdata(p)
	for q := 0; q < 2; q++ {
		if mask>>q&1 == 1 {
			fd.mark[q] = m
		}
	}
	switch {
	case fd.mark[0] == refpic.LongTerm || fd.mark[1] == refpic.LongTerm:
		p.Marking = refpic.LongTerm
	case fd.mark[0] == refpic.ShortTerm || fd.mark[1] == refpic.ShortTerm:
		p.Marking = refpic.ShortTerm
	default:
		p.Marking = refpic.Unused
	}
}

// markFrame does the reference marking of a decoded picture, a frame or a
// field of pic (8.2.5): for an IDR picture every other picture becomes
// unused; otherwise the memory management control operations or the
// sliding window apply, and the picture is then short-term unless one
// made it long-term.
func (d *decoder) markFrame(h *video.AVCSlice, pic *refpic.Picture[uint16]) error {
	fd := fdata(pic)
	sps := h.SPS
	if h.NALRefIDC == 0 {
		return nil
	}
	bits := uint8(3)
	if h.FieldPic {
		bits = 1 << curParity(h)
	}
	other := 3 &^ bits // the other field of a field picture
	// second is set for the second field of a frame whose first field is
	// a reference.
	second := h.FieldPic && fd.mark[curParity(h)^1] != refpic.Unused
	if h.NALType == video.AVCNALIDR {
		for _, p := range d.dpb.Pics {
			if p != pic {
				setMark(p, 3, refpic.Unused)
			}
		}
		if h.LongTermReference {
			setMark(pic, bits, refpic.LongTerm)
			pic.LongTermIdx = 0
			d.refs.maxLongTermIdx = 0
		} else {
			setMark(pic, bits, refpic.ShortTerm)
			d.refs.maxLongTermIdx = -1
		}
		d.refs.prevRefFrameNum = h.FrameNum
		return nil
	}
	cur, _ := currPicNum(h)
	long := false
	if h.AdaptiveRefPicMarking {
		for _, m := range h.MMCOs {
			switch m.Op {
			case 1:
				if p, mask := d.shortPic(h, cur-m.DiffPicNums); p != nil {
					setMark(p, mask, refpic.Unused)
				}
			case 2:
				if p, mask := d.longPic(h, m.LongTermPicNum); p != nil {
					setMark(p, mask, refpic.Unused)
				}
			case 3:
				p, mask := d.shortPic(h, cur-m.DiffPicNums)
				d.freeLongTermIdx(m.LongTermFrameIdx, p)
				if p != nil {
					setMark(p, mask, refpic.LongTerm)
					p.LongTermIdx = m.LongTermFrameIdx
				}
			case 4:
				d.refs.maxLongTermIdx = m.MaxLongTermFrameIdx
				for _, p := range d.dpb.Pics {
					if p.Marking == refpic.LongTerm && p.LongTermIdx > m.MaxLongTermFrameIdx {
						setMark(p, 3, refpic.Unused)
					}
				}
			case 5:
				for _, p := range d.dpb.Pics {
					setMark(p, 3, refpic.Unused)
				}
				d.refs.maxLongTermIdx = -1
			case 6:
				d.freeLongTermIdx(m.LongTermFrameIdx, pic)
				setMark(pic, bits, refpic.LongTerm)
				pic.LongTermIdx = m.LongTermFrameIdx
				long = true
			}
		}
	} else if !second || fd.mark[curParity(h)^1] != refpic.ShortTerm {
		// The second field of a pair whose first is short-term takes no
		// sliding window (8.2.5.3).
		d.slidingWindow(sps, h.FrameNum, pic)
	}
	if !long {
		if h.FieldPic && fd.mark[curParity(h)^1] == refpic.LongTerm && other != 0 && second {
			// The second field of a long-term first field joins it.
			setMark(pic, bits, refpic.LongTerm)
		} else {
			setMark(pic, bits, refpic.ShortTerm)
		}
	}
	if d.mmco5(h) {
		// The picture counts as frame_num 0 from here on (7.4.3), and its
		// order counts are those the scan gave, already reset.
		pic.FrameNum = 0
		d.refs.prevRefFrameNum = 0
	} else {
		d.refs.prevRefFrameNum = h.FrameNum
	}
	n := 0
	for _, p := range d.dpb.Pics {
		if p != pic && p.Ref() {
			n++
		}
	}
	if n+1 > max(sps.MaxNumRefFrames, 1) {
		return fmt.Errorf("h264: frame %d leaves %d reference frames, above max_num_ref_frames %d",
			fd.index, n+1, sps.MaxNumRefFrames)
	}
	return nil
}

// mmco5 reports whether slice h has memory_management_control_operation 5.
func (d *decoder) mmco5(h *video.AVCSlice) bool {
	for _, m := range h.MMCOs {
		if m.Op == 5 {
			return true
		}
	}
	return false
}

// freeLongTermIdx marks unused the long-term frame or fields that have
// LongTermFrameIdx idx, unless they are of frame keep: the other field of
// the pair the index goes to keeps it (8.2.5.4.3, 8.2.5.4.6).
func (d *decoder) freeLongTermIdx(idx int, keep *refpic.Picture[uint16]) {
	for _, p := range d.dpb.Pics {
		if p != keep && p.Marking == refpic.LongTerm && p.LongTermIdx == idx {
			setMark(p, 3, refpic.Unused)
		}
	}
}

// slidingWindow is the sliding window marking (8.2.5.3): when the buffer
// holds max_num_ref_frames frames with a reference field, cur aside, the
// short-term one with the smallest FrameNumWrap becomes unused.
func (d *decoder) slidingWindow(sps *video.AVCSPS, frameNum int, cur *refpic.Picture[uint16]) {
	maxFrameNum := 1 << sps.Log2MaxFrameNum
	var short, n int
	var oldest *refpic.Picture[uint16]
	for _, p := range d.dpb.Pics {
		fd := fdata(p)
		if !p.Ref() || p == cur {
			continue
		}
		n++
		if fd.mark[0] == refpic.ShortTerm || fd.mark[1] == refpic.ShortTerm {
			short++
			if oldest == nil || frameNumWrap(p.FrameNum, frameNum, maxFrameNum) <
				frameNumWrap(oldest.FrameNum, frameNum, maxFrameNum) {
				oldest = p
			}
		}
	}
	if n >= max(sps.MaxNumRefFrames, 1) && short > 0 {
		setMark(oldest, 3, refpic.Unused)
	}
}

// fillGap infers the frames a gap in frame_num leaves out (8.2.5.2): each
// is a short-term reference frame that is not output and is not decoded,
// marked by the sliding window.
func (d *decoder) fillGap(h *video.AVCSlice) error {
	sps := h.SPS
	maxFrameNum := 1 << sps.Log2MaxFrameNum
	prev := d.refs.prevRefFrameNum
	if prev < 0 || h.FrameNum == prev || h.FrameNum == (prev+1)%maxFrameNum {
		return nil
	}
	for fn := (prev + 1) % maxFrameNum; fn != h.FrameNum; fn = (fn + 1) % maxFrameNum {
		d.dpb.RemoveUnused()
		d.slidingWindow(sps, fn, nil)
		d.dpb.RemoveUnused()
		p, err := d.dpb.New()
		if err != nil {
			return err
		}
		d.nextSerial()
		fd := d.initData(p, sps)
		fd.nonExisting, fd.index = true, -1
		fd.fields = 3
		p.FrameNum = fn
		setMark(p, 3, refpic.ShortTerm)
		if err := d.dpb.Store(p); err != nil {
			return err
		}
	}
	d.refs.prevRefFrameNum = (h.FrameNum + maxFrameNum - 1) % maxFrameNum
	return nil
}

// initData resets the frameData of picture p, a new frame of sps.
func (d *decoder) initData(p *refpic.Picture[uint16], sps *video.AVCSPS) *frameData {
	fd := fdata(p)
	if fd == nil {
		fd = &frameData{}
		p.Data = fd
	}
	n := sps.PicWidthInMbs * sps.FrameHeightInMbs
	planes := 1
	if sps.SeparateColorPlane {
		planes = 3
	}
	old := *fd
	*fd = frameData{serial: d.serial, index: -1, sps: sps}
	for cp := range planes {
		mbs, slices := old.planeOf(cp)
		m := *mbs
		if cap(m) < n {
			m = make([]mbInfo, n)
		}
		nm, ns := fd.planeOf(cp)
		*nm, *ns = m[:n], (*slices)[:0]
	}
	return fd
}
