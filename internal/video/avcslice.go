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
	SliceType        int
	FrameNum         int
	FieldPic, Bottom bool
	// MbaffFrame is MbaffFrameFlag: a frame of macroblock pairs, each
	// coded as a frame or as two fields.
	MbaffFrame bool
	// QPDelta is slice_qp_delta, CabacInitIDC cabac_init_idc.
	QPDelta, CabacInitIDC int
	// DisableDeblock is disable_deblocking_filter_idc, and AlphaOffset and
	// BetaOffset are FilterOffsetA and FilterOffsetB (twice the coded
	// halves).
	DisableDeblock          int
	AlphaOffset, BetaOffset int
	// DataBit is the bit of the RBSP the slice data begins at.
	DataBit int

	h *avcSliceHeader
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
		SliceType: h.sliceType % 5, FrameNum: h.frameNum, FieldPic: h.fieldPic, Bottom: h.bottom, h: h}
	s.MbaffFrame = h.sps.MbAdaptiveFrameField && !h.fieldPic
	if h.pps.EntropyCodingMode && !s.Intra() {
		s.CabacInitIDC = int(b.ueMax(2, "cabac_init_idc"))
	}
	s.QPDelta = int(b.se())
	if s.SliceType == 3 || s.SliceType == 4 {
		if s.SliceType == 3 {
			b.skip(1) // sp_for_switch_flag
		}
		b.se() // slice_qs_delta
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
		b.skip(ceilLog2((units+rate-1)/rate + 1)) // slice_group_change_cycle, Ceil(Log2(units ÷ rate + 1))
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.264 slice header: %w", b.err)
	}
	s.DataBit = b.pos
	return s, nil
}
