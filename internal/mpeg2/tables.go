package mpeg2

// scans are the zig-zag scan (13818-2 Figure 7-2) and the alternate scan
// (Figure 7-3): the place in the 8x8 block, row by row, of each coefficient
// in the order it is coded.
var scans = [2][64]uint8{
	{
		0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
		12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
		35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
		58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
	},
	{
		0, 8, 16, 24, 1, 9, 2, 10, 17, 25, 32, 40, 48, 56, 57, 49,
		41, 33, 26, 18, 3, 11, 4, 12, 19, 27, 34, 42, 50, 58, 35, 43,
		51, 59, 20, 28, 5, 13, 6, 14, 21, 29, 36, 44, 52, 60, 37, 45,
		53, 61, 22, 30, 7, 15, 23, 31, 38, 46, 54, 62, 39, 47, 55, 63,
	},
}

// defaultIntraMatrix is the default intra_quantiser_matrix (6.3.11), row
// by row. The default non_intra_quantiser_matrix is 16 everywhere.
var defaultIntraMatrix = [64]uint8{
	8, 16, 19, 22, 26, 27, 29, 34,
	16, 16, 22, 24, 27, 29, 34, 37,
	19, 22, 26, 27, 29, 34, 34, 38,
	22, 22, 26, 27, 29, 34, 37, 40,
	22, 26, 27, 29, 32, 35, 40, 48,
	26, 27, 29, 32, 35, 40, 48, 58,
	26, 27, 29, 34, 38, 46, 56, 69,
	27, 29, 35, 38, 46, 56, 69, 83,
}

// nonLinearQuant is quantiser_scale for q_scale_type 1 (Table 7-6), by
// quantiser_scale_code; for q_scale_type 0 it is twice the code.
var nonLinearQuant = [32]uint8{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 10, 12, 14, 16, 18, 20, 22,
	24, 28, 32, 36, 40, 44, 48, 52, 56, 64, 72, 80, 88, 96, 104, 112,
}

// intraDCMult is intra_dc_mult by intra_dc_precision (Table 7-4).
var intraDCMult = [4]int32{8, 4, 2, 1}

// unzigzag puts a matrix coded in the zig-zag order, as sequence_header()
// and quant_matrix_extension() carry one whatever the scan of the picture
// (6.3.11), in the order of the block.
func unzigzag(coded *[64]uint8) [64]uint8 {
	var m [64]uint8
	for i, v := range coded {
		m[scans[0][i]] = v
	}
	return m
}
