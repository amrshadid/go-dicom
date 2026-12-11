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
	// mbs and slices are the frame's macroblocks and slices as decoded.
	mbs    []mbInfo
	slices []sliceParams
}

// fdata is the frameData of a picture of the buffer.
func fdata(p *refpic.Picture[uint8]) *frameData {
	fd, _ := p.Data.(*frameData)
	return fd
}

// refEntry is an entry of a reference picture list: a frame, or one field
// of it.
type refEntry struct {
	pic    *refpic.Picture[uint8] // nil for "no reference picture"
	serial int64
	parity uint8 // 0 for the frame, 1 for its top field, 2 for its bottom field
	long   bool
	poc    int64 // PicOrderCnt of the frame or field
	exact  bool
}

// entry is the list entry of the frame pic.
func frameEntry(pic *refpic.Picture[uint8]) refEntry {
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
func (d *decoder) refFrames(m refpic.Marking) []*refpic.Picture[uint8] {
	var out []*refpic.Picture[uint8]
	for _, p := range d.dpb.Pics {
		if fd := fdata(p); fd.mark[0] == m && fd.mark[1] == m {
			out = append(out, p)
		}
	}
	return out
}

// initLists builds the initial reference picture lists of a slice of a
// frame picture (8.2.4.2.1, 8.2.4.2.3), each as long as the stream has
// pictures for it.
func (d *decoder) initLists(h *video.AVCSlice, curPOC int64) (l0, l1 []refEntry) {
	maxFrameNum := 1 << h.SPS.Log2MaxFrameNum
	short := d.refFrames(refpic.ShortTerm)
	long := d.refFrames(refpic.LongTerm)
	slices.SortStableFunc(long, func(a, b *refpic.Picture[uint8]) int { return a.LongTermIdx - b.LongTermIdx })
	if h.SliceType != 1 {
		// P and SP: descending PicNum, which is FrameNumWrap.
		slices.SortStableFunc(short, func(a, b *refpic.Picture[uint8]) int {
			return frameNumWrap(b.FrameNum, h.FrameNum, maxFrameNum) - frameNumWrap(a.FrameNum, h.FrameNum, maxFrameNum)
		})
		for _, p := range short {
			l0 = append(l0, frameEntry(p))
		}
		for _, p := range long {
			l0 = append(l0, frameEntry(p))
		}
		return l0, nil
	}
	// B: by order count, those before the current picture first in list
	// 0 and those after first in list 1.
	var before, after []*refpic.Picture[uint8]
	for _, p := range short {
		if frameEntry(p).poc <= curPOC {
			before = append(before, p)
		} else {
			after = append(after, p)
		}
	}
	slices.SortStableFunc(before, func(a, b *refpic.Picture[uint8]) int {
		return cmpInt64(frameEntry(b).poc, frameEntry(a).poc)
	})
	slices.SortStableFunc(after, func(a, b *refpic.Picture[uint8]) int {
		return cmpInt64(frameEntry(a).poc, frameEntry(b).poc)
	})
	for _, set := range [][]*refpic.Picture[uint8]{before, after, long} {
		for _, p := range set {
			l0 = append(l0, frameEntry(p))
		}
	}
	for _, set := range [][]*refpic.Picture[uint8]{after, before, long} {
		for _, p := range set {
			l1 = append(l1, frameEntry(p))
		}
	}
	if len(l1) > 1 && slices.EqualFunc(l0, l1, func(a, b refEntry) bool { return a.serial == b.serial }) {
		l1[0], l1[1] = l1[1], l1[0]
	}
	return l0, l1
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

// buildLists makes RefPicList0 and RefPicList1 of slice h of a frame
// picture: the initial lists cut or padded to num_ref_idx_lX_active and
// then modified (8.2.4).
func (d *decoder) buildLists(h *video.AVCSlice, curPOC int64) ([2][]refEntry, error) {
	var lists [2][]refEntry
	init0, init1 := d.initLists(h, curPOC)
	for x, init := range [2][]refEntry{init0, init1} {
		n := h.NumRefIdxActive[x]
		if n == 0 {
			continue
		}
		l := make([]refEntry, n+1)
		copy(l, init[:min(len(init), n)])
		if err := d.modifyList(h, l, h.RefListMods[x]); err != nil {
			return lists, err
		}
		lists[x] = l[:n]
	}
	return lists, nil
}

// modifyList applies ref_pic_list_modification() to list l, one entry
// longer than num_ref_idx_lX_active (8.2.4.3), for a frame picture.
func (d *decoder) modifyList(h *video.AVCSlice, l []refEntry, mods []video.AVCRefListMod) error {
	maxPicNum := 1 << h.SPS.Log2MaxFrameNum
	cur := h.FrameNum
	pred := cur
	n := len(l) - 1
	for refIdx, m := range mods {
		if refIdx >= n {
			return fmt.Errorf("h264: a reference list modification of %d operations for %d entries", len(mods), n)
		}
		var e refEntry
		var long bool
		var num int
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
			num = noWrap
			if num > cur {
				num -= maxPicNum
			}
			for _, p := range d.refFrames(refpic.ShortTerm) {
				if frameNumWrap(p.FrameNum, cur, maxPicNum) == num {
					e = frameEntry(p)
				}
			}
		case 2:
			long, num = true, m.Value
			for _, p := range d.refFrames(refpic.LongTerm) {
				if p.LongTermIdx == num {
					e = frameEntry(p)
				}
			}
		default:
			return fmt.Errorf("%w: modification_of_pic_nums_idc %d outside a multiview stream", ErrUnsupported, m.Idc)
		}
		copy(l[refIdx+1:], l[refIdx:n])
		l[refIdx] = e
		k := refIdx + 1
		for c := refIdx + 1; c <= n; c++ {
			q := l[c]
			same := q.pic != nil && q.long == long && q.pic == e.pic
			if !same {
				l[k] = q
				k++
			}
		}
	}
	return nil
}

// markFrame does the reference marking of a decoded frame picture (8.2.5):
// for an IDR picture every other picture becomes unused; otherwise the
// memory management control operations or the sliding window apply, and
// the frame is then short-term unless one made it long-term.
func (d *decoder) markFrame(h *video.AVCSlice, pic *refpic.Picture[uint8]) error {
	fd := fdata(pic)
	sps := h.SPS
	maxFrameNum := 1 << sps.Log2MaxFrameNum
	if h.NALRefIDC == 0 {
		return nil
	}
	setMark := func(p *refpic.Picture[uint8], m refpic.Marking) {
		q := fdata(p)
		q.mark = [2]refpic.Marking{m, m}
		p.Marking = m
	}
	if h.NALType == video.AVCNALIDR {
		for _, p := range d.dpb.Pics {
			setMark(p, refpic.Unused)
		}
		if h.LongTermReference {
			setMark(pic, refpic.LongTerm)
			pic.LongTermIdx = 0
			d.refs.maxLongTermIdx = 0
		} else {
			setMark(pic, refpic.ShortTerm)
			d.refs.maxLongTermIdx = -1
		}
		d.refs.prevRefFrameNum = h.FrameNum
		return nil
	}
	long := false
	if h.AdaptiveRefPicMarking {
		for _, m := range h.MMCOs {
			switch m.Op {
			case 1:
				num := h.FrameNum - m.DiffPicNums
				for _, p := range d.refFrames(refpic.ShortTerm) {
					if frameNumWrap(p.FrameNum, h.FrameNum, maxFrameNum) == num {
						setMark(p, refpic.Unused)
					}
				}
			case 2:
				for _, p := range d.refFrames(refpic.LongTerm) {
					if p.LongTermIdx == m.LongTermPicNum {
						setMark(p, refpic.Unused)
					}
				}
			case 3:
				num := h.FrameNum - m.DiffPicNums
				var target *refpic.Picture[uint8]
				for _, p := range d.refFrames(refpic.ShortTerm) {
					if frameNumWrap(p.FrameNum, h.FrameNum, maxFrameNum) == num {
						target = p
					}
				}
				d.freeLongTermIdx(m.LongTermFrameIdx, target)
				if target != nil {
					setMark(target, refpic.LongTerm)
					target.LongTermIdx = m.LongTermFrameIdx
				}
			case 4:
				d.refs.maxLongTermIdx = m.MaxLongTermFrameIdx
				for _, p := range d.dpb.Pics {
					if fdata(p).mark[0] == refpic.LongTerm && p.LongTermIdx > m.MaxLongTermFrameIdx {
						setMark(p, refpic.Unused)
					}
				}
			case 5:
				for _, p := range d.dpb.Pics {
					setMark(p, refpic.Unused)
				}
				d.refs.maxLongTermIdx = -1
			case 6:
				d.freeLongTermIdx(m.LongTermFrameIdx, nil)
				setMark(pic, refpic.LongTerm)
				pic.LongTermIdx = m.LongTermFrameIdx
				long = true
			}
		}
	} else {
		d.slidingWindow(sps, h.FrameNum)
	}
	if !long {
		setMark(pic, refpic.ShortTerm)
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

// freeLongTermIdx marks unused the long-term frame that has LongTermFrameIdx
// idx, unless it is keep.
func (d *decoder) freeLongTermIdx(idx int, keep *refpic.Picture[uint8]) {
	for _, p := range d.dpb.Pics {
		if fd := fdata(p); p != keep && p.Marking == refpic.LongTerm && p.LongTermIdx == idx {
			fd.mark = [2]refpic.Marking{}
			p.Marking = refpic.Unused
		}
	}
}

// slidingWindow is the sliding window marking (8.2.5.3): when the buffer
// holds max_num_ref_frames reference frames, the short-term one with the
// smallest FrameNumWrap becomes unused.
func (d *decoder) slidingWindow(sps *video.AVCSPS, frameNum int) {
	maxFrameNum := 1 << sps.Log2MaxFrameNum
	var short, n int
	var oldest *refpic.Picture[uint8]
	for _, p := range d.dpb.Pics {
		fd := fdata(p)
		if !p.Ref() {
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
		fdata(oldest).mark = [2]refpic.Marking{}
		oldest.Marking = refpic.Unused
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
		d.slidingWindow(sps, fn)
		d.dpb.RemoveUnused()
		p, err := d.dpb.New()
		if err != nil {
			return err
		}
		d.serial++
		fd := d.initData(p, sps)
		fd.nonExisting, fd.index = true, -1
		fd.fields = 3
		p.FrameNum = fn
		fd.mark = [2]refpic.Marking{refpic.ShortTerm, refpic.ShortTerm}
		p.Marking = refpic.ShortTerm
		if err := d.dpb.Store(p); err != nil {
			return err
		}
	}
	d.refs.prevRefFrameNum = (h.FrameNum + maxFrameNum - 1) % maxFrameNum
	return nil
}

// initData resets the frameData of picture p, a new frame of sps.
func (d *decoder) initData(p *refpic.Picture[uint8], sps *video.AVCSPS) *frameData {
	fd := fdata(p)
	if fd == nil {
		fd = &frameData{}
		p.Data = fd
	}
	n := sps.PicWidthInMbs * sps.FrameHeightInMbs
	mbs := fd.mbs
	if cap(mbs) < n {
		mbs = make([]mbInfo, n)
	}
	*fd = frameData{serial: d.serial, mbs: mbs[:n], slices: fd.slices[:0], index: -1, sps: sps}
	return fd
}
