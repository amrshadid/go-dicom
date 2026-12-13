package hevc

// dctHalf is the left half of transMatrix (H.265 8-319): row n is the
// basis function of frequency n at positions 0 to 15. Positions 16 to 31
// follow by symmetry (8-320): even rows mirror, odd rows mirror negated.
var dctHalf = [32][16]int16{
	{64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64},
	{90, 90, 88, 85, 82, 78, 73, 67, 61, 54, 46, 38, 31, 22, 13, 4},
	{90, 87, 80, 70, 57, 43, 25, 9, -9, -25, -43, -57, -70, -80, -87, -90},
	{90, 82, 67, 46, 22, -4, -31, -54, -73, -85, -90, -88, -78, -61, -38, -13},
	{89, 75, 50, 18, -18, -50, -75, -89, -89, -75, -50, -18, 18, 50, 75, 89},
	{88, 67, 31, -13, -54, -82, -90, -78, -46, -4, 38, 73, 90, 85, 61, 22},
	{87, 57, 9, -43, -80, -90, -70, -25, 25, 70, 90, 80, 43, -9, -57, -87},
	{85, 46, -13, -67, -90, -73, -22, 38, 82, 88, 54, -4, -61, -90, -78, -31},
	{83, 36, -36, -83, -83, -36, 36, 83, 83, 36, -36, -83, -83, -36, 36, 83},
	{82, 22, -54, -90, -61, 13, 78, 85, 31, -46, -90, -67, 4, 73, 88, 38},
	{80, 9, -70, -87, -25, 57, 90, 43, -43, -90, -57, 25, 87, 70, -9, -80},
	{78, -4, -82, -73, 13, 85, 67, -22, -88, -61, 31, 90, 54, -38, -90, -46},
	{75, -18, -89, -50, 50, 89, 18, -75, -75, 18, 89, 50, -50, -89, -18, 75},
	{73, -31, -90, -22, 78, 67, -38, -90, -13, 82, 61, -46, -88, -4, 85, 54},
	{70, -43, -87, 9, 90, 25, -80, -57, 57, 80, -25, -90, -9, 87, 43, -70},
	{67, -54, -78, 38, 85, -22, -90, 4, 90, 13, -88, -31, 82, 46, -73, -61},
	{64, -64, -64, 64, 64, -64, -64, 64, 64, -64, -64, 64, 64, -64, -64, 64},
	{61, -73, -46, 82, 31, -88, -13, 90, -4, -90, 22, 85, -38, -78, 54, 67},
	{57, -80, -25, 90, -9, -87, 43, 70, -70, -43, 87, 9, -90, 25, 80, -57},
	{54, -85, -4, 88, -46, -61, 82, 13, -90, 38, 67, -78, -22, 90, -31, -73},
	{50, -89, 18, 75, -75, -18, 89, -50, -50, 89, -18, -75, 75, 18, -89, 50},
	{46, -90, 38, 54, -90, 31, 61, -88, 22, 67, -85, 13, 73, -82, 4, 78},
	{43, -90, 57, 25, -87, 70, 9, -80, 80, -9, -70, 87, -25, -57, 90, -43},
	{38, -88, 73, -4, -67, 90, -46, -31, 85, -78, 13, 61, -90, 54, 22, -82},
	{36, -83, 83, -36, -36, 83, -83, 36, 36, -83, 83, -36, -36, 83, -83, 36},
	{31, -78, 90, -61, 4, 54, -88, 82, -38, -22, 73, -90, 67, -13, -46, 85},
	{25, -70, 90, -80, 43, 9, -57, 87, -87, 57, -9, -43, 80, -90, 70, -25},
	{22, -61, 85, -90, 73, -38, -4, 46, -78, 90, -82, 54, -13, -31, 67, -88},
	{18, -50, 75, -89, 89, -75, 50, -18, -18, 50, -75, 89, -89, 75, -50, 18},
	{13, -38, 61, -78, 88, -90, 85, -73, 54, -31, 4, 22, -46, 67, -82, 90},
	{9, -25, 43, -57, 70, -80, 87, -90, 90, -87, 80, -70, 57, -43, 25, -9},
	{4, -13, 22, -31, 38, -46, 54, -61, 67, -73, 78, -82, 85, -88, 90, -90},
}

// dct is the whole 32x32 matrix: dct[frequency][position].
var dct [32][32]int32

// dst is the 4x4 transform of intra luma blocks (8-316): dst[frequency]
// [position].
var dst = [4][4]int32{
	{29, 55, 74, 84},
	{74, 74, 0, -74},
	{84, -29, -74, 55},
	{55, -84, 74, -29},
}

// scanPos is a scan order: positions (x, y) in the order of scan
// position (6.5.3 to 6.5.5).
type scanPos [][2]uint8

// scans[log2 size][scanIdx] are the up-right diagonal (0), horizontal (1)
// and vertical (2) scans of a square of 1, 2, 4 or 8 on a side.
var scans [4][3]scanPos

func init() {
	for n := range 32 {
		for m := range 16 {
			v := int32(dctHalf[n][m])
			dct[n][m] = v
			if n%2 == 0 {
				dct[n][31-m] = v
			} else {
				dct[n][31-m] = -v
			}
		}
	}
	for l := range 4 {
		size := 1 << l
		// 6.5.3: up-right diagonal.
		var d scanPos
		x, y := 0, 0
		for len(d) < size*size {
			for y >= 0 {
				if x < size && y < size {
					d = append(d, [2]uint8{uint8(x), uint8(y)})
				}
				y--
				x++
			}
			y, x = x, 0
		}
		var h, v scanPos
		for i := range size * size {
			h = append(h, [2]uint8{uint8(i % size), uint8(i / size)})
			v = append(v, [2]uint8{uint8(i / size), uint8(i % size)})
		}
		scans[l] = [3]scanPos{d, h, v}
	}
}

// ctxIdxMap is Table 9-50, the sig_coeff_flag contexts of a 4x4 block.
var ctxIdxMap = [16]uint8{0, 1, 4, 5, 2, 3, 4, 5, 6, 6, 8, 8, 7, 7, 8, 8}

// intraPredAngle is Table 8-5, by intra prediction mode.
var intraPredAngle = [35]int{0, 0, 32, 26, 21, 17, 13, 9, 5, 2, 0, -2, -5, -9, -13, -17, -21, -26,
	-32, -26, -21, -17, -13, -9, -5, -2, 0, 2, 5, 9, 13, 17, 21, 26, 32}

// invAngle is Table 8-6, for modes 11 to 25.
var invAngle = [35]int{11: -4096, -1638, -910, -630, -482, -390, -315, -256, -315, -390, -482, -630, -910,
	-1638, -4096}

// betaTable and tcTable are β′ and tC′ of Table 8-12 by Q.
var betaTable = [52]int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
	17, 18, 20, 22, 24, 26, 28, 30, 32, 34, 36, 38, 40, 42, 44, 46, 48, 50, 52, 54, 56, 58, 60, 62, 64}

var tcTable = [54]int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2,
	2, 3, 3, 3, 3, 4, 4, 4, 5, 5, 6, 6, 7, 8, 9, 10, 11, 13, 14, 16, 18, 20, 22, 24}

// chromaQP maps qPi to QpC for ChromaArrayType 1 (Table 8-10).
func chromaQP(qpi int) int {
	switch {
	case qpi < 30:
		return qpi
	case qpi > 43:
		return qpi - 6
	}
	return [14]int{29, 30, 31, 32, 33, 33, 34, 34, 35, 35, 36, 36, 37, 37}[qpi-30]
}

// modes422 is Table 8-3: the chroma intra prediction mode of a 4:2:2
// picture by the mode of Table 8-2.
var modes422 = [35]uint8{0, 1, 2, 2, 2, 2, 3, 5, 7, 8, 10, 12, 13, 15, 17, 18, 19, 20, 21, 22, 23, 23, 24, 24,
	25, 25, 26, 27, 27, 28, 28, 29, 29, 30, 31}

// levelScale is 8-309's levelScale[].
var levelScale = [6]int32{40, 45, 51, 57, 64, 72}

// The context variables of a slice, laid out one syntax element after
// another; each offset is the element's ctxIdx 0.
const (
	ctxSAOMerge        = 0
	ctxSAOType         = 1
	ctxSplitCU         = 2 // 3
	ctxTransquantBypas = 5
	ctxSkip            = 6  // 3
	ctxPredMode        = 9  // 1
	ctxPartMode        = 10 // 4
	ctxPrevIntraLuma   = 14
	ctxIntraChroma     = 15
	ctxMergeFlag       = 16
	ctxMergeIdx        = 17
	ctxInterPred       = 18 // 5
	ctxRefIdx          = 23 // 2, both lists
	ctxMvdGreater0     = 25
	ctxMvdGreater1     = 26
	ctxMvpFlag         = 27
	ctxRqtRootCbf      = 28
	ctxSplitTransform  = 29 // 3
	ctxCbfLuma         = 32 // 2
	ctxCbfChroma       = 34 // 5
	ctxCuQPDelta       = 39 // 2
	ctxTransformSkip   = 41 // 2: luma, chroma
	ctxLastX           = 43 // 18
	ctxLastY           = 61 // 18
	ctxCodedSubBlock   = 79 // 4
	ctxSig             = 83 // 44
	ctxGreater1        = 127
	ctxGreater2        = 151 // 6
	ctxExplicitRDPCM   = 157 // 2: luma, chroma
	ctxRDPCMDir        = 159 // 2
	ctxLog2ResScale    = 161 // 8: four for Cb, four for Cr
	ctxResScaleSign    = 169 // 2
	ctxChromaQPOffset  = 171
	ctxChromaQPIdx     = 172
	// The screen content extensions, whose contexts all start from 154
	// (the reference decoder's ContextTables.h): tu_residual_act_flag,
	// palette_mode_flag, copy_above_palette_indices_flag (which
	// last_palette_run_type_flag shares), palette_run_prefix after a copy
	// from above and after an index, and palette_transpose_flag.
	ctxResidualACT   = 173
	ctxPaletteMode   = 174
	ctxCopyAbove     = 175
	ctxRunAbove      = 176 // 3
	ctxRunIndex      = 179 // 5
	ctxPaletteTransp = 184
	numCtx           = 185

	// ctxStatCoeff holds StatCoeff[0..3] (9.3.2.2) after the context
	// variables, so they are kept and restored with them.
	ctxStatCoeff = numCtx
	numState     = numCtx + 4
)

// initValues are the initValue of every context variable by initType
// (Tables 9-5 to 9-37): 0 for I slices, 1 and 2 for P and B slices as
// 9-7 and cabac_init_flag choose. The contexts an I slice does not use
// hold 154 in initType 0.
var initValues = [3][numCtx]uint8{{
	153,           // sao_merge_left_flag, sao_merge_up_flag
	200,           // sao_type_idx_luma, sao_type_idx_chroma
	139, 141, 157, // split_cu_flag
	154,           // cu_transquant_bypass_flag
	154, 154, 154, // cu_skip_flag
	154,                // pred_mode_flag
	184, 154, 154, 154, // part_mode
	184,                     // prev_intra_luma_pred_flag
	63,                      // intra_chroma_pred_mode
	154,                     // merge_flag
	154,                     // merge_idx
	154, 154, 154, 154, 154, // inter_pred_idc
	154, 154, // ref_idx_l0, ref_idx_l1
	154,           // abs_mvd_greater0_flag
	154,           // abs_mvd_greater1_flag
	154,           // mvp_l0_flag, mvp_l1_flag
	154,           // rqt_root_cbf
	153, 138, 138, // split_transform_flag
	111, 141, // cbf_luma
	94, 138, 182, 154, 154, // cbf_cb, cbf_cr
	154, 154, // cu_qp_delta_abs
	139, 139, // transform_skip_flag
	// last_sig_coeff_x_prefix
	110, 110, 124, 125, 140, 153, 125, 127, 140, 109, 111, 143, 127, 111, 79, 108, 123, 63,
	// last_sig_coeff_y_prefix
	110, 110, 124, 125, 140, 153, 125, 127, 140, 109, 111, 143, 127, 111, 79, 108, 123, 63,
	91, 171, 134, 141, // coded_sub_block_flag
	// sig_coeff_flag, then the two of transform_skip_context_enabled_flag
	111, 111, 125, 110, 110, 94, 124, 108, 124, 107, 125, 141, 179, 153, 125, 107,
	125, 141, 179, 153, 125, 107, 125, 141, 179, 153, 125, 140, 139, 182, 182, 152,
	136, 152, 136, 153, 136, 139, 111, 136, 139, 111, 141, 111,
	// coeff_abs_level_greater1_flag
	140, 92, 137, 138, 140, 152, 138, 139, 153, 74, 149, 92, 139, 107, 122, 152,
	140, 179, 166, 182, 140, 227, 122, 197,
	138, 153, 136, 167, 152, 152, // coeff_abs_level_greater2_flag
	154, 154, // explicit_rdpcm_flag
	154, 154, // explicit_rdpcm_dir_flag
	154, 154, 154, 154, 154, 154, 154, 154, // log2_res_scale_abs_plus1
	154, 154, // res_scale_sign_flag
	154,           // cu_chroma_qp_offset_flag
	154,           // cu_chroma_qp_offset_idx
	154,           // tu_residual_act_flag
	154,           // palette_mode_flag
	154,           // copy_above_palette_indices_flag
	154, 154, 154, // palette_run_prefix after a copy from above
	154, 154, 154, 154, 154, // palette_run_prefix after an index
	154, // palette_transpose_flag
}, {
	153,
	185,
	107, 139, 126,
	154,
	197, 185, 201,
	149,
	154, 139, 154, 154,
	154,
	152,
	110,
	122,
	95, 79, 63, 31, 31,
	153, 153,
	140,
	198,
	168,
	79,
	124, 138, 94,
	153, 111,
	149, 107, 167, 154, 154,
	154, 154,
	139, 139,
	125, 110, 94, 110, 95, 79, 125, 111, 110, 78, 110, 111, 111, 95, 94, 108, 123, 108,
	125, 110, 94, 110, 95, 79, 125, 111, 110, 78, 110, 111, 111, 95, 94, 108, 123, 108,
	121, 140, 61, 154,
	155, 154, 139, 153, 139, 123, 123, 63, 153, 166, 183, 140, 136, 153, 154, 166,
	183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 170, 153, 123, 123, 107,
	121, 107, 121, 167, 151, 183, 140, 151, 183, 140, 140, 140,
	154, 196, 196, 167, 154, 152, 167, 182, 182, 134, 149, 136, 153, 121, 136, 137,
	169, 194, 166, 167, 154, 167, 137, 182,
	107, 167, 91, 122, 107, 167,
	139, 139,
	139, 139,
	154, 154, 154, 154, 154, 154, 154, 154,
	154, 154,
	154,
	154,
	154,
	154,
	154,
	154, 154, 154,
	154, 154, 154, 154, 154,
	154,
}, {
	153,
	160,
	107, 139, 126,
	154,
	197, 185, 201,
	134,
	154, 139, 154, 154,
	183,
	152,
	154,
	137,
	95, 79, 63, 31, 31,
	153, 153,
	169,
	198,
	168,
	79,
	224, 167, 122,
	153, 111,
	149, 92, 167, 154, 154,
	154, 154,
	139, 139,
	125, 110, 124, 110, 95, 94, 125, 111, 111, 79, 125, 126, 111, 111, 79, 108, 123, 93,
	125, 110, 124, 110, 95, 94, 125, 111, 111, 79, 125, 126, 111, 111, 79, 108, 123, 93,
	121, 140, 61, 154,
	170, 154, 139, 153, 139, 123, 123, 63, 124, 166, 183, 140, 136, 153, 154, 166,
	183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 170, 153, 138, 138, 122,
	121, 122, 121, 167, 151, 183, 140, 151, 183, 140, 140, 140,
	154, 196, 167, 167, 154, 152, 167, 182, 182, 134, 149, 136, 153, 121, 136, 122,
	169, 208, 166, 167, 154, 152, 167, 182,
	107, 167, 91, 107, 107, 167,
	139, 139,
	139, 139,
	154, 154, 154, 154, 154, 154, 154, 154,
	154, 154,
	154,
	154,
	154,
	154,
	154,
	154, 154, 154,
	154, 154, 154, 154, 154,
	154,
}}
