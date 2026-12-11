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
	SPS                 *HEVCSPS
	PPS                 *HEVCPPS
	FirstInPic          bool
	Dependent           bool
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
	// EntryPoints are entry_point_offset_minus1 + 1, in bytes of the
	// slice segment data as coded (with emulation prevention).
	EntryPoints []int
	// DataBit is the bit of the RBSP the slice segment data begins at,
	// after byte_alignment().
	DataBit int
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

// Intra reports whether the slice is an I slice.
func (s *HEVCSlice) Intra() bool { return s.SliceType == 2 }

// IRAP reports whether the slice belongs to an intra random access point
// picture (BLA, IDR or CRA).
func (s *HEVCSlice) IRAP() bool { return s.NALType >= hevcBLAWLP && s.NALType <= hevcIRAPMax }

// IDR reports whether the slice belongs to an IDR picture.
func (s *HEVCSlice) IDR() bool { return s.NALType == hevcIDRWRADL || s.NALType == hevcIDRNLP }

// ParseHEVCSlice reads the slice segment header of a VCL NAL unit from its
// RBSP. For a P or B slice it stops after the reference picture set, which
// is all a decoder of intra pictures needs of it, and DataBit is 0. When
// the header reads up to there but not after, it returns what it read with
// the error: enough to tell where a picture starts, as a scan of the
// stream does.
func ParseHEVCSlice(rbsp []byte, nalType, temporalID int, spss *[HEVCMaxSPS]*HEVCSPS,
	ppss *[HEVCMaxPPS]*HEVCPPS) (*HEVCSlice, error) {
	b := newBits(rbsp)
	s, err := parseHEVCSliceStart(b, nalType, temporalID, spss, ppss)
	if err != nil || (!s.Dependent && !s.Intra()) {
		return s, err
	}
	if err := s.parseRest(b); err != nil {
		return s, fmt.Errorf("H.265 slice segment header: %w", err)
	}
	return s, nil
}

// parseHEVCSliceStart reads a slice segment header up to its reference
// picture set, all that the scan of a stream needs.
func parseHEVCSliceStart(b *bits, nalType, temporalID int, spss *[HEVCMaxSPS]*HEVCSPS,
	ppss *[HEVCMaxPPS]*HEVCPPS) (*HEVCSlice, error) {
	s := &HEVCSlice{NALType: nalType, TemporalID: temporalID, PicOutput: true}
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
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("H.265 slice segment header: %w", b.err)
	}
	return s, nil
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
		b.skip(1) // slice_temporal_mvp_enabled_flag
	}
}

// parseRest reads the rest of the header of an I slice segment, or of a
// dependent one, through byte_alignment().
func (s *HEVCSlice) parseRest(b *bits) error {
	sps, pps := s.SPS, s.PPS
	if !s.Dependent {
		if sps.SAO {
			s.SAOLuma = b.flag()
			if sps.ChromaFormatIDC != 0 {
				s.SAOChroma = b.flag()
			}
		}
		s.QPDelta = int(b.se())
		if pps.SliceChromaQPOffsetsPresent {
			s.CbQPOffset = int(b.se())
			s.CrQPOffset = int(b.se())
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
		b.skip(8 * n)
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
