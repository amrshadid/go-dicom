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

// levelScale is 8-309's levelScale[].
var levelScale = [6]int32{40, 45, 51, 57, 64, 72}

// The context variables of a slice, laid out one syntax element after
// another; each offset is the element's ctxIdx 0.
const (
	ctxSAOMerge        = 0
	ctxSAOType         = 1
	ctxSplitCU         = 2  // 3
	ctxTransquantBypas = 5  // 1
	ctxPartMode        = 6  // 1 in I slices
	ctxPrevIntraLuma   = 7  // 1
	ctxIntraChroma     = 8  // 1
	ctxSplitTransform  = 9  // 3
	ctxCbfLuma         = 12 // 2
	ctxCbfChroma       = 14 // 5
	ctxCuQPDelta       = 19 // 2
	ctxTransformSkip   = 21 // 2: luma, chroma
	ctxLastX           = 23 // 18
	ctxLastY           = 41 // 18
	ctxCodedSubBlock   = 59 // 4
	ctxSig             = 63 // 44
	ctxGreater1        = 107
	ctxGreater2        = 131 // 6
	numCtx             = 137
)

// initValues are the initValue of every context variable for initType 0,
// the I slices (Tables 9-5 to 9-37).
var initValues = [numCtx]uint8{
	153,           // sao_merge_left_flag, sao_merge_up_flag
	200,           // sao_type_idx_luma, sao_type_idx_chroma
	139, 141, 157, // split_cu_flag
	154,           // cu_transquant_bypass_flag
	184,           // part_mode
	184,           // prev_intra_luma_pred_flag
	63,            // intra_chroma_pred_mode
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
}
