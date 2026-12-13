package video

import (
	"errors"
	"fmt"
)

// ErrInterFrame is a frame of an H.264 or H.265 video that is predicted
// from other frames, which this module does not decode (it decodes intra
// pictures: IDR and I pictures of H.264, IRAP pictures of H.265). The
// stream itself is still read, stored and served whole.
var ErrInterFrame = errors.New("the frame is inter coded, predicted from other frames, and is not decoded")

// InterFrameError is ErrInterFrame for one frame: which it is, its coding,
// and the nearest frames on either side that do decode.
type InterFrameError struct {
	// Frame is the frame's index in output order, from 0.
	Frame int
	// Type is the coding of its first picture that is not intra, 'P' or
	// 'B': of an I field paired with a P field, 'P'.
	Type byte
	// Switching is set when that picture is an H.264 SP picture, which
	// predicts like a P picture with the switching slices of the Extended
	// profile (H.264 7.4.3, 8.6.1).
	Switching bool
	// Previous and Next are the indexes of the nearest decodable frames
	// before and after it, -1 for none.
	Previous, Next int
}

func (e *InterFrameError) Error() string {
	s := fmt.Sprintf("frame %d (counted from 0) is %s frame, predicted from other frames, and is not decoded",
		e.Frame, e.Coding())
	switch {
	case e.Previous >= 0 && e.Next >= 0:
		s += fmt.Sprintf("; the nearest frames that decode are %d and %d", e.Previous, e.Next)
	case e.Previous >= 0:
		s += fmt.Sprintf("; the nearest frame that decodes is %d", e.Previous)
	case e.Next >= 0:
		s += fmt.Sprintf("; the nearest frame that decodes is %d", e.Next)
	default:
		s += "; no frame of the video decodes"
	}
	return s
}

// Coding names the frame's coding with its article: "a P", "a B", or
// "an SP" for an H.264 SP picture.
func (e *InterFrameError) Coding() string {
	if e.Switching && e.Type == 'P' {
		return "an SP"
	}
	return fmt.Sprintf("a %c", e.Type)
}

// Is makes the error ErrInterFrame to errors.Is.
func (e *InterFrameError) Is(target error) bool { return target == ErrInterFrame }

// The limits of H.264 parameter set identifiers (7.4.2.1.1, 7.4.2.2).
const (
	AVCMaxSPS = avcMaxSPS
	AVCMaxPPS = avcMaxPPS
)

// AVC NAL unit types a decoder acts on (H.264 Table 7-1).
const (
	AVCNALSlice = avcSlice
	AVCNALIDR   = avcIDR
	AVCNALSPS   = avcSPS
	AVCNALPPS   = avcPPS
)

// Unescape removes the emulation prevention bytes of a NAL unit payload,
// giving its RBSP (H.264 7.3.1, H.265 7.3.1.1).
func Unescape(nal []byte) []byte { return unescape(nal) }

// ParseAVCSPS reads an H.264 sequence parameter set from its RBSP, the
// payload after the NAL unit header.
func ParseAVCSPS(rbsp []byte) (*AVCSPS, error) { return parseAVCSPS(rbsp) }

// ParseAVCPPS reads an H.264 picture parameter set from its RBSP; its tail
// depends on the sequence parameter set it names, from spss.
func ParseAVCPPS(rbsp []byte, spss *[AVCMaxSPS]*AVCSPS) (*AVCPPS, error) {
	return parseAVCPPS(rbsp, spss)
}

// AVCSlice is an H.264 slice header read to its end (7.3.3), and where the
// slice data begins.
type AVCSlice struct {
	NALType, NALRefIDC int
	SPS                *AVCSPS
	PPS                *AVCPPS
	FirstMb            int
	// SliceType is slice_type modulo 5: 0 P, 1 B, 2 I, 3 SP, 4 SI.
	SliceType int
	// ColorPlane is the color plane id of 7.4.3: the plane the slice codes
	// when the SPS has SeparateColorPlane, 0 Y, 1 Cb, 2 Cr; 0 otherwise.
	ColorPlane       int
	FrameNum         int
	FieldPic, Bottom bool
	// MbaffFrame is MbaffFrameFlag: a frame of macroblock pairs, each
	// coded as a frame or as two fields.
	MbaffFrame bool
	// QPDelta is slice_qp_delta, CabacInitIDC cabac_init_idc.
	QPDelta, CabacInitIDC int
	// SPForSwitch is sp_for_switch_flag of an SP slice and QSDelta
	// slice_qs_delta of an SP or SI slice.
	SPForSwitch bool
	QSDelta     int
	// DisableDeblock is disable_deblocking_filter_idc, and AlphaOffset and
	// BetaOffset are FilterOffsetA and FilterOffsetB (twice the coded
	// halves).
	DisableDeblock          int
	AlphaOffset, BetaOffset int
	// RedundantPicCnt is redundant_pic_cnt: above 0 for a slice of a
	// redundant coded picture, which a decoder skips when the primary one
	// is there.
	RedundantPicCnt int
	// SliceGroupChangeCycle is slice_group_change_cycle, for slice group
	// map types 3 to 5.
	SliceGroupChangeCycle int
	// DataBit is the bit of the RBSP the slice data begins at.
	DataBit int

	// IDRPicID is idr_pic_id; PicOrderCntLsb, DeltaPicOrderCntBottom and
	// DeltaPicOrderCnt are the order count fields (7.4.3).
	IDRPicID               int
	PicOrderCntLsb         int
	DeltaPicOrderCntBottom int
	DeltaPicOrderCnt       [2]int
	// DirectSpatialMVPred is direct_spatial_mv_pred_flag of a B slice.
	DirectSpatialMVPred bool
	// NumRefIdxActive is num_ref_idx_l0_active_minus1 + 1 and
	// num_ref_idx_l1_active_minus1 + 1, 0 for a list the slice does not
	// have.
	NumRefIdxActive [2]int
	// RefListMods are the operations of ref_pic_list_modification() for
	// each list, in order (7.3.3.1).
	RefListMods [2][]AVCRefListMod
	// PredWeights is pred_weight_table(), nil when the slice has none.
	PredWeights *AVCPredWeights
	// NoOutputOfPriorPics and LongTermReference are the flags of an IDR
	// picture's dec_ref_pic_marking() (7.3.3.3).
	NoOutputOfPriorPics, LongTermReference bool
	// AdaptiveRefPicMarking is adaptive_ref_pic_marking_mode_flag, and
	// MMCOs its operations in order.
	AdaptiveRefPicMarking bool
	MMCOs                 []AVCMMCO

	h *avcSliceHeader
}

// AVCRefListMod is one operation of ref_pic_list_modification() (H.264
// 7.3.3.1): modification_of_pic_nums_idc, and abs_diff_pic_num_minus1
// (Idc 0 and 1), long_term_pic_num (2) or abs_diff_view_idx_minus1 (4 and
// 5, Annex H).
type AVCRefListMod struct {
	Idc, Value int
}

// AVCMMCO is one memory_management_control_operation of
// dec_ref_pic_marking() (H.264 7.3.3.3), with the values its Op codes:
// DiffPicNums is difference_of_pic_nums_minus1 + 1 (Op 1 and 3),
// LongTermPicNum long_term_pic_num (Op 2), LongTermFrameIdx
// long_term_frame_idx (Op 3 and 6), and MaxLongTermFrameIdx
// max_long_term_frame_idx_plus1 - 1 (Op 4), -1 for "no long-term frame
// indices".
type AVCMMCO struct {
	Op                  int
	DiffPicNums         int
	LongTermPicNum      int
	LongTermFrameIdx    int
	MaxLongTermFrameIdx int
}

// AVCWeight is a weight and offset of explicit weighted prediction.
type AVCWeight struct {
	Weight, Offset int
}

// AVCPredWeights is pred_weight_table() (H.264 7.3.3.2): the denominators,
// and for each list and reference index the luma and the Cb and Cr weights
// and offsets, the defaults where their flag is 0 (7.4.3.2).
type AVCPredWeights struct {
	LumaLog2Denom, ChromaLog2Denom int
	Entries                        [2][32]AVCWeightEntry
}

// AVCWeightEntry is the weights of one reference index.
type AVCWeightEntry struct {
	LumaFlag, ChromaFlag bool
	Luma                 AVCWeight
	Chroma               [2]AVCWeight
}

// Intra reports whether the slice is I or SI.
func (s *AVCSlice) Intra() bool { return s.SliceType == 2 || s.SliceType == 4 }

// NewPicture reports whether s begins a new primary coded picture after
// prev, nil for none (7.4.1.2.4).
func (s *AVCSlice) NewPicture(prev *AVCSlice) bool {
	if prev == nil {
		return true
	}
	return s.h.newPicture(prev.h)
}

// ParseAVCSlice reads the header of a slice NAL unit (type 1 or 5) from
// its RBSP, the payload after the one-byte NAL unit header.
func ParseAVCSlice(rbsp []byte, nalType, nalRefIDC int, spss *[AVCMaxSPS]*AVCSPS,
	ppss *[AVCMaxPPS]*AVCPPS) (*AVCSlice, error) {
	b := newBits(rbsp)
	h, err := readAVCSliceHeader(b, nalType, nalRefIDC, spss, ppss)
	if err != nil {
		return nil, err
	}
	s := &AVCSlice{NALType: nalType, NALRefIDC: nalRefIDC, SPS: h.sps, PPS: h.pps, FirstMb: h.firstMb,
		SliceType: h.sliceType % 5, ColorPlane: h.colorPlane, FrameNum: h.frameNum, FieldPic: h.fieldPic, Bottom: h.bottom,
		RedundantPicCnt: h.redundantPicCnt, IDRPicID: h.idrPicID, PicOrderCntLsb: h.pocLsb,
		DeltaPicOrderCntBottom: int(h.deltaPOCBottom), DeltaPicOrderCnt: [2]int{int(h.deltaPOC0), int(h.deltaPOC1)},
		DirectSpatialMVPred: h.directSpatial, NumRefIdxActive: h.numRefIdx, RefListMods: h.listMods,
		PredWeights: h.weights, NoOutputOfPriorPics: h.noOutputOfPriorPics, LongTermReference: h.longTermRef,
		AdaptiveRefPicMarking: h.adaptiveMarking, MMCOs: h.mmcos, h: h}
	s.MbaffFrame = h.sps.MbAdaptiveFrameField && !h.fieldPic
	if h.pps.EntropyCodingMode && !s.Intra() {
		s.CabacInitIDC = int(b.ueMax(2, "cabac_init_idc"))
	}
	s.QPDelta = int(b.se())
	if s.SliceType == 3 || s.SliceType == 4 {
		if s.SliceType == 3 {
			s.SPForSwitch = b.u(1) == 1
		}
		s.QSDelta = int(b.se())
	}
	if h.pps.DeblockingFilterControl {
		s.DisableDeblock = int(b.ueMax(2, "disable_deblocking_filter_idc"))
		if s.DisableDeblock != 1 {
			s.AlphaOffset = 2 * int(b.se())
			s.BetaOffset = 2 * int(b.se())
			if s.AlphaOffset < -12 || s.AlphaOffset > 12 || s.BetaOffset < -12 || s.BetaOffset > 12 {
				return nil, fmt.Errorf("H.264 slice header: filter offsets %d and %d, outside -12..12",
					s.AlphaOffset, s.BetaOffset)
			}
		}
	}
	if h.pps.NumSliceGroups > 1 && h.pps.SliceGroupMapType >= 3 && h.pps.SliceGroupMapType <= 5 {
		units := h.sps.PicWidthInMbs * h.sps.PicHeightInMapUnits
		rate := h.pps.SliceGroupChangeRate
		// slice_group_change_cycle, Ceil(Log2(units ÷ rate + 1)) bits.
		s.SliceGroupChangeCycle = int(b.u(ceilLog2((units+rate-1)/rate + 1)))
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.264 slice header: %w", b.err)
	}
	s.DataBit = b.pos()
	return s, nil
}
