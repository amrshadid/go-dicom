package h264

import "github.com/amrshadid/go-dicom/internal/video"

// scales are LevelScale4x4 and LevelScale8x8 of a picture parameter set
// (H.264 8.5.9): by scaling list (Intra Y, Cb, Cr, Inter Y, Cb, Cr for
// 4x4; Intra Y, Inter Y, Intra Cb, Inter Cb, Intra Cr, Inter Cr for 8x8,
// the last four 4:4:4's), qP % 6 and raster position.
type scales struct {
	l4 [6][6][16]int32
	l8 [6][6][64]int32
}

// normAdjust4x4 and normAdjust8x8 are v of H.264 (8-315) and (8-318).
var normAdjust4 = [6][3]int32{{10, 16, 13}, {11, 18, 14}, {13, 20, 16}, {14, 23, 18}, {16, 25, 20}, {18, 29, 23}}

var normAdjust8 = [6][6]int32{
	{20, 18, 32, 19, 25, 24}, {22, 19, 35, 21, 28, 26}, {26, 23, 42, 24, 33, 31},
	{28, 25, 45, 26, 35, 33}, {32, 28, 51, 30, 40, 38}, {36, 32, 58, 34, 46, 43},
}

// norm4 and norm8 are which v of the row applies at each raster position.
var norm4, norm8 = func() (a [16]uint8, b [64]uint8) {
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			switch {
			case x%2 == 0 && y%2 == 0:
				a[x+4*y] = 0
			case x%2 == 1 && y%2 == 1:
				a[x+4*y] = 1
			default:
				a[x+4*y] = 2
			}
		}
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			switch {
			case x%4 == 0 && y%4 == 0:
				b[x+8*y] = 0
			case x%2 == 1 && y%2 == 1:
				b[x+8*y] = 1
			case x%4 == 2 && y%4 == 2:
				b[x+8*y] = 2
			case x%4 == 0 && y%2 == 1 || x%2 == 1 && y%4 == 0:
				b[x+8*y] = 3
			case x%4 == 0 && y%4 == 2 || x%4 == 2 && y%4 == 0:
				b[x+8*y] = 4
			default:
				b[x+8*y] = 5
			}
		}
	}
	return a, b
}()

// scalingLists returns the scaling lists in force for pps, in coded order,
// after the fall-back rules of H.264 Table 7-2.
func scalingLists(sps *video.AVCSPS, pps *video.AVCPPS) (l4 [6][16]uint8, l8 [6][64]uint8) {
	flat4, flat8 := [16]uint8{}, [64]uint8{}
	for i := range flat4 {
		flat4[i] = 16
	}
	for i := range flat8 {
		flat8[i] = 16
	}
	// The sequence's lists: flat when it codes none, rule A otherwise.
	for i := range l4 {
		l4[i] = flat4
	}
	for i := range l8 {
		l8[i] = flat8
	}
	if sps.ScalingMatrixPresent {
		for i := 0; i < 6; i++ {
			switch {
			case sps.ScalingListPresent[i] && sps.ScalingDefault[i]:
				l4[i] = defaultScaling4[i/3]
			case sps.ScalingListPresent[i]:
				l4[i] = sps.ScalingList4x4[i]
			case i == 0 || i == 3:
				l4[i] = defaultScaling4[i/3]
			default:
				l4[i] = l4[i-1]
			}
		}
		// The Cb and Cr lists of 4:4:4 fall back to the list two
		// before (rule A).
		for i := 0; i < 6; i++ {
			switch {
			case sps.ScalingListPresent[6+i] && !sps.ScalingDefault[6+i]:
				l8[i] = sps.ScalingList8x8[i]
			case sps.ScalingListPresent[6+i] || i < 2:
				l8[i] = defaultScaling8[i%2]
			default:
				l8[i] = l8[i-2]
			}
		}
	}
	if !pps.PicScalingMatrixPresent {
		return l4, l8
	}
	seq4, seq8 := l4, l8
	for i := 0; i < 6; i++ {
		switch {
		case pps.ScalingListPresent[i] && pps.ScalingDefault[i]:
			l4[i] = defaultScaling4[i/3]
		case pps.ScalingListPresent[i]:
			l4[i] = pps.ScalingList4x4[i]
		case (i == 0 || i == 3) && sps.ScalingMatrixPresent: // rule B
			l4[i] = seq4[i]
		case i == 0 || i == 3: // rule A
			l4[i] = defaultScaling4[i/3]
		default:
			l4[i] = l4[i-1]
		}
	}
	for i := 0; i < 6; i++ {
		switch {
		case pps.Transform8x8Mode && pps.ScalingListPresent[6+i] && pps.ScalingDefault[6+i]:
			l8[i] = defaultScaling8[i%2]
		case pps.Transform8x8Mode && pps.ScalingListPresent[6+i]:
			l8[i] = pps.ScalingList8x8[i]
		case i >= 2: // rule B for the Cb and Cr lists of 4:4:4
			l8[i] = l8[i-2]
		case sps.ScalingMatrixPresent:
			l8[i] = seq8[i]
		default:
			l8[i] = defaultScaling8[i]
		}
	}
	return l4, l8
}

// newScales works out LevelScale4x4 and LevelScale8x8 for pps, for
// color plane cp. A plane of separate color planes is decoded as luma
// with the lists of its own component (8.5.9: iYCbCr is the color plane id),
// so plane cp's lists take the place of luma's: the 4x4 lists cp and 3+cp,
// the 8x8 lists 2*cp and 2*cp+1.
func newScales(sps *video.AVCSPS, pps *video.AVCPPS, cp int) *scales {
	l4, l8 := scalingLists(sps, pps)
	if cp > 0 {
		l4[0], l4[3] = l4[cp], l4[3+cp]
		l8[0], l8[1] = l8[2*cp], l8[2*cp+1]
	}
	s := &scales{}
	for l := range l4 {
		for k := 0; k < 16; k++ {
			pos := zigzag4[k]
			for m := 0; m < 6; m++ {
				s.l4[l][m][pos] = int32(l4[l][k]) * normAdjust4[m][norm4[pos]]
			}
		}
	}
	for l := range l8 {
		for k := 0; k < 64; k++ {
			pos := zigzag8[k]
			for m := 0; m < 6; m++ {
				s.l8[l][m][pos] = int32(l8[l][k]) * normAdjust8[m][norm8[pos]]
			}
		}
	}
	return s
}
