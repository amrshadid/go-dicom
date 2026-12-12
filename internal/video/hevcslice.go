package video

import "fmt"

// The H.265 NAL unit types a decoder needs (Table 7-1).
const (
	HEVCNALRASLR    = hevcRASLR
	HEVCNALBLAWLP   = hevcBLAWLP
	HEVCNALIDRWRADL = hevcIDRWRADL
	HEVCNALIDRNLP   = hevcIDRNLP
	HEVCNALIRAPMax  = hevcIRAPMax
	HEVCNALVCLMax   = hevcVCLMax
	HEVCNALVPS      = hevcVPS
	HEVCNALSPS      = hevcSPS
	HEVCNALPPS      = hevcPPS
	HEVCNALEOS      = hevcEOS
	HEVCMaxSPS      = hevcMaxSPS
	HEVCMaxPPS      = hevcMaxPPS
)

// ParseHEVCSPS reads a sequence parameter set from its RBSP, the payload
// after the two-byte NAL unit header.
func ParseHEVCSPS(rbsp []byte) (*HEVCSPS, error) { return parseHEVCSPS(rbsp) }

// ParseHEVCPPS reads a picture parameter set from its RBSP.
func ParseHEVCPPS(rbsp []byte) (*HEVCPPS, error) { return parseHEVCPPS(rbsp) }

// HEVCSlice is a slice segment header (H.265 7.3.6.1). A dependent slice
// segment codes only the fields up to Address, and the entry points; the
// rest are those of the independent segment before it, which a decoder
// copies in.
type HEVCSlice struct {
	NALType, TemporalID int
	// Layer is the nuh_layer_id of the slice segment, and RefLayers the
	// layers of its inter-layer reference pictures, in their order in the
	// reference picture set (RefPicLayerId, F.7.4.7.1).
	Layer     int
	RefLayers []int
	// POCResetIDC is poc_reset_idc of the slice segment header extension
	// (F.7.4.7.1): the picture order counts of the layers are reset.
	// POCResetPeriod, FullPOCReset and POCLsbVal are poc_reset_period_id,
	// full_poc_reset_flag and poc_lsb_val; POCMsbCycle is
	// poc_msb_cycle_val, or -1 when it is not coded.
	POCResetIDC    int
	POCResetPeriod int
	FullPOCReset   bool
	POCLsbVal      int
	POCMsbCycle    int

	SPS        *HEVCSPS
	PPS        *HEVCPPS
	FirstInPic bool
	Dependent  bool
	// Address is slice_segment_address, in CTBs in raster scan.
	Address int
	// SliceType is 0 B, 1 P, 2 I.
	SliceType int
	PicOutput bool
	POCLsb    int
	// NoOutputOfPriorPics is no_output_of_prior_pics_flag of an IRAP
	// picture.
	NoOutputOfPriorPics bool
	// ShortTerm is the short-term reference picture set of the picture
	// (7.4.8), and LongTerm its long-term pictures (7.4.7.1).
	ShortTerm *HEVCShortTermRPS
	LongTerm  []HEVCLongTermRef
	SAOLuma   bool
	SAOChroma bool
	// QPDelta is slice_qp_delta; CbQPOffset and CrQPOffset are
	// slice_cb_qp_offset and slice_cr_qp_offset.
	QPDelta                int
	CbQPOffset, CrQPOffset int
	CuChromaQPOffset       bool
	DeblockingDisabled     bool
	BetaOffset, TcOffset   int // slice_beta_offset_div2 and slice_tc_offset_div2, times 2
	LoopFilterAcrossSlices bool
	// TemporalMVP is slice_temporal_mvp_enabled_flag.
	TemporalMVP bool
	// NumPicTotalCurr is the number of pictures of the reference picture
	// set the current picture may refer to (7-55).
	NumPicTotalCurr int
	// The fields of a P or B slice: num_ref_idx_l0/l1_active_minus1 + 1
	// (0 for a list the slice does not use), list_entry_l0 and
	// list_entry_l1 when ref_pic_list_modification_flag_lX is set (nil
	// otherwise), mvd_l1_zero_flag, cabac_init_flag,
	// collocated_from_l0_flag, collocated_ref_idx, the weights of
	// pred_weight_table() when it is coded, and MaxNumMergeCand.
	NumRefIdx        [2]int
	ListEntry        [2][]int
	MvdL1Zero        bool
	CabacInit        bool
	CollocatedFromL0 bool
	CollocatedRefIdx int
	Weights          *HEVCPredWeights
	MaxNumMergeCand  int
	// CurrPicRef is pps_curr_pic_ref_enabled_flag of a picture of layer
	// 0: the current picture is the last picture of the reference picture
	// set it may refer to (it counts in NumPicTotalCurr). UseIntegerMV is
	// use_integer_mv_flag, as motion_vector_resolution_control_idc infers
	// it when it is not coded, and ACTQPOffset are slice_act_y_qp_offset,
	// slice_act_cb_qp_offset and slice_act_cr_qp_offset (7.4.7.1).
	CurrPicRef   bool
	UseIntegerMV bool
	ACTQPOffset  [3]int
	// EntryPoints are entry_point_offset_minus1 + 1, in bytes of the
	// slice segment data as coded (with emulation prevention).
	EntryPoints []int
	// DataBit is the bit of the RBSP the slice segment data begins at,
	// after byte_alignment().
	DataBit int
	// vps is the video parameter set the header was read with.
	vps *HEVCVPS
}

// HEVCLongTermRef is a long-term picture of a reference picture set: the
// low bits of its PicOrderCntVal, and when MSBPresent its whole
// PicOrderCntVal is the current picture's less DeltaMSB times
// MaxPicOrderCntLsb less the difference of the low bits (7-52).
type HEVCLongTermRef struct {
	POCLsb     int
	UsedByCurr bool
	MSBPresent bool
	DeltaMSB   int // DeltaPocMsbCycleLt
}

// HEVCPredWeights are the weights and offsets of pred_weight_table()
// (H.265 7.3.6.3), as 7.4.7.3 derives them, by list and reference index:
// LumaWeight is LumaWeightLX, LumaOffset luma_offset_lX (0 when not
// coded), ChromaWeight ChromaWeightLX and ChromaOffset ChromaOffsetLX, by
// Cb and Cr. The offsets are those of 8-bit samples, before the shift by
// the bit depth less 8.
type HEVCPredWeights struct {
	LumaLog2Denom, ChromaLog2Denom int
	LumaWeight, LumaOffset         [2][16]int
	ChromaWeight, ChromaOffset     [2][16][2]int
}

// Intra reports whether the slice is an I slice.
func (s *HEVCSlice) Intra() bool { return s.SliceType == 2 }

// IRAP reports whether the slice belongs to an intra random access point
// picture (BLA, IDR or CRA).
func (s *HEVCSlice) IRAP() bool { return s.NALType >= hevcBLAWLP && s.NALType <= hevcIRAPMax }

// IDR reports whether the slice belongs to an IDR picture.
func (s *HEVCSlice) IDR() bool { return s.NALType == hevcIDRWRADL || s.NALType == hevcIDRNLP }

// ParseHEVCSlice reads the slice segment header of a VCL NAL unit from its
// RBSP, through byte_alignment(). When the header reads up to its
// reference picture set but not after, it returns what it read with the
// error: enough to tell where a picture starts, as a scan of the stream
// does.
func ParseHEVCSlice(rbsp []byte, nalType, temporalID int, spss *[HEVCMaxSPS]*HEVCSPS,
	ppss *[HEVCMaxPPS]*HEVCPPS) (*HEVCSlice, error) {
	return ParseHEVCLayerSlice(rbsp, nalType, temporalID, 0, nil, spss, ppss)
}

// ParseHEVCLayerSlice is ParseHEVCSlice for a slice segment of the layer
// whose nuh_layer_id is layer, of a stream whose video parameter set is
// vps (nil for the base layer of a stream of one layer): a layer above 0
// codes slice_pic_order_cnt_lsb in its IDR pictures too, and the
// reference layers of its inter-layer prediction (F.7.3.6.1).
func ParseHEVCLayerSlice(rbsp []byte, nalType, temporalID, layer int, vps *HEVCVPS,
	spss *[HEVCMaxSPS]*HEVCSPS, ppss *[HEVCMaxPPS]*HEVCPPS) (*HEVCSlice, error) {
	b := newBits(rbsp)
	s, err := parseHEVCSliceStart(b, nalType, temporalID, layer, vps, spss, ppss)
	if err != nil {
		return s, err
	}
	if err := s.parseRest(b); err != nil {
		return s, fmt.Errorf("H.265 slice segment header: %w", err)
	}
	return s, nil
}

// parseHEVCSliceStart reads a slice segment header up to its reference
// picture set, all that the scan of a stream needs.
func parseHEVCSliceStart(b *bits, nalType, temporalID, layer int, vps *HEVCVPS, spss *[HEVCMaxSPS]*HEVCSPS,
	ppss *[HEVCMaxPPS]*HEVCPPS) (*HEVCSlice, error) {
	s := &HEVCSlice{NALType: nalType, TemporalID: temporalID, Layer: layer, PicOutput: true, POCMsbCycle: -1, vps: vps}
	var vl *HEVCLayer
	if layer > 0 {
		if vps == nil {
			return nil, fmt.Errorf("H.265 slice segment header: layer %d with no video parameter set", layer)
		}
		if vl = vps.Layer(layer); vl == nil {
			return nil, fmt.Errorf("H.265 slice segment header: the video parameter set has no layer %d", layer)
		}
	}
	s.FirstInPic = b.flag()
	if s.IRAP() {
		s.NoOutputOfPriorPics = b.flag()
	}
	id := int(b.ueMax(hevcMaxPPS-1, "slice_pic_parameter_set_id"))
	if b.err != nil {
		return nil, fmt.Errorf("H.265 slice segment header: %w", b.err)
	}
	if s.PPS = ppss[id]; s.PPS == nil {
		return nil, fmt.Errorf("H.265 slice segment header: picture parameter set %d has not been sent", id)
	}
	if s.SPS = spss[s.PPS.SPSID]; s.SPS == nil {
		return nil, fmt.Errorf("H.265 slice segment header: sequence parameter set %d has not been sent", s.PPS.SPSID)
	}
	sps, pps := s.SPS, s.PPS
	if !s.FirstInPic {
		if pps.DependentSliceSegments {
			s.Dependent = b.flag()
		}
		n := sps.PicWidthInCtbs * sps.PicHeightInCtbs
		s.Address = int(b.u(ceilLog2(n)))
		if b.err == nil && s.Address >= n {
			return nil, fmt.Errorf("H.265 slice segment header: slice_segment_address %d past the %d CTBs", s.Address, n)
		}
	}
	if !s.Dependent {
		b.skip(pps.NumExtraSliceHeaderBits)
		s.SliceType = int(b.ueMax(2, "slice_type"))
		if pps.OutputFlagPresent {
			s.PicOutput = b.flag()
		}
		if sps.SeparateColorPlane {
			b.skip(2)
		}
		if !s.IDR() {
			s.POCLsb = int(b.u(sps.Log2MaxPOCLsb))
			s.parseRPS(b)
		} else if vl != nil && !vl.PocLsbNotPresent {
			s.POCLsb = int(b.u(sps.Log2MaxPOCLsb))
		}
		if vl != nil {
			s.parseInterLayer(b, vps, vl)
		}
		if pps.SCC != nil && pps.SCC.CurrPicRef && layer == 0 {
			// 7-55: the current picture is one of the pictures it may
			// refer to.
			s.CurrPicRef = true
			s.NumPicTotalCurr++
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.265 slice segment header: %w", b.err)
	}
	return s, nil
}

// isCurrent tells whether entry i of reference picture list l of a P or B
// slice is the current picture (8.3.4): the last of the pictures the lists
// are built from, or the last entry of list 0 when it is not modified and
// would not reach the current picture otherwise.
func (s *HEVCSlice) isCurrent(l, i int) bool {
	if !s.CurrPicRef {
		return false
	}
	n := s.NumPicTotalCurr
	if s.ListEntry[l] != nil {
		return s.ListEntry[l][i] == n-1
	}
	if l == 0 && n > s.NumRefIdx[0] && i == s.NumRefIdx[0]-1 {
		return true
	}
	return i%n == n-1
}

// parseRPS reads the reference picture set of a slice segment header that
// is not an IDR picture's, and slice_temporal_mvp_enabled_flag after it.
func (s *HEVCSlice) parseRPS(b *bits) {
	sps := s.SPS
	n := len(sps.ShortTermRPS)
	if !b.flag() { // short_term_ref_pic_set_sps_flag
		r := parseShortTermRPS(b, n, n, sps.ShortTermRPS)
		s.ShortTerm = &r
	} else {
		if n == 0 {
			b.err = fmt.Errorf("short_term_ref_pic_set_sps_flag with no set in the sequence parameter set")
			return
		}
		idx := 0
		if n > 1 {
			idx = int(b.u(ceilLog2(n)))
		}
		if idx >= n {
			b.err = fmt.Errorf("short_term_ref_pic_set_idx %d of %d sets", idx, n)
			return
		}
		s.ShortTerm = &sps.ShortTermRPS[idx]
	}
	if sps.LongTermRefsPresent {
		nSPS := 0
		if len(sps.LtRefPicPOCLsb) > 0 {
			nSPS = int(b.ueMax(uint32(len(sps.LtRefPicPOCLsb)), "num_long_term_sps"))
		}
		nPics := int(b.ueMax(32, "num_long_term_pics"))
		for i := 0; i < nSPS+nPics && b.err == nil; i++ {
			var lt HEVCLongTermRef
			if i < nSPS {
				idx := 0
				if len(sps.LtRefPicPOCLsb) > 1 {
					idx = int(b.u(ceilLog2(len(sps.LtRefPicPOCLsb))))
				}
				if idx >= len(sps.LtRefPicPOCLsb) {
					b.err = fmt.Errorf("lt_idx_sps %d of %d", idx, len(sps.LtRefPicPOCLsb))
					return
				}
				lt.POCLsb, lt.UsedByCurr = sps.LtRefPicPOCLsb[idx], sps.LtUsedByCurrPic[idx]
			} else {
				lt.POCLsb = int(b.u(sps.Log2MaxPOCLsb))
				lt.UsedByCurr = b.flag()
			}
			if lt.MSBPresent = b.flag(); lt.MSBPresent {
				lt.DeltaMSB = int(b.ueMax(1<<(32-sps.Log2MaxPOCLsb)-1, "delta_poc_msb_cycle_lt"))
			}
			// 7-52: the cycles add up within each of the two lists.
			if i != 0 && i != nSPS {
				lt.DeltaMSB += s.LongTerm[i-1].DeltaMSB
			}
			s.LongTerm = append(s.LongTerm, lt)
		}
	}
	if sps.TemporalMVP {
		s.TemporalMVP = b.flag()
	}
	// NumPicTotalCurr (7-55).
	for _, u := range append(s.ShortTerm.UsedS0[:len(s.ShortTerm.UsedS0):len(s.ShortTerm.UsedS0)],
		s.ShortTerm.UsedS1...) {
		if u {
			s.NumPicTotalCurr++
		}
	}
	for _, lt := range s.LongTerm {
		if lt.UsedByCurr {
			s.NumPicTotalCurr++
		}
	}
}

// parseInterLayer reads inter_layer_pred_enabled_flag and what follows it
// (F.7.3.6.1) and derives RefLayers, the layers of the active inter-layer
// reference pictures (NumActiveRefLayerPics and RefPicLayerId, F.7.4.7.1),
// which add to NumPicTotalCurr.
func (s *HEVCSlice) parseInterLayer(b *bits, vps *HEVCVPS, l *HEVCLayer) {
	n := len(l.RefLayers)
	if n == 0 {
		return
	}
	// usable tells whether the picture of reference layer i may be an
	// inter-layer reference of a picture of this TemporalId.
	usable := func(i int) bool {
		r := vps.Layer(l.RefLayers[i])
		return r != nil && r.MaxSubLayersMinus1 >= s.TemporalID &&
			(s.TemporalID == 0 || l.MaxTidILRefPicsPlus1[i] > s.TemporalID)
	}
	var idc []int
	switch {
	case vps.DefaultRefLayersActive:
		for i := range n {
			if usable(i) {
				idc = append(idc, i)
			}
		}
	case b.flag(): // inter_layer_pred_enabled_flag
		active := 1
		if n > 1 {
			bitsLen := ceilLog2(n)
			if !vps.MaxOneActiveRefLayer {
				active = int(b.u(bitsLen)) + 1
			}
			if active > n {
				b.end(fmt.Errorf("num_inter_layer_ref_pics_minus1 %d of %d reference layers", active-1, n))
				return
			}
			if active != n {
				for range active {
					i := int(b.u(bitsLen))
					if i >= n || len(idc) > 0 && i <= idc[len(idc)-1] {
						b.end(fmt.Errorf("inter_layer_pred_layer_idc %d of %d reference layers", i, n))
						return
					}
					idc = append(idc, i)
				}
				break
			}
		}
		for i := range active {
			idc = append(idc, i)
		}
	}
	for _, i := range idc {
		s.RefLayers = append(s.RefLayers, l.RefLayers[i])
	}
	s.NumPicTotalCurr += len(s.RefLayers)
}

// parseInter reads the fields of a P or B slice header between the SAO
// flags and slice_qp_delta (7.3.6.1).
func (s *HEVCSlice) parseInter(b *bits) error {
	sps, pps := s.SPS, s.PPS
	if s.NumPicTotalCurr == 0 {
		return fmt.Errorf("a P or B slice with no reference picture")
	}
	s.NumRefIdx[0] = pps.NumRefIdxL0Default
	lists := 1
	if s.SliceType == 0 {
		s.NumRefIdx[1] = pps.NumRefIdxL1Default
		lists = 2
	}
	if b.flag() { // num_ref_idx_active_override_flag
		for i := range lists {
			s.NumRefIdx[i] = 1 + int(b.ueMax(14, "num_ref_idx_active_minus1"))
		}
	}
	if pps.ListsModificationPresent && s.NumPicTotalCurr > 1 {
		n := ceilLog2(s.NumPicTotalCurr)
		for i := range lists {
			if b.flag() { // ref_pic_list_modification_flag_lX
				s.ListEntry[i] = make([]int, s.NumRefIdx[i])
				for j := range s.ListEntry[i] {
					s.ListEntry[i][j] = int(b.u(n))
					if s.ListEntry[i][j] >= s.NumPicTotalCurr {
						return fmt.Errorf("list_entry_l%d %d of %d pictures", i, s.ListEntry[i][j], s.NumPicTotalCurr)
					}
				}
			}
		}
	}
	if s.SliceType == 0 {
		s.MvdL1Zero = b.flag()
	}
	if pps.CabacInitPresent {
		s.CabacInit = b.flag()
	}
	s.CollocatedFromL0 = true
	if s.TemporalMVP {
		if s.SliceType == 0 {
			s.CollocatedFromL0 = b.flag()
		}
		col := 0
		if !s.CollocatedFromL0 {
			col = 1
		}
		if s.NumRefIdx[col] > 1 {
			s.CollocatedRefIdx = int(b.ueMax(uint32(s.NumRefIdx[col]-1), "collocated_ref_idx"))
		}
	}
	if pps.WeightedPred && s.SliceType == 1 || pps.WeightedBipred && s.SliceType == 0 {
		s.parseWeights(b, lists, sps)
	}
	s.MaxNumMergeCand = 5 - int(b.ueMax(4, "five_minus_max_num_merge_cand"))
	if s.Layer == 0 && sps.SCC != nil {
		switch sps.SCC.MotionVectorResolution {
		case 1:
			s.UseIntegerMV = true
		case 2:
			s.UseIntegerMV = b.flag()
		}
	}
	return b.err
}

// parseWeights reads pred_weight_table() (7.3.6.3) and derives the weights
// and offsets (7.4.7.3). The offsets have 8 bits, or the bit depth with
// high_precision_offsets_enabled_flag: WpOffsetHalfRangeY and
// WpOffsetHalfRangeC of 7-33 and 7-34.
func (s *HEVCSlice) parseWeights(b *bits, lists int, sps *HEVCSPS) {
	chroma := sps.ChromaFormatIDC != 0
	halfY, halfC := 1<<7, 1<<7
	if sps.HighPrecisionOffsets {
		halfY, halfC = 1<<(sps.BitDepthLuma-1), 1<<(sps.BitDepthChroma-1)
	}
	w := &HEVCPredWeights{}
	s.Weights = w
	w.LumaLog2Denom = int(b.ueMax(7, "luma_log2_weight_denom"))
	w.ChromaLog2Denom = w.LumaLog2Denom
	if chroma {
		w.ChromaLog2Denom += int(b.se())
		if w.ChromaLog2Denom < 0 || w.ChromaLog2Denom > 7 {
			b.err = fmt.Errorf("ChromaLog2WeightDenom is %d", w.ChromaLog2Denom)
			return
		}
	}
	for l := range lists {
		n := s.NumRefIdx[l]
		var lumaFlag, chromaFlag [16]bool
		// The flags of the current picture are not coded (7.3.6.3).
		for i := range n {
			lumaFlag[i] = !s.isCurrent(l, i) && b.flag()
		}
		if chroma {
			for i := range n {
				chromaFlag[i] = !s.isCurrent(l, i) && b.flag()
			}
		}
		for i := range n {
			w.LumaWeight[l][i] = 1 << w.LumaLog2Denom
			if lumaFlag[i] {
				dw, off := int(b.se()), int(b.se())
				if dw < -128 || dw > 127 || off < -halfY || off >= halfY {
					b.err = fmt.Errorf("a luma weight or offset out of range")
					return
				}
				w.LumaWeight[l][i] += dw
				w.LumaOffset[l][i] = off
			}
			for j := range 2 {
				w.ChromaWeight[l][i][j] = 1 << w.ChromaLog2Denom
				if !chromaFlag[i] {
					continue
				}
				dw, doff := int(b.se()), int(b.se())
				if dw < -128 || dw > 127 || doff < -4*halfC || doff >= 4*halfC {
					b.err = fmt.Errorf("a chroma weight or offset out of range")
					return
				}
				cw := w.ChromaWeight[l][i][j] + dw
				w.ChromaWeight[l][i][j] = cw
				// 7-56.
				w.ChromaOffset[l][i][j] = min(max(halfC-((halfC*cw)>>w.ChromaLog2Denom)+doff, -halfC), halfC-1)
			}
		}
	}
}

// parsePOCReset reads the fields of the slice segment header extension
// of a multilayer stream (F.7.3.6.1): those of a picture order count
// reset, and poc_msb_cycle_val.
func (s *HEVCSlice) parsePOCReset(b *bits) {
	if s.PPS.PocResetInfoPresent {
		s.POCResetIDC = int(b.u(2))
	}
	if s.POCResetIDC > 0 {
		s.POCResetPeriod = int(b.u(6))
	}
	if s.POCResetIDC == 3 {
		s.FullPOCReset = b.flag()
		s.POCLsbVal = int(b.u(s.SPS.Log2MaxPOCLsb))
	}
	aligned, direct := false, 0
	if s.vps != nil {
		aligned = s.vps.PocLsbAligned
		if l := s.vps.Layer(s.Layer); l != nil {
			direct = len(l.RefLayers)
		}
	}
	cra := s.NALType == hevcCRA || s.NALType >= hevcBLAWLP && s.NALType < hevcIDRWRADL
	required := cra && (!aligned || direct == 0) // PocMsbValRequiredFlag (F-53)
	present := required
	if !required && aligned {
		present = b.flag() // poc_msb_cycle_val_present_flag
	}
	if present {
		s.POCMsbCycle = int(b.ueMax(1<<31-1, "poc_msb_cycle_val"))
	}
}

// parseRest reads the rest of a slice segment header, through
// byte_alignment().
func (s *HEVCSlice) parseRest(b *bits) error {
	sps, pps := s.SPS, s.PPS
	if !s.Dependent {
		if sps.SAO {
			s.SAOLuma = b.flag()
			if sps.ChromaFormatIDC != 0 {
				s.SAOChroma = b.flag()
			}
		}
		if !s.Intra() {
			if err := s.parseInter(b); err != nil {
				return err
			}
		}
		s.QPDelta = int(b.se())
		if pps.SliceChromaQPOffsetsPresent {
			s.CbQPOffset = int(b.se())
			s.CrQPOffset = int(b.se())
		}
		if s.Layer == 0 && pps.SCC != nil && pps.SCC.SliceACTQPOffsets {
			for i := range s.ACTQPOffset {
				s.ACTQPOffset[i] = int(b.se())
				if o := s.ACTQPOffset[i] + pps.SCC.ACTQPOffset[i]; b.err == nil &&
					(s.ACTQPOffset[i] < -12 || s.ACTQPOffset[i] > 12 || o < -12 || o > 12) {
					return fmt.Errorf("an ACT QP offset out of range")
				}
			}
		}
		if pps.ChromaQPOffsetListEnabled {
			s.CuChromaQPOffset = b.flag()
		}
		override := false
		if pps.DeblockingOverrideEnabled {
			override = b.flag()
		}
		s.DeblockingDisabled, s.BetaOffset, s.TcOffset = pps.DeblockingDisabled, pps.BetaOffset, pps.TcOffset
		if override {
			if s.DeblockingDisabled = b.flag(); !s.DeblockingDisabled {
				s.BetaOffset = 2 * int(b.se())
				s.TcOffset = 2 * int(b.se())
			}
		}
		s.LoopFilterAcrossSlices = pps.LoopFilterAcrossSlices
		if pps.LoopFilterAcrossSlices && (s.SAOLuma || s.SAOChroma || !s.DeblockingDisabled) {
			s.LoopFilterAcrossSlices = b.flag()
		}
		qp := pps.InitQP + s.QPDelta
		if b.err == nil && (qp < -6*(sps.BitDepthLuma-8) || qp > 51 || s.CbQPOffset < -12 || s.CbQPOffset > 12 ||
			s.CrQPOffset < -12 || s.CrQPOffset > 12 || s.BetaOffset < -12 || s.BetaOffset > 12 ||
			s.TcOffset < -12 || s.TcOffset > 12) {
			return fmt.Errorf("a QP, QP offset or filter offset out of range")
		}
	}
	if pps.Tiles || pps.EntropyCodingSync {
		n := int(b.ueMax(uint32(sps.PicWidthInCtbs*sps.PicHeightInCtbs), "num_entry_point_offsets"))
		if n > 0 {
			bitsLen := int(b.ueMax(31, "offset_len_minus1")) + 1
			for i := 0; i < n && b.err == nil; i++ {
				s.EntryPoints = append(s.EntryPoints, int(b.u(bitsLen))+1)
			}
		}
	}
	if pps.SliceHeaderExtension {
		n := int(b.ueMax(256, "slice_segment_header_extension_length"))
		if n > 0 && (s.Layer > 0 || pps.PocResetInfoPresent || s.vps != nil && len(s.vps.Layers) > 1) {
			start := b.pos()
			s.parsePOCReset(b)
			used := b.pos() - start
			if used > 8*n {
				return fmt.Errorf("slice_segment_header_extension_length %d is shorter than its fields", n)
			}
			b.skip(8*n - used)
		} else {
			b.skip(8 * n)
		}
	}
	// byte_alignment(): a one bit, then zero bits to the byte.
	if b.err == nil && !b.flag() {
		return fmt.Errorf("byte_alignment() does not start with a one bit")
	}
	for b.pos()%8 != 0 && b.err == nil {
		b.skip(1)
	}
	if b.err != nil {
		return b.err
	}
	s.DataBit = b.pos()
	return nil
}
