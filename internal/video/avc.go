package video

import (
	"fmt"
	"strconv"
)

// The NAL unit types of ITU-T H.264 Table 7-1 this package acts on.
const (
	avcSlice       = 1
	avcSliceA      = 2
	avcIDR         = 5
	avcSEI         = 6
	avcSPS         = 7
	avcPPS         = 8
	avcAUD         = 9
	avcEndSeq      = 10
	avcEndStream   = 11
	avcFiller      = 12
	avcSPSExt      = 13
	avcPrefix      = 14
	avcSubsetSPS   = 15
	avcAuxSlice    = 19
	avcSliceExt    = 20 // a coded slice of a dependent view (MVC, Annex H) or layer (SVC)
	avcSliceExt3D  = 21
	avcMaxSPS      = 32 // seq_parameter_set_id is 0..31 (7.4.2.1.1)
	avcMaxPPS      = 256
	avcMaxMBs      = 139264 // MaxFS of level 6.2 (Table A-1), the largest any level allows
	avcMaxRefCycle = 255
)

// AVCSPS is a sequence parameter set (H.264 7.3.2.1.1), with every syntax
// element a decoder needs and the values derived from them.
type AVCSPS struct {
	ProfileIDC         int
	ConstraintFlags    uint8 // constraint_set0_flag in the high bit, as coded
	LevelIDC           int
	ID                 int
	ChromaFormatIDC    int // 1 (4:2:0) when the profile does not code it
	SeparateColorPlane bool
	BitDepthLuma       int
	BitDepthChroma     int
	TransformBypass    bool // qpprime_y_zero_transform_bypass_flag

	// ScalingMatrixPresent is seq_scaling_matrix_present_flag. When it is
	// set, ScalingListPresent says which of the 12 lists were coded, and
	// ScalingDefault which of those were coded as "use the default"
	// (useDefaultScalingMatrixFlag); the fall-back rules of Table 7-2 are
	// the decoder's to apply.
	ScalingMatrixPresent bool
	ScalingListPresent   [12]bool
	ScalingDefault       [12]bool
	ScalingList4x4       [6][16]uint8
	ScalingList8x8       [6][64]uint8

	Log2MaxFrameNum           int
	POCType                   int
	Log2MaxPOCLsb             int
	DeltaPicOrderAlwaysZero   bool
	OffsetForNonRefPic        int32
	OffsetForTopToBottomField int32
	OffsetForRefFrame         []int32
	MaxNumRefFrames           int
	GapsInFrameNumAllowed     bool
	PicWidthInMbs             int
	PicHeightInMapUnits       int
	FrameMbsOnly              bool
	MbAdaptiveFrameField      bool
	Direct8x8Inference        bool
	CropLeft, CropRight       int // frame_crop_*_offset, in crop units
	CropTop, CropBottom       int
	Cropping                  bool
	VUI                       VUI
	MaxDecFrameBuffering      int // from the VUI's bitstream restriction; -1 when absent
	FrameHeightInMbs          int
	ChromaArrayType           int
	SubWidthC, SubHeightC     int
	CodedWidth, CodedHeight   int // in luma samples, before cropping
	Width, Height             int // after the cropping rectangle
	PicStructPresent          bool
	// MVC is the MVC extension of a subset SPS (ParseAVCSubsetSPS), nil
	// for a sequence parameter set.
	MVC                   *AVCMVC
	NalHRD, VclHRD        bool
	CpbRemovalDelayLength int // for picture timing SEI
	DpbOutputDelayLength  int
	TimeOffsetLength      int
}

// VUI holds what this package reads of the video usability information of
// H.264 Annex E and H.265 Annex E.
type VUI struct {
	AspectRatioPresent bool
	AspectRatioIDC     int
	SARWidth           int
	SARHeight          int
	FullRange          bool
	ColorPrimaries     int // 2 (unspecified) when absent
	Transfer           int
	Matrix             int
	TimingPresent      bool
	NumUnitsInTick     uint32
	TimeScale          uint32
	FixedFrameRate     bool
	FieldSeq           bool // H.265 field_seq_flag
	FrameFieldInfo     bool // H.265 frame_field_info_present_flag
}

// avcHighProfiles are the profile_idc values whose SPS codes chroma_format_idc
// and the bit depths (H.264 7.3.2.1.1).
var avcHighProfiles = map[int]bool{100: true, 110: true, 122: true, 244: true, 44: true, 83: true,
	86: true, 118: true, 128: true, 138: true, 139: true, 134: true, 135: true}

// parseAVCSPS reads a sequence parameter set from its RBSP, the NAL unit
// header removed.
func parseAVCSPS(rbsp []byte) (*AVCSPS, error) {
	s, _, err := parseAVCSPSData(rbsp)
	return s, err
}

// parseAVCSPSData reads seq_parameter_set_data() from rbsp, and returns
// the bits after it, as a subset SPS continues (H.7.3.2.1.3).
func parseAVCSPSData(rbsp []byte) (*AVCSPS, *bits, error) {
	b := newBits(rbsp)
	s := &AVCSPS{ChromaFormatIDC: 1, BitDepthLuma: 8, BitDepthChroma: 8, MaxDecFrameBuffering: -1}
	s.ProfileIDC = int(b.u(8))
	s.ConstraintFlags = uint8(b.u(8))
	s.LevelIDC = int(b.u(8))
	s.ID = int(b.ueMax(avcMaxSPS-1, "seq_parameter_set_id"))
	if avcHighProfiles[s.ProfileIDC] {
		s.ChromaFormatIDC = int(b.ueMax(3, "chroma_format_idc"))
		if s.ChromaFormatIDC == 3 {
			s.SeparateColorPlane = b.flag()
		}
		s.BitDepthLuma = 8 + int(b.ueMax(6, "bit_depth_luma_minus8"))
		s.BitDepthChroma = 8 + int(b.ueMax(6, "bit_depth_chroma_minus8"))
		s.TransformBypass = b.flag()
		s.ScalingMatrixPresent = b.flag()
		if s.ScalingMatrixPresent {
			lists := 8
			if s.ChromaFormatIDC == 3 {
				lists = 12
			}
			for i := 0; i < lists; i++ {
				s.ScalingListPresent[i] = b.flag()
				if !s.ScalingListPresent[i] {
					continue
				}
				if i < 6 {
					s.ScalingDefault[i] = avcScalingList(b, s.ScalingList4x4[i][:])
				} else {
					s.ScalingDefault[i] = avcScalingList(b, s.ScalingList8x8[i-6][:])
				}
			}
		}
	}
	s.Log2MaxFrameNum = 4 + int(b.ueMax(12, "log2_max_frame_num_minus4"))
	s.POCType = int(b.ueMax(2, "pic_order_cnt_type"))
	switch s.POCType {
	case 0:
		s.Log2MaxPOCLsb = 4 + int(b.ueMax(12, "log2_max_pic_order_cnt_lsb_minus4"))
	case 1:
		s.DeltaPicOrderAlwaysZero = b.flag()
		s.OffsetForNonRefPic = b.se()
		s.OffsetForTopToBottomField = b.se()
		n := int(b.ueMax(avcMaxRefCycle, "num_ref_frames_in_pic_order_cnt_cycle"))
		s.OffsetForRefFrame = make([]int32, 0, n)
		for i := 0; i < n && b.err == nil; i++ {
			s.OffsetForRefFrame = append(s.OffsetForRefFrame, b.se())
		}
	}
	s.MaxNumRefFrames = int(b.ueMax(16, "max_num_ref_frames"))
	s.GapsInFrameNumAllowed = b.flag()
	s.PicWidthInMbs = 1 + int(b.ueMax(avcMaxMBs, "pic_width_in_mbs_minus1"))
	s.PicHeightInMapUnits = 1 + int(b.ueMax(avcMaxMBs, "pic_height_in_map_units_minus1"))
	s.FrameMbsOnly = b.flag()
	if !s.FrameMbsOnly {
		s.MbAdaptiveFrameField = b.flag()
	}
	s.Direct8x8Inference = b.flag()
	s.Cropping = b.flag()
	if s.Cropping {
		s.CropLeft = int(b.ueMax(1<<16, "frame_crop_left_offset"))
		s.CropRight = int(b.ueMax(1<<16, "frame_crop_right_offset"))
		s.CropTop = int(b.ueMax(1<<16, "frame_crop_top_offset"))
		s.CropBottom = int(b.ueMax(1<<16, "frame_crop_bottom_offset"))
	}
	if b.flag() {
		parseAVCVUI(b, s)
	} else {
		s.VUI.ColorPrimaries, s.VUI.Transfer, s.VUI.Matrix = 2, 2, 2
	}
	if b.err != nil {
		return nil, nil, fmt.Errorf("H.264 sequence parameter set: %w", b.err)
	}
	return s, b, s.derive()
}

// derive works out the sizes of 7.4.2.1.1 and checks them.
func (s *AVCSPS) derive() error {
	s.ChromaArrayType = s.ChromaFormatIDC
	if s.SeparateColorPlane {
		s.ChromaArrayType = 0
	}
	s.SubWidthC, s.SubHeightC = 1, 1
	switch s.ChromaFormatIDC {
	case 1:
		s.SubWidthC, s.SubHeightC = 2, 2
	case 2:
		s.SubWidthC = 2
	}
	frameFactor := 1
	if !s.FrameMbsOnly {
		frameFactor = 2
	}
	s.FrameHeightInMbs = frameFactor * s.PicHeightInMapUnits
	if s.PicWidthInMbs*s.FrameHeightInMbs > avcMaxMBs {
		return fmt.Errorf("H.264 sequence parameter set: %dx%d macroblocks, more than any level allows",
			s.PicWidthInMbs, s.FrameHeightInMbs)
	}
	s.CodedWidth, s.CodedHeight = 16*s.PicWidthInMbs, 16*s.FrameHeightInMbs
	cropX, cropY := 1, frameFactor
	if s.ChromaArrayType != 0 {
		cropX, cropY = s.SubWidthC, s.SubHeightC*frameFactor
	}
	s.Width = s.CodedWidth - cropX*(s.CropLeft+s.CropRight)
	s.Height = s.CodedHeight - cropY*(s.CropTop+s.CropBottom)
	if s.Width <= 0 || s.Height <= 0 {
		return fmt.Errorf("H.264 sequence parameter set: the cropping rectangle leaves %dx%d", s.Width, s.Height)
	}
	return nil
}

// avcScalingList reads scaling_list() (H.264 7.3.2.1.1.1) into list, in
// zig-zag order as coded, and reports useDefaultScalingMatrixFlag.
func avcScalingList(b *bits, list []uint8) bool {
	last, next := 8, 8
	for j := range list {
		if next != 0 {
			delta := b.se()
			if b.err != nil {
				return false
			}
			next = (last + int(delta) + 256) % 256
			if j == 0 && next == 0 {
				return true
			}
		}
		if next != 0 {
			last = next
		}
		list[j] = uint8(last)
	}
	return false
}

// parseAVCVUI reads vui_parameters() (H.264 E.1.1).
func parseAVCVUI(b *bits, s *AVCSPS) {
	v := &s.VUI
	v.ColorPrimaries, v.Transfer, v.Matrix = 2, 2, 2
	if v.AspectRatioPresent = b.flag(); v.AspectRatioPresent {
		v.AspectRatioIDC = int(b.u(8))
		if v.AspectRatioIDC == 255 {
			v.SARWidth = int(b.u(16))
			v.SARHeight = int(b.u(16))
		}
	}
	if b.flag() { // overscan_info_present_flag
		b.skip(1)
	}
	if b.flag() { // video_signal_type_present_flag
		b.skip(3)
		v.FullRange = b.flag()
		if b.flag() {
			v.ColorPrimaries = int(b.u(8))
			v.Transfer = int(b.u(8))
			v.Matrix = int(b.u(8))
		}
	}
	if b.flag() { // chroma_loc_info_present_flag
		b.ueMax(5, "chroma_sample_loc_type_top_field")
		b.ueMax(5, "chroma_sample_loc_type_bottom_field")
	}
	if v.TimingPresent = b.flag(); v.TimingPresent {
		v.NumUnitsInTick = b.u(32)
		v.TimeScale = b.u(32)
		v.FixedFrameRate = b.flag()
	}
	s.NalHRD = b.flag()
	if s.NalHRD {
		avcHRD(b, s)
	}
	s.VclHRD = b.flag()
	if s.VclHRD {
		avcHRD(b, s)
	}
	if s.NalHRD || s.VclHRD {
		b.skip(1) // low_delay_hrd_flag
	}
	s.PicStructPresent = b.flag()
	if b.flag() { // bitstream_restriction_flag
		b.skip(1)
		b.ueMax(16, "max_bytes_per_pic_denom")
		b.ueMax(16, "max_bits_per_mb_denom")
		b.ueMax(16, "log2_max_mv_length_horizontal")
		b.ueMax(16, "log2_max_mv_length_vertical")
		b.ueMax(32, "max_num_reorder_frames")
		s.MaxDecFrameBuffering = int(b.ueMax(32, "max_dec_frame_buffering"))
	}
}

// avcHRD reads hrd_parameters() (H.264 E.1.2) for the lengths the picture
// timing SEI message is coded with.
func avcHRD(b *bits, s *AVCSPS) {
	n := int(b.ueMax(31, "cpb_cnt_minus1")) + 1
	b.skip(8)
	for i := 0; i < n && b.err == nil; i++ {
		b.ue()
		b.ue()
		b.skip(1)
	}
	b.skip(5)
	s.CpbRemovalDelayLength = int(b.u(5)) + 1
	s.DpbOutputDelayLength = int(b.u(5)) + 1
	s.TimeOffsetLength = int(b.u(5))
}

// AVCPPS is a picture parameter set (H.264 7.3.2.2).
type AVCPPS struct {
	ID, SPSID                  int
	EntropyCodingMode          bool // CABAC
	BottomFieldPicOrderInFrame bool
	NumSliceGroups             int
	SliceGroupMapType          int
	NumRefIdxL0Default         int
	NumRefIdxL1Default         int
	WeightedPred               bool
	WeightedBipredIDC          int
	PicInitQP                  int
	PicInitQS                  int
	ChromaQPIndexOffset        int
	DeblockingFilterControl    bool
	ConstrainedIntraPred       bool
	RedundantPicCntPresent     bool
	Transform8x8Mode           bool
	PicScalingMatrixPresent    bool
	ScalingListPresent         [12]bool
	ScalingDefault             [12]bool
	ScalingList4x4             [6][16]uint8
	ScalingList8x8             [6][64]uint8
	SecondChromaQPIndexOffset  int
	RunLengthMinus1            []int // slice group map type 0
	TopLeft, BottomRight       []int // type 2
	SliceGroupChangeDirection  bool  // types 3 to 5
	SliceGroupChangeRate       int
	SliceGroupID               []int // type 6
}

// parseAVCPPS reads a picture parameter set. Its tail depends on the SPS it
// names (the number of scaling lists), so the SPS table is given.
func parseAVCPPS(rbsp []byte, spss *[avcMaxSPS]*AVCSPS) (*AVCPPS, error) {
	b := newBits(rbsp)
	p := &AVCPPS{}
	p.ID = int(b.ueMax(avcMaxPPS-1, "pic_parameter_set_id"))
	p.SPSID = int(b.ueMax(avcMaxSPS-1, "seq_parameter_set_id"))
	p.EntropyCodingMode = b.flag()
	p.BottomFieldPicOrderInFrame = b.flag()
	p.NumSliceGroups = 1 + int(b.ueMax(7, "num_slice_groups_minus1"))
	if p.NumSliceGroups > 1 {
		p.SliceGroupMapType = int(b.ueMax(6, "slice_group_map_type"))
		switch p.SliceGroupMapType {
		case 0:
			for i := 0; i < p.NumSliceGroups; i++ {
				p.RunLengthMinus1 = append(p.RunLengthMinus1, int(b.ueMax(avcMaxMBs, "run_length_minus1")))
			}
		case 2:
			for i := 0; i < p.NumSliceGroups-1; i++ {
				p.TopLeft = append(p.TopLeft, int(b.ueMax(avcMaxMBs, "top_left")))
				p.BottomRight = append(p.BottomRight, int(b.ueMax(avcMaxMBs, "bottom_right")))
			}
		case 3, 4, 5:
			p.SliceGroupChangeDirection = b.flag()
			p.SliceGroupChangeRate = 1 + int(b.ueMax(avcMaxMBs, "slice_group_change_rate_minus1"))
		case 6:
			n := 1 + int(b.ueMax(avcMaxMBs, "pic_size_in_map_units_minus1"))
			width := ceilLog2(p.NumSliceGroups)
			if n > b.left() { // each id takes at least one bit
				b.err = errBitsEnd
				break
			}
			p.SliceGroupID = make([]int, n)
			for i := range p.SliceGroupID {
				p.SliceGroupID[i] = int(b.u(width))
			}
		}
	}
	p.NumRefIdxL0Default = 1 + int(b.ueMax(31, "num_ref_idx_l0_default_active_minus1"))
	p.NumRefIdxL1Default = 1 + int(b.ueMax(31, "num_ref_idx_l1_default_active_minus1"))
	p.WeightedPred = b.flag()
	p.WeightedBipredIDC = int(b.u(2))
	p.PicInitQP = 26 + int(b.se())
	p.PicInitQS = 26 + int(b.se())
	p.ChromaQPIndexOffset = int(b.se())
	p.DeblockingFilterControl = b.flag()
	p.ConstrainedIntraPred = b.flag()
	p.RedundantPicCntPresent = b.flag()
	p.SecondChromaQPIndexOffset = p.ChromaQPIndexOffset
	if b.moreRBSPData() {
		p.Transform8x8Mode = b.flag()
		p.PicScalingMatrixPresent = b.flag()
		if p.PicScalingMatrixPresent {
			chroma := 1
			if sps := spss[p.SPSID]; sps != nil {
				chroma = sps.ChromaFormatIDC
			}
			lists := 6
			if p.Transform8x8Mode {
				lists += 2
				if chroma == 3 {
					lists += 4
				}
			}
			for i := 0; i < lists; i++ {
				p.ScalingListPresent[i] = b.flag()
				if !p.ScalingListPresent[i] {
					continue
				}
				if i < 6 {
					p.ScalingDefault[i] = avcScalingList(b, p.ScalingList4x4[i][:])
				} else {
					p.ScalingDefault[i] = avcScalingList(b, p.ScalingList8x8[i-6][:])
				}
			}
		}
		p.SecondChromaQPIndexOffset = int(b.se())
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.264 picture parameter set: %w", b.err)
	}
	if p.ChromaQPIndexOffset < -12 || p.ChromaQPIndexOffset > 12 ||
		p.SecondChromaQPIndexOffset < -12 || p.SecondChromaQPIndexOffset > 12 {
		return nil, fmt.Errorf("H.264 picture parameter set: a chroma QP index offset outside -12..12")
	}
	return p, nil
}

// ceilLog2 is Ceil(Log2(n)) for n >= 1.
func ceilLog2(n int) int {
	bits := 0
	for 1<<bits < n {
		bits++
	}
	return bits
}

// avcSliceHeader is the start of a slice header (H.264 7.3.3), up to the
// fields 7.4.1.2.4 compares to find the first slice of a new picture.
type avcSliceHeader struct {
	nalType, nalRefIDC   int
	firstMb              int
	sliceType            int // 0 P, 1 B, 2 I, 3 SP, 4 SI; plus 5 when every slice of the picture has it
	ppsID                int
	colorPlane           int
	frameNum             int
	fieldPic, bottom     bool
	idrPicID             int
	pocLsb               int
	deltaPOCBottom       int32
	deltaPOC0, deltaPOC1 int32
	redundantPicCnt      int
	mmco5                bool // memory_management_control_operation 5
	// The fields of 7.3.3 after redundant_pic_cnt, for inter prediction
	// and reference marking.
	directSpatial       bool
	numRefIdx           [2]int
	listMods            [2][]AVCRefListMod
	weights             *AVCPredWeights
	noOutputOfPriorPics bool
	longTermRef         bool
	adaptiveMarking     bool
	mmcos               []AVCMMCO
	sps                 *AVCSPS
	pps                 *AVCPPS
}

// intra reports whether the slice is I or SI, which refers to no other
// picture.
func (h *avcSliceHeader) intra() bool {
	t := h.sliceType % 5
	return t == 2 || t == 4
}

// parseAVCSliceHeader reads the start of a slice header of a NAL unit of
// type 1, 2 or 5. rbsp is the payload after the one-byte NAL unit header.
func parseAVCSliceHeader(rbsp []byte, nalType, nalRefIDC int, spss *[avcMaxSPS]*AVCSPS,
	ppss *[avcMaxPPS]*AVCPPS) (*avcSliceHeader, error) {
	return readAVCSliceHeader(newBits(rbsp), nalType, nalRefIDC, spss, ppss)
}

// readAVCSliceHeader is parseAVCSliceHeader from b, which it leaves after
// dec_ref_pic_marking().
func readAVCSliceHeader(b *bits, nalType, nalRefIDC int, spss *[avcMaxSPS]*AVCSPS,
	ppss *[avcMaxPPS]*AVCPPS) (*avcSliceHeader, error) {
	h := &avcSliceHeader{nalType: nalType, nalRefIDC: nalRefIDC}
	h.firstMb = int(b.ueMax(avcMaxMBs, "first_mb_in_slice"))
	h.sliceType = int(b.ueMax(9, "slice_type"))
	h.ppsID = int(b.ueMax(avcMaxPPS-1, "pic_parameter_set_id"))
	if b.err != nil {
		return nil, fmt.Errorf("H.264 slice header: %w", b.err)
	}
	h.pps = ppss[h.ppsID]
	if h.pps == nil {
		return nil, fmt.Errorf("H.264 slice header: picture parameter set %d has not been sent", h.ppsID)
	}
	h.sps = spss[h.pps.SPSID]
	if h.sps == nil {
		return nil, fmt.Errorf("H.264 slice header: sequence parameter set %d has not been sent", h.pps.SPSID)
	}
	s := h.sps
	if s.SeparateColorPlane {
		h.colorPlane = int(b.u(2))
	}
	h.frameNum = int(b.u(s.Log2MaxFrameNum))
	if !s.FrameMbsOnly {
		if h.fieldPic = b.flag(); h.fieldPic {
			h.bottom = b.flag()
		}
	}
	if nalType == avcIDR {
		h.idrPicID = int(b.ueMax(65535, "idr_pic_id"))
	}
	if s.POCType == 0 {
		h.pocLsb = int(b.u(s.Log2MaxPOCLsb))
		if h.pps.BottomFieldPicOrderInFrame && !h.fieldPic {
			h.deltaPOCBottom = b.se()
		}
	}
	if s.POCType == 1 && !s.DeltaPicOrderAlwaysZero {
		h.deltaPOC0 = b.se()
		if h.pps.BottomFieldPicOrderInFrame && !h.fieldPic {
			h.deltaPOC1 = b.se()
		}
	}
	if h.pps.RedundantPicCntPresent {
		h.redundantPicCnt = int(b.ueMax(127, "redundant_pic_cnt"))
	}
	h.parseRefFields(b)
	if b.err != nil {
		return nil, fmt.Errorf("H.264 slice header: %w", b.err)
	}
	return h, nil
}

// avcMaxOperations bounds the loops of ref_pic_list_modification() and
// dec_ref_pic_marking(), which a stream ends with a code of its own: no
// conforming list modification or marking has more operations than a
// picture has references in its lists or its DPB.
const avcMaxOperations = 66

// parseRefFields reads the rest of the slice header up to and including
// dec_ref_pic_marking() (H.264 7.3.3): what inter prediction and reference
// marking need, and the memory management control operation 5 that resets
// picture order and frame numbering (8.2.1).
func (h *avcSliceHeader) parseRefFields(b *bits) {
	t := h.sliceType % 5
	const p, bSlice, sp = 0, 1, 3
	if t == bSlice {
		h.directSpatial = b.flag()
	}
	l0, l1 := h.pps.NumRefIdxL0Default, h.pps.NumRefIdxL1Default
	if t == p || t == sp || t == bSlice {
		if b.flag() { // num_ref_idx_active_override_flag
			l0 = 1 + int(b.ueMax(31, "num_ref_idx_l0_active_minus1"))
			if t == bSlice {
				l1 = 1 + int(b.ueMax(31, "num_ref_idx_l1_active_minus1"))
			}
		}
	}
	switch {
	case t == bSlice:
		h.numRefIdx = [2]int{l0, l1}
	case !h.intra():
		h.numRefIdx = [2]int{l0, 0}
	}
	if !h.intra() {
		lists := 1
		if t == bSlice {
			lists = 2
		}
		for list := 0; list < lists && b.err == nil; list++ {
			if !b.flag() { // ref_pic_list_modification_flag_lX
				continue
			}
			for n := 0; ; n++ {
				idc := int(b.ueMax(5, "modification_of_pic_nums_idc"))
				if idc == 3 || b.err != nil {
					break
				}
				if n == avcMaxOperations {
					b.err = fmt.Errorf("a reference list modification of more than %d operations", n)
					break
				}
				h.listMods[list] = append(h.listMods[list], AVCRefListMod{Idc: idc, Value: int(b.ue())})
			}
		}
	}
	if (h.pps.WeightedPred && (t == p || t == sp)) || (h.pps.WeightedBipredIDC == 1 && t == bSlice) {
		h.weights = parseAVCPredWeights(b, h.sps.ChromaArrayType != 0, h.numRefIdx)
	}
	if h.nalRefIDC == 0 {
		return
	}
	if h.nalType == avcIDR {
		h.noOutputOfPriorPics = b.flag()
		h.longTermRef = b.flag()
		return
	}
	if h.adaptiveMarking = b.flag(); !h.adaptiveMarking {
		return
	}
	for n := 0; ; n++ {
		op := int(b.ueMax(6, "memory_management_control_operation"))
		if op == 0 || b.err != nil {
			return
		}
		if n == avcMaxOperations {
			b.err = fmt.Errorf("a reference marking of more than %d operations", n)
			return
		}
		m := AVCMMCO{Op: op}
		switch op {
		case 1, 3:
			m.DiffPicNums = 1 + int(b.ue())
		case 2:
			m.LongTermPicNum = int(b.ue())
		case 4:
			m.MaxLongTermFrameIdx = int(b.ue()) - 1
		case 5:
			h.mmco5 = true
		}
		if op == 3 || op == 6 {
			m.LongTermFrameIdx = int(b.ue())
		}
		h.mmcos = append(h.mmcos, m)
	}
}

// parseAVCPredWeights reads pred_weight_table() (H.264 7.3.3.2) for the
// reference lists of n entries. An entry whose flag is 0 gets the default
// weight, 2 to the power of the denominator, and offset 0 (7.4.3.2).
func parseAVCPredWeights(b *bits, chroma bool, n [2]int) *AVCPredWeights {
	w := &AVCPredWeights{LumaLog2Denom: int(b.ueMax(7, "luma_log2_weight_denom"))}
	if chroma {
		w.ChromaLog2Denom = int(b.ueMax(7, "chroma_log2_weight_denom"))
	}
	for list := 0; list < 2; list++ {
		for i := 0; i < n[list] && b.err == nil; i++ {
			e := &w.Entries[list][i]
			e.Luma = AVCWeight{Weight: 1 << w.LumaLog2Denom}
			e.Chroma[0] = AVCWeight{Weight: 1 << w.ChromaLog2Denom}
			e.Chroma[1] = e.Chroma[0]
			if e.LumaFlag = b.flag(); e.LumaFlag {
				e.Luma = AVCWeight{Weight: int(b.se()), Offset: int(b.se())}
			}
			if chroma {
				if e.ChromaFlag = b.flag(); e.ChromaFlag {
					for c := range e.Chroma {
						e.Chroma[c] = AVCWeight{Weight: int(b.se()), Offset: int(b.se())}
					}
				}
			}
		}
	}
	return w
}

// newPicture reports whether slice h begins a new primary coded picture
// after slice prev, by the comparisons of H.264 7.4.1.2.4.
func (h *avcSliceHeader) newPicture(prev *avcSliceHeader) bool {
	if prev == nil {
		return true
	}
	switch {
	case h.frameNum != prev.frameNum, h.ppsID != prev.ppsID, h.fieldPic != prev.fieldPic,
		h.fieldPic && h.bottom != prev.bottom,
		(h.nalRefIDC == 0) != (prev.nalRefIDC == 0),
		(h.nalType == avcIDR) != (prev.nalType == avcIDR),
		h.nalType == avcIDR && h.idrPicID != prev.idrPicID:
		return true
	}
	if h.sps.POCType == 0 && (h.pocLsb != prev.pocLsb || h.deltaPOCBottom != prev.deltaPOCBottom) {
		return true
	}
	if h.sps.POCType == 1 && (h.deltaPOC0 != prev.deltaPOC0 || h.deltaPOC1 != prev.deltaPOC1) {
		return true
	}
	return false
}

// AVCProfileName names a profile_idc and its constraint flags as H.264 Annex
// A does.
func AVCProfileName(profile int, constraints uint8) string {
	set1, set3, set4, set5 := constraints&0x40 != 0, constraints&0x10 != 0, constraints&0x08 != 0, constraints&0x04 != 0
	switch profile {
	case 66:
		if set1 {
			return "Constrained Baseline"
		}
		return "Baseline"
	case 77:
		return "Main"
	case 88:
		return "Extended"
	case 100:
		switch {
		case set4 && set5:
			return "Constrained High"
		case set4:
			return "Progressive High"
		}
		return "High"
	case 110:
		switch {
		case set3:
			return "High 10 Intra"
		case set4:
			return "Progressive High 10"
		}
		return "High 10"
	case 122:
		if set3 {
			return "High 4:2:2 Intra"
		}
		return "High 4:2:2"
	case 244:
		if set3 {
			return "High 4:4:4 Intra"
		}
		return "High 4:4:4 Predictive"
	case 44:
		return "CAVLC 4:4:4 Intra"
	case 118:
		return "Multiview High"
	case 128:
		return "Stereo High"
	case 83:
		return "Scalable Baseline"
	case 86:
		return "Scalable High"
	case 134:
		return "MFC High"
	case 135:
		return "MFC Depth High"
	case 138:
		return "Multiview Depth High"
	case 139:
		return "Enhanced Multiview Depth High"
	}
	return "profile_idc " + strconv.Itoa(profile)
}

// AVCLevelName names a level_idc (H.264 A.3.1, A.3.2): 41 is "4.1", and level
// 1b is level_idc 11 with constraint_set3_flag in the Baseline, Main and
// Extended profiles, or level_idc 9.
func AVCLevelName(profile int, constraints uint8, level int) string {
	if level == 9 || (level == 11 && constraints&0x10 != 0 && (profile == 66 || profile == 77 || profile == 88)) {
		return "1b"
	}
	if level%10 == 0 {
		return strconv.Itoa(level / 10)
	}
	return strconv.Itoa(level/10) + "." + strconv.Itoa(level%10)
}
