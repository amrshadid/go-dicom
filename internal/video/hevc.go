package video

import (
	"fmt"
	"strconv"
)

// The NAL unit types of ITU-T H.265 Table 7-1 this package acts on.
const (
	hevcRASLN     = 8
	hevcRASLR     = 9
	hevcBLAWLP    = 16
	hevcIDRWRADL  = 19
	hevcIDRNLP    = 20
	hevcCRA       = 21
	hevcIRAPMax   = 23 // 22 and 23 are reserved IRAP types
	hevcVCLMax    = 31
	hevcVPS       = 32
	hevcSPS       = 33
	hevcPPS       = 34
	hevcAUD       = 35
	hevcEOS       = 36
	hevcEOB       = 37
	hevcFD        = 38
	hevcPrefixSEI = 39
	hevcSuffixSEI = 40
	hevcMaxVPS    = 16
	hevcMaxSPS    = 16 // sps_seq_parameter_set_id is 0..15 (7.4.3.2.1)
	hevcMaxPPS    = 64
	// hevcMaxLumaPs is MaxLumaPs of level 6.2 (Table A.8), the largest
	// picture any level allows.
	hevcMaxLumaPs = 35651584
)

// HEVCProfileTierLevel is the general part of profile_tier_level() (H.265
// 7.3.3).
type HEVCProfileTierLevel struct {
	ProfileSpace      int
	Tier              bool // general_tier_flag: High tier when set
	ProfileIDC        int
	Compatibility     uint32 // general_profile_compatibility_flag[j], j = 0 in the high bit
	ProgressiveSource bool
	InterlacedSource  bool
	FrameOnly         bool
	ConstraintBits    uint64 // the 43 bits after general_frame_only_constraint_flag and the 1 after them, as coded
	LevelIDC          int
}

// HEVCSPS is a sequence parameter set (H.265 7.3.2.2.1).
type HEVCSPS struct {
	// LayerID is the nuh_layer_id of the SPS NAL unit. An SPS of a layer
	// above 0 may take its picture format from the VPS: MultiLayerExt is
	// then MultiLayerExtSpsFlag (F.7.4.3.2.1), and the format and the
	// buffering are those of the VPS, which ParseHEVCSPSLayer applies.
	LayerID       int
	MultiLayerExt bool
	// InferScalingList is sps_infer_scaling_list_flag: the scaling list
	// is that of the SPS of layer ScalingListRefLayer.
	InferScalingList       bool
	ScalingListRefLayer    int
	VPSID                  int
	MaxSubLayers           int
	TemporalIDNesting      bool
	PTL                    HEVCProfileTierLevel
	ID                     int
	ChromaFormatIDC        int
	SeparateColorPlane     bool
	PicWidth, PicHeight    int // pic_width/height_in_luma_samples
	ConfWinLeft, ConfRight int // conf_win_*_offset, in chroma units
	ConfTop, ConfBottom    int
	BitDepthLuma           int
	BitDepthChroma         int
	Log2MaxPOCLsb          int
	MaxDecPicBuffering     [8]int // sps_max_dec_pic_buffering_minus1 + 1, per sub-layer
	MaxNumReorder          [8]int
	MaxLatencyIncrease     [8]int
	Log2MinCbSize          int
	Log2CtbSize            int
	Log2MinTbSize          int
	Log2MaxTbSize          int
	MaxTransformDepthInter int
	MaxTransformDepthIntra int
	ScalingListEnabled     bool
	// ScalingList is the scaling list in force when ScalingListEnabled:
	// the SPS's own when it codes one, else the defaults of Table 7-5 and
	// 7-6 (7.4.3.2.1). Indexes are sizeId and matrixId, each list in
	// up-right diagonal order as coded; ScalingDC are the DC values of the
	// 16x16 and 32x32 lists.
	ScalingList         *HEVCScalingList
	AMP                 bool
	SAO                 bool
	PCM                 bool
	PCMBitDepthLuma     int
	PCMBitDepthChroma   int
	Log2MinPCMCbSize    int
	Log2MaxPCMCbSize    int
	PCMLoopFilterOff    bool
	ShortTermRPS        []HEVCShortTermRPS
	LongTermRefsPresent bool
	LtRefPicPOCLsb      []int
	LtUsedByCurrPic     []bool
	TemporalMVP         bool
	StrongIntraSmooth   bool
	VUI                 VUI
	RangeExtension      bool
	TransformSkipRotation, TransformSkipContext, ImplicitRDPCM, ExplicitRDPCM,
	ExtendedPrecision, IntraSmoothingDisabled, HighPrecisionOffsets,
	PersistentRiceAdaptation, CabacBypassAlignment bool
	// MultilayerExtension, Extension3D and SCCExtension are
	// sps_multilayer_extension_flag, sps_3d_extension_flag and
	// sps_scc_extension_flag. Of what they announce only
	// sps_scc_extension() is read, into SCC, and only when no 3D extension
	// comes before it; SCC is nil otherwise, or when the extension does not
	// read. The sps_extension_data_flag bits that sps_extension_4bits
	// announces are ignored, as 7.4.3.2.1 tells decoders to.
	MultilayerExtension, Extension3D, SCCExtension bool
	SCC                                            *HEVCSPSSCC

	SubWidthC, SubHeightC int
	CtbSize               int
	PicWidthInCtbs        int
	PicHeightInCtbs       int
	Width, Height         int // after the conformance window
}

// HEVCScalingList holds scaling factors by sizeId (4x4 to 32x32) and
// matrixId.
type HEVCScalingList struct {
	List [4][6][64]uint8
	DC   [4][6]uint8 // for sizeId 2 and 3
}

// HEVCShortTermRPS is a short-term reference picture set, its derived
// values (H.265 7.4.8).
type HEVCShortTermRPS struct {
	DeltaPOCS0, DeltaPOCS1 []int
	UsedS0, UsedS1         []bool
}

// numDeltaPOCs is NumDeltaPocs.
func (r *HEVCShortTermRPS) numDeltaPOCs() int { return len(r.DeltaPOCS0) + len(r.DeltaPOCS1) }

// hevcDefaultIntra and hevcDefaultInter are Table 7-6, the default 8x8
// scaling factors in up-right diagonal order; every 4x4 default is 16.
var hevcDefaultIntra = [64]uint8{16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 16, 17, 16, 17, 18, 17, 18, 18, 17, 18,
	21, 19, 20, 21, 20, 19, 21, 24, 22, 22, 24, 24, 22, 22, 24, 25, 25, 27, 30, 27, 25, 25, 29, 31, 35, 35, 31, 29, 36,
	41, 44, 41, 36, 47, 54, 54, 47, 65, 70, 65, 88, 88, 115}
var hevcDefaultInter = [64]uint8{16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 17, 17, 17, 17, 18, 18, 18, 18, 18, 18,
	20, 20, 20, 20, 20, 20, 20, 24, 24, 24, 24, 24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 28, 28, 28, 28, 28, 28, 33,
	33, 33, 33, 33, 41, 41, 41, 41, 54, 54, 54, 71, 71, 91}

// defaultHEVCScalingList is the list of Tables 7-5 and 7-6.
func defaultHEVCScalingList() *HEVCScalingList {
	l := &HEVCScalingList{}
	for size := 0; size < 4; size++ {
		for m := 0; m < 6; m++ {
			switch {
			case size == 0:
				for i := 0; i < 16; i++ {
					l.List[0][m][i] = 16
				}
			case m < 3:
				l.List[size][m] = hevcDefaultIntra
			default:
				l.List[size][m] = hevcDefaultInter
			}
			l.DC[size][m] = 16
		}
	}
	return l
}

// parseHEVCScalingList reads scaling_list_data() (H.265 7.3.4) and resolves
// the predictions it codes (7.4.5).
func parseHEVCScalingList(b *bits) *HEVCScalingList {
	l := defaultHEVCScalingList()
	for size := 0; size < 4 && b.err == nil; size++ {
		step := 1
		if size == 3 {
			step = 3
		}
		coefs := min(64, 1<<(4+2*size))
		for m := 0; m < 6 && b.err == nil; m += step {
			if !b.flag() { // scaling_list_pred_mode_flag
				delta := int(b.ueMax(uint32(m/step), "scaling_list_pred_matrix_id_delta"))
				if delta == 0 {
					// The default list, already in place.
					continue
				}
				ref := m - delta*step
				l.List[size][m] = l.List[size][ref]
				l.DC[size][m] = l.DC[size][ref]
				continue
			}
			next := 8
			if size > 1 {
				dc := b.se()
				if dc < -7 || dc > 247 {
					b.err = fmt.Errorf("scaling_list_dc_coef_minus8 is %d", dc)
					return l
				}
				next = int(dc) + 8
				l.DC[size][m] = uint8(next)
			}
			for i := 0; i < coefs; i++ {
				d := b.se()
				if d < -128 || d > 127 {
					b.err = fmt.Errorf("scaling_list_delta_coef is %d", d)
					return l
				}
				next = (next + int(d) + 256) % 256
				l.List[size][m][i] = uint8(next)
			}
			if size <= 1 {
				l.DC[size][m] = l.List[size][m][0]
			}
		}
	}
	// The 32x32 chroma lists, which 4:4:4 uses and the syntax above does
	// not code, are those of 16x16 (7.4.5, ChromaArrayType 3).
	for _, m := range []int{1, 2, 4, 5} {
		l.List[3][m] = l.List[2][m]
		l.DC[3][m] = l.DC[2][m]
	}
	return l
}

// parsePTL reads profile_tier_level(1, maxSubLayersMinus1).
func parsePTL(b *bits, maxSubLayersMinus1 int) HEVCProfileTierLevel {
	var p HEVCProfileTierLevel
	p.ProfileSpace = int(b.u(2))
	p.Tier = b.flag()
	p.ProfileIDC = int(b.u(5))
	p.Compatibility = b.u(32)
	p.ProgressiveSource = b.flag()
	p.InterlacedSource = b.flag()
	b.skip(1) // general_non_packed_constraint_flag
	p.FrameOnly = b.flag()
	p.ConstraintBits = uint64(b.u(32))<<12 | uint64(b.u(12))
	p.LevelIDC = int(b.u(8))
	skipSubLayerPTL(b, maxSubLayersMinus1)
	return p
}

// skipSubLayerPTL reads past the sub-layer part of profile_tier_level(),
// after general_level_idc.
func skipSubLayerPTL(b *bits, maxSubLayersMinus1 int) {
	profilePresent := make([]bool, maxSubLayersMinus1)
	levelPresent := make([]bool, maxSubLayersMinus1)
	for i := 0; i < maxSubLayersMinus1; i++ {
		profilePresent[i] = b.flag()
		levelPresent[i] = b.flag()
	}
	if maxSubLayersMinus1 > 0 {
		b.skip(2 * (8 - maxSubLayersMinus1))
	}
	for i := 0; i < maxSubLayersMinus1; i++ {
		if profilePresent[i] {
			b.skip(88)
		}
		if levelPresent[i] {
			b.skip(8)
		}
	}
}

// parseHEVCSPS reads a sequence parameter set from its RBSP, the two-byte
// NAL unit header removed.
func parseHEVCSPS(rbsp []byte) (*HEVCSPS, error) { return ParseHEVCSPSLayer(rbsp, 0, nil) }

// ParseHEVCSPSLayer reads a sequence parameter set whose NAL unit has
// nuh_layer_id layer (F.7.3.2.2.1), from its RBSP, the two-byte NAL unit
// header removed. vps is the video parameter set it refers to: an SPS of a
// layer above 0 with MultiLayerExtSpsFlag takes its sub-layers and picture
// format from it, and is refused without it.
func ParseHEVCSPSLayer(rbsp []byte, layer int, vps *HEVCVPS) (*HEVCSPS, error) {
	b := newBits(rbsp)
	s := &HEVCSPS{LayerID: layer}
	s.VPSID = int(b.u(4))
	s.MaxSubLayers = int(b.u(3)) + 1
	s.MultiLayerExt = layer > 0 && s.MaxSubLayers == 8 // sps_ext_or_max_sub_layers_minus1 7
	var vl *HEVCLayer
	if s.MultiLayerExt {
		if vps == nil || vps.ID != s.VPSID {
			return nil, fmt.Errorf("H.265 sequence parameter set of layer %d: video parameter set %d has not been sent",
				layer, s.VPSID)
		}
		if vl = vps.Layer(layer); vl == nil {
			return nil, fmt.Errorf("H.265 sequence parameter set: video parameter set %d has no layer %d", s.VPSID, layer)
		}
		s.MaxSubLayers = vl.MaxSubLayersMinus1 + 1
	} else {
		if s.MaxSubLayers > 7 {
			return nil, fmt.Errorf("H.265 sequence parameter set: sps_max_sub_layers_minus1 is %d", s.MaxSubLayers-1)
		}
		s.TemporalIDNesting = b.flag()
		s.PTL = parsePTL(b, s.MaxSubLayers-1)
	}
	s.ID = int(b.ueMax(hevcMaxSPS-1, "sps_seq_parameter_set_id"))
	if s.MultiLayerExt {
		rep := vl.RepFormat
		if b.flag() { // update_rep_format_flag
			rep = int(b.u(8)) // sps_rep_format_idx
		}
		if rep >= len(vps.RepFormats) {
			return nil, fmt.Errorf("H.265 sequence parameter set: rep_format %d of %d", rep, len(vps.RepFormats))
		}
		r := vps.RepFormats[rep]
		s.ChromaFormatIDC, s.SeparateColorPlane = r.ChromaFormatIDC, r.SeparateColorPlane
		s.PicWidth, s.PicHeight = r.Width, r.Height
		s.ConfWinLeft, s.ConfRight, s.ConfTop, s.ConfBottom = r.ConfLeft, r.ConfRight, r.ConfTop, r.ConfBottom
		s.BitDepthLuma, s.BitDepthChroma = r.BitDepthLuma, r.BitDepthChroma
		if s.PicWidth > hevcMaxLumaPs || s.PicHeight > hevcMaxLumaPs || s.BitDepthLuma > 16 || s.BitDepthChroma > 16 {
			return nil, fmt.Errorf("H.265 sequence parameter set: rep_format %d of %dx%d pictures of %d bits",
				rep, s.PicWidth, s.PicHeight, s.BitDepthLuma)
		}
	} else {
		s.ChromaFormatIDC = int(b.ueMax(3, "chroma_format_idc"))
		if s.ChromaFormatIDC == 3 {
			s.SeparateColorPlane = b.flag()
		}
		s.PicWidth = int(b.ueMax(hevcMaxLumaPs, "pic_width_in_luma_samples"))
		s.PicHeight = int(b.ueMax(hevcMaxLumaPs, "pic_height_in_luma_samples"))
		if b.flag() { // conformance_window_flag
			s.ConfWinLeft = int(b.ueMax(1<<16, "conf_win_left_offset"))
			s.ConfRight = int(b.ueMax(1<<16, "conf_win_right_offset"))
			s.ConfTop = int(b.ueMax(1<<16, "conf_win_top_offset"))
			s.ConfBottom = int(b.ueMax(1<<16, "conf_win_bottom_offset"))
		}
		s.BitDepthLuma = 8 + int(b.ueMax(8, "bit_depth_luma_minus8"))
		s.BitDepthChroma = 8 + int(b.ueMax(8, "bit_depth_chroma_minus8"))
	}
	s.Log2MaxPOCLsb = 4 + int(b.ueMax(12, "log2_max_pic_order_cnt_lsb_minus4"))
	if s.MultiLayerExt {
		// The buffering is that of the VPS's dpb_size() for the layer
		// (F.7.4.3.2.1), the largest of its output layer sets, or the
		// largest H.265 allows when it gives none.
		n := vl.MaxDecPicBuffering
		if n == 0 {
			n = 16
		}
		for i := range s.MaxSubLayers {
			s.MaxDecPicBuffering[i], s.MaxNumReorder[i] = n, n-1
		}
	} else {
		orderingAll := b.flag()
		first := s.MaxSubLayers - 1
		if orderingAll {
			first = 0
		}
		for i := first; i < s.MaxSubLayers; i++ {
			s.MaxDecPicBuffering[i] = 1 + int(b.ueMax(15, "sps_max_dec_pic_buffering_minus1"))
			s.MaxNumReorder[i] = int(b.ueMax(15, "sps_max_num_reorder_pics"))
			s.MaxLatencyIncrease[i] = int(b.ue())
		}
		for i := 0; i < first; i++ {
			s.MaxDecPicBuffering[i] = s.MaxDecPicBuffering[first]
			s.MaxNumReorder[i] = s.MaxNumReorder[first]
			s.MaxLatencyIncrease[i] = s.MaxLatencyIncrease[first]
		}
	}
	s.Log2MinCbSize = 3 + int(b.ueMax(3, "log2_min_luma_coding_block_size_minus3"))
	s.Log2CtbSize = s.Log2MinCbSize + int(b.ueMax(3, "log2_diff_max_min_luma_coding_block_size"))
	s.Log2MinTbSize = 2 + int(b.ueMax(3, "log2_min_luma_transform_block_size_minus2"))
	s.Log2MaxTbSize = s.Log2MinTbSize + int(b.ueMax(3, "log2_diff_max_min_luma_transform_block_size"))
	s.MaxTransformDepthInter = int(b.ueMax(4, "max_transform_hierarchy_depth_inter"))
	s.MaxTransformDepthIntra = int(b.ueMax(4, "max_transform_hierarchy_depth_intra"))
	if s.ScalingListEnabled = b.flag(); s.ScalingListEnabled {
		if s.MultiLayerExt {
			s.InferScalingList = b.flag()
		}
		if s.InferScalingList {
			s.ScalingListRefLayer = int(b.u(6))
		} else if b.flag() { // sps_scaling_list_data_present_flag
			s.ScalingList = parseHEVCScalingList(b)
		} else {
			s.ScalingList = defaultHEVCScalingList()
		}
	}
	s.AMP = b.flag()
	s.SAO = b.flag()
	if s.PCM = b.flag(); s.PCM {
		s.PCMBitDepthLuma = int(b.u(4)) + 1
		s.PCMBitDepthChroma = int(b.u(4)) + 1
		s.Log2MinPCMCbSize = 3 + int(b.ueMax(2, "log2_min_pcm_luma_coding_block_size_minus3"))
		s.Log2MaxPCMCbSize = s.Log2MinPCMCbSize + int(b.ueMax(2, "log2_diff_max_min_pcm_luma_coding_block_size"))
		s.PCMLoopFilterOff = b.flag()
	}
	n := int(b.ueMax(64, "num_short_term_ref_pic_sets"))
	for i := 0; i < n && b.err == nil; i++ {
		rps := parseShortTermRPS(b, i, n, s.ShortTermRPS)
		s.ShortTermRPS = append(s.ShortTermRPS, rps)
	}
	if s.LongTermRefsPresent = b.flag(); s.LongTermRefsPresent {
		lt := int(b.ueMax(32, "num_long_term_ref_pics_sps"))
		for i := 0; i < lt && b.err == nil; i++ {
			s.LtRefPicPOCLsb = append(s.LtRefPicPOCLsb, int(b.u(s.Log2MaxPOCLsb)))
			s.LtUsedByCurrPic = append(s.LtUsedByCurrPic, b.flag())
		}
	}
	s.TemporalMVP = b.flag()
	s.StrongIntraSmooth = b.flag()
	if b.flag() { // vui_parameters_present_flag
		parseHEVCVUI(b, s)
	} else {
		s.VUI.ColorPrimaries, s.VUI.Transfer, s.VUI.Matrix = 2, 2, 2
	}
	if b.flag() { // sps_extension_present_flag
		s.RangeExtension = b.flag()
		s.MultilayerExtension = b.flag()
		s.Extension3D = b.flag()
		s.SCCExtension = b.flag()
		b.skip(4) // sps_extension_4bits
		if s.RangeExtension {
			s.TransformSkipRotation = b.flag()
			s.TransformSkipContext = b.flag()
			s.ImplicitRDPCM = b.flag()
			s.ExplicitRDPCM = b.flag()
			s.ExtendedPrecision = b.flag()
			s.IntraSmoothingDisabled = b.flag()
			s.HighPrecisionOffsets = b.flag()
			s.PersistentRiceAdaptation = b.flag()
			s.CabacBypassAlignment = b.flag()
		}
		if s.MultilayerExtension {
			b.skip(1) // inter_view_mv_vert_constraint_flag
		}
		if s.SCCExtension && !s.Extension3D && b.err == nil {
			// The bits of a stream of version 2 may set the flag with other
			// data after it (supportedSPS of internal/hevc): an extension
			// that does not read is left unread.
			if e := s.parseSCC(b); b.err == nil {
				s.SCC = e
			}
			b.err = nil
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.265 sequence parameter set: %w", b.err)
	}
	return s, s.derive()
}

// derive works out the sizes of 7.4.3.2.1 and checks them.
func (s *HEVCSPS) derive() error {
	s.SubWidthC, s.SubHeightC = 1, 1
	if !s.SeparateColorPlane {
		switch s.ChromaFormatIDC {
		case 1:
			s.SubWidthC, s.SubHeightC = 2, 2
		case 2:
			s.SubWidthC = 2
		}
	}
	minCb := 1 << s.Log2MinCbSize
	if s.PicWidth == 0 || s.PicHeight == 0 || s.PicWidth%minCb != 0 || s.PicHeight%minCb != 0 {
		return fmt.Errorf("H.265 sequence parameter set: a picture of %dx%d is not a whole number of %d-sample coding blocks",
			s.PicWidth, s.PicHeight, minCb)
	}
	if s.PicWidth*s.PicHeight > hevcMaxLumaPs {
		return fmt.Errorf("H.265 sequence parameter set: %dx%d samples, more than any level allows", s.PicWidth, s.PicHeight)
	}
	if s.Log2CtbSize < 4 || s.Log2CtbSize > 6 || s.Log2MaxTbSize > min(s.Log2CtbSize, 5) ||
		s.Log2MinTbSize >= s.Log2MinCbSize {
		return fmt.Errorf("H.265 sequence parameter set: block sizes CTB %d, CB %d, TB %d to %d break 7.4.3.2.1",
			1<<s.Log2CtbSize, minCb, 1<<s.Log2MinTbSize, 1<<s.Log2MaxTbSize)
	}
	s.CtbSize = 1 << s.Log2CtbSize
	s.PicWidthInCtbs = (s.PicWidth + s.CtbSize - 1) / s.CtbSize
	s.PicHeightInCtbs = (s.PicHeight + s.CtbSize - 1) / s.CtbSize
	s.Width = s.PicWidth - s.SubWidthC*(s.ConfWinLeft+s.ConfRight)
	s.Height = s.PicHeight - s.SubHeightC*(s.ConfTop+s.ConfBottom)
	if s.Width <= 0 || s.Height <= 0 {
		return fmt.Errorf("H.265 sequence parameter set: the conformance window leaves %dx%d", s.Width, s.Height)
	}
	return nil
}

// parseShortTermRPS reads st_ref_pic_set(idx) (H.265 7.3.7) of an SPS that
// codes count of them, and derives its pictures (7.4.8). sets are those read
// before it.
func parseShortTermRPS(b *bits, idx, count int, sets []HEVCShortTermRPS) HEVCShortTermRPS {
	var r HEVCShortTermRPS
	if idx != 0 && b.flag() { // inter_ref_pic_set_prediction_flag
		deltaIdx := 1
		if idx == count {
			deltaIdx += int(b.ueMax(uint32(idx-1), "delta_idx_minus1"))
		}
		sign := b.flag()
		abs := int(b.ueMax(1<<15-1, "abs_delta_rps_minus1")) + 1
		if b.err != nil || idx-deltaIdx < 0 || idx-deltaIdx >= len(sets) {
			if b.err == nil {
				b.err = fmt.Errorf("a reference picture set predicted from one not coded")
			}
			return r
		}
		ref := &sets[idx-deltaIdx]
		deltaRps := abs
		if sign {
			deltaRps = -abs
		}
		n := ref.numDeltaPOCs()
		used := make([]bool, n+1)
		useDelta := make([]bool, n+1)
		for j := 0; j <= n; j++ {
			used[j] = b.flag()
			useDelta[j] = true
			if !used[j] {
				useDelta[j] = b.flag()
			}
		}
		neg, pos := len(ref.DeltaPOCS0), len(ref.DeltaPOCS1)
		for j := pos - 1; j >= 0; j-- {
			if d := ref.DeltaPOCS1[j] + deltaRps; d < 0 && useDelta[neg+j] {
				r.DeltaPOCS0, r.UsedS0 = append(r.DeltaPOCS0, d), append(r.UsedS0, used[neg+j])
			}
		}
		if deltaRps < 0 && useDelta[n] {
			r.DeltaPOCS0, r.UsedS0 = append(r.DeltaPOCS0, deltaRps), append(r.UsedS0, used[n])
		}
		for j := 0; j < neg; j++ {
			if d := ref.DeltaPOCS0[j] + deltaRps; d < 0 && useDelta[j] {
				r.DeltaPOCS0, r.UsedS0 = append(r.DeltaPOCS0, d), append(r.UsedS0, used[j])
			}
		}
		for j := neg - 1; j >= 0; j-- {
			if d := ref.DeltaPOCS0[j] + deltaRps; d > 0 && useDelta[j] {
				r.DeltaPOCS1, r.UsedS1 = append(r.DeltaPOCS1, d), append(r.UsedS1, used[j])
			}
		}
		if deltaRps > 0 && useDelta[n] {
			r.DeltaPOCS1, r.UsedS1 = append(r.DeltaPOCS1, deltaRps), append(r.UsedS1, used[n])
		}
		for j := 0; j < pos; j++ {
			if d := ref.DeltaPOCS1[j] + deltaRps; d > 0 && useDelta[neg+j] {
				r.DeltaPOCS1, r.UsedS1 = append(r.DeltaPOCS1, d), append(r.UsedS1, used[neg+j])
			}
		}
		if r.numDeltaPOCs() > 16 {
			b.err = fmt.Errorf("a reference picture set of %d pictures", r.numDeltaPOCs())
		}
		return r
	}
	neg := int(b.ueMax(16, "num_negative_pics"))
	pos := int(b.ueMax(uint32(16-neg), "num_positive_pics"))
	poc := 0
	for i := 0; i < neg && b.err == nil; i++ {
		poc -= int(b.ueMax(1<<15-1, "delta_poc_s0_minus1")) + 1
		r.DeltaPOCS0, r.UsedS0 = append(r.DeltaPOCS0, poc), append(r.UsedS0, b.flag())
	}
	poc = 0
	for i := 0; i < pos && b.err == nil; i++ {
		poc += int(b.ueMax(1<<15-1, "delta_poc_s1_minus1")) + 1
		r.DeltaPOCS1, r.UsedS1 = append(r.DeltaPOCS1, poc), append(r.UsedS1, b.flag())
	}
	return r
}

// parseHEVCVUI reads vui_parameters() (H.265 E.2.1).
func parseHEVCVUI(b *bits, s *HEVCSPS) {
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
	b.skip(1) // neutral_chroma_indication_flag
	v.FieldSeq = b.flag()
	v.FrameFieldInfo = b.flag()
	if b.flag() { // default_display_window_flag
		for i := 0; i < 4; i++ {
			b.ueMax(1<<16, "def_disp_win_offset")
		}
	}
	if v.TimingPresent = b.flag(); v.TimingPresent {
		v.NumUnitsInTick = b.u(32)
		v.TimeScale = b.u(32)
		if b.flag() { // vui_poc_proportional_to_timing_flag
			b.ue()
		}
		if b.flag() { // vui_hrd_parameters_present_flag
			hevcHRD(b, true, s.MaxSubLayers-1)
		}
	}
	if b.flag() { // bitstream_restriction_flag
		b.skip(3)
		b.ueMax(4095, "min_spatial_segmentation_idc")
		b.ueMax(16, "max_bytes_per_pic_denom")
		b.ueMax(16, "max_bits_per_min_cu_denom")
		b.ueMax(15, "log2_max_mv_length_horizontal")
		b.ueMax(15, "log2_max_mv_length_vertical")
	}
}

// hevcHRD reads hrd_parameters() (H.265 E.2.2), which nothing here uses but
// which stands between the timing and what follows.
func hevcHRD(b *bits, common bool, maxSubLayersMinus1 int) {
	nal, vcl, subPic := false, false, false
	if common {
		nal = b.flag()
		vcl = b.flag()
		if nal || vcl {
			subPic = b.flag()
			if subPic {
				b.skip(8 + 5 + 1 + 5)
			}
			b.skip(8)
			if subPic {
				b.skip(4)
			}
			b.skip(15)
		}
	}
	for i := 0; i <= maxSubLayersMinus1 && b.err == nil; i++ {
		fixedGeneral := b.flag()
		fixedWithin := true
		if !fixedGeneral {
			fixedWithin = b.flag()
		}
		lowDelay := false
		if fixedWithin {
			b.ueMax(2047, "elemental_duration_in_tc_minus1")
		} else {
			lowDelay = b.flag()
		}
		cpbs := 1
		if !lowDelay {
			cpbs = 1 + int(b.ueMax(31, "cpb_cnt_minus1"))
		}
		for _, present := range []bool{nal, vcl} {
			if !present {
				continue
			}
			for j := 0; j < cpbs && b.err == nil; j++ {
				b.ue()
				b.ue()
				if subPic {
					b.ue()
					b.ue()
				}
				b.skip(1)
			}
		}
	}
}

// HEVCPPS is a picture parameter set (H.265 7.3.2.3.1).
type HEVCPPS struct {
	ID, SPSID                      int
	DependentSliceSegments         bool
	OutputFlagPresent              bool
	NumExtraSliceHeaderBits        int
	SignDataHiding                 bool
	CabacInitPresent               bool
	NumRefIdxL0Default             int
	NumRefIdxL1Default             int
	InitQP                         int // 26 + init_qp_minus26
	ConstrainedIntraPred           bool
	TransformSkip                  bool
	CuQPDeltaEnabled               bool
	DiffCuQPDeltaDepth             int
	CbQPOffset, CrQPOffset         int
	SliceChromaQPOffsetsPresent    bool
	WeightedPred, WeightedBipred   bool
	TransquantBypass               bool
	Tiles                          bool
	EntropyCodingSync              bool
	NumTileColumns, NumTileRows    int
	UniformSpacing                 bool
	ColumnWidths, RowHeights       []int // in CTBs, when not uniform
	LoopFilterAcrossTiles          bool
	LoopFilterAcrossSlices         bool
	DeblockingControlPresent       bool
	DeblockingOverrideEnabled      bool
	DeblockingDisabled             bool
	BetaOffset, TcOffset           int // pps_beta_offset_div2 and pps_tc_offset_div2, times 2
	ScalingList                    *HEVCScalingList
	ListsModificationPresent       bool
	Log2ParallelMergeLevel         int
	SliceHeaderExtension           bool
	RangeExtension                 bool
	Log2MaxTransformSkipSize       int
	CrossComponentPrediction       bool
	ChromaQPOffsetListEnabled      bool
	DiffCuChromaQPOffsetDepth      int
	CbQPOffsetList, CrQPOffsetList []int
	Log2SAOOffsetScaleLuma         int
	Log2SAOOffsetScaleChroma       int
	// MultilayerExtension, Extension3D and SCCExtension are
	// pps_multilayer_extension_flag, pps_3d_extension_flag and
	// pps_scc_extension_flag. pps_scc_extension() is read into SCC when no
	// 3D extension comes before it; SCC is nil otherwise, or when the
	// extension does not read.
	MultilayerExtension, Extension3D, SCCExtension bool
	SCC                                            *HEVCPPSSCC
	// PocResetInfoPresent, InferScalingList and ScalingListRefLayer are
	// poc_reset_info_present_flag, pps_infer_scaling_list_flag and
	// pps_scaling_list_ref_layer_id of pps_multilayer_extension().
	PocResetInfoPresent bool
	InferScalingList    bool
	ScalingListRefLayer int
	// RefLocOffsets are the reference layer location offsets of
	// pps_multilayer_extension() (F.7.3.2.3.4), by reference layer.
	RefLocOffsets []HEVCRefLocOffsets
	// ColorMapping is color_mapping_enabled_flag, and ColorMappingTable
	// the table that follows it, nil when it does not read.
	ColorMapping      bool
	ColorMappingTable *HEVCColorMapping
}

// HEVCRefLocOffsets are the offsets of pps_multilayer_extension() for one
// reference layer: the scaled reference layer offsets and the reference
// region offsets in luma samples (already times 2, F.7.4.3.3.4), left,
// top, right and bottom, and the resampling phases.
type HEVCRefLocOffsets struct {
	LayerID                        int
	ScaledPresent, RegionPresent   bool
	Scaled, Region                 [4]int
	PhasePresent                   bool
	PhaseHorLuma, PhaseVerLuma     int
	PhaseHorChroma, PhaseVerChroma int
}

// parseMultilayer reads pps_multilayer_extension() (F.7.3.2.3.4).
func (p *HEVCPPS) parseMultilayer(b *bits) {
	p.PocResetInfoPresent = b.flag()
	if p.InferScalingList = b.flag(); p.InferScalingList {
		p.ScalingListRefLayer = int(b.u(6))
	}
	n := int(b.ueMax(HEVCMaxLayers, "num_ref_loc_offsets"))
	for i := 0; i < n && b.err == nil; i++ {
		o := HEVCRefLocOffsets{LayerID: int(b.u(6))}
		if o.ScaledPresent = b.flag(); o.ScaledPresent {
			for j := range o.Scaled {
				o.Scaled[j] = 2 * int(b.se())
			}
		}
		if o.RegionPresent = b.flag(); o.RegionPresent {
			for j := range o.Region {
				o.Region[j] = 2 * int(b.se())
			}
		}
		if o.PhasePresent = b.flag(); o.PhasePresent {
			o.PhaseHorLuma = int(b.ueMax(31, "phase_hor_luma"))
			o.PhaseVerLuma = int(b.ueMax(31, "phase_ver_luma"))
			o.PhaseHorChroma = int(b.ueMax(63, "phase_hor_chroma_plus8")) - 8
			o.PhaseVerChroma = int(b.ueMax(63, "phase_ver_chroma_plus8")) - 8
		}
		p.RefLocOffsets = append(p.RefLocOffsets, o)
	}
	if p.ColorMapping = b.flag(); p.ColorMapping {
		p.ColorMappingTable, _ = parseColorMapping(b)
	}
}

// parseHEVCPPS reads a picture parameter set from its RBSP.
func parseHEVCPPS(rbsp []byte) (*HEVCPPS, error) {
	b := newBits(rbsp)
	p := &HEVCPPS{Log2MaxTransformSkipSize: 2}
	p.ID = int(b.ueMax(hevcMaxPPS-1, "pps_pic_parameter_set_id"))
	p.SPSID = int(b.ueMax(hevcMaxSPS-1, "pps_seq_parameter_set_id"))
	p.DependentSliceSegments = b.flag()
	p.OutputFlagPresent = b.flag()
	p.NumExtraSliceHeaderBits = int(b.u(3))
	p.SignDataHiding = b.flag()
	p.CabacInitPresent = b.flag()
	p.NumRefIdxL0Default = 1 + int(b.ueMax(14, "num_ref_idx_l0_default_active_minus1"))
	p.NumRefIdxL1Default = 1 + int(b.ueMax(14, "num_ref_idx_l1_default_active_minus1"))
	p.InitQP = 26 + int(b.se())
	p.ConstrainedIntraPred = b.flag()
	p.TransformSkip = b.flag()
	if p.CuQPDeltaEnabled = b.flag(); p.CuQPDeltaEnabled {
		p.DiffCuQPDeltaDepth = int(b.ueMax(3, "diff_cu_qp_delta_depth"))
	}
	p.CbQPOffset = int(b.se())
	p.CrQPOffset = int(b.se())
	p.SliceChromaQPOffsetsPresent = b.flag()
	p.WeightedPred = b.flag()
	p.WeightedBipred = b.flag()
	p.TransquantBypass = b.flag()
	p.Tiles = b.flag()
	p.EntropyCodingSync = b.flag()
	p.NumTileColumns, p.NumTileRows = 1, 1
	if p.Tiles {
		p.NumTileColumns = 1 + int(b.ueMax(19, "num_tile_columns_minus1"))
		p.NumTileRows = 1 + int(b.ueMax(21, "num_tile_rows_minus1"))
		p.UniformSpacing = b.flag()
		if !p.UniformSpacing {
			for i := 0; i < p.NumTileColumns-1; i++ {
				p.ColumnWidths = append(p.ColumnWidths, 1+int(b.ueMax(1<<12, "column_width_minus1")))
			}
			for i := 0; i < p.NumTileRows-1; i++ {
				p.RowHeights = append(p.RowHeights, 1+int(b.ueMax(1<<12, "row_height_minus1")))
			}
		}
		p.LoopFilterAcrossTiles = b.flag()
	}
	p.LoopFilterAcrossSlices = b.flag()
	if p.DeblockingControlPresent = b.flag(); p.DeblockingControlPresent {
		p.DeblockingOverrideEnabled = b.flag()
		if p.DeblockingDisabled = b.flag(); !p.DeblockingDisabled {
			p.BetaOffset = 2 * int(b.se())
			p.TcOffset = 2 * int(b.se())
		}
	}
	if b.flag() { // pps_scaling_list_data_present_flag
		p.ScalingList = parseHEVCScalingList(b)
	}
	p.ListsModificationPresent = b.flag()
	p.Log2ParallelMergeLevel = 2 + int(b.ueMax(4, "log2_parallel_merge_level_minus2"))
	p.SliceHeaderExtension = b.flag()
	if b.flag() { // pps_extension_present_flag
		p.RangeExtension = b.flag()
		p.MultilayerExtension = b.flag()
		p.Extension3D = b.flag()
		p.SCCExtension = b.flag()
		b.skip(4) // pps_extension_4bits: what it announces is ignored (7.4.3.3.1)
		if p.RangeExtension {
			if p.TransformSkip {
				p.Log2MaxTransformSkipSize = 2 + int(b.ueMax(3, "log2_max_transform_skip_block_size_minus2"))
			}
			p.CrossComponentPrediction = b.flag()
			if p.ChromaQPOffsetListEnabled = b.flag(); p.ChromaQPOffsetListEnabled {
				p.DiffCuChromaQPOffsetDepth = int(b.ueMax(3, "diff_cu_chroma_qp_offset_depth"))
				n := 1 + int(b.ueMax(5, "chroma_qp_offset_list_len_minus1"))
				for i := 0; i < n; i++ {
					p.CbQPOffsetList = append(p.CbQPOffsetList, int(b.se()))
					p.CrQPOffsetList = append(p.CrQPOffsetList, int(b.se()))
				}
			}
			p.Log2SAOOffsetScaleLuma = int(b.ueMax(6, "log2_sao_offset_scale_luma"))
			p.Log2SAOOffsetScaleChroma = int(b.ueMax(6, "log2_sao_offset_scale_chroma"))
		}
		if p.MultilayerExtension {
			p.parseMultilayer(b)
		}
		if p.SCCExtension && !p.Extension3D && b.err == nil {
			if e := parseHEVCPPSSCC(b); b.err == nil {
				p.SCC = e
			}
			b.err = nil
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.265 picture parameter set: %w", b.err)
	}
	if p.InitQP < -26 || p.InitQP > 51 || p.CbQPOffset < -12 || p.CbQPOffset > 12 || p.CrQPOffset < -12 || p.CrQPOffset > 12 {
		return nil, fmt.Errorf("H.265 picture parameter set: a QP or chroma QP offset out of range")
	}
	return p, nil
}

// HEVCProfileName names a general_profile_idc, or the first profile its
// compatibility flags claim when it is 0 (H.265 A.3).
func HEVCProfileName(p HEVCProfileTierLevel) string {
	idc := p.ProfileIDC
	if idc == 0 {
		for j := 1; j < 32; j++ {
			if p.Compatibility&(1<<(31-j)) != 0 {
				idc = j
				break
			}
		}
	}
	switch idc {
	case 1:
		return "Main"
	case 2:
		return "Main 10"
	case 3:
		return "Main Still Picture"
	case 4:
		return "Format Range Extensions"
	case 5:
		return "High Throughput"
	case 6:
		return "Multiview Main"
	case 7:
		return "Scalable Main"
	case 8:
		return "3D Main"
	case 9:
		return "Screen-Extended"
	case 10:
		return "Scalable Format Range Extensions"
	case 11:
		return "High Throughput Screen-Extended"
	}
	return "general_profile_idc " + strconv.Itoa(p.ProfileIDC)
}

// HEVCLevelName names general_level_idc, which is 30 times the level
// (H.265 A.4.1): 153 is "5.1".
func HEVCLevelName(level int) string {
	if level%30 == 0 {
		return strconv.Itoa(level / 30)
	}
	return strconv.Itoa(level/30) + "." + strconv.Itoa(level%30/3)
}
