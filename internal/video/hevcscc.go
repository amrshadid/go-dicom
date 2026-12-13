package video

import "fmt"

// The screen content coding extensions of H.265 (version 4): the fields of
// sps_scc_extension() and pps_scc_extension() (7.3.2.2.3, 7.3.2.3.3). The
// syntax is that of the reference decoder of the extensions, HM-16.21+SCM-8.8
// (TDecCAVLC.cpp), which made the conformance streams' checksums.

// HEVCSPSSCC is sps_scc_extension().
type HEVCSPSSCC struct {
	// CurrPicRef is sps_curr_pic_ref_enabled_flag: a picture may predict
	// from itself (intra block copy).
	CurrPicRef bool
	// PaletteMode is palette_mode_enabled_flag; PaletteMaxSize and
	// PaletteMaxPredictorSize are palette_max_size and
	// PaletteMaxPredictorSize (palette_max_size plus
	// delta_palette_max_predictor_size).
	PaletteMode                             bool
	PaletteMaxSize, PaletteMaxPredictorSize int
	// PredictorInit holds sps_palette_predictor_initializer[comp][i]
	// when sps_palette_predictor_initializers_present_flag is set, nil
	// otherwise: one list for a monochrome picture, three for color.
	PredictorInit [][]uint16
	// MotionVectorResolution is motion_vector_resolution_control_idc: 0
	// for vectors in quarter samples, 1 for whole samples, 2 for a choice
	// each slice makes (use_integer_mv_flag).
	MotionVectorResolution int
	// IntraBoundaryFilteringDisabled is
	// intra_boundary_filtering_disabled_flag.
	IntraBoundaryFilteringDisabled bool
}

// HEVCPPSSCC is pps_scc_extension().
type HEVCPPSSCC struct {
	// CurrPicRef is pps_curr_pic_ref_enabled_flag: the current picture is
	// in the reference picture lists of its P and B slices.
	CurrPicRef bool
	// ACT is residual_adaptive_color_transform_enabled_flag;
	// SliceACTQPOffsets is pps_slice_act_qp_offsets_present_flag, and
	// ACTQPOffset are PpsActQpOffsetY, PpsActQpOffsetCb and
	// PpsActQpOffsetCr (pps_act_y_qp_offset_plus5 less 5,
	// pps_act_cb_qp_offset_plus5 less 5, pps_act_cr_qp_offset_plus3 less
	// 3; -5, -5 and -3 when ACT is off).
	ACT               bool
	SliceACTQPOffsets bool
	ACTQPOffset       [3]int
	// PredictorInitPresent is
	// pps_palette_predictor_initializers_present_flag, and PredictorInit
	// the entries it gives (none when pps_num_palette_predictor_initializers
	// is 0): one list with monochrome_palette_flag, three otherwise.
	PredictorInitPresent bool
	PredictorInit        [][]uint16
}

// hevcMaxPalettePredictor bounds PaletteMaxPredictorSize (7.4.3.2.3:
// at most 128), and hevcMaxPalette palette_max_size (at most 64).
const (
	hevcMaxPalettePredictor = 128
	hevcMaxPalette          = 64
)

// parseSCC reads sps_scc_extension() of s.
func (s *HEVCSPS) parseSCC(b *bits) *HEVCSPSSCC {
	e := &HEVCSPSSCC{}
	e.CurrPicRef = b.flag()
	if e.PaletteMode = b.flag(); e.PaletteMode {
		e.PaletteMaxSize = int(b.ueMax(hevcMaxPalette, "palette_max_size"))
		delta := int(b.ueMax(hevcMaxPalettePredictor, "delta_palette_max_predictor_size"))
		e.PaletteMaxPredictorSize = e.PaletteMaxSize + delta
		if b.err == nil && (e.PaletteMaxPredictorSize > hevcMaxPalettePredictor ||
			e.PaletteMaxSize == 0 && e.PaletteMaxPredictorSize != 0) {
			b.end(fmt.Errorf("PaletteMaxPredictorSize %d with palette_max_size %d", e.PaletteMaxPredictorSize,
				e.PaletteMaxSize))
			return nil
		}
		if b.flag() { // sps_palette_predictor_initializers_present_flag
			n := 1 + int(b.ueMax(uint32(max(e.PaletteMaxPredictorSize, 1))-1,
				"sps_num_palette_predictor_initializers_minus1"))
			comps := 3
			if s.ChromaFormatIDC == 0 {
				comps = 1
			}
			e.PredictorInit = make([][]uint16, comps)
			for c := range comps {
				bd := s.BitDepthLuma
				if c > 0 {
					bd = s.BitDepthChroma
				}
				e.PredictorInit[c] = make([]uint16, n)
				for i := range n {
					e.PredictorInit[c][i] = uint16(b.u(bd))
				}
			}
		}
	}
	e.MotionVectorResolution = int(b.u(2))
	e.IntraBoundaryFilteringDisabled = b.flag()
	if b.err == nil && e.MotionVectorResolution == 3 {
		b.end(fmt.Errorf("motion_vector_resolution_control_idc 3"))
	}
	return e
}

// parseHEVCPPSSCC reads pps_scc_extension().
func parseHEVCPPSSCC(b *bits) *HEVCPPSSCC {
	e := &HEVCPPSSCC{ACTQPOffset: [3]int{-5, -5, -3}}
	e.CurrPicRef = b.flag()
	if e.ACT = b.flag(); e.ACT {
		e.SliceACTQPOffsets = b.flag()
		e.ACTQPOffset[0] = int(b.se()) - 5
		e.ACTQPOffset[1] = int(b.se()) - 5
		e.ACTQPOffset[2] = int(b.se()) - 3
		for _, o := range e.ACTQPOffset {
			if b.err == nil && (o < -12 || o > 12) {
				b.end(fmt.Errorf("an ACT QP offset of %d", o))
			}
		}
	}
	if e.PredictorInitPresent = b.flag(); e.PredictorInitPresent {
		n := int(b.ueMax(hevcMaxPalettePredictor, "pps_num_palette_predictor_initializers"))
		if n > 0 {
			comps := 3
			if b.flag() { // monochrome_palette_flag
				comps = 1
			}
			bdY := 8 + int(b.ueMax(8, "luma_bit_depth_entry_minus8"))
			bdC := bdY
			if comps == 3 {
				bdC = 8 + int(b.ueMax(8, "chroma_bit_depth_entry_minus8"))
			}
			e.PredictorInit = make([][]uint16, comps)
			for c := range comps {
				bd := bdY
				if c > 0 {
					bd = bdC
				}
				e.PredictorInit[c] = make([]uint16, n)
				for i := range n {
					e.PredictorInit[c][i] = uint16(b.u(bd))
				}
			}
		}
	}
	return e
}
