package video

import (
	"fmt"
	"sort"
)

// Picture is one coded picture of the stream, a frame or a field, in
// decoding order.
type Picture struct {
	// Type is the picture's coding: 'I' when every slice is intra, 'P'
	// when some slice predicts from one reference and none from two, 'B'
	// otherwise. For MPEG-2 it is picture_coding_type ('D' for an MPEG-1
	// D-picture).
	Type byte
	// Switching is set for an H.264 picture with an SP or SI slice, the
	// switching slices of the Extended profile (H.264 7.4.3): an SP slice
	// is predicted from a reference picture like a P slice, an SI slice
	// from its own picture like an I slice, so Type stays 'P' or 'I'.
	Switching bool
	// Key is set for a picture decoding can start at: an IDR picture of
	// H.264, an IRAP picture of H.265, an I-picture of MPEG-2.
	Key bool
	// Field is 0 for a frame, 1 for a top field and 2 for a bottom field.
	Field int
	// Order is the picture's place in output order within its Sequence:
	// PicOrderCnt for H.264 and H.265, the output position for MPEG-2.
	Order int64
	// Sequence counts the points at which output order starts again: an
	// IDR picture or memory_management_control_operation 5 in H.264, an
	// IRAP picture with NoRaslOutputFlag in H.265.
	Sequence int
	// Time is the PES or sample stamp carried with the picture, if any.
	Time Stamp
	// Pos is where the picture's first unit is: its position in the
	// elementary stream, or the index of its MP4 sample.
	Pos int64
	// NoOutput is set for a picture a decoder does not output: a RASL
	// picture of a CRA that begins the stream, or one with pic_output_flag
	// 0 (H.265 8.1.3, C.5.2).
	NoOutput bool
	// Frame is the index, in Stream.Frames, of the frame this picture is
	// all or half of, or -1 when it is not output.
	Frame int
}

// Frame is a frame of the stream as it is output: one frame picture, or the
// two fields of a complementary field pair, or a field left unpaired.
type Frame struct {
	// Pictures are the indexes in Stream.Pictures of its one or two
	// pictures, in decoding order.
	Pictures []int
	// Intra is set when the frame decodes without any other: every picture
	// of it is intra coded, or, in H.264, it is the field pair of an IDR
	// picture. A non-IDR I field paired with a P field is not Intra, since
	// the P field may refer to other frames.
	Intra bool
	// Key is set when its first picture is a Key picture.
	Key bool
	// Interlaced is set for a frame made of fields, or a frame picture of
	// an interlaced sequence that is not progressive_frame (MPEG-2).
	Interlaced bool
}

// picKey orders pictures for output.
type picKey struct {
	seq   int
	order int64
	index int
}

// buildFrames returns the frames of pics in output order and sets
// Picture.Frame. pairs says whether the fields i and i+1, consecutive in
// decoding order and of opposite parity, make one frame.
func buildFrames(pics []Picture, pairs func(i, j int) bool) []Frame {
	type pending struct {
		key   picKey
		frame Frame
	}
	var out []pending
	for i := 0; i < len(pics); i++ {
		p := &pics[i]
		p.Frame = -1
		if p.NoOutput {
			continue
		}
		f := Frame{Pictures: []int{i}, Intra: p.Type == 'I', Key: p.Key, Interlaced: p.Field != 0}
		key := picKey{p.Sequence, p.Order, i}
		if p.Field != 0 && i+1 < len(pics) {
			q := &pics[i+1]
			if q.Field != 0 && q.Field != p.Field && !q.NoOutput && pairs(i, i+1) {
				f.Pictures = append(f.Pictures, i+1)
				f.Intra = f.Intra && q.Type == 'I'
				if q.Sequence == p.Sequence && q.Order < key.order {
					key.order = q.Order
				}
				i++
			}
		}
		out = append(out, pending{key: key, frame: f})
	}
	sort.SliceStable(out, func(a, b int) bool {
		ka, kb := out[a].key, out[b].key
		if ka.seq != kb.seq {
			return ka.seq < kb.seq
		}
		if ka.order != kb.order {
			return ka.order < kb.order
		}
		return ka.index < kb.index
	})
	frames := make([]Frame, len(out))
	for n, o := range out {
		frames[n] = o.frame
		for _, i := range o.frame.Pictures {
			pics[i].Frame = n
		}
	}
	return frames
}

// assembler turns the units of one codec into pictures.
type assembler interface {
	unit(u unit) error
	end()
	result() *Stream
}

// maxWarnings bounds the problems a probe keeps word of; it counts the rest.
const maxWarnings = 16

// warnings collects what a pass found wrong without being stopped by it.
type warnings struct {
	list  []string
	extra int
}

func (w *warnings) add(format string, args ...any) {
	if len(w.list) < maxWarnings {
		w.list = append(w.list, fmt.Sprintf(format, args...))
		return
	}
	w.extra++
}

// done gives the list, with a last line for those left out.
func (w *warnings) done() []string {
	if w.extra > 0 {
		return append(w.list, fmt.Sprintf("and %d more problems", w.extra))
	}
	return w.list
}

// ---------- H.264 ----------

type avcAssembler struct {
	s        *Stream
	w        *warnings
	spss     [avcMaxSPS]*AVCSPS
	ppss     [avcMaxPPS]*AVCPPS
	prev     *avcSliceHeader // first slice of the current picture
	pending  *Stamp          // a stamp carried by a unit before the picture's first slice
	pendPos  int64
	havePend bool
	frameNum []int // per picture, for field pairing
	idr      []bool
	mmco5    []bool

	// Picture order count state (H.264 8.2.1).
	prevMsb, prevLsb      int64
	prevFrameNumOffset    int64
	prevFrameNum          int
	prevRefHadMMCO5       bool
	prevRefBottomField    bool
	prevRefTopPOC         int64
	seq                   int
	sliceBeforeParameters int
	dependentViewUnits    int
}

func newAVCAssembler(s *Stream, w *warnings) *avcAssembler {
	return &avcAssembler{s: s, w: w, seq: -1}
}

func (a *avcAssembler) unit(u unit) error {
	u.data = trimNAL(u.data)
	if len(u.data) < 1 || u.data[0]&0x80 != 0 {
		a.w.add("H.264: a NAL unit at %d with forbidden_zero_bit set", u.pos)
		return nil
	}
	nalType := int(u.data[0] & 0x1F)
	refIDC := int(u.data[0] >> 5 & 3)
	if u.time != nil && !a.havePend {
		a.pending, a.pendPos, a.havePend = u.time, u.pos, true
	} else if !a.havePend {
		a.pendPos = u.pos
	}
	switch nalType {
	case avcSPS:
		sps, err := parseAVCSPS(unescape(u.data[1:]))
		if err != nil {
			a.w.add("%v", err)
			return nil
		}
		if a.s.AVC == nil {
			a.s.AVC = sps
		} else if a.s.AVC.Width != sps.Width || a.s.AVC.Height != sps.Height {
			a.w.add("H.264: the picture size changes from %dx%d to %dx%d", a.s.AVC.Width, a.s.AVC.Height,
				sps.Width, sps.Height)
		}
		a.spss[sps.ID] = sps
		a.s.keepParamSet(avcSPS, sps.ID, u.data)
	case avcPPS:
		pps, err := parseAVCPPS(unescape(u.data[1:]), &a.spss)
		if err != nil {
			a.w.add("%v", err)
			return nil
		}
		a.ppss[pps.ID] = pps
		a.s.keepParamSet(avcPPS, pps.ID, u.data)
	case avcSlice, avcSliceA, avcIDR:
		h, err := parseAVCSliceHeader(unescape(u.data[1:]), nalType, refIDC, &a.spss, &a.ppss)
		if err != nil {
			if a.sliceBeforeParameters == 0 {
				a.w.add("%v", err)
			}
			a.sliceBeforeParameters++
			return nil
		}
		a.slice(h)
	case avcSliceExt, avcSliceExt3D, avcSubsetSPS:
		a.dependentViewUnits++
	case avcAUD, avcSEI, avcSPSExt, avcPrefix, avcEndSeq, avcEndStream:
		// The first unit of a new access unit, if one has a picture
		// already (7.4.1.2.3): the stamp goes with the next picture.
	}
	return nil
}

// slice adds a slice to the current picture, or begins the next.
func (a *avcAssembler) slice(h *avcSliceHeader) {
	if h.redundantPicCnt > 0 {
		return // a redundant coded picture, which repeats the primary one
	}
	if a.prev == nil || h.newPicture(a.prev) {
		a.begin(h)
	}
	p := &a.s.Pictures[len(a.s.Pictures)-1]
	t := h.sliceType % 5
	if t == 3 || t == 4 {
		p.Switching = true
	}
	switch {
	case t == 1:
		p.Type = 'B'
	case (t == 0 || t == 3) && p.Type != 'B':
		p.Type = 'P'
	}
}

// begin starts a picture with slice h, working out its order count.
func (a *avcAssembler) begin(h *avcSliceHeader) {
	a.prev = h
	sps := h.sps
	p := Picture{Type: 'I', Key: h.nalType == avcIDR, Pos: a.pendPos}
	if a.havePend {
		p.Time = *a.pending
	}
	a.havePend, a.pending = false, nil
	if h.fieldPic {
		p.Field = 1
		if h.bottom {
			p.Field = 2
		}
	}
	idr := h.nalType == avcIDR
	if idr || a.seq < 0 {
		a.seq++
		a.prevMsb, a.prevLsb, a.prevFrameNumOffset = 0, 0, 0
		a.prevRefHadMMCO5 = false
	}
	if !idr && a.prevRefHadMMCO5 {
		a.prevFrameNumOffset = 0
	}
	maxFrameNum := int64(1) << sps.Log2MaxFrameNum
	var top, bottom int64
	switch sps.POCType {
	case 0:
		prevMsb, prevLsb := a.prevMsb, a.prevLsb
		if !idr && a.prevRefHadMMCO5 {
			prevMsb = 0
			prevLsb = 0
			if !a.prevRefBottomField {
				prevLsb = a.prevRefTopPOC
			}
		}
		maxLsb := int64(1) << sps.Log2MaxPOCLsb
		lsb := int64(h.pocLsb)
		var msb int64
		switch {
		case lsb < prevLsb && prevLsb-lsb >= maxLsb/2:
			msb = prevMsb + maxLsb
		case lsb > prevLsb && lsb-prevLsb > maxLsb/2:
			msb = prevMsb - maxLsb
		default:
			msb = prevMsb
		}
		top = msb + lsb
		bottom = top + int64(h.deltaPOCBottom)
		if h.fieldPic && h.bottom {
			bottom = msb + lsb
		}
		if h.nalRefIDC != 0 {
			a.prevMsb, a.prevLsb = msb, lsb
		}
	default:
		frameNumOffset := int64(0)
		if !idr {
			prev := a.prevFrameNumOffset
			if a.prevFrameNum > h.frameNum {
				frameNumOffset = prev + maxFrameNum
			} else {
				frameNumOffset = prev
			}
		}
		if sps.POCType == 1 {
			cycle := int64(len(sps.OffsetForRefFrame))
			absFrameNum := int64(0)
			if cycle != 0 {
				absFrameNum = frameNumOffset + int64(h.frameNum)
			}
			if h.nalRefIDC == 0 && absFrameNum > 0 {
				absFrameNum--
			}
			var expected int64
			if absFrameNum > 0 {
				var delta int64
				for _, o := range sps.OffsetForRefFrame {
					delta += int64(o)
				}
				cycleCount := (absFrameNum - 1) / cycle
				inCycle := (absFrameNum - 1) % cycle
				expected = cycleCount * delta
				for i := int64(0); i <= inCycle; i++ {
					expected += int64(sps.OffsetForRefFrame[i])
				}
			}
			if h.nalRefIDC == 0 {
				expected += int64(sps.OffsetForNonRefPic)
			}
			switch {
			case !h.fieldPic:
				top = expected + int64(h.deltaPOC0)
				bottom = top + int64(sps.OffsetForTopToBottomField) + int64(h.deltaPOC1)
			case !h.bottom:
				top = expected + int64(h.deltaPOC0)
			default:
				bottom = expected + int64(sps.OffsetForTopToBottomField) + int64(h.deltaPOC0)
			}
		} else {
			var temp int64
			if !idr {
				temp = 2 * (frameNumOffset + int64(h.frameNum))
				if h.nalRefIDC == 0 {
					temp--
				}
			}
			top, bottom = temp, temp
		}
		a.prevFrameNumOffset = frameNumOffset
		a.prevFrameNum = h.frameNum
		if h.mmco5 {
			// The picture is inferred to have had frame_num 0 once its
			// memory_management_control_operation 5 is done (7.4.3).
			a.prevFrameNum = 0
		}
	}
	switch p.Field {
	case 0:
		p.Order = min(top, bottom)
	case 1:
		p.Order = top
	default:
		p.Order = bottom
	}
	if h.mmco5 {
		// The picture's own count becomes its distance from the smaller
		// of its two (8.2.1), and output starts again after it.
		a.seq++
		temp := p.Order
		top -= temp
		p.Order -= temp
	}
	p.Sequence = a.seq
	if h.nalRefIDC != 0 {
		a.prevRefHadMMCO5 = h.mmco5
		a.prevRefBottomField = p.Field == 2
		a.prevRefTopPOC = top
	}
	a.s.Pictures = append(a.s.Pictures, p)
	a.frameNum = append(a.frameNum, h.frameNum)
	a.idr = append(a.idr, idr)
	a.mmco5 = append(a.mmco5, h.mmco5)
}

func (a *avcAssembler) end() {
	if a.sliceBeforeParameters > 1 {
		a.w.add("H.264: %d slices could not be read", a.sliceBeforeParameters)
	}
	a.s.DependentViewUnits = a.dependentViewUnits
	a.s.Frames = buildFrames(a.s.Pictures, func(i, j int) bool {
		// A complementary field pair (3.30, 3.29): two coded fields of
		// opposite parity in consecutive access units with the same
		// frame_num, the second neither IDR nor resetting the counts.
		return a.frameNum[i] == a.frameNum[j] && !a.idr[j] && !a.mmco5[j]
	})
	// The second field of an IDR picture's pair decodes from that field
	// alone: the IDR marks every other reference picture unused (8.2.5.1),
	// so the pair is a frame that decodes on its own, whatever the second
	// field's slice type.
	for i := range a.s.Frames {
		if f := &a.s.Frames[i]; len(f.Pictures) == 2 && a.idr[f.Pictures[0]] {
			f.Intra = true
		}
	}
}

func (a *avcAssembler) result() *Stream { return a.s }

// ---------- H.265 ----------

type hevcAssembler struct {
	s         *Stream
	w         *warnings
	spss      [hevcMaxSPS]*HEVCSPS
	ppss      [hevcMaxPPS]*HEVCPPS
	pending   *Stamp
	pendPos   int64
	havePend  bool
	seq       int
	first     bool // the next IRAP is the first of the stream or follows an end of sequence
	craStarts bool // the current CRA or BLA has NoRaslOutputFlag set: its RASL pictures are not output
	prevTid0  int64
	unread    int
	layered   int
}

func newHEVCAssembler(s *Stream, w *warnings) *hevcAssembler {
	return &hevcAssembler{s: s, w: w, seq: -1, first: true}
}

func (a *hevcAssembler) unit(u unit) error {
	u.data = trimNAL(u.data)
	if len(u.data) < 2 || u.data[0]&0x80 != 0 {
		a.w.add("H.265: a NAL unit at %d with a short or forbidden header", u.pos)
		return nil
	}
	nalType := int(u.data[0] >> 1 & 0x3F)
	layer := int(u.data[0]&1)<<5 | int(u.data[1]>>3)
	tid := int(u.data[1]&7) - 1
	if tid < 0 {
		a.w.add("H.265: a NAL unit at %d with nuh_temporal_id_plus1 0", u.pos)
		return nil
	}
	if layer > 0 {
		a.layered++
		return nil
	}
	if u.time != nil && !a.havePend {
		a.pending, a.pendPos, a.havePend = u.time, u.pos, true
	} else if !a.havePend {
		a.pendPos = u.pos
	}
	switch {
	case nalType == hevcVPS:
		if len(u.data) > 2 {
			a.s.keepParamSet(hevcVPS, int(u.data[2]>>4), u.data)
		}
	case nalType == hevcSPS:
		sps, err := parseHEVCSPS(unescape(u.data[2:]))
		if err != nil {
			a.w.add("%v", err)
			return nil
		}
		if a.s.HEVC == nil {
			a.s.HEVC = sps
		} else if a.s.HEVC.Width != sps.Width || a.s.HEVC.Height != sps.Height {
			a.w.add("H.265: the picture size changes from %dx%d to %dx%d", a.s.HEVC.Width, a.s.HEVC.Height,
				sps.Width, sps.Height)
		}
		a.spss[sps.ID] = sps
		a.s.keepParamSet(hevcSPS, sps.ID, u.data)
	case nalType == hevcPPS:
		pps, err := parseHEVCPPS(unescape(u.data[2:]))
		if err != nil {
			a.w.add("%v", err)
			return nil
		}
		a.ppss[pps.ID] = pps
		a.s.keepParamSet(hevcPPS, pps.ID, u.data)
	case nalType == hevcEOS:
		a.first = true
	case nalType <= hevcVCLMax:
		if nalType > hevcIRAPMax || (nalType > 9 && nalType < hevcBLAWLP) {
			return nil // reserved VCL types: ignored (7.4.2.2)
		}
		h, err := parseHEVCSliceHeader(unescape(u.data[2:]), nalType, tid, &a.spss, &a.ppss)
		if err != nil {
			if a.unread == 0 {
				a.w.add("%v", err)
			}
			a.unread++
			return nil
		}
		a.slice(h)
	}
	return nil
}

func (a *hevcAssembler) slice(h *hevcSliceHeader) {
	if h.firstInPic || len(a.s.Pictures) == 0 {
		a.begin(h)
	}
	if h.dependent {
		return
	}
	p := &a.s.Pictures[len(a.s.Pictures)-1]
	switch h.sliceType {
	case 0:
		p.Type = 'B'
	case 1:
		if p.Type != 'B' {
			p.Type = 'P'
		}
	}
}

// begin starts a picture, working out its PicOrderCntVal (8.3.1).
func (a *hevcAssembler) begin(h *hevcSliceHeader) {
	irap := h.nalType >= hevcBLAWLP && h.nalType <= hevcIRAPMax
	idr := h.nalType == hevcIDRWRADL || h.nalType == hevcIDRNLP
	p := Picture{Type: 'I', Key: irap, Pos: a.pendPos}
	if a.havePend {
		p.Time = *a.pending
	}
	a.havePend, a.pending = false, nil
	noRaslOutput := irap && (idr || h.nalType < hevcIDRWRADL || a.first)
	if irap {
		a.first = false
		a.craStarts = noRaslOutput
	}
	maxLsb := int64(1) << h.sps.Log2MaxPOCLsb
	lsb := int64(h.pocLsb)
	var msb int64
	if !irap || !noRaslOutput {
		prevLsb := a.prevTid0 & (maxLsb - 1)
		prevMsb := a.prevTid0 - prevLsb
		switch {
		case lsb < prevLsb && prevLsb-lsb >= maxLsb/2:
			msb = prevMsb + maxLsb
		case lsb > prevLsb && lsb-prevLsb > maxLsb/2:
			msb = prevMsb - maxLsb
		default:
			msb = prevMsb
		}
	}
	poc := msb + lsb
	if irap && noRaslOutput {
		a.seq++
	}
	if a.seq < 0 {
		// Pictures before the first IRAP cannot be decoded (8.1.3) and
		// are not output.
		p.NoOutput = true
		a.seq = 0
	}
	rasl := h.nalType == hevcRASLN || h.nalType == hevcRASLR
	radl := h.nalType == 6 || h.nalType == 7
	subLayerNonRef := h.nalType < 16 && h.nalType%2 == 0
	if h.temporalID == 0 && !rasl && !radl && !subLayerNonRef {
		a.prevTid0 = poc
	}
	if (rasl && a.craStarts) || !h.picOutput {
		p.NoOutput = true
	}
	p.Order = poc
	p.Sequence = a.seq
	a.s.Pictures = append(a.s.Pictures, p)
}

func (a *hevcAssembler) end() {
	if a.unread > 1 {
		a.w.add("H.265: %d slice segments could not be read", a.unread)
	}
	a.s.DependentViewUnits = a.layered
	// A field-coded stream (field_seq_flag) has a picture per field; its
	// fields are output in pairs only by what a picture timing SEI
	// message says, which this package does not read. Each is a frame.
	a.s.Frames = buildFrames(a.s.Pictures, func(_, _ int) bool { return false })
}

func (a *hevcAssembler) result() *Stream { return a.s }

// ---------- MPEG-2 ----------

type mpeg2Assembler struct {
	s        *Stream
	w        *warnings
	seq      *MPEG2Sequence
	inPic    bool // a picture header has come since the last sequence or GOP header
	pending  *Stamp
	pendPos  int64
	havePend bool
}

func newMPEG2Assembler(s *Stream, w *warnings) *mpeg2Assembler {
	return &mpeg2Assembler{s: s, w: w}
}

func (a *mpeg2Assembler) unit(u unit) error {
	code := u.data[0]
	payload := u.data[1:]
	if u.time != nil && !a.havePend {
		a.pending, a.pendPos, a.havePend = u.time, u.pos, true
	} else if !a.havePend && (code == MPEG2StartSequence || code == MPEG2StartGOP || code == MPEG2StartPicture) && !a.inPic {
		a.pendPos = u.pos
	}
	switch code {
	case MPEG2StartSequence:
		seq, err := ParseMPEG2Sequence(payload)
		if err != nil {
			a.w.add("%v", err)
			return nil
		}
		if a.seq != nil && (a.seq.Width&0xFFF != seq.Width || a.seq.Height&0xFFF != seq.Height) {
			a.w.add("MPEG-2: the picture size changes from %dx%d to %dx%d", a.seq.Width, a.seq.Height,
				seq.Width, seq.Height)
		}
		a.seq = seq
		if a.s.MPEG2 == nil {
			a.s.MPEG2 = seq
		}
		a.inPic = false
	case MPEG2StartExtension:
		if !a.inPic {
			if a.seq != nil {
				if err := a.seq.Extend(payload); err != nil {
					a.w.add("%v", err)
				}
			}
			return nil
		}
		var pic MPEG2Picture
		if err := pic.Extend(payload); err != nil {
			a.w.add("%v", err)
			return nil
		}
		if pic.HasCodingExtension {
			p := &a.s.Pictures[len(a.s.Pictures)-1]
			switch pic.Structure {
			case MPEG2TopField:
				p.Field = 1
			case MPEG2BottomField:
				p.Field = 2
			}
		}
	case MPEG2StartGOP:
		a.inPic = false
	case MPEG2StartPicture:
		pic, err := ParseMPEG2Picture(payload)
		if err != nil {
			a.w.add("%v", err)
			return nil
		}
		if a.seq == nil {
			a.w.add("MPEG-2: a picture at %d before any sequence header", u.pos)
			return nil
		}
		types := [...]byte{0, 'I', 'P', 'B', 'D'}
		p := Picture{Type: types[pic.CodingType], Key: pic.CodingType == MPEG2TypeI, Pos: a.pendPos}
		if a.havePend {
			p.Time = *a.pending
		}
		a.havePend, a.pending = false, nil
		a.s.Pictures = append(a.s.Pictures, p)
		a.inPic = true
	}
	return nil
}

// end pairs the fields and puts the frames in output order (6.1.1.11): a
// B-frame is output at once, an I- or P-frame when the next one comes.
func (a *mpeg2Assembler) end() {
	pics := a.s.Pictures
	second := make([]bool, len(pics))
	open := false
	for i := range pics {
		if pics[i].Field == 0 {
			open = false
			continue
		}
		if open && pics[i-1].Field != pics[i].Field {
			second[i] = true
			open = false
			continue
		}
		open = true
	}
	var out int64
	var anchor []int
	flush := func() {
		for _, i := range anchor {
			pics[i].Order = out
		}
		if anchor != nil {
			out++
		}
		anchor = nil
	}
	for i := 0; i < len(pics); i++ {
		frame := []int{i}
		if i+1 < len(pics) && second[i+1] {
			frame = append(frame, i+1)
		}
		if pics[i].Type == 'B' {
			for _, k := range frame {
				pics[k].Order = out
			}
			out++
		} else {
			flush()
			anchor = frame
		}
		i += len(frame) - 1
	}
	flush()
	a.s.Frames = buildFrames(pics, func(_, j int) bool { return second[j] })
	if a.seq != nil && !a.seq.Progressive {
		for i := range a.s.Frames {
			a.s.Frames[i].Interlaced = true
		}
	}
}

func (a *mpeg2Assembler) result() *Stream { return a.s }
